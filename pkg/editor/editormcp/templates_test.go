package editormcp_test

import (
	"slices"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/editor"
	"github.com/nsgo-dev/nsgo-game/pkg/editor/editormcp"
)

// templates_list returns the Start Screen's templates and keeps only those that match every filter given.
func TestTemplatesListFilters(t *testing.T) {
	f := openFixture(t)
	f.ed.SetProjectTemplates([]editor.ProjectTemplate{
		{Name: "starter", Title: "Starter", Summary: "Tap to score", Dimension: "2d", Genre: "starter", Orientation: "landscape", Inputs: []string{"keyboard", "touch"}, PlayersMin: 1, PlayersMax: 1, Default: true},
		{Name: "racing3d", Title: "Racing", Summary: "Laps", Dimension: "3d", Genre: "racing", Orientation: "landscape", Inputs: []string{"keyboard", "gamepad"}, PlayersMin: 1, PlayersMax: 1},
		{Name: "coop2d", Title: "Co-op Room", Summary: "Rooms", Dimension: "2d", Genre: "co-op", Orientation: "landscape", Inputs: []string{"keyboard", "gamepad", "touch"}, PlayersMin: 1, PlayersMax: 4},
		{Name: "puzzle2d", Title: "Puzzle", Summary: "Lamps", Dimension: "2d", Genre: "puzzle", Orientation: "portrait", Inputs: []string{"touch"}, PlayersMin: 1, PlayersMax: 1},
	})
	s := editormcp.New(f.ed, editormcp.Options{})
	t.Cleanup(func() { _ = s.Close() })
	cs := connect(t, s, nil)

	names := func(args map[string]any) []string {
		t.Helper()
		res := call(t, cs, editormcp.ToolTemplatesList, args)
		if res.IsError {
			t.Fatalf("templates_list %v: %s", args, text(res))
		}
		var out editormcp.TemplatesList
		structured(t, res, &out)
		got := []string{}
		for _, tmpl := range out.Templates {
			got = append(got, tmpl.Name)
		}
		return got
	}
	for _, c := range []struct {
		args map[string]any
		want []string
	}{
		{map[string]any{}, []string{"starter", "racing3d", "coop2d", "puzzle2d"}},
		{map[string]any{"dimension": "3d"}, []string{"racing3d"}},
		{map[string]any{"genre": "puzzle"}, []string{"puzzle2d"}},
		{map[string]any{"orientation": "portrait"}, []string{"puzzle2d"}},
		{map[string]any{"input": "gamepad"}, []string{"racing3d", "coop2d"}},
		{map[string]any{"players": 3}, []string{"coop2d"}},
		{map[string]any{"dimension": "2d", "input": "touch", "orientation": "landscape"}, []string{"starter", "coop2d"}},
		{map[string]any{"genre": "rts"}, []string{}},
	} {
		if got := names(c.args); !slices.Equal(got, c.want) {
			t.Errorf("templates_list %v = %v, want %v", c.args, got, c.want)
		}
	}

	res := call(t, cs, editormcp.ToolTemplatesList, map[string]any{"genre": "puzzle"})
	var out editormcp.TemplatesList
	structured(t, res, &out)
	if len(out.Templates) != 1 || out.Templates[0].Title != "Puzzle" || out.Templates[0].Summary != "Lamps" || !slices.Equal(out.Templates[0].Inputs, []string{"touch"}) || out.Templates[0].PlayersMax != 1 {
		t.Errorf("templates_list puzzle = %+v", out.Templates)
	}
	if res := call(t, cs, editormcp.ToolTemplatesList, map[string]any{"genres": "puzzle"}); !res.IsError {
		t.Errorf("templates_list accepted an unknown argument: %s", text(res))
	}
}
