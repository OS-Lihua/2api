package controller

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/middleware"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/relay"
	"github.com/QuantumNous/new-api/service"
	"github.com/alicebob/miniredis/v2"
	"github.com/gin-gonic/gin"
	"github.com/go-redis/redis/v8"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestRequestAttributionValidationAndHeaderStripping(t *testing.T) {
	gin.SetMode(gin.TestMode)

	mainDB, sqlitePath := newAuditTestDatabase(t, "sqlite", "")
	useLogExportDatabases(t, mainDB, mainDB, common.DatabaseTypeSQLite, common.DatabaseTypeSQLite)
	prevSQLitePath := common.SQLitePath
	common.SQLitePath = sqlitePath
	t.Cleanup(func() { common.SQLitePath = prevSQLitePath })
	t.Setenv("LOG_SQL_DSN", "local")
	require.NoError(t, model.InitLogDB())
	if pool, err := model.LOG_DB.DB(); err == nil {
		t.Cleanup(func() { _ = pool.Close() })
	}
	model.DB = mainDB
	require.NoError(t, mainDB.AutoMigrate(&model.User{}, &model.Token{}))

	user := &model.User{
		Username: "moss_owner",
		Password: "hashed-password-placeholder",
		Status:   common.UserStatusEnabled,
		Role:     common.RoleCommonUser,
		Group:    "default",
		Quota:    1_000_000,
	}
	require.NoError(t, mainDB.Create(user).Error)

	sharedKey := "mossprojectsharedkey123456789012345678"
	tok := &model.Token{
		UserId:         user.Id,
		Key:            sharedKey,
		Name:           "moss-desktop",
		Status:         common.TokenStatusEnabled,
		ExpiredTime:    -1,
		UnlimitedQuota: true,
	}
	require.NoError(t, mainDB.Create(tok).Error)

	var upstreamReached atomic.Int32
	var seenHeaders http.Header
	var seenAttr common.RequestAttribution

	engine := gin.New()
	engine.Use(middleware.RequestId())
	engine.POST("/v1/chat/completions", middleware.TokenAuth(), func(c *gin.Context) {
		upstreamReached.Add(1)
		seenHeaders = c.Request.Header.Clone()
		seenAttr = common.GetRequestAttribution(c)
		c.JSON(http.StatusOK, gin.H{"ok": true})
	})

	maxID := strings.Repeat("u", 128)
	tooLongID := strings.Repeat("u", 129)
	var seventeenTags []string
	for i := range 17 {
		seventeenTags = append(seventeenTags, fmt.Sprintf("k%d=v%d", i, i))
	}

	invalidCases := []struct {
		name     string
		headers  map[string]string
		wantCode string
	}{
		{
			name:     "end_user_id 129 chars rejected",
			headers:  map[string]string{"X-End-User-ID": tooLongID},
			wantCode: common.ErrCodeEndUserIDInvalid,
		},
		{
			name:     "end_user_id with space rejected",
			headers:  map[string]string{"X-End-User-ID": "u 123"},
			wantCode: common.ErrCodeEndUserIDInvalid,
		},
		{
			name:     "empty end_user_id header rejected",
			headers:  map[string]string{"X-End-User-ID": ""},
			wantCode: common.ErrCodeEndUserIDInvalid,
		},
		{
			name:     "client_request_id with invalid char rejected",
			headers:  map[string]string{"X-Client-Request-ID": "req/invalid"},
			wantCode: common.ErrCodeClientRequestIDInvalid,
		},
		{
			name:     "more than 16 tags rejected",
			headers:  map[string]string{"X-Request-Tags": strings.Join(seventeenTags, ";")},
			wantCode: common.ErrCodeRequestTagsInvalid,
		},
		{
			name:     "duplicate tag key rejected",
			headers:  map[string]string{"X-Request-Tags": "plan=team;plan=pro"},
			wantCode: common.ErrCodeRequestTagsInvalid,
		},
		{
			name:     "malformed tag without equals rejected",
			headers:  map[string]string{"X-Request-Tags": "plan_only"},
			wantCode: common.ErrCodeRequestTagsInvalid,
		},
		{
			name:     "empty tag segment rejected",
			headers:  map[string]string{"X-Request-Tags": "plan=team;;feature=chat"},
			wantCode: common.ErrCodeRequestTagsInvalid,
		},
	}

	for _, tc := range invalidCases {
		t.Run(tc.name, func(t *testing.T) {
			before := upstreamReached.Load()
			rec := httptest.NewRecorder()
			req := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(`{}`))
			req.Header.Set("Authorization", "Bearer sk-"+sharedKey)
			for k, v := range tc.headers {
				req.Header[http.CanonicalHeaderKey(k)] = []string{v}
			}
			engine.ServeHTTP(rec, req)

			assert.Equal(t, http.StatusBadRequest, rec.Code)
			assert.Equal(t, before, upstreamReached.Load(), "malformed attribution must never reach upstream")
			var errResp struct {
				Error struct {
					Code string `json:"code"`
				} `json:"error"`
			}
			require.NoError(t, common.Unmarshal(rec.Body.Bytes(), &errResp))
			assert.Equal(t, tc.wantCode, errResp.Error.Code)
		})
	}

	t.Run("valid 128-char ID and tags are echoed, stored in context, and stripped from upstream headers", func(t *testing.T) {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(`{}`))
		req.Header.Set("Authorization", "Bearer sk-"+sharedKey)
		req.Header.Set("X-End-User-ID", maxID)
		req.Header.Set("X-Client-Request-ID", "0b6c1d2e-8a44-4c55-9d0e-3f1a2b7c9e10")
		req.Header.Set("X-Request-Tags", "workspace=w_19;plan=team;feature=storyboard")
		engine.ServeHTTP(rec, req)

		require.Equal(t, http.StatusOK, rec.Code)
		assert.NotEmpty(t, rec.Header().Get(common.RequestIdKey))
		assert.Equal(t, maxID, rec.Header().Get("X-End-User-ID"))
		assert.Equal(t, "0b6c1d2e-8a44-4c55-9d0e-3f1a2b7c9e10", rec.Header().Get("X-Client-Request-ID"))

		assert.Empty(t, seenHeaders.Values("X-End-User-ID"))
		assert.Empty(t, seenHeaders.Values("X-Request-Tags"))
		assert.Empty(t, seenHeaders.Values("X-Client-Request-ID"))

		assert.Equal(t, maxID, seenAttr.EndUserID)
		assert.Equal(t, "0b6c1d2e-8a44-4c55-9d0e-3f1a2b7c9e10", seenAttr.ClientRequestID)
		assert.Equal(t, "feature=storyboard;plan=team;workspace=w_19", seenAttr.EncodedTags)
		assert.Equal(t, map[string]string{
			"plan":      "team",
			"feature":   "storyboard",
			"workspace": "w_19",
		}, seenAttr.Tags)
	})
}

