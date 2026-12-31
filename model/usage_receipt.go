package model

import (
	"cmp"
	"context"
	"encoding/base64"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/shopspring/decimal"
	"gorm.io/gorm"
)

const (
	UsageReceiptBatchSize = 250
	MaxUsageReceiptsLimit = 500
	DefaultReceiptsLimit  = 100
)

type UsageReceiptCost struct {
	Amount   string `json:"amount"`
	Currency string `json:"currency"`
}

type UsageReceipt struct {
	ReceiptID       string            `json:"receipt_id"`
	RequestID       string            `json:"request_id"`
	ClientRequestID string            `json:"client_request_id,omitempty"`
	TaskID          string            `json:"task_id,omitempty"`
	KeyID           int               `json:"key_id"`
	TokenName       string            `json:"token_name,omitempty"`
	EndUserID       string            `json:"end_user_id"`
	Tags            map[string]string `json:"tags,omitempty"`
	Endpoint        string            `json:"endpoint,omitempty"`
	Model           string            `json:"model"`
	Status          string            `json:"status"`
	IsStream        bool              `json:"is_stream"`
	Units           map[string]any    `json:"units"`
	Quota           int64             `json:"quota"`
	Cost            UsageReceiptCost  `json:"cost"`
	CreatedAt       string            `json:"created_at"`
	SettledAt       string            `json:"settled_at"`
	CreatedAtUnix   int64             `json:"created_at_unix"`
	SettledAtUnix   int64             `json:"settled_at_unix"`
}

type UsageReceiptCursor struct {
	CreatedAt int64
	ID        int
	RequestID string
}

func EncodeUsageReceiptCursor(createdAt int64, id int, requestID string) string {
	raw := fmt.Sprintf("%d:%d:%s", createdAt, id, requestID)
	return base64.RawURLEncoding.EncodeToString([]byte(raw))
}

func DecodeUsageReceiptCursor(encoded string) (*UsageReceiptCursor, error) {
	if encoded == "" {
		return nil, nil
	}
	decoded, err := base64.RawURLEncoding.DecodeString(encoded)
	if err != nil {
		return nil, fmt.Errorf("invalid cursor encoding")
	}
	first, rest, ok := strings.Cut(string(decoded), ":")
	if !ok {
		return nil, fmt.Errorf("invalid cursor format")
	}
	second, reqID, ok := strings.Cut(rest, ":")
	if !ok {
		return nil, fmt.Errorf("invalid cursor format")
	}
	createdAt, err := strconv.ParseInt(first, 10, 64)
	if err != nil || createdAt <= 0 {
		return nil, fmt.Errorf("invalid cursor timestamp")
	}
	id, err := strconv.Atoi(second)
	if err != nil || id < 0 {
		return nil, fmt.Errorf("invalid cursor id")
	}
	return &UsageReceiptCursor{
		CreatedAt: createdAt,
		ID:        id,
		RequestID: reqID,
	}, nil
}

type UsageSummaryItem struct {
	Day               string           `json:"day,omitempty"`
	EndUserID         string           `json:"end_user_id"`
	RequestCount      int64            `json:"request_count"`
	InputTokens       int64            `json:"input_tokens"`
	CachedInputTokens int64            `json:"cached_input_tokens"`
	OutputTokens      int64            `json:"output_tokens"`
	Quota             int64            `json:"quota"`
	Cost              UsageReceiptCost `json:"cost"`
}

type UsageSummaryTotals struct {
	EndUserCount      int              `json:"end_user_count"`
	RequestCount      int64            `json:"request_count"`
	InputTokens       int64            `json:"input_tokens"`
	CachedInputTokens int64            `json:"cached_input_tokens"`
	OutputTokens      int64            `json:"output_tokens"`
	Quota             int64            `json:"quota"`
	Cost              UsageReceiptCost `json:"cost"`
}

type UsageSummaryResult struct {
	GroupBy []string           `json:"group_by"`
	Items   []UsageSummaryItem `json:"items"`
	Totals  UsageSummaryTotals `json:"totals"`
}

func formatQuotaUSD(quota int64) UsageReceiptCost {
	perUnit := common.QuotaPerUnit
	if perUnit <= 0 {
		perUnit = 500000
	}
	amount := decimal.NewFromInt(quota).Div(decimal.NewFromFloat(perUnit)).StringFixed(6)
	return UsageReceiptCost{
		Amount:   amount,
		Currency: "USD",
	}
}

