package httpapi

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"time"

	"github.com/moechs/xtemp/internal/config"
	"github.com/moechs/xtemp/internal/repo"
	"github.com/moechs/xtemp/internal/store"
	"github.com/moechs/xtemp/internal/xtemp"
)

func (s *Server) handleDownload(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	w.Header().Set("Cache-Control", "no-store")
	shareID := r.PathValue("shareID")
	rawName := r.PathValue("filename")
	if !xtemp.ValidateShareID(shareID) {
		writeError(w, r, http.StatusNotFound, "File not found")
		return
	}
	filename, err := xtemp.SanitizeFilename(rawName)
	if err != nil {
		writeError(w, r, http.StatusNotFound, "File not found")
		return
	}
	up, err := s.repo.GetUpload(ctx, shareID)
	if err != nil {
		if !errors.Is(err, repo.ErrNotFound) {
			s.logger.Error("load upload failed", "share_id", shareID, "error", err)
		}
		writeError(w, r, http.StatusNotFound, "File not found")
		return
	}
	now := s.now().Unix()
	if up.OriginalFilename != filename || up.DeletedAt != nil || up.ExpiresAt <= now {
		writeError(w, r, http.StatusNotFound, "File not found")
		return
	}
	blob, err := s.repo.GetBlob(ctx, up.BlobHash)
	if err != nil || blob.State != repo.BlobActive {
		writeError(w, r, http.StatusNotFound, "File not found")
		return
	}
	if config.StorageFamily(blob.StorageBackend) != s.cfg.StorageFamily() {
		s.logger.Error("blob storage backend mismatch", "hash", blob.Hash, "blob_backend", blob.StorageBackend, "configured_backend", s.cfg.StorageType)
		writeError(w, r, http.StatusInternalServerError, "Storage backend configuration mismatch")
		return
	}

	rt := s.cfg.Runtime().Snapshot()
	useProxy := s.cfg.StorageType == config.StorageLocal || rt.ProxyDownload
	etag := `"` + up.BlobHash + `"`
	isHead := r.Method == http.MethodHead
	isKeep := up.DownloadMode == repo.ModeKeep

	if isHead {
		w.Header().Set("Content-Type", "application/octet-stream")
		w.Header().Set("Content-Disposition", xtemp.ContentDisposition(filename))
		w.Header().Set("ETag", etag)
		if isKeep {
			w.Header().Set("Accept-Ranges", "bytes")
		}
		w.Header().Set("Content-Length", strconv.FormatInt(blob.Size, 10))
		w.WriteHeader(http.StatusOK)
		return
	}

	if !useProxy {
		ttlSeconds := rt.PresignExpirySeconds
		if remaining := up.ExpiresAt - now; remaining < ttlSeconds {
			ttlSeconds = remaining
		}
		presignExpiresAt := now + ttlSeconds
		ttl := time.Duration(ttlSeconds) * time.Second
		presigned, err := s.store.PresignGet(ctx, up.BlobHash, filename, ttl)
		if err != nil {
			s.logger.Error("presign get object failed", "hash", up.BlobHash, "error", err)
			writeError(w, r, http.StatusBadGateway, "Failed to generate download URL")
			return
		}
		if !isKeep {
			ok, err := s.repo.ConsumeOnceUpload(ctx, shareID, filename, now, s.clientIP(r), presignExpiresAt)
			if err != nil {
				s.logger.Error("consume once upload failed", "share_id", shareID, "error", err)
				writeError(w, r, http.StatusInternalServerError, "Failed to process download")
				return
			}
			if !ok {
				writeError(w, r, http.StatusNotFound, "File not found")
				return
			}
		}
		if isKeep {
			if err := s.repo.RecordDownload(ctx, shareID, now, presignExpiresAt); err != nil {
				s.logger.Error("record download failed", "share_id", shareID, "error", err)
				writeError(w, r, http.StatusInternalServerError, "Failed to process download")
				return
			}
		}
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Location", presigned)
		w.WriteHeader(http.StatusFound)
		return
	}

	size := blob.Size
	if isKeep && etagMatches(r.Header.Get("If-None-Match"), etag) {
		w.Header().Set("ETag", etag)
		w.WriteHeader(http.StatusNotModified)
		return
	}

	if !isKeep {
		// Open before claiming so a missing or unreadable blob does not consume
		// the one-time link, and an already open descriptor survives cleanup.
		obj, err := s.store.Open(ctx, up.BlobHash, 0, -1)
		if err != nil {
			s.logger.Error("open blob failed", "hash", up.BlobHash, "error", err)
			if errors.Is(err, store.ErrNotFound) {
				writeError(w, r, http.StatusNotFound, "File not found")
			} else {
				writeError(w, r, http.StatusInternalServerError, "Failed to open file")
			}
			return
		}
		defer obj.Body.Close()
		ok, err := s.repo.ConsumeOnceUpload(ctx, shareID, filename, now, s.clientIP(r), 0)
		if err != nil {
			s.logger.Error("consume once upload failed", "share_id", shareID, "error", err)
			writeError(w, r, http.StatusInternalServerError, "Failed to process download")
			return
		}
		if !ok {
			writeError(w, r, http.StatusNotFound, "File not found")
			return
		}
		w.Header().Set("Content-Type", "application/octet-stream")
		w.Header().Set("Content-Disposition", xtemp.ContentDisposition(filename))
		w.Header().Set("ETag", etag)
		w.Header().Set("Content-Length", strconv.FormatInt(size, 10))
		w.WriteHeader(http.StatusOK)
		if _, err := io.Copy(w, obj.Body); err != nil && !errors.Is(err, context.Canceled) {
			s.logger.Warn("stream download interrupted", "share_id", shareID, "error", err)
		}
		return
	}

	offset, length := int64(0), int64(-1)
	status := http.StatusOK
	rr := parseRangeHeader(r.Header.Get("Range"), size)
	if rr.unsatisfiable {
		w.Header().Set("Content-Range", fmt.Sprintf("bytes */%d", size))
		w.WriteHeader(http.StatusRequestedRangeNotSatisfiable)
		return
	}
	if rr.partial {
		offset, length = rr.offset, rr.length
		status = http.StatusPartialContent
	}
	obj, err := s.store.Open(ctx, up.BlobHash, offset, length)
	if err != nil {
		s.logger.Error("open blob failed", "hash", up.BlobHash, "error", err)
		if errors.Is(err, store.ErrNotFound) {
			writeError(w, r, http.StatusNotFound, "File not found")
		} else {
			writeError(w, r, http.StatusInternalServerError, "Failed to open file")
		}
		return
	}
	defer obj.Body.Close()
	if err := s.repo.RecordDownload(ctx, shareID, now, 0); err != nil {
		s.logger.Warn("record download failed", "share_id", shareID, "error", err)
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Disposition", xtemp.ContentDisposition(filename))
	w.Header().Set("ETag", etag)
	w.Header().Set("Accept-Ranges", "bytes")
	if rr.partial {
		w.Header().Set("Content-Range", contentRange(offset, length, size))
		w.Header().Set("Content-Length", strconv.FormatInt(length, 10))
	} else {
		w.Header().Set("Content-Length", strconv.FormatInt(size, 10))
	}
	w.WriteHeader(status)
	if _, err := io.Copy(w, obj.Body); err != nil && !errors.Is(err, context.Canceled) {
		s.logger.Warn("stream download interrupted", "share_id", shareID, "error", err)
	}
}

func (s *Server) handleDelete(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	shareID := r.PathValue("shareID")
	if !xtemp.ValidateShareID(shareID) {
		writeError(w, r, http.StatusNotFound, "File not found")
		return
	}
	filename, err := xtemp.SanitizeFilename(r.PathValue("filename"))
	if err != nil {
		writeError(w, r, http.StatusBadRequest, "Invalid filename")
		return
	}
	now := s.now().Unix()
	up, err := s.repo.GetUpload(ctx, shareID)
	if err != nil {
		if !errors.Is(err, repo.ErrNotFound) {
			s.logger.Error("load upload for delete failed", "share_id", shareID, "error", err)
		}
		writeError(w, r, http.StatusNotFound, "File not found")
		return
	}
	if up.OriginalFilename != filename || up.DeletedAt != nil || up.ExpiresAt <= now {
		writeError(w, r, http.StatusNotFound, "File not found")
		return
	}
	ok, err := s.repo.SoftDeleteUpload(ctx, shareID, filename, now, s.clientIP(r))
	if err != nil {
		s.logger.Error("soft delete failed", "share_id", shareID, "error", err)
		writeError(w, r, http.StatusInternalServerError, "Failed to delete file")
		return
	}
	if !ok {
		writeError(w, r, http.StatusNotFound, "File not found")
		return
	}
	if wantsText(r) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Cache-Control", "no-store")
		w.WriteHeader(http.StatusOK)
		_, _ = fmt.Fprintf(w, "✔ Successfully deleted %s\n", filename)
		return
	}
	writeJSON(w, http.StatusOK, fmt.Sprintf("Successfully deleted %s", filename), nil)
}

func (s *Server) handleHealthz(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, "ok", map[string]any{"status": "ok"})
}

func (s *Server) handleReadyz(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := contextWithTimeout(r, 2*time.Second)
	defer cancel()
	if err := s.repo.Ping(ctx); err != nil {
		s.logger.Warn("readiness database check failed", "error", err)
		writeError(w, r, http.StatusServiceUnavailable, "Service unavailable")
		return
	}
	if err := s.store.Health(ctx); err != nil {
		s.logger.Warn("readiness storage check failed", "error", err)
		writeError(w, r, http.StatusServiceUnavailable, "Service unavailable")
		return
	}
	writeJSON(w, http.StatusOK, "ready", map[string]any{"status": "ready"})
}
