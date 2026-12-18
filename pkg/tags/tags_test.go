package tags_test

import (
	"bytes"
	"math"
	"slices"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"github.com/nsgo-dev/nsgo-game/pkg/tags"
)

func mustRegistry(t *testing.T, yamlData string) *tags.Registry {
	t.Helper()
	reg, err := tags.Parse([]byte(yamlData))
	if err != nil {
		t.Fatalf("Parse failed: %v", err)
	}
	return reg
}

func TestRegistryImpliedParentsAndRoundTrip(t *testing.T) {
	src := `version: 1
tags:
  - name: status.debuff.stun
    description: Cannot act
  - name: status.debuff.poison
  - name: ability.fire
  - name: status-other
`
	reg := mustRegistry(t, src)

	// Implied parents are registered and resolvable, even though not explicitly listed.
	if !reg.Has("status") || !reg.Has("status.debuff") || !reg.Has("status.debuff.stun") {
		t.Fatal("expected declared tag and implied parents to be present")
	}
	if reg.HasDeclared("status") || reg.HasDeclared("status.debuff") {
		t.Fatal("implied parents must not report HasDeclared == true")
	}
	if !reg.HasDeclared("status.debuff.stun") {
		t.Fatal("explicit tag must report HasDeclared == true")
	}

	stun := reg.MustLookup("status.debuff.stun")
	debuff := reg.MustLookup("status.debuff")
	status := reg.MustLookup("status")
	statusOther := reg.MustLookup("status-other")

	if stun.Name() != "status.debuff.stun" || stun.Description() != "Cannot act" {
		t.Fatalf("unexpected stun metadata: name=%q desc=%q", stun.Name(), stun.Description())
	}
	if stun.Parent() != debuff || debuff.Parent() != status || status.Parent().Valid() {
		t.Fatalf("unexpected parent chain: %v -> %v -> %v", stun.Parent(), debuff.Parent(), status.Parent())
	}
	if !stun.Matches(debuff) || !stun.Matches(status) || !stun.Matches(stun) {
		t.Fatal("child tag must match itself and ancestors")
	}
	if debuff.Matches(stun) {
		t.Fatal("parent must not match child")
	}
	// Hyphenated sibling must not be inside status's DFS interval.
	if statusOther.Matches(status) || status.Matches(statusOther) {
		t.Fatal("sibling prefix status-other must not match status")
	}

	// TagByID round-trips.
	got, ok := reg.TagByID(stun.ID())
	if !ok || got != stun {
		t.Fatalf("TagByID(%d) = (%v, %v), want %v", stun.ID(), got, ok, stun)
	}

	// Encode writes only declared tags, sorted by name, and round-trips losslessly.
	out1, err := tags.Encode(reg)
	if err != nil {
		t.Fatalf("Encode: %v", err)
	}
	reg2, err := tags.Parse(out1)
	if err != nil {
		t.Fatalf("Parse encoded: %v", err)
	}
	out2, err := tags.Encode(reg2)
	if err != nil {
		t.Fatalf("Encode second pass: %v", err)
	}
	if !bytes.Equal(out1, out2) {
		t.Fatalf("round-trip mismatch:\n--- out1 ---\n%s\n--- out2 ---\n%s", out1, out2)
	}
	if strings.Contains(string(out1), "- name: status\n") {
		t.Fatalf("Encode must not materialize implied parents:\n%s", out1)
	}
}

func TestRegistryNearestSuggestion(t *testing.T) {
	reg := mustRegistry(t, `version: 1
tags:
  - name: status.debuff.stun
  - name: status.debuff.poison
  - name: ability.fire
`)
	cases := []struct {
		in     string
		want   string
		wantOK bool
	}{
		{"status.debuff.stunn", "status.debuff.stun", true},
		{"poisoned", "status.debuff.poison", true},
		{"status.debuf", "status.debuff", true},
		{"ABILITY.FIRE", "ability.fire", true},
		{"completely_unrelated_xyz", "", false},
	}
	for _, tc := range cases {
		got, ok := reg.Nearest(tc.in)
		if ok != tc.wantOK || got != tc.want {
			t.Errorf("Nearest(%q) = (%q, %v), want (%q, %v)", tc.in, got, ok, tc.want, tc.wantOK)
		}
	}
}

