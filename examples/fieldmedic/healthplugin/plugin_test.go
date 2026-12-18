package healthplugin_test

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/nsgo-dev/nsgo-game/examples/fieldmedic/health"
	"github.com/nsgo-dev/nsgo-game/examples/fieldmedic/healthplugin"
	"github.com/nsgo-dev/nsgo-game/pkg/editor"
	"github.com/nsgo-dev/nsgo-game/pkg/editor/editormcp"
	"github.com/nsgo-dev/nsgo-game/pkg/gameplugin"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

func TestMain(m *testing.M) { nsgotest.Main(m) }

// copyProject copies Field Medic's game.yaml, nsgo.yaml and scenes into a temporary directory, so a test may save them, and returns it.
func copyProject(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	for _, name := range []string{"game.yaml", "nsgo.yaml", "scenes/ward.scene.yaml"} {
		data, err := os.ReadFile(filepath.Join("..", filepath.FromSlash(name)))
		if err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

// newEditor returns an editor with the health component and plugin on Field Medic's project, copied into a temporary directory.
func newEditor(t *testing.T) *editor.Editor {
	t.Helper()
	ed, err := editor.New(nil, sceneformat.AtlasMap{})
	if err != nil {
		t.Fatal(err)
	}
	if err := ed.SetComponentRegistry(health.Components()); err != nil {
		t.Fatal(err)
	}
	if err := ed.RegisterPlugin(healthplugin.Plugin()); err != nil {
		t.Fatal(err)
	}
	if err := ed.OpenProject(copyProject(t)); err != nil {
		t.Fatal(err)
	}
	return ed
}

func hp(ed *editor.Editor, id string) int {
	v, _ := ed.ComponentField(id, health.Name, health.FieldHP)
	n, _ := v.(int)
	return n
}

// fieldText returns the first text in v or the views under it: a text field's value.
func fieldText(v *nsgotest.View) string {
	if v.Text != "" {
		return v.Text
	}
	for _, c := range v.Children {
		if s := fieldText(c); s != "" {
			return s
		}
	}
	return ""
}

func TestPluginAddsTheWardPanelTheInspectorAndTheAdmitTool(t *testing.T) {
	p := healthplugin.Plugin()
	if p.Module != health.Module {
		t.Fatalf("Plugin().Module = %q, want %q", p.Module, health.Module)
	}
	if p.API != gameplugin.APIVersion {
		t.Fatalf("Plugin().API = %d, want %d", p.API, gameplugin.APIVersion)
	}
	ed := newEditor(t)
	if got := ed.ActivePlugins(); !reflect.DeepEqual(got, []string{healthplugin.Name}) {
		t.Fatalf("ActivePlugins = %v, want [health]", got)
	}
	if !ed.SelectObject("bram") {
		t.Fatal("no bram in the ward")
	}
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return editor.EditorView(cx, ed)
	}, nsgotest.Size(1400, 900))

	// The Ward panel docks right of the inspector and lists every patient.
	if !app.Exists("id:plugin-panel-health-ward") {
		t.Fatal("the Ward panel is not docked")
	}
	if got, want := app.Find("id:health-ward").Text, "ada 8/10\nbram 5/12\ncleo 9/10\ndov 4/8"; got != want {
		t.Fatalf("Ward panel = %q, want %q", got, want)
	}

	// The plugin's health.bar field drawer draws hp inside the generic health section while max keeps the generic numeric row.
	if app.Exists("id:inspector-plugin-health-health") {
		t.Fatal("health component unexpectedly replaced by a whole-component plugin inspector")
	}
	if !app.Exists("id:health-hp") || !app.Exists("id:health-bar") || !app.Exists("id:inspector-comp-health-max") {
		t.Fatal("the health component does not combine the health.bar drawer for hp with the generic row for max")
	}
	if got := fieldText(app.Find("id:health-hp")); got != "5" {
		t.Fatalf("hp field = %q, want 5", got)
	}
	if got := fieldText(app.Find("id:inspector-comp-health-max")); got != "12" {
		t.Fatalf("max field = %q, want 12", got)
	}
	if got := app.Find("id:health-bar").Text; got != "█████░░░░░ 5 of 12" {
		t.Fatalf("bar = %q", got)
	}
	stepsBefore := ed.History.Index()
	app.Clear("id:health-hp")
	app.Type("id:health-hp", "9")
	app.Submit("id:health-hp")
	app.Settle()
	if got := hp(ed, "bram"); got != 9 {
		t.Fatalf("bram after typing = %d hp, want 9", got)
	}
	if ed.History.Index() != stepsBefore+1 {
		t.Fatalf("health.bar edit pushed %d undo steps, want 1", ed.History.Index()-stepsBefore)
	}
	if got := app.Find("id:health-ward").Text; !strings.Contains(got, "bram 9/12") {
		t.Fatalf("Ward panel after the edit = %q", got)
	}

	// Heal All heals every patient in one step that one Undo takes back.
	undos := ed.History.Index()
	app.Press("id:health-heal-all")
	if got, want := app.Find("id:health-ward").Text, "ada 10/10\nbram 12/12\ncleo 10/10\ndov 8/8"; got != want {
		t.Fatalf("Ward panel after Heal All = %q, want %q", got, want)
	}
	if ed.History.Index() != undos+1 || ed.History.UndoLabel() != "Heal All" {
		t.Fatalf("Heal All added %d steps, labeled %q", ed.History.Index()-undos, ed.History.UndoLabel())
	}
	app.Post(func() { ed.Undo() })
	app.Settle()
	if got, want := app.Find("id:health-ward").Text, "ada 8/10\nbram 9/12\ncleo 9/10\ndov 4/8"; got != want {
		t.Fatalf("Ward panel after Undo = %q, want %q", got, want)
	}

	// The Admit tool places a patient where the viewport is pressed, on the ward's layer.
	app.Press("id:tool-health-admit")
	if plugin, id, ok := ed.PluginTool(); !ok || plugin != healthplugin.Name || id != "admit" {
		t.Fatalf("PluginTool = %q %q %v", plugin, id, ok)
	}
	app.PressAt("id:editor-viewport", core.Point{X: 120, Y: 80})
	ids := health.Objects(ed.Doc)
	if len(ids) != 5 {
		t.Fatalf("patients after Admit = %v", ids)
	}
	admitted, _, _ := ed.FindObject(ids[4])
	if wx, wy := ed.CanvasToWorld(120, 80); admitted.X != wx || admitted.Y != wy || hp(ed, admitted.ID) != healthplugin.AdmitHP {
		t.Fatalf("admitted %+v, want at (%v, %v) with %d hp", admitted, wx, wy, healthplugin.AdmitHP)
	}
	app.Post(func() { ed.Undo() })
	app.Settle()
	if got := health.Objects(ed.Doc); len(got) != 4 {
		t.Fatalf("Undo left the admitted patient: %v", got)
	}
}

