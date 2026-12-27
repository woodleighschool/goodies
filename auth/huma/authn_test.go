package authhuma

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/adapters/humago"
	"github.com/woodleighschool/goodies/auth/v3/authn"
)

func TestProtectedHumaAuthentication(t *testing.T) {
	for _, tc := range []struct {
		name          string
		authenticator *fakeAuthenticator
		status        int
		canceled      bool
	}{
		{"authenticated", &fakeAuthenticator{principal: &authn.Principal{ID: 42}}, http.StatusNoContent, false},
		{"anonymous", &fakeAuthenticator{err: authn.ErrNotAuthenticated}, http.StatusUnauthorized, false},
		{"unavailable", &fakeAuthenticator{err: errors.New("store unavailable")}, http.StatusInternalServerError, false},
		{"client disconnected", &fakeAuthenticator{err: context.Canceled}, http.StatusInternalServerError, true},
		{"store canceled", &fakeAuthenticator{err: context.Canceled}, http.StatusInternalServerError, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var logs bytes.Buffer
			logger := slog.New(slog.NewJSONHandler(&logs, nil))
			router := http.NewServeMux()
			api := humago.New(router, huma.DefaultConfig("test", "test"))
			group := ProtectedAPI(api, tc.authenticator, logger)
			huma.Register(group, huma.Operation{OperationID: "protected", Method: http.MethodGet, Path: "/protected", DefaultStatus: http.StatusNoContent}, func(ctx context.Context, _ *struct{}) (*struct{}, error) {
				principal, err := authn.RequirePrincipal(ctx)
				if err != nil || principal.ID != 42 {
					t.Fatalf("principal=%v error=%v", principal, err)
				}
				return &struct{}{}, nil
			})
			recorder := httptest.NewRecorder()
			ctx := t.Context()
			if tc.canceled {
				var cancel context.CancelFunc
				ctx, cancel = context.WithCancel(ctx)
				cancel()
			}
			req := httptest.NewRequestWithContext(ctx, http.MethodGet, "/protected", nil)
			req.Header.Set("Authorization", "Bearer synthetic-key")
			router.ServeHTTP(recorder, req)
			if recorder.Code != tc.status {
				t.Fatalf("status=%d body=%s", recorder.Code, recorder.Body.String())
			}
			if tc.status == http.StatusInternalServerError && !tc.canceled {
				if !strings.Contains(logs.String(), tc.authenticator.err.Error()) || strings.Contains(recorder.Body.String(), tc.authenticator.err.Error()) {
					t.Fatalf("unexpected-error boundary: body=%s logs=%s", recorder.Body.String(), logs.String())
				}
			} else if logs.Len() != 0 {
				t.Fatalf("ordinary authentication logged an error: %s", logs.String())
			}
			if strings.Contains(logs.String(), "synthetic-key") {
				t.Fatal("authentication logged the bearer credential")
			}
			if tc.authenticator.got != "Bearer synthetic-key" {
				t.Fatalf("header=%q", tc.authenticator.got)
			}
			op := api.OpenAPI().Paths["/protected"].Get
			if !reflect.DeepEqual(op.Security, []map[string][]string{{"cookieAuth": {}}, {"bearerAuth": {}}}) {
				t.Fatalf("security=%v", op.Security)
			}
			if response := op.Responses["401"]; response == nil || response.Content["application/problem+json"] == nil {
				t.Fatal("missing unauthorized problem response")
			}
		})
	}
}

type fakeAuthenticator struct {
	principal *authn.Principal
	err       error
	got       string
}

func (f *fakeAuthenticator) Authenticate(_ context.Context, authHeader string) (*authn.Principal, error) {
	f.got = authHeader
	if f.err != nil {
		return nil, f.err
	}
	return f.principal, nil
}
