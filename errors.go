package copilot

import (
	"errors"
	"strings"
	"time"

	sdk "github.com/microsoft/copilot-sdk/go/v2"
	"github.com/microsoft/copilot-sdk/go/v2/rpc"
	"go.laravel.com/ai"
)

// convertSessionError maps a session.error event to the Laravel AI
// error types, so failover chains react the same as with built-in
// providers.
func convertSessionError(d *rpc.SessionErrorData) error {
	code := ""
	if d.ErrorCode != nil {
		code = *d.ErrorCode
	}
	switch {
	case d.ErrorType == "rate_limit" || strings.Contains(code, "rate_limited"):
		e := &ai.RateLimitedError{Provider: "copilot", Message: d.Message}
		if d.RetryAfterSeconds != nil && *d.RetryAfterSeconds > 0 {
			e.RetryAfter = time.Duration(*d.RetryAfterSeconds * float64(time.Second))
		}
		return e
	case d.ErrorType == "quota" || code == "ai_credit_soft_cap_exhausted":
		return &ai.InsufficientCreditsError{Provider: "copilot", Message: d.Message}
	case d.ErrorType == "capacity" || code == "flex_capacity_unavailable":
		return &ai.OverloadedError{Provider: "copilot", Message: d.Message}
	case d.ErrorType == "authentication" || d.ErrorType == "authorization" || d.ErrorType == "policy":
		return &ai.ProviderError{Provider: "copilot", Code: code, Message: d.Message, Retryable: false}
	default:
		return &ai.ProviderError{Provider: "copilot", Code: code, Message: d.Message, Retryable: true}
	}
}

// convertError maps client/session creation and send failures. Auth and
// model availability surface at CreateSession as RPC errors, so they
// are classified by message.
func convertError(err error) error {
	msg := err.Error()
	lower := strings.ToLower(msg)
	switch {
	case strings.Contains(lower, "authentication failed") ||
		strings.Contains(lower, "bad credentials") ||
		strings.Contains(lower, "no_account"):
		return &ai.ProviderError{Provider: "copilot", Message: msg, Retryable: false, Err: err}
	case strings.Contains(lower, "is not available"):
		return &ai.ProviderError{Provider: "copilot", Message: msg, Retryable: false, Err: err}
	case strings.Contains(lower, "rate limit") || strings.Contains(lower, "rate_limited"):
		return &ai.RateLimitedError{Provider: "copilot", Message: msg}
	case strings.Contains(lower, "ai_credit") || strings.Contains(lower, "quota"):
		return &ai.InsufficientCreditsError{Provider: "copilot", Message: msg}
	default:
		return &ai.ProviderError{Provider: "copilot", Message: msg, Retryable: true, Err: err}
	}
}

// convertDecisionError maps a decisions.ask failure to the Laravel AI
// error types, branching on DecisionError.Kind so failover chains
// react the same as with built-in classification providers.
func convertDecisionError(err error) error {
	var de *sdk.DecisionError
	if !errors.As(err, &de) {
		return convertError(err)
	}
	status := 0
	if de.Data.StatusCode != nil {
		status = int(*de.Data.StatusCode)
	}
	switch de.Kind {
	case rpc.DecisionErrorKindRateLimited:
		e := &ai.RateLimitedError{Provider: "copilot", Message: de.Error()}
		if de.Data.RetryAfterMs != nil && *de.Data.RetryAfterMs > 0 {
			e.RetryAfter = time.Duration(*de.Data.RetryAfterMs) * time.Millisecond
		}
		return e
	case rpc.DecisionErrorKindOverloaded:
		return &ai.OverloadedError{Provider: "copilot", Status: status, Message: de.Error()}
	case rpc.DecisionErrorKindTimeout, rpc.DecisionErrorKindUnavailable, rpc.DecisionErrorKindUpstreamProtocol:
		return &ai.ProviderError{Provider: "copilot", Status: status, Code: string(de.Kind), Message: de.Error(), Retryable: true, Err: err}
	default:
		// invalidRequest, tooLarge, noModel, notEnabled, and
		// unauthenticated will not succeed on another provider
		// attempt with the same request, so do not fail over.
		return &ai.ProviderError{Provider: "copilot", Status: status, Code: string(de.Kind), Message: de.Error(), Retryable: false, Err: err}
	}
}
