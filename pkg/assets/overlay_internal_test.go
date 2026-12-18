package assets

import (
	"bytes"
	"compress/flate"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io/fs"
	"net/url"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
)

func TestParseWebOverlayJSON(t *testing.T) {
	raw := []byte(`{"version":1,"example":"caverun","files":{"vars.yaml":"version: 1\nvars: []\n"}}`)
	ov, err := parseWebOverlayJSON("caverun", raw)
	if err != nil {
		t.Fatalf("parseWebOverlayJSON: %v", err)
	}
	data, ok := ReadOverlayFile(ov, "vars.yaml", nil)
	if !ok || string(data) != "version: 1\nvars: []\n" {
		t.Fatalf("ReadOverlayFile = (%q, %v)", data, ok)
	}

	// Wrong version refused.
	if _, err := parseWebOverlayJSON("caverun", []byte(`{"version":2,"example":"caverun","files":{"vars.yaml":"x"}}`)); err == nil {
		t.Fatal("expected error for unsupported version")
	}
	// Example mismatch or missing example refused when app is specified.
	if _, err := parseWebOverlayJSON("slidegem", raw); err == nil {
		t.Fatal("expected error for example mismatch")
	}
	if _, err := parseWebOverlayJSON("caverun", []byte(`{"version":1,"files":{"vars.yaml":"x"}}`)); err == nil {
		t.Fatal("expected error for missing example")
	}
	// Path traversal refused.
	if _, err := parseWebOverlayJSON("caverun", []byte(`{"version":1,"example":"caverun","files":{"../escape":"x"}}`)); err == nil {
		t.Fatal("expected error for traversal path")
	}
	// Empty files map returns nil, nil.
	if ov, err := parseWebOverlayJSON("caverun", []byte(`{"version":1,"example":"caverun","files":{}}`)); err != nil || ov != nil {
		t.Fatalf("empty files = (%v, %v), want (nil, nil)", ov, err)
	}
}

func TestIsValidOverlayToken(t *testing.T) {
	for _, good := range []string{"ov-1-1", "abc_DEF_09"} {
		if !isValidOverlayToken(good) {
			t.Errorf("expected token %q to be valid", good)
		}
	}
	for _, bad := range []string{"", "../x", "a b", "a/b", "a?b=1"} {
		if isValidOverlayToken(bad) {
			t.Errorf("expected token %q to be invalid", bad)
		}
	}
}

func TestBuildWebOverlayStatusCapturesLoadErr(t *testing.T) {
	le := &loaderr.Error{
		File:     "vars.yaml",
		Line:     4,
		Column:   12,
		Field:    "vars[0].default",
		Problem:  "exceeds max 9",
		Expected: "<= 9",
		Fix:      "set default to at most 9",
	}
	status := buildWebOverlayStatus("caverun", "ov-1", []string{"vars.yaml", "game.yaml"}, le)
	if status.Type != webOverlayStatusType || status.Version != webOverlayProtocolVersion || status.Example != "caverun" {
		t.Fatalf("unexpected status header: %+v", status)
	}
	if len(status.Applied) != 2 || status.Applied[0] != "game.yaml" || status.Applied[1] != "vars.yaml" {
		t.Fatalf("expected sorted applied files, got %v", status.Applied)
	}
	if status.Error == nil || status.Error.File != "vars.yaml" || status.Error.Line != 4 || status.Error.Fix != "set default to at most 9" {
		t.Fatalf("unexpected status error: %+v", status.Error)
	}
}

func TestReadOverlayURICanceledAndMissing(t *testing.T) {
	ov, err := NewOverlayFS(map[string][]byte{
		"resources/level1.tmj": []byte("overlay-level"),
	})
	if err != nil {
		t.Fatalf("NewOverlayFS: %v", err)
	}
	if _, err := ov.Open("nope.yaml"); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("ov.Open(nope) err = %v, want fs.ErrNotExist", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, _, err := readOverlayURI(ov, ctx, "asset:level1.tmj"); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled readOverlayURI err = %v, want context.Canceled", err)
	}
}

func encodeTestOverlayHash(t *testing.T, file string, payload any) string {
	t.Helper()
	raw, err := json.Marshal(payload)
	if err != nil {
		t.Fatalf("json.Marshal: %v", err)
	}
	return encodeTestOverlayHashRaw(t, file, raw)
}

func encodeTestOverlayHashRaw(t *testing.T, file string, raw []byte) string {
	t.Helper()
	var buf bytes.Buffer
	fw, err := flate.NewWriter(&buf, flate.DefaultCompression)
	if err != nil {
		t.Fatalf("flate.NewWriter: %v", err)
	}
	if _, err := fw.Write(raw); err != nil {
		t.Fatalf("flate write: %v", err)
	}
	if err := fw.Close(); err != nil {
		t.Fatalf("flate close: %v", err)
	}
	params := url.Values{}
	if file != "" {
		params.Set("file", file)
	}
	params.Set("edit", webOverlayHashEditPrefix+base64.RawURLEncoding.EncodeToString(buf.Bytes()))
	return "#" + params.Encode()
}

