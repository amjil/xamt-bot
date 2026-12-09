package handlers

import (
	"fmt"
	"strings"

	"xamt-bot/internal/runtime"
	"xamt-bot/internal/xamtclient"
)

func asMap(v any) map[string]any {
	if m, ok := v.(map[string]any); ok && m != nil {
		return m
	}
	return map[string]any{}
}

func presentStr(v any) string {
	s, ok := v.(string)
	if !ok {
		return ""
	}
	return strings.TrimSpace(s)
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if v != "" {
			return v
		}
	}
	return ""
}

func extractNestedString(m map[string]any, keys ...string) string {
	cur := m
	for i, k := range keys {
		val, ok := cur[k]
		if !ok {
			return ""
		}
		if i == len(keys)-1 {
			return presentStr(val)
		}
		next, ok := val.(map[string]any)
		if !ok {
			return ""
		}
		cur = next
	}
	return ""
}

func scalarToString(v any) string {
	switch t := v.(type) {
	case string:
		return strings.TrimSpace(t)
	case float64, int, int64, bool:
		return fmt.Sprint(t)
	default:
		return ""
	}
}

func mapClientError(err error) runtime.Result {
	if apiErr, ok := xamtclient.AsAPIError(err); ok {
		if apiErr.Retryable() {
			return runtime.Result{
				Outcome:   runtime.OutcomeRetry,
				ErrorCode: string(apiErr.Kind),
				Reason:    apiErr.Error(),
				Err:       apiErr,
			}
		}
		return runtime.Result{
			Outcome:   runtime.OutcomePermanentError,
			ErrorCode: string(apiErr.Kind),
			Reason:    apiErr.Error(),
			Err:       apiErr,
		}
	}
	return runtime.Result{
		Outcome:   runtime.OutcomePermanentError,
		ErrorCode: "handler_error",
		Reason:    err.Error(),
		Err:       err,
	}
}