func TestContainerHierarchyRefCountsAndSetOps(t *testing.T) {
	reg := mustRegistry(t, `version: 1
tags:
  - name: status.debuff.stun
  - name: status.debuff.poison
  - name: status-other
  - name: ability.fire
  - name: ability.ice
`)
	stun := reg.MustLookup("status.debuff.stun")
	poison := reg.MustLookup("status.debuff.poison")
	debuff := reg.MustLookup("status.debuff")
	status := reg.MustLookup("status")
	statusOther := reg.MustLookup("status-other")
	fire := reg.MustLookup("ability.fire")
	ice := reg.MustLookup("ability.ice")

	c := tags.NewContainer(reg)
	c.Add(stun)
	c.Add(stun)
	c.Add(fire)

	if c.Count(stun) != 2 || c.Count(fire) != 1 || c.Count(debuff) != 0 {
		t.Fatalf("unexpected counts: stun=%d fire=%d debuff=%d", c.Count(stun), c.Count(fire), c.Count(debuff))
	}
	if !c.Has(stun) || !c.Has(debuff) || !c.Has(status) {
		t.Fatal("Has must match exact and ancestor tags")
	}
	if c.Has(poison) || c.Has(statusOther) {
		t.Fatal("Has matched unrelated tag")
	}
	if !c.HasExact(stun) || c.HasExact(debuff) {
		t.Fatal("HasExact mismatch")
	}
	if !c.HasAny(ice, debuff) || c.HasAny(ice, poison) || c.HasAny() {
		t.Fatal("HasAny mismatch")
	}
	if !c.HasAll(status, fire) || c.HasAll(status, ice) || !c.HasAll() {
		t.Fatal("HasAll mismatch")
	}

	// Removing one of two grants leaves stun active.
	c.Remove(stun)
	if c.Count(stun) != 1 || !c.HasExact(stun) || !c.Has(debuff) {
		t.Fatal("first removal dropped tag too early")
	}
	c.Remove(stun)
	if c.Count(stun) != 0 || c.HasExact(stun) || c.Has(debuff) {
		t.Fatal("second removal did not remove tag")
	}
	if c.Len() != 1 || !slices.Equal(c.Tags(), []tags.Tag{fire}) {
		t.Fatalf("unexpected remaining tags: %v", c.Tags())
	}

	// AddCount / RemoveAll / Clone / Clear.
	c.AddCount(poison, 3)
	cl := c.Clone()
	c.RemoveAll(poison)
	if c.Has(poison) || cl.Count(poison) != 3 {
		t.Fatal("Clone or RemoveAll failed")
	}
	cl.Clear()
	if cl.Len() != 0 || cl.Has(fire) {
		t.Fatal("Clear failed")
	}

	// Cross-registry tag is ignored.
	otherReg := mustRegistry(t, "version: 1\ntags:\n  - name: status.debuff.stun\n")
	otherStun := otherReg.MustLookup("status.debuff.stun")
	c.Add(otherStun)
	if c.Has(otherStun) || c.HasExact(otherStun) {
		t.Fatal("cross-registry tag must be ignored")
	}
}

