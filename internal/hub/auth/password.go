// Package auth implements the hub's admin login: argon2id password hashes,
// server-side sessions, CSRF protection, login rate limiting and security headers.
package auth

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"unicode/utf8"

	"golang.org/x/crypto/argon2"
)

const (
	argonMemoryKiB = 64 * 1024
	argonTime      = 3
	argonThreads   = 2
	argonSaltLen   = 16
	argonKeyLen    = 32
	minPasswordLen = 12
	minSaltLen     = 16
	minKeyLen      = 16
)

// ErrPasswordTooShort is returned when a password has fewer than 12 characters.
var ErrPasswordTooShort = errors.New("auth: password must be at least 12 characters")

var errBadEncoding = errors.New("auth: malformed password hash")

// HashPassword returns the PHC-encoded argon2id hash of pw.
func HashPassword(pw string) (string, error) {
	if utf8.RuneCountInString(pw) < minPasswordLen {
		return "", ErrPasswordTooShort
	}
	salt := make([]byte, argonSaltLen)
	if _, err := rand.Read(salt); err != nil {
		return "", fmt.Errorf("generate salt: %w", err)
	}
	key := argon2.IDKey([]byte(pw), salt, argonTime, argonMemoryKiB, argonThreads, argonKeyLen)
	return fmt.Sprintf("$argon2id$v=%d$m=%d,t=%d,p=%d$%s$%s",
		argon2.Version, argonMemoryKiB, argonTime, argonThreads,
		base64.RawStdEncoding.EncodeToString(salt),
		base64.RawStdEncoding.EncodeToString(key)), nil
}

// VerifyPassword reports whether pw matches the PHC-encoded argon2id hash.
// The cost parameters are taken from the encoded string, so old hashes keep working.
func VerifyPassword(pw, encoded string) (bool, error) {
	// "$argon2id$v=19$m=..,t=..,p=..$salt$key" splits into 6 parts, the first empty.
	parts := strings.Split(encoded, "$")
	if len(parts) != 6 || parts[0] != "" || parts[1] != "argon2id" {
		return false, errBadEncoding
	}
	version, ok := strings.CutPrefix(parts[2], "v=")
	if v, err := strconv.ParseUint(version, 10, 32); !ok || err != nil || v != argon2.Version {
		return false, errBadEncoding
	}
	mem, iters, threads, ok := parseParams(parts[3])
	if !ok {
		return false, errBadEncoding
	}
	salt, err := base64.RawStdEncoding.DecodeString(parts[4])
	if err != nil || len(salt) < minSaltLen {
		return false, errBadEncoding
	}
	want, err := base64.RawStdEncoding.DecodeString(parts[5])
	if err != nil || len(want) < minKeyLen {
		return false, errBadEncoding
	}
	got := argon2.IDKey([]byte(pw), salt, iters, mem, threads, uint32(len(want)))
	return subtle.ConstantTimeCompare(got, want) == 1, nil
}

// parseParams parses exactly "m=<n>,t=<n>,p=<n>" with non-zero values.
func parseParams(s string) (mem, iters uint32, threads uint8, ok bool) {
	fields := strings.Split(s, ",")
	if len(fields) != 3 {
		return 0, 0, 0, false
	}
	var vals [3]uint64
	for i, key := range []string{"m=", "t=", "p="} {
		num, found := strings.CutPrefix(fields[i], key)
		if !found {
			return 0, 0, 0, false
		}
		bits := 32
		if key == "p=" {
			bits = 8
		}
		v, err := strconv.ParseUint(num, 10, bits)
		if err != nil || v == 0 {
			return 0, 0, 0, false
		}
		vals[i] = v
	}
	return uint32(vals[0]), uint32(vals[1]), uint8(vals[2]), true
}

// dummyHash is verified against when there is no real hash to check, so that
// unknown usernames and an unset password cost the same as a wrong password.
const dummyHash = "$argon2id$v=19$m=65536,t=3,p=2$UY9OMXaNXngFVtMm2y39FQ$5ZyJEn60bN8s+blE1ldxNxFoGui0JM8whYNQX9aJbNw"
