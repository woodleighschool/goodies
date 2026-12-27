package logging_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"
	"github.com/woodleighschool/goodies/logging"
)

type record struct {
	Level, Msg, Path, Stack, Err, Operation string
	Status                                  int
	RequestID                               string `json:"request_id"`
	ClientIP                                string `json:"client_ip"`
}

func readRecord(t *testing.T, logs *bytes.Buffer) record {
	t.Helper()
	var entry record
	if err := json.Unmarshal(logs.Bytes(), &entry); err != nil {
		t.Fatalf("expected 1 JSON record, got %q: %v", logs.String(), err)
	}
	if strings.Contains(logs.String(), "private-") {
		t.Fatalf("request data in log: %s", logs.String())
	}
	return entry
}

func TestMinimumLevel(t *testing.T) {
	var logs bytes.Buffer
	logger, err := logging.New(&logs, "warn")
	if err != nil {
		t.Fatal(err)
	}
	logger.Info("skipped")
	logger.Warn("recorded")
	if got := readRecord(t, &logs); got.Level != "WARN" || got.Msg != "recorded" {
		t.Fatalf("log = %+v", got)
	}
	if _, err := logging.New(io.Discard, "warning"); err == nil {
		t.Fatal("accepted an invalid log level")
	}
}

func TestRequestErrorDistinguishesClientCancellation(t *testing.T) {
	canceled, cancel := context.WithCancel(t.Context())
	cancel()
	for _, tc := range []struct {
		ctx   context.Context
		err   error
		level string
	}{
		{canceled, fmt.Errorf("load: %w", context.Canceled), "DEBUG"},
		{t.Context(), context.Canceled, "ERROR"},
		{canceled, errors.New("storage offline"), "ERROR"},
		{canceled, context.DeadlineExceeded, "ERROR"},
	} {
		var logs bytes.Buffer
		logger, err := logging.New(&logs, "debug")
		if err != nil {
			t.Fatal(err)
		}
		logging.RequestError(tc.ctx, logger, "session persistence failed", tc.err, "operation", "session")
		if got := readRecord(t, &logs); got.Level != tc.level || got.Operation != "session" || got.Err != tc.err.Error() {
			t.Errorf("%v on %v: got %+v, want %s", tc.err, tc.ctx.Err(), got, tc.level)
		}
	}
}

func TestRequests(t *testing.T) {
	for _, tc := range []struct {
		name   string
		status int
		cancel bool
		level  string
	}{
		{"implicit success", 200, false, "DEBUG"},
		{"rejected on disconnect", 403, true, "WARN"},
		{"failed", 500, false, "ERROR"},
		{"disconnected", 500, true, "DEBUG"},
		{"unmatched", 404, false, "WARN"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var logs bytes.Buffer
			logger, err := logging.New(&logs, "debug")
			if err != nil {
				t.Fatal(err)
			}
			router := chi.NewRouter()
			router.Use(middleware.RequestID, middleware.ClientIPFromRemoteAddr, logging.Requests(logger))
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			path := "/device/{token}"
			router.Get(path, func(w http.ResponseWriter, _ *http.Request) {
				if tc.cancel {
					cancel()
				}
				if tc.status != http.StatusOK {
					w.WriteHeader(tc.status)
				}
			})
			target := "/device/private-token"
			if tc.status == http.StatusNotFound {
				target += "/unknown"
				path = "unmatched"
			}
			req := httptest.NewRequestWithContext(ctx, http.MethodGet, target+"?cap=private-query", nil)
			req.RemoteAddr = "192.0.2.1:1234"
			rec := httptest.NewRecorder()
			router.ServeHTTP(rec, req)
			got := readRecord(t, &logs)
			if got.Level != tc.level || got.Path != path || got.Status != tc.status || rec.Code != tc.status ||
				got.RequestID == "" || got.ClientIP != "192.0.2.1" {
				t.Fatalf("response %d, log %+v", rec.Code, got)
			}
		})
	}
}

func TestPanicBeforeAndAfterResponseStarts(t *testing.T) {
	for _, started := range []bool{false, true} {
		var logs bytes.Buffer
		logger, err := logging.New(&logs, "info")
		if err != nil {
			t.Fatal(err)
		}
		server := httptest.NewServer(logging.Requests(logger)(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			if started {
				_, _ = io.WriteString(w, "partial")
				if err := http.NewResponseController(w).Flush(); err != nil {
					t.Error(err)
				}
				panic(errors.New("cannot marshal response"))
			}
			panic("private-data")
		})))
		t.Cleanup(server.Close)
		req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, server.URL, nil)
		if err != nil {
			t.Fatal(err)
		}
		resp, err := server.Client().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		body, err := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		server.Close()
		if started {
			if resp.StatusCode != 200 || string(body) != "partial" || !errors.Is(err, io.ErrUnexpectedEOF) {
				t.Fatalf("expected truncated stream, got %d %q, %v", resp.StatusCode, body, err)
			}
		} else if resp.StatusCode != 500 || strings.Contains(string(body), "private-data") || err != nil {
			t.Fatalf("expected generic failure, got %d %q, %v", resp.StatusCode, body, err)
		}
		got := readRecord(t, &logs)
		if got.Level != "ERROR" || got.Stack == "" || got.Status != resp.StatusCode {
			t.Fatalf("panic log = %+v", got)
		}
		if started && got.Err != "cannot marshal response" {
			t.Errorf("missing response error in panic log: %q", got.Err)
		}
	}
}

func TestAbortHandlerReachesHTTPServer(t *testing.T) {
	handler := logging.Requests(slog.New(slog.DiscardHandler))(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		panic(http.ErrAbortHandler)
	}))
	defer func() {
		if got, ok := recover().(error); !ok || !errors.Is(got, http.ErrAbortHandler) {
			t.Fatalf("unexpected panic value: %v", got)
		}
	}()
	handler.ServeHTTP(httptest.NewRecorder(), httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/", nil))
}
