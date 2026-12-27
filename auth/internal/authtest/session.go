package authtest

import (
	"context"
	"testing"
	"time"

	"github.com/alexedwards/scs/v2"
	"github.com/alexedwards/scs/v2/memstore"
)

// Session returns a loaded browser session without starting cleanup goroutines.
func Session(t *testing.T) (*scs.SessionManager, context.Context) {
	t.Helper()
	sessions := &scs.SessionManager{
		Store:    memstore.NewWithCleanupInterval(0),
		Codec:    scs.GobCodec{},
		Lifetime: time.Hour,
		Cookie:   scs.SessionCookie{Name: "session", Path: "/", HttpOnly: true},
	}
	ctx, err := sessions.Load(t.Context(), "")
	if err != nil {
		t.Fatal(err)
	}
	return sessions, ctx
}
