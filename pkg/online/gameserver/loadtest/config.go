package loadtest

import (
	"bytes"
	"crypto/ecdh"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"go.yaml.in/yaml/v3"
)

const (
	// ConfigVersion is the loadtest.yaml schema version this package reads and writes.
	ConfigVersion = 1

	// FileName is the default configuration file name for game loadtest.
	FileName = "loadtest.yaml"

	// DefaultStepInterval is the bot tick period used when Config.StepInterval is zero.
	DefaultStepInterval = 50 * time.Millisecond

	// DefaultMetricsInterval is how often Config.MetricsURL is scraped when Config.MetricsInterval is zero.
	DefaultMetricsInterval = 5 * time.Second
)

const fixConfig = "fix loadtest.yaml: version 1, a ws://, wss://, or udp:// target with host and port, positive clients and duration, non-negative rampUp and intervals, and a script name"

// Config is a versioned loadtest.yaml document describing one network load-test
// scenario. Bots launch evenly over RampUp and hold steady for Duration (total
// active window RampUp + Duration).
type Config struct {
	Version         int           `yaml:"version"`
	Target          string        `yaml:"target"`
	UDPPublicKey    string        `yaml:"udpPublicKey,omitempty"`
	Clients         int           `yaml:"clients"`
	RampUp          time.Duration `yaml:"rampUp,omitempty"`
	Duration        time.Duration `yaml:"duration"`
	StepInterval    time.Duration `yaml:"stepInterval,omitempty"`
	Script          string        `yaml:"script"`
	MetricsURL      string        `yaml:"metricsURL,omitempty"`
	MetricsInterval time.Duration `yaml:"metricsInterval,omitempty"`
	ClientVersion   string        `yaml:"clientVersion,omitempty"`
}

// DefaultConfig returns a starter loadtest.yaml configuration targeting a local
// WebSocket server with 16 clients, a 1s ramp-up, 10s steady duration, and
// metrics scraping on http://127.0.0.1:8081/metrics.
func DefaultConfig() Config {
	return Config{
		Version:         ConfigVersion,
		Target:          "ws://127.0.0.1:8443/game",
		Clients:         16,
		RampUp:          time.Second,
		Duration:        10 * time.Second,
		Script:          "pingpong",
		MetricsURL:      "http://127.0.0.1:8081/metrics",
		MetricsInterval: DefaultMetricsInterval,
	}
}

// Load decodes and validates a loadtest.yaml document. Unknown fields, trailing
// YAML documents, and unsupported versions are refused with a *loaderr.Error.
func Load(data []byte) (Config, error) {
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	var cfg Config
	if err := dec.Decode(&cfg); err != nil {
		if errors.Is(err, io.EOF) {
			return Config{}, loaderr.Locate(loaderr.Errorf("version", "set version: 1", "missing version (empty document)"), "", data, fixConfig)
		}
		return Config{}, loaderr.Locate(err, "", data, fixConfig)
	}
	var trailing any
	if err := dec.Decode(&trailing); !errors.Is(err, io.EOF) {
		if err == nil {
			err = errors.New("loadtest: trailing YAML document")
		}
		return Config{}, loaderr.Locate(err, "", data, fixConfig)
	}
	if err := cfg.Validate(); err != nil {
		return Config{}, loaderr.Locate(err, "", data, fixConfig)
	}
	return cfg, nil
}

// LoadFile reads, decodes, and validates a loadtest.yaml file from disk.
func LoadFile(path string) (Config, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return Config{}, err
	}
	cfg, err := Load(data)
	if err != nil {
		return Config{}, loaderr.WithFile(err, path)
	}
	return cfg, nil
}

// Marshal validates cfg and encodes it as deterministic YAML with 2-space
// indentation.
func (c Config) Marshal() ([]byte, error) {
	if err := c.Validate(); err != nil {
		return nil, err
	}
	return encodeYAML(c)
}

// SaveFile writes cfg to path in canonical YAML form, creating parent
// directories as needed.
func SaveFile(path string, cfg Config) error {
	data, err := cfg.Marshal()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return os.WriteFile(path, data, 0o644)
}