func TestNestedQueryParseCompileMatchAndRoundTrip(t *testing.T) {
	reg := mustRegistry(t, `version: 1
tags:
  - name: status.debuff.stun
  - name: status.debuff.poison
  - name: status.immune.stun
  - name: status.shield
  - name: ability.fire
  - name: ability.ice
`)
	queryYAML := `all:
  - status.debuff
  - any:
      - ability.fire
      - ability.ice
none:
  - all:
      - status.immune
      - status.shield
`
	doc, err := tags.ParseQueryDoc([]byte(queryYAML))
	if err != nil {
		t.Fatalf("ParseQueryDoc: %v", err)
	}
	enc, err := tags.EncodeQueryDoc(doc)
	if err != nil {
		t.Fatalf("EncodeQueryDoc: %v", err)
	}
	if string(enc) != queryYAML {
		t.Fatalf("EncodeQueryDoc round-trip mismatch:\n--- got ---\n%s\n--- want ---\n%s", enc, queryYAML)
	}

	q, err := reg.ParseQuery([]byte(queryYAML))
	if err != nil {
		t.Fatalf("ParseQuery: %v", err)
	}

	c := tags.NewContainer(reg)
	c.Add(reg.MustLookup("status.debuff.stun"))
	c.Add(reg.MustLookup("ability.fire"))
	if !q.Match(c) {
		t.Fatal("expected match for stunned fire user")
	}

	// Having only one of the nested none.all tags still matches.
	c.Add(reg.MustLookup("status.immune.stun"))
	if !q.Match(c) {
		t.Fatal("partial match of nested none.all should still pass")
	}

	// Having both tags in nested none.all causes the query to fail.
	c.Add(reg.MustLookup("status.shield"))
	if q.Match(c) {
		t.Fatal("matching nested none.all should fail query")
	}

	// Nil container never panics.
	if q.Match(nil) {
		t.Fatal("non-empty all query must not match nil container")
	}
	if !(tags.Query{}).Match(nil) {
		t.Fatal("empty query must match nil container")
	}
}

func TestCompileQueryUndeclaredTagSuggestion(t *testing.T) {
	reg := mustRegistry(t, `version: 1
tags:
  - name: status.debuff.poison
  - name: ability.fire
`)
	queryYAML := "all:\n  - ability.fire\n  - any:\n      - poisoned\n"
	_, err := reg.ParseQuery([]byte(queryYAML))
	if err == nil {
		t.Fatal("expected error for undeclared tag")
	}
	le, ok := loaderr.As(err)
	if !ok {
		t.Fatalf("expected *loaderr.Error, got %T: %v", err, err)
	}
	if le.Field != "all[1].any[0]" {
		t.Errorf("Field = %q, want all[1].any[0]", le.Field)
	}
	if le.Line != 4 {
		t.Errorf("Line = %d, want 4", le.Line)
	}
	if !strings.Contains(le.Fix, "status.debuff.poison") {
		t.Errorf("Fix = %q, want suggestion status.debuff.poison", le.Fix)
	}
}

func TestZeroAllocHasAndQueryMatch(t *testing.T) {
	reg, q, c, debuff, fire, ice := benchFixture(t)

	if allocs := testing.AllocsPerRun(200, func() {
		if !c.Has(debuff) {
			t.Fatal("expected Has match")
		}
		if c.HasExact(debuff) {
			t.Fatal("unexpected HasExact match")
		}
		if !c.HasAny(ice, fire) {
			t.Fatal("expected HasAny match")
		}
		if !c.HasAll(debuff, fire) {
			t.Fatal("expected HasAll match")
		}
	}); allocs != 0 {
		t.Fatalf("Container lookup allocated %v times, want 0", allocs)
	}

	if allocs := testing.AllocsPerRun(200, func() {
		if !q.Match(c) {
			t.Fatal("expected Query.Match true")
		}
	}); allocs != 0 {
		t.Fatalf("Query.Match allocated %v times, want 0", allocs)
	}
	_ = reg
}

