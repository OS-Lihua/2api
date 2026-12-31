package controller

import (
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/gin-gonic/gin"
)

func respondUsageAPIError(c *gin.Context, status int, code, message string) {
	c.JSON(status, gin.H{
		"error": gin.H{
			"message": common.MessageWithRequestId(message, c.GetString(common.RequestIdKey)),
			"type":    "invalid_request_error",
			"code":    code,
		},
	})
}

func parseFlexibleTimestamp(raw string, isEndOfDay bool) (int64, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return 0, nil
	}
	if ts, err := strconv.ParseInt(raw, 10, 64); err == nil {
		if ts < 0 {
			return 0, fmt.Errorf("timestamp must be non-negative")
		}
		return ts, nil
	}
	if t, err := time.Parse(time.RFC3339, raw); err == nil {
		return t.Unix(), nil
	}
	if t, err := time.Parse("2006-01-02", raw); err == nil {
		if isEndOfDay {
			return t.Add(24*time.Hour - time.Second).Unix(), nil
		}
		return t.Unix(), nil
	}
	return 0, fmt.Errorf("invalid timestamp %q: expected Unix seconds, RFC3339, or YYYY-MM-DD", raw)
}

func parseTagFiltersFromQuery(c *gin.Context) ([]model.LogTagFilter, error) {
	rawTags := c.QueryArray("tag")
	if len(rawTags) == 0 {
		return nil, nil
	}
	var tags []model.LogTagFilter
	for _, entry := range rawTags {
		entry = strings.TrimSpace(entry)
		if entry == "" {
			continue
		}
		for segment := range strings.SplitSeq(entry, ";") {
			segment = strings.TrimSpace(segment)
			if segment == "" {
				continue
			}
			key, val, err := common.ParseTagFilterParam(segment)
			if err != nil {
				return nil, err
			}
			tags = append(tags, model.LogTagFilter{Key: key, Value: val})
			if len(tags) > common.MaxRequestTagCount {
				return nil, fmt.Errorf("too many tag filters")
			}
		}
	}
	return tags, nil
}

func buildV1UsageFilter(c *gin.Context) (model.LogFilter, bool) {
	tokenId := c.GetInt("token_id")
	if tokenId <= 0 {
		respondUsageAPIError(c, http.StatusUnauthorized, "invalid_api_key", "Invalid API key")
		return model.LogFilter{}, false
	}

	startRaw := c.Query("start")
	if startRaw == "" {
		startRaw = c.Query("start_timestamp")
	}
	endRaw := c.Query("end")
	if endRaw == "" {
		endRaw = c.Query("end_timestamp")
	}

	startTS, err := parseFlexibleTimestamp(startRaw, false)
	if err != nil {
		respondUsageAPIError(c, http.StatusBadRequest, "invalid_time_range", err.Error())
		return model.LogFilter{}, false
	}
	endTS, err := parseFlexibleTimestamp(endRaw, true)
	if err != nil {
		respondUsageAPIError(c, http.StatusBadRequest, "invalid_time_range", err.Error())
		return model.LogFilter{}, false
	}
	if startTS != 0 && endTS != 0 && endTS < startTS {
		respondUsageAPIError(c, http.StatusBadRequest, "invalid_time_range", "end must be greater than or equal to start")
		return model.LogFilter{}, false
	}
	boundedStart, rangeErr := limitLogTimeRange(startTS, endTS)
	if rangeErr != nil {
		respondUsageAPIError(c, http.StatusBadRequest, "invalid_time_range", rangeErr.Error())
		return model.LogFilter{}, false
	}

	endUserID := c.Query("end_user_id")
	if endUserID != "" && !common.ValidateAttributionIdentifier(endUserID, common.MaxEndUserIDLen) {
		respondUsageAPIError(c, http.StatusBadRequest, common.ErrCodeEndUserIDInvalid, "Invalid end_user_id filter")
		return model.LogFilter{}, false
	}
	clientReqID := c.Query("client_request_id")
	if clientReqID != "" && !common.ValidateAttributionIdentifier(clientReqID, common.MaxClientRequestIDLen) {
		respondUsageAPIError(c, http.StatusBadRequest, common.ErrCodeClientRequestIDInvalid, "Invalid client_request_id filter")
		return model.LogFilter{}, false
	}

	tags, tagErr := parseTagFiltersFromQuery(c)
	if tagErr != nil {
		respondUsageAPIError(c, http.StatusBadRequest, common.ErrCodeRequestTagsInvalid, tagErr.Error())
		return model.LogFilter{}, false
	}

	modelName := c.Query("model")
	if modelName == "" {
		modelName = c.Query("model_name")
	}

	return model.LogFilter{
		TokenId:         tokenId,
		StartTimestamp:  boundedStart,
		EndTimestamp:    endTS,
		ModelName:       modelName,
		RequestId:       c.Query("request_id"),
		EndUserId:       endUserID,
		ClientRequestId: clientReqID,
		Tags:            tags,
	}, true
}

