package httpapi

import (
	"errors"
	"net/http"
	"strconv"

	"rsc.io/qr"

	"github.com/moechs/xtemp/internal/repo"
	"github.com/moechs/xtemp/internal/xtemp"
)

func (s *Server) handleQRCode(w http.ResponseWriter, r *http.Request) {
	shareID := r.PathValue("shareID")
	if !xtemp.ValidateShareID(shareID) {
		writeError(w, r, http.StatusNotFound, "File not found")
		return
	}
	filename, err := xtemp.SanitizeFilename(r.PathValue("filename"))
	if err != nil {
		writeError(w, r, http.StatusNotFound, "File not found")
		return
	}
	up, err := s.repo.GetUpload(r.Context(), shareID)
	if err != nil {
		if !errors.Is(err, repo.ErrNotFound) {
			s.logger.Error("load upload for qr failed", "share_id", shareID, "error", err)
		}
		writeError(w, r, http.StatusNotFound, "File not found")
		return
	}
	if up.OriginalFilename != filename || up.DeletedAt != nil || up.ExpiresAt <= s.now().Unix() {
		writeError(w, r, http.StatusNotFound, "File not found")
		return
	}
	code, err := qr.Encode(s.shareURL(r, shareID, filename), qr.M)
	if err != nil {
		s.logger.Error("encode qr failed", "share_id", shareID, "error", err)
		writeError(w, r, http.StatusInternalServerError, "Failed to generate QR code")
		return
	}
	png := code.PNG()
	w.Header().Set("Content-Type", "image/png")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Length", strconv.Itoa(len(png)))
	w.WriteHeader(http.StatusOK)
	if _, err := w.Write(png); err != nil {
		s.logger.Warn("write qr response failed", "share_id", shareID, "error", err)
	}
}
