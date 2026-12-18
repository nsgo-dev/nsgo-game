package accounts

import (
	"bytes"
	"fmt"
	"io"
	"net/mail"
	"strings"
	"time"
	"unicode/utf8"

	"go.yaml.in/yaml/v3"

	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"github.com/nsgo-dev/nsgo-game/pkg/online/accounts/authtoken"
	"github.com/nsgo-dev/nsgo-game/pkg/online/admin"
	"github.com/nsgo-dev/nsgo-game/pkg/online/internal/cors"
	"github.com/nsgo-dev/nsgo-game/pkg/online/servicehealth"
)

// ConfigVersion is the configuration file schema version this package reads and writes.
const ConfigVersion = 1

// Config is the account service's settings, kept in a YAML file:
//
//	version: 1
//	issuer: https://accounts.example.com
//	audience: my-game
//	audiences:
//	  - cloudsave
//	  - leaderboard
//	tokenTTL: 15m
//	password:
//	  minLength: 10
//	  argon2id:
//	    time: 2
//	    memoryKiB: 19456
//	    threads: 1
//	allowedOrigins:
//	  - https://play.example.com
//	metrics: 127.0.0.1:9101
//
// An optional mail: block configures email verification and password reset codes (and SMTP delivery and templates for accountsd), and an optional admin: block (admin.Config) at the end gives the daemon an admin listener for operators.
//
// Unknown fields are refused. Marshal writes the canonical form: the fields in this order, durations in their shortest text, disableGuests and requireVerifiedEmail only when true, audiences and allowedOrigins only when they have entries, and metrics, mail and admin only when set. A file in that form, such as one Marshal wrote, reads back and writes again unchanged; a hand-written file in another order or spelling is normalized.
type Config struct {
	// Version is the schema version; it must be ConfigVersion.
	Version int `yaml:"version"`
	// Issuer names the service in its tokens, usually its URL.
	Issuer string `yaml:"issuer"`
	// Audience names the game's servers, the audience of the tokens sign-in and Refresh return and of the key set. A player sends these tokens to every game server it joins, so they reach no other service.
	Audience string `yaml:"audience"`
	// Audiences are the other services a device may get tokens for with RefreshFor, such as "cloudsave" and "leaderboard"; each such service accepts only tokens for its own audience. Tokens for ServiceAudience, which the service's own bearer endpoints accept, are always available and not listed.
	Audiences []string `yaml:"audiences,omitempty"`
	// TokenTTL is how long a token stays valid, in whole seconds from 1s to 24h.
	TokenTTL Duration `yaml:"tokenTTL"`
	// DisableGuests refuses CreateGuest, so every account starts with an email address or an identity.
	DisableGuests bool `yaml:"disableGuests,omitempty"`
	// RequireVerifiedEmail refuses SignInEmail with ErrEmailUnverified for accounts whose email address has not been verified yet.
	RequireVerifiedEmail bool `yaml:"requireVerifiedEmail,omitempty"`
	// Password sets the password rules and hash cost.
	Password PasswordConfig `yaml:"password"`
	// AllowedOrigins lists the web origins ("https://play.example.com") whose pages may call the service from a browser. The handler answers their CORS preflight requests; other origins get no CORS headers, so browsers refuse their requests. Native clients send no origin and need no entry.
	AllowedOrigins []string `yaml:"allowedOrigins,omitempty"`
	// Metrics, when set, is the TCP address the service's daemon (accountsd serve) serves GET /healthz, /readyz and /metrics on, such as 127.0.0.1:9101, on a listener of its own apart from the one players reach. The endpoints have no authentication, so keep a non-loopback address such as :9101 on a private network the public proxy does not forward to; the daemon logs a warning for one. Empty serves none of them. Service ignores it: a program that builds its own server mounts a servicehealth.Health itself.
	Metrics string `yaml:"metrics,omitempty"`
	// Mail configures verification and password reset codes and, for accountsd, SMTP delivery and text templates.
	Mail *MailConfig `yaml:"mail,omitempty"`
	// Admin, when set, gives the daemon an admin listener of its own for operators (package admin); without it the daemon serves no admin route.
	Admin *admin.Config `yaml:"admin,omitempty"`
}

