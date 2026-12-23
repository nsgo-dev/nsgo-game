package editor

import (
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
)

// mergeFieldCase edits one field Merge reports a conflict on: base builds the starting value, and mine and theirs each change the field to a different value and, where the value's shape allows, one sibling field the other side leaves alone.
type mergeFieldCase struct {
	field        string
	base         func() *sceneformat.TilemapDoc
	mine, theirs func(*sceneformat.TilemapDoc)
}

func mergeInlineTilemap() *sceneformat.TilemapDoc {
	return &sceneformat.TilemapDoc{TileWidth: 16, TileHeight: 16, Width: 2, Height: 1, Tileset: "tiles", Data: []int{0, 0}}
}

func mergeFileTilemap(orientation string) func() *sceneformat.TilemapDoc {
	return func() *sceneformat.TilemapDoc {
		return &sceneformat.TilemapDoc{TileWidth: 16, TileHeight: 16, Width: 2, Height: 1, TilesetFile: "tiles/a.tileset.yaml", Data: []int{0, 0}, Orientation: orientation}
	}
}

func mergeSourceTilemap(source, level string) func() *sceneformat.TilemapDoc {
	return func() *sceneformat.TilemapDoc { return &sceneformat.TilemapDoc{Source: source, Level: level} }
}

// mergeTilemapFieldCases covers every TilemapDoc field but ref, which only a layer's tilemap may set.
func mergeTilemapFieldCases() []mergeFieldCase {
	offsets := func(edit func(*sceneformat.TilemapDoc)) (func(*sceneformat.TilemapDoc), func(*sceneformat.TilemapDoc)) {
		return func(tm *sceneformat.TilemapDoc) { edit(tm); tm.OffsetX = 1 }, func(tm *sceneformat.TilemapDoc) { tm.OffsetY = 2 }
	}
	c := func(field string, base func() *sceneformat.TilemapDoc, mine, theirs func(*sceneformat.TilemapDoc)) mergeFieldCase {
		m, t := offsets(mine)
		return mergeFieldCase{field: field, base: base, mine: m, theirs: func(tm *sceneformat.TilemapDoc) { theirs(tm); t(tm) }}
	}
	hex := func() *sceneformat.TilemapDoc { tm := mergeFileTilemap("hexagonal")(); tm.HexSideLength = 4; return tm }
	staggered := func() *sceneformat.TilemapDoc {
		tm := mergeFileTilemap("staggered")()
		tm.StaggerAxis, tm.StaggerIndex = "x", "odd"
		return tm
	}
	layered := func() *sceneformat.TilemapDoc {
		return &sceneformat.TilemapDoc{TileWidth: 16, TileHeight: 16, Width: 2, Height: 1, TilesetFile: "tiles/a.tileset.yaml", TileLayers: []sceneformat.TileLayerDoc{{Name: "ground", Rows: []string{"0 0"}}}}
	}
	streamed := func() *sceneformat.TilemapDoc {
		return &sceneformat.TilemapDoc{TileWidth: 16, TileHeight: 16, TilesetFile: "tiles/a.tileset.yaml", Chunks: &sceneformat.TilemapChunksDoc{Dir: "chunks", Size: 16}, TileLayers: []sceneformat.TileLayerDoc{{Name: "ground"}}}
	}
	return []mergeFieldCase{
		c("source", mergeSourceTilemap("maps/a.tmj", ""), func(tm *sceneformat.TilemapDoc) { tm.Source = "maps/b.tmj" }, func(tm *sceneformat.TilemapDoc) { tm.Source = "maps/c.tmj" }),
		c("level", mergeSourceTilemap("maps/w.ldtk", "A"), func(tm *sceneformat.TilemapDoc) { tm.Level = "B" }, func(tm *sceneformat.TilemapDoc) { tm.Level = "C" }),
		{field: "offsetX", base: mergeInlineTilemap,
			mine:   func(tm *sceneformat.TilemapDoc) { tm.OffsetX, tm.OffsetY = 1, 3 },
			theirs: func(tm *sceneformat.TilemapDoc) { tm.OffsetX, tm.Tileset = 2, "other" }},
		{field: "offsetY", base: mergeInlineTilemap,
			mine:   func(tm *sceneformat.TilemapDoc) { tm.OffsetY, tm.OffsetX = 1, 3 },
			theirs: func(tm *sceneformat.TilemapDoc) { tm.OffsetY, tm.Tileset = 2, "other" }},
		c("tileWidth", mergeInlineTilemap, func(tm *sceneformat.TilemapDoc) { tm.TileWidth = 32 }, func(tm *sceneformat.TilemapDoc) { tm.TileWidth = 8 }),
		c("tileHeight", mergeInlineTilemap, func(tm *sceneformat.TilemapDoc) { tm.TileHeight = 32 }, func(tm *sceneformat.TilemapDoc) { tm.TileHeight = 8 }),
		// A single grid's data holds width*height entries, so a width or height conflict comes with a data conflict.
		c("width", mergeInlineTilemap, func(tm *sceneformat.TilemapDoc) { tm.Width, tm.Data = 3, []int{0, 0, 0} }, func(tm *sceneformat.TilemapDoc) { tm.Width, tm.Data = 1, []int{0} }),
		c("height", mergeInlineTilemap, func(tm *sceneformat.TilemapDoc) { tm.Height, tm.Data = 2, []int{0, 0, 0, 0} }, func(tm *sceneformat.TilemapDoc) { tm.Height, tm.Data = 3, []int{0, 0, 0, 0, 0, 0} }),
		c("orientation", mergeFileTilemap(""), func(tm *sceneformat.TilemapDoc) { tm.Orientation = "isometric" }, func(tm *sceneformat.TilemapDoc) { tm.Orientation = "staggered" }),
		c("staggerAxis", staggered, func(tm *sceneformat.TilemapDoc) { tm.StaggerAxis = "y" }, func(tm *sceneformat.TilemapDoc) { tm.StaggerAxis = "" }),
		c("staggerIndex", staggered, func(tm *sceneformat.TilemapDoc) { tm.StaggerIndex = "even" }, func(tm *sceneformat.TilemapDoc) { tm.StaggerIndex = "" }),
		c("hexSideLength", hex, func(tm *sceneformat.TilemapDoc) { tm.HexSideLength = 6 }, func(tm *sceneformat.TilemapDoc) { tm.HexSideLength = 8 }),
		c("tileset", mergeInlineTilemap, func(tm *sceneformat.TilemapDoc) { tm.Tileset = "b" }, func(tm *sceneformat.TilemapDoc) { tm.Tileset = "c" }),
		c("tilesetFile", mergeFileTilemap(""), func(tm *sceneformat.TilemapDoc) { tm.TilesetFile = "tiles/b.tileset.yaml" }, func(tm *sceneformat.TilemapDoc) { tm.TilesetFile = "tiles/c.tileset.yaml" }),
		c("data", mergeInlineTilemap, func(tm *sceneformat.TilemapDoc) { tm.Data = []int{1, 0} }, func(tm *sceneformat.TilemapDoc) { tm.Data = []int{0, 2} }),
		c("chunks", streamed, func(tm *sceneformat.TilemapDoc) { tm.Chunks.Size = 32 }, func(tm *sceneformat.TilemapDoc) { tm.Chunks.Size = 8 }),
		c("tileLayers", layered, func(tm *sceneformat.TilemapDoc) { tm.TileLayers[0].Rows = []string{"1 0"} }, func(tm *sceneformat.TilemapDoc) { tm.TileLayers[0].Rows = []string{"0 2"} }),
	}
}