func parseReceiptLogOther(otherStr string) map[string]any {
	if strings.TrimSpace(otherStr) == "" {
		return nil
	}
	var m map[string]any
	if err := common.UnmarshalJsonStr(otherStr, &m); err != nil {
		return nil
	}
	return m
}

func isTaskSettlementDeltaLog(other map[string]any) bool {
	if other == nil {
		return false
	}
	_, hasPre := other["pre_consumed_quota"]
	_, hasActual := other["actual_quota"]
	return hasPre && hasActual
}

func extractLogTaskID(log *Log, other map[string]any) string {
	if log.TaskId != "" {
		return log.TaskId
	}
	if other != nil {
		if tid, ok := other["task_id"].(string); ok {
			return tid
		}
	}
	return ""
}

func toInt64Metric(v any) (int64, bool) {
	switch typed := v.(type) {
	case float64:
		return int64(typed), true
	case int:
		return int64(typed), true
	case int64:
		return typed, true
	default:
		return 0, false
	}
}

type taskFallbackLedger struct {
	NetQuota  int64
	MaxTime   int64
	HasRefund bool
}

func fetchTasksAndFallbacks(ctx context.Context, userId int, taskIDs []string) (map[string]*Task, map[string]taskFallbackLedger, error) {
	taskMap := make(map[string]*Task, len(taskIDs))
	if len(taskIDs) == 0 {
		return taskMap, nil, nil
	}
	var tasks []*Task
	tx := DB.WithContext(ctx).Where("task_id IN ?", taskIDs)
	if userId > 0 {
		tx = tx.Where("user_id = ?", userId)
	}
	if err := tx.Find(&tasks).Error; err != nil {
		return nil, nil, err
	}
	for _, t := range tasks {
		taskMap[t.TaskID] = t
	}

	var missingIDs []string
	for _, id := range taskIDs {
		if _, ok := taskMap[id]; !ok {
			missingIDs = append(missingIDs, id)
		}
	}
	if len(missingIDs) == 0 {
		return taskMap, nil, nil
	}

	var relatedLogs []Log
	logTx := LOG_DB.WithContext(ctx).
		Select("task_id, type, quota, created_at").
		Where("task_id IN ? AND type IN ?", missingIDs, []int{LogTypeConsume, LogTypeRefund})
	if userId > 0 {
		logTx = logTx.Where("user_id = ?", userId)
	}
	if err := logTx.Find(&relatedLogs).Error; err != nil {
		return nil, nil, err
	}
	fallbacks := make(map[string]taskFallbackLedger, len(missingIDs))
	for i := range relatedLogs {
		row := &relatedLogs[i]
		entry := fallbacks[row.TaskId]
		if row.Type == LogTypeConsume {
			entry.NetQuota += int64(row.Quota)
		} else if row.Type == LogTypeRefund {
			entry.NetQuota -= int64(row.Quota)
			entry.HasRefund = true
		}
		if row.CreatedAt > entry.MaxTime {
			entry.MaxTime = row.CreatedAt
		}
		fallbacks[row.TaskId] = entry
	}
	return taskMap, fallbacks, nil
}

