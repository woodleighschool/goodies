package authhttp

import (
	"log/slog"
	"net/http"

	"github.com/woodleighschool/goodies/auth/v3/authn"
	"github.com/woodleighschool/goodies/auth/v3/authz"
	"github.com/woodleighschool/goodies/auth/v3/internal/authlog"
)

// RequirePermission enforces one authz requirement on a non-Huma HTTP route.
func RequirePermission(logger *slog.Logger, resource authz.Resource, required authz.Access) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			principal, err := authn.RequirePrincipal(r.Context())
			if err != nil {
				http.Error(w, "not authenticated", http.StatusUnauthorized)
				return
			}
			allowed, err := principal.Permissions.CanAll(authz.Requirement{Resource: resource, Access: required})
			if err != nil {
				authlog.RequestError(r.Context(), logger, "authorization failed", err, "operation", "authorize", "resource", resource, "access", required)
				http.Error(w, "authorization failed", http.StatusInternalServerError)
				return
			}
			if !allowed {
				http.Error(w, "forbidden", http.StatusForbidden)
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}
