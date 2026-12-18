// Command clipinventory writes and checks a deterministic Markdown inventory for rigged glTF models.
package main

import (
	"bytes"
	"flag"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/nsgo-dev/nsgo-game/pkg/gltf"
)

type model struct {
	Path                            string
	Name                            string
	Meshes, Skins, Bones, Triangles int
	Clips                           []clip
}

type clip struct {
	Name     string
	Duration float64
}

func main() {
	var out string
	var check bool
	flag.StringVar(&out, "out", "README.md", "output Markdown file")
	flag.BoolVar(&check, "check", false, "fail if the output file is missing or differs from the generated inventory")
	flag.Parse()
	if flag.NArg() == 0 {
		fmt.Fprintln(os.Stderr, "clipinventory: pass one or more .gltf or .glb files")
		os.Exit(2)
	}
	models := make([]model, 0, flag.NArg())
	for _, p := range flag.Args() {
		m, err := readModel(p)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		models = append(models, m)
	}
	data := []byte(render(models))
	if check {
		if err := checkOutput(out, data); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		return
	}
	if err := os.WriteFile(out, data, 0o644); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func checkOutput(out string, want []byte) error {
	got, err := os.ReadFile(out)
	if err != nil {
		return fmt.Errorf("clipinventory: %s: %w", out, err)
	}
	if !bytes.Equal(got, want) {
		return fmt.Errorf("clipinventory: %s is stale; regenerate with `go run ./tools/clipinventory -out library/packs/cc0-adventurers/README.md library/packs/cc0-adventurers/knight.gltf library/packs/cc0-adventurers/mage.gltf`", out)
	}
	return nil
}

func render(models []model) string {
	models = append([]model(nil), models...)
	sort.Slice(models, func(i, j int) bool { return models[i].Name < models[j].Name })
	var b strings.Builder
	b.WriteString("# CC0 Adventurers\n\n")
	b.WriteString("<!-- Generated from the models by tools/clipinventory. DO NOT EDIT. -->\n\n")
	b.WriteString("Regenerate from the repository root with `go run ./tools/clipinventory -out library/packs/cc0-adventurers/README.md library/packs/cc0-adventurers/knight.gltf library/packs/cc0-adventurers/mage.gltf`.\n\n")
	b.WriteString("CC0-1.0 rigged low-poly character models (`knight.gltf` and `mage.gltf`) sharing a 12-bone humanoid skeleton (`Hips`, `Spine`, `Chest`, `Head`, `LeftUpperArm`, `LeftLowerArm`, `RightUpperArm`, `RightLowerArm`, `LeftUpperLeg`, `LeftLowerLeg`, `RightUpperLeg`, `RightLowerLeg`) and the twelve adventurer clips below. Each model includes an import sidecar (`*.gltf.import.yaml`) with per-clip loop settings and CC0-1.0 credits, and `adventurer.animgraph.yaml` wires all twelve clips into a locomotion state machine with Spine-masked one-shot attacks.\n\n")
	b.WriteString("## Inspecting and installing\n\n")
	b.WriteString("```sh\n")
	b.WriteString("go tool game library install cc0-adventurers\n")
	b.WriteString("go tool game check .\n")
	b.WriteString("go tool game credits\n")
	b.WriteString("```\n\n")
	for _, m := range models {
		fmt.Fprintf(&b, "## %s\n\n| Metric | Count |\n| --- | ---: |\n| Meshes | %d |\n| Skins | %d |\n| Bones | %d |\n| Triangles | %d |\n\n| Clip | Duration (s) |\n| --- | ---: |\n",
			m.Name, m.Meshes, m.Skins, m.Bones, m.Triangles)
		for _, c := range m.Clips {
			fmt.Fprintf(&b, "| `%s` | %.3f |\n", c.Name, c.Duration)
		}
		b.WriteString("\n")
	}
	return b.String()
}

func readModel(p string) (model, error) {
	abs, err := filepath.Abs(p)
	if err != nil {
		return model{}, fmt.Errorf("%s: %w", p, err)
	}
	return readModelFS(os.DirFS(filepath.Dir(abs)), filepath.Base(abs), p)
}

func readModelFS(fsys fs.FS, rel, displayPath string) (model, error) {
	doc, err := gltf.LoadFS(fsys, rel)
	if err != nil {
		return model{}, fmt.Errorf("%s: %w", displayPath, err)
	}
	m := model{
		Path:   displayPath,
		Name:   strings.TrimSuffix(filepath.Base(rel), filepath.Ext(rel)),
		Meshes: len(doc.Meshes),
		Skins:  len(doc.Skins),
	}
	for _, mesh := range doc.Meshes {
		for _, prim := range mesh.Primitives {
			m.Triangles += primitiveTriangles(prim)
		}
	}
	for _, s := range doc.Skins {
		m.Bones += len(s.Joints)
	}
	for _, a := range doc.Animations {
		if len(a.Channels) == 0 {
			return model{}, fmt.Errorf("%s: animation %q has no channels", displayPath, a.Name)
		}
		m.Clips = append(m.Clips, clip{Name: a.Name, Duration: float64(a.Duration)})
	}
	sort.Slice(m.Clips, func(i, j int) bool { return m.Clips[i].Name < m.Clips[j].Name })
	return m, nil
}

func primitiveTriangles(prim gltf.Primitive) int {
	n := len(prim.Indices)
	if n == 0 {
		n = len(prim.Positions)
	}
	switch prim.Mode {
	case gltf.ModeTriangles:
		return n / 3
	case gltf.ModeTriangleStrip, gltf.ModeTriangleFan:
		if n < 3 {
			return 0
		}
		return n - 2
	default:
		return 0
	}
}
