package bloby

import (
	"bytes"
	"encoding/hex"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const testTransferTTL = 17 * time.Minute

func TestFileStoreConfinesTransfersToRoot(t *testing.T) {
	t.Parallel()
	store := newTestFileStore(t)
	outside := t.TempDir()
	path := filepath.Join(outside, "original")
	if err := os.WriteFile(path, []byte("kept"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(store.root, "link")); err != nil {
		t.Fatal(err)
	}
	const key = "link/original"
	if f, err := store.Open(t.Context(), key); err == nil {
		_ = f.Close()
		t.Fatal("opened a file outside storage")
	}
	for _, name := range []string{"../escape", key} {
		if err := store.put(name, strings.NewReader("x"), declare("x")); err == nil {
			t.Fatalf("wrote outside storage through %q", name)
		}
	}
	if err := store.Delete(t.Context(), key); err == nil {
		t.Fatal("deleted a file outside storage")
	}
	if got, err := fs.ReadFile(os.DirFS(outside), "original"); err != nil || string(got) != "kept" {
		t.Fatalf("external file changed: %q, %v", got, err)
	}
}

func TestNewFileBackendRequiresExactCapabilityKey(t *testing.T) {
	t.Parallel()
	for _, key := range []string{
		"",
		strings.Repeat("42", 31),
		strings.Repeat("42", 33),
		strings.Repeat("zz", 32),
	} {
		_, err := newBackend(t.Context(), Config{
			Kind:        KindFile,
			TransferTTL: time.Minute,
			File: FileConfig{
				Root:             t.TempDir(),
				BaseURL:          "https://woodstar.example",
				CapabilityKeyHex: key,
			},
		})
		if err == nil {
			t.Fatalf("New with capability key %q returned nil error", key)
		}
	}
}

func TestNewBackendRequiresPositiveTransferTTL(t *testing.T) {
	t.Parallel()
	_, err := newBackend(t.Context(), Config{
		Kind: KindFile,
		File: FileConfig{
			Root:             t.TempDir(),
			BaseURL:          "https://woodstar.example",
			CapabilityKeyHex: testCapabilityKeyHex,
		},
	})
	if err == nil {
		t.Fatal("New with zero transfer TTL returned nil error")
	}
}

func TestFileStoreDeliversObjectDirectly(t *testing.T) {
	t.Parallel()
	store := newTestFileStore(t)
	sha256sum := hashString("icon bytes")
	now := time.Now()
	storageKey := "_objects/7/example/App.png"
	object := Object{
		ID:          7,
		Prefix:      "munki/icons",
		Filename:    "App.png",
		ContentType: "image/png",
		SHA256:      &sha256sum,
		AvailableAt: &now,
		StorageKey:  &storageKey,
	}
	if err := store.put(object.Key(), strings.NewReader("icon bytes"), declare("icon bytes")); err != nil {
		t.Fatalf("Put: %v", err)
	}

	rec := httptest.NewRecorder()
	req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/api/munki/icons/7/content", nil)
	if err := (&Service{backend: store}).Deliver(rec, req, object, DeliveryOptions{
		CacheControl: "private, max-age=86400",
	}); err != nil {
		t.Fatalf("Deliver: %v", err)
	}

	if rec.Code != http.StatusOK || rec.Body.String() != "icon bytes" {
		t.Fatalf("delivery status/body = %d/%q, want 200/icon bytes", rec.Code, rec.Body.String())
	}
	if got := rec.Header().Get("Content-Type"); got != object.ContentType {
		t.Fatalf("Content-Type = %q, want %q", got, object.ContentType)
	}
	if got := rec.Header().Get("Cache-Control"); got != "private, max-age=86400" {
		t.Fatalf("Cache-Control = %q, want private max-age", got)
	}
	if got := rec.Header().Get("ETag"); got != object.ETag() {
		t.Fatalf("ETag = %q, want %q", got, object.ETag())
	}
}

func TestFileStorePresignGetProducesBlobCapability(t *testing.T) {
	t.Parallel()
	store := newTestFileStore(t)
	issuedAfter := time.Now()

	rawURL, err := store.PresignGet(
		t.Context(),
		"munki/icons/7/App Icon.png",
		0,
		getOptions{ContentType: "image/png"},
	)
	if err != nil {
		t.Fatalf("PresignGet: %v", err)
	}

	parsed, err := url.Parse(rawURL)
	if err != nil {
		t.Fatalf("parse URL: %v", err)
	}
	if got := parsed.Scheme + "://" + parsed.Host + parsed.EscapedPath(); got != "https://woodstar.example/storage/munki/icons/7/App%20Icon.png" {
		t.Fatalf("blob URL = %q, want path-bound storage URL", got)
	}
	claims, err := verifyCapability(
		testCapabilityKey,
		parsed.Query().Get("cap"),
		capabilityGet,
		issuedAfter,
	)
	if err != nil {
		t.Fatalf("Verify: %v", err)
	}
	if claims.Key != "munki/icons/7/App Icon.png" {
		t.Fatalf("key = %q, want object key", claims.Key)
	}
	if claims.ContentType != "image/png" {
		t.Fatalf("content type = %q, want image/png", claims.ContentType)
	}
	assertCapabilityExpiry(t, claims.Exp, issuedAfter, time.Now())
}

func TestFileStorePresignPutProducesUploadTarget(t *testing.T) {
	t.Parallel()
	store := newTestFileStore(t)
	issuedAfter := time.Now()
	content := declare("installer bytes")

	target, err := store.PresignPut(
		t.Context(),
		"munki/packages/42/Installer.pkg",
		content,
		0,
	)
	if err != nil {
		t.Fatalf("PresignPut: %v", err)
	}
	if target.Method != http.MethodPut || len(target.Headers) != 0 {
		t.Fatalf("target = %+v, want a PUT without headers", target)
	}
	parsed, err := url.Parse(target.URL)
	if err != nil {
		t.Fatalf("parse URL: %v", err)
	}
	if got := parsed.Scheme + "://" + parsed.Host + parsed.Path; got != "https://woodstar.example/storage/munki/packages/42/Installer.pkg" {
		t.Fatalf("url path = %q, want path-bound storage URL", got)
	}
	claims, err := verifyCapability(
		testCapabilityKey,
		parsed.Query().Get("cap"),
		capabilityPut,
		issuedAfter,
	)
	if err != nil {
		t.Fatalf("Verify: %v", err)
	}
	if claims.Key != "munki/packages/42/Installer.pkg" {
		t.Fatalf("key = %q, want object key", claims.Key)
	}
	if claims.SizeBytes != content.SizeBytes || claims.SHA256 != content.SHA256 {
		t.Fatalf("claims = %+v, want the declared size and SHA-256", claims)
	}
	assertCapabilityExpiry(t, claims.Exp, issuedAfter, time.Now())
	if got := store.TransferOrigin(); got != "https://woodstar.example" {
		t.Fatalf("transfer origin = %q, want https://woodstar.example", got)
	}
}

func TestNewRejectsUnknownKind(t *testing.T) {
	t.Parallel()
	if _, err := newBackend(t.Context(), Config{Kind: "bogus", TransferTTL: time.Minute}); err == nil {
		t.Fatal("New with unknown kind returned nil error")
	}
}

func newTestFileStore(t *testing.T) *fileStore {
	t.Helper()
	store, err := newFileStore(t.TempDir(), "https://woodstar.example", testCapabilityKeyHex, testTransferTTL)
	if err != nil {
		t.Fatalf("newFileStore: %v", err)
	}
	return store
}

func assertCapabilityExpiry(t *testing.T, expiresAt int64, issuedAfter, issuedBefore time.Time) {
	t.Helper()
	minExpiry := issuedAfter.Add(testTransferTTL).Unix()
	maxExpiry := issuedBefore.Add(testTransferTTL).Unix()
	if expiresAt < minExpiry || expiresAt > maxExpiry {
		t.Fatalf("capability expiry = %d, want between %d and %d", expiresAt, minExpiry, maxExpiry)
	}
}

var (
	testCapabilityKey    = bytes.Repeat([]byte{0x42}, 32)
	testCapabilityKeyHex = hex.EncodeToString(testCapabilityKey)
)
