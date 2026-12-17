// Package xtemp contains pure helpers shared by the HTTP, repository and
// storage layers: identifiers, content hashes, filename validation and client
// IP resolution.
package xtemp

import (
	"crypto/rand"
	"encoding/base32"
	"errors"
	"fmt"
	"regexp"
	"time"
)

const (
	shareIDLength = 16
	alphabet      = "abcdefghijklmnopqrstuvwxyz234567"
)

var (
	base32Lower = base32.NewEncoding("abcdefghijklmnopqrstuvwxyz234567").WithPadding(base32.NoPadding)
	shareIDRe   = regexp.MustCompile(`^[a-z2-7]{16}$`)
	hashRe      = regexp.MustCompile(`^[a-z2-7]{52}$`)
)

var ErrInvalidID = errors.New("invalid identifier")

// NewShareID returns a cryptographically random 16-character lowercase base32
// identifier (80 bits of entropy).
func NewShareID() (string, error) {
	buf := make([]byte, shareIDLength)
	if _, err := rand.Read(buf); err != nil {
		return "", fmt.Errorf("generate share id: %w", err)
	}
	out := make([]byte, shareIDLength)
	for i, b := range buf {
		out[i] = alphabet[int(b)%len(alphabet)]
	}
	return string(out), nil
}

// ValidateShareID reports whether s is a syntactically valid share ID.
func ValidateShareID(s string) bool { return shareIDRe.MatchString(s) }

// EncodeHash encodes a SHA-256 digest as 52 lowercase base32 characters.
func EncodeHash(sum []byte) string {
	return base32Lower.EncodeToString(sum)
}

// ValidateHash reports whether s is a syntactically valid content hash.
func ValidateHash(s string) bool { return hashRe.MatchString(s) }

// FormatTime renders t in the process local timezone (honouring TZ) as
// RFC3339 with an explicit offset.
func FormatTime(t time.Time) string {
	return t.In(time.Local).Format(time.RFC3339)
}