// Defaults for email verification and password reset codes and SMTP delivery.
const (
	// DefaultCodeTTL is how long a verification or password-reset code stays valid when MailConfig.CodeTTL is zero.
	DefaultCodeTTL = 15 * time.Minute
	// DefaultMailRateLimit is how many emails of one kind may be requested per address within DefaultMailRateWindow when MailConfig.RateLimit is zero.
	DefaultMailRateLimit = 3
	// MaxMailRateLimit is the largest allowed MailConfig.RateLimit.
	MaxMailRateLimit = 1000
	// DefaultMailRateWindow is the rate-limit window when MailConfig.RateWindow is zero.
	DefaultMailRateWindow = 15 * time.Minute
	// DefaultSMTPPort is the TCP port accountsd connects to when SMTPConfig.Port is zero.
	DefaultSMTPPort = 587
	// DefaultSMTPPasswordEnv is the environment variable accountsd reads the SMTP password from when SMTPConfig.Username is set and SMTPConfig.PasswordEnv is empty.
	DefaultSMTPPasswordEnv = "ACCOUNTS_SMTP_PASSWORD"
	// DefaultMailLocale is the template locale accountsd uses when MailConfig.DefaultLocale is empty.
	DefaultMailLocale = "en"
)

// MailConfig configures email verification and password reset codes and, for accountsd, SMTP delivery and text templates.
type MailConfig struct {
	// CodeTTL is how long a verification or password-reset code stays valid, in whole seconds from 1m to 24h; 0 uses DefaultCodeTTL (15m).
	CodeTTL Duration `yaml:"codeTTL,omitempty"`
	// RateLimit bounds how many verification or password-reset emails may be requested per address within RateWindow (1 to MaxMailRateLimit); 0 uses DefaultMailRateLimit (3).
	RateLimit int `yaml:"rateLimit,omitempty"`
	// RateWindow is the sliding window for RateLimit, in whole seconds from 1m to 24h; 0 uses DefaultMailRateWindow (15m).
	RateWindow Duration `yaml:"rateWindow,omitempty"`
	// From is the sender address ("accounts@example.com" or "My Game <accounts@example.com>") used by accountsd's SMTP mailer. Required when SMTP is set.
	From string `yaml:"from,omitempty"`
	// SMTP configures SMTP delivery for accountsd.
	SMTP *SMTPConfig `yaml:"smtp,omitempty"`
	// Templates is the directory holding email template text files, relative to the config file directory when not absolute; empty defaults to "mail" beside accounts.yaml if present, else built-in English and Chinese templates.
	Templates string `yaml:"templates,omitempty"`
	// DefaultLocale is the template locale used when a request does not name one or its locale has no template file; empty uses DefaultMailLocale ("en").
	DefaultLocale string `yaml:"defaultLocale,omitempty"`
}

// SMTPConfig configures SMTP delivery for accountsd. The SMTP password is read from the environment variable named by PasswordEnv (default ACCOUNTS_SMTP_PASSWORD), never stored in YAML.
type SMTPConfig struct {
	// Host is the SMTP server hostname or IP address.
	Host string `yaml:"host"`
	// Port is the SMTP server port (1 to 65535); 0 uses DefaultSMTPPort (587).
	Port int `yaml:"port,omitempty"`
	// Username is the SMTP AUTH username; empty sends without authentication.
	Username string `yaml:"username,omitempty"`
	// PasswordEnv names the environment variable holding the SMTP password when Username is set; empty uses DefaultSMTPPasswordEnv (ACCOUNTS_SMTP_PASSWORD).
	PasswordEnv string `yaml:"passwordEnv,omitempty"`
	// TLS is the transport security mode: "starttls" (default when empty), "tls" (implicit TLS), or "none" (plain TCP, for local development only).
	TLS string `yaml:"tls,omitempty"`
}

func (m *MailConfig) clone() *MailConfig {
	if m == nil {
		return nil
	}
	cp := *m
	if m.SMTP != nil {
		smtp := *m.SMTP
		cp.SMTP = &smtp
	}
	return &cp
}

