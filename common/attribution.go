package common

import (
	"context"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strings"

	"github.com/gin-gonic/gin"
)

const (
	HeaderEndUserID       = "X-End-User-ID"
	HeaderRequestTags     = "X-Request-Tags"
	HeaderClientRequestID = "X-Client-Request-ID"

	MaxEndUserIDLen          = 128
	MaxClientRequestIDLen    = 128
	MaxRequestTagCount       = 16
	MaxRequestTagKeyLen      = 64
	MaxRequestTagValueLen    = 128
	MaxRequestTagsEncodedLen = 1024

	ErrCodeEndUserIDInvalid       = "end_user_id_invalid"
	ErrCodeRequestTagsInvalid     = "request_tags_invalid"
	ErrCodeClientRequestIDInvalid = "client_request_id_invalid"
)

type requestAttributionContextKey struct{}

const ginRequestAttributionKey = "request_attribution"

// RequestAttribution holds caller-supplied per-request end-user attribution
// fields parsed at the gateway edge.
type RequestAttribution struct {
	EndUserID       string            `json:"end_user_id,omitempty"`
	ClientRequestID string            `json:"client_request_id,omitempty"`
	Tags            map[string]string `json:"tags,omitempty"`
	EncodedTags     string            `json:"-"`
}

func (a RequestAttribution) IsEmpty() bool {
	return a.EndUserID == "" && a.ClientRequestID == "" && len(a.Tags) == 0
}

func (a RequestAttribution) CloneTags() map[string]string {
	if len(a.Tags) == 0 {
		return nil
	}
	cloned := make(map[string]string, len(a.Tags))
	maps.Copy(cloned, a.Tags)
	return cloned
}

type AttributionValidationError struct {
	Code    string
	Message string
}

func (e *AttributionValidationError) Error() string {
	if e == nil {
		return ""
	}
	return e.Message
}

// ValidateAttributionIdentifier validates an opaque attribution identifier
// (end_user_id, client_request_id, or tag value): 1..maxLen ASCII characters
// from [A-Za-z0-9._:-].
func ValidateAttributionIdentifier(val string, maxLen int) bool {
	if len(val) == 0 || len(val) > maxLen {
		return false
	}
	for i := range len(val) {
		ch := val[i]
		if (ch >= 'A' && ch <= 'Z') ||
			(ch >= 'a' && ch <= 'z') ||
			(ch >= '0' && ch <= '9') ||
			ch == '.' || ch == '_' || ch == ':' || ch == '-' {
			continue
		}
		return false
	}
	return true
}

// ValidateRequestTagKey validates a request tag key: 1..MaxRequestTagKeyLen
// ASCII characters from [A-Za-z0-9._-]. Colon is excluded so "tag=key:value"
// query filters remain unambiguous.
func ValidateRequestTagKey(key string) bool {
	if len(key) == 0 || len(key) > MaxRequestTagKeyLen {
		return false
	}
	for i := range len(key) {
		ch := key[i]
		if (ch >= 'A' && ch <= 'Z') ||
			(ch >= 'a' && ch <= 'z') ||
			(ch >= '0' && ch <= '9') ||
			ch == '.' || ch == '_' || ch == '-' {
			continue
		}
		return false
	}
	return true
}

