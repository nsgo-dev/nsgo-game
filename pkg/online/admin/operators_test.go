package admin_test

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"github.com/nsgo-dev/nsgo-game/pkg/online/admin"
)

const hash = "$argon2id$v=19$m=19456,t=2,p=1$c2FsdHNhbHRzYWx0c2FsdA$aGFzaGhhc2hoYXNoaGFzaGhhc2hoYXNoaGFzaGhhc2g"

func TestOperatorsRoundTripByteForByte(t *testing.T) {
	data, err := os.ReadFile("testdata/operators.yaml")
	if err != nil {
		t.Fatal(err)
	}
	f, err := admin.ParseOperators(data)
	if err != nil {
		t.Fatal(err)
	}
	out, err := f.Marshal()
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(out, data) {
		t.Errorf("round trip changed the file:\n%s", out)
	}
	perms, ok := f.Permissions("support-lead")
	if !ok || strings.Join(perms, ",") != "*.read,accounts.*,cloudsave.restore" {
		t.Errorf("support-lead = %v, %v", perms, ok)
	}
	if op, ok := f.Operator("ci"); !ok || op.Password != "" || op.Role != admin.RoleViewer {
		t.Errorf("ci = %+v, %v", op, ok)
	}
}

func TestOperatorsRefusalsAreLocated(t *testing.T) {
	for _, c := range []struct {
		name, doc, field string
		line             int
	}{
		{"wrong version", "version: 2\noperators: []\n", "version", 1},
		{"no version", "operators: []\n", "version", 0},
		{"unknown field", "version: 1\noperators:\n  - id: ada\n    role: owner\n    pasword: x\n", "", 5},
		{"unknown top-level field", "version: 1\noperators: []\nadmins: []\n", "", 3},
		{"bad id", "version: 1\noperators:\n  - id: Ada\n    role: owner\n", "operators[0].id", 3},
		{"duplicate id", "version: 1\noperators:\n  - id: ada\n    role: owner\n  - id: ada\n    role: viewer\n", "operators[1].id", 5},
		{"unknown role", "version: 1\noperators:\n  - id: ada\n    role: root\n", "operators[0].role", 4},
		{"plaintext password", "version: 1\noperators:\n  - id: ada\n    role: owner\n    password: hunter2hunter2\n", "operators[0].password", 5},
		{"bad totp", "version: 1\noperators:\n  - id: ada\n    role: owner\n    password: " + hash + "\n    totp: optional\n", "operators[0].totp", 6},
		{"bad tokensNotBefore", "version: 1\noperators:\n  - id: ci\n    role: viewer\n    tokensNotBefore: 2026-11-30T12:00:00+09:00\n", "operators[0].tokensNotBefore", 5},
		{"totp without password", "version: 1\noperators:\n  - id: ci\n    role: viewer\n    totp: required\n", "operators[0].totp", 5},
		{"redefined role", "version: 1\noperators: []\nroles:\n  owner:\n    - '*'\n", "roles.owner", 4},
		{"bad pattern", "version: 1\noperators: []\nroles:\n  lead:\n    - accounts\n", "roles.lead[0]", 5},
		{"empty role", "version: 1\noperators: []\nroles:\n  lead: []\n", "roles.lead", 4},
		{"trailing document", "version: 1\noperators: []\n---\nversion: 1\n", "", 0},
	} {
		t.Run(c.name, func(t *testing.T) {
			_, err := admin.ParseOperators([]byte(c.doc))
			if err == nil {
				t.Fatal("accepted")
			}
			e, ok := loaderr.As(err)
			if !ok {
				t.Fatalf("%v is not a *loaderr.Error", err)
			}
			if c.field != "" && e.Field != c.field {
				t.Errorf("field %q, want %q (%v)", e.Field, c.field, err)
			}
			if c.line != 0 && e.Line != c.line {
				t.Errorf("line %d, want %d (%v)", e.Line, c.line, err)
			}
		})
	}
}