func (m *MailConfig) validate() error {
	if m == nil {
		return nil
	}
	if m.CodeTTL != 0 {
		ttl := time.Duration(m.CodeTTL)
		if ttl < time.Minute || ttl > 24*time.Hour || ttl%time.Second != 0 {
			return loaderr.Errorf("mail.codeTTL", "set mail.codeTTL to whole seconds between 1m and 24h such as 15m", "accounts: mail.codeTTL %v must be whole seconds from 1m to 24h", ttl)
		}
	}
	if m.RateLimit < 0 || m.RateLimit > MaxMailRateLimit {
		return loaderr.Errorf("mail.rateLimit", fmt.Sprintf("set mail.rateLimit to an integer from 1 to %d", MaxMailRateLimit), "accounts: mail.rateLimit %d must be from 0 to %d", m.RateLimit, MaxMailRateLimit)
	}
	if m.RateWindow != 0 {
		w := time.Duration(m.RateWindow)
		if w < time.Minute || w > 24*time.Hour || w%time.Second != 0 {
			return loaderr.Errorf("mail.rateWindow", "set mail.rateWindow to whole seconds between 1m and 24h such as 15m", "accounts: mail.rateWindow %v must be whole seconds from 1m to 24h", w)
		}
	}
	if m.From != "" {
		if len(m.From) > 254 || !utf8.ValidString(m.From) || strings.ContainsAny(m.From, "\r\n\x00") {
			return loaderr.Errorf("mail.from", "set mail.from to a valid email sender such as accounts@example.com without control characters", "accounts: mail.from is not a valid address")
		}
		if _, err := mail.ParseAddress(m.From); err != nil {
			return loaderr.Errorf("mail.from", "set mail.from to a valid email sender such as accounts@example.com", "accounts: mail.from: %w", err)
		}
	}
	if m.Templates != "" && (!utf8.ValidString(m.Templates) || strings.ContainsAny(m.Templates, "\r\n\x00")) {
		return loaderr.Errorf("mail.templates", "set mail.templates to a directory path without control characters", "accounts: mail.templates is invalid")
	}
	if m.DefaultLocale != "" && !validLocale(m.DefaultLocale) {
		return loaderr.Errorf("mail.defaultLocale", "set mail.defaultLocale to a locale tag such as en or zh-CN", "accounts: mail.defaultLocale %q is invalid", m.DefaultLocale)
	}
	if m.SMTP != nil {
		if m.From == "" {
			return loaderr.Errorf("mail.from", "set mail.from when mail.smtp is configured", "accounts: mail.smtp requires mail.from")
		}
		if m.SMTP.Host == "" || !utf8.ValidString(m.SMTP.Host) || strings.ContainsAny(m.SMTP.Host, " \t\r\n\x00") {
			return loaderr.Errorf("mail.smtp.host", "set mail.smtp.host to the SMTP server hostname or IP address", "accounts: mail.smtp.host is required and must not contain whitespace")
		}
		if m.SMTP.Port < 0 || m.SMTP.Port > 65535 {
			return loaderr.Errorf("mail.smtp.port", "set mail.smtp.port to a port from 1 to 65535", "accounts: mail.smtp.port %d must be from 1 to 65535", m.SMTP.Port)
		}
		if strings.ContainsAny(m.SMTP.Username, "\r\n\x00") || !utf8.ValidString(m.SMTP.Username) {
			return loaderr.Errorf("mail.smtp.username", "remove control characters from mail.smtp.username", "accounts: mail.smtp.username is invalid")
		}
		if m.SMTP.PasswordEnv != "" && !validEnvName(m.SMTP.PasswordEnv) {
			return loaderr.Errorf("mail.smtp.passwordEnv", "set mail.smtp.passwordEnv to an environment variable name such as ACCOUNTS_SMTP_PASSWORD", "accounts: mail.smtp.passwordEnv %q is invalid", m.SMTP.PasswordEnv)
		}
		switch m.SMTP.TLS {
		case "", "starttls", "tls", "none":
		default:
			return loaderr.Errorf("mail.smtp.tls", "set mail.smtp.tls to starttls, tls or none", "accounts: mail.smtp.tls %q must be starttls, tls or none", m.SMTP.TLS)
		}
	}
	return nil
}

