package bloby

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/iotest"
	"time"
)

func TestDownloadURLServesBytesAndRanges(t *testing.T) {
	t.Parallel()
	service, _ := newFileService(t)
	object, err := service.Write(t.Context(), "munki/packages", "Zoom 7 (84650).pkg", "application/octet-stream", []byte("0123456789"))
	if err != nil {
		t.Fatal(err)
	}
	const policy = "private, max-age=60"
	link, err := service.DownloadURL(t.Context(), *object, time.Minute, DeliveryOptions{CacheControl: policy})
	if err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		name         string
		rangeHeader  string
		status       int
		body         string
		contentRange string
	}{
		{name: "full object", status: http.StatusOK, body: "0123456789"},
		{name: "byte range", rangeHeader: "bytes=2-5", status: http.StatusPartialContent, body: "2345", contentRange: "bytes 2-5/10"},
	} {
		t.Run(test.name, func(t *testing.T) {
			// Clients may send literal parentheses for an escaped filename.
			target := link
			if test.rangeHeader != "" {
				target = strings.NewReplacer("%28", "(", "%29", ")").Replace(link)
			}
			req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, target, nil)
			req.Header.Set("Range", test.rangeHeader)
			rec := httptest.NewRecorder()
			service.TransferHandler().ServeHTTP(rec, req)
			if rec.Code != test.status || rec.Body.String() != test.body {
				t.Fatalf("response = %d/%q, want %d/%q", rec.Code, rec.Body.String(), test.status, test.body)
			}
			for header, want := range map[string]string{
				"Content-Range": test.contentRange, "Content-Type": object.ContentType, "Cache-Control": policy,
			} {
				if got := rec.Header().Get(header); got != want {
					t.Errorf("%s = %q, want %q", header, got, want)
				}
			}
		})
	}
}

func TestBlobGetRejectsInvalidExpiredAndMissingObjects(t *testing.T) {
	t.Parallel()
	store := newTestFileStore(t)
	router := newBlobTestRouter(store)
	expired := signCapability(testCapabilityKey, capabilityClaims{
		Op:  capabilityGet,
		Key: "munki/icons/1/icon.png",
		Exp: time.Now().Add(-time.Minute).Unix(),
	})
	missing := signCapability(testCapabilityKey, capabilityClaims{
		Op:  capabilityGet,
		Key: "munki/icons/1/icon.png",
		Exp: time.Now().Add(time.Minute).Unix(),
	})

	cases := []struct {
		name string
		cap  string
		want int
	}{
		{name: "invalid", cap: "invalid", want: http.StatusUnauthorized},
		{name: "expired", cap: expired, want: http.StatusGone},
		{name: "missing", cap: missing, want: http.StatusNotFound},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/storage/munki/icons/1/icon.png?cap="+tc.cap, nil)
			router.ServeHTTP(rec, req)
			if rec.Code != tc.want {
				t.Fatalf("status = %d, want %d; body = %q", rec.Code, tc.want, rec.Body.String())
			}
		})
	}
}

