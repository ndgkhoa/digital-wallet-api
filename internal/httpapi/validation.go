package httpapi

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"unicode"

	"github.com/getkin/kin-openapi/openapi3"
	"github.com/getkin/kin-openapi/openapi3filter"
	"github.com/getkin/kin-openapi/routers"
	"github.com/getkin/kin-openapi/routers/gorillamux"
	"github.com/gin-gonic/gin"
	ginmiddleware "github.com/oapi-codegen/gin-middleware"

	"github.com/ndgkhoa/digital-wallet-api/internal/platform/httpserver"
)

// kin-openapi names these failures only in the reason text.
const (
	contentTypeReason     = "header Content-Type has unexpected value"
	unknownPropertyReason = "property %q is unsupported"
)

// Domain errors reuse the schema's field codes, so clients see one set.
const (
	fieldInvalid  = "invalid"
	fieldRequired = "required"
	fieldPattern  = "pattern"
)

type contractViolationError struct {
	fields               []httpserver.FieldError
	unsupportedMediaType bool
	unauthenticated      bool
	forbidden            bool
}

func (v *contractViolationError) Error() string {
	return "request does not match the API contract"
}

// ValidateRequests authenticates and validates; handlers reuse the decoded body.
func ValidateRequests(spec *openapi3.T, authenticate openapi3filter.AuthenticationFunc) (gin.HandlerFunc, error) {
	spec.Servers = nil
	router, err := gorillamux.NewRouter(spec)
	if err != nil {
		return nil, fmt.Errorf("build OpenAPI router: %w", err)
	}
	options := &ginmiddleware.Options{
		Options: openapi3filter.Options{
			MultiError:         true,
			AuthenticationFunc: authenticate,
		},
		MultiErrorHandler: func(errs openapi3.MultiError) error { return violation(errs) },
	}
	return func(c *gin.Context) {
		err := ginmiddleware.ValidateRequestFromContext(c, router, options)
		var contract *contractViolationError
		switch {
		case err == nil:
			c.Next()
		case err.Error() == routers.ErrPathNotFound.Error(), err.Error() == routers.ErrMethodNotAllowed.Error():
			httpserver.AbortWithProblem(c, httpserver.CodeNotFound, "")
		case errors.As(err, &contract) && contract.unauthenticated:
			httpserver.AbortWithProblem(c, httpserver.CodeUnauthenticated, "Send a valid access token in the Authorization header.")
		case errors.As(err, &contract) && contract.forbidden:
			httpserver.AbortWithProblem(c, httpserver.CodeForbidden, "")
		case errors.As(err, &contract) && contract.missing("header.Idempotency-Key"):
			httpserver.AbortWithProblem(c, codeIdempotencyKeyMissing, "Send a new Idempotency-Key with every money request.")
		case errors.As(err, &contract) && contract.missing("header.Transaction-PIN"):
			httpserver.AbortWithProblem(c, codePINRequired, "Send the transaction PIN in the Transaction-PIN header.")
		case errors.As(err, &contract) && contract.unsupportedMediaType:
			httpserver.AbortWithProblem(c, httpserver.CodeUnsupportedMediaType, "The body must be application/json.")
		case errors.As(err, &contract):
			httpserver.AbortWithProblem(c, httpserver.CodeValidationFailed, "The request does not match the API contract.", contract.fields...)
		default:
			httpserver.AbortWithProblem(c, httpserver.CodeValidationFailed, "The request does not match the API contract.")
		}
	}, nil
}

// missing reports a required header or parameter that has its own error code.
func (v *contractViolationError) missing(field string) bool {
	return slices.Contains(v.fields, httpserver.FieldError{Field: field, Code: fieldRequired})
}

func violation(errs openapi3.MultiError) *contractViolationError {
	result := &contractViolationError{}
	for _, err := range errs {
		var requestErr *openapi3filter.RequestError
		var securityErr *openapi3filter.SecurityRequirementsError
		switch {
		case errors.As(err, &securityErr):
			result.forbidden = !slices.ContainsFunc(securityErr.Errors, func(e error) bool { return !errors.Is(e, errForbidden) })
			result.unauthenticated = !result.forbidden
		case !errors.As(err, &requestErr):
			result.fields = append(result.fields, httpserver.FieldError{Field: "request", Code: fieldInvalid})
		case strings.HasPrefix(requestErr.Reason, contentTypeReason):
			result.unsupportedMediaType = true
		case requestErr.Parameter != nil:
			result.fields = append(result.fields, httpserver.FieldError{
				Field: requestErr.Parameter.In + "." + requestErr.Parameter.Name,
				Code:  parameterCode(requestErr),
			})
		default:
			result.fields = append(result.fields, bodyFields(requestErr.Err)...)
		}
	}
	return result
}

func parameterCode(err *openapi3filter.RequestError) string {
	if errors.Is(err.Err, openapi3filter.ErrInvalidRequired) {
		return fieldRequired
	}
	if schemaErr, ok := errors.AsType[*openapi3.SchemaError](err.Err); ok {
		return snakeCase(schemaErr.SchemaField)
	}
	return fieldInvalid
}

func bodyFields(err error) []httpserver.FieldError {
	if multi, ok := errors.AsType[openapi3.MultiError](err); ok {
		var fields []httpserver.FieldError
		for _, inner := range multi {
			fields = append(fields, bodyFields(inner)...)
		}
		return fields
	}
	if errors.Is(err, openapi3filter.ErrInvalidRequired) {
		return []httpserver.FieldError{{Field: "body", Code: fieldRequired}}
	}
	var schemaErr *openapi3.SchemaError
	if !errors.As(err, &schemaErr) {
		return []httpserver.FieldError{{Field: "body", Code: fieldInvalid}}
	}
	pointer := schemaErr.JSONPointer()
	code := snakeCase(schemaErr.SchemaField)
	var unknown string
	if _, err := fmt.Sscanf(schemaErr.Reason, unknownPropertyReason, &unknown); err == nil {
		pointer = append(pointer, unknown)
		code = "unknown"
	}
	field := "body"
	if len(pointer) > 0 {
		field = strings.Join(pointer, ".")
	}
	return []httpserver.FieldError{{Field: field, Code: code}}
}

func snakeCase(camel string) string {
	if camel == "" {
		return fieldInvalid
	}
	var b strings.Builder
	for i, r := range camel {
		if unicode.IsUpper(r) {
			if i > 0 {
				b.WriteByte('_')
			}
			r = unicode.ToLower(r)
		}
		b.WriteRune(r)
	}
	return b.String()
}
