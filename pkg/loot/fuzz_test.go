package loot_test

import (
	"bytes"
	"reflect"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/loot"
	"github.com/nsgo-dev/nsgo-game/pkg/random"
)

func FuzzParse(f *testing.F) {
	for _, seed := range []string{canonicalDoc, weightedDoc, nestedDoc, hardPityDoc, "version: 1\ntables: []\n", "version: 1\n", "version: 1\ntables:\n  - name: t\n    guaranteed: []\n    entries:\n      - item: a\n        weight: 1\n    pity: []\n"} {
		f.Add([]byte(seed))
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		doc, err := loot.Parse(data)
		if err != nil {
			return
		}
		out, err := loot.Encode(doc)
		if err != nil {
			t.Fatalf("Encode of a parsed document failed: %v", err)
		}
		doc2, err := loot.Parse(out)
		if err != nil {
			t.Fatalf("Parse of encoded text failed: %v\n%s", err, out)
		}
		if !reflect.DeepEqual(doc, doc2) {
			t.Fatalf("Parse(Encode(doc)) differs from doc:\n%#v\n---\n%#v", doc, doc2)
		}
		out2, err := loot.Encode(doc2)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(out, out2) {
			t.Fatalf("encoding is not stable:\n%s\n---\n%s", out, out2)
		}
		doc3, err := loot.Parse(out2)
		if err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(doc2, doc3) {
			t.Fatal("canonical text did not round-trip to an equal document")
		}

		lib, err := loot.New(doc)
		if err != nil {
			t.Fatalf("New rejected a parsed document: %v", err)
		}
		r := loot.NewRoller(lib, random.New(1))
		for _, name := range lib.Tables() {
			for range 3 {
				if _, err := r.Roll(name); err != nil {
					t.Fatal(err)
				}
			}
		}
	})
}

func FuzzParsePool(f *testing.F) {
	for _, seed := range []string{canonicalPoolDoc, "version: 1\noptions: []\n", "version: 1\noptions:\n  - id: a\n    weight: 1\n"} {
		f.Add([]byte(seed))
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		pool, err := loot.ParsePool(data)
		if err != nil {
			return
		}
		out, err := loot.EncodePool(pool)
		if err != nil {
			t.Fatalf("EncodePool failed: %v", err)
		}
		pool2, err := loot.ParsePool(out)
		if err != nil {
			t.Fatalf("ParsePool(EncodePool) failed: %v\n%s", err, out)
		}
		if !reflect.DeepEqual(pool, pool2) {
			t.Fatalf("ParsePool(EncodePool(pool)) differs from pool")
		}
		out2, err := loot.EncodePool(pool2)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(out, out2) {
			t.Fatalf("EncodePool is not stable")
		}
		d, err := loot.NewDrafter(pool, random.New(1))
		if err != nil {
			t.Fatalf("NewDrafter rejected a parsed pool: %v", err)
		}
		o := d.Offer(3)
		if len(o.Choices) > 0 {
			_ = d.Lock(o.Choices[0].ID)
			_ = d.Reroll()
			_ = d.Take(o.Choices[0].ID)
		}
	})
}