func buildReceiptFromLog(log *Log, other map[string]any, taskMap map[string]*Task, fallbacks map[string]taskFallbackLedger, includePending bool) (UsageReceipt, bool) {
	if isTaskSettlementDeltaLog(other) {
		return UsageReceipt{}, false
	}

	taskID := extractLogTaskID(log, other)
	status := "succeeded"
	quota := int64(log.Quota)
	createdUnix := log.CreatedAt
	settledUnix := log.CreatedAt

	units := map[string]any{
		"input_tokens":  log.PromptTokens,
		"output_tokens": log.CompletionTokens,
	}
	if other != nil {
		if cached, ok := toInt64Metric(other["cache_tokens"]); ok && cached > 0 {
			units["cached_input_tokens"] = cached
		} else {
			units["cached_input_tokens"] = int64(0)
		}
		if cacheWrite, ok := toInt64Metric(other["cache_write_tokens"]); ok && cacheWrite > 0 {
			units["cache_creation_tokens"] = cacheWrite
		} else if cacheCreate, ok := toInt64Metric(other["cache_creation_tokens"]); ok && cacheCreate > 0 {
			units["cache_creation_tokens"] = cacheCreate
		}
		if imgCount, ok := toInt64Metric(other["image_count"]); ok && imgCount > 0 {
			units["image_count"] = imgCount
		}
		if facts, ok := other["usage_facts"].(map[string]any); ok {
			for k, v := range facts {
				units[k] = v
			}
		}
	} else {
		units["cached_input_tokens"] = int64(0)
	}

	if taskID != "" {
		if task, ok := taskMap[taskID]; ok {
			switch task.Status {
			case TaskStatusSuccess:
				status = "succeeded"
				quota = int64(max(task.Quota, 0))
				if task.FinishTime > 0 {
					settledUnix = task.FinishTime
				} else if task.UpdatedAt > 0 {
					settledUnix = task.UpdatedAt
				}
			case TaskStatusFailure:
				status = "failed"
				quota = int64(max(task.Quota, 0))
				if task.FinishTime > 0 {
					settledUnix = task.FinishTime
				} else if task.UpdatedAt > 0 {
					settledUnix = task.UpdatedAt
				}
			default:
				if !includePending {
					return UsageReceipt{}, false
				}
				status = "running"
				quota = int64(max(task.Quota, 0))
			}
			if bc := task.PrivateData.BillingContext; bc != nil && bc.TieredSnapshot != nil {
				for k, v := range bc.TieredSnapshot.UsageFacts {
					units[k] = v
				}
			}
		} else if fb, ok := fallbacks[taskID]; ok {
			quota = max(fb.NetQuota, 0)
			if fb.MaxTime > settledUnix {
				settledUnix = fb.MaxTime
			}
			if fb.HasRefund && quota == 0 {
				status = "failed"
			}
		}
	}

	endpoint := ""
	if other != nil {
		if p, ok := other["request_path"].(string); ok {
			endpoint = p
		}
	}

	tags := common.ParseStoredRequestTags(log.RequestTags)
	if len(tags) == 0 && other != nil {
		if rawTags, ok := other["tags"].(map[string]any); ok && len(rawTags) > 0 {
			tags = make(map[string]string, len(rawTags))
			for k, v := range rawTags {
				if strVal, ok := v.(string); ok {
					tags[k] = strVal
				}
			}
		}
	}

	receiptID := "rcpt_" + strconv.Itoa(log.Id)
	if log.Id == 0 && log.RequestId != "" {
		receiptID = "rcpt_" + log.RequestId
	}

	return UsageReceipt{
		ReceiptID:       receiptID,
		RequestID:       log.RequestId,
		ClientRequestID: log.ClientRequestId,
		TaskID:          taskID,
		KeyID:           log.TokenId,
		TokenName:       log.TokenName,
		EndUserID:       log.EndUserId,
		Tags:            tags,
		Endpoint:        endpoint,
		Model:           log.ModelName,
		Status:          status,
		IsStream:        log.IsStream,
		Units:           units,
		Quota:           quota,
		Cost:            formatQuotaUSD(quota),
		CreatedAt:       time.Unix(createdUnix, 0).UTC().Format(time.RFC3339),
		SettledAt:       time.Unix(settledUnix, 0).UTC().Format(time.RFC3339),
		CreatedAtUnix:   createdUnix,
		SettledAtUnix:   settledUnix,
	}, true
}

func baseReceiptLogQuery(ctx context.Context, userId int, filter LogFilter) (*gorm.DB, error) {
	filter.Type = LogTypeConsume
	tx := LOG_DB.WithContext(ctx).Model(&Log{})
	if userId > 0 {
		tx = tx.Where("logs.user_id = ?", userId)
	}
	return filter.apply(tx)
}

func applyReceiptCursor(tx *gorm.DB, cur *UsageReceiptCursor) *gorm.DB {
	if cur == nil {
		return tx
	}
	if common.UsingLogDatabase(common.DatabaseTypeClickHouse) {
		return tx.Where("(logs.created_at < ? OR (logs.created_at = ? AND logs.request_id < ?))",
			cur.CreatedAt, cur.CreatedAt, cur.RequestID)
	}
	return tx.Where("(logs.created_at < ? OR (logs.created_at = ? AND logs.id < ?))",
		cur.CreatedAt, cur.CreatedAt, cur.ID)
}

