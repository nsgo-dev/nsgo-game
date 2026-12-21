package gameserver_test

import (
	"bytes"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/internal/formattest"
	"github.com/nsgo-dev/nsgo-game/pkg/online/gameserver"
)

func TestFormatConformance(t *testing.T) {
	formattest.Run(t, formattest.Format[*gameserver.Config]{
		Decode: func(data []byte) (*gameserver.Config, error) { return gameserver.ParseConfig(data) },
		Encode: func(c *gameserver.Config) ([]byte, error) { return c.Marshal() },
		Files:  []string{"testdata/*.yaml"},
		Doc:    "online/gameserver",
	})
}

func TestDefaultConfigRoundTrips(t *testing.T) {
	def := gameserver.DefaultConfig()
	data, err := def.Marshal()
	if err != nil {
		t.Fatal(err)
	}
	back, err := gameserver.ParseConfig(data)
	if err != nil {
		t.Fatalf("ParseConfig of the default config: %v\n%s", err, data)
	}
	again, err := back.Marshal()
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(data, again) {
		t.Fatalf("the default config changed when parsed and written again\n%s\n%s", data, again)
	}
	if back.Auth.GracePeriod != 15*time.Second || back.Match.Rate != 60 || back.Rooms.DefaultCapacity != 4 {
		t.Fatalf("parsed defaults = %+v", back)
	}
	if policy, ok := back.Limits.Policy.GuardPolicy(); !ok || policy != gameserver.LimitDisconnect {
		t.Fatalf("default policy = %v (known %v), want disconnect", policy, ok)
	}
}

func TestParseConfigRefusesBadDocuments(t *testing.T) {
	good := "version: 1\nlisten:\n  websocket:\n    addr: \":8443\"\n"
	for name, src := range map[string]string{
		"no listener":            "version: 1\n",
		"no port":                "version: 1\nlisten:\n  websocket:\n    addr: \"localhost\"\n",
		"bad port":               "version: 1\nlisten:\n  websocket:\n    addr: \":99999\"\n",
		"origin without scheme":  good + "    origins: [play.example.com]\n",
		"origin with path":       good + "    origins: [https://play.example.com/game]\n",
		"origins without tls":    good + "    origins: [https://play.example.com]\n",
		"half tls":               good + "tls:\n  certFile: cert.pem\n",
		"tls without ws":         "version: 1\nlisten:\n  udp:\n    addr: \":8444\"\ntls:\n  certFile: a.pem\n  keyFile: b.pem\n",
		"unknown policy":         good + "limits:\n  policy: ignore\n",
		"negative rate":          good + "limits:\n  packetsPerSecond: -1\n",
		"nan rate":               good + "limits:\n  bytesPerSecond: .nan\n",
		"negative match":         good + "match:\n  rate: -1\n",
		"rate above 1000":        good + "match:\n  rate: 2000\n",
		"negative grace":         good + "auth:\n  gracePeriod: -1s\n",
		"negative timeout":       good + "rooms:\n  emptyTimeout: -1s\n",
		"unknown field":          good + "maxPlayers: 2\n",
		"trailing document":      good + "---\n" + good,
		"wrong version":          "version: 2\nlisten:\n  websocket:\n    addr: \":8443\"\n",
		"missing version":        "listen:\n  websocket:\n    addr: \":8443\"\n",
		"unknown room field":     good + "rooms:\n  seats: 4\n",
		"admin missing ops":      good + "admin:\n  addr: 127.0.0.1:9091\n  audit: audit\n",
		"admin bad addr":         good + "admin:\n  addr: localhost\n  operators: ops.yaml\n  audit: audit\n",
		"admin unknown field":    good + "admin:\n  addr: 127.0.0.1:9091\n  operators: ops.yaml\n  audit: audit\n  bogus: true\n",
		"admin same addr as ws":  good + "admin:\n  addr: \":8443\"\n  operators: ops.yaml\n  audit: audit\n",
		"admin same addr as udp": "version: 1\nlisten:\n  udp:\n    addr: \":8444\"\nadmin:\n  addr: \":8444\"\n  operators: ops.yaml\n  audit: audit\n",
		"admin same as health":   good + "health:\n  addr: \":9090\"\nadmin:\n  addr: \":9090\"\n  operators: ops.yaml\n  audit: audit\n",
	} {
		if _, err := gameserver.ParseConfig([]byte(src)); err == nil {
			t.Errorf("%s: ParseConfig accepted\n%s", name, src)
		}
	}
}

func TestParseConfigAcceptsOriginsWithTLS(t *testing.T) {
	cfg, err := gameserver.ParseConfig([]byte("version: 1\nlisten:\n  websocket:\n    addr: \":8443\"\n    origins: [https://play.example.com]\ntls:\n  certFile: cert.pem\n  keyFile: key.pem\n"))
	if err != nil {
		t.Fatal(err)
	}
	if len(cfg.Listen.WebSocket.Origins) != 1 || cfg.TLS.CertFile != "cert.pem" {
		t.Fatalf("parsed %+v", cfg)
	}
}

