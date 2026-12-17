package xtemp

import (
	"errors"
	"mime"
	"strings"
	"unicode"
	"unicode/utf8"
)

const MaxFilenameBytes = 255

// SanitizeFilename validates a single-segment filename. It rejects path
// separators, traversal segments, control characters and overly long names.
func SanitizeFilename(raw string) (string, error) {
	name := strings.TrimSpace(raw)
	if name == "" {
		return "", errors.New("filename cannot be empty")
	}
	if name == "." || name == ".." {
		return "", errors.New("invalid filename")
	}
	if len(name) > MaxFilenameBytes {
		return "", errors.New("filename is too long")
	}
	if !utf8.ValidString(name) {
		return "", errors.New("filename must be valid UTF-8")
	}
	for _, r := range name {
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) || unicode.Is(unicode.Zl, r) || unicode.Is(unicode.Zp, r) {
			return "", errors.New("filename contains control or formatting characters")
		}
		if r == '/' || r == '\\' {
			return "", errors.New("filename cannot contain path separators")
		}
	}
	return name, nil
}

// ContentDisposition returns an attachment Content-Disposition header value
// encoded per RFC 5987 for non-ASCII filenames.
func ContentDisposition(filename string) string {
	return mime.FormatMediaType("attachment", map[string]string{"filename": filename})
}