func receiptLogOrder() string {
	if common.UsingLogDatabase(common.DatabaseTypeClickHouse) {
		return clickHouseLogOrder("logs.")
	}
	return "logs.created_at desc, logs.id desc"
}

func convertLogBatchToReceipts(ctx context.Context, userId int, batch []Log, includePending bool) ([]UsageReceipt, []UsageReceiptCursor, error) {
	if len(batch) == 0 {
		return nil, nil, nil
	}
	others := make([]map[string]any, len(batch))
	taskIDSet := make(map[string]struct{})
	var taskIDs []string
	for i := range batch {
		others[i] = parseReceiptLogOther(batch[i].Other)
		if isTaskSettlementDeltaLog(others[i]) {
			continue
		}
		if tid := extractLogTaskID(&batch[i], others[i]); tid != "" {
			if _, seen := taskIDSet[tid]; !seen {
				taskIDSet[tid] = struct{}{}
				taskIDs = append(taskIDs, tid)
			}
		}
	}

	taskMap, fallbacks, err := fetchTasksAndFallbacks(ctx, userId, taskIDs)
	if err != nil {
		return nil, nil, err
	}

	receipts := make([]UsageReceipt, 0, len(batch))
	cursors := make([]UsageReceiptCursor, 0, len(batch))
	for i := range batch {
		receipt, keep := buildReceiptFromLog(&batch[i], others[i], taskMap, fallbacks, includePending)
		if !keep {
			continue
		}
		receipts = append(receipts, receipt)
		cursors = append(cursors, UsageReceiptCursor{
			CreatedAt: batch[i].CreatedAt,
			ID:        batch[i].Id,
			RequestID: batch[i].RequestId,
		})
	}
	return receipts, cursors, nil
}

// QueryUsageReceipts fetches a cursor-paginated page of settled usage receipts.
func QueryUsageReceipts(ctx context.Context, userId int, filter LogFilter, cursor *UsageReceiptCursor, limit int, includePending bool) ([]UsageReceipt, string, bool, error) {
	if limit <= 0 {
		limit = DefaultReceiptsLimit
	}
	if limit > MaxUsageReceiptsLimit {
		limit = MaxUsageReceiptsLimit
	}

	collected := make([]UsageReceipt, 0, limit+1)
	collectedCursors := make([]UsageReceiptCursor, 0, limit+1)
	activeCursor := cursor
	fetchSize := max(limit+1, 64)
	order := receiptLogOrder()

	for len(collected) <= limit {
		tx, err := baseReceiptLogQuery(ctx, userId, filter)
		if err != nil {
			return nil, "", false, err
		}
		tx = applyReceiptCursor(tx, activeCursor)
		var batch []Log
		if err := tx.Order(order).Limit(fetchSize).Find(&batch).Error; err != nil {
			return nil, "", false, err
		}
		if len(batch) == 0 {
			break
		}
		receipts, cursors, err := convertLogBatchToReceipts(ctx, userId, batch, includePending)
		if err != nil {
			return nil, "", false, err
		}
		collected = append(collected, receipts...)
		collectedCursors = append(collectedCursors, cursors...)

		if len(batch) < fetchSize {
			break
		}
		lastRow := batch[len(batch)-1]
		activeCursor = &UsageReceiptCursor{
			CreatedAt: lastRow.CreatedAt,
			ID:        lastRow.Id,
			RequestID: lastRow.RequestId,
		}
	}

	hasMore := len(collected) > limit
	nextCursor := ""
	if hasMore {
		collected = collected[:limit]
		lastCur := collectedCursors[limit-1]
		nextCursor = EncodeUsageReceiptCursor(lastCur.CreatedAt, lastCur.ID, lastCur.RequestID)
	}
	return collected, nextCursor, hasMore, nil
}

