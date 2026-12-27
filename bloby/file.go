package bloby

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// fileStore keeps blobs under a local directory. Keys map to paths beneath root.
type fileStore struct {
	root           string
	baseURL        string
	transferOrigin string
	capabilityKey  []byte
	ttl            time.Duration
}

func newFileStore(root, baseURL, capabilityKeyHex string, ttl time.Duration) (*fileStore, error) {
	root = strings.TrimSpace(root)
	if root == "" {
		return nil, errors.New("storage file root is empty")
	}
	capabilityKey, err := hex.DecodeString(capabilityKeyHex)
	if err != nil || len(capabilityKey) != 32 {
		return nil, errors.New("storage capability key must encode exactly 32 bytes as hexadecimal")
	}
	origin, err := transferOrigin(baseURL)
	if err != nil {
		return nil, err
	}
	abs, err := filepath.Abs(root)
	if err != nil {
		return nil, fmt.Errorf("resolve storage file root: %w", err)
	}
	if err := os.MkdirAll(abs, 0o750); err != nil {
		return nil, fmt.Errorf("create storage file root: %w", err)
	}
	return &fileStore{
		root:           abs,
		baseURL:        baseURL,
		transferOrigin: origin,
		capabilityKey:  capabilityKey,
		ttl:            ttl,
	}, nil
}

func (s *fileStore) TransferOrigin() string {
	return s.transferOrigin
}

// Storage paths contain the uploader's filename. Keep the failed operation
// and its cause without sending the path to application logs.
func fileError(err error) error {
	if e, ok := errors.AsType[*fs.PathError](err); ok {
		return fmt.Errorf("%s: %w", e.Op, e.Err)
	}
	if e, ok := errors.AsType[*os.LinkError](err); ok {
		return fmt.Errorf("%s: %w", e.Op, e.Err)
	}
	return err
}

func (s *fileStore) Open(_ context.Context, key string) (io.ReadCloser, error) {
	file, err := s.openFile(key)
	if err != nil {
		return nil, err
	}
	return file, nil
}

func (s *fileStore) openFile(key string) (*os.File, error) {
	f, err := os.OpenInRoot(s.root, key)
	if errors.Is(err, os.ErrNotExist) {
		return nil, ErrObjectNotFound
	}
	if err != nil {
		return nil, fileError(err)
	}
	return f, nil
}

func (s *fileStore) write(_ context.Context, key, _ string, body []byte, content Content) error {
	return s.put(key, bytes.NewReader(body), content)
}

// Only publish the temporary file after its size and digest match the declaration.
func (s *fileStore) put(key string, r io.Reader, content Content) error {
	root, err := os.OpenRoot(s.root)
	if err != nil {
		return fileError(err)
	}
	defer func() { _ = root.Close() }()
	dir := filepath.Dir(key)
	if err := root.MkdirAll(dir, 0o750); err != nil {
		return fileError(err)
	}
	tmpName := filepath.Join(dir, ".upload-"+rand.Text())
	tmp, err := root.OpenFile(tmpName, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return fileError(err)
	}
	defer func() { _ = root.Remove(tmpName) }()
	sum := sha256.New()
	// One byte past the declaration exposes an oversized body without storing it.
	written, err := io.Copy(io.MultiWriter(tmp, sum), io.LimitReader(r, content.SizeBytes+1))
	if err != nil {
		_ = tmp.Close()
		return fileError(err)
	}
	if err := tmp.Close(); err != nil {
		return fileError(err)
	}
	if written != content.SizeBytes || hex.EncodeToString(sum.Sum(nil)) != content.SHA256 {
		return contentMismatch("body is not the declared %d bytes", content.SizeBytes)
	}
	return fileError(root.Rename(tmpName, key))
}

func (s *fileStore) Delete(_ context.Context, key string) error {
	root, err := os.OpenRoot(s.root)
	if err != nil {
		return fileError(err)
	}
	defer func() { _ = root.Close() }()
	if err := root.Remove(key); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fileError(err)
	}
	// The parent can still hold an in-flight upload.
	_ = root.Remove(filepath.Dir(key))
	return nil
}

func (s *fileStore) PresignGet(
	_ context.Context,
	key string,
	ttl time.Duration,
	opts getOptions,
) (string, error) {
	return s.blobURL(capabilityClaims{
		Op:           capabilityGet,
		Key:          key,
		Exp:          time.Now().Add(s.expires(ttl)).Unix(),
		ContentType:  opts.ContentType,
		CacheControl: opts.CacheControl,
	})
}

func (s *fileStore) PresignPut(
	_ context.Context,
	key string,
	content Content,
	ttl time.Duration,
) (UploadTarget, error) {
	url, err := s.blobURL(capabilityClaims{
		Op:        capabilityPut,
		Key:       key,
		Exp:       time.Now().Add(s.expires(ttl)).Unix(),
		SizeBytes: content.SizeBytes,
		SHA256:    content.SHA256,
	})
	if err != nil {
		return UploadTarget{}, err
	}
	return UploadTarget{
		URL:    url,
		Method: http.MethodPut,
	}, nil
}

func (s *fileStore) blobURL(claims capabilityClaims) (string, error) {
	token := signCapability(s.capabilityKey, claims)
	blobURL, err := url.Parse(strings.TrimRight(s.baseURL, "/") + "/storage/" + escapePath(claims.Key))
	if err != nil {
		return "", err
	}
	values := blobURL.Query()
	values.Set("cap", token)
	blobURL.RawQuery = values.Encode()
	return blobURL.String(), nil
}

func escapePath(value string) string {
	parts := strings.Split(value, "/")
	for i, part := range parts {
		parts[i] = url.PathEscape(part)
	}
	return strings.Join(parts, "/")
}

func (s *fileStore) expires(ttl time.Duration) time.Duration {
	return ttlOrDefault(ttl, s.ttl)
}

// put already verified the digest. Use one open file for both the size
// check and type detection so deletion cannot race a second open.
func (s *fileStore) inspect(_ context.Context, key string, content Content) ([]byte, error) {
	file, err := s.openFile(key)
	if err != nil {
		return nil, err
	}
	defer func() { _ = file.Close() }()
	info, err := file.Stat()
	if err != nil {
		return nil, fileError(err)
	}
	if info.Size() != content.SizeBytes {
		return nil, contentMismatch("storage holds %d bytes, declared %d", info.Size(), content.SizeBytes)
	}
	head, err := io.ReadAll(io.LimitReader(file, contentTypeHeadBytes))
	return head, fileError(err)
}

func (s *fileStore) expiredObjects(ctx context.Context, before time.Time) ([]string, error) {
	root, err := os.OpenRoot(s.root)
	if err != nil {
		return nil, err
	}
	defer func() { _ = root.Close() }()
	var keys []string
	err = fs.WalkDir(root.FS(), strings.TrimSuffix(objectPrefix, "/"), func(path string, entry fs.DirEntry, walkErr error) error {
		if errors.Is(walkErr, os.ErrNotExist) {
			return nil
		}
		if walkErr != nil {
			return walkErr
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if entry.IsDir() {
			return nil
		}
		info, err := entry.Info()
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		if err != nil {
			return err
		}
		if info.ModTime().Before(before) {
			keys = append(keys, path)
		}
		return nil
	})
	return keys, fileError(err)
}