func TestUsageAttributionDatabaseMatrix(t *testing.T) {
	gin.SetMode(gin.TestMode)
	previousMaster := common.IsMasterNode
	common.IsMasterNode = true
	t.Cleanup(func() { common.IsMasterNode = previousMaster })

	mr := miniredis.RunT(t)
	prevRDB := common.RDB
	prevRedisEnabled := common.RedisEnabled
	common.RDB = redis.NewClient(&redis.Options{Addr: mr.Addr()})
	t.Cleanup(func() {
		_ = common.RDB.Close()
		common.RDB = prevRDB
		common.RedisEnabled = prevRedisEnabled
	})

	for _, tc := range []struct {
		kind, env string
		typ       common.DatabaseType
	}{
		{"sqlite", "", common.DatabaseTypeSQLite},
		{"mysql", "AUDIT_MYSQL_DSN", common.DatabaseTypeMySQL},
		{"postgres", "AUDIT_POSTGRES_DSN", common.DatabaseTypePostgreSQL},
	} {
		t.Run(tc.kind, func(t *testing.T) {
			dsn := os.Getenv(tc.env)
			if tc.env != "" && dsn == "" {
				t.Skip(tc.env + " is not configured")
			}

			// 1. Verify upgrade migration from a pre-attribution logs table + idempotency.
			upgradeDB, upgradeDSN := newAuditTestDatabase(t, tc.kind, dsn)
			useLogExportDatabases(t, upgradeDB, upgradeDB, tc.typ, tc.typ)
			legacyLogDDL := `CREATE TABLE logs (
				id INTEGER PRIMARY KEY,
				user_id INTEGER DEFAULT 0,
				created_at BIGINT DEFAULT 0,
				type INTEGER DEFAULT 0,
				content TEXT,
				username VARCHAR(191) DEFAULT '',
				token_name VARCHAR(191) DEFAULT '',
				model_name VARCHAR(191) DEFAULT '',
				quota INTEGER DEFAULT 0,
				prompt_tokens INTEGER DEFAULT 0,
				completion_tokens INTEGER DEFAULT 0,
				use_time INTEGER DEFAULT 0,
				is_stream BOOLEAN DEFAULT FALSE,
				channel_id INTEGER DEFAULT 0,
				token_id INTEGER DEFAULT 0,
				"group" VARCHAR(64) DEFAULT '',
				ip VARCHAR(64) DEFAULT '',
				request_id VARCHAR(64) DEFAULT '',
				upstream_request_id VARCHAR(128) DEFAULT '',
				other TEXT
			)`
			if tc.kind == "mysql" {
				legacyLogDDL = `CREATE TABLE logs (
					id INT AUTO_INCREMENT PRIMARY KEY,
					user_id INT DEFAULT 0,
					created_at BIGINT DEFAULT 0,
					type INT DEFAULT 0,
					content TEXT,
					username VARCHAR(191) DEFAULT '',
					token_name VARCHAR(191) DEFAULT '',
					model_name VARCHAR(191) DEFAULT '',
					quota INT DEFAULT 0,
					prompt_tokens INT DEFAULT 0,
					completion_tokens INT DEFAULT 0,
					use_time INT DEFAULT 0,
					is_stream TINYINT(1) DEFAULT 0,
					channel_id INT DEFAULT 0,
					token_id INT DEFAULT 0,
					` + "`group`" + ` VARCHAR(64) DEFAULT '',
					ip VARCHAR(64) DEFAULT '',
					request_id VARCHAR(64) DEFAULT '',
					upstream_request_id VARCHAR(128) DEFAULT '',
					other TEXT
				)`
			} else if tc.kind == "postgres" {
				legacyLogDDL = strings.Replace(legacyLogDDL, "id INTEGER PRIMARY KEY", "id SERIAL PRIMARY KEY", 1)
			}
			require.NoError(t, upgradeDB.Exec(legacyLogDDL).Error)
			require.NoError(t, upgradeDB.Exec(
				`INSERT INTO logs (user_id, created_at, type, content, username, token_name, model_name, quota, token_id, request_id, other) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
				1, time.Now().Unix()-120, model.LogTypeConsume, "legacy row", "alice", "legacy-key", "gpt-4o", 500, 1, "req_legacy_1", `{}`,
			).Error)

			logEnvDSN := upgradeDSN
			if tc.kind == "sqlite" {
				previousPath := common.SQLitePath
				t.Cleanup(func() { common.SQLitePath = previousPath })
				common.SQLitePath, logEnvDSN = upgradeDSN, "local"
			}
			t.Setenv("LOG_SQL_DSN", logEnvDSN)

			// Run InitLogDB twice to prove migration idempotency on upgraded database.
			require.NoError(t, model.InitLogDB())
			pool1, err := model.LOG_DB.DB()
			require.NoError(t, err)
			_ = pool1.Close()
			require.NoError(t, model.InitLogDB())
			pool2, err := model.LOG_DB.DB()
			require.NoError(t, err)
			t.Cleanup(func() { _ = pool2.Close() })

			require.True(t, model.LOG_DB.Migrator().HasColumn(&model.Log{}, "end_user_id"))
			require.True(t, model.LOG_DB.Migrator().HasColumn(&model.Log{}, "client_request_id"))
			require.True(t, model.LOG_DB.Migrator().HasColumn(&model.Log{}, "request_tags"))
			require.True(t, model.LOG_DB.Migrator().HasColumn(&model.Log{}, "task_id"))
			require.True(t, model.LOG_DB.Migrator().HasIndex(&model.Log{}, "idx_logs_end_user_id"))
			require.True(t, model.LOG_DB.Migrator().HasIndex(&model.Log{}, "idx_logs_client_request_id"))
			require.True(t, model.LOG_DB.Migrator().HasIndex(&model.Log{}, "idx_logs_task_id"))

			var legacyRow model.Log
			require.NoError(t, model.LOG_DB.Where("request_id = ?", "req_legacy_1").First(&legacyRow).Error)
			assert.Equal(t, 500, legacyRow.Quota)
			assert.Equal(t, "", legacyRow.EndUserId)
			assert.Equal(t, "", legacyRow.RequestTags)

			// 2. Fresh primary + separately configured log DB end-to-end verification.
			freshMain, _ := newAuditTestDatabase(t, tc.kind, dsn)
			freshLog, freshLogDSN := newAuditTestDatabase(t, tc.kind, dsn)
			useLogExportDatabases(t, freshMain, freshLog, tc.typ, tc.typ)
			require.NoError(t, freshMain.AutoMigrate(&model.User{}, &model.Token{}, &model.Channel{}, &model.Task{}))
			if tc.kind == "sqlite" {
				common.SQLitePath, freshLogDSN = freshLogDSN, "local"
			}
			t.Setenv("LOG_SQL_DSN", freshLogDSN)
			require.NoError(t, model.InitLogDB())
			require.NoError(t, model.InitLogDB()) // idempotent second run on fresh DB
			freshPool, err := model.LOG_DB.DB()
			require.NoError(t, err)
			t.Cleanup(func() { _ = freshPool.Close() })

			user := &model.User{
				Username: "moss_team",
				Password: "hashed-password",
				Status:   common.UserStatusEnabled,
				Role:     common.RoleCommonUser,
				Group:    "default",
				Quota:    10_000_000,
			}
			require.NoError(t, freshMain.Create(user).Error)
			channel := &model.Channel{Name: "ch1", Type: 1, Status: common.ChannelStatusEnabled}
			require.NoError(t, freshMain.Create(channel).Error)

			keyA := &model.Token{
				UserId:         user.Id,
				Key:            "sharedkeyA12345678901234567890123456",
				Name:           "moss-shared",
				Status:         common.TokenStatusEnabled,
				ExpiredTime:    -1,
				UnlimitedQuota: true,
			}
			keyB := &model.Token{
				UserId:         user.Id,
				Key:            "otherkeyB123456789012345678901234567",
				Name:           "other-app",
				Status:         common.TokenStatusEnabled,
				ExpiredTime:    -1,
				UnlimitedQuota: true,
			}
			require.NoError(t, freshMain.Create(keyA).Error)
			require.NoError(t, freshMain.Create(keyB).Error)

			// Record 1: Streamed chat call for u_123 with tags plan=pro;workspace=w_19
			recordCall := func(token *model.Token, reqID, endUserID, clientReqID, tagsHeader, path, modelName string, promptTok, compTok, cacheTok, quota int, isStream bool) {
				rec := httptest.NewRecorder()
				c, _ := gin.CreateTestContext(rec)
				c.Request = httptest.NewRequest(http.MethodPost, path, nil)
				if endUserID != "" {
					c.Request.Header.Set("X-End-User-ID", endUserID)
				}
				if clientReqID != "" {
					c.Request.Header.Set("X-Client-Request-ID", clientReqID)
				}
				if tagsHeader != "" {
					c.Request.Header.Set("X-Request-Tags", tagsHeader)
				}
				attr, attrErr := common.ParseRequestAttributionHeaders(c.Request.Header)
				require.Nil(t, attrErr)
				common.SetRequestAttribution(c, attr)
				c.Set(common.RequestIdKey, reqID)
				c.Set("username", user.Username)

				other := model.NewLogOther()
				other.SetPublic("request_path", path)
				if cacheTok > 0 {
					other.SetPublic("cache_tokens", cacheTok)
				}
				model.RecordConsumeLog(c, user.Id, model.RecordConsumeLogParams{
					ChannelId:        channel.Id,
					PromptTokens:     promptTok,
					CompletionTokens: compTok,
					ModelName:        modelName,
					TokenName:        token.Name,
					TokenId:          token.Id,
					Quota:            quota,
					IsStream:         isStream,
					Group:            "default",
					Other:            other,
				})
			}

			recordCall(keyA, "req_chat_1", "u_123", "cli_1", "plan=pro;workspace=w_19", "/v1/chat/completions", "gpt-4o", 1000, 200, 400, 10650, true)
			// Distractor tag values to verify exact tag matching without false positives
			recordCall(keyA, "req_chat_2", "u_999", "cli_2", "subplan=pro;plan=pro_plus", "/v1/chat/completions", "gpt-4o", 500, 100, 0, 5000, false)
			// Unattributed call on keyA
			recordCall(keyA, "req_chat_unattr", "", "", "", "/v1/chat/completions", "gpt-4o-mini", 100, 50, 0, 1000, false)
			// Call on keyB (must be isolated from keyA's /v1/usage/* responses)
			recordCall(keyB, "req_other_key", "u_123", "cli_b", "plan=pro", "/v1/chat/completions", "gpt-4o", 900, 100, 0, 99999, false)

			// Async Video Task 1: u_456 succeeds with positive settlement delta (pre=20000 -> actual=25000)
			now := common.GetTimestamp()
			taskSuccess := &model.Task{
				CreatedAt:  now,
				UpdatedAt:  now,
				TaskID:     "task_vid_ok",
				Platform:   "seedance",
				UserId:     user.Id,
				Group:      "default",
				ChannelId:  channel.Id,
				Quota:      20000,
				Action:     "GENERATE",
				Status:     model.TaskStatusInProgress,
				SubmitTime: now,
				Progress:   "50%",
				Properties: model.Properties{
					OriginModelName: "seedance-1.0",
					EndUserId:       "u_456",
					ClientRequestId: "cli_vid_ok",
					Tags:            map[string]string{"plan": "pro", "feature": "storyboard"},
				},
				PrivateData: model.TaskPrivateData{
					TokenId: keyA.Id,
					Execution: &model.TaskExecutionSnapshot{
						RequestID:   "req_vid_ok",
						RequestPath: "/v1/video/generations",
					},
					BillingContext: &model.TaskBillingContext{
						OriginModelName: "seedance-1.0",
					},
				},
			}
			require.NoError(t, taskSuccess.Insert())
			{
				rec := httptest.NewRecorder()
				c, _ := gin.CreateTestContext(rec)
				c.Request = httptest.NewRequest(http.MethodPost, "/v1/video/generations", nil)
				common.SetRequestAttribution(c, common.RequestAttribution{
					EndUserID:       "u_456",
					ClientRequestID: "cli_vid_ok",
					Tags:            map[string]string{"plan": "pro", "feature": "storyboard"},
					EncodedTags:     "feature=storyboard;plan=pro",
				})
				c.Set(common.RequestIdKey, "req_vid_ok")
				c.Set("username", user.Username)
				other := model.NewLogOther()
				other.SetPublic("is_task", true)
				other.SetPublic("task_id", taskSuccess.TaskID)
				other.SetPublic("request_path", "/v1/video/generations")
				model.RecordConsumeLog(c, user.Id, model.RecordConsumeLogParams{
					ChannelId: channel.Id,
					ModelName: "seedance-1.0",
					TokenName: keyA.Name,
					TokenId:   keyA.Id,
					Quota:     20000,
					Group:     "default",
					TaskId:    taskSuccess.TaskID,
					Other:     other,
				})
			}

			// Verify task status endpoint shows attribution while IN_PROGRESS
			{
				rec := httptest.NewRecorder()
				c, _ := gin.CreateTestContext(rec)
				c.Request = httptest.NewRequest(http.MethodGet, "/v1/tasks/"+taskSuccess.TaskID, nil)
				c.Params = gin.Params{{Key: "key", Value: taskSuccess.TaskID}}
				c.Set("id", user.Id)
				GetTask(c)
				require.Equal(t, http.StatusOK, rec.Code)
				assert.Equal(t, "u_456", rec.Header().Get("X-End-User-ID"))
				assert.Equal(t, "cli_vid_ok", rec.Header().Get("X-Client-Request-ID"))
				var statusBody map[string]any
				require.NoError(t, common.Unmarshal(rec.Body.Bytes(), &statusBody))
				assert.Equal(t, "u_456", statusBody["end_user_id"])
				assert.Equal(t, "cli_vid_ok", statusBody["client_request_id"])
				assert.Equal(t, "req_vid_ok", statusBody["request_id"])
				assert.Equal(t, map[string]any{"plan": "pro", "feature": "storyboard"}, statusBody["tags"])

				dtoView := relay.TaskModel2Dto(taskSuccess)
				assert.Equal(t, "u_456", dtoView.EndUserID)
				assert.Equal(t, "cli_vid_ok", dtoView.ClientRequestID)
			}

			// While taskSuccess is IN_PROGRESS, settled receipts for u_456 must be empty
			{
				rec := httptest.NewRecorder()
				c, _ := gin.CreateTestContext(rec)
				c.Request = httptest.NewRequest(http.MethodGet, "/v1/usage/receipts?end_user_id=u_456", nil)
				c.Set("id", user.Id)
				c.Set("token_id", keyA.Id)
				GetV1UsageReceipts(c)
				require.Equal(t, http.StatusOK, rec.Code)
				var page struct {
					Data []model.UsageReceipt `json:"data"`
				}
				require.NoError(t, common.Unmarshal(rec.Body.Bytes(), &page))
				assert.Empty(t, page.Data, "running async task must not appear in settled receipts before settlement")
			}

			// Settle taskSuccess (+5000 difference -> actual 25000)
			service.RecalculateTaskQuota(t.Context(), taskSuccess, 25000, common.NewMessage("settled actual duration"))
			taskSuccess.Status = model.TaskStatusSuccess
			taskSuccess.FinishTime = now + 15
			require.NoError(t, taskSuccess.Update())

			// Async Video Task 2: u_456 fails and is refunded in full (pre=15000 -> net=0)
			taskFailed := &model.Task{
				CreatedAt:  now + 1,
				UpdatedAt:  now + 1,
				TaskID:     "task_vid_fail",
				Platform:   "seedance",
				UserId:     user.Id,
				Group:      "default",
				ChannelId:  channel.Id,
				Quota:      15000,
				Action:     "GENERATE",
				Status:     model.TaskStatusFailure,
				SubmitTime: now + 1,
				FinishTime: now + 20,
				Properties: model.Properties{
					OriginModelName: "seedance-1.0",
					EndUserId:       "u_456",
					ClientRequestId: "cli_vid_fail",
					Tags:            map[string]string{"plan": "pro"},
				},
				PrivateData: model.TaskPrivateData{
					TokenId: keyA.Id,
					Execution: &model.TaskExecutionSnapshot{
						RequestID:   "req_vid_fail",
						RequestPath: "/v1/video/generations",
					},
					BillingContext: &model.TaskBillingContext{
						OriginModelName: "seedance-1.0",
					},
				},
			}
			require.NoError(t, taskFailed.Insert())
			{
				rec := httptest.NewRecorder()
				c, _ := gin.CreateTestContext(rec)
				c.Request = httptest.NewRequest(http.MethodPost, "/v1/video/generations", nil)
				common.SetRequestAttribution(c, common.RequestAttribution{
					EndUserID:       "u_456",
					ClientRequestID: "cli_vid_fail",
					Tags:            map[string]string{"plan": "pro"},
					EncodedTags:     "plan=pro",
				})
				c.Set(common.RequestIdKey, "req_vid_fail")
				c.Set("username", user.Username)
				other := model.NewLogOther()
				other.SetPublic("is_task", true)
				other.SetPublic("task_id", taskFailed.TaskID)
				other.SetPublic("request_path", "/v1/video/generations")
				model.RecordConsumeLog(c, user.Id, model.RecordConsumeLogParams{
					ChannelId: channel.Id,
					ModelName: "seedance-1.0",
					TokenName: keyA.Name,
					TokenId:   keyA.Id,
					Quota:     15000,
					Group:     "default",
					TaskId:    taskFailed.TaskID,
					Other:     other,
				})
			}
			require.True(t, service.RefundTaskQuota(t.Context(), taskFailed, "upstream failed"))

			// 3. Query /v1/usage/receipts with tag=plan:pro and cursor pagination (limit=2)
			var allPlanProReceipts []model.UsageReceipt
			cursor := ""
			for {
				url := "/v1/usage/receipts?tag=plan:pro&limit=2"
				if cursor != "" {
					url += "&cursor=" + cursor
				}
				rec := httptest.NewRecorder()
				c, _ := gin.CreateTestContext(rec)
				c.Request = httptest.NewRequest(http.MethodGet, url, nil)
				c.Set("id", user.Id)
				c.Set("token_id", keyA.Id)
				GetV1UsageReceipts(c)
				require.Equal(t, http.StatusOK, rec.Code)

				var page struct {
					Data       []model.UsageReceipt `json:"data"`
					HasMore    bool                 `json:"has_more"`
					NextCursor string               `json:"next_cursor"`
				}
				require.NoError(t, common.Unmarshal(rec.Body.Bytes(), &page))
				allPlanProReceipts = append(allPlanProReceipts, page.Data...)
				if !page.HasMore {
					break
				}
				require.NotEmpty(t, page.NextCursor)
				cursor = page.NextCursor
			}

			// Must contain exactly: req_chat_1 (10650), req_vid_ok (25000, succeeded), req_vid_fail (0, failed).
			// Must NOT contain req_chat_2 (subplan=pro / plan=pro_plus) or req_other_key (keyB)!
			require.Len(t, allPlanProReceipts, 3)
			byReqID := make(map[string]model.UsageReceipt, 3)
			for _, r := range allPlanProReceipts {
				byReqID[r.RequestID] = r
				assert.Equal(t, keyA.Id, r.KeyID)
			}
			assert.Equal(t, int64(10650), byReqID["req_chat_1"].Quota)
			assert.Equal(t, "0.021300", byReqID["req_chat_1"].Cost.Amount)
			assert.Equal(t, "u_123", byReqID["req_chat_1"].EndUserID)
			assert.Equal(t, float64(400), byReqID["req_chat_1"].Units["cached_input_tokens"])

			assert.Equal(t, int64(25000), byReqID["req_vid_ok"].Quota)
			assert.Equal(t, "0.050000", byReqID["req_vid_ok"].Cost.Amount)
			assert.Equal(t, "succeeded", byReqID["req_vid_ok"].Status)
			assert.Equal(t, "u_456", byReqID["req_vid_ok"].EndUserID)

			assert.Equal(t, int64(0), byReqID["req_vid_fail"].Quota)
			assert.Equal(t, "0.000000", byReqID["req_vid_fail"].Cost.Amount)
			assert.Equal(t, "failed", byReqID["req_vid_fail"].Status)
			assert.Equal(t, "u_456", byReqID["req_vid_fail"].EndUserID)

			// Verify underscore escaping on tag=workspace:w_19
			{
				rec := httptest.NewRecorder()
				c, _ := gin.CreateTestContext(rec)
				c.Request = httptest.NewRequest(http.MethodGet, "/v1/usage/receipts?tag=workspace:w_19", nil)
				c.Set("id", user.Id)
				c.Set("token_id", keyA.Id)
				GetV1UsageReceipts(c)
				require.Equal(t, http.StatusOK, rec.Code)
				var page struct {
					Data []model.UsageReceipt `json:"data"`
				}
				require.NoError(t, common.Unmarshal(rec.Body.Bytes(), &page))
				require.Len(t, page.Data, 1)
				assert.Equal(t, "req_chat_1", page.Data[0].RequestID)
			}

			// 4. Query /v1/usage/summary and verify exact reconciliation with all keyA receipts!
			var sumResp struct {
				Data   []model.UsageSummaryItem `json:"data"`
				Totals model.UsageSummaryTotals `json:"totals"`
			}
			{
				rec := httptest.NewRecorder()
				c, _ := gin.CreateTestContext(rec)
				c.Request = httptest.NewRequest(http.MethodGet, "/v1/usage/summary?group_by=end_user_id", nil)
				c.Set("id", user.Id)
				c.Set("token_id", keyA.Id)
				GetV1UsageSummary(c)
				require.Equal(t, http.StatusOK, rec.Code)
				require.NoError(t, common.Unmarshal(rec.Body.Bytes(), &sumResp))
			}

			// KeyA net settled quota = 10650 (u_123) + 5000 (u_999) + 1000 ("") + 25000 + 0 (u_456) = 41650
			assert.Equal(t, 3, sumResp.Totals.EndUserCount)
			assert.Equal(t, int64(5), sumResp.Totals.RequestCount)
			assert.Equal(t, int64(41650), sumResp.Totals.Quota)

			userQuotaMap := make(map[string]int64)
			var sumOfBuckets int64
			for _, item := range sumResp.Data {
				userQuotaMap[item.EndUserID] = item.Quota
				sumOfBuckets += item.Quota
			}
			assert.Equal(t, sumResp.Totals.Quota, sumOfBuckets)
			assert.Equal(t, int64(10650), userQuotaMap["u_123"])
			assert.Equal(t, int64(25000), userQuotaMap["u_456"])
			assert.Equal(t, int64(5000), userQuotaMap["u_999"])
			assert.Equal(t, int64(1000), userQuotaMap[""])

			// 5. Verify /v1/usage/receipts/export?format=jsonl matches summary totals
			{
				common.RedisEnabled = true
				rec := httptest.NewRecorder()
				c, _ := gin.CreateTestContext(rec)
				c.Request = httptest.NewRequest(http.MethodGet, "/v1/usage/receipts/export?format=jsonl", nil)
				c.Set("id", user.Id)
				c.Set("token_id", keyA.Id)
				ExportV1UsageReceipts(c)
				common.RedisEnabled = false

				require.Equal(t, http.StatusOK, rec.Code)
				assert.Contains(t, rec.Header().Get("Content-Type"), "application/x-ndjson")
				lines := strings.Split(strings.TrimSpace(rec.Body.String()), "\n")
				require.Len(t, lines, 5)
				var exportedQuota int64
				for _, line := range lines {
					var rcpt model.UsageReceipt
					require.NoError(t, common.UnmarshalJsonStr(line, &rcpt))
					assert.Equal(t, keyA.Id, rcpt.KeyID)
					exportedQuota += rcpt.Quota
				}
				assert.Equal(t, int64(41650), exportedQuota)
			}

			// 6. Verify dashboard /api/log/self?end_user_id=u_456 and /api/log/self/attribution/summary
			{
				listed := callLogHandler(t, GetUserLogs, user.Id, common.RoleCommonUser, "end_user_id=u_456")[0]
				require.Equal(t, true, listed["success"])
				// u_456 has 4 raw log rows: task_vid_ok submit + delta, task_vid_fail submit + refund
				assert.EqualValues(t, 4, listed["data"].(map[string]any)["total"])

				dashSum := callLogHandler(t, GetUserAttributionSummary, user.Id, common.RoleCommonUser, "token_name=moss-shared&group_by=end_user_id")[0]
				require.Equal(t, true, dashSum["success"])
				totals := dashSum["data"].(map[string]any)["totals"].(map[string]any)
				assert.EqualValues(t, 41650, totals["quota"])
			}
		})
	}
}
