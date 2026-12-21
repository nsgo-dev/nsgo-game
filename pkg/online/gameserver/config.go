package gameserver

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"math"
	"net"
	"net/url"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"github.com/nsgo-dev/nsgo-game/pkg/online/admin"
	"go.yaml.in/yaml/v3"
)

// ConfigVersion is the server.yaml version this package reads and writes.
const ConfigVersion = 1

const fixConfig = "fix server.yaml: version 1, a listen address with a port, a known limit policy, and non-negative durations and limits"

// Policy is what a guard does with a peer that exceeds its limits, as written in server.yaml.
type Policy string

const (
	// PolicyThrottle drops over-limit packets and keeps the peer connected.
	PolicyThrottle Policy = "throttle"
	// PolicyDrop silently drops over-limit packets without disconnecting.
	PolicyDrop Policy = "drop"
	// PolicyDisconnect drops the packet and refuses the peer from then on.
	PolicyDisconnect Policy = "disconnect"
)

// GuardPolicy returns the LimitPolicy the config names, and false when it names none the guard knows. An empty policy is LimitThrottle, the zero policy.
func (p Policy) GuardPolicy() (LimitPolicy, bool) {
	switch p {
	case "", PolicyThrottle:
		return LimitThrottle, true
	case PolicyDrop:
		return LimitDrop, true
	case PolicyDisconnect:
		return LimitDisconnect, true
	}
	return LimitThrottle, false
}

// Config is one versioned server.yaml: a dedicated server's listeners, TLS files, admission, per-peer limits, rooms, match rate, health endpoint and optional admin listener. It holds file paths, never credentials.
type Config struct {
	Version int           `yaml:"version"`
	Listen  ListenConfig  `yaml:"listen"`
	TLS     *TLSConfig    `yaml:"tls,omitempty"`
	Auth    AuthConfig    `yaml:"auth,omitempty"`
	Limits  LimitsConfig  `yaml:"limits,omitempty"`
	Rooms   RoomsConfig   `yaml:"rooms,omitempty"`
	Match   MatchConfig   `yaml:"match,omitempty"`
	Health  HealthConfig  `yaml:"health,omitempty"`
	Admin   *admin.Config `yaml:"admin,omitempty"`
}

// ListenConfig selects the transports the server answers on; at least one address is required.
type ListenConfig struct {
	WebSocket WebSocketListen `yaml:"websocket,omitempty"`
	UDP       UDPListen       `yaml:"udp,omitempty"`
}

// WebSocketListen is the WebSocket listener: Addr is a host:port, and Origins lists the HTTP origins a browser client may connect from, an empty list accepting any.
type WebSocketListen struct {
	Addr    string   `yaml:"addr,omitempty"`
	Origins []string `yaml:"origins,omitempty"`
}

// UDPListen is the plain UDP listener's host:port.
type UDPListen struct {
	Addr string `yaml:"addr,omitempty"`
}

// TLSConfig names the certificate and key files for the WebSocket listener; both are required together.
type TLSConfig struct {
	CertFile string `yaml:"certFile"`
	KeyFile  string `yaml:"keyFile"`
}

// AuthConfig is a server's admission settings: how long a dropped peer keeps its session, how long a peer may stay silent, and the most peers it holds.
type AuthConfig struct {
	GracePeriod time.Duration `yaml:"gracePeriod,omitempty"`
	IdleTimeout time.Duration `yaml:"idleTimeout,omitempty"`
	MaxPeers    int           `yaml:"maxPeers,omitempty"`
}

