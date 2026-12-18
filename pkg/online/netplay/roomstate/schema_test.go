package roomstate_test

import (
	"bytes"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"github.com/nsgo-dev/nsgo-game/pkg/online/netplay/roomstate"
)

func TestSchemaParseValidationAndLineErrors(t *testing.T) {
	cases := map[string]struct {
		yaml     string
		wantSub  string
		wantLine int
	}{
		"empty": {
			yaml:    "   \n",
			wantSub: "empty",
		},
		"unknown top field": {
			yaml:    "version: 1\npackage: demo\nroot: Root\nunknownKey: true\nstructs:\n  - name: Root\n    fields:\n      - name: x\n        type: u32\n",
			wantSub: "unknownKey",
		},
		"duplicate key": {
			yaml:     "version: 1\npackage: demo\nroot: Root\nroot: Root\nstructs:\n  - name: Root\n    fields:\n      - name: x\n        type: u32\n",
			wantSub:  "duplicate key",
			wantLine: 4,
		},
		"trailing doc": {
			yaml:    "version: 1\npackage: demo\nroot: Root\nstructs:\n  - name: Root\n    fields:\n      - name: x\n        type: u32\n---\nversion: 1\n",
			wantSub: "trailing YAML document",
		},
		"bad version": {
			yaml:     "version: 2\npackage: demo\nroot: Root\nstructs:\n  - name: Root\n    fields:\n      - name: x\n        type: u32\n",
			wantSub:  "version",
			wantLine: 1,
		},
		"invalid view": {
			yaml:     "version: 1\npackage: demo\nroot: Root\nstructs:\n  - name: Root\n    fields:\n      - name: x\n        type: u32\n        view: friends\n",
			wantSub:  `invalid view "friends"`,
			wantLine: 9,
		},
		"unknown type": {
			yaml:     "version: 1\npackage: demo\nroot: Root\nstructs:\n  - name: Root\n    fields:\n      - name: x\n        type: Mystery\n",
			wantSub:  `unknown type "Mystery"`,
			wantLine: 8,
		},
		"list missing of": {
			yaml:    "version: 1\npackage: demo\nroot: Root\nstructs:\n  - name: Root\n    fields:\n      - name: xs\n        type: list\n",
			wantSub: "requires of",
		},
		"nested collection": {
			yaml:    "version: 1\npackage: demo\nroot: Root\nstructs:\n  - name: Root\n    fields:\n      - name: xs\n        type: list\n        of: list\n",
			wantSub: "cannot directly contain",
		},
		"ownerFromKey on list": {
			yaml:    "version: 1\npackage: demo\nroot: Root\nstructs:\n  - name: Root\n    fields:\n      - name: xs\n        type: list\n        of: string\n        ownerFromKey: true\n",
			wantSub: "ownerFromKey",
		},
		"both ownerFromKey and teamFromKey": {
			yaml:    "version: 1\npackage: demo\nroot: Root\nstructs:\n  - name: Root\n    fields:\n      - name: xs\n        type: map\n        of: string\n        ownerFromKey: true\n        teamFromKey: true\n",
			wantSub: "both ownerFromKey and teamFromKey",
		},
		"ownerField non-string": {
			yaml:    "version: 1\npackage: demo\nroot: Root\nstructs:\n  - name: Root\n    ownerField: id\n    fields:\n      - name: id\n        type: u32\n",
			wantSub: "want string",
		},
		"teamField missing": {
			yaml:    "version: 1\npackage: demo\nroot: Root\nstructs:\n  - name: Root\n    teamField: missing\n    fields:\n      - name: name\n        type: string\n",
			wantSub: `teamField "missing"`,
		},
		"direct struct cycle": {
			yaml:    "version: 1\npackage: demo\nroot: Node\nstructs:\n  - name: Node\n    fields:\n      - name: next\n        type: Node\n",
			wantSub: "struct reference cycle: Node -> Node",
		},
		"indirect struct cycle through map": {
			yaml:    "version: 1\npackage: demo\nroot: A\nstructs:\n  - name: A\n    fields:\n      - name: b\n        type: map\n        of: B\n  - name: B\n    fields:\n      - name: a\n        type: list\n        of: A\n",
			wantSub: "struct reference cycle: A -> B -> A",
		},
		"unknown root": {
			yaml:    "version: 1\npackage: demo\nroot: Missing\nstructs:\n  - name: Root\n    fields:\n      - name: x\n        type: u32\n",
			wantSub: `unknown root struct "Missing"`,
		},
		"blank package": {
			yaml:    "version: 1\npackage: _\nroot: Root\nstructs:\n  - name: Root\n    fields:\n      - name: x\n        type: u32\n",
			wantSub: `invalid package name "_"`,
		},
		"blank field name": {
			yaml:    "version: 1\npackage: demo\nroot: Root\nstructs:\n  - name: Root\n    fields:\n      - name: _\n        type: u32\n",
			wantSub: `invalid field name "_"`,
		},
		"underscore digit field name": {
			yaml:    "version: 1\npackage: demo\nroot: Root\nstructs:\n  - name: Root\n    fields:\n      - name: _1\n        type: u32\n",
			wantSub: `invalid field name "_1"`,
		},
		"blank enum value name": {
			yaml:    "version: 1\npackage: demo\nroot: Root\nenums:\n  - name: Phase\n    type: u8\n    values:\n      - name: _\n        value: 0\nstructs:\n  - name: Root\n    fields:\n      - name: p\n        type: Phase\n",
			wantSub: `invalid enum value name "_"`,
		},
		"method collision foo vs set_foo": {
			yaml:    "version: 1\npackage: demo\nroot: Root\nstructs:\n  - name: Root\n    fields:\n      - name: foo\n        type: u32\n      - name: set_foo\n        type: u32\n",
			wantSub: "collides with",
		},
		"method collision foo vs on_foo_change": {
			yaml:    "version: 1\npackage: demo\nroot: Root\nstructs:\n  - name: Root\n    fields:\n      - name: foo\n        type: u32\n      - name: on_foo_change\n        type: u32\n",
			wantSub: "collides with",
		},
		"top-level collision struct Foo vs FooField": {
			yaml:    "version: 1\npackage: demo\nroot: Foo\nstructs:\n  - name: Foo\n    fields:\n      - name: x\n        type: u32\n  - name: FooField\n    fields:\n      - name: y\n        type: u32\n",
			wantSub: `generated Go identifier "FooField"`,
		},
		"top-level collision enum constants A.BC vs AB.C": {
			yaml:    "version: 1\npackage: demo\nroot: Root\nenums:\n  - name: A\n    type: u8\n    values:\n      - name: b_c\n        value: 0\n  - name: AB\n    type: u8\n    values:\n      - name: c\n        value: 0\nstructs:\n  - name: Root\n    fields:\n      - name: x\n        type: A\n",
			wantSub: `generated Go identifier "ABC"`,
		},
		"top-level collision list wrapper": {
			yaml:    "version: 1\npackage: demo\nroot: Root\nstructs:\n  - name: Root\n    fields:\n      - name: hand\n        type: list\n        of: string\n  - name: RootHandList\n    fields:\n      - name: x\n        type: u32\n",
			wantSub: `generated Go identifier "RootHandList"`,
		},
	}

	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			_, err := roomstate.Parse([]byte(tc.yaml))
			if err == nil {
				t.Fatalf("Parse accepted invalid schema:\n%s", tc.yaml)
			}
			if !strings.Contains(err.Error(), tc.wantSub) {
				t.Fatalf("error %q does not contain %q", err.Error(), tc.wantSub)
			}
			if tc.wantLine > 0 {
				le, ok := loaderr.As(err)
				if !ok {
					t.Fatalf("expected *loaderr.Error, got %T: %v", err, err)
				}
				if le.Line != tc.wantLine {
					t.Fatalf("line = %d, want %d (err: %v)", le.Line, tc.wantLine, err)
				}
			}
		})
	}
}

