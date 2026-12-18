package wire_test

import (
	"bytes"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/online/netplay/wire"
)

func TestModuleSchemaParseEncodeAndCodegen(t *testing.T) {
	const src = `version: 1
module: {name: chat, base: 3000}
messages:
  - {id: 3001, name: Say, fields: [{name: text, type: string}]}
  - {name: Meta, fields: [{name: seq, type: u32}]}
retired: [3002]
`
	s, err := wire.Parse([]byte(src))
	if err != nil {
		t.Fatalf("Parse failed: %v", err)
	}
	if s.Module == nil || s.Module.Name != "chat" || s.Module.Base != 3000 || s.Module.Span() != wire.DefaultModuleRange {
		t.Fatalf("Module = %+v, want {chat 3000} span 1000", s.Module)
	}
	if len(s.Retired) != 1 || s.Retired[0] != 3002 {
		t.Fatalf("Retired = %v, want [3002]", s.Retired)
	}

	// Deterministic lossless round-trip.
	enc1, err := wire.Encode(s)
	if err != nil {
		t.Fatalf("Encode: %v", err)
	}
	s2, err := wire.Parse(enc1)
	if err != nil {
		t.Fatalf("re-Parse: %v", err)
	}
	enc2, err := wire.Encode(s2)
	if err != nil {
		t.Fatalf("re-Encode: %v", err)
	}
	if !bytes.Equal(enc1, enc2) {
		t.Fatalf("round-trip YAML mismatch:\n--- 1 ---\n%s\n--- 2 ---\n%s", enc1, enc2)
	}

	// Go codegen defaults package to module.name, emits SayID and AppendWire/DecodeWire, and omits MetaID.
	goSrc, err := wire.GenerateGo(s, wire.GenerateOptions{SourceName: "chat.wire.yaml"})
	if err != nil {
		t.Fatalf("GenerateGo: %v", err)
	}
	goText := string(goSrc)
	for _, want := range []string{
		"package chat",
		"const SayID = 3001",
		"func (m *Say) AppendWire(dst []byte) []byte { return AppendSay(dst, m) }",
		"func (m *Say) DecodeWire(src []byte) (int, error) { return DecodeSay(src, m) }",
	} {
		if !strings.Contains(goText, want) {
			t.Errorf("GenerateGo missing %q:\n%s", want, goText)
		}
	}
	if strings.Contains(goText, "MetaID") {
		t.Errorf("GenerateGo unexpectedly emitted MetaID for helper message without id")
	}

	// TypeScript codegen emits SayID.
	tsSrc, err := wire.GenerateTS(s, wire.TSGenerateOptions{SourceName: "chat.wire.yaml"})
	if err != nil {
		t.Fatalf("GenerateTS: %v", err)
	}
	if !strings.Contains(string(tsSrc), "export const SayID = 3001;") {
		t.Errorf("GenerateTS missing SayID:\n%s", tsSrc)
	}
}

