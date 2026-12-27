// Package authhuma adapts authentication and authorization to Huma.
package authhuma

import (
	"context"
	"errors"
	"log/slog"
	"net/http"

	"github.com/danielgtaylor/huma/v2"
	"github.com/woodleighschool/goodies/auth/v2/authn"
	"github.com/woodleighschool/goodies/auth/v2/internal/authlog"
)

// ProtectedAPI enforces authentication and describes the cookie and bearer
// credentials accepted by each operation. Pass nil only for schema generation.
func ProtectedAPI(api huma.API, authenticator Authenticator, logger *slog.Logger) *huma.Group {
	group := huma.NewGroup(api)
	group.UseMiddleware(authenticate(api, authenticator, logger, false))
	group.UseSimpleModifier(func(op *huma.Operation) {
		op.Security = []map[string][]string{{"cookieAuth": {}}, {"bearerAuth": {}}}
		declareErrorResponse(api, op, http.StatusUnauthorized)
	})
	return group
}

func authenticate(api huma.API, authenticator Authenticator, logger *slog.Logger, optional bool) func(huma.Context, func(huma.Context)) {
	return func(ctx huma.Context, next func(huma.Context)) {
		principal, err := authenticator.Authenticate(ctx.Context(), ctx.Header("Authorization"))
		switch {
		case err == nil:
			next(huma.WithContext(ctx, authn.WithPrincipal(ctx.Context(), principal)))
		case errors.Is(err, authn.ErrNotAuthenticated):
			if optional {
				next(ctx)
				return
			}
			_ = huma.WriteErr(api, ctx, http.StatusUnauthorized, "not authenticated")
		default:
			authlog.RequestError(ctx.Context(), logger, "authentication failed", err, "operation", ctx.Operation().OperationID)
			_ = huma.WriteErr(api, ctx, http.StatusInternalServerError, "request failed")
		}
	}
}

// Authenticator resolves request credentials into an admitted principal.
type Authenticator interface {
	Authenticate(context.Context, string) (*authn.Principal, error)
}