func TestHealAllKeepsUnsetFieldsUnsetOnUndoAndSkipsHealthyPatients(t *testing.T) {
	ed := newEditor(t)
	before, err := ed.SaveYAML()
	if err != nil {
		t.Fatal(err)
	}
	if err := healthplugin.HealAll(ed); err != nil {
		t.Fatal(err)
	}
	if hp(ed, "ada") != 10 || hp(ed, "dov") != 8 {
		t.Fatalf("HealAll left ada %d, dov %d", hp(ed, "ada"), hp(ed, "dov"))
	}
	steps := ed.History.Index()
	if err := healthplugin.HealAll(ed); err != nil || ed.History.Index() != steps {
		t.Fatalf("HealAll of a healed ward = %v and %d new steps", err, ed.History.Index()-steps)
	}
	ed.Undo()
	after, err := ed.SaveYAML()
	if err != nil {
		t.Fatal(err)
	}
	if string(after) != string(before) {
		t.Fatalf("Undo of Heal All changed the scene:\n%s\nwant:\n%s", after, before)
	}
	ed.Redo()
	if hp(ed, "bram") != 12 {
		t.Fatalf("Redo left bram at %d", hp(ed, "bram"))
	}
}

func TestHealAllIsRefusedWhilePlaying(t *testing.T) {
	ed := newEditor(t)
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return editor.EditorView(cx, ed)
	}, nsgotest.Size(1400, 900))
	app.Press("id:toolbar-play")
	if !ed.Playing() {
		t.Fatal("Play did not start")
	}
	if !app.Find("id:health-heal-all").Props.Disabled {
		t.Fatal("Heal All is enabled while playing")
	}
	if err := healthplugin.HealAll(ed); err != editor.ErrPlaying {
		t.Fatalf("HealAll while playing = %v, want ErrPlaying", err)
	}
	app.Press("id:toolbar-play")
}