func mergeFieldsScene() *sceneformat.SceneDoc {
	return &sceneformat.SceneDoc{
		Version:       sceneformat.CurrentVersion,
		Name:          "level",
		VirtualWidth:  640,
		VirtualHeight: 360,
		Layers:        []sceneformat.LayerDoc{{Name: "world", Objects: []sceneformat.ObjectDoc{{ID: "crate"}}}},
	}
}

// resolveAllTheirs merges base, mine and theirs, resolves every conflict item to Theirs through BuildResultDoc and returns the result with the conflicted field paths of the items in scope.
func resolveAllTheirs(t *testing.T, base, mine, theirs *sceneformat.SceneDoc, scope string) (*sceneformat.SceneDoc, map[string]bool) {
	t.Helper()
	res, err := sceneformat.Merge(base, mine, theirs)
	if err != nil {
		t.Fatalf("Merge: %v", err)
	}
	items := groupMergeConflictItems(res, base, mine, theirs, MergeSideMeta{}, MergeSideMeta{})
	conflicted := map[string]bool{}
	for i := range items {
		if items[i].Scope != scope {
			t.Fatalf("conflict item %s has scope %q, want %q", items[i].ID, items[i].Scope, scope)
		}
		for _, c := range items[i].Conflicts {
			conflicted[c.Field] = true
		}
		items[i].Choice = MergeChoiceTheirs
	}
	s := &MergeConflictSession{BaseMergedDoc: res.Doc, MineDoc: mine, TheirsDoc: theirs, Conflicts: items}
	doc, err := s.BuildResultDoc()
	if err != nil {
		t.Fatalf("BuildResultDoc: %v", err)
	}
	return doc, conflicted
}