func validLocale(s string) bool {
	if s == "" || len(s) > 32 {
		return false
	}
	for i, c := range []byte(s) {
		switch {
		case (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z'):
		case i > 0 && ((c >= '0' && c <= '9') || c == '-' || c == '_'):
		default:
			return false
		}
	}
	return true
}

func validEnvName(s string) bool {
	if s == "" || len(s) > 128 {
		return false
	}
	for i, c := range []byte(s) {
		switch {
		case (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || c == '_':
		case i > 0 && c >= '0' && c <= '9':
		default:
			return false
		}
	}
	return true
}

// PasswordConfig is the password rules and the argon2id cost.
type PasswordConfig struct {
	// MinLength is the fewest characters a password may have, at least 8.
	MinLength int `yaml:"minLength"`
	// Argon2id is the hash cost of new and rehashed passwords.
	Argon2id Argon2Params `yaml:"argon2id"`
}

// MaxPasswordBytes is the longest password, in bytes, the service hashes.
const MaxPasswordBytes = 1024

// DefaultConfig returns a configuration for issuer and audience, with tokens also available for the "cloudsave" and "leaderboard" audiences the cloud save and leaderboard services accept by default, a 15-minute token TTL, guests allowed, passwords of at least 10 characters and OWASP's recommended argon2id cost (19 MiB, 2 passes, 1 lane).
func DefaultConfig(issuer, audience string) Config {
	return Config{
		Version:   ConfigVersion,
		Issuer:    issuer,
		Audience:  audience,
		Audiences: []string{"cloudsave", "leaderboard"},
		TokenTTL:  Duration(15 * time.Minute),
		Password:  PasswordConfig{MinLength: 10, Argon2id: DefaultArgon2Params()},
	}
}

// Validate checks that c is a complete version 1 configuration.
func (c Config) Validate() error {
	if c.Version != ConfigVersion {
		return loaderr.Errorf("version", fmt.Sprintf("set version: %d at the top of the accounts config", ConfigVersion), "accounts: unsupported config version %d (want %d)", c.Version, ConfigVersion)
	}
	if c.Issuer == "" {
		return loaderr.Errorf("issuer", "set issuer to the service identifier such as its URL", "accounts: config needs an issuer and an audience")
	}
	if c.Audience == "" {
		return loaderr.Errorf("audience", "set audience to the game name tokens are issued for", "accounts: config needs an issuer and an audience")
	}
	if c.Audience == ServiceAudience {
		return loaderr.Errorf("audience", fmt.Sprintf("set audience to the game name, not %q, which names the account service itself", ServiceAudience), "accounts: audience %q is reserved for the account service", ServiceAudience)
	}
	if c.Audience == authtoken.AdminAudience {
		return loaderr.Errorf("audience", fmt.Sprintf("set audience to the game name, not %q, which names operator tokens", authtoken.AdminAudience), "accounts: audience %q is reserved for operator tokens", authtoken.AdminAudience)
	}
	seen := make(map[string]bool, len(c.Audiences))
	for i, a := range c.Audiences {
		path := fmt.Sprintf("audiences[%d]", i)
		switch {
		case a == "":
			return loaderr.Errorf(path, "set each audiences entry to a service name such as cloudsave", "accounts: empty audience in audiences")
		case a == c.Audience:
			return loaderr.Errorf(path, "remove the game's audience from audiences: tokens for game servers must not reach other services", "accounts: audiences lists the game audience %q", a)
		case a == ServiceAudience:
			return loaderr.Errorf(path, fmt.Sprintf("remove %q from audiences: tokens for the account service are always available", ServiceAudience), "accounts: audiences lists the reserved audience %q", a)
		case a == authtoken.AdminAudience:
			return loaderr.Errorf(path, fmt.Sprintf("remove %q from audiences: operator tokens are never issued to players", authtoken.AdminAudience), "accounts: audiences lists the reserved audience %q", a)
		case seen[a]:
			return loaderr.Errorf(path, "remove the duplicate audiences entry", "accounts: audience %q listed twice", a)
		}
		seen[a] = true
	}
	ttl := time.Duration(c.TokenTTL)
	if ttl < time.Second || ttl > 24*time.Hour || ttl%time.Second != 0 {
		return loaderr.Errorf("tokenTTL", "set tokenTTL to whole seconds between 1s and 24h such as 15m", "accounts: tokenTTL %v must be whole seconds from 1s to 24h", ttl)
	}
	if c.Password.MinLength < 8 || c.Password.MinLength > MaxPasswordBytes {
		return loaderr.Errorf("password.minLength", fmt.Sprintf("set password.minLength to an integer from 8 to %d", MaxPasswordBytes), "accounts: password minLength %d must be from 8 to %d", c.Password.MinLength, MaxPasswordBytes)
	}
	if err := c.Password.Argon2id.validateAt("password.argon2id"); err != nil {
		return err
	}
	if err := cors.ValidateOrigins(c.AllowedOrigins); err != nil {
		return loaderr.Errorf("allowedOrigins", "set each allowedOrigins entry to an origin such as https://play.example.com with no path, query or fragment", "accounts: %w", err)
	}
	if c.Metrics != "" {
		if err := servicehealth.CheckAddr(c.Metrics); err != nil {
			return loaderr.Errorf("metrics", "set metrics to a listen address with a port such as 127.0.0.1:9101, or remove it to serve no metrics", "accounts: metrics: %w", err)
		}
	}
	if err := c.Mail.validate(); err != nil {
		return err
	}
	return c.Admin.Validate("admin")
}

// ParseConfig decodes and validates a YAML configuration. Unknown fields and trailing documents are refused.
func ParseConfig(data []byte) (Config, error) {
	var c Config
	if len(bytes.TrimSpace(data)) == 0 {
		return Config{}, loaderr.Locate(loaderr.Errorf("", fmt.Sprintf("add an accounts config starting with version: %d", ConfigVersion), "accounts: empty config"), "", data, "")
	}
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	if err := dec.Decode(&c); err != nil {
		return Config{}, loaderr.Locate(fmt.Errorf("accounts: config: %w", err), "", data, "check the YAML syntax and field names in the accounts config")
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		if err == nil {
			return Config{}, loaderr.Locate(loaderr.Errorf("", "keep a single YAML document in the accounts config and remove any --- separator", "accounts: config: unexpected trailing YAML document"), "", data, "")
		}
		return Config{}, loaderr.Locate(fmt.Errorf("accounts: config: %w", err), "", data, "remove trailing YAML content after the accounts config")
	}
	if len(c.Audiences) == 0 {
		c.Audiences = nil
	}
	if len(c.AllowedOrigins) == 0 {
		c.AllowedOrigins = nil
	}
	if c.Mail != nil && c.Mail.SMTP == nil && *c.Mail == (MailConfig{}) {
		c.Mail = nil
	}
	c.Admin.Normalize()
	if err := c.Validate(); err != nil {
		return Config{}, loaderr.Locate(err, "", data, "")
	}
	return c, nil
}

// Marshal validates c and encodes it as deterministic 2-space YAML.
func (c Config) Marshal() ([]byte, error) {
	if err := c.Validate(); err != nil {
		return nil, err
	}
	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(c); err != nil {
		_ = enc.Close()
		return nil, fmt.Errorf("accounts: config: %w", err)
	}
	if err := enc.Close(); err != nil {
		return nil, fmt.Errorf("accounts: config: %w", err)
	}
	return buf.Bytes(), nil
}

// Duration is a time.Duration written in YAML as Go duration text ("15m", "1h30m").
type Duration time.Duration

// MarshalYAML writes d as its shortest Go duration text: "15m" rather than "15m0s".
func (d Duration) MarshalYAML() (any, error) {
	s := time.Duration(d).String()
	if strings.HasSuffix(s, "m0s") {
		s = s[:len(s)-2]
	}
	if strings.HasSuffix(s, "h0m") {
		s = s[:len(s)-2]
	}
	return s, nil
}

// UnmarshalYAML reads Go duration text.
func (d *Duration) UnmarshalYAML(n *yaml.Node) error {
	if n.Kind != yaml.ScalarNode || n.ShortTag() != "!!str" {
		return &loaderr.Error{
			Line:    n.Line,
			Column:  n.Column,
			Problem: fmt.Sprintf("line %d: want a duration such as 15m", n.Line),
			Fix:     "write the duration as a Go duration string such as 15m or 1h",
		}
	}
	v, err := time.ParseDuration(n.Value)
	if err != nil {
		return &loaderr.Error{
			Line:    n.Line,
			Column:  n.Column,
			Problem: fmt.Sprintf("line %d: %v", n.Line, err),
			Fix:     "write a valid Go duration string such as 15m or 1h30m",
			Err:     err,
		}
	}
	*d = Duration(v)
	return nil
}
