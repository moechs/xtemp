package httpapi

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/moechs/xtemp/internal/config"
	"github.com/moechs/xtemp/internal/repo"
	"github.com/moechs/xtemp/internal/xtemp"
)

var (
	errFileTooLarge      = errors.New("file too large")
	errBadBody           = errors.New("bad request body")
	errInternalIO        = errors.New("internal storage error")
	errUploadIdleTimeout = errors.New("upload body read timed out")
)

const uploadBufferSize = 32 * 1024

// keepSegments select keep mode for PUT and POST uploads. A single-segment PUT
// to one of them is rejected: it would otherwise be read as a filename and
// create a share named after the segment.
var keepSegments = map[string]bool{"keep": true, "upload": true}

func postMode(path string) (string, bool) {
	if path == "/" {
		return repo.ModeOnce, true
	}
	if keepSegments[strings.TrimPrefix(path, "/")] {
		return repo.ModeKeep, true
	}
	return "", false
}

func parsePutPath(path string) (mode, filename string, err error) {
	raw := strings.TrimPrefix(path, "/")
	if raw == "" {
		return "", "", errors.New("filename is required")
	}
	segments := strings.Split(raw, "/")
	if len(segments) == 1 {
		if keepSegments[segments[0]] {
			return "", "", errors.New("reserved path segment requires a filename: use /" + segments[0] + "/<filename>")
		}
		if segments[0] == "" {
			return "", "", errors.New("filename is required")
		}
		return repo.ModeOnce, segments[0], nil
	}
	if keepSegments[segments[0]] {
		if len(segments) != 2 || segments[1] == "" {
			return "", "", errors.New("use /" + segments[0] + "/<filename>")
		}
		return repo.ModeKeep, segments[1], nil
	}
	return "", "", errors.New("nested paths are not supported")
}

func (s *Server) rejectOversizedContentLength(w http.ResponseWriter, r *http.Request, maxSize int64, abort func()) bool {
	if r.ContentLength < 0 {
		return false
	}
	limit := maxSize
	if r.Method == http.MethodPost {
		// Allow multipart boundary and header overhead; exact file size is
		// enforced while streaming the part.
		limit += 1 << 20
	}
	if r.ContentLength > limit {
		abort()
		writeError(w, r, http.StatusRequestEntityTooLarge, fmt.Sprintf("Uploaded file size exceeds maximum allowed size (%s)", formatByteSize(maxSize)))
		return true
	}
	return false
}

