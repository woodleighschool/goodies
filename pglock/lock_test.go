package pglock_test

import (
	"context"
	"errors"
	"hash/maphash"
	"math"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/woodleighschool/goodies/pglock"
)

func testLock(t *testing.T) (*pgxpool.Pool, int64) {
	t.Helper()
	databaseURL := os.Getenv("PGLOCK_TEST_DATABASE_URL")
	if databaseURL == "" {
		t.Skip("PGLOCK_TEST_DATABASE_URL is required for PostgreSQL tests")
	}
	config, err := pgxpool.ParseConfig(databaseURL)
	if err != nil {
		t.Fatal(err)
	}
	config.MaxConns = 1
	pool, err := pgxpool.NewWithConfig(t.Context(), config)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	// Separate processes can run the same test against one database.
	key := maphash.String(maphash.MakeSeed(), t.Name()) & math.MaxInt64
	return pool, int64(key)
}

func TestLockedWorkLeavesPoolAvailable(t *testing.T) {
	pool, key := testLock(t)
	locker := pglock.New(pool, key)
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	acquired, err := locker.Try(ctx, pool.Ping)
	if err != nil || !acquired {
		t.Fatalf("acquired=%t error=%v", acquired, err)
	}
	if err := locker.With(ctx, pool.Ping); err != nil {
		t.Fatal(err)
	}
}

func TestContention(t *testing.T) {
	for _, action := range []string{"release", "cancel"} {
		t.Run(action, func(t *testing.T) {
			pool, key := testLock(t)
			locker := pglock.New(pool, key)
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			// Hold the application key independently on the pool's only connection.
			holder, err := pool.Begin(ctx)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = holder.Rollback(t.Context()) }()
			if _, err := holder.Exec(ctx, "SELECT pg_advisory_xact_lock($1)", key); err != nil {
				t.Fatal(err)
			}
			ran := errors.New("work ran")
			work := func(context.Context) error { return ran }
			if acquired, err := locker.Try(ctx, work); acquired || err != nil {
				t.Fatalf("contended Try: acquired=%t error=%v", acquired, err)
			}
			wait, stop := context.WithCancel(ctx)
			defer stop()
			done := make(chan error, 1)
			go func() { done <- locker.With(wait, work) }()
			// Cancel or release only after PostgreSQL confirms the lock wait.
			for {
				select {
				case err := <-done:
					t.Fatalf("With returned before release or cancellation: %v", err)
				default:
				}
				var blocked bool
				err := holder.QueryRow(ctx, `SELECT EXISTS (
					SELECT 1 FROM pg_locks WHERE locktype = 'advisory'
					AND NOT granted AND pg_backend_pid() = ANY(pg_blocking_pids(pid))
				)`).Scan(&blocked)
				if err != nil {
					t.Fatal(err)
				}
				if blocked {
					break
				}
			}
			want := ran
			if action == "cancel" {
				stop()
				want = context.Canceled
			} else if err := holder.Commit(ctx); err != nil {
				t.Fatal(err)
			}
			select {
			case err := <-done:
				if !errors.Is(err, want) {
					t.Fatalf("With after %s: %v, want %v", action, err, want)
				}
			case <-ctx.Done():
				t.Fatalf("With did not return after %s", action)
			}
		})
	}
}

func TestCallbackFailureAndPanicReleaseLock(t *testing.T) {
	locker := pglock.New(testLock(t))
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	failed := errors.New("work failed")
	acquired, err := locker.Try(ctx, func(context.Context) error { return failed })
	if !acquired || !errors.Is(err, failed) {
		t.Fatalf("acquired=%t error=%v", acquired, err)
	}
	func() {
		defer func() {
			if got := recover(); got != "synthetic panic" {
				t.Errorf("panic=%v", got)
			}
		}()
		_ = locker.With(ctx, func(context.Context) error { panic("synthetic panic") })
	}()
	if err := locker.With(ctx, func(context.Context) error { return nil }); err != nil {
		t.Fatalf("lock not released: %v", err)
	}
}

func TestCancelledWorkReleasesLock(t *testing.T) {
	locker := pglock.New(testLock(t))
	ctx, cancel := context.WithCancel(t.Context())
	err := locker.With(ctx, func(ctx context.Context) error { cancel(); return ctx.Err() })
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("work error=%v", err)
	}
	ctx, timeoutCancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer timeoutCancel()
	if err := locker.With(ctx, func(context.Context) error { return nil }); err != nil {
		t.Fatal(err)
	}
}