func TestParseConfigAcceptsDefaultsWithoutOptionalSections(t *testing.T) {
	cfg, err := gameserver.ParseConfig([]byte("version: 1\nlisten:\n  ws:\n"))
	if err == nil {
		t.Fatalf("an unknown listen field was accepted: %+v", cfg)
	}
	cfg, err = gameserver.ParseConfig([]byte("version: 1\nlisten:\n  udp:\n    addr: \":0\"\nauth:\n  idleTimeout: 3s\nlimits:\n  policy: drop\n"))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Health.Addr != "" {
		t.Fatalf("health.addr = %q, want empty", cfg.Health.Addr)
	}
	if policy, ok := cfg.Limits.Policy.GuardPolicy(); !ok || policy != gameserver.LimitDrop {
		t.Fatalf("policy = %v (known %v), want drop", policy, ok)
	}
	if cfg.Auth.IdleTimeout != 3*time.Second {
		t.Fatalf("idleTimeout = %v, want 3s", cfg.Auth.IdleTimeout)
	}
}

func TestPolicyGuardPolicy(t *testing.T) {
	for policy, want := range map[gameserver.Policy]gameserver.LimitPolicy{
		"":                          gameserver.LimitThrottle,
		gameserver.PolicyThrottle:   gameserver.LimitThrottle,
		gameserver.PolicyDrop:       gameserver.LimitDrop,
		gameserver.PolicyDisconnect: gameserver.LimitDisconnect,
	} {
		if got, ok := policy.GuardPolicy(); !ok || got != want {
			t.Errorf("Policy(%q) = %v (known %v), want %v", policy, got, ok, want)
		}
	}
	if _, ok := gameserver.Policy("ignore").GuardPolicy(); ok {
		t.Error("the guard accepted an unknown policy")
	}
}

func TestValidateRefusesNilAndNonFinite(t *testing.T) {
	var nilConfig *gameserver.Config
	if err := nilConfig.Validate(); err == nil {
		t.Error("a nil config passed Validate")
	}
	cfg := gameserver.DefaultConfig()
	cfg.Limits.BurstPackets = math.Inf(1)
	err := cfg.Validate()
	if err == nil || !strings.Contains(err.Error(), "limits.burstPackets") {
		t.Fatalf("infinite burst = %v, want an error naming limits.burstPackets", err)
	}
}

func TestParseConfigAdminBlockRoundTrips(t *testing.T) {
	src := "version: 1\nlisten:\n  websocket:\n    addr: \":8443\"\nadmin:\n  addr: 127.0.0.1:9091\n  operators: operators.yaml\n  audit: audit\n  allowedOrigins:\n    - https://console.example.com\n"
	cfg, err := gameserver.ParseConfig([]byte(src))
	if err != nil {
		t.Fatalf("ParseConfig with admin block: %v", err)
	}
	if cfg.Admin == nil || cfg.Admin.Addr != "127.0.0.1:9091" || cfg.Admin.Operators != "operators.yaml" || cfg.Admin.Audit != "audit" {
		t.Fatalf("parsed admin = %+v", cfg.Admin)
	}
	out, err := cfg.Marshal()
	if err != nil {
		t.Fatalf("Marshal with admin block: %v", err)
	}
	back, err := gameserver.ParseConfig(out)
	if err != nil {
		t.Fatalf("re-parse marshaled admin config: %v\n%s", err, out)
	}
	again, err := back.Marshal()
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(out, again) {
		t.Fatalf("admin config round-trip drifted:\n%s\nvs\n%s", out, again)
	}
}

func TestParseConfigNewLimitsFieldsRoundTripAndValidate(t *testing.T) {
	src := "version: 1\nlisten:\n  websocket:\n    addr: \":8443\"\nlimits:\n  policy: disconnect\n  packetsPerSecond: 120\n  ownerUpdatesPerSecond: 30\n  burstOwnerUpdates: 60\n  maxViolationScore: 10\n  violationDecay: 0.5\n"
	cfg, err := gameserver.ParseConfig([]byte(src))
	if err != nil {
		t.Fatalf("ParseConfig: %v", err)
	}
	if cfg.Limits.OwnerUpdatesPerSecond != 30 || cfg.Limits.BurstOwnerUpdates != 60 || cfg.Limits.MaxViolationScore != 10 || cfg.Limits.ViolationDecay != 0.5 {
		t.Fatalf("parsed limits = %+v", cfg.Limits)
	}
	gl := cfg.Limits.GuardLimits()
	if gl.OwnerUpdatesPerSecond != 30 || gl.BurstOwnerUpdates != 60 || gl.MaxViolationScore != 10 || gl.ViolationDecay != 0.5 {
		t.Fatalf("GuardLimits() = %+v", gl)
	}
	out, err := cfg.Marshal()
	if err != nil {
		t.Fatalf("Marshal: %v", err)
	}
	back, err := gameserver.ParseConfig(out)
	if err != nil {
		t.Fatalf("re-parse: %v", err)
	}
	again, err := back.Marshal()
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(out, again) {
		t.Fatalf("limits round-trip drifted:\n%s\nvs\n%s", out, again)
	}

	good := "version: 1\nlisten:\n  websocket:\n    addr: \":8443\"\nlimits:\n"
	for name, bad := range map[string]string{
		"negative owner updates": good + "  ownerUpdatesPerSecond: -1\n",
		"nan burst owner":        good + "  burstOwnerUpdates: .nan\n",
		"negative max score":     good + "  maxViolationScore: -5\n",
		"inf decay":              good + "  violationDecay: .inf\n",
	} {
		if _, err := gameserver.ParseConfig([]byte(bad)); err == nil {
			t.Errorf("%s: ParseConfig accepted invalid config:\n%s", name, bad)
		}
	}
}