func (s *Server) handleUpload(w http.ResponseWriter, r *http.Request) {
	rc := http.NewResponseController(w)
	bodyAborted := false
	abortBody := func() {
		// net/http drains an unread request body before flushing the response;
		// expire the read deadline and close the connection so early errors
		// are delivered even when the client stops sending.
		bodyAborted = true
		w.Header().Set("Connection", "close")
		_ = rc.SetReadDeadline(time.Now())
	}

	var idle *idleDeadlineReader
	if s.cfg.UploadIdleTimeout > 0 || s.cfg.UploadMaxDuration > 0 {
		deadline := time.Time{}
		if s.cfg.UploadMaxDuration > 0 {
			deadline = time.Now().Add(s.cfg.UploadMaxDuration)
		}
		idle = &idleDeadlineReader{rc: rc, r: r.Body, idle: s.cfg.UploadIdleTimeout, deadline: deadline}
		defer func() {
			// Clearing the deadline after a read timeout or an aborted body
			// would let net/http block draining the unread body.
			if !bodyAborted && !idle.timedOut {
				_ = rc.SetReadDeadline(time.Time{})
			}
		}()
		r.Body = idle
	}

	if !s.acquireUploadSlot() {
		abortBody()
		w.Header().Set("Retry-After", "1")
		writeError(w, r, http.StatusServiceUnavailable, "Too many concurrent uploads")
		return
	}
	defer s.releaseUploadSlot()

	ctx := r.Context()
	settings := s.cfg.Runtime().Snapshot()
	maxSize := settings.MaxUploadSize
	now := s.now()
	nowUnix := now.Unix()

	var mode, filename string
	var src io.Reader
	closeSrc := func() {}
	var drain func() error

	if r.Method == http.MethodPost {
		m, ok := postMode(r.URL.Path)
		if !ok {
			abortBody()
			writeError(w, r, http.StatusNotFound, "Not Found")
			return
		}
		mode = m
		if s.rejectOversizedContentLength(w, r, maxSize, abortBody) {
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, maxSize+1<<20)
		mr, err := r.MultipartReader()
		if err != nil {
			abortBody()
			writeError(w, r, http.StatusBadRequest, "Failed to parse multipart form")
			return
		}
		drain = func() error {
			for {
				part, err := mr.NextPart()
				if errors.Is(err, io.EOF) {
					break
				}
				if err != nil {
					return err
				}
				if _, err := io.Copy(io.Discard, part); err != nil {
					_ = part.Close()
					return err
				}
				if err := part.Close(); err != nil {
					return err
				}
			}
			_, err := io.Copy(io.Discard, r.Body)
			return err
		}
		found := false
		for {
			part, err := mr.NextPart()
			if errors.Is(err, io.EOF) {
				break
			}
			if err != nil {
				abortBody()
				if errors.Is(err, errUploadIdleTimeout) {
					writeError(w, r, http.StatusRequestTimeout, "Upload timed out")
					return
				}
				writeError(w, r, http.StatusBadRequest, "Failed to read multipart form")
				return
			}
			if part.FormName() != "file" {
				_ = part.Close()
				continue
			}
			sanitized, err := xtemp.SanitizeFilename(part.FileName())
			if err != nil {
				_ = part.Close()
				abortBody()
				writeError(w, r, http.StatusBadRequest, "Invalid filename provided")
				return
			}
			filename = sanitized
			src = part
			closeSrc = func() { _ = part.Close() }
			found = true
			break
		}
		if !found {
			writeError(w, r, http.StatusBadRequest, "Failed to get file from form")
			return
		}
	} else {
		m, fn, err := parsePutPath(r.URL.Path)
		if err != nil {
			abortBody()
			writeError(w, r, http.StatusBadRequest, err.Error())
			return
		}
		mode = m
		sanitized, err := xtemp.SanitizeFilename(fn)
		if err != nil {
			abortBody()
			writeError(w, r, http.StatusBadRequest, "Invalid filename provided")
			return
		}
		filename = sanitized
		if s.rejectOversizedContentLength(w, r, maxSize, abortBody) {
			return
		}
		src = r.Body
	}
	defer closeSrc()

	tmpPath, hash, size, err := spoolUpload(ctx, src, maxSize, s.cfg.TmpPath)
	if err != nil {
		abortBody()
		switch {
		case errors.Is(err, errUploadIdleTimeout):
			writeError(w, r, http.StatusRequestTimeout, "Upload timed out")
		case errors.Is(err, errFileTooLarge):
			writeError(w, r, http.StatusRequestEntityTooLarge, fmt.Sprintf("Uploaded file size exceeds maximum allowed size (%s)", formatByteSize(maxSize)))
		case errors.Is(err, errBadBody):
			s.logger.Warn("upload body read failed", "error", err)
			writeError(w, r, http.StatusBadRequest, "Failed to read upload body")
		default:
			s.logger.Error("upload spool failed", "error", err)
			writeError(w, r, http.StatusInternalServerError, "Failed to save file")
		}
		return
	}
	defer os.Remove(tmpPath)
	if drain != nil {
		if err := drain(); err != nil {
			abortBody()
			if errors.Is(err, errUploadIdleTimeout) {
				writeError(w, r, http.StatusRequestTimeout, "Upload timed out")
			} else {
				writeError(w, r, http.StatusBadRequest, "Failed to read multipart form")
			}
			return
		}
	}

	backend := s.cfg.StorageType
	if _, err := s.ensureBlob(ctx, hash, size, tmpPath, backend); err != nil {
		s.logger.Error("store blob failed", "hash", hash, "error", err)
		writeError(w, r, http.StatusInternalServerError, "Failed to save file")
		return
	}

	method := "put"
	if r.Method == http.MethodPost {
		method = "post"
	}
	upload := &repo.Upload{
		BlobHash:         hash,
		OriginalFilename: filename,
		Size:             size,
		StorageBackend:   backend,
		DownloadMode:     mode,
		ClientIP:         s.clientIP(r),
		UserAgent:        sanitizeUserAgent(r.UserAgent()),
		UploadMethod:     method,
		UploadedAt:       nowUnix,
		ExpiresAt:        nowUnix + settings.RetentionSeconds,
	}
	shareID, err := s.createUpload(ctx, upload)
	if err != nil {
		s.logger.Error("create upload record failed", "error", err)
		writeError(w, r, http.StatusInternalServerError, "Failed to save upload record")
		return
	}
	// Re-check the blob after the share row exists. A concurrent cleanup may
	// have selected the blob as orphaned just before the row was inserted;
	// ensureBlob waits for purging to finish and republishes the content.
	if _, err := s.ensureBlob(ctx, hash, size, tmpPath, backend); err != nil {
		s.logger.Error("re-ensure blob after share creation failed", "hash", hash, "share_id", shareID, "error", err)
		s.compensateFailedUpload(shareID)
		writeError(w, r, http.StatusInternalServerError, "Failed to save file")
		return
	}

	downloadURL := s.shareURL(r, shareID, filename)
	qrURL := s.qrURL(r, shareID, filename)
	if wantsText(r) {
		s.writeUploadText(w, mode, size, filename, downloadURL, qrURL, upload.ExpiresAt)
		return
	}
	if mode == repo.ModeOnce {
		writeJSON(w, http.StatusCreated, "File uploaded successfully", map[string]any{
			"id":            shareID,
			"filepath":      filename,
			"url":           downloadURL,
			"qr_url":        qrURL,
			"size":          size,
			"download_mode": repo.ModeOnce,
			"notice":        "This link can be downloaded only once. It will be removed automatically after the first download.",
		})
		return
	}
	writeJSON(w, http.StatusCreated, "File uploaded successfully", map[string]any{
		"id":             shareID,
		"filepath":       filename,
		"url":            downloadURL,
		"qr_url":         qrURL,
		"delete_url":     downloadURL,
		"delete_command": "curl -f -X DELETE " + shellQuote(downloadURL),
		"size":           size,
		"download_mode":  repo.ModeKeep,
		"expires_at":     xtemp.FormatTime(time.Unix(upload.ExpiresAt, 0)),
	})
}

