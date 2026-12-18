package admin

import (
	"fmt"
	"strings"
	"time"

	"go.yaml.in/yaml/v3"

	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"github.com/nsgo-dev/nsgo-game/pkg/online/internal/cors"
)

// Defaults and bounds of a session's lifetime.
const (
	// DefaultSessionTTL is how long a session lasts from sign-in when Config.SessionTTL is zero.
	DefaultSessionTTL = 8 * time.Hour
	// DefaultIdleTimeout is how long a session lasts without a request when Config.IdleTimeout is zero.
	DefaultIdleTimeout = 30 * time.Minute
	// MaxSessionTTL is the longest Config.SessionTTL.
	MaxSessionTTL = 24 * time.Hour
)

// Config is the admin: block of a service daemon's configuration file (accountsd, cloudsaved, leaderboardd). Without it the daemon has no admin listener and serves no admin route.
//
//	admin:
//	  addr: 127.0.0.1:9090
//	  operators: operators.yaml
//	  audit: audit
//	  allowedOrigins:
//	    - https://console.example.com
//	  sessionTTL: 8h
//	  idleTimeout: 30m
//	  console: console.yaml
//
// Relative paths are relative to the directory of the configuration file. Marshal writes the fields in this order, allowedOrigins only when it has entries and the durations and console only when set.
type Config struct {
	// Addr is the address the admin listener listens on, such as 127.0.0.1:9090. It must differ from the player-facing address; keep it on a private network or behind a proxy that only operators reach.
	Addr string `yaml:"addr"`
	// Operators is the path of the operators file (Operators). Its TOTP secrets file, when an operator needs one, is at TOTPPath of it.
	Operators string `yaml:"operators"`
	// Audit is the directory of the audit log, one JSON Lines file per UTC day (package audit).
	Audit string `yaml:"audit"`
	// AllowedOrigins are the web origins of an operator console allowed to call the listener from a browser with a session; a state-changing request on a session from any other origin, or with no origin, is refused. Command-line tools that use bearer tokens need no entry.
	AllowedOrigins []string `yaml:"allowedOrigins,omitempty"`
	// SessionTTL is how long a session lasts from sign-in, from 1m to MaxSessionTTL; zero means DefaultSessionTTL.
	SessionTTL Duration `yaml:"sessionTTL,omitempty"`
	// IdleTimeout ends a session that makes no request for this long, from 1m to the session TTL; zero means DefaultIdleTimeout or the session TTL, whichever is shorter.
	IdleTimeout Duration `yaml:"idleTimeout,omitempty"`
	// Console is the path of console.yaml (package console), for the operator console the listener serves at /admin/ when the services' admin listeners are on several origins: its title and the origin of each other service's admin listener. Empty serves the console with this listener's service alone.
	Console string `yaml:"console,omitempty"`
}

// Validate checks c, naming fields under prefix (such as "admin") in its errors.
func (c *Config) Validate(prefix string) error {
	field := func(name string) string {
		if prefix == "" {
			return name
		}
		return prefix + "." + name
	}
	if c == nil {
		return nil
	}
	if c.Addr == "" {
		return loaderr.Errorf(field("addr"), "set addr to the address the admin listener listens on, such as 127.0.0.1:9090", "admin: config needs an addr")
	}
	if c.Operators == "" {
		return loaderr.Errorf(field("operators"), "set operators to the path of the operators file, such as operators.yaml", "admin: config needs an operators file")
	}
	if c.Audit == "" {
		return loaderr.Errorf(field("audit"), "set audit to the directory of the audit log, such as audit", "admin: config needs an audit directory")
	}
	if err := cors.ValidateOrigins(c.AllowedOrigins); err != nil {
		return loaderr.Errorf(field("allowedOrigins"), "set each allowedOrigins entry to an origin such as https://console.example.com with no path, query or fragment", "admin: %w", err)
	}
	ttl := time.Duration(c.SessionTTL)
	if ttl != 0 && (ttl < time.Minute || ttl > MaxSessionTTL) {
		return loaderr.Errorf(field("sessionTTL"), "set sessionTTL to a duration from 1m to 24h, such as 8h", "admin: sessionTTL %v must be from 1m to 24h", ttl)
	}
	idle := time.Duration(c.IdleTimeout)
	if idle != 0 && (idle < time.Minute || idle > c.sessionTTL()) {
		return loaderr.Errorf(field("idleTimeout"), "set idleTimeout to a duration from 1m to the session TTL, such as 30m", "admin: idleTimeout %v must be from 1m to the session TTL %v", idle, c.sessionTTL())
	}
	return nil
}

func (c *Config) sessionTTL() time.Duration {
	if c.SessionTTL == 0 {
		return DefaultSessionTTL
	}
	return time.Duration(c.SessionTTL)
}

func (c *Config) idleTimeout() time.Duration {
	if c.IdleTimeout != 0 {
		return time.Duration(c.IdleTimeout)
	}
	return min(DefaultIdleTimeout, c.sessionTTL())
}

// Normalize sets an empty AllowedOrigins to nil, so a parsed block marshals as it was written; a configuration's ParseConfig calls it.
func (c *Config) Normalize() {
	if c != nil && len(c.AllowedOrigins) == 0 {
		c.AllowedOrigins = nil
	}
}

// Duration is a time.Duration written in YAML as Go duration text ("30m", "8h").
type Duration time.Duration

// MarshalYAML writes d as its shortest Go duration text: "30m" rather than "30m0s".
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
		return &loaderr.Error{Line: n.Line, Column: n.Column, Problem: fmt.Sprintf("line %d: want a duration such as 30m", n.Line), Fix: "write the duration as a Go duration string such as 30m or 8h"}
	}
	v, err := time.ParseDuration(n.Value)
	if err != nil {
		return &loaderr.Error{Line: n.Line, Column: n.Column, Problem: fmt.Sprintf("line %d: %v", n.Line, err), Fix: "write a valid Go duration string such as 30m or 8h", Err: err}
	}
	*d = Duration(v)
	return nil
}