func TestModuleSchemaValidationErrors(t *testing.T) {
	cases := []struct {
		name    string
		yaml    string
		wantSub string
	}{
		{
			name: "reserved module base",
			yaml: `version: 1
module: {name: chat, base: 15}
messages:
  - {id: 16, name: Say, fields: [{name: x, type: u8}]}
`,
			wantSub: "reserved",
		},
		{
			name: "reserved message id",
			yaml: `version: 1
module: {name: chat, base: 3000}
messages:
  - {id: 5, name: Say, fields: [{name: x, type: u8}]}
`,
			wantSub: "reserved",
		},
		{
			name: "id below base",
			yaml: `version: 1
module: {name: chat, base: 3000}
messages:
  - {id: 2999, name: Say, fields: [{name: x, type: u8}]}
`,
			wantSub: "outside module",
		},
		{
			name: "id at upper bound",
			yaml: `version: 1
module: {name: chat, base: 3000}
messages:
  - {id: 4000, name: Say, fields: [{name: x, type: u8}]}
`,
			wantSub: "outside module",
		},
		{
			name: "id outside custom range",
			yaml: `version: 1
module: {name: chat, base: 3000, range: 50}
messages:
  - {id: 3050, name: Say, fields: [{name: x, type: u8}]}
`,
			wantSub: "outside module",
		},
		{
			name: "duplicate id in file",
			yaml: `version: 1
module: {name: chat, base: 3000}
messages:
  - {id: 3001, name: Say, fields: [{name: x, type: u8}]}
  - {id: 3001, name: Whisper, fields: [{name: x, type: u8}]}
`,
			wantSub: "duplicate message ID 3001",
		},
		{
			name: "reuse of retired id",
			yaml: `version: 1
module: {name: chat, base: 3000}
messages:
  - {id: 3002, name: Say, fields: [{name: x, type: u8}]}
retired: [3002]
`,
			wantSub: "reuses retired ID 3002",
		},
		{
			name: "retired id outside module range",
			yaml: `version: 1
module: {name: chat, base: 3000}
messages:
  - {id: 3001, name: Say, fields: [{name: x, type: u8}]}
retired: [5000]
`,
			wantSub: "outside module",
		},
		{
			name: "duplicate retired id",
			yaml: `version: 1
module: {name: chat, base: 3000}
messages:
  - {id: 3001, name: Say, fields: [{name: x, type: u8}]}
retired: [3002, 3002]
`,
			wantSub: "duplicate retired ID 3002",
		},
		{
			name: "message id without module",
			yaml: `version: 1
package: chat
messages:
  - {id: 3001, name: Say, fields: [{name: x, type: u8}]}
`,
			wantSub: "without a module declaration",
		},
		{
			name: "retired without module",
			yaml: `version: 1
package: chat
messages:
  - {name: Say, fields: [{name: x, type: u8}]}
retired: [3002]
`,
			wantSub: "require a module declaration",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := wire.Parse([]byte(tc.yaml))
			if err == nil {
				t.Fatalf("Parse accepted invalid schema:\n%s", tc.yaml)
			}
			if !strings.Contains(err.Error(), tc.wantSub) {
				t.Fatalf("Parse error = %q, want substring %q", err.Error(), tc.wantSub)
			}
		})
	}
}

func TestValidateAllCrossSchemaModuleRules(t *testing.T) {
	mustParse := func(src string) *wire.Schema {
		t.Helper()
		s, err := wire.Parse([]byte(src))
		if err != nil {
			t.Fatalf("Parse: %v", err)
		}
		return s
	}

	t.Run("overlapping modules rejected", func(t *testing.T) {
		a := mustParse("version: 1\nmodule: {name: chat, base: 3000}\nmessages: [{id: 3001, name: Say}]\n")
		b := mustParse("version: 1\nmodule: {name: lobby, base: 3500}\nmessages: [{id: 3501, name: Join}]\n")
		err := wire.ValidateAll([]*wire.Schema{a, b})
		if err == nil || !strings.Contains(err.Error(), "overlaps module") {
			t.Fatalf("ValidateAll = %v, want overlap error", err)
		}
	})

	t.Run("duplicate id across same-module files rejected", func(t *testing.T) {
		a := mustParse("version: 1\nmodule: {name: chat, base: 3000}\nmessages: [{id: 3001, name: Say}]\n")
		b := mustParse("version: 1\nmodule: {name: chat, base: 3000}\nmessages: [{id: 3001, name: Whisper}]\n")
		err := wire.ValidateAll([]*wire.Schema{a, b})
		if err == nil || !strings.Contains(err.Error(), "duplicate message ID 3001") {
			t.Fatalf("ValidateAll = %v, want duplicate ID error", err)
		}
	})

	t.Run("reuse retired id across same-module files rejected", func(t *testing.T) {
		a := mustParse("version: 1\nmodule: {name: chat, base: 3000}\nmessages: [{id: 3001, name: Say}]\nretired: [3002]\n")
		b := mustParse("version: 1\nmodule: {name: chat, base: 3000}\nmessages: [{id: 3002, name: Whisper}]\n")
		err := wire.ValidateAll([]*wire.Schema{a, b})
		if err == nil || !strings.Contains(err.Error(), "reuses retired message ID 3002") {
			t.Fatalf("ValidateAll = %v, want retired ID reuse error", err)
		}
	})

	t.Run("disjoint modules pass", func(t *testing.T) {
		a := mustParse("version: 1\nmodule: {name: chat, base: 3000}\nmessages: [{id: 3001, name: Say}]\nretired: [3002]\n")
		b := mustParse("version: 1\nmodule: {name: shop, base: 4000}\nmessages: [{id: 4001, name: Buy}]\nretired: [4002]\n")
		if err := wire.ValidateAll([]*wire.Schema{a, b}); err != nil {
			t.Fatalf("ValidateAll failed for valid disjoint modules: %v", err)
		}
	})
}
