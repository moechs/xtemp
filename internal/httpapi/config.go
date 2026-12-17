package httpapi

import (
	"crypto/subtle"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"

	"github.com/moechs/xtemp/internal/config"
)

func (s *Server) handleGetMaxUploadSize(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, "success", map[string]any{"max_upload_size": s.cfg.Runtime().MaxUploadSize()})
}

func (s *Server) handleGetRetentionPolicy(w http.ResponseWriter, r *http.Request) {
	rt := s.cfg.Runtime().Snapshot()
	writeJSON(w, http.StatusOK, "success", map[string]any{
		"retention_seconds":           rt.RetentionSeconds,
		"storage_type":                s.cfg.StorageType,
		"auto_cleanup":                true,
		"proxy_download":              rt.ProxyDownload,
		"presign_expiry_seconds":      rt.PresignExpirySeconds,
		"upload_max_duration_seconds": int64(s.cfg.UploadMaxDuration.Seconds()),
	})
}

func (s *Server) adminAuthorized(w http.ResponseWriter, r *http.Request) bool {
	if s.cfg.ConfigAPIPassword == "" {
		writeError(w, r, http.StatusNotFound, "Not Found")
		return false
	}
	auth := r.Header.Get("Authorization")
	const prefix = "Bearer "
	if len(auth) <= len(prefix) || !strings.EqualFold(auth[:len(prefix)], prefix) {
		w.Header().Set("WWW-Authenticate", "Bearer")
		writeError(w, r, http.StatusUnauthorized, "Unauthorized")
		return false
	}
	token := auth[len(prefix):]
	if subtle.ConstantTimeCompare([]byte(token), []byte(s.cfg.ConfigAPIPassword)) != 1 {
		w.Header().Set("WWW-Authenticate", "Bearer")
		writeError(w, r, http.StatusUnauthorized, "Unauthorized")
		return false
	}
	return true
}

func (s *Server) settingsPayload() map[string]any {
	snap := s.cfg.Runtime().Snapshot()
	return map[string]any{
		"max_upload_size":          snap.MaxUploadSize,
		"retention_seconds":        snap.RetentionSeconds,
		"cleanup_interval_seconds": snap.CleanupIntervalSeconds,
		"proxy_download":           snap.ProxyDownload,
		"presign_expiry_seconds":   snap.PresignExpirySeconds,
		"readonly": map[string]any{
			"port":             s.cfg.Port,
			"host":             s.cfg.Host,
			"storage_type":     s.cfg.StorageType,
			"db_driver":        s.cfg.DBDriver,
			"storage_path":     s.cfg.StoragePath,
			"public_base_url":  s.cfg.PublicBaseURL,
			"client_ip_header": s.cfg.ClientIPHeader,
			"log_level":        s.cfg.LogLevel,
		},
	}
}

func (s *Server) handleGetSettings(w http.ResponseWriter, r *http.Request) {
	if !s.adminAuthorized(w, r) {
		return
	}
	writeJSON(w, http.StatusOK, "success", s.settingsPayload())
}

func (s *Server) handlePatchSettings(w http.ResponseWriter, r *http.Request) {
	if !s.adminAuthorized(w, r) {
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	defer r.Body.Close()
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	var patch config.SettingsPatch
	if err := dec.Decode(&patch); err != nil {
		writeError(w, r, http.StatusBadRequest, "Invalid JSON body")
		return
	}
	var trailing any
	if err := dec.Decode(&trailing); !errors.Is(err, io.EOF) {
		writeError(w, r, http.StatusBadRequest, "Invalid JSON body")
		return
	}
	updated, err := s.cfg.Runtime().ApplyPatch(patch)
	if err != nil {
		writeError(w, r, http.StatusBadRequest, err.Error())
		return
	}
	s.logger.Info("runtime settings updated",
		"max_upload_size", updated.MaxUploadSize,
		"retention_seconds", updated.RetentionSeconds,
		"cleanup_interval_seconds", updated.CleanupIntervalSeconds,
		"proxy_download", updated.ProxyDownload,
		"presign_expiry_seconds", updated.PresignExpirySeconds,
		"client_ip", s.clientIP(r),
	)
	writeJSON(w, http.StatusOK, "success", s.settingsPayload())
}
