package project_test

import (
	"bytes"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/project"
)

func TestPortalRoundTripAndDefaults(t *testing.T) {
	input := `version: 2
name: Portal Demo
id: com.example.portaldemo
appVersion: 0.1.0
window:
  width: 960
  height: 540
portal:
  provider: poki
  scriptURL: https://game-cdn.poki.com/scripts/v2/poki-sdk.js
`
	f, err := project.Parse([]byte(input))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if f.Portal == nil || f.Portal.Provider != project.PortalProviderPoki || f.Portal.ScriptURL != "https://game-cdn.poki.com/scripts/v2/poki-sdk.js" {
		t.Fatalf("Portal = %+v", f.Portal)
	}
	if got := f.Portal.EffectiveProvider(); got != project.PortalProviderPoki {
		t.Fatalf("EffectiveProvider = %q, want %q", got, project.PortalProviderPoki)
	}
	out, err := project.Encode(f)
	if err != nil {
		t.Fatalf("Encode: %v", err)
	}
	if !bytes.Equal(out, []byte(input)) {
		t.Fatalf("Encode mismatch:\ngot:\n%s\nwant:\n%s", out, input)
	}
	clone := f.Clone()
	clone.Portal.Provider = project.PortalProviderCrazyGames
	if f.Portal.Provider != project.PortalProviderPoki {
		t.Fatal("Clone mutated original Portal")
	}

	var nilPortal *project.Portal
	if got := nilPortal.EffectiveProvider(); got != project.PortalProviderNone {
		t.Fatalf("nil EffectiveProvider = %q, want none", got)
	}
	emptyPortal := &project.Portal{}
	if got := emptyPortal.EffectiveProvider(); got != project.PortalProviderAuto {
		t.Fatalf("empty EffectiveProvider = %q, want auto", got)
	}
}

func TestPortalValidation(t *testing.T) {
	base := "version: 2\nname: Demo\nid: com.example.demo\nappVersion: 1.0.0\nwindow:\n  width: 800\n  height: 600\n"
	validCases := []string{
		base + "portal:\n  provider: auto\n",
		base + "portal:\n  provider: none\n",
		base + "portal:\n  provider: poki\n",
		base + "portal:\n  provider: crazygames\n  scriptURL: sdk/crazygames-local.js\n",
		base + "portal:\n  provider: poki\n  scriptURL: http://localhost:8080/poki-sdk.js\n",
		base + "portal:\n  provider: poki\n  scriptURL: http://127.0.0.1:8080/poki-sdk.js\n",
		base + "portal:\n  provider: poki\n  scriptURL: http://[::1]:8080/poki-sdk.js\n",
	}
	for i, tc := range validCases {
		if _, err := project.Parse([]byte(tc)); err != nil {
			t.Errorf("valid case %d failed: %v", i, err)
		}
	}

	invalidCases := []struct {
		name string
		yaml string
	}{
		{"unknown provider", base + "portal:\n  provider: itch\n"},
		{"unknown field", base + "portal:\n  provider: poki\n  extra: true\n"},
		{"scriptURL with none", base + "portal:\n  provider: none\n  scriptURL: https://example.com/sdk.js\n"},
		{"javascript scheme", base + "portal:\n  provider: poki\n  scriptURL: javascript:alert(1)\n"},
		{"data scheme", base + "portal:\n  provider: poki\n  scriptURL: data:text/javascript,alert(1)\n"},
		{"remote http scheme", base + "portal:\n  provider: poki\n  scriptURL: http://evil.example/sdk.js\n"},
		{"protocol relative", base + "portal:\n  provider: poki\n  scriptURL: //evil.example/sdk.js\n"},
		{"missing host", base + "portal:\n  provider: poki\n  scriptURL: https:///sdk.js\n"},
		{"port without host", base + "portal:\n  provider: poki\n  scriptURL: https://:8080/sdk.js\n"},
		{"query without host", base + "portal:\n  provider: poki\n  scriptURL: https://?x=1\n"},
		{"userinfo", base + "portal:\n  provider: poki\n  scriptURL: https://user:pass@example.com/sdk.js\n"},
		{"whitespace", base + "portal:\n  provider: poki\n  scriptURL: https://example.com/sdk .js\n"},
		{"backslash", base + "portal:\n  provider: poki\n  scriptURL: sdk\\poki.js\n"},
	}
	for _, tc := range invalidCases {
		if _, err := project.Parse([]byte(tc.yaml)); err == nil {
			t.Errorf("invalid case %q unexpectedly succeeded", tc.name)
		}
	}
}
