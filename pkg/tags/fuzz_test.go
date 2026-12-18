package tags_test

import (
	"bytes"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/tags"
)

func FuzzParse(f *testing.F) {
	f.Add([]byte("version: 1\ntags:\n  - name: status.debuff.stun\n    description: Stunned\n"))
	f.Add([]byte("version: 1\ntags: []\n"))
	f.Add([]byte("version: 2\ntags: []\n"))
	f.Add([]byte("version: 1\ntags:\n  - name: status..stun\n"))
	f.Add([]byte("version: 1\nextra: true\ntags: []\n"))
	f.Add([]byte(""))

	f.Fuzz(func(t *testing.T, data []byte) {
		reg, err := tags.Parse(data)
		if err != nil {
			return
		}
		enc1, err := tags.Encode(reg)
		if err != nil {
			t.Fatalf("Encode failed on parsed registry: %v", err)
		}
		reg2, err := tags.Parse(enc1)
		if err != nil {
			t.Fatalf("Parse failed on encoded registry: %v\n%s", err, enc1)
		}
		enc2, err := tags.Encode(reg2)
		if err != nil {
			t.Fatalf("Encode second pass failed: %v", err)
		}
		if !bytes.Equal(enc1, enc2) {
			t.Fatalf("registry round-trip not stable:\n--- 1 ---\n%s\n--- 2 ---\n%s", enc1, enc2)
		}
	})
}

func FuzzParseQueryDoc(f *testing.F) {
	f.Add([]byte("all: [status.debuff]\nany: [ability.fire, ability.ice]\nnone: [status.immune]\n"))
	f.Add([]byte("all:\n  - status.debuff\n  - any:\n      - ability.fire\n      - none: [status.immune]\n"))
	f.Add([]byte("{}\n"))
	f.Add([]byte("unknown: [a]\n"))
	f.Add([]byte("all: [123]\n"))
	f.Add([]byte(""))

	f.Fuzz(func(t *testing.T, data []byte) {
		doc, err := tags.ParseQueryDoc(data)
		if err != nil {
			return
		}
		enc1, err := tags.EncodeQueryDoc(doc)
		if err != nil {
			t.Fatalf("EncodeQueryDoc failed on parsed query: %v", err)
		}
		doc2, err := tags.ParseQueryDoc(enc1)
		if err != nil {
			t.Fatalf("ParseQueryDoc failed on encoded query: %v\n%s", err, enc1)
		}
		enc2, err := tags.EncodeQueryDoc(doc2)
		if err != nil {
			t.Fatalf("EncodeQueryDoc second pass failed: %v", err)
		}
		if !bytes.Equal(enc1, enc2) {
			t.Fatalf("query round-trip not stable:\n--- 1 ---\n%s\n--- 2 ---\n%s", enc1, enc2)
		}
	})
}
