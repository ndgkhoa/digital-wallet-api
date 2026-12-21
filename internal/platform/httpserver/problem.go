package httpserver

import (
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/ndgkhoa/digital-wallet-api/internal/platform/telemetry"
)

const (
	ProblemContentType = "application/problem+json"
	problemTypeBase    = "https://github.com/ndgkhoa/digital-wallet-api/blob/main/docs/error-codes.md#"
	problemCodeKey     = "problem_code"
)

var (
	CodeValidationFailed     = ErrorCode{http.StatusBadRequest, "validation_failed", "Validation failed"}
	CodeUnauthenticated      = ErrorCode{http.StatusUnauthorized, "unauthenticated", "Unauthenticated"}
	CodeForbidden            = ErrorCode{http.StatusForbidden, "forbidden", "Forbidden"}
	CodeNotFound             = ErrorCode{http.StatusNotFound, "not_found", "Not found"}
	CodePayloadTooLarge      = ErrorCode{http.StatusRequestEntityTooLarge, "payload_too_large", "Payload too large"}
	CodeUnsupportedMediaType = ErrorCode{http.StatusUnsupportedMediaType, "unsupported_media_type", "Unsupported media type"}
	CodeRateLimited          = ErrorCode{http.StatusTooManyRequests, "rate_limited", "Rate limited"}
	CodeServiceUnavailable   = ErrorCode{http.StatusServiceUnavailable, "service_unavailable", "Service unavailable"}
	CodeInternalError        = ErrorCode{http.StatusInternalServerError, "internal_error", "Internal error"}
)

// ErrorCode is one row of docs/error-codes.md.
type ErrorCode struct {
	Status int
	Code   string
	Title  string
}

// Problem is an RFC 9457 problem details body.
type Problem struct {
	Type      string       `json:"type"`
	Title     string       `json:"title"`
	Status    int          `json:"status"`
	Code      string       `json:"code"`
	Detail    string       `json:"detail,omitempty"`
	RequestID string       `json:"request_id"`
	Errors    []FieldError `json:"errors,omitempty"`
	// AttemptsLeft is set on pin_incorrect.
	AttemptsLeft *int `json:"attempts_left,omitempty"`
}

type FieldError struct {
	Field string `json:"field"`
	Code  string `json:"code"`
}

func AbortWithProblem(c *gin.Context, code ErrorCode, detail string, fieldErrors ...FieldError) {
	AbortWithProblemFunc(c, code, detail, func(p *Problem) { p.Errors = fieldErrors })
}

// AbortWithProblemFunc lets the caller add extension members, such as attempts_left.
func AbortWithProblemFunc(c *gin.Context, code ErrorCode, detail string, extend func(*Problem)) {
	c.Set(problemCodeKey, code.Code)
	c.Header("Content-Type", ProblemContentType)
	if code.Status == http.StatusUnauthorized {
		c.Header("WWW-Authenticate", "Bearer")
	}
	problem := Problem{
		Type:      problemTypeBase + code.Code,
		Title:     code.Title,
		Status:    code.Status,
		Code:      code.Code,
		Detail:    detail,
		RequestID: telemetry.RequestID(c.Request.Context()),
	}
	extend(&problem)
	c.AbortWithStatusJSON(code.Status, problem)
}