// FormatRequestTags serializes a tag map into canonical key-sorted
// "k1=v1;k2=v2" representation for storage and deterministic matching.
func FormatRequestTags(tags map[string]string) string {
	if len(tags) == 0 {
		return ""
	}
	keys := make([]string, 0, len(tags))
	for k := range tags {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	var b strings.Builder
	for i, k := range keys {
		if i > 0 {
			b.WriteByte(';')
		}
		b.WriteString(k)
		b.WriteByte('=')
		b.WriteString(tags[k])
	}
	return b.String()
}

// ParseStoredRequestTags decodes canonical "k1=v1;k2=v2" tags stored on a Log.
func ParseStoredRequestTags(encoded string) map[string]string {
	if encoded == "" {
		return nil
	}
	var result map[string]string
	for part := range strings.SplitSeq(encoded, ";") {
		k, v, ok := strings.Cut(part, "=")
		if !ok || k == "" || v == "" {
			continue
		}
		if result == nil {
			result = make(map[string]string)
		}
		result[k] = v
	}
	return result
}

// ParseTagFilterParam parses a query filter of the form "key:value" (or
// "key=value") and validates both parts.
func ParseTagFilterParam(raw string) (string, string, error) {
	key, val, ok := strings.Cut(raw, ":")
	if !ok {
		key, val, ok = strings.Cut(raw, "=")
	}
	if !ok || !ValidateRequestTagKey(key) || !ValidateAttributionIdentifier(val, MaxRequestTagValueLen) {
		return "", "", fmt.Errorf("invalid tag filter %q: expected key:value", raw)
	}
	return key, val, nil
}

// ParseRequestAttributionHeaders parses and strictly validates X-End-User-ID,
// X-Request-Tags, and X-Client-Request-ID. Any present header that is empty,
// repeated (for single-valued IDs), malformed, or oversized returns a specific
// validation error instead of being silently dropped.
func ParseRequestAttributionHeaders(header http.Header) (RequestAttribution, *AttributionValidationError) {
	var attr RequestAttribution
	if len(header) == 0 {
		return attr, nil
	}

	if vals, present := header[http.CanonicalHeaderKey(HeaderEndUserID)]; present {
		if len(vals) != 1 || !ValidateAttributionIdentifier(vals[0], MaxEndUserIDLen) {
			return RequestAttribution{}, &AttributionValidationError{
				Code:    ErrCodeEndUserIDInvalid,
				Message: "Invalid X-End-User-ID: must be 1..128 characters in [A-Za-z0-9._:-]",
			}
		}
		attr.EndUserID = vals[0]
	}

	if vals, present := header[http.CanonicalHeaderKey(HeaderClientRequestID)]; present {
		if len(vals) != 1 || !ValidateAttributionIdentifier(vals[0], MaxClientRequestIDLen) {
			return RequestAttribution{}, &AttributionValidationError{
				Code:    ErrCodeClientRequestIDInvalid,
				Message: "Invalid X-Client-Request-ID: must be 1..128 characters in [A-Za-z0-9._:-]",
			}
		}
		attr.ClientRequestID = vals[0]
	}

	if vals, present := header[http.CanonicalHeaderKey(HeaderRequestTags)]; present {
		if len(vals) == 0 {
			return RequestAttribution{}, &AttributionValidationError{
				Code:    ErrCodeRequestTagsInvalid,
				Message: "Invalid X-Request-Tags: header value must not be empty",
			}
		}
		tags := make(map[string]string)
		for _, rawLine := range vals {
			if rawLine == "" {
				return RequestAttribution{}, &AttributionValidationError{
					Code:    ErrCodeRequestTagsInvalid,
					Message: "Invalid X-Request-Tags: header value must not be empty",
				}
			}
			for segment := range strings.SplitSeq(rawLine, ";") {
				segment = strings.TrimPrefix(segment, " ")
				segment = strings.TrimPrefix(segment, "\t")
				if segment == "" {
					return RequestAttribution{}, &AttributionValidationError{
						Code:    ErrCodeRequestTagsInvalid,
						Message: "Invalid X-Request-Tags: empty tag segment",
					}
				}
				key, val, ok := strings.Cut(segment, "=")
				if !ok || !ValidateRequestTagKey(key) || !ValidateAttributionIdentifier(val, MaxRequestTagValueLen) {
					return RequestAttribution{}, &AttributionValidationError{
						Code:    ErrCodeRequestTagsInvalid,
						Message: "Invalid X-Request-Tags: expected key=value with valid characters and lengths",
					}
				}
				if _, dup := tags[key]; dup {
					return RequestAttribution{}, &AttributionValidationError{
						Code:    ErrCodeRequestTagsInvalid,
						Message: fmt.Sprintf("Invalid X-Request-Tags: duplicate tag key %q", key),
					}
				}
				tags[key] = val
				if len(tags) > MaxRequestTagCount {
					return RequestAttribution{}, &AttributionValidationError{
						Code:    ErrCodeRequestTagsInvalid,
						Message: fmt.Sprintf("Invalid X-Request-Tags: at most %d tags are allowed", MaxRequestTagCount),
					}
				}
			}
		}
		encoded := FormatRequestTags(tags)
		if len(encoded) > MaxRequestTagsEncodedLen {
			return RequestAttribution{}, &AttributionValidationError{
				Code:    ErrCodeRequestTagsInvalid,
				Message: fmt.Sprintf("Invalid X-Request-Tags: total encoded length exceeds %d characters", MaxRequestTagsEncodedLen),
			}
		}
		attr.Tags = tags
		attr.EncodedTags = encoded
	}

	return attr, nil
}

func SetRequestAttribution(c *gin.Context, attr RequestAttribution) {
	if c == nil {
		return
	}
	c.Set(ginRequestAttributionKey, attr)
	if c.Request != nil {
		ctx := context.WithValue(c.Request.Context(), requestAttributionContextKey{}, attr)
		c.Request = c.Request.WithContext(ctx)
	}
}

func GetRequestAttribution(c *gin.Context) RequestAttribution {
	if c == nil {
		return RequestAttribution{}
	}
	if v, ok := c.Get(ginRequestAttributionKey); ok {
		if attr, ok := v.(RequestAttribution); ok {
			return attr
		}
	}
	if c.Request != nil {
		if attr, ok := c.Request.Context().Value(requestAttributionContextKey{}).(RequestAttribution); ok {
			return attr
		}
	}
	return RequestAttribution{}
}

func HasRequestAttributionInContext(c *gin.Context) (RequestAttribution, bool) {
	if c == nil {
		return RequestAttribution{}, false
	}
	if v, ok := c.Get(ginRequestAttributionKey); ok {
		if attr, ok := v.(RequestAttribution); ok {
			return attr, true
		}
	}
	if c.Request != nil {
		if attr, ok := c.Request.Context().Value(requestAttributionContextKey{}).(RequestAttribution); ok {
			return attr, true
		}
	}
	return RequestAttribution{}, false
}

func EchoAttributionHeaders(c *gin.Context, endUserID, clientRequestID string) {
	if c == nil {
		return
	}
	if endUserID != "" {
		c.Header(HeaderEndUserID, endUserID)
	}
	if clientRequestID != "" {
		c.Header(HeaderClientRequestID, clientRequestID)
	}
}

func StripAttributionRequestHeaders(header http.Header) {
	if len(header) == 0 {
		return
	}
	header.Del(HeaderEndUserID)
	header.Del(HeaderRequestTags)
	header.Del(HeaderClientRequestID)
}
