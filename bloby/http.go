package bloby

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"time"
)

// TransferHandler returns the server-hosted transfer endpoint for backend.
// S3 transfers use provider-signed URLs, so its handler always returns 404.
func (s *Service) TransferHandler() http.Handler {
	file, ok := s.backend.(*fileStore)
	if !ok {
		return http.NotFoundHandler()
	}
	return transferHandler{
		store:  file,
		logger: s.logger,
	}
}

type transferHandler struct {
	store  *fileStore
	logger *slog.Logger
}

func (h transferHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		h.get(w, r)
	case http.MethodPut:
		h.put(w, r)
	default:
		w.WriteHeader(http.StatusMethodNotAllowed)
	}
}

func (h transferHandler) get(w http.ResponseWriter, r *http.Request) {
	claims, ok := h.verify(w, r, capabilityGet)
	if !ok {
		return
	}
	if err := h.store.serveKey(
		w,
		r,
		claims.Key,
		serveOptions{ContentType: claims.ContentType, CacheControl: claims.CacheControl},
	); err != nil {
		h.logError(r, "get-storage-object", claims.Key, err)
	}
}

func (h transferHandler) put(w http.ResponseWriter, r *http.Request) {
	claims, ok := h.verify(w, r, capabilityPut)
	if !ok {
		return
	}
	content := Content{SizeBytes: claims.SizeBytes, SHA256: claims.SHA256}
	err := h.store.put(claims.Key, uploadBody{r}, content)
	switch {
	case errors.Is(err, ErrContentMismatch):
		w.WriteHeader(http.StatusBadRequest)
	case err != nil:
		h.logError(r, "put-storage-object", claims.Key, err)
		w.WriteHeader(http.StatusInternalServerError)
	default:
		w.WriteHeader(http.StatusNoContent)
	}
}

// HTTP/1 and HTTP/2 report different read errors on disconnect. Classify
// them here so cancellation cannot mask a failure writing to storage.
type uploadBody struct{ request *http.Request }

func (b uploadBody) Read(p []byte) (int, error) {
	n, err := b.request.Body.Read(p)
	if err != nil && err != io.EOF && b.request.Context().Err() == context.Canceled {
		return n, context.Canceled
	}
	return n, err
}

func (h transferHandler) logError(r *http.Request, operation, key string, err error) {
	logger := h.logger.With("operation", operation)
	if id, ok := ownerID(key); ok {
		logger = logger.With("object_id", id)
	}
	if r.Context().Err() == context.Canceled && errors.Is(err, context.Canceled) {
		logger.DebugContext(r.Context(), "storage transfer canceled", "err", err)
		return
	}
	logger.ErrorContext(r.Context(), "storage transfer failed", "status", http.StatusInternalServerError, "err", err)
}

func (h transferHandler) verify(
	w http.ResponseWriter,
	r *http.Request,
	op string,
) (capabilityClaims, bool) {
	claims, err := verifyCapability(h.store.capabilityKey, r.URL.Query().Get("cap"), op, time.Now())
	requestKey := strings.TrimPrefix(r.URL.Path, "/storage/")
	switch {
	case errors.Is(err, errExpiredCapability):
		w.WriteHeader(http.StatusGone)
		return capabilityClaims{}, false
	case err != nil || claims.Key == "" || requestKey != claims.Key:
		w.WriteHeader(http.StatusUnauthorized)
		return capabilityClaims{}, false
	case op == capabilityPut && (claims.SizeBytes < 0 || !sha256Pattern.MatchString(claims.SHA256)):
		w.WriteHeader(http.StatusUnauthorized)
		return capabilityClaims{}, false
	}
	return claims, true
}