func TestBar(t *testing.T) {
	for _, c := range []struct {
		s    health.Stats
		want string
	}{
		{health.Stats{HP: 10, Max: 10}, "██████████"},
		{health.Stats{HP: 1, Max: 10}, "█░░░░░░░░░"},
		{health.Stats{HP: 1, Max: 99}, "█░░░░░░░░░"},
		{health.Stats{HP: 0, Max: 10}, "░░░░░░░░░░"},
		{health.Stats{HP: 5, Max: 0}, "░░░░░░░░░░"},
	} {
		if got := healthplugin.Bar(c.s); got != c.want {
			t.Errorf("Bar(%+v) = %q, want %q", c.s, got, c.want)
		}
	}
}

func TestSummaryOfAWardWithoutPatients(t *testing.T) {
	ed, err := editor.New(&sceneformat.SceneDoc{Version: sceneformat.CurrentVersion, Layers: []sceneformat.LayerDoc{{Name: "a"}}}, sceneformat.AtlasMap{})
	if err != nil {
		t.Fatal(err)
	}
	if got := healthplugin.Summary(ed); got != "No patients" {
		t.Fatalf("Summary = %q", got)
	}
}

// wardEditor returns an editor with the health component on a one-layer scene of objects, with no project.
func wardEditor(t *testing.T, objects ...sceneformat.ObjectDoc) *editor.Editor {
	t.Helper()
	doc := &sceneformat.SceneDoc{Version: sceneformat.CurrentVersion, VirtualWidth: 320, VirtualHeight: 180, Layers: []sceneformat.LayerDoc{{Name: "patients", Objects: objects}}}
	ed, err := editor.New(doc, sceneformat.AtlasMap{})
	if err != nil {
		t.Fatal(err)
	}
	if err := ed.SetComponentRegistry(health.Components()); err != nil {
		t.Fatal(err)
	}
	return ed
}

func TestSummaryAndHealAllSeePatientsAsTheGameDoes(t *testing.T) {
	ed := wardEditor(t,
		sceneformat.ObjectDoc{ID: "ada", Components: map[string]any{health.Name: map[string]any{"hp": 12, "max": 10}}},
		sceneformat.ObjectDoc{ID: "bed", Children: []sceneformat.ObjectDoc{{ID: "kid", Components: map[string]any{health.Name: map[string]any{"hp": 1}}}}},
		sceneformat.ObjectDoc{ID: "bo", Components: map[string]any{health.Name: map[string]any{"hp": 2}}},
	)
	// A nested child is not a patient, and hp above max reads as max, as health.Read gives the game.
	if got, want := healthplugin.Summary(ed), "ada 10/10\nbo 2/10"; got != want {
		t.Fatalf("Summary = %q, want %q", got, want)
	}
	before, err := ed.SaveYAML()
	if err != nil {
		t.Fatal(err)
	}
	if err := healthplugin.HealAll(ed); err != nil {
		t.Fatal(err)
	}
	if got, want := healthplugin.Summary(ed), "ada 10/10\nbo 10/10"; got != want {
		t.Fatalf("Summary after Heal All = %q, want %q", got, want)
	}
	if got := ed.Doc.Layers[0].Objects[0].Components[health.Name].(map[string]any)["hp"]; got != 12 {
		t.Fatalf("Heal All rewrote ada's hp to %v; a capped patient is already healed", got)
	}
	if got := ed.Doc.Layers[0].Objects[1].Children[0].Components[health.Name].(map[string]any)["hp"]; got != 1 {
		t.Fatalf("Heal All changed the nested child's hp to %v", got)
	}
	ed.Undo()
	after, err := ed.SaveYAML()
	if err != nil {
		t.Fatal(err)
	}
	if string(after) != string(before) {
		t.Fatalf("Undo of Heal All changed the scene:\n%s\nwant:\n%s", after, before)
	}
}