// LimitsConfig is the per-peer traffic guard: what it does past a limit, the sustained and burst rates, owner-update bounds, the largest single message, and progressive violation strike thresholds.
type LimitsConfig struct {
	Policy                Policy  `yaml:"policy,omitempty"`
	PacketsPerSecond      float64 `yaml:"packetsPerSecond,omitempty"`
	BytesPerSecond        float64 `yaml:"bytesPerSecond,omitempty"`
	BurstPackets          float64 `yaml:"burstPackets,omitempty"`
	BurstBytes            float64 `yaml:"burstBytes,omitempty"`
	OwnerUpdatesPerSecond float64 `yaml:"ownerUpdatesPerSecond,omitempty"`
	BurstOwnerUpdates     float64 `yaml:"burstOwnerUpdates,omitempty"`
	MaxMessageSize        int     `yaml:"maxMessageSize,omitempty"`
	MaxPendingReliable    int     `yaml:"maxPendingReliable,omitempty"`
	MaxViolationScore     float64 `yaml:"maxViolationScore,omitempty"`
	ViolationDecay        float64 `yaml:"violationDecay,omitempty"`
}

// GuardLimits converts l into a runtime Limits struct for NewGuard.
func (l LimitsConfig) GuardLimits() Limits {
	return Limits{
		PacketsPerSecond:      l.PacketsPerSecond,
		BytesPerSecond:        l.BytesPerSecond,
		BurstPackets:          l.BurstPackets,
		BurstBytes:            l.BurstBytes,
		OwnerUpdatesPerSecond: l.OwnerUpdatesPerSecond,
		BurstOwnerUpdates:     l.BurstOwnerUpdates,
		MaxMessageSize:        l.MaxMessageSize,
		MaxPendingReliable:    l.MaxPendingReliable,
		MaxViolationScore:     l.MaxViolationScore,
		ViolationDecay:        l.ViolationDecay,
	}
}

// RoomsConfig is the room manager's settings: the seats a new room gets, how long an empty room stays open, and the process-wide room and member caps.
type RoomsConfig struct {
	DefaultCapacity int           `yaml:"defaultCapacity,omitempty"`
	EmptyTimeout    time.Duration `yaml:"emptyTimeout,omitempty"`
	MaxRooms        int           `yaml:"maxRooms,omitempty"`
	MaxMembers      int           `yaml:"maxMembers,omitempty"`
}

// MatchConfig is how often the server steps its matches, in steps per second.
type MatchConfig struct {
	Rate int `yaml:"rate,omitempty"`
}

// HealthConfig is the host:port of the health and metrics endpoint, or empty to serve none.
type HealthConfig struct {
	Addr string `yaml:"addr,omitempty"`
}

// DefaultConfig returns the settings dedicatedserver init writes: WebSocket on :8443 and UDP on :8444, a 1024-peer allowance with a 15s grace period, disconnect on abuse, four-seat rooms, a 60 Hz match and health on :9090.
func DefaultConfig() Config {
	return Config{
		Version: ConfigVersion,
		Listen: ListenConfig{
			WebSocket: WebSocketListen{Addr: ":8443"},
			UDP:       UDPListen{Addr: ":8444"},
		},
		Auth: AuthConfig{GracePeriod: 15 * time.Second, IdleTimeout: 10 * time.Second, MaxPeers: 1024},
		Limits: LimitsConfig{
			Policy:           PolicyDisconnect,
			PacketsPerSecond: 120,
			BytesPerSecond:   65536,
			MaxMessageSize:   4096,
		},
		Rooms:  RoomsConfig{DefaultCapacity: 4, EmptyTimeout: 2 * time.Minute},
		Match:  MatchConfig{Rate: 60},
		Health: HealthConfig{Addr: ":9090"},
	}
}

// ParseConfig decodes and validates one server.yaml. It refuses unknown fields and a second YAML document, and returns a *loaderr.Error naming the field and a fix.
func ParseConfig(data []byte) (*Config, error) {
	var c Config
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	if err := dec.Decode(&c); err != nil {
		return nil, loaderr.Locate(fmt.Errorf("gameserver: decode: %w", err), "", data, fixConfig)
	}
	var extra yaml.Node
	if err := dec.Decode(&extra); err != io.EOF {
		if err == nil {
			err = loaderr.Errorf("", "keep one YAML document in server.yaml; remove the trailing --- document", "gameserver: unexpected trailing YAML document")
		}
		return nil, loaderr.Locate(err, "", data, fixConfig)
	}
	c.Admin.Normalize()
	if err := c.Validate(); err != nil {
		return nil, loaderr.Locate(err, "", data, fixConfig)
	}
	return &c, nil
}

