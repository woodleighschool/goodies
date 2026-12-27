package authn

import (
	"errors"
	"net/http"
	"net/url"

	"github.com/woodleighschool/goodies/auth/v2/internal/authlog"
	authoidc "github.com/woodleighschool/goodies/auth/v2/oidc"
)

// SSOStart redirects to the configured identity provider using the loaded session.
func (s *Service) SSOStart(w http.ResponseWriter, r *http.Request) {
	if !s.SSOEnabled() {
		http.Error(w, "sso not configured", http.StatusNotFound)
		return
	}
	authURL, err := s.oidc.Begin(r.Context())
	if err != nil {
		authlog.RequestError(r.Context(), s.logger, "oidc start failed", err, "operation", "oidc-start")
		http.Error(w, "sso sign-in failed", http.StatusInternalServerError)
		return
	}
	http.Redirect(w, r, authURL, http.StatusFound)
}

// SSOCallback verifies the callback and admits the identity before creating a session.
func (s *Service) SSOCallback(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query()
	if providerErr := query.Get("error"); providerErr != "" {
		s.redirectSSOError(w, r, providerErr)
		return
	}
	state, code := query.Get("state"), query.Get("code")
	if state == "" || code == "" {
		s.redirectSSOError(w, r, "missing state or code")
		return
	}
	if err := s.completeSSO(r.Context(), state, code); err != nil {
		message := oidcUserMessage(err)
		if message == "sso sign-in failed" {
			authlog.RequestError(r.Context(), s.logger, "oidc callback failed", err, "operation", "oidc-callback")
		}
		s.redirectSSOError(w, r, message)
		return
	}
	http.Redirect(w, r, s.successRedirect, http.StatusFound)
}

func oidcUserMessage(err error) string {
	switch {
	case errors.Is(err, authoidc.ErrStateMismatch):
		return "sso state mismatch; try again"
	case errors.Is(err, authoidc.ErrNonceMismatch):
		return "sso nonce mismatch; try again"
	case errors.Is(err, ErrPrincipalNotFound), errors.Is(err, ErrNotAuthenticated):
		return "no account for this identity"
	case errors.Is(err, errSSOEmailClaimEmpty):
		return "identity provider returned no email"
	default:
		return "sso sign-in failed"
	}
}

func (s *Service) redirectSSOError(w http.ResponseWriter, r *http.Request, message string) {
	target, err := url.Parse(s.failureRedirect)
	if err != nil {
		authlog.RequestError(r.Context(), s.logger, "invalid login redirect", err, "operation", "oidc-callback")
		http.Error(w, "sso sign-in failed", http.StatusInternalServerError)
		return
	}
	query := target.Query()
	query.Set("sso_error", message)
	target.RawQuery = query.Encode()
	http.Redirect(w, r, target.String(), http.StatusFound)
}
