package sceneformat_test

import (
	"bytes"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
)

// fillSeeded sets v and everything below it to values derived from seed, so two seeds differ at every scalar while holding the same shape: map keys are always "k", and free-form values are maps with keys "a" and "b". depth bounds recursive types.
func fillSeeded(v reflect.Value, seed, depth int) {
	if depth > 8 {
		return
	}
	switch v.Kind() {
	case reflect.Pointer:
		p := reflect.New(v.Type().Elem())
		fillSeeded(p.Elem(), seed, depth+1)
		v.Set(p)
	case reflect.Struct:
		for i := range v.NumField() {
			if v.Type().Field(i).IsExported() {
				fillSeeded(v.Field(i), seed, depth+1)
			}
		}
	case reflect.Slice:
		s := reflect.MakeSlice(v.Type(), 1, 1)
		fillSeeded(s.Index(0), seed, depth+1)
		v.Set(s)
	case reflect.Array:
		for i := range v.Len() {
			fillSeeded(v.Index(i), seed, depth+1)
		}
	case reflect.Map:
		m := reflect.MakeMap(v.Type())
		k := reflect.New(v.Type().Key()).Elem()
		if k.Kind() == reflect.String {
			k.SetString("k")
		} else {
			fillSeeded(k, 1, depth+1)
		}
		e := reflect.New(v.Type().Elem()).Elem()
		fillSeeded(e, seed, depth+1)
		m.SetMapIndex(k, e)
		v.Set(m)
	case reflect.Interface:
		if v.NumMethod() == 0 {
			s := fmt.Sprint("v", seed)
			v.Set(reflect.ValueOf(map[string]any{"a": s, "b": s}))
		}
	case reflect.String:
		v.SetString(fmt.Sprint("v", seed))
	case reflect.Bool:
		v.SetBool(seed%2 == 1)
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		v.SetInt(int64(seed))
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		v.SetUint(uint64(seed))
	case reflect.Float32, reflect.Float64:
		v.SetFloat(float64(seed))
	}
}

// collectLeaves records every place below v that a conflict path can name, keyed by its dotted path: struct fields by YAML name, string-keyed map entries and free-form maps by key, down to the first value that is none of these.
func collectLeaves(v reflect.Value, path string, out map[string]any) {
	join := func(seg string) string {
		if path == "" {
			return seg
		}
		return path + "." + seg
	}
	switch {
	case v.Kind() == reflect.Pointer && !v.IsNil():
		collectLeaves(v.Elem(), path, out)
	case v.Kind() == reflect.Struct:
		for i := range v.NumField() {
			f := v.Type().Field(i)
			name, _, _ := strings.Cut(f.Tag.Get("yaml"), ",")
			if f.IsExported() && name != "" && name != "-" {
				collectLeaves(v.Field(i), join(name), out)
			}
		}
	case v.Kind() == reflect.Map && v.Type().Key().Kind() == reflect.String && v.Len() > 0:
		for _, k := range v.MapKeys() {
			collectLeaves(v.MapIndex(k), join(k.String()), out)
		}
	case v.Kind() == reflect.Interface && !v.IsNil() && v.Elem().Kind() == reflect.Map:
		collectLeaves(v.Elem(), path, out)
	default:
		out[path] = v.Interface()
	}
}

// checkConflictPathsExact applies every leaf path of a filled T from a differently filled T and checks that exactly that leaf (and a CSS color's Linear partner) takes src's value while every other leaf keeps dst's.
func checkConflictPathsExact[T any](t *testing.T) {
	t.Helper()
	var dst0, src T
	fillSeeded(reflect.ValueOf(&dst0).Elem(), 1, 0)
	fillSeeded(reflect.ValueOf(&src).Elem(), 2, 0)
	dstLeaves, srcLeaves := map[string]any{}, map[string]any{}
	collectLeaves(reflect.ValueOf(dst0), "", dstLeaves)
	collectLeaves(reflect.ValueOf(src), "", srcLeaves)
	paths := slices.Sorted(maps.Keys(dstLeaves))
	nested := 0
	for _, p := range paths {
		if strings.Contains(p, ".") {
			nested++
		}
		var dst T
		if err := sceneformat.ApplyConflictPath(&dst, &dst0, ""); err != nil {
			t.Fatalf("copying the whole %T: %v", dst, err)
		}
		if err := sceneformat.ApplyConflictPath(&dst, &src, p); err != nil {
			t.Errorf("ApplyConflictPath(%q): %v", p, err)
			continue
		}
		got := map[string]any{}
		collectLeaves(reflect.ValueOf(dst), "", got)
		for _, q := range paths {
			want := dstLeaves[q]
			if q == p || q == p+"Linear" {
				want = srcLeaves[q]
			}
			if !reflect.DeepEqual(got[q], want) {
				t.Errorf("after resolving %q, %q = %v, want %v", p, q, got[q], want)
			}
		}
	}
	if nested == 0 {
		t.Fatalf("%T has no nested conflict paths to check", src)
	}
}