func benchFixture(tb testing.TB) (*tags.Registry, tags.Query, *tags.Container, tags.Tag, tags.Tag, tags.Tag) {
	tb.Helper()
	reg, err := tags.Parse([]byte(`version: 1
tags:
  - name: ability.fire.bolt
  - name: ability.ice.shard
  - name: item.weapon.sword
  - name: status.buff.haste
  - name: status.debuff.poison
  - name: status.debuff.stun
  - name: status.immune.stun
  - name: status.shield
`))
	if err != nil {
		tb.Fatalf("Parse: %v", err)
	}
	q, err := reg.ParseQuery([]byte(`all:
  - status.debuff
  - any:
      - ability.fire
      - ability.ice
none:
  - all:
      - status.immune
      - status.shield
`))
	if err != nil {
		tb.Fatalf("ParseQuery: %v", err)
	}
	c := tags.NewContainer(reg)
	c.Add(reg.MustLookup("status.debuff.stun"))
	c.Add(reg.MustLookup("ability.fire.bolt"))
	c.Add(reg.MustLookup("item.weapon.sword"))
	c.Add(reg.MustLookup("status.buff.haste"))
	return reg, q, c, reg.MustLookup("status.debuff"), reg.MustLookup("ability.fire"), reg.MustLookup("ability.ice")
}

func BenchmarkContainerHas(b *testing.B) {
	_, _, c, debuff, _, _ := benchFixture(b)
	b.ReportAllocs()
	b.ResetTimer()
	var sink bool
	for range b.N {
		sink = c.Has(debuff)
	}
	if !sink {
		b.Fatal("expected match")
	}
}

func BenchmarkQueryMatch(b *testing.B) {
	_, q, c, _, _, _ := benchFixture(b)
	b.ReportAllocs()
	b.ResetTimer()
	var sink bool
	for range b.N {
		sink = q.Match(c)
	}
	if !sink {
		b.Fatal("expected match")
	}
}

func TestContainerRefCountSaturationAndSiblingBoundaries(t *testing.T) {
	reg := mustRegistry(t, `version: 1
tags:
  - name: a.b
  - name: a.b.c
  - name: a.bc
  - name: a.b-c
  - name: a-b
`)
	ab := reg.MustLookup("a.b")
	abc := reg.MustLookup("a.b.c")
	abConcat := reg.MustLookup("a.bc")
	abHyphen := reg.MustLookup("a.b-c")
	aHyphenB := reg.MustLookup("a-b")
	a := reg.MustLookup("a")

	// Sibling prefix boundaries must not bleed into a.b's or a's DFS interval.
	if abConcat.Matches(ab) || abHyphen.Matches(ab) || aHyphenB.Matches(a) {
		t.Fatal("sibling prefix leaked into ancestor DFS interval")
	}
	if !abc.Matches(ab) || !abHyphen.Matches(a) || !abConcat.Matches(a) {
		t.Fatal("descendant failed to match ancestor")
	}

	c := tags.NewContainer(reg)
	c.Add(abConcat)
	c.Add(abHyphen)
	c.Add(aHyphenB)
	if c.Has(ab) {
		t.Fatal("Container.Has(a.b) must not match a.bc or a.b-c")
	}
	if !c.Has(a) {
		t.Fatal("Container.Has(a) should match a.bc / a.b-c")
	}
	c.Remove(abConcat)
	c.Remove(abHyphen)
	if c.Has(a) {
		t.Fatal("Container.Has(a) must not match a-b")
	}

	// Refcount saturates at math.MaxInt instead of wrapping negative.
	c.AddCount(abc, math.MaxInt-2)
	c.AddCount(abc, 10)
	if got := c.Count(abc); got != math.MaxInt {
		t.Fatalf("Count after saturation = %d, want %d", got, math.MaxInt)
	}
	c.Add(abc)
	if got := c.Count(abc); got != math.MaxInt {
		t.Fatalf("Count after Add at MaxInt = %d, want %d", got, math.MaxInt)
	}
	c.AddCount(abc, 0)
	c.AddCount(abc, -5)
	if got := c.Count(abc); got != math.MaxInt {
		t.Fatalf("non-positive AddCount modified count: %d", got)
	}
	c.Remove(abc)
	if got := c.Count(abc); got != math.MaxInt-1 {
		t.Fatalf("Count after Remove = %d, want %d", got, math.MaxInt-1)
	}
}
