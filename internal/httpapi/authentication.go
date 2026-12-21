package httpapi

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/getkin/kin-openapi/openapi3filter"
	ginmiddleware "github.com/oapi-codegen/gin-middleware"

	"github.com/ndgkhoa/digital-wallet-api/internal/identity"
)

const (
	bearerScheme   = "bearerAuth"
	rolesExtension = "x-roles"
)

var (
	errUnauthenticated = errors.New("no valid access token")
	errForbidden       = errors.New("role may not call this operation")
)

// authenticate checks the security the OpenAPI document declares for each operation, then its x-roles.
func authenticate(tokens *identity.AccessTokens) openapi3filter.AuthenticationFunc {
	return func(ctx context.Context, input *openapi3filter.AuthenticationInput) error {
		if input.SecuritySchemeName != bearerScheme {
			return fmt.Errorf("unknown security scheme %q", input.SecuritySchemeName)
		}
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
}

func actorFrom(ctx context.Context) (identity.Actor, error) {
	actor, ok := identity.ActorFrom(ctx)
	if !ok {
		return identity.Actor{}, errors.New("operation declares no security, so it has no actor")
	}
	return actor, nil
}