func TestResolveWebOverlayNewTabAndFallbackOrder(t *testing.T) {
	makePayload := func(speed string) []byte {
		return []byte(`{"version":1,"example":"caverun","files":{"vars.yaml":"player_move_speed: ` + speed + `\n"}}`)
	}
	hashPayload := encodeTestOverlayHash(t, "vars.yaml", map[string]any{
		"v": 1,
		"f": map[string]string{"vars.yaml": "player_move_speed: 115\n"},
	})

	t.Run("noopener new tab reads localStorage when opener and sessionStorage are absent", func(t *testing.T) {
		var gotKey string
		ov := resolveWebOverlay("caverun", webOverlaySources{
			token: "ov-1-1",
			localStorage: func(key string) []byte {
				gotKey = key
				return makePayload("105")
			},
		})
		if gotKey != webOverlayStoragePrefix+"ov-1-1" {
			t.Fatalf("localStorage key = %q, want %q", gotKey, webOverlayStoragePrefix+"ov-1-1")
		}
		got, ok := ReadOverlayFile(ov, "vars.yaml", nil)
		if !ok || string(got) != "player_move_speed: 105\n" {
			t.Fatalf("ReadOverlayFile(vars.yaml) = (%q, %v)", got, ok)
		}
	})

	t.Run("opener-linked new tab reads opener registry when storage is unavailable", func(t *testing.T) {
		ov := resolveWebOverlay("caverun", webOverlaySources{
			token: "ov-2-1",
			openerEntry: func(token string) []byte {
				if token != "ov-2-1" {
					t.Errorf("opener token = %q, want ov-2-1", token)
				}
				return makePayload("110")
			},
		})
		got, ok := ReadOverlayFile(ov, "vars.yaml", nil)
		if !ok || string(got) != "player_move_speed: 110\n" {
			t.Fatalf("ReadOverlayFile(vars.yaml) = (%q, %v)", got, ok)
		}
	})

	t.Run("precedence direct > parent > opener > sessionStorage > localStorage > hash", func(t *testing.T) {
		cases := []struct {
			name string
			src  webOverlaySources
			want string
		}{
			{
				name: "direct wins",
				src: webOverlaySources{
					direct:         func() []byte { return makePayload("101") },
					token:          "ov-1-1",
					parentEntry:    func(string) []byte { return makePayload("102") },
					openerEntry:    func(string) []byte { return makePayload("103") },
					sessionStorage: func(string) []byte { return makePayload("104") },
					localStorage:   func(string) []byte { return makePayload("105") },
					hash:           hashPayload,
				},
				want: "player_move_speed: 101\n",
			},
			{
				name: "parent wins over opener and storage",
				src: webOverlaySources{
					token:          "ov-1-1",
					parentEntry:    func(string) []byte { return makePayload("102") },
					openerEntry:    func(string) []byte { return makePayload("103") },
					sessionStorage: func(string) []byte { return makePayload("104") },
					localStorage:   func(string) []byte { return makePayload("105") },
					hash:           hashPayload,
				},
				want: "player_move_speed: 102\n",
			},
			{
				name: "opener wins over storage",
				src: webOverlaySources{
					token:          "ov-1-1",
					openerEntry:    func(string) []byte { return makePayload("103") },
					sessionStorage: func(string) []byte { return makePayload("104") },
					localStorage:   func(string) []byte { return makePayload("105") },
					hash:           hashPayload,
				},
				want: "player_move_speed: 103\n",
			},
			{
				name: "sessionStorage wins over localStorage",
				src: webOverlaySources{
					token:          "ov-1-1",
					sessionStorage: func(string) []byte { return makePayload("104") },
					localStorage:   func(string) []byte { return makePayload("105") },
					hash:           hashPayload,
				},
				want: "player_move_speed: 104\n",
			},
			{
				name: "localStorage wins over hash",
				src: webOverlaySources{
					token:        "ov-1-1",
					localStorage: func(string) []byte { return makePayload("105") },
					hash:         hashPayload,
				},
				want: "player_move_speed: 105\n",
			},
			{
				name: "hash fallback works when token has no storage entry in fresh profile",
				src: webOverlaySources{
					token: "ov-1-1",
					hash:  hashPayload,
				},
				want: "player_move_speed: 115\n",
			},
			{
				name: "hash fallback works without overlay token",
				src: webOverlaySources{
					hash: hashPayload,
				},
				want: "player_move_speed: 115\n",
			},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				ov := resolveWebOverlay("caverun", tc.src)
				got, ok := ReadOverlayFile(ov, "vars.yaml", nil)
				if !ok || string(got) != tc.want {
					t.Fatalf("ReadOverlayFile(vars.yaml) = (%q, %v), want (%q, true)", got, ok, tc.want)
				}
			})
		}
	})

	t.Run("explicit empty token payload stops without falling through to hash", func(t *testing.T) {
		ov := resolveWebOverlay("caverun", webOverlaySources{
			token: "ov-3-1",
			localStorage: func(string) []byte {
				return []byte(`{"version":1,"example":"caverun","files":{}}`)
			},
			hash: hashPayload,
		})
		if ov != nil {
			t.Fatalf("expected nil overlay for explicit empty files map, got %v", ov)
		}
	})

	t.Run("invalid direct payload fails closed without falling through", func(t *testing.T) {
		ov := resolveWebOverlay("caverun", webOverlaySources{
			direct: func() []byte { return []byte(`{"version":99,"example":"caverun","files":{"vars.yaml":"x"}}`) },
			token:  "ov-1-1",
			localStorage: func(string) []byte {
				return makePayload("105")
			},
			hash: hashPayload,
		})
		if ov != nil {
			t.Fatalf("expected nil overlay when direct payload is invalid, got %v", ov)
		}
	})
}