func TestInspectorFieldsHoldTypedValuesToTheComponentsBounds(t *testing.T) {
	ed := newEditor(t)
	ed.SelectObject("bram")
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return editor.EditorView(cx, ed)
	}, nsgotest.Size(1400, 900))
	for _, c := range []struct {
		id, field, typed string
		want             int
	}{
		{"id:inspector-comp-health-max", health.FieldMax, "150", health.Limit},
		{"id:inspector-comp-health-max", health.FieldMax, "0", 1},
		{"id:health-hp", health.FieldHP, "-3", 0},
	} {
		app.Clear(c.id)
		app.Type(c.id, c.typed)
		app.Submit(c.id)
		app.Settle()
		v, _ := ed.ComponentField("bram", health.Name, c.field)
		if v != c.want {
			t.Errorf("typing %s into %s set %v, want %d", c.typed, c.field, v, c.want)
		}
	}
}

// outlines returns the closed four-corner paths in d, each as its corners in drawing order, leaving out the outline the editor draws around the scene camera's frame.
func outlines(ed *editor.Editor, d *core.Drawing) [][4][2]float32 {
	vw, vh := ed.ViewportSize()
	var frame [4][2]float32
	for k, c := range [4][2]float32{{0, 0}, {vw, 0}, {vw, vh}, {0, vh}} {
		x, y := ed.ScreenToCanvas(c[0], c[1])
		frame[k] = [2]float32{x, y}
	}
	var out [][4][2]float32
	for i := 0; i+5 < len(d.Ops); i++ {
		ops := d.Ops[i : i+6]
		if ops[0].Kind != core.DrawMoveTo || ops[1].Kind != core.DrawLineTo || ops[2].Kind != core.DrawLineTo || ops[3].Kind != core.DrawLineTo || ops[4].Kind != core.DrawClosePath || ops[5].Kind != core.DrawStroke {
			continue
		}
		var q [4][2]float32
		for k := range q {
			q[k] = [2]float32{ops[k].X, ops[k].Y}
		}
		if q != frame {
			out = append(out, q)
		}
	}
	return out
}

func TestAdmitOutlinesPatientsWhereTheCameraShowsThem(t *testing.T) {
	ed := newEditor(t)
	zoom := float32(2)
	ed.Doc.Camera = &sceneformat.CameraDoc{X: 128, Y: 90, Zoom: &zoom}
	size := core.Size{Width: 320, Height: 180}

	d := &core.Drawing{}
	ed.DrawViewport(d, size)
	if got := outlines(ed, d); len(got) != 0 {
		t.Fatalf("outlines drawn with the Admit tool inactive: %v", got)
	}

	if err := ed.SetPluginTool(healthplugin.Name, "admit"); err != nil {
		t.Fatal(err)
	}
	d = &core.Drawing{}
	ed.DrawViewport(d, size)
	got := outlines(ed, d)
	ids := health.Objects(ed.Doc)
	if len(got) != len(ids) {
		t.Fatalf("drew %d outlines for %d patients", len(got), len(ids))
	}
	// The camera centers (128, 90) in the 320x180 viewport at twice the size, so a world point p lands at (160, 90) + 2*(p - (128, 90)).
	const h = healthplugin.OutlineHalf
	for i, id := range ids {
		o, _, _ := ed.FindObject(id)
		cx, cy := 160+2*(o.X-128), 90+2*(o.Y-90)
		want := [4][2]float32{{cx - 2*h, cy - 2*h}, {cx + 2*h, cy - 2*h}, {cx + 2*h, cy + 2*h}, {cx - 2*h, cy + 2*h}}
		if got[i] != want {
			t.Errorf("%s outlined at %v, want %v", id, got[i], want)
		}
	}
}

