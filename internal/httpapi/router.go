// Package httpapi is the public HTTP adapter for api/openapi.yaml.
package httpapi

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/gin-gonic/gin"
	"go.opentelemetry.io/contrib/instrumentation/github.com/gin-gonic/gin/otelgin"

	"github.com/ndgkhoa/digital-wallet-api/internal/httpapi/gen"
	"github.com/ndgkhoa/digital-wallet-api/internal/platform/httpserver"
)

const serviceName = "digital-wallet-api"

type RouterConfig struct {
	TrustedProxies []string
	RequestTimeout time.Duration
	BodyLimit      int64
}

type RouterDeps struct {
	Logger  *slog.Logger
	Metrics *httpserver.Metrics
}

type Server struct{}

var _ gen.StrictServerInterface = (*Server)(nil)

func NewRouter(cfg RouterConfig, deps RouterDeps) (*gin.Engine, error) {
	if deps.Logger == nil || deps.Metrics == nil {
		return nil, errors.New("router needs a logger and metrics")
	}
	spec, err := gen.GetSpec()
	if err != nil {
		return nil, fmt.Errorf("load OpenAPI document: %w", err)
	}
	validate, err := ValidateRequests(spec)
	if err != nil {
		return nil, err
	}

	router := gin.New()
	if err := router.SetTrustedProxies(cfg.TrustedProxies); err != nil {
		return nil, fmt.Errorf("set trusted proxies: %w", err)
	}
	// Recover sits inside RequestLog, so a panic is logged as a 500.
	router.Use(
		httpserver.RequestID(),
		otelgin.Middleware(serviceName),
		httpserver.RequestLog(deps.Logger, deps.Metrics),
		httpserver.Recover(deps.Logger),
		httpserver.Deadline(cfg.RequestTimeout),
		httpserver.BodyLimit(cfg.BodyLimit),
		validate,
	)
	router.NoRoute(func(c *gin.Context) { httpserver.AbortWithProblem(c, httpserver.CodeNotFound, "") })

	handler := gen.NewStrictHandlerWithOptions(&Server{}, nil, gen.StrictGinServerOptions{
		RequestErrorHandlerFunc:  abortWith(httpserver.CodeValidationFailed, "The request body could not be read."),
		HandlerErrorFunc:         handlerError,
		ResponseErrorHandlerFunc: abortWith(httpserver.CodeInternalError, ""),
	})
	gen.RegisterHandlers(router, handler)
	return router, nil
}

// handlerError answers 503 when the request deadline ran out, because its transaction rolled back and a retry is safe.
func handlerError(c *gin.Context, err error) {
	_ = c.Error(err)
	if errors.Is(err, context.DeadlineExceeded) {
		httpserver.AbortWithProblem(c, httpserver.CodeServiceUnavailable, "The request took too long. Retry with the same key.")
		return
	}
	httpserver.AbortWithProblem(c, httpserver.CodeInternalError, "")
}

func abortWith(code httpserver.ErrorCode, detail string) func(*gin.Context, error) {
	return func(c *gin.Context, err error) {
		_ = c.Error(err)
		httpserver.AbortWithProblem(c, code, detail)
	}
}