// GetV1UsageReceipts serves GET /v1/usage/receipts scoped to the caller's API key.
func GetV1UsageReceipts(c *gin.Context) {
	filter, ok := buildV1UsageFilter(c)
	if !ok {
		return
	}

	limit := model.DefaultReceiptsLimit
	if rawLimit := strings.TrimSpace(c.Query("limit")); rawLimit != "" {
		parsedLimit, err := strconv.Atoi(rawLimit)
		if err != nil || parsedLimit <= 0 || parsedLimit > model.MaxUsageReceiptsLimit {
			respondUsageAPIError(c, http.StatusBadRequest, "invalid_limit", fmt.Sprintf("limit must be an integer between 1 and %d", model.MaxUsageReceiptsLimit))
			return
		}
		limit = parsedLimit
	}

	cursor, err := model.DecodeUsageReceiptCursor(strings.TrimSpace(c.Query("cursor")))
	if err != nil {
		respondUsageAPIError(c, http.StatusBadRequest, "invalid_cursor", err.Error())
		return
	}

	includePending := c.Query("include_pending") == "true"
	receipts, nextCursor, hasMore, err := model.QueryUsageReceipts(
		c.Request.Context(),
		c.GetInt("id"),
		filter,
		cursor,
		limit,
		includePending,
	)
	if err != nil {
		respondUsageAPIError(c, http.StatusInternalServerError, "internal_error", "Failed to query usage receipts")
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"object":      "list",
		"data":        receipts,
		"has_more":    hasMore,
		"next_cursor": nextCursor,
	})
}

func parseSummaryGroupByAndTimezone(c *gin.Context) (bool, *time.Location, error) {
	groupByDay := true
	if rawGroupBy := strings.TrimSpace(c.Query("group_by")); rawGroupBy != "" {
		hasEndUser := false
		hasDay := false
		for part := range strings.SplitSeq(rawGroupBy, ",") {
			switch strings.TrimSpace(part) {
			case "end_user_id":
				hasEndUser = true
			case "day":
				hasDay = true
			default:
				return false, nil, fmt.Errorf("unsupported group_by dimension %q: allowed values are end_user_id and day", part)
			}
		}
		if !hasEndUser {
			return false, nil, fmt.Errorf("group_by must include end_user_id")
		}
		groupByDay = hasDay
	}

	loc := time.UTC
	if rawTZ := strings.TrimSpace(c.Query("tz")); rawTZ != "" {
		loaded, err := time.LoadLocation(rawTZ)
		if err != nil {
			return false, nil, fmt.Errorf("invalid timezone %q", rawTZ)
		}
		loc = loaded
	}
	return groupByDay, loc, nil
}

