package httpapi

import (
	"errors"
	"log/slog"
	"math"
	"strconv"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/go-redis/redis_rate/v10"

	"github.com/ndgkhoa/digital-wallet-api/internal/httpapi/gen"
	"github.com/ndgkhoa/digital-wallet-api/internal/identity"
	"github.com/ndgkhoa/digital-wallet-api/internal/platform/httpserver"
	"github.com/ndgkhoa/digital-wallet-api/internal/platform/ratelimit"
	"github.com/ndgkhoa/digital-wallet-api/internal/platform/telemetry/logkey"
)

const bankCallbackPath = "/v1/bank/callbacks"

var (
	perClientIP = ratelimit.Rule{Name: "ip", Limit: redis_rate.PerMinute(600)}
	// bankCallbackPerIP is its own bucket: few bank addresses, HMAC as the gate.
	bankCallbackPerIP = ratelimit.Rule{Name: "bank-callback-ip", Limit: redis_rate.PerMinute(6000)}
	registerPerIP     = ratelimit.Rule{Name: "register-ip", Limit: redis_rate.PerHour(20)}
	loginPerIP        = ratelimit.Rule{Name: "login-ip", Limit: redis_rate.PerMinute(20), FailClosed: true}
	loginPerPhone     = ratelimit.Rule{Name: "login-phone", Limit: redis_rate.Limit{Rate: 5, Burst: 5, Period: 15 * time.Minute}, FailClosed: true}
	refreshPerIP      = ratelimit.Rule{Name: "refresh-ip", Limit: redis_rate.PerMinute(60), FailClosed: true}
	reauthPerUser     = ratelimit.Rule{Name: "reauth-user", Limit: redis_rate.Limit{Rate: 5, Burst: 5, Period: 15 * time.Minute}, FailClosed: true}
	// transferPerUser fails open: Postgres caps PIN guesses and guards the money.
	transferPerUser = ratelimit.Rule{Name: "transfer-user", Limit: redis_rate.PerMinute(30)}
	// quotePerUser fails closed: each quote reveals a name, so it must not become a way to list them.
	quotePerUser = ratelimit.Rule{Name: "transfer-quote-user", Limit: redis_rate.PerMinute(30), FailClosed: true}
	// withdrawalPerUser fails open: PIN, locks and limits guard the money.
	withdrawalPerUser = ratelimit.Rule{Name: "withdrawal-user", Limit: redis_rate.PerMinute(10)}
	// paymentApprovalPerUser fails open: PIN, locks and limits guard the money.
	paymentApprovalPerUser = ratelimit.Rule{Name: "payment-approval-user", Limit: redis_rate.PerMinute(30)}
	errRateLimited         = errors.New("rate limit reached")
)

type check struct {
	rule ratelimit.Rule
	key  string
}

type rateLimiter struct {
	limiter *ratelimit.Limiter
	logger  *slog.Logger
}

// perIP runs before authentication, so every response carries the rate limit headers.
func (r rateLimiter) perIP() gin.HandlerFunc {
	return func(c *gin.Context) {
		rule := perClientIP
		if c.FullPath() == bankCallbackPath {
			rule = bankCallbackPerIP
		}
		if r.enforce(c, check{rule, c.ClientIP()}) {
			c.Next()
		}
	}
}

// perOperation adds per-operation limits; the last check's headers win.
func (r rateLimiter) perOperation(f gen.StrictHandlerFunc, _ string) gen.StrictHandlerFunc {
	return func(c *gin.Context, request any) (any, error) {
		for _, ch := range checksFor(c, request) {
			if !r.enforce(c, ch) {
				return nil, errRateLimited
			}
		}
		return f(c, request)
	}
}

func checksFor(c *gin.Context, request any) []check {
	actor, signedIn := identity.ActorFrom(c.Request.Context())
	switch req := request.(type) {
	case gen.RegisterUserRequestObject:
		return []check{{registerPerIP, c.ClientIP()}}
	case gen.CreateSessionRequestObject:
		phone := req.Body.PhoneNumber
		if parsed, err := identity.ParsePhoneNumber(phone); err == nil {
			phone = parsed.String()
		}
		return []check{{loginPerIP, c.ClientIP()}, {loginPerPhone, phone}}
	case gen.RefreshSessionRequestObject:
		return []check{{refreshPerIP, c.ClientIP()}}
	case gen.SetTransactionPinRequestObject, gen.CloseAccountRequestObject:
		if signedIn {
			return []check{{reauthPerUser, actor.UserID.String()}}
		}
	case gen.CreateTransferRequestObject:
		if signedIn {
			return []check{{transferPerUser, actor.UserID.String()}}
		}
	case gen.QuoteTransferRequestObject:
		if signedIn {
			return []check{{quotePerUser, actor.UserID.String()}}
		}
	case gen.CreateWithdrawalRequestObject:
		if signedIn {
			return []check{{withdrawalPerUser, actor.UserID.String()}}
		}
	case gen.ApprovePaymentRequestObject:
		if signedIn {
			return []check{{paymentApprovalPerUser, actor.UserID.String()}}
		}
	}
	return nil
}

// enforce sets the rate limit headers and answers 429 or 503 when it stops a request.
func (r rateLimiter) enforce(c *gin.Context, ch check) bool {
	res, err := r.limiter.Allow(c.Request.Context(), ch.rule, ch.key)
	if err != nil {
		_ = c.Error(err)
		httpserver.AbortWithProblem(c, httpserver.CodeServiceUnavailable, "This action is unavailable for a moment. Retry later.")
		return false
	}
	if res.Bypassed {
		r.logger.WarnContext(c.Request.Context(), "rate limit bypassed", slog.String(logkey.RateLimitRule, ch.rule.Name))
		return true
	}
	c.Header("RateLimit-Limit", strconv.Itoa(res.Limit))
	c.Header("RateLimit-Remaining", strconv.Itoa(res.Remaining))
	c.Header("RateLimit-Reset", seconds(res.ResetAfter))
	if !res.Allowed {
		c.Header("Retry-After", seconds(res.RetryAfter))
		httpserver.AbortWithProblem(c, httpserver.CodeRateLimited, "Too many requests. Retry after the time in Retry-After.")
		return false
	}
	return true
}

func seconds(d time.Duration) string {
	return strconv.Itoa(int(math.Ceil(d.Seconds())))
}