func TestBlobPutAdmitsOnlyDeclaredBytes(t *testing.T) {
	t.Parallel()
	store := newTestFileStore(t)
	router := newBlobTestRouter(store)
	const key = "_objects/7/icon.png"
	const declared = "png bytes"
	content := declare(declared)
	token := signCapability(testCapabilityKey, capabilityClaims{
		Op:        capabilityPut,
		Key:       key,
		Exp:       time.Now().Add(time.Minute).Unix(),
		SizeBytes: content.SizeBytes,
		SHA256:    content.SHA256,
	})
	put := func(body string) int {
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, httptest.NewRequestWithContext(t.Context(), http.MethodPut, "/storage/"+key+"?cap="+token, strings.NewReader(body)))
		return rec.Code
	}
	stored := func() (string, bool) {
		reader, err := store.Open(t.Context(), key)
		if errors.Is(err, ErrObjectNotFound) {
			return "", false
		}
		if err != nil {
			t.Fatalf("Open: %v", err)
		}
		defer func() { _ = reader.Close() }()
		body, err := io.ReadAll(reader)
		if err != nil {
			t.Fatalf("ReadAll: %v", err)
		}
		return string(body), true
	}
	refused := map[string]string{
		"other bytes of the declared length": "PNG BYTES",
		"short body":                         "png",
		"oversized body":                     "png bytes and more",
		"empty body":                         "",
	}

	for name, body := range refused {
		if status := put(body); status != http.StatusBadRequest {
			t.Fatalf("%s status = %d, want %d", name, status, http.StatusBadRequest)
		}
		if body, ok := stored(); ok {
			t.Fatalf("%s stored %q at the key", name, body)
		}
	}
	if leftovers, err := os.ReadDir(filepath.Join(store.root, filepath.Dir(key))); err != nil || len(leftovers) != 0 {
		t.Fatalf("refused uploads left %v beside the key: %v", leftovers, err)
	}

	// An oversized body is refused without being read to its end.
	oversized := &countingReader{reader: strings.NewReader(strings.Repeat("x", 1<<20))}
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequestWithContext(t.Context(), http.MethodPut, "/storage/"+key+"?cap="+token, oversized))
	if rec.Code != http.StatusBadRequest || oversized.read > content.SizeBytes+1 {
		t.Fatalf("oversized body: status %d after reading %d bytes of a %d byte declaration", rec.Code, oversized.read, content.SizeBytes)
	}

	if status := put(declared); status != http.StatusNoContent {
		t.Fatalf("declared bytes status = %d, want %d", status, http.StatusNoContent)
	}
	for name, body := range refused {
		if status := put(body); status != http.StatusBadRequest {
			t.Fatalf("%s after upload status = %d, want %d", name, status, http.StatusBadRequest)
		}
		if body, _ := stored(); body != declared {
			t.Fatalf("%s replaced the stored bytes with %q", name, body)
		}
	}
}

func TestBlobPutRejectsCapabilitiesThatAdmitNoContent(t *testing.T) {
	t.Parallel()
	store := newTestFileStore(t)
	router := newBlobTestRouter(store)
	const key = "_objects/7/icon.png"
	content := declare("png bytes")
	expires := time.Now().Add(time.Minute).Unix()
	for name, claims := range map[string]capabilityClaims{
		"read capability":     {Op: capabilityGet, Key: key, Exp: expires},
		"no declaration":      {Op: capabilityPut, Key: key, Exp: expires},
		"malformed SHA-256":   {Op: capabilityPut, Key: key, Exp: expires, SizeBytes: content.SizeBytes, SHA256: "invalid"},
		"negative size":       {Op: capabilityPut, Key: key, Exp: expires, SizeBytes: -1, SHA256: content.SHA256},
		"another object key":  {Op: capabilityPut, Key: "_objects/8/icon.png", Exp: expires, SizeBytes: content.SizeBytes, SHA256: content.SHA256},
		"expired declaration": {Op: capabilityPut, Key: key, Exp: time.Now().Add(-time.Minute).Unix(), SizeBytes: content.SizeBytes, SHA256: content.SHA256},
	} {
		t.Run(name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			router.ServeHTTP(rec, httptest.NewRequestWithContext(t.Context(), http.MethodPut, "/storage/"+key+"?cap="+signCapability(testCapabilityKey, claims), strings.NewReader("png bytes")))
			want := http.StatusUnauthorized
			if claims.Exp < time.Now().Unix() {
				want = http.StatusGone
			}
			if rec.Code != want {
				t.Fatalf("status = %d, want %d", rec.Code, want)
			}
			if _, err := store.Open(t.Context(), key); !errors.Is(err, ErrObjectNotFound) {
				t.Fatalf("refused capability stored bytes: %v", err)
			}
		})
	}
}

func TestBlobRejectsMismatchedPathAndSignedKey(t *testing.T) {
	t.Parallel()
	store := newTestFileStore(t)
	router := newBlobTestRouter(store)
	token := signCapability(testCapabilityKey, capabilityClaims{
		Op:  capabilityGet,
		Key: "munki/icons/7/icon.png",
		Exp: time.Now().Add(time.Minute).Unix(),
	})

	rec := httptest.NewRecorder()
	req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/storage/munki/icons/8/icon.png?cap="+token, nil)
	router.ServeHTTP(rec, req)

	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusUnauthorized)
	}
}

