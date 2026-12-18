package analytics

import (
	"bytes"
	"fmt"
	"io"
	"strings"

	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"go.yaml.in/yaml/v3"
)

// ConfigVersion is the schema version of an analytics collector config YAML file.
const ConfigVersion = 1

// DefaultAudience is the JWT audience the collector accepts when Config.Audience is empty.
const DefaultAudience = "analytics"

const (
	fixConfig        = "write analytics.yaml as version: 1 with optional audience, requireAuth, allowedOrigins, retainDays, maxBatchBytes, maxBatchEvents and metrics"
	fixConfigVersion = "set version: 1"
)

// Config is the versioned YAML configuration of a self-hosted analytics collector (apps/analyticsd).
type Config struct {
	// Version must equal ConfigVersion (1).
	Version int `yaml:"version"`
	// Audience is the account token audience accepted on Authorization: Bearer headers (defaults to DefaultAudience).
	Audience string `yaml:"audience,omitempty"`
	// RequireAuth refuses unauthenticated POST /v1/events requests when true; false allows anonymous consented events while verifying any token that is sent.
	RequireAuth bool `yaml:"requireAuth,omitempty"`
	// AllowedOrigins lists browser origins permitted by CORS preflight responses.
	AllowedOrigins []string `yaml:"allowedOrigins,omitempty"`
	// RetainDays is how many days of daily JSON Lines files FileSink keeps (0 keeps all).
	RetainDays int `yaml:"retainDays,omitempty"`
	// MaxBatchBytes caps uncompressed POST /v1/events payload size in bytes (0 uses DefaultMaxBatchBytes).
	MaxBatchBytes int `yaml:"maxBatchBytes,omitempty"`
	// MaxBatchEvents caps events per POST /v1/events request (0 uses DefaultMaxBatchEvents).
	MaxBatchEvents int `yaml:"maxBatchEvents,omitempty"`
	// Metrics optionally binds a dedicated listener serving /healthz, /readyz and /metrics.
	Metrics string `yaml:"metrics,omitempty"`
}

// TokenAudience returns Config.Audience or DefaultAudience when unset.
func (c Config) TokenAudience() string {
	if c.Audience == "" {
		return DefaultAudience
	}
	return c.Audience
}

// ParseConfig parses and validates a strict versioned analytics collector YAML configuration.
func ParseConfig(data []byte) (Config, error) {
	cfg, err := parseConfig(data)
	if err != nil {
		return Config{}, loaderr.Locate(err, "", data, fixConfig)
	}
	return cfg, nil
}

func parseConfig(data []byte) (Config, error) {
	if len(bytes.TrimSpace(data)) == 0 {
		return Config{}, loaderr.Errorf("", fixConfig, "analytics: empty config YAML")
	}
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	var cfg Config
	if err := dec.Decode(&cfg); err != nil {
		return Config{}, fmt.Errorf("analytics: parse config YAML: %w", err)
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		if err == nil {
			return Config{}, loaderr.Errorf("", "keep one YAML document in analytics.yaml; remove the trailing --- document", "analytics: config has trailing YAML documents")
		}
		return Config{}, fmt.Errorf("analytics: parse config YAML: %w", err)
	}
	if err := cfg.Validate(); err != nil {
		return Config{}, err
	}
	return cfg, nil
}

// Validate checks Config fields for valid ranges and syntax.
func (c Config) Validate() error {
	if c.Version != ConfigVersion {
		return loaderr.Errorf("version", fixConfigVersion, "analytics: config version must be %d, got %d", ConfigVersion, c.Version)
	}
	if strings.TrimSpace(c.Audience) != c.Audience {
		return loaderr.Errorf("audience", "remove leading or trailing whitespace from audience", "analytics: audience %q has surrounding whitespace", c.Audience)
	}
	if c.RetainDays < 0 {
		return loaderr.Errorf("retainDays", "set retainDays to 0 (keep all) or a positive day count", "analytics: negative retainDays %d", c.RetainDays)
	}
	if c.MaxBatchBytes < 0 {
		return loaderr.Errorf("maxBatchBytes", "set maxBatchBytes to 0 (default) or a positive byte limit", "analytics: negative maxBatchBytes %d", c.MaxBatchBytes)
	}
	if c.MaxBatchEvents < 0 {
		return loaderr.Errorf("maxBatchEvents", "set maxBatchEvents to 0 (default) or a positive event limit", "analytics: negative maxBatchEvents %d", c.MaxBatchEvents)
	}
	for i, origin := range c.AllowedOrigins {
		if strings.TrimSpace(origin) == "" {
			return loaderr.Errorf(fmt.Sprintf("allowedOrigins[%d]", i), "provide a non-empty origin such as https://game.example.com", "analytics: empty allowed origin")
		}
	}
	return nil
}

// EncodeConfig writes deterministic YAML for c after validating it.
func EncodeConfig(c Config) ([]byte, error) {
	if err := c.Validate(); err != nil {
		return nil, err
	}
	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(c); err != nil {
		return nil, err
	}
	if err := enc.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}