func TestParseWebOverlayHash(t *testing.T) {
	// Plain anchor or non-edit fragment returns nil, nil.
	for _, inert := range []string{"", "#", "#vars.yaml", "#file=vars.yaml"} {
		ov, err := parseWebOverlayHash("caverun", inert)
		if err != nil || ov != nil {
			t.Fatalf("parseWebOverlayHash(%q) = (%v, %v), want (nil, nil)", inert, ov, err)
		}
	}

	// Valid compressed fragment with optional example tag.
	valid := encodeTestOverlayHash(t, "vars.yaml", map[string]any{
		"v":       1,
		"example": "caverun",
		"f":       map[string]string{"vars.yaml": "player_move_speed: 105\n"},
	})
	ov, err := parseWebOverlayHash("caverun", valid)
	if err != nil {
		t.Fatalf("parseWebOverlayHash(valid): %v", err)
	}
	if got, ok := ReadOverlayFile(ov, "vars.yaml", nil); !ok || string(got) != "player_move_speed: 105\n" {
		t.Fatalf("ReadOverlayFile(vars.yaml) = (%q, %v)", got, ok)
	}

	// Example mismatch refused when example is tagged in fragment.
	if _, err := parseWebOverlayHash("slidegem", valid); err == nil {
		t.Fatal("expected error for example mismatch in hash")
	}

	// Empty files map returns nil, nil; missing f field returns error.
	emptyFiles := encodeTestOverlayHash(t, "", map[string]any{"v": 1, "f": map[string]string{}})
	if ov, err := parseWebOverlayHash("caverun", emptyFiles); err != nil || ov != nil {
		t.Fatalf("empty files hash = (%v, %v), want (nil, nil)", ov, err)
	}
	missingFiles := encodeTestOverlayHash(t, "", map[string]any{"v": 1})
	if _, err := parseWebOverlayHash("caverun", missingFiles); err == nil {
		t.Fatal("expected error for missing f field")
	}

	// Wrong version, path traversal, invalid encoding, invalid UTF-8, oversized hash, and deflate bomb refused.
	wrongVer := encodeTestOverlayHash(t, "", map[string]any{"v": 2, "f": map[string]string{"vars.yaml": "x"}})
	traversal := encodeTestOverlayHash(t, "", map[string]any{"v": 1, "f": map[string]string{"../secret": "x"}})
	badUTF8 := encodeTestOverlayHashRaw(t, "", []byte{0xff, 0xfe, 0xfd})
	bomb := encodeTestOverlayHashRaw(t, "", bytes.Repeat([]byte("A"), webOverlayMaxDecompressedBytes+1024))
	oversizedHash := "#edit=v1." + strings.Repeat("a", webOverlayMaxHashChars)

	for name, bad := range map[string]string{
		"wrong version":  wrongVer,
		"path traversal": traversal,
		"invalid utf8":   badUTF8,
		"deflate bomb":   bomb,
		"oversized hash": oversizedHash,
		"wrong prefix":   "#edit=v2.abc",
		"padded base64":  "#edit=v1.abc=",
		"newline base64": "#edit=v1.abc%0Adef",
		"corrupt flate":  "#edit=v1.AAAA",
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := parseWebOverlayHash("caverun", bad); err == nil {
				t.Fatalf("expected error for %s", name)
			}
		})
	}
}
