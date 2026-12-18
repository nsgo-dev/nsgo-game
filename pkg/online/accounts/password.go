package accounts

import (
	"errors"
	"fmt"
	"io"
	"unicode/utf8"

	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"github.com/nsgo-dev/nsgo-game/pkg/online/internal/passhash"
)

// Argon2Params is the cost of an argon2id password hash.
type Argon2Params struct {
	// Time is the number of passes over memory, 1 to 16.
	Time uint32 `yaml:"time"`
	// MemoryKiB is the memory one hash uses, in KiB, from 8*Threads to 4 GiB.
	MemoryKiB uint32 `yaml:"memoryKiB"`
	// Threads is the parallelism (lanes), 1 to 16.
	Threads uint8 `yaml:"threads"`
}

const (
	maxArgon2Time      = passhash.MaxTime
	maxArgon2MemoryKiB = passhash.MaxMemoryKiB
	maxArgon2Threads   = passhash.MaxThreads
)

// DefaultArgon2Params returns OWASP's recommended argon2id cost: 19 MiB of memory, 2 passes, 1 lane.
func DefaultArgon2Params() Argon2Params {
	return Argon2Params{Time: 2, MemoryKiB: 19 * 1024, Threads: 1}
}

// Validate checks that p is within argon2id's limits and this package's bounds.
func (p Argon2Params) Validate() error {
	return p.validateAt("")
}

func (p Argon2Params) validateAt(prefix string) error {
	field := func(name string) string {
		if prefix == "" {
			return name
		}
		return prefix + "." + name
	}
	if p.Time < 1 || p.Time > maxArgon2Time {
		return loaderr.Errorf(field("time"), fmt.Sprintf("set %s to an integer from 1 to %d", field("time"), maxArgon2Time), "accounts: argon2id time %d must be from 1 to %d", p.Time, maxArgon2Time)
	}
	if p.Threads < 1 || p.Threads > maxArgon2Threads {
		return loaderr.Errorf(field("threads"), fmt.Sprintf("set %s to an integer from 1 to %d", field("threads"), maxArgon2Threads), "accounts: argon2id threads %d must be from 1 to %d", p.Threads, maxArgon2Threads)
	}
	if p.MemoryKiB < 8*uint32(p.Threads) || p.MemoryKiB > maxArgon2MemoryKiB {
		return loaderr.Errorf(field("memoryKiB"), fmt.Sprintf("set %s to an integer from %d to %d", field("memoryKiB"), 8*uint32(p.Threads), maxArgon2MemoryKiB), "accounts: argon2id memoryKiB %d must be from %d to %d", p.MemoryKiB, 8*uint32(p.Threads), maxArgon2MemoryKiB)
	}
	return nil
}

var errHashFormat = errors.New("accounts: malformed password hash")

func (p Argon2Params) internal() passhash.Params {
	return passhash.Params{Time: p.Time, MemoryKiB: p.MemoryKiB, Threads: p.Threads}
}

// HashPassword returns the argon2id hash of password with a random salt from r, in the PHC string format "$argon2id$v=19$m=...,t=...,p=...$salt$hash".
func HashPassword(password string, p Argon2Params, r io.Reader) (string, error) {
	if err := p.Validate(); err != nil {
		return "", err
	}
	if len(password) > MaxPasswordBytes {
		return "", ErrWeakPassword
	}
	h, err := passhash.Hash(password, p.internal(), r)
	if err != nil {
		return "", fmt.Errorf("accounts: %w", err)
	}
	return h, nil
}

// VerifyPassword reports whether password matches the PHC-format argon2id hash encoded, comparing in constant time, and returns the cost the hash was made with so a caller can rehash a password made with an outdated cost.
func VerifyPassword(password, encoded string) (bool, Argon2Params, error) {
	cost, err := passhash.Cost(encoded)
	if err != nil {
		return false, Argon2Params{}, errHashFormat
	}
	if len(password) > MaxPasswordBytes {
		return false, Argon2Params{Time: cost.Time, MemoryKiB: cost.MemoryKiB, Threads: cost.Threads}, nil
	}
	ok, p, err := passhash.Verify(password, encoded)
	if err != nil {
		return false, Argon2Params{}, errHashFormat
	}
	return ok, Argon2Params{Time: p.Time, MemoryKiB: p.MemoryKiB, Threads: p.Threads}, nil
}

// ValidatePassword applies the service's length policy without hashing: at least min characters (Unicode code points, at least 1) and at most MaxPasswordBytes bytes, else ErrWeakPassword.
func ValidatePassword(password string, min int) error {
	if min < 1 {
		min = 1
	}
	if utf8.RuneCountInString(password) < min || len(password) > MaxPasswordBytes {
		return ErrWeakPassword
	}
	return nil
}
