package authhttp

import (
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/woodleighschool/goodies/auth/v3/authn"
	"github.com/woodleighschool/goodies/auth/v3/authz"
)

func TestPermissionHTTPBoundary(t *testing.T) {
	for _, tc := range []struct {
		name        string
		permissions authz.Permissions
		status      int
	}{
		{"anonymous", nil, 401},
		{"denied", authz.Permissions{"users": authz.None}, 403},
		{"allowed", authz.Permissions{"users": authz.Edit}, 204},
		{"unknown resource", authz.Permissions{"reports": authz.View}, 500},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			if tc.permissions != nil {
				ctx = authn.WithPrincipal(ctx, &authn.Principal{ID: 42, Permissions: tc.permissions})
			}
			guard := RequirePermission(slog.New(slog.DiscardHandler), "users", authz.View)
			handler := guard(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(204) }))
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, httptest.NewRequestWithContext(ctx, http.MethodGet, "/users", nil))
			if rec.Code != tc.status {
				t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
			}
		})
	}
}