// GetV1UsageSummary serves GET /v1/usage/summary scoped to the caller's API key.
func GetV1UsageSummary(c *gin.Context) {
	filter, ok := buildV1UsageFilter(c)
	if !ok {
		return
	}
	groupByDay, loc, err := parseSummaryGroupByAndTimezone(c)
	if err != nil {
		respondUsageAPIError(c, http.StatusBadRequest, "invalid_request", err.Error())
		return
	}

	summary, err := model.QueryUsageSummary(c.Request.Context(), c.GetInt("id"), filter, groupByDay, loc)
	if err != nil {
		respondUsageAPIError(c, http.StatusInternalServerError, "internal_error", "Failed to query usage summary")
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"object":   "usage.summary",
		"group_by": summary.GroupBy,
		"data":     summary.Items,
		"totals":   summary.Totals,
	})
}

// ExportV1UsageReceipts serves GET /v1/usage/receipts/export?format=jsonl scoped to the caller's API key.
func ExportV1UsageReceipts(c *gin.Context) {
	filter, ok := buildV1UsageFilter(c)
	if !ok {
		return
	}
	if format := strings.TrimSpace(c.Query("format")); format != "" && format != "jsonl" && format != "ndjson" {
		respondUsageAPIError(c, http.StatusBadRequest, "invalid_format", "format must be jsonl")
		return
	}

	userId := c.GetInt("id")
	if !operation_setting.GetLogSetting().UserExportEnabled {
		respondUsageAPIError(c, http.StatusForbidden, "export_disabled", "Usage receipt export is disabled")
		return
	}
	release, acquired, err := service.AcquireLogExportLock(userId)
	if err != nil {
		respondUsageAPIError(c, http.StatusInternalServerError, "internal_error", "Failed to start receipt export")
		return
	}
	if !acquired {
		respondUsageAPIError(c, http.StatusTooManyRequests, "export_in_progress", "Another export is currently running")
		return
	}
	defer release()

	c.Header("Content-Type", "application/x-ndjson; charset=utf-8")
	c.Header("Cache-Control", "no-store")
	c.Header("X-Accel-Buffering", "no")
	c.Status(http.StatusOK)

	includePending := c.Query("include_pending") == "true"
	ctx := c.Request.Context()
	err = model.StreamUsageReceipts(ctx, userId, filter, includePending, func(rcpt model.UsageReceipt) error {
		line, marshalErr := common.Marshal(rcpt)
		if marshalErr != nil {
			return marshalErr
		}
		_, writeErr := c.Writer.Write(append(line, '\n'))
		return writeErr
	})
	if err != nil && ctx.Err() == nil {
		common.SysError(common.LogText("failed to export usage receipts: %s", err.Error()))
	}
}

// GetAllAttributionSummary serves GET /api/log/attribution/summary for admins.
func GetAllAttributionSummary(c *gin.Context) {
	queryDashboardAttributionSummary(c, true)
}

// GetUserAttributionSummary serves GET /api/log/self/attribution/summary for console users and PATs.
func GetUserAttributionSummary(c *gin.Context) {
	queryDashboardAttributionSummary(c, false)
}

func queryDashboardAttributionSummary(c *gin.Context, all bool) {
	filter, err := logFilterFromQuery(c, all)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	if !all && c.GetInt("role") < common.RoleAdminUser {
		startTimestamp, rangeErr := limitLogTimeRange(filter.StartTimestamp, filter.EndTimestamp)
		if rangeErr != nil {
			common.ApiError(c, rangeErr)
			return
		}
		filter.StartTimestamp = startTimestamp
	}
	groupByDay, loc, err := parseSummaryGroupByAndTimezone(c)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	userId := 0
	if !all {
		userId = c.GetInt("id")
	}
	summary, err := model.QueryUsageSummary(c.Request.Context(), userId, filter, groupByDay, loc)
	if err != nil {
		common.SysError(common.LogText("failed to query attribution summary: %s", err.Error()))
		common.ApiErrorT(c, "Failed to query statistics")
		return
	}
	common.ApiSuccess(c, summary)
}
