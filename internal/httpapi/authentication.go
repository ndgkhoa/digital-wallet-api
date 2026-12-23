package httpapi

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"time"

	"github.com/getkin/kin-openapi/openapi3filter"
	ginmiddleware "github.com/oapi-codegen/gin-middleware"

	"github.com/ndgkhoa/digital-wallet-api/internal/bank"
	"github.com/ndgkhoa/digital-wallet-api/internal/identity"
	"github.com/ndgkhoa/digital-wallet-api/internal/platform/clock"
)

const (
	bearerScheme        = "bearerAuth"
	bankSignatureScheme = "bankSignature"
	rolesExtension      = "x-roles"
	bankSignatureWindow = 5 * time.Minute
)

var (
	errUnauthenticated = errors.New("no valid access token")
	errForbidden       = errors.New("role may not call this operation")
)

type verifiedBodyKey struct{}

// authenticate enforces each operation's declared security, then its x-roles.
func authenticate(tokens *identity.AccessTokens, bankSecret []byte, clk clock.Clock) openapi3filter.AuthenticationFunc {
	return func(ctx context.Context, input *openapi3filter.AuthenticationInput) error {
		switch input.SecuritySchemeName {
		case bearerScheme:
			return authenticateBearer(ctx, tokens, input)
		case bankSignatureScheme:
			return authenticateBank(ctx, bankSecret, clk, input)
		}
		return fmt.Errorf("unknown security scheme %q", input.SecuritySchemeName)
	}
}

func authenticateBearer(ctx context.Context, tokens *identity.AccessTokens, input *openapi3filter.AuthenticationInput) error {
	request := input.RequestValidationInput.Request
	scheme, raw, ok := strings.Cut(request.Header.Get("Authorization"), " ")
	if !ok || !strings.EqualFold(scheme, "Bearer") || raw == "" {
		return errUnauthenticated
	}
	actor, err := tokens.Verify(raw)
	if err != nil {
		return fmt.Errorf("%w: %w", errUnauthenticated, err)
	}
	roles, _ := input.RequestValidationInput.Route.Operation.Extensions[rolesExtension].([]any)
	if !slices.Contains(roles, any(string(actor.Role))) {
		return errForbidden
	}
	c := ginmiddleware.GetGinContext(ctx)
	c.Request = c.Request.WithContext(identity.WithActor(c.Request.Context(), actor)) //nolint:contextcheck // the validator's ctx is not the request's; handlers read the actor from the request
	return nil
}

// authenticateBank checks the HMAC over the exact bytes and keeps them.
func authenticateBank(ctx context.Context, secret []byte, clk clock.Clock, input *openapi3filter.AuthenticationInput) error {
	request := input.RequestValidationInput.Request
	body, err := io.ReadAll(request.Body)
	if err != nil {
		return fmt.Errorf("%w: read body: %w", errUnauthenticated, err)
	}
	request.Body = io.NopCloser(bytes.NewReader(body))
	if err := bank.VerifySignature(secret, request.Header.Get(bank.SignatureHeader), body, clk.Now(), bankSignatureWindow); err != nil {
		return fmt.Errorf("%w: %w", errUnauthenticated, err)
	}
	c := ginmiddleware.GetGinContext(ctx)
	c.Request = c.Request.WithContext(context.WithValue(c.Request.Context(), verifiedBodyKey{}, body)) //nolint:contextcheck // the validator's ctx is not the request's; the handler reads the body from the request
	return nil
}

func verifiedBody(ctx context.Context) ([]byte, error) {
	body, ok := ctx.Value(verifiedBodyKey{}).([]byte)
	if !ok {
		return nil, errors.New("operation declares no bank signature, so it has no verified body")
	}
	return body, nil
}

func actorFrom(ctx context.Context) (identity.Actor, error) {
	actor, ok := identity.ActorFrom(ctx)
	if !ok {
		return identity.Actor{}, errors.New("operation declares no security, so it has no actor")
	}
	return actor, nil
}