// Marshal validates the config and writes it as deterministic YAML, one field per line in declaration order, so a parsed and rewritten file keeps its bytes.
func (c *Config) Marshal() ([]byte, error) {
	if err := c.Validate(); err != nil {
		return nil, err
	}
	var b bytes.Buffer
	e := yaml.NewEncoder(&b)
	e.SetIndent(2)
	if err := e.Encode(c); err != nil {
		_ = e.Close()
		return nil, err
	}
	if err := e.Close(); err != nil {
		return nil, err
	}
	return b.Bytes(), nil
}

// Validate reports a wrong version, a server with no listener, a malformed address or origin, half a TLS pair, and an unknown policy or a negative duration, rate, cap or limit.
func (c *Config) Validate() error {
	if c == nil {
		return loaderr.Errorf("", "pass a non-nil *gameserver.Config", "gameserver: nil config")
	}
	if c.Version != ConfigVersion {
		return loaderr.Errorf("version", fmt.Sprintf("set version: %d", ConfigVersion), "gameserver: unsupported version %d", c.Version)
	}
	if c.Listen.WebSocket.Addr == "" && c.Listen.UDP.Addr == "" {
		return loaderr.Errorf("listen", "set listen.websocket.addr or listen.udp.addr so clients can connect", "gameserver: no listener configured")
	}
	for path, addr := range map[string]string{"listen.websocket.addr": c.Listen.WebSocket.Addr, "listen.udp.addr": c.Listen.UDP.Addr, "health.addr": c.Health.Addr} {
		if addr == "" {
			continue
		}
		if err := validateAddr(addr); err != nil {
			return loaderr.Errorf(path, "write a host:port address such as \":8443\"", "gameserver: %s %q: %v", path, addr, err)
		}
	}
	for i, origin := range c.Listen.WebSocket.Origins {
		u, err := url.Parse(origin)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || (u.Path != "" && u.Path != "/") || u.RawQuery != "" || u.Fragment != "" || u.User != nil {
			return loaderr.Errorf(fmt.Sprintf("listen.websocket.origins[%d]", i), "write an origin such as https://play.example.com, with a scheme and a host and nothing else", "gameserver: origin %q is not an http or https origin", origin)
		}
	}
	// Only netplay's TLS listener takes an origin allowlist, so naming origins without TLS would silently accept every browser origin.
	if len(c.Listen.WebSocket.Origins) > 0 && c.TLS == nil {
		return loaderr.Errorf("listen.websocket.origins", "set tls.certFile and tls.keyFile, which is the listener that applies the origin allowlist, or remove origins", "gameserver: origins without tls are not checked")
	}
	if c.TLS != nil {
		if c.TLS.CertFile == "" || c.TLS.KeyFile == "" {
			return loaderr.Errorf("tls", "set both tls.certFile and tls.keyFile, or remove the tls section", "gameserver: tls needs a certificate and a key file")
		}
		if c.Listen.WebSocket.Addr == "" {
			return loaderr.Errorf("tls", "set listen.websocket.addr, the listener TLS applies to", "gameserver: tls without a WebSocket listener")
		}
	}
	if c.Auth.GracePeriod < 0 {
		return loaderr.Errorf("auth.gracePeriod", "set gracePeriod to how long a dropped peer keeps its session, 0 or more", "gameserver: auth.gracePeriod %v must be non-negative", c.Auth.GracePeriod)
	}
	if c.Auth.IdleTimeout < 0 {
		return loaderr.Errorf("auth.idleTimeout", "set idleTimeout to how long a peer may stay silent, 0 or more", "gameserver: auth.idleTimeout %v must be non-negative", c.Auth.IdleTimeout)
	}
	if c.Auth.MaxPeers < 0 {
		return loaderr.Errorf("auth.maxPeers", "set maxPeers to the most peers held at once, 0 or more", "gameserver: auth.maxPeers %d must be non-negative", c.Auth.MaxPeers)
	}
	if _, ok := c.Limits.Policy.GuardPolicy(); !ok {
		return loaderr.Errorf("limits.policy", "set policy to throttle, drop or disconnect", "gameserver: unknown limits.policy %q", c.Limits.Policy)
	}
	for path, v := range map[string]float64{
		"limits.packetsPerSecond":      c.Limits.PacketsPerSecond,
		"limits.bytesPerSecond":        c.Limits.BytesPerSecond,
		"limits.burstPackets":          c.Limits.BurstPackets,
		"limits.burstBytes":            c.Limits.BurstBytes,
		"limits.ownerUpdatesPerSecond": c.Limits.OwnerUpdatesPerSecond,
		"limits.burstOwnerUpdates":     c.Limits.BurstOwnerUpdates,
		"limits.maxViolationScore":     c.Limits.MaxViolationScore,
		"limits.violationDecay":        c.Limits.ViolationDecay,
	} {
		if !nonNegativeFinite(v) {
			return loaderr.Errorf(path, "set a rate, 0 or more and finite", "gameserver: %s %v must be non-negative and finite", path, v)
		}
	}
	for path, v := range map[string]int{"limits.maxMessageSize": c.Limits.MaxMessageSize, "limits.maxPendingReliable": c.Limits.MaxPendingReliable, "rooms.defaultCapacity": c.Rooms.DefaultCapacity, "rooms.maxRooms": c.Rooms.MaxRooms, "rooms.maxMembers": c.Rooms.MaxMembers, "auth.maxPeers": c.Auth.MaxPeers, "match.rate": c.Match.Rate} {
		if v < 0 {
			return loaderr.Errorf(path, "set a count, 0 or more", "gameserver: %s %d must be non-negative", path, v)
		}
	}
	if c.Rooms.EmptyTimeout < 0 {
		return loaderr.Errorf("rooms.emptyTimeout", "set emptyTimeout to how long an empty room stays open, 0 or more", "gameserver: rooms.emptyTimeout %v must be non-negative", c.Rooms.EmptyTimeout)
	}
	if c.Match.Rate > 1000 {
		return loaderr.Errorf("match.rate", "set rate to the steps per second, 1 to 1000", "gameserver: match.rate %d is above 1000", c.Match.Rate)
	}
	if c.Admin != nil {
		if err := c.Admin.Validate("admin"); err != nil {
			return err
		}
		if err := validateAddr(c.Admin.Addr); err != nil {
			return loaderr.Errorf("admin.addr", "write a host:port address such as \"127.0.0.1:9091\"", "gameserver: admin.addr %q: %v", c.Admin.Addr, err)
		}
		_, adminPort, _ := net.SplitHostPort(c.Admin.Addr)
		if adminPort != "0" {
			for _, other := range []struct {
				name string
				addr string
			}{
				{"listen.websocket.addr", c.Listen.WebSocket.Addr},
				{"listen.udp.addr", c.Listen.UDP.Addr},
				{"health.addr", c.Health.Addr},
			} {
				if other.addr != "" && c.Admin.Addr == other.addr {
					return loaderr.Errorf("admin.addr", fmt.Sprintf("use a separate listen address from %s", other.name), "gameserver: admin.addr %q must differ from %s", c.Admin.Addr, other.name)
				}
			}
		}
	}
	return nil
}

// validateAddr reports an address without a usable host:port split or with no port, so a listener cannot start on it.
func validateAddr(addr string) error {
	if addr == "" {
		return errors.New("empty address")
	}
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return err
	}
	_ = host
	if port == "" {
		return errors.New("no port")
	}
	if p, err := net.LookupPort("tcp", port); err != nil {
		return err
	} else if p < 0 || p > 65535 {
		return errors.New("port out of range")
	}
	return nil
}

func nonNegativeFinite(v float64) bool { return v >= 0 && !math.IsInf(v, 0) && !math.IsNaN(v) }