// TestApplyConflictPathCopiesOnlyThatPath walks every place below ObjectOverride and LayerOverride by reflection, so a conflict below a nested field (canvasGroup.alpha, light.range, limits.k.min, properties.k.a, tilemap.width) keeps the other side's edits to its siblings.
func TestApplyConflictPathCopiesOnlyThatPath(t *testing.T) {
	t.Run("ObjectOverride", checkConflictPathsExact[sceneformat.ObjectOverride])
	t.Run("LayerOverride", checkConflictPathsExact[sceneformat.LayerOverride])
}

func TestApplyConflictPathRejectsUnknownPaths(t *testing.T) {
	dst, src := sceneformat.ObjectOverride{}, sceneformat.ObjectOverride{CanvasGroup: &sceneformat.CanvasGroupDoc{}}
	for _, field := range []string{"bogus", "canvasGroup.bogus", "x.y", "canvasGroup..alpha"} {
		if err := sceneformat.ApplyConflictPath(&dst, &src, field); err == nil {
			t.Errorf("ApplyConflictPath(%q) = nil, want an error", field)
		}
	}
	a, b := 1, 2
	if err := sceneformat.ApplyConflictPath(&a, &b, ""); err == nil {
		t.Error("ApplyConflictPath on an int = nil, want an error")
	}
	if err := sceneformat.ApplyConflictPath(nil, &src, "x"); err == nil {
		t.Error("ApplyConflictPath with a nil dst = nil, want an error")
	}
}

func parseApplyPathScene(t *testing.T, body string) *sceneformat.SceneDoc {
	t.Helper()
	doc, err := sceneformat.Parse([]byte(fmt.Sprintf(`version: %d
inherits: scenes/base.scene.yaml
name: level
virtualWidth: 640
virtualHeight: 360
%s
layers:
  - name: world
    objects:
      - id: crate
`, sceneformat.CurrentVersion, body)))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	return doc
}

