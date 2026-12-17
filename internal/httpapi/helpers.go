package httpapi

import (
	"context"
	"fmt"
	"mime"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/moechs/xtemp/internal/xtemp"
)

func (s *Server) clientIP(r *http.Request) string {
	var values []string
	if s.cfg.ClientIPHeader != "" && s.isTrustedProxy(r.RemoteAddr) {
		values = r.Header.Values(s.cfg.ClientIPHeader)
	}
	return xtemp.ResolveClientIP(r.RemoteAddr, values, s.cfg.TrustedProxies...)
}

func sanitizeUserAgent(raw string) string {
	s := strings.ToValidUTF8(raw, "")
	s = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, s)
	return truncateRunes(s, 512)
}

func (s *Server) baseURL(r *http.Request) string {
	if s.cfg.PublicBaseURL != "" {
		return s.cfg.PublicBaseURL
	}
	scheme := "http"
	if r.TLS != nil {
		scheme = "https"
	} else if strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https") && s.isTrustedProxy(r.RemoteAddr) {
		scheme = "https"
	}
	return scheme + "://" + r.Host
}

func (s *Server) isTrustedProxy(remoteAddr string) bool {
	host := remoteAddr
	if h, _, err := net.SplitHostPort(remoteAddr); err == nil {
		host = h
	}
	ip := net.ParseIP(host)
	if ip == nil {
		return false
	}
	for _, entry := range s.cfg.TrustedProxies {
		if strings.Contains(entry, "/") {
			if _, cidr, err := net.ParseCIDR(entry); err == nil && cidr.Contains(ip) {
				return true
			}
			continue
		}
		if p := net.ParseIP(entry); p != nil && p.Equal(ip) {
			return true
		}
	}
	return false
}

func (s *Server) shareURL(r *http.Request, shareID, filename string) string {
	return s.baseURL(r) + "/" + shareID + "/" + url.PathEscape(filename)
}

func (s *Server) qrURL(r *http.Request, shareID, filename string) string {
	return s.baseURL(r) + "/qr/" + shareID + "/" + url.PathEscape(filename)
}

func formatByteSize(size int64) string {
	if size < 0 {
		size = 0
	}
	const unit = 1024
	if size < unit {
		return fmt.Sprintf("%d B", size)
	}
	units := []string{"KB", "MB", "GB", "TB", "PB"}
	value := float64(size)
	i := -1
	for value >= unit && i < len(units)-1 {
		value /= unit
		i++
	}
	return fmt.Sprintf("%.1f %s", value, units[i])
}

func wantsText(r *http.Request) bool {
	format := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("format")))
	if format == "text" {
		return true
	}
	if format == "json" {
		return false
	}
	jsonQ, textQ, jsonOK, textOK := acceptPreferences(r.Header.Values("Accept"))
	if jsonOK || textOK {
		if jsonOK && textOK {
			return textQ > jsonQ
		}
		if textOK {
			return textQ > 0
		}
		return false
	}
	ua := strings.ToLower(r.UserAgent())
	return strings.Contains(ua, "curl") || strings.Contains(ua, "wget")
}

// acceptPreferences extracts quality values for the two response media types
// this service negotiates. Wildcards still fall back to the user-agent rule.
func acceptPreferences(values []string) (jsonQ, textQ float64, jsonOK, textOK bool) {
	for _, value := range values {
		for _, part := range strings.Split(value, ",") {
			part = strings.TrimSpace(part)
			if part == "" {
				continue
			}
			media, params, err := mime.ParseMediaType(part)
			if err != nil {
				continue
			}
			q := 1.0
			if raw, ok := params["q"]; ok {
				parsed, err := strconv.ParseFloat(strings.TrimSpace(raw), 64)
				if err != nil || parsed < 0 || parsed > 1 {
					continue
				}
				q = parsed
			}
			switch strings.ToLower(media) {
			case "application/json":
				if !jsonOK || q > jsonQ {
					jsonQ = q
				}
				jsonOK = true
			case "text/plain":
				if !textOK || q > textQ {
					textQ = q
				}
				textOK = true
			}
		}
	}
	return jsonQ, textQ, jsonOK, textOK
}

// rangeResult describes a parsed single byte range request.
type rangeResult struct {
	offset        int64
	length        int64
	partial       bool
	unsatisfiable bool
	ignore        bool
}

func parseRangeHeader(spec string, size int64) rangeResult {
	spec = strings.TrimSpace(spec)
	if spec == "" {
		return rangeResult{}
	}
	if !strings.HasPrefix(spec, "bytes=") {
		return rangeResult{ignore: true}
	}
	value := strings.TrimPrefix(spec, "bytes=")
	if strings.Contains(value, ",") {
		// Multiple ranges are not supported; serve the full representation.
		return rangeResult{ignore: true}
	}
	parts := strings.SplitN(value, "-", 2)
	if len(parts) != 2 {
		return rangeResult{ignore: true}
	}
	startStr, endStr := strings.TrimSpace(parts[0]), strings.TrimSpace(parts[1])
	if startStr == "" {
		suffix, err := strconv.ParseInt(endStr, 10, 64)
		if err != nil || suffix <= 0 {
			return rangeResult{ignore: true}
		}
		if size == 0 {
			return rangeResult{unsatisfiable: true}
		}
		if suffix > size {
			suffix = size
		}
		return rangeResult{offset: size - suffix, length: suffix, partial: true}
	}
	start, err := strconv.ParseInt(startStr, 10, 64)
	if err != nil || start < 0 {
		return rangeResult{ignore: true}
	}
	if start >= size {
		return rangeResult{unsatisfiable: true}
	}
	end := size - 1
	if endStr != "" {
		parsedEnd, err := strconv.ParseInt(endStr, 10, 64)
		if err != nil || parsedEnd < start {
			return rangeResult{ignore: true}
		}
		if parsedEnd < end {
			end = parsedEnd
		}
	}
	return rangeResult{offset: start, length: end - start + 1, partial: true}
}

func contentRange(offset, length, total int64) string {
	return fmt.Sprintf("bytes %d-%d/%d", offset, offset+length-1, total)
}

func etagMatches(header, etag string) bool {
	if strings.TrimSpace(header) == "" {
		return false
	}
	for _, part := range strings.Split(header, ",") {
		v := strings.TrimSpace(part)
		if v == "*" || v == etag || strings.TrimPrefix(v, "W/") == etag {
			return true
		}
	}
	return false
}

func contextWithTimeout(r *http.Request, d time.Duration) (context.Context, context.CancelFunc) {
	return context.WithTimeout(r.Context(), d)
}
