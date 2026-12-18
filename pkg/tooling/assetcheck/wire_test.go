package assetcheck_test

import (
	"strings"
	"testing"
	"testing/fstest"

	"github.com/nsgo-dev/nsgo-game/pkg/tooling/assetcheck"
)

func TestCheckWireSchemasValid(t *testing.T) {
	fsys := fstest.MapFS{
		"net/chat.wire.yaml": &fstest.MapFile{Data: []byte(`version: 1
module: {name: chat, base: 3000}
messages:
  - {id: 3001, name: Say, fields: [{name: text, type: string}]}
retired: [3002]
`)},
		"net/shop.wire.yaml": &fstest.MapFile{Data: []byte(`version: 1
module: {name: shop, base: 4000}
messages:
  - {id: 4001, name: Buy, fields: [{name: item, type: uvarint}]}
retired: [4002]
`)},
	}

	report, err := assetcheck.Check(fsys)
	if err != nil {
		t.Fatalf("Check: %v", err)
	}
	if !report.OK() {
		t.Fatalf("unexpected problems: %v", report.Problems)
	}
	if report.WireSchemas != 2 {
		t.Fatalf("WireSchemas = %d, want 2", report.WireSchemas)
	}
	if !strings.Contains(report.Summary(), "2 wire schemas") {
		t.Fatalf("Summary() = %q, want mention of 2 wire schemas", report.Summary())
	}
}

func TestCheckWireSchemasRefusesBadIDs(t *testing.T) {
	cases := []struct {
		name    string
		files   map[string]string
		wantSub string
	}{
		{
			name: "duplicate id within file",
			files: map[string]string{
				"chat.wire.yaml": `version: 1
module: {name: chat, base: 3000}
messages:
  - {id: 3001, name: Say, fields: [{name: text, type: string}]}
  - {id: 3001, name: Whisper, fields: [{name: text, type: string}]}
`,
			},
			wantSub: "duplicate message ID 3001",
		},
		{
			name: "duplicate id across files",
			files: map[string]string{
				"chat_a.wire.yaml": `version: 1
module: {name: chat, base: 3000}
messages:
  - {id: 3001, name: Say, fields: [{name: text, type: string}]}
`,
				"chat_b.wire.yaml": `version: 1
module: {name: chat, base: 3000}
messages:
  - {id: 3001, name: Whisper, fields: [{name: text, type: string}]}
`,
			},
			wantSub: "duplicate message ID 3001",
		},
		{
			name: "id out of module range",
			files: map[string]string{
				"chat.wire.yaml": `version: 1
module: {name: chat, base: 3000}
messages:
  - {id: 4001, name: Say, fields: [{name: text, type: string}]}
`,
			},
			wantSub: "outside module",
		},
		{
			name: "id in reserved range",
			files: map[string]string{
				"chat.wire.yaml": `version: 1
module: {name: chat, base: 3000}
messages:
  - {id: 3, name: Say, fields: [{name: text, type: string}]}
`,
			},
			wantSub: "reserved ID 3",
		},
		{
			name: "retired id reused within file",
			files: map[string]string{
				"chat.wire.yaml": `version: 1
module: {name: chat, base: 3000}
messages:
  - {id: 3002, name: Say, fields: [{name: text, type: string}]}
retired: [3002]
`,
			},
			wantSub: "reuses retired ID 3002",
		},
		{
			name: "retired id reused across files",
			files: map[string]string{
				"chat_a.wire.yaml": `version: 1
module: {name: chat, base: 3000}
messages:
  - {id: 3001, name: Say, fields: [{name: text, type: string}]}
retired: [3002]
`,
				"chat_b.wire.yaml": `version: 1
module: {name: chat, base: 3000}
messages:
  - {id: 3002, name: Whisper, fields: [{name: text, type: string}]}
`,
			},
			wantSub: "reuses retired message ID 3002",
		},
		{
			name: "overlapping module ranges across files",
			files: map[string]string{
				"chat.wire.yaml": `version: 1
module: {name: chat, base: 3000}
messages:
  - {id: 3001, name: Say}
`,
				"lobby.wire.yaml": `version: 1
module: {name: lobby, base: 3500}
messages:
  - {id: 3501, name: Join}
`,
			},
			wantSub: "overlaps module",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fsys := fstest.MapFS{}
			for k, v := range tc.files {
				fsys[k] = &fstest.MapFile{Data: []byte(v)}
			}
			report, err := assetcheck.Check(fsys)
			if err != nil {
				t.Fatalf("Check: %v", err)
			}
			if report.OK() {
				t.Fatalf("expected problems for %s, got none", tc.name)
			}
			found := false
			for _, p := range report.Problems {
				if strings.Contains(p.Message, tc.wantSub) {
					found = true
					break
				}
			}
			if !found {
				t.Fatalf("problems = %v, want substring %q", report.Problems, tc.wantSub)
			}
		})
	}
}
