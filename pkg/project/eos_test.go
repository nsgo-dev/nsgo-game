package project_test

import (
	"bytes"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/project"
)

func TestEOSRoundTripAndConfig(t *testing.T) {
	src := strings.Join([]string{
		"version: 2",
		"name: Star Quest",
		"id: com.example.starquest",
		"appVersion: 1.2.3",
		"window:",
		"  width: 1280",
		"  height: 720",
		"eos:",
		"  productId: prod-123",
		"  sandboxId: sand-456",
		"  deploymentId: dep-789",
		"  clientId: xyza7891client",
		"  encryptionKey: " + strings.Repeat("a1", 32),
		"  disableOverlay: true",
		"",
	}, "\n")

	f, err := project.Parse([]byte(src))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	out, err := project.Encode(f)
	if err != nil {
		t.Fatalf("Encode: %v", err)
	}
	if !bytes.Equal(out, []byte(src)) {
		t.Fatalf("round-trip mismatch:\ngot:\n%s\nwant:\n%s", out, src)
	}

	cfg, ok := f.EOSConfig()
	if !ok {
		t.Fatal("EOSConfig returned false")
	}
	if cfg.ProductID != "prod-123" || cfg.SandboxID != "sand-456" || cfg.DeploymentID != "dep-789" ||
		cfg.ClientID != "xyza7891client" || cfg.ProductName != "Star Quest" || cfg.ProductVersion != "1.2.3" ||
		!cfg.DisableOverlay {
		t.Fatalf("EOSConfig = %+v", cfg)
	}

	// Clone must not alias EOS.
	cp := f.Clone()
	cp.EOS.ProductID = "mutated"
	if f.EOS.ProductID != "prod-123" {
		t.Fatalf("Clone aliased EOS: %q", f.EOS.ProductID)
	}
}

func TestEOSValidationErrors(t *testing.T) {
	base := "version: 1\nname: Game\nid: com.example.game\nappVersion: 1.0.0\nwindow:\n  width: 800\n  height: 600\n"
	for name, tail := range map[string]string{
		"missing productId":    "eos:\n  sandboxId: s\n  deploymentId: d\n",
		"missing sandboxId":    "eos:\n  productId: p\n  deploymentId: d\n",
		"missing deploymentId": "eos:\n  productId: p\n  sandboxId: s\n",
		"space in productId":   "eos:\n  productId: p 1\n  sandboxId: s\n  deploymentId: d\n",
		"bad encryptionKey":    "eos:\n  productId: p\n  sandboxId: s\n  deploymentId: d\n  encryptionKey: nothex\n",
		"unknown field in eos": "eos:\n  productId: p\n  sandboxId: s\n  deploymentId: d\n  extra: 1\n",
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := project.Parse([]byte(base + tail)); err == nil {
				t.Fatalf("Parse accepted invalid case %q", name)
			}
		})
	}

	f, err := project.Parse([]byte(base))
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := f.EOSConfig(); ok {
		t.Fatal("EOSConfig returned true without eos section")
	}

	// Secret hygiene: invalid clientSecret error must never echo the secret value.
	secretVal := "super secret token 98765"
	_, err = project.Parse([]byte(base + "eos:\n  productId: p\n  sandboxId: s\n  deploymentId: d\n  clientSecret: " + secretVal + "\n"))
	if err == nil {
		t.Fatal("Parse accepted clientSecret with spaces")
	}
	if strings.Contains(err.Error(), "super") || strings.Contains(err.Error(), "98765") {
		t.Fatalf("clientSecret validation error leaked secret: %v", err)
	}
}
