// Package httpapi implements XTemp's HTTP interface: anonymous uploads, proxy
// or presigned downloads, logical deletes, configuration APIs and health
// endpoints.
package httpapi

import (
	"encoding/json"
	"fmt"
	"io/fs"
	"log/slog"
	"net/http"
	"os"
	"time"

	"github.com/moechs/xtemp/internal/config"
	"github.com/moechs/xtemp/internal/repo"
	"github.com/moechs/xtemp/internal/store"
	"github.com/moechs/xtemp/web"
)

type Server struct {
	cfg         *config.Config
	repo        *repo.Repo
	store       store.Store
	logger      *slog.Logger
	now         func() time.Time
	handler     http.Handler
	uploadSlots chan struct{}
}

// New constructs an HTTP server with its dependency graph.
func New(cfg *config.Config, r *repo.Repo, st store.Store, logger *slog.Logger) *Server {
	if logger == nil {
		logger = slog.Default()
	}
	_ = os.MkdirAll(cfg.TmpPath, 0o750)
	var uploadSlots chan struct{}
	if cfg.MaxConcurrentUploads > 0 {
		uploadSlots = make(chan struct{}, cfg.MaxConcurrentUploads)
	}
	s := &Server{
		cfg:         cfg,
		repo:        r,
		store:       st,
		logger:      logger,
		now:         time.Now,
		uploadSlots: uploadSlots,
	}
	s.handler = s.routes()
	return s
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.handler.ServeHTTP(w, r)
}

// SetNow overrides the clock (used by tests).
func (s *Server) SetNow(fn func() time.Time) { s.now = fn }

func (s *Server) acquireUploadSlot() bool {
	if s.uploadSlots == nil {
		return true
	}
	select {
	case s.uploadSlots <- struct{}{}:
		return true
	default:
		return false
	}
}

func (s *Server) releaseUploadSlot() {
	if s.uploadSlots != nil {
		<-s.uploadSlots
	}
}

func (s *Server) routes() http.Handler {
	mux := http.NewServeMux()
	staticFS := web.FS()
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, r *http.Request) {
		data, err := fs.ReadFile(staticFS, "index.html")
		if err != nil {
			http.Error(w, "index unavailable", http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", web.ContentType("index.html"))
		w.Header().Set("Cache-Control", "no-cache, no-store, must-revalidate")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(data)
	})
	mux.HandleFunc("GET /static/{name}", func(w http.ResponseWriter, r *http.Request) {
		name := r.PathValue("name")
		if name == "" || name == "." || name == ".." {
			writeError(w, r, http.StatusNotFound, "Not Found")
			return
		}
		data, err := fs.ReadFile(staticFS, name)
		if err != nil {
			writeError(w, r, http.StatusNotFound, "Not Found")
			return
		}
		w.Header().Set("Content-Type", web.ContentType(name))
		w.Header().Set("Cache-Control", "no-cache")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(data)
	})
	mux.HandleFunc("GET /favicon.ico", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})

	mux.HandleFunc("POST /{$}", s.handleUpload)
	mux.HandleFunc("POST /keep", s.handleUpload)
	mux.HandleFunc("POST /upload", s.handleUpload)
	mux.HandleFunc("PUT /{path...}", s.handleUpload)

	mux.HandleFunc("GET /qr/{shareID}/{filename}", s.handleQRCode)
	mux.HandleFunc("GET /{shareID}/{filename}", s.handleDownload)
	mux.HandleFunc("DELETE /{shareID}/{filename}", s.handleDelete)

	mux.HandleFunc("GET /healthz", s.handleHealthz)
	mux.HandleFunc("GET /readyz", s.handleReadyz)

	mux.HandleFunc("GET /config/max_upload_size", s.handleGetMaxUploadSize)
	mux.HandleFunc("GET /config/retention_policy", s.handleGetRetentionPolicy)
	mux.HandleFunc("GET /config/settings", s.handleGetSettings)
	mux.HandleFunc("GET /{any...}", func(w http.ResponseWriter, r *http.Request) {
		writeError(w, r, http.StatusNotFound, "Not Found")
	})
	mux.HandleFunc("PATCH /config/settings", s.handlePatchSettings)

	return s.loggingMiddleware(s.recoverMiddleware(securityHeaders(mux)))
}

func writeJSON(w http.ResponseWriter, status int, message string, payload map[string]any) {
	body := make(map[string]any, len(payload)+2)
	for k, v := range payload {
		if k == "code" || k == "message" {
			continue
		}
		body[k] = v
	}
	code := 0
	if status < 200 || status >= 300 {
		code = status
	}
	body["code"] = code
	body["message"] = message
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}

func writeError(w http.ResponseWriter, r *http.Request, status int, message string) {
	if r != nil && wantsText(r) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.WriteHeader(status)
		_, _ = fmt.Fprintln(w, "✘ Error: "+message)
		return
	}
	writeJSON(w, status, message, nil)
}
