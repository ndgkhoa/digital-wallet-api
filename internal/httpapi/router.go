// Package httpapi is the public HTTP adapter for api/openapi.yaml.
package httpapi

import (
	"errors"
	"fmt"
	"log/slog"
	"net/netip"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/prometheus/client_golang/prometheus"
	"go.opentelemetry.io/contrib/instrumentation/github.com/gin-gonic/gin/otelgin"

	"github.com/ndgkhoa/digital-wallet-api/api"
	"github.com/ndgkhoa/digital-wallet-api/internal/audit"
	"github.com/ndgkhoa/digital-wallet-api/internal/funding"
	"github.com/ndgkhoa/digital-wallet-api/internal/hold"
	"github.com/ndgkhoa/digital-wallet-api/internal/httpapi/gen"
	"github.com/ndgkhoa/digital-wallet-api/internal/identity"
	"github.com/ndgkhoa/digital-wallet-api/internal/ledger"
	"github.com/ndgkhoa/digital-wallet-api/internal/platform/clock"
	"github.com/ndgkhoa/digital-wallet-api/internal/platform/httpserver"
	"github.com/ndgkhoa/digital-wallet-api/internal/platform/ratelimit"
	"github.com/ndgkhoa/digital-wallet-api/internal/reconcile"
	"github.com/ndgkhoa/digital-wallet-api/internal/transfer"
)

const (
	serviceName = "digital-wallet-api"
	// minBankSecret is 256 bits, the HMAC-SHA256 key size RFC 2104 recommends.
	minBankSecret = 32
)

var _ gen.StrictServerInterface = (*Server)(nil)

type RouterConfig struct {
	TrustedProxies []string
	RequestTimeout time.Duration
	BodyLimit      int64
	// BankCallbackSecret signs the bank's callbacks; see bank.Sign.
	BankCallbackSecret []byte
}

type RouterDeps struct {
	Logger       *slog.Logger
	Metrics      *httpserver.Metrics
	Registry     prometheus.Registerer
	Identity     *identity.Service
	Ledger       *ledger.Service
	Transfers    *transfer.Service
	AccessTokens *identity.AccessTokens
	Limiter      *ratelimit.Limiter
	Deposits     *funding.Deposits
	Withdrawals  *funding.Withdrawals
	Payments     *hold.Approvals
	Reconcile    *reconcile.Service
	Inbox        *funding.Inbox
	Clock        clock.Clock
}

type Server struct {
	identity    *identity.Service
	ledger      *ledger.Service
	transfers   *transfer.Service
	deposits    *funding.Deposits
	withdrawals *funding.Withdrawals
	payments    *hold.Approvals
	reconcile   *reconcile.Service
	inbox       *funding.Inbox
	business    *businessMetrics
}

// auditOrigin lets audit records name the client's trusted IP and user agent.
func auditOrigin() gin.HandlerFunc {
	return func(c *gin.Context) {
		ip, _ := netip.ParseAddr(c.ClientIP())
		ctx := audit.WithOrigin(c.Request.Context(), audit.Origin{ClientIP: ip.Unmap(), UserAgent: c.Request.UserAgent()})
		c.Request = c.Request.WithContext(ctx)
		c.Next()
	}
}

func NewRouter(cfg RouterConfig, deps RouterDeps) (*gin.Engine, error) {
	if deps.Logger == nil || deps.Metrics == nil || deps.Registry == nil || deps.Identity == nil || deps.Ledger == nil || deps.Transfers == nil ||
		deps.AccessTokens == nil || deps.Limiter == nil || deps.Deposits == nil || deps.Withdrawals == nil || deps.Payments == nil || deps.Reconcile == nil || deps.Inbox == nil || deps.Clock == nil {
		return nil, errors.New("router needs a logger, metrics, the identity, ledger, transfer, funding, payment and reconciliation services, access tokens, a rate limiter and a clock")
	}
	if len(cfg.BankCallbackSecret) < minBankSecret {
		return nil, fmt.Errorf("router needs a bank callback secret of at least %d bytes", minBankSecret)
	}
	business, err := newBusinessMetrics(deps.Registry)
	if err != nil {
		return nil, err
	}
	spec, err := api.Spec()
	if err != nil {
		return nil, fmt.Errorf("load OpenAPI document: %w", err)
	}
	validate, err := ValidateRequests(spec, authenticate(deps.AccessTokens, cfg.BankCallbackSecret, deps.Clock))
	if err != nil {
		return nil, err
	}

	limits := rateLimiter{limiter: deps.Limiter, logger: deps.Logger}
	router := gin.New()
	router.ContextWithFallback = true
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
		httpserver.SecurityHeaders(),
		limits.perIP(),
		httpserver.BodyLimit(cfg.BodyLimit),
		auditOrigin(),
		validate,
	)
	router.NoRoute(func(c *gin.Context) { httpserver.AbortWithProblem(c, httpserver.CodeNotFound, "") })

	handler := gen.NewStrictHandlerWithOptions(&Server{identity: deps.Identity, ledger: deps.Ledger, transfers: deps.Transfers, deposits: deps.Deposits, withdrawals: deps.Withdrawals, payments: deps.Payments, reconcile: deps.Reconcile, inbox: deps.Inbox, business: business}, []gen.StrictMiddlewareFunc{limits.perOperation}, gen.StrictGinServerOptions{
		RequestErrorHandlerFunc:  abortWith(httpserver.CodeValidationFailed, "The request body could not be read."),
		HandlerErrorFunc:         handlerError,
		ResponseErrorHandlerFunc: abortWith(httpserver.CodeInternalError, ""),
	})
	gen.RegisterHandlers(router, handler)
	return router, nil
}

func abortWith(code httpserver.ErrorCode, detail string) func(*gin.Context, error) {
	return func(c *gin.Context, err error) {
		_ = c.Error(err)
		httpserver.AbortWithProblem(c, code, detail)
	}
}
