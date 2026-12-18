package economy_test

import (
	"bytes"
	"crypto/ed25519"
	"encoding/base64"
	"os"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/online/accounts/authtoken"
	"github.com/nsgo-dev/nsgo-game/pkg/online/economy"
)

func TestConfigRoundTripAndServerKeys(t *testing.T) {
	data, err := os.ReadFile("testdata/economy.yaml")
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := economy.ParseConfig(data)
	if err != nil {
		t.Fatalf("ParseConfig: %v", err)
	}
	out, err := cfg.Marshal()
	if err != nil {
		t.Fatalf("Marshal: %v", err)
	}
	if !bytes.Equal(out, data) {
		t.Fatalf("Marshal changed testdata:\n%s", out)
	}

	priv, err := authtoken.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	pub := priv.Public().(ed25519.PublicKey)
	cfg.ServerKeys = []authtoken.PublicKey{{
		ID:  authtoken.KeyID(pub),
		Key: base64.StdEncoding.EncodeToString(pub),
	}}
	out2, err := cfg.Marshal()
	if err != nil {
		t.Fatalf("Marshal with ServerKeys: %v", err)
	}
	cfg2, err := economy.ParseConfig(out2)
	if err != nil {
		t.Fatalf("ParseConfig with ServerKeys: %v", err)
	}
	if len(cfg2.ServerKeys) != 1 || cfg2.ServerKeys[0].ID != authtoken.KeyID(pub) {
		t.Fatalf("ServerKeys = %+v", cfg2.ServerKeys)
	}
}

func TestConfigRefusals(t *testing.T) {
	cases := []struct {
		name string
		doc  string
	}{
		{"empty", ""},
		{"wrong version", "version: 2\ncurrencies:\n  - id: coins\n"},
		{"unknown field", "version: 1\ncurrencies:\n  - id: coins\nfoo: bar\n"},
		{"trailing doc", "version: 1\ncurrencies:\n  - id: coins\n---\nversion: 1\n"},
		{"reserved accounts audience", "version: 1\naudience: accounts\ncurrencies:\n  - id: coins\n"},
		{"reserved admin audience", "version: 1\naudience: admin\ncurrencies:\n  - id: coins\n"},
		{"reserved server audience", "version: 1\nserverAudience: admin\ncurrencies:\n  - id: coins\n"},
		{"equal player and server audience", "version: 1\naudience: shared\nserverAudience: shared\ncurrencies:\n  - id: coins\n"},
		{"duplicate currency", "version: 1\ncurrencies:\n  - id: coins\n  - id: coins\n"},
		{"duplicate item", "version: 1\ncurrencies:\n  - id: coins\nitems:\n  - id: pot\n  - id: pot\n"},
		{"exchange without spend", "version: 1\ncurrencies:\n  - id: coins\nexchanges:\n  - id: free\n    grantCurrencies:\n      - id: coins\n        amount: 10\n"},
		{"exchange unknown currency", "version: 1\ncurrencies:\n  - id: coins\nexchanges:\n  - id: bad\n    spendCurrencies:\n      - id: gems\n        amount: 1\n    grantCurrencies:\n      - id: coins\n        amount: 10\n"},
		{"product empty", "version: 1\ncurrencies:\n  - id: coins\nproducts:\n  - id: com.example.empty\n"},
		{"product unknown item", "version: 1\ncurrencies:\n  - id: coins\nproducts:\n  - id: com.example.bad\n    items:\n      - id: sword\n        amount: 1\n"},
		{"bad server key", "version: 1\ncurrencies:\n  - id: coins\nserverKeys:\n  - id: deadbeef\n    key: not-valid-base64!!!\n"},
		{"bad metrics addr", "version: 1\ncurrencies:\n  - id: coins\nmetrics: not-an-addr\n"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := economy.ParseConfig([]byte(tc.doc)); err == nil {
				t.Fatalf("expected ParseConfig to refuse %s", tc.name)
			}
		})
	}
}