func mergeYAMLName(f reflect.StructField) string {
	name, _, _ := strings.Cut(f.Tag.Get("yaml"), ",")
	return name
}

// mergeThreeWay returns the struct value a merge of b, m and t should hold once every conflict at a path in conflicted is resolved to theirs: a conflicted field takes theirs, a *TilemapDoc present on all sides merges field by field, and any other field takes theirs when mine left it as base and mine otherwise. It also counts the fields only mine and only theirs changed.
func mergeThreeWay(b, m, t reflect.Value, conflicted map[string]bool, prefix string) (out reflect.Value, mineOnly, theirsOnly int) {
	out = reflect.New(m.Type()).Elem()
	tilemapType := reflect.TypeFor[*sceneformat.TilemapDoc]()
	for i := range m.NumField() {
		path := mergeYAMLName(m.Type().Field(i))
		if prefix != "" {
			path = prefix + "." + path
		}
		bf, mf, tf := b.Field(i), m.Field(i), t.Field(i)
		mineSame := reflect.DeepEqual(mf.Interface(), bf.Interface())
		theirsSame := reflect.DeepEqual(tf.Interface(), bf.Interface())
		switch {
		case conflicted[path]:
			out.Field(i).Set(tf)
		case bf.Type() == tilemapType && !bf.IsNil() && !mf.IsNil() && !tf.IsNil():
			v, mo, to := mergeThreeWay(bf.Elem(), mf.Elem(), tf.Elem(), conflicted, path)
			p := reflect.New(tilemapType.Elem())
			p.Elem().Set(v)
			out.Field(i).Set(p)
			mineOnly, theirsOnly = mineOnly+mo, theirsOnly+to
		case mineSame:
			out.Field(i).Set(tf)
			if !theirsSame {
				theirsOnly++
			}
		default:
			out.Field(i).Set(mf)
			if theirsSame {
				mineOnly++
			}
		}
	}
	return out, mineOnly, theirsOnly
}

// TestMergeTilemapFieldConflictsResolveToTheirs walks every TilemapDoc field by reflection and checks that a real Merge conflict on it, resolved to Theirs, takes theirs' value while both sides' edits to sibling fields survive.
func TestMergeTilemapFieldConflictsResolveToTheirs(t *testing.T) {
	cases := map[string]mergeFieldCase{}
	for _, c := range mergeTilemapFieldCases() {
		cases[c.field] = c
	}
	for _, f := range reflect.VisibleFields(reflect.TypeFor[sceneformat.TilemapDoc]()) {
		field := mergeYAMLName(f)
		if field == "ref" {
			// Top-level tilemaps cannot use ref; TestMergeLayerFieldConflictsResolveToTheirs covers it on a layer's tilemap.
			continue
		}
		c, ok := cases[field]
		if !ok {
			t.Errorf("no merge case for TilemapDoc field %s", field)
			continue
		}
		t.Run(field, func(t *testing.T) {
			docs := [3]*sceneformat.SceneDoc{}
			for i, edit := range []func(*sceneformat.TilemapDoc){nil, c.mine, c.theirs} {
				docs[i] = mergeFieldsScene()
				tm := c.base()
				if edit != nil {
					edit(tm)
				}
				docs[i].Tilemaps = map[string]*sceneformat.TilemapDoc{"m": tm}
			}
			got, conflicted := resolveAllTheirs(t, docs[0], docs[1], docs[2], "tilemap")
			if !conflicted[field] {
				t.Fatalf("conflicted fields = %v, want %s among them", conflicted, field)
			}
			want, mineOnly, theirsOnly := mergeThreeWay(reflect.ValueOf(*docs[0].Tilemaps["m"]), reflect.ValueOf(*docs[1].Tilemaps["m"]), reflect.ValueOf(*docs[2].Tilemaps["m"]), conflicted, "")
			if mineOnly == 0 || theirsOnly == 0 {
				t.Fatalf("case edits %d mine-only and %d theirs-only sibling fields, want at least one of each", mineOnly, theirsOnly)
			}
			if tm := got.Tilemaps["m"]; tm == nil || !reflect.DeepEqual(*tm, want.Interface()) {
				t.Errorf("tilemap = %+v, want %+v", tm, want.Interface())
			}
		})
	}
}

