package accounts

import "github.com/nsgo-dev/nsgo-game/pkg/online/accounts/accountwire"

// Secret holds a credential (a session secret or a token) so that it cannot reach a log by accident: fmt, log/slog, encoding/json and encoding.TextMarshaler users see "[redacted]". Reveal returns the value for the one place that must send it.
type Secret = accountwire.Secret

// NewSecret wraps s.
func NewSecret(s string) Secret { return accountwire.NewSecret(s) }