func TestSchemaLoadFileNamesPathInError(t *testing.T) {
	p := filepath.Join(t.TempDir(), "bad.roomstate.yaml")
	if err := os.WriteFile(p, []byte("version: 9\npackage: x\nroot: R\nstructs:\n  - name: R\n    fields:\n      - name: a\n        type: u32\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	_, err := roomstate.LoadFile(p)
	if err == nil {
		t.Fatal("LoadFile accepted version 9")
	}
	le, ok := loaderr.As(err)
	if !ok || le.File != p || le.Line != 1 {
		t.Fatalf("LoadFile error = %v (loaderr=%+v), want file=%q line=1", err, le, p)
	}
}

func TestGenerateGoDeterministic(t *testing.T) {
	s, err := roomstate.LoadFile(filepath.Join("testdata", "card_table.roomstate.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	first, err := roomstate.GenerateGo(s, roomstate.GenerateOptions{
		Package:    "roomstate_test",
		SourceName: "card_table.roomstate.yaml",
	})
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 6; i++ {
		again, err := roomstate.GenerateGo(s, roomstate.GenerateOptions{
			Package:    "roomstate_test",
			SourceName: "card_table.roomstate.yaml",
		})
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(first, again) {
			t.Fatalf("GenerateGo output differed on run %d", i+1)
		}
	}
}

func TestGenerateGoKeywordNamesAndStaticOwnerPropagation(t *testing.T) {
	const src = `version: 1
package: keywords
root: Map
enums:
  - name: Type
    type: u8
    values:
      - name: func
        value: 0
      - name: range
        value: 1
structs:
  - name: Bytes
    fields:
      - name: secret
        type: string
        view: owner
      - name: team_secret
        type: string
        view: team
  - name: Map
    fields:
      - name: type
        type: Type
      - name: map
        type: map
        of: string
      - name: func
        type: string
      - name: error
        type: string
      - name: string
        type: string
      - name: default
        type: bool
      - name: range
        type: list
        of: u32
      - name: alice_box
        type: Bytes
        view: owner
        owner: alice
      - name: red_box
        type: Bytes
        view: team
        team: red
`
	s, err := roomstate.Parse([]byte(src))
	if err != nil {
		t.Fatalf("Parse failed: %v", err)
	}
	code, err := roomstate.GenerateGo(s, roomstate.GenerateOptions{SourceName: "keywords.roomstate.yaml"})
	if err != nil {
		t.Fatalf("GenerateGo failed: %v", err)
	}
	fset := token.NewFileSet()
	if _, err := parser.ParseFile(fset, "keywords_roomstate.go", code, parser.AllErrors); err != nil {
		t.Fatalf("generated Go failed parser: %v\n%s", err, code)
	}
	// Static owner "alice" and static team "red" must propagate into child struct appendFull/appendDelta calls.
	if !strings.Contains(string(code), `s.f_AliceBox.appendFull(dst, "alice", effTeam, viewer)`) {
		t.Fatalf("generated code did not propagate static owner to nested struct appendFull")
	}
	if !strings.Contains(string(code), `s.f_RedBox.appendFull(dst, effOwner, "red", viewer)`) {
		t.Fatalf("generated code did not propagate static team to nested struct appendFull")
	}
}
