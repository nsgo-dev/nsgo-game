package sceneformat_test

import (
	"bytes"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
)

// hlodScene is a version 4 scene with an HLOD proxy and two objects it replaces, with extra YAML appended to the proxy's and the first child's visibilityRange.
func hlodScene(proxyExtra, childExtra string) []byte {
	return []byte(`version: 4
layers:
  - name: world
    objects:
      - id: proxy
        mesh: box
        visibilityRange:
          begin: 20
          beginMargin: 4
          fade: dependencies
` + proxyExtra + `      - id: house_a
        mesh: box
        x: -3
        visibilityRange:
          fade: dependencies
          parent: proxy
` + childExtra + `      - id: house_b
        mesh: box
        x: 3
        visibilityRange:
          fade: dependencies
          parent: proxy
`)
}

func TestVisibilityRangeParentRoundTrip(t *testing.T) {
	data := hlodScene("", "")
	doc, err := sceneformat.Parse(data)
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if got := doc.Layers[0].Objects[1].VisibilityRange.Parent; got != "proxy" {
		t.Fatalf("parent = %q, want proxy", got)
	}
	out, err := sceneformat.Encode(doc)
	if err != nil {
		t.Fatalf("Encode: %v", err)
	}
	if !strings.Contains(string(out), "parent: proxy") {
		t.Fatalf("encoded scene lost parent:\n%s", out)
	}
	doc2, err := sceneformat.Parse(out)
	if err != nil {
		t.Fatalf("Parse(Encode): %v", err)
	}
	out2, err := sceneformat.Encode(doc2)
	if err != nil {
		t.Fatalf("Encode 2: %v", err)
	}
	if !bytes.Equal(out, out2) {
		t.Fatalf("round trip not byte-identical:\n%s\n---\n%s", out, out2)
	}
	if c := doc.Layers[0].Objects[1].VisibilityRange.Clone(); c.Parent != "proxy" {
		t.Fatalf("Clone dropped parent: %+v", c)
	}
}

func TestVisibilityRangeParentValidation(t *testing.T) {
	for _, tc := range []struct {
		name string
		data []byte
		want string
	}{
		{"child fade self", []byte(strings.Replace(string(hlodScene("", "")), "          fade: dependencies\n          parent: proxy\n", "          fade: self\n          parent: proxy\n", 1)), `parent "proxy" needs fade "dependencies"`},
		{"child end", hlodScene("", "          end: 30\n"), `end cannot be set with parent "proxy"`},
		{"child endMargin", hlodScene("", "          endMargin: 2\n"), `endMargin cannot be set with parent "proxy"`},
		{"parent itself", []byte(strings.Replace(string(hlodScene("", "")), "parent: proxy", "parent: house_a", 1)), "parent cannot be the object itself"},
		{"unknown parent", []byte(strings.Replace(string(hlodScene("", "")), "parent: proxy", "parent: ghost", 1)), `parent "ghost" names no object of the scene`},
		{"parent fade self", []byte(strings.Replace(string(hlodScene("", "")), "          beginMargin: 4\n          fade: dependencies\n", "          beginMargin: 4\n          fade: self\n", 1)), `parent "proxy" needs a visibilityRange with fade "dependencies" and begin above 0`},
		{"parent begin 0", []byte(strings.Replace(string(hlodScene("", "")), "          begin: 20\n", "", 1)), `parent "proxy" needs a visibilityRange with fade "dependencies" and begin above 0`},
		{"child begin past band", hlodScene("", "          begin: 25\n"), `begin 25 must be <= 24, the end of parent "proxy"'s begin band`},
		{"cycle", hlodScene("          parent: house_a\n", "          begin: 22\n          beginMargin: 4\n"), `parent "house_a" leads back to "proxy"`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := sceneformat.Parse(tc.data)
			if err == nil {
				t.Fatalf("Parse succeeded, want error containing %q", tc.want)
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error = %q, want substring %q", err, tc.want)
			}
		})
	}
	if _, err := sceneformat.Parse(hlodScene("", "          begin: 2\n          beginMargin: 1\n")); err != nil {
		t.Fatalf("child with its own begin band: %v", err)
	}
	if _, err := sceneformat.Parse(hlodScene("          end: 400\n          endMargin: 10\n", "")); err != nil {
		t.Fatalf("parent with an end band: %v", err)
	}
}

func TestVisibilityRangeParentPrefixedWhenInstanced(t *testing.T) {
	cell, err := sceneformat.Parse(hlodScene("", ""))
	if err != nil {
		t.Fatal(err)
	}
	host := &sceneformat.SceneDoc{Version: 4, Layers: []sceneformat.LayerDoc{{Name: "world", Objects: []sceneformat.ObjectDoc{
		{ID: "cell_0", Scene: "cell.scene.yaml"},
		{ID: "cell_1", Scene: "cell.scene.yaml", X: 50},
	}}}}
	resolved, err := sceneformat.Resolve(host, smokeMapScenes{"cell.scene.yaml": cell})
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	for i, prefix := range []string{"cell_0", "cell_1"} {
		kids := resolved.Layers[0].Objects[i].Children
		for _, k := range kids[1:] {
			if got := k.VisibilityRange.Parent; got != prefix+"/proxy" {
				t.Fatalf("%s parent = %q, want %s/proxy", k.ID, got, prefix)
			}
		}
	}
	if cell.Layers[0].Objects[1].VisibilityRange.Parent != "proxy" {
		t.Fatal("Resolve rewrote the instanced scene's own parent")
	}
	if err := sceneformat.Validate(resolved); err != nil {
		t.Fatalf("Validate(resolved): %v", err)
	}
}

func TestVisibilityRangeParentMerge(t *testing.T) {
	base, err := sceneformat.Parse(hlodScene("", ""))
	if err != nil {
		t.Fatal(err)
	}
	ours, err := sceneformat.Parse(hlodScene("", "          begin: 2\n"))
	if err != nil {
		t.Fatal(err)
	}
	// Theirs adds a second proxy and moves house_a under it.
	theirsData := strings.Replace(string(hlodScene("", "")), "      - id: house_a\n", `      - id: proxy_2
        mesh: box
        visibilityRange:
          begin: 30
          fade: dependencies
      - id: house_a
`, 1)
	theirsData = strings.Replace(theirsData, "parent: proxy\n", "parent: proxy_2\n", 1)
	theirs, err := sceneformat.Parse([]byte(theirsData))
	if err != nil {
		t.Fatal(err)
	}
	res, err := sceneformat.Merge(base, ours, theirs)
	if err != nil {
		t.Fatalf("Merge: %v", err)
	}
	if len(res.Conflicts) != 0 {
		t.Fatalf("conflicts: %+v", res.Conflicts)
	}
	var vr *sceneformat.VisibilityRangeDoc
	sceneformat.WalkObjects(res.Doc.Layers[0].Objects, func(o, _ *sceneformat.ObjectDoc) bool {
		if o.ID == "house_a" {
			vr = o.VisibilityRange
		}
		return true
	})
	if vr == nil || vr.Parent != "proxy_2" || vr.Begin != 2 {
		t.Fatalf("merged house_a visibilityRange = %+v, want parent proxy_2 and begin 2", vr)
	}
}