// mergeLayerValue sets the LayerDoc field v named field to the n-th (1 or 2) of two distinct valid values.
func mergeLayerValue(t *testing.T, v reflect.Value, field string, n int) {
	t.Helper()
	if v.Kind() == reflect.Pointer {
		p := reflect.New(v.Type().Elem())
		mergeLayerValue(t, p.Elem(), field, n)
		v.Set(p)
		return
	}
	switch v.Kind() {
	case reflect.String:
		vals := map[string][2]string{"space": {"world", "screen"}, "tint": {"#ff0000", "#00ff00"}}[field]
		if vals[0] == "" {
			t.Fatalf("no values for string field %s", field)
		}
		v.SetString(vals[n-1])
	case reflect.Int, reflect.Uint32:
		if v.Kind() == reflect.Int {
			v.SetInt(int64(n))
		} else {
			v.SetUint(uint64(n))
		}
	case reflect.Float32:
		v.SetFloat([]float64{0.5, 0.25}[n-1])
	case reflect.Bool:
		v.SetBool(n == 1)
	case reflect.Slice:
		v.Set(reflect.ValueOf([]string{[]string{"a", "b"}[n-1]}))
	default:
		t.Fatalf("no values for %s field %s", v.Type(), field)
	}
}

// TestMergeLayerFieldConflictsResolveToTheirs walks every LayerDoc field and every field of a layer's tilemap by reflection and checks that a real Merge conflict on it, resolved to Theirs, takes theirs' value while both sides' edits to sibling layer fields survive.
func TestMergeLayerFieldConflictsResolveToTheirs(t *testing.T) {
	type layerCase struct {
		field              string
		base, mine, theirs func(*sceneformat.LayerDoc)
		tilemaps           map[string]*sceneformat.TilemapDoc
	}
	var cases []layerCase
	for _, f := range reflect.VisibleFields(reflect.TypeFor[sceneformat.LayerDoc]()) {
		field := mergeYAMLName(f)
		switch {
		case field == "name" || field == "objects":
			// Merge matches layers by name and merges their objects as object conflicts.
			continue
		case f.Type.Kind() == reflect.Bool:
			// A bool changed on both sides away from base ends up equal, so it never conflicts.
			continue
		case field == "tilemap":
			cases = append(cases, layerCase{field: field,
				base:   func(l *sceneformat.LayerDoc) { l.Tilemap = mergeInlineTilemap() },
				mine:   func(l *sceneformat.LayerDoc) { l.Tilemap.OffsetX = 1 },
				theirs: func(l *sceneformat.LayerDoc) { l.Tilemap = nil },
			})
			for _, c := range mergeTilemapFieldCases() {
				cases = append(cases, layerCase{field: "tilemap." + c.field,
					base:   func(l *sceneformat.LayerDoc) { l.Tilemap = c.base() },
					mine:   func(l *sceneformat.LayerDoc) { c.mine(l.Tilemap) },
					theirs: func(l *sceneformat.LayerDoc) { c.theirs(l.Tilemap) },
				})
			}
			table := map[string]*sceneformat.TilemapDoc{"a": mergeInlineTilemap(), "b": mergeInlineTilemap(), "c": mergeInlineTilemap()}
			ref := func(r string) func(*sceneformat.LayerDoc) {
				return func(l *sceneformat.LayerDoc) { l.Tilemap = &sceneformat.TilemapDoc{Ref: r} }
			}
			cases = append(cases, layerCase{field: "tilemap.ref", base: ref("a"), mine: ref("b"), theirs: ref("c"), tilemaps: table})
		default:
			idx := f.Index
			set := func(n int) func(*sceneformat.LayerDoc) {
				return func(l *sceneformat.LayerDoc) {
					mergeLayerValue(t, reflect.ValueOf(l).Elem().FieldByIndex(idx), field, n)
				}
			}
			cases = append(cases, layerCase{field: field, base: func(*sceneformat.LayerDoc) {}, mine: set(1), theirs: set(2)})
		}
	}
	for _, c := range cases {
		t.Run(c.field, func(t *testing.T) {
			// Sibling edits: mine changes one layer field and theirs another, neither of them the field under test.
			mineSib := func(l *sceneformat.LayerDoc) { l.Rotation = 0.75 }
			theirsSib := func(l *sceneformat.LayerDoc) { l.AutoscrollX = 3 }
			if c.field == "rotation" || c.field == "autoscrollX" {
				mineSib = func(l *sceneformat.LayerDoc) { l.AutoscrollY = 2 }
				theirsSib = func(l *sceneformat.LayerDoc) { l.Order = 7 }
			}
			docs := [3]*sceneformat.SceneDoc{}
			for i, edits := range [][]func(*sceneformat.LayerDoc){{c.base}, {c.base, c.mine, mineSib}, {c.base, c.theirs, theirsSib}} {
				docs[i] = mergeFieldsScene()
				for _, edit := range edits {
					edit(&docs[i].Layers[0])
				}
				if c.tilemaps != nil {
					docs[i].Tilemaps = map[string]*sceneformat.TilemapDoc{}
					for k, tm := range c.tilemaps {
						docs[i].Tilemaps[k] = mergeCloneTilemapDoc(tm)
					}
				}
			}
			got, conflicted := resolveAllTheirs(t, docs[0], docs[1], docs[2], "layer")
			if !conflicted[c.field] {
				t.Fatalf("conflicted fields = %v, want %s among them", conflicted, c.field)
			}
			layer := func(d *sceneformat.SceneDoc) reflect.Value {
				l := cloneLayerDoc(&d.Layers[0])
				l.Objects = nil
				return reflect.ValueOf(l)
			}
			want, mineOnly, theirsOnly := mergeThreeWay(layer(docs[0]), layer(docs[1]), layer(docs[2]), conflicted, "")
			if mineOnly == 0 || theirsOnly == 0 {
				t.Fatalf("case edits %d mine-only and %d theirs-only sibling fields, want at least one of each", mineOnly, theirsOnly)
			}
			if i := slices.IndexFunc(got.Layers, func(l sceneformat.LayerDoc) bool { return l.Name == "world" }); i < 0 {
				t.Fatalf("result lost layer world")
			} else if g := layer(got).Interface(); !reflect.DeepEqual(g, want.Interface()) {
				t.Errorf("layer = %+v, want %+v", g, want.Interface())
			}
		})
	}
}