func TestHealAllToolThroughMCPServer(t *testing.T) {
	ed := newEditor(t)
	ctx := context.Background()
	var srv *editormcp.Server
	ed.RunHeadless(func() {
		srv = editormcp.New(ed, editormcp.Options{})
	})
	t.Cleanup(func() {
		ed.RunHeadless(func() { _ = srv.Close() })
	})

	serverTransport, clientTransport := mcp.NewInMemoryTransports()
	if _, err := srv.Connect(ctx, serverTransport); err != nil {
		t.Fatal(err)
	}
	client := mcp.NewClient(&mcp.Implementation{Name: "fieldmedic-test", Version: "1.0.0"}, nil)
	cs, err := client.Connect(ctx, clientTransport, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cs.Close() })

	const toolName = "plugin.health.heal_all"
	hasTool := func() (*mcp.Tool, bool) {
		t.Helper()
		list, err := cs.ListTools(ctx, nil)
		if err != nil {
			t.Fatal(err)
		}
		for _, tool := range list.Tools {
			if tool.Name == toolName {
				return tool, true
			}
		}
		return nil, false
	}

	tool, ok := hasTool()
	if !ok {
		t.Fatalf("expected %s to be listed while health plugin is active", toolName)
	}
	if tool.Title != "Heal All" {
		t.Fatalf("tool.Title = %q, want %q", tool.Title, "Heal All")
	}

	var undos int
	ed.RunHeadless(func() { undos = ed.History.Index() })
	res, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: toolName, Arguments: map[string]any{}})
	if err != nil {
		t.Fatalf("CallTool(%s): %v", toolName, err)
	}
	if res.IsError {
		t.Fatalf("CallTool(%s) returned error result: %+v", toolName, res.Content)
	}
	var gotSummary, undoLabel string
	var afterUndos int
	ed.RunHeadless(func() {
		gotSummary = healthplugin.Summary(ed)
		afterUndos = ed.History.Index()
		undoLabel = ed.History.UndoLabel()
	})
	if want := "ada 10/10\nbram 12/12\ncleo 10/10\ndov 8/8"; gotSummary != want {
		t.Fatalf("Summary after %s = %q, want %q", toolName, gotSummary, want)
	}
	if afterUndos != undos+1 || undoLabel != "Heal All" {
		t.Fatalf("history steps = %d label %q, want +1 %q", afterUndos-undos, undoLabel, "Heal All")
	}

	// Turning the plugin off removes the tool; Undo brings it back.
	ed.RunHeadless(func() {
		if err := ed.SetPluginEnabled(healthplugin.Name, false); err != nil {
			t.Fatal(err)
		}
	})
	if _, ok := hasTool(); ok {
		t.Fatalf("expected %s to disappear when health plugin turns off", toolName)
	}
	ed.RunHeadless(func() { ed.Undo() })
	if _, ok := hasTool(); !ok {
		t.Fatalf("expected %s to reappear after Undo turns health plugin back on", toolName)
	}
}

