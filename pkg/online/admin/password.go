package admin

import (
	"errors"
	"fmt"
	"io"
	"unicode/utf8"

	"github.com/nsgo-dev/nsgo-game/pkg/online/internal/passhash"
)

// Password rules for operators.
const (
	// MinPasswordLength is the fewest characters (Unicode code points) an operator password may have.
	MinPasswordLength = 12
	// MaxPasswordBytes is the longest operator password, in bytes.
	MaxPasswordBytes = 1024
)

// passwordParams is the argon2id cost of operator passwords: OWASP's recommendation, as the account service's default (19 MiB, 2 passes, 1 lane).
var passwordParams = passhash.Params{Time: 2, MemoryKiB: 19 * 1024, Threads: 1}

// ErrWeakPassword reports a password shorter than MinPasswordLength characters or longer than MaxPasswordBytes bytes.
var ErrWeakPassword = fmt.Errorf("admin: a password needs %d to %d characters", MinPasswordLength, MaxPasswordBytes)

// HashPassword returns the argon2id hash of an operator password, in the PHC string format Operator.Password holds, with a random salt read from r. The cost is OWASP's recommendation (19 MiB of memory, 2 passes, 1 lane), as the account service's default.
func HashPassword(password string, r io.Reader) (string, error) {
	if utf8.RuneCountInString(password) < MinPasswordLength || len(password) > MaxPasswordBytes {
		return "", ErrWeakPassword
	}
	if r == nil {
		return "", errors.New("admin: HashPassword needs a random source")
	}
	h, err := passhash.Hash(password, passwordParams, r)
	if err != nil {
		return "", fmt.Errorf("admin: %w", err)
	}
	return h, nil
}

// VerifyPassword reports whether password matches hash, an argon2id hash in the PHC string format as HashPassword writes it, comparing in constant time.
func VerifyPassword(password, hash string) (bool, error) {
	if len(password) > MaxPasswordBytes {
		return false, nil
	}
	ok, _, err := passhash.Verify(password, hash)
	if err != nil {
		return false, fmt.Errorf("admin: %w", err)
	}
	return ok, nil
}