// TestApplyNonObjectResolutionUnknownPath checks that a conflict path no doc field matches, or an unknown scope, is an error rather than a silently kept "ours".
func TestApplyNonObjectResolutionUnknownPath(t *testing.T) {
	doc := mergeFieldsScene()
	doc.Tilemaps = map[string]*sceneformat.TilemapDoc{"m": mergeInlineTilemap()}
	doc.Connections = []sceneformat.ConnectionDoc{{From: "crate", Event: "open", To: "crate", Handler: "play"}}
	for _, item := range []MergeConflictItem{
		{Scope: "layer", Layer: "world", Conflicts: []sceneformat.MergeConflict{{Scope: "layer", Layer: "world", Field: "bogus"}}},
		{Scope: "layer", Layer: "world", Conflicts: []sceneformat.MergeConflict{{Scope: "layer", Layer: "world", Field: "tilemap.bogus"}}},
		{Scope: "tilemap", Target: "m", Conflicts: []sceneformat.MergeConflict{{Scope: "tilemap", Target: "m", Field: "bogus"}}},
		{Scope: "connection", Target: "crate.open -> crate.play", Conflicts: []sceneformat.MergeConflict{{Scope: "connection", Field: "bogus"}}},
		{Scope: "bogus", Target: "x"},
	} {
		item.Choice = MergeChoiceTheirs
		if err := applyNonObjectResolution(doc.Clone(), doc, doc, item); err == nil {
			t.Errorf("scope %s field %v: no error", item.Scope, item.Conflicts)
		}
	}
}