// TestApplyConflictPathResolvesMergeConflicts merges override edits that conflict on one nested field each while the sides also edit that field's siblings, resolves every conflict with ApplyConflictPath, and checks that the siblings survive, the result validates and it round-trips through Encode and Parse.
func TestApplyConflictPathResolvesMergeConflicts(t *testing.T) {
	base := parseApplyPathScene(t, `layerOverrides:
  bg:
    tilemap:
      source: maps/bg.tmj
overrides:
  hero:
    canvasGroup:
      alpha: 0.5
    limits:
      x:
        min: 0
        max: 10
    light:
      kind: point
      color: "#ffffff"
      intensity: 1
      range: 5
    properties:
      stats:
        hp: 1
        mp: 1`)
	ours := parseApplyPathScene(t, `layerOverrides:
  bg:
    tilemap:
      source: maps/bg.tmj
      offsetX: 4
      offsetY: 1
overrides:
  hero:
    canvasGroup:
      alpha: 0.2
      tint: "#ff0000"
    limits:
      x:
        min: -1
        max: 20
    light:
      kind: point
      color: "#ff0000"
      intensity: 1
      range: 7
    properties:
      stats:
        hp: 2
        mp: 5`)
	theirs := parseApplyPathScene(t, `layerOverrides:
  bg:
    tilemap:
      source: maps/bg2.tmj
      offsetX: 8
overrides:
  hero:
    canvasGroup:
      alpha: 0.8
      blend: multiply
    limits:
      x:
        min: 1
        max: 10
    light:
      kind: point
      colorLinear: [0, 1, 0]
      intensity: 3
      range: 5
    properties:
      stats:
        hp: 3
        mp: 1`)
	res, err := sceneformat.Merge(base, ours, theirs)
	if err != nil {
		t.Fatalf("Merge: %v", err)
	}
	var fields []string
	for _, c := range res.Conflicts {
		fields = append(fields, c.Scope+":"+c.Target+":"+c.Field)
	}
	wantFields := []string{
		"layerOverride:bg:tilemap.offsetX",
		"override:hero:canvasGroup.alpha",
		"override:hero:light.color",
		"override:hero:limits.x.min",
		"override:hero:properties.stats.hp",
	}
	slices.Sort(fields)
	if !slices.Equal(fields, wantFields) {
		t.Fatalf("conflicts = %v, want %v", fields, wantFields)
	}

	resolve := func(src *sceneformat.SceneDoc) *sceneformat.SceneDoc {
		doc := res.Doc.Clone()
		for _, c := range res.Conflicts {
			switch c.Scope {
			case "override":
				cur, from := doc.Overrides[c.Target], src.Overrides[c.Target]
				if err := sceneformat.ApplyConflictPath(&cur, &from, c.Field); err != nil {
					t.Fatalf("ApplyConflictPath(%q): %v", c.Field, err)
				}
				doc.Overrides[c.Target] = cur
			case "layerOverride":
				cur, from := doc.LayerOverrides[c.Target], src.LayerOverrides[c.Target]
				if err := sceneformat.ApplyConflictPath(&cur, &from, c.Field); err != nil {
					t.Fatalf("ApplyConflictPath(%q): %v", c.Field, err)
				}
				doc.LayerOverrides[c.Target] = cur
			}
		}
		if err := sceneformat.Validate(doc); err != nil {
			t.Fatalf("Validate: %v", err)
		}
		data, err := sceneformat.Encode(doc)
		if err != nil {
			t.Fatalf("Encode: %v", err)
		}
		back, err := sceneformat.Parse(data)
		if err != nil {
			t.Fatalf("Parse(Encode(doc)): %v\n%s", err, data)
		}
		again, err := sceneformat.Encode(back)
		if err != nil || !bytes.Equal(again, data) {
			t.Fatalf("Encode(Parse(Encode(doc))) = %s, %v; want %s", again, err, data)
		}
		return doc
	}

	if got := resolve(ours); !reflect.DeepEqual(got, res.Doc) {
		t.Errorf("resolving every conflict with ours changes the merged scene:\n%+v\nwant\n%+v", got, res.Doc)
	}

	got := resolve(theirs)
	tm := got.LayerOverrides["bg"].Tilemap
	if tm.OffsetX != 8 || tm.OffsetY != 1 || tm.Source != "maps/bg2.tmj" {
		t.Errorf("tilemap = %+v, want offsetX 8 (theirs), offsetY 1 (ours), source maps/bg2.tmj (theirs)", tm)
	}
	hero := got.Overrides["hero"]
	if cg := hero.CanvasGroup; *cg.Alpha != 0.8 || cg.Tint != "#ff0000" || cg.Blend != sceneformat.CanvasGroupBlendMultiply {
		t.Errorf("canvasGroup = %+v, want alpha 0.8 (theirs), tint #ff0000 (ours), blend multiply (theirs)", cg)
	}
	if x := hero.Limits["x"]; *x.Min != 1 || *x.Max != 20 {
		t.Errorf("limits.x = %v..%v, want 1 (theirs)..20 (ours)", *x.Min, *x.Max)
	}
	if l := hero.Light; l.Color != "" || l.ColorLinear == nil || *l.ColorLinear != [3]float32{0, 1, 0} || l.Range != 7 || *l.Intensity != 3 {
		t.Errorf("light = %+v, want colorLinear [0 1 0] (theirs), range 7 (ours), intensity 3 (theirs)", l)
	}
	if stats := hero.Properties["stats"].(map[string]any); fmt.Sprint(stats["hp"], stats["mp"]) != "3 5" {
		t.Errorf("properties.stats = %v, want hp 3 (theirs), mp 5 (ours)", stats)
	}
}