// StreamUsageReceipts streams settled usage receipts in deterministic order
// using bounded batch queries so memory usage remains constant.
func StreamUsageReceipts(ctx context.Context, userId int, filter LogFilter, includePending bool, fn func(UsageReceipt) error) error {
	var activeCursor *UsageReceiptCursor
	order := receiptLogOrder()

	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		tx, err := baseReceiptLogQuery(ctx, userId, filter)
		if err != nil {
			return err
		}
		tx = applyReceiptCursor(tx, activeCursor)
		var batch []Log
		if err := tx.Order(order).Limit(UsageReceiptBatchSize).Find(&batch).Error; err != nil {
			return err
		}
		if len(batch) == 0 {
			return nil
		}
		receipts, _, err := convertLogBatchToReceipts(ctx, userId, batch, includePending)
		if err != nil {
			return err
		}
		for i := range receipts {
			if err := fn(receipts[i]); err != nil {
				return err
			}
		}
		if len(batch) < UsageReceiptBatchSize {
			return nil
		}
		lastRow := batch[len(batch)-1]
		activeCursor = &UsageReceiptCursor{
			CreatedAt: lastRow.CreatedAt,
			ID:        lastRow.Id,
			RequestID: lastRow.RequestId,
		}
	}
}

// QueryUsageSummary aggregates settled receipts by end_user_id (and optionally
// calendar day in loc), guaranteeing exact reconciliation with receipts.
func QueryUsageSummary(ctx context.Context, userId int, filter LogFilter, groupByDay bool, loc *time.Location) (*UsageSummaryResult, error) {
	if loc == nil {
		loc = time.UTC
	}
	type bucketKey struct {
		day       string
		endUserID string
	}
	type bucketAcc struct {
		requestCount      int64
		inputTokens       int64
		cachedInputTokens int64
		outputTokens      int64
		quota             int64
	}

	buckets := make(map[bucketKey]*bucketAcc)
	distinctEndUsers := make(map[string]struct{})
	var totals UsageSummaryTotals

	err := StreamUsageReceipts(ctx, userId, filter, false, func(rcpt UsageReceipt) error {
		day := ""
		if groupByDay {
			day = time.Unix(rcpt.CreatedAtUnix, 0).In(loc).Format("2006-01-02")
		}
		key := bucketKey{day: day, endUserID: rcpt.EndUserID}
		acc := buckets[key]
		if acc == nil {
			acc = &bucketAcc{}
			buckets[key] = acc
		}
		inputTok, _ := toInt64Metric(rcpt.Units["input_tokens"])
		cachedTok, _ := toInt64Metric(rcpt.Units["cached_input_tokens"])
		outputTok, _ := toInt64Metric(rcpt.Units["output_tokens"])

		acc.requestCount++
		acc.inputTokens += inputTok
		acc.cachedInputTokens += cachedTok
		acc.outputTokens += outputTok
		acc.quota += rcpt.Quota

		if rcpt.EndUserID != "" {
			distinctEndUsers[rcpt.EndUserID] = struct{}{}
		}
		totals.RequestCount++
		totals.InputTokens += inputTok
		totals.CachedInputTokens += cachedTok
		totals.OutputTokens += outputTok
		totals.Quota += rcpt.Quota
		return nil
	})
	if err != nil {
		return nil, err
	}

	items := make([]UsageSummaryItem, 0, len(buckets))
	for k, acc := range buckets {
		items = append(items, UsageSummaryItem{
			Day:               k.day,
			EndUserID:         k.endUserID,
			RequestCount:      acc.requestCount,
			InputTokens:       acc.inputTokens,
			CachedInputTokens: acc.cachedInputTokens,
			OutputTokens:      acc.outputTokens,
			Quota:             acc.quota,
			Cost:              formatQuotaUSD(acc.quota),
		})
	}

	slices.SortFunc(items, func(a, b UsageSummaryItem) int {
		if groupByDay {
			if c := cmp.Compare(b.Day, a.Day); c != 0 {
				return c
			}
		}
		if c := cmp.Compare(b.Quota, a.Quota); c != 0 {
			return c
		}
		return cmp.Compare(a.EndUserID, b.EndUserID)
	})

	groupBy := []string{"end_user_id"}
	if groupByDay {
		groupBy = []string{"end_user_id", "day"}
	}
	totals.EndUserCount = len(distinctEndUsers)
	totals.Cost = formatQuotaUSD(totals.Quota)

	return &UsageSummaryResult{
		GroupBy: groupBy,
		Items:   items,
		Totals:  totals,
	}, nil
}
