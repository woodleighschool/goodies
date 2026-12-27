package authn

import (
	"encoding/json"
	"math"
	"net/http"
	"strconv"
	"time"

	"golang.org/x/time/rate"
)

// LimitPasswordLogin admits 10 attempts per minute with a burst of 4.
// Mount it once on password login, before session loading and body validation.
func LimitPasswordLogin(next http.Handler) http.Handler {
	limiter := rate.NewLimiter(rate.Every(time.Minute/10), 4)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if limiter.Allow() {
			next.ServeHTTP(w, r)
			return
		}
		seconds := max(int(math.Ceil((1-limiter.Tokens())/float64(limiter.Limit()))), 1)
		w.Header().Set("Content-Type", "application/problem+json")
		w.Header().Set("Retry-After", strconv.Itoa(seconds))
		w.WriteHeader(http.StatusTooManyRequests)
		_ = json.NewEncoder(w).Encode(struct {
			Title  string `json:"title"`
			Status int    `json:"status"`
			Detail string `json:"detail"`
		}{http.StatusText(http.StatusTooManyRequests), http.StatusTooManyRequests, "too many login attempts; try again shortly"})
	})
}