func TestHealObjectContextMenuAndMCPTool(t *testing.T) {
	ed := newEditor(t)
	if _, err := ed.PlaceObject("patients", sceneformat.ObjectDoc{
		ID:   "bench",
		Name: "Bench",
		X:    20,
		Y:    20,
	}); err != nil {
		t.Fatal(err)
	}
	ed.ClearSelection()
	ed.History.Clear()

	before, err := ed.SaveYAML()
	if err != nil {
		t.Fatal(err)
	}

	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return editor.EditorView(cx, ed)
	}, nsgotest.Size(1400, 900), nsgotest.Environment(core.Environment{OS: core.OSMacOS, Idiom: core.IdiomDesktop}))

	// 1. Object without health omits Heal.
	app.RightClick("id:scene-tree-row-bench")
	if app.Exists("id:context-menu-plugin-health-heal") {
		t.Fatal("object without health should omit Heal context menu item")
	}
	app.Key("escape")
	if app.Exists("id:scene-tree-copy-bench") {
		t.Fatal("bench context menu stayed open after Escape")
	}

	// 2. Patient with health shows Heal, heals to max in one step, and ONE Undo restores byte-for-byte.
	app.RightClick("id:scene-tree-row-bram")
	if !app.Exists("id:context-menu-plugin-health-heal") {
		t.Fatal("patient bram missing context-menu-plugin-health-heal item")
	}
	if got := fieldText(app.Find("id:context-menu-plugin-health-heal")); got != "Heal" {
		t.Fatalf("Heal item text = %q, want Heal", got)
	}
	app.Press("id:context-menu-plugin-health-heal")
	app.Settle()
	if got := hp(ed, "bram"); got != 12 {
		t.Fatalf("bram hp after Heal = %d, want 12 (status=%q)", got, ed.Status)
	}
	app.Key("meta+z")
	afterUndo, err := ed.SaveYAML()
	if err != nil {
		t.Fatal(err)
	}
	if string(afterUndo) != string(before) {
		t.Fatalf("ONE Undo did not restore scene:\n%s\nwant:\n%s", afterUndo, before)
	}

	// 3. MCP tool plugin.health.heal heals ada and refuses bench (without health).
	edMCP := newEditor(t)
	if _, err := edMCP.PlaceObject("patients", sceneformat.ObjectDoc{
		ID:   "bench",
		Name: "Bench",
		X:    20,
		Y:    20,
	}); err != nil {
		t.Fatal(err)
	}
	edMCP.History.Clear()

	ctx := context.Background()
	var srv *editormcp.Server
	edMCP.RunHeadless(func() {
		srv = editormcp.New(edMCP, editormcp.Options{})
	})
	t.Cleanup(func() {
		edMCP.RunHeadless(func() { _ = srv.Close() })
	})
	serverTransport, clientTransport := mcp.NewInMemoryTransports()
	if _, err := srv.Connect(ctx, serverTransport); err != nil {
		t.Fatal(err)
	}
	client := mcp.NewClient(&mcp.Implementation{Name: "fieldmedic-heal-test", Version: "1.0.0"}, nil)
	cs, err := client.Connect(ctx, clientTransport, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cs.Close() })

	res, err := cs.CallTool(ctx, &mcp.CallToolParams{
		Name:      "plugin.health.heal",
		Arguments: map[string]any{"id": "bench"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if !res.IsError {
		t.Fatal("expected plugin.health.heal on bench without health to fail")
	}

	res, err = cs.CallTool(ctx, &mcp.CallToolParams{
		Name:      "plugin.health.heal",
		Arguments: map[string]any{"id": "ada"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if res.IsError {
		var msg string
		if len(res.Content) > 0 {
			if tc, ok := res.Content[0].(*mcp.TextContent); ok {
				msg = tc.Text
			}
		}
		t.Fatalf("plugin.health.heal on ada returned error: %q (%+v)", msg, res.Content)
	}
	edMCP.RunHeadless(func() {
		if got := hp(edMCP, "ada"); got != 10 {
			t.Errorf("ada hp after MCP heal = %d, want 10", got)
		}
		edMCP.Undo()
		if got := hp(edMCP, "ada"); got != 8 {
			t.Errorf("ada hp after Undo = %d, want 8", got)
		}
	})
}

func TestWardRosterImporterAndPreview(t *testing.T) {
	ed := newEditor(t)
	root := filepath.Dir(ed.ProjectPath)
	if err := os.MkdirAll(filepath.Join(root, "rosters"), 0o755); err != nil {
		t.Fatal(err)
	}
	csvPath := filepath.Join(root, "rosters", "night.ward.csv")
	if err := os.WriteFile(csvPath, []byte("id,hp,max\nada,10,10\nbram,5,\n\"c: #1\",3,4\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	if kind := ed.AssetImportKind("rosters/night.ward.csv"); kind != editor.AssetImportPlugin {
		t.Fatalf("AssetImportKind = %q, want %q", kind, editor.AssetImportPlugin)
	}
	if err := ed.SetPluginImportSetting("rosters/night.ward.csv", "defaultMax", 14); err != nil {
		t.Fatalf("SetPluginImportSetting defaultMax: %v", err)
	}
	if err := ed.SetPluginImportSetting("rosters/night.ward.csv", "includeHealthy", false); err != nil {
		t.Fatalf("SetPluginImportSetting includeHealthy: %v", err)
	}

	res, err := ed.RunAssetImporter(context.Background(), "rosters/night.ward.csv")
	if err != nil {
		t.Fatalf("RunAssetImporter: %v", err)
	}
	if !reflect.DeepEqual(res.Outputs, []string{"rosters/night.roster.yaml"}) {
		t.Fatalf("Outputs = %v", res.Outputs)
	}
	outBytes, err := os.ReadFile(filepath.Join(root, "rosters", "night.roster.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	want := "version: 1\npatients:\n  - id: bram\n    hp: 5\n    max: 14\n  - id: 'c: #1'\n    hp: 3\n    max: 4\n"
	if string(outBytes) != want {
		t.Fatalf("roster output =\n%s\nwant\n%s", outBytes, want)
	}

	d := &core.Drawing{}
	if !ed.DrawAssetPreview(d, "rosters/night.ward.csv", 64, 64) || len(d.Ops) == 0 {
		t.Fatalf("DrawAssetPreview did not draw medical cross (ops=%d)", len(d.Ops))
	}
	if ed.DrawAssetPreview(&core.Drawing{}, "rosters/night.ward.csv", 4, 4) {
		t.Fatal("DrawAssetPreview should return false for tiny preview to trigger fallback")
	}
}