func TestTOTPSecretsRefusals(t *testing.T) {
	for _, doc := range []string{
		"version: 1\nsecrets:\n  - operator: ada\n    secret: gezdgnbvgy3tqojqgezdgnbvgy3tqojq\n",
		"version: 1\nsecrets:\n  - operator: ada\n    secret: GEZDGNBV\n",
		"version: 1\nsecrets:\n  - operator: bob\n    secret: GEZDGNBVGY3TQOJQGEZDGNBVGY3TQOJQ\n  - operator: ada\n    secret: GEZDGNBVGY3TQOJQGEZDGNBVGY3TQOJQ\n",
		"version: 2\nsecrets: []\n",
		"version: 1\nsecrets: []\nkey: x\n",
	} {
		if _, err := admin.ParseTOTPSecrets([]byte(doc)); err == nil {
			t.Errorf("accepted:\n%s", doc)
		}
	}
}

func TestTOTPPath(t *testing.T) {
	for in, want := range map[string]string{
		"operators.yaml":        "operators.totp.yaml",
		"conf/ops.yml":          "conf/ops.totp.yaml",
		"operators":             "operators.totp.yaml",
		"/etc/game/admins.yaml": "/etc/game/admins.totp.yaml",
	} {
		if got := admin.TOTPPath(in); got != want {
			t.Errorf("TOTPPath(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestLoadOperatorsChecksTheSecretsMatch(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "operators.yaml")
	write := func(name, data string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), []byte(data), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("operators.yaml", "version: 1\noperators:\n  - id: ada\n    role: owner\n    password: "+hash+"\n    totp: required\n")
	if _, _, err := admin.LoadOperators(path); err == nil || !strings.Contains(err.Error(), "operators.totp.yaml has no secret") {
		t.Errorf("missing secret: %v", err)
	}
	write("operators.totp.yaml", "version: 1\nsecrets:\n  - operator: ada\n    secret: GEZDGNBVGY3TQOJQGEZDGNBVGY3TQOJQ\n  - operator: bob\n    secret: GEZDGNBVGY3TQOJQGEZDGNBVGY3TQOJQ\n")
	if _, _, err := admin.LoadOperators(path); err == nil || !strings.Contains(err.Error(), `"bob"`) {
		t.Errorf("stray secret: %v", err)
	}
	write("operators.totp.yaml", "version: 1\nsecrets:\n  - operator: ada\n    secret: GEZDGNBVGY3TQOJQGEZDGNBVGY3TQOJQ\n")
	ops, secrets, err := admin.LoadOperators(path)
	if err != nil {
		t.Fatal(err)
	}
	if key, ok := secrets.Secret("ada"); !ok || string(key) != "12345678901234567890" || len(ops.Operators) != 1 {
		t.Errorf("secret %q, %v", key, ok)
	}
	write("operators.yaml", "version: 1\noperators:\n  - id: ada\n    role: nobody\n")
	_, _, err = admin.LoadOperators(path)
	if e, ok := loaderr.As(err); !ok || e.File != path || e.Line != 4 {
		t.Errorf("bad role: %v", err)
	}
}

func TestConfigValidate(t *testing.T) {
	ok := admin.Config{Addr: "127.0.0.1:9090", Operators: "operators.yaml", Audit: "audit"}
	if err := ok.Validate("admin"); err != nil {
		t.Fatal(err)
	}
	for field, c := range map[string]admin.Config{
		"admin.addr":           {Operators: "o", Audit: "a"},
		"admin.operators":      {Addr: ":1", Audit: "a"},
		"admin.audit":          {Addr: ":1", Operators: "o"},
		"admin.allowedOrigins": {Addr: ":1", Operators: "o", Audit: "a", AllowedOrigins: []string{"https://x.example/path"}},
		"admin.sessionTTL":     {Addr: ":1", Operators: "o", Audit: "a", SessionTTL: admin.Duration(48 * 3600e9)},
		"admin.idleTimeout":    {Addr: ":1", Operators: "o", Audit: "a", SessionTTL: admin.Duration(3600e9), IdleTimeout: admin.Duration(2 * 3600e9)},
	} {
		err := c.Validate("admin")
		if e, ok := loaderr.As(err); !ok || e.Field != field {
			t.Errorf("%s: %v", field, err)
		}
	}
	var none *admin.Config
	if err := none.Validate("admin"); err != nil {
		t.Errorf("nil block: %v", err)
	}
}