// compensateFailedUpload removes the not-yet-returned share row after the
// post-insert blob check fails. A detached context is used because the
// request context may already be canceled.
func (s *Server) compensateFailedUpload(shareID string) {
	cleanupCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if _, err := s.repo.DeleteUploadByShareID(cleanupCtx, shareID); err != nil {
		s.logger.Error("remove failed upload record failed", "share_id", shareID, "error", err)
	}
}

func (s *Server) writeUploadText(w http.ResponseWriter, mode string, size int64, filename, downloadURL, qrURL string, expiresAt int64) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.WriteHeader(http.StatusCreated)
	expires := formatExpiryTime(expiresAt)
	if mode == repo.ModeOnce {
		fmt.Fprintf(w,
			"\n✔ Success - uploaded %s (%s)\n"+
				"  Expires after 1 download or on %s, whichever comes first\n\n"+
				"Download (run one):\n"+
				"  wget %s\n"+
				"  curl -fLO --no-clobber %s\n\n"+
				"QR Code:\n"+
				"  %s\n\n",
			filename, formatByteSize(size), expires,
			shellQuote(downloadURL), shellQuote(downloadURL), qrURL)
		return
	}
	fmt.Fprintf(w,
		"\n✔ Success - uploaded %s (%s)\n"+
			"  Expires on %s\n\n"+
			"Download:\n"+
			"  wget %s\n"+
			"  curl -fLO --no-clobber %s\n\n"+
			"Delete:\n"+
			"  curl -f -X DELETE %s\n\n"+
			"QR Code:\n"+
			"  %s\n\n",
		filename, formatByteSize(size), expires,
		shellQuote(downloadURL), shellQuote(downloadURL), shellQuote(downloadURL), qrURL)
}

func formatExpiryTime(unix int64) string {
	return time.Unix(unix, 0).In(time.Local).Format("2006-01-02 15:04 -07:00")
}

func shellQuote(value string) string {
	return "'" + strings.ReplaceAll(value, "'", "'\\''") + "'"
}

func (s *Server) createUpload(ctx context.Context, u *repo.Upload) (string, error) {
	var lastErr error
	for i := 0; i < 5; i++ {
		id, err := xtemp.NewShareID()
		if err != nil {
			return "", err
		}
		u.ShareID = id
		if err := s.repo.CreateUpload(ctx, u); err == nil {
			return id, nil
		} else {
			lastErr = err
		}
	}
	return "", lastErr
}

func spoolUpload(ctx context.Context, src io.Reader, maxSize int64, tmpDir string) (string, string, int64, error) {
	if err := os.MkdirAll(tmpDir, 0o750); err != nil {
		return "", "", 0, fmt.Errorf("%w: %v", errInternalIO, err)
	}
	f, err := os.CreateTemp(tmpDir, "upload-*")
	if err != nil {
		return "", "", 0, fmt.Errorf("%w: %v", errInternalIO, err)
	}
	tmpName := f.Name()
	hasher := sha256.New()
	limited := &io.LimitedReader{R: src, N: maxSize + 1}
	buf := make([]byte, uploadBufferSize)
	written, copyErr := io.CopyBuffer(io.MultiWriter(f, hasher), &contextReader{ctx: ctx, r: limited}, buf)
	closeErr := f.Close()
	if copyErr != nil {
		os.Remove(tmpName)
		if errors.Is(copyErr, errUploadIdleTimeout) {
			return "", "", 0, copyErr
		}
		if errors.Is(copyErr, context.Canceled) || errors.Is(copyErr, context.DeadlineExceeded) {
			return "", "", 0, copyErr
		}
		return "", "", 0, fmt.Errorf("%w: %v", errBadBody, copyErr)
	}
	if closeErr != nil {
		os.Remove(tmpName)
		return "", "", 0, fmt.Errorf("%w: %v", errInternalIO, closeErr)
	}
	if written > maxSize {
		os.Remove(tmpName)
		return "", "", 0, errFileTooLarge
	}
	return tmpName, xtemp.EncodeHash(hasher.Sum(nil)), written, nil
}

