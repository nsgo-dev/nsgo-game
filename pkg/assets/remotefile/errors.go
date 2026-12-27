package remotefile

import "errors"

// nonRetryableError marks sentinel integrity errors so pkg/assets's per-item
// retry loop never retries hash or size mismatches.
type nonRetryableError string

func (e nonRetryableError) Error() string   { return string(e) }
func (e nonRetryableError) Retryable() bool { return false }

var (
	// ErrHashMismatch reports that a file's SHA-256 digest does not match the manifest.
	ErrHashMismatch error = nonRetryableError("assets: pack sha256 mismatch")
	// ErrSizeMismatch reports that a file's byte length does not match the manifest.
	ErrSizeMismatch error = nonRetryableError("assets: pack size mismatch")
	// ErrInvalidSignature reports that an Ed25519 signature is missing or does not verify against the configured public key.
	ErrInvalidSignature = errors.New("assets: pack signature invalid")
)