// Validate checks every field of c and returns a *loaderr.Error naming the
// first invalid field.
func (c Config) Validate() error {
	if c.Version != ConfigVersion {
		return loaderr.Errorf("version", fmt.Sprintf("set version: %d", ConfigVersion), "unsupported loadtest config version %d", c.Version)
	}
	scheme, err := validateTarget(c.Target)
	if err != nil {
		return err
	}
	if c.UDPPublicKey != "" {
		if scheme != "udp" {
			return loaderr.Errorf("udpPublicKey", "remove udpPublicKey or change target to a udp:// address", "udpPublicKey is only valid for udp:// targets")
		}
		if _, err := ParseUDPPublicKey(c.UDPPublicKey); err != nil {
			return loaderr.Errorf("udpPublicKey", "set udpPublicKey to a 64-character hex-encoded X25519 public key", "%v", err)
		}
	}
	if c.Clients <= 0 {
		return loaderr.Errorf("clients", "set clients to a positive integer", "clients must be positive, got %d", c.Clients)
	}
	if c.RampUp < 0 {
		return loaderr.Errorf("rampUp", "set rampUp to 0s or a positive duration", "rampUp must be non-negative, got %s", c.RampUp)
	}
	if c.Duration <= 0 {
		return loaderr.Errorf("duration", "set duration to a positive duration such as 10s or 2m", "duration must be positive, got %s", c.Duration)
	}
	if c.StepInterval < 0 {
		return loaderr.Errorf("stepInterval", "set stepInterval to 0s (default 50ms) or a positive duration", "stepInterval must be non-negative, got %s", c.StepInterval)
	}
	if strings.TrimSpace(c.Script) == "" {
		return loaderr.Errorf("script", "set script to the name of a registered bot script", "script is required")
	}
	if c.MetricsURL != "" {
		if err := validateMetricsURL(c.MetricsURL); err != nil {
			return err
		}
	}
	if c.MetricsInterval < 0 {
		return loaderr.Errorf("metricsInterval", "set metricsInterval to 0s (default 5s) or a positive duration", "metricsInterval must be non-negative, got %s", c.MetricsInterval)
	}
	return nil
}

// ParseUDPPublicKey decodes a hex-encoded 32-byte X25519 public key as printed
// by UDPServer.PublicKey().Bytes().
func ParseUDPPublicKey(hexKey string) (*ecdh.PublicKey, error) {
	raw, err := hex.DecodeString(strings.TrimSpace(hexKey))
	if err != nil {
		return nil, fmt.Errorf("invalid hex UDP public key: %w", err)
	}
	if len(raw) != 32 {
		return nil, fmt.Errorf("UDP public key must be 32 bytes (64 hex chars), got %d bytes", len(raw))
	}
	key, err := ecdh.X25519().NewPublicKey(raw)
	if err != nil {
		return nil, fmt.Errorf("invalid X25519 UDP public key: %w", err)
	}
	return key, nil
}

func validateTarget(raw string) (string, error) {
	if strings.TrimSpace(raw) == "" {
		return "", loaderr.Errorf("target", "set target to ws://host:port/path, wss://host:port/path, or udp://host:port", "target is required")
	}
	u, err := url.Parse(raw)
	if err != nil {
		return "", loaderr.Errorf("target", "use a valid ws://, wss://, or udp:// URL", "invalid target URL %q: %v", raw, err)
	}
	switch u.Scheme {
	case "ws", "wss":
		if u.Host == "" {
			return "", loaderr.Errorf("target", "include a host in the WebSocket target URL", "target %q has no host", raw)
		}
		if port := u.Port(); port != "" {
			if err := validatePort(port); err != nil {
				return "", loaderr.Errorf("target", "use a valid TCP port (1-65535)", "target %q: %v", raw, err)
			}
		}
	case "udp":
		host, port, err := net.SplitHostPort(u.Host)
		if err != nil || host == "" || port == "" {
			return "", loaderr.Errorf("target", "use udp://host:port with an explicit host and port", "UDP target %q must have host:port", raw)
		}
		if err := validatePort(port); err != nil {
			return "", loaderr.Errorf("target", "use a valid UDP port (1-65535)", "target %q: %v", raw, err)
		}
		if pub := u.Query().Get("pubkey"); pub != "" {
			if _, err := ParseUDPPublicKey(pub); err != nil {
				return "", loaderr.Errorf("target", "set pubkey query parameter to a 64-character hex X25519 public key", "target %q: %v", raw, err)
			}
		}
	default:
		return "", loaderr.Errorf("target", "use ws://, wss://, or udp:// as the target scheme", "unsupported target scheme %q in %q", u.Scheme, raw)
	}
	return u.Scheme, nil
}

func validateMetricsURL(raw string) error {
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return loaderr.Errorf("metricsURL", "set metricsURL to an http:// or https:// URL such as http://localhost:8081/metrics", "invalid metricsURL %q", raw)
	}
	if port := u.Port(); port != "" {
		if err := validatePort(port); err != nil {
			return loaderr.Errorf("metricsURL", "use a valid HTTP port (1-65535)", "metricsURL %q: %v", raw, err)
		}
	}
	return nil
}

func validatePort(port string) error {
	n, err := strconv.Atoi(port)
	if err != nil || n < 1 || n > 65535 {
		return fmt.Errorf("invalid port %q", port)
	}
	return nil
}

func (c Config) effectiveStepInterval() time.Duration {
	if c.StepInterval > 0 {
		return c.StepInterval
	}
	return DefaultStepInterval
}

func (c Config) effectiveMetricsInterval() time.Duration {
	if c.MetricsInterval > 0 {
		return c.MetricsInterval
	}
	return DefaultMetricsInterval
}

func encodeYAML(v any) ([]byte, error) {
	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	if err := enc.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}