func (s *Server) ensureBlob(ctx context.Context, hash string, size int64, tmpPath, backend string) (bool, error) {
	for attempt := 0; attempt < 100; attempt++ {
		if err := ctx.Err(); err != nil {
			return false, err
		}
		rec, err := s.repo.GetBlob(ctx, hash)
		if errors.Is(err, repo.ErrNotFound) {
			if err := s.repo.InsertBlobIfAbsent(ctx, hash, size, backend, s.now().Unix()); err != nil {
				return false, err
			}
			rec, err = s.repo.GetBlob(ctx, hash)
			if err != nil {
				return false, err
			}
		} else if err != nil {
			return false, err
		}

		switch rec.State {
		case repo.BlobActive:
			if config.StorageFamily(rec.StorageBackend) != config.StorageFamily(backend) {
				return false, fmt.Errorf("blob %s is stored in backend %q but configured backend is %q", hash, rec.StorageBackend, backend)
			}
			return true, nil
		case repo.BlobCreating:
			if rec.StorageBackend != backend {
				if err := s.repo.UpdateCreatingBlobBackend(ctx, hash, backend, s.now().Unix()); err != nil {
					return false, err
				}
			}
			if err := s.putFromTemp(ctx, hash, tmpPath, size); err != nil {
				return false, err
			}
			ok, err := s.repo.CASBlobState(ctx, hash, repo.BlobCreating, repo.BlobActive, s.now().Unix())
			if err != nil {
				return false, err
			}
			if ok {
				return false, nil
			}
		case repo.BlobPurged:
			ok, err := s.repo.StartBlobCreatingFromPurged(ctx, hash, backend, s.now().Unix())
			if err != nil {
				return false, err
			}
			if !ok {
				continue
			}
			if err := s.putFromTemp(ctx, hash, tmpPath, size); err != nil {
				_, _ = s.repo.CASBlobState(ctx, hash, repo.BlobCreating, repo.BlobPurged, s.now().Unix())
				return false, err
			}
			ok, err = s.repo.CASBlobState(ctx, hash, repo.BlobCreating, repo.BlobActive, s.now().Unix())
			if err != nil {
				return false, err
			}
			if ok {
				return false, nil
			}
		case repo.BlobPurging:
			timer := time.NewTimer(100 * time.Millisecond)
			select {
			case <-ctx.Done():
				timer.Stop()
				return false, ctx.Err()
			case <-timer.C:
			}
		default:
			return false, fmt.Errorf("unknown blob state %q", rec.State)
		}
	}
	return false, errors.New("timed out coordinating blob state")
}

func (s *Server) putFromTemp(ctx context.Context, hash, tmpPath string, size int64) error {
	f, err := os.Open(tmpPath)
	if err != nil {
		return fmt.Errorf("open upload temp: %w", err)
	}
	defer f.Close()
	return s.store.Put(ctx, hash, f, size)
}

type idleDeadlineReader struct {
	rc       *http.ResponseController
	r        io.ReadCloser
	idle     time.Duration
	deadline time.Time
	timedOut bool
}

func (d *idleDeadlineReader) Close() error { return d.r.Close() }

func (d *idleDeadlineReader) Read(p []byte) (int, error) {
	if !d.deadline.IsZero() && !time.Now().Before(d.deadline) {
		d.timedOut = true
		return 0, fmt.Errorf("%w: upload duration exceeded", errUploadIdleTimeout)
	}
	if d.idle > 0 || !d.deadline.IsZero() {
		deadline := d.deadline
		if d.idle > 0 {
			idleDeadline := time.Now().Add(d.idle)
			if deadline.IsZero() || idleDeadline.Before(deadline) {
				deadline = idleDeadline
			}
		}
		_ = d.rc.SetReadDeadline(deadline)
	}
	n, err := d.r.Read(p)
	if err != nil && !errors.Is(err, io.EOF) {
		var netErr net.Error
		if errors.Is(err, os.ErrDeadlineExceeded) || (errors.As(err, &netErr) && netErr.Timeout()) {
			d.timedOut = true
			return n, fmt.Errorf("%w: %v", errUploadIdleTimeout, err)
		}
	}
	return n, err
}

type contextReader struct {
	ctx context.Context
	r   io.Reader
}

func (c *contextReader) Read(p []byte) (int, error) {
	if err := c.ctx.Err(); err != nil {
		return 0, err
	}
	return c.r.Read(p)
}