func TestTransferFailureLogs(t *testing.T) {
	t.Parallel()
	const key = "_objects/7/private-report.pdf"
	for _, tc := range []struct {
		name, method          string
		canceled, diskFailure bool
		level                 string
	}{
		{"disconnected upload", http.MethodPut, true, false, "DEBUG"},
		{"read failed on live request", http.MethodPut, false, false, "ERROR"},
		{"disk failure during disconnect", http.MethodPut, true, true, "ERROR"},
		{"download open failure", http.MethodGet, false, true, "ERROR"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			store := newTestFileStore(t)
			if tc.diskFailure {
				if err := os.WriteFile(filepath.Join(store.root, "_objects"), nil, 0o600); err != nil {
					t.Fatal(err)
				}
			}
			var logs bytes.Buffer
			logger := slog.New(slog.NewJSONHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
			handler := (&Service{backend: store, logger: logger}).TransferHandler()
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			if tc.canceled {
				cancel()
			}
			claims := capabilityClaims{Op: capabilityGet, Key: key, Exp: time.Now().Add(time.Minute).Unix()}
			var body io.Reader
			if tc.method == http.MethodPut {
				content := declare("full body")
				claims.Op, claims.SizeBytes, claims.SHA256 = capabilityPut, content.SizeBytes, content.SHA256
				body = io.MultiReader(strings.NewReader("part"), iotest.ErrReader(io.ErrUnexpectedEOF))
			}
			target := "/storage/" + key + "?cap=" + signCapability(testCapabilityKey, claims)
			req := httptest.NewRequestWithContext(ctx, tc.method, target, body)
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)
			if rec.Code != http.StatusInternalServerError {
				t.Fatalf("status = %d", rec.Code)
			}
			var entry struct {
				Level     string
				ObjectID  int64 `json:"object_id"`
				Operation string
				Err       string
			}
			if err := json.Unmarshal(logs.Bytes(), &entry); err != nil {
				t.Fatal(err)
			}
			if entry.Level != tc.level || entry.ObjectID != 7 || entry.Operation == "" || entry.Err == "" {
				t.Fatalf("unexpected diagnostic: %s", logs.String())
			}
			for _, private := range []string{"private-report", store.root, req.URL.Query().Get("cap")} {
				if strings.Contains(logs.String(), private) {
					t.Fatalf("sensitive transfer details in log: %s", logs.String())
				}
			}
			if !tc.diskFailure {
				entries, err := os.ReadDir(filepath.Join(store.root, "_objects", "7"))
				if err != nil || len(entries) != 0 {
					t.Fatalf("interrupted upload left %v: %v", entries, err)
				}
			}
		})
	}
}

func TestTransferRoutesAreNotMountedForS3(t *testing.T) {
	t.Parallel()
	backend, err := newBackend(t.Context(), Config{
		Kind:        KindS3,
		TransferTTL: time.Minute,
		S3: S3Config{
			Bucket:    "woodstar",
			Region:    "ap-southeast-2",
			Endpoint:  "https://uploads.example",
			AccessKey: "test-access-key",
			SecretKey: "test-secret-key",
			PathStyle: true,
		},
	})
	if err != nil {
		t.Fatalf("New S3 backend: %v", err)
	}
	handler := (&Service{backend: backend, logger: testLogger()}).TransferHandler()

	rec := httptest.NewRecorder()
	req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/storage/munki/packages/1/Installer.pkg", nil)
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusNotFound)
	}
}

type countingReader struct {
	reader io.Reader
	read   int64
}

func (r *countingReader) Read(p []byte) (int, error) {
	n, err := r.reader.Read(p)
	r.read += int64(n)
	return n, err
}

func newBlobTestRouter(store backend) http.Handler {
	return (&Service{backend: store, logger: testLogger()}).TransferHandler()
}
