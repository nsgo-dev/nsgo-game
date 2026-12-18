package scenemodel

import (
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/resource"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
)

// tintTestDrawable returns a drawable at n with one part of material m.
func tintTestDrawable(n *scene3d.Node, m Material) *Drawable {
	return &Drawable{Node: n, Parts: []Part{{Material: m}}}
}

func tintTestNode(t *testing.T, parent *scene3d.Node, name string, doc *sceneformat.ObjectDoc) *scene3d.Node {
	t.Helper()
	n := scene3d.NewNode(name)
	if doc != nil {
		n.UserData = doc
	}
	if parent != nil {
		if err := parent.AddChild(n); err != nil {
			t.Fatalf("AddChild(%q): %v", name, err)
		}
	}
	return n
}

func linearRGB(r, g, b float32) math3d.Vec3 {
	return math3d.Vec3{X: render3d.SRGBToLinearChannel(r), Y: render3d.SRGBToLinearChannel(g), Z: render3d.SRGBToLinearChannel(b)}
}

func baseColorXYZ(d *Drawable) math3d.Vec3 {
	u := drawUniform(d, &d.Parts[0], 0, 1)
	return math3d.Vec3{X: u.BaseColor.X, Y: u.BaseColor.Y, Z: u.BaseColor.Z}
}

func nearVec3(a, b math3d.Vec3) bool {
	const eps = 1e-6
	d := a.Sub(b)
	return d.X > -eps && d.X < eps && d.Y > -eps && d.Y < eps && d.Z > -eps && d.Z < eps
}

func TestDrawUniformUntintedKeepsMaterialColor(t *testing.T) {
	m := MaterialFromFile(&resource.Material{BaseColor: "#3366cc"})
	n := tintTestNode(t, nil, "plain", &sceneformat.ObjectDoc{ID: "plain"})
	if c := baseColorXYZ(tintTestDrawable(n, m)); c != m.BaseColor.XYZ() {
		t.Fatalf("untinted base color = %v, want the material's %v", c, m.BaseColor.XYZ())
	}
}

func TestDrawUniformTintMatchesMaterialBaseColor(t *testing.T) {
	white := MaterialFromFile(&resource.Material{BaseColor: "#ffffff"})
	colored := MaterialFromFile(&resource.Material{BaseColor: "#f2a93a"})
	n := tintTestNode(t, nil, "tinted", &sceneformat.ObjectDoc{ID: "tinted", Tint: "#f2a93a"})
	if got, want := baseColorXYZ(tintTestDrawable(n, white)), colored.BaseColor.XYZ(); got != want {
		t.Fatalf("white material tinted #f2a93a = %v, want the #f2a93a material's %v", got, want)
	}
}

func TestDrawUniformComposesModulateChain(t *testing.T) {
	white := MaterialFromFile(&resource.Material{BaseColor: "#ffffff"})
	root := tintTestNode(t, nil, "root", nil)
	group := tintTestNode(t, root, "group", &sceneformat.ObjectDoc{ID: "group", Modulate: "#ff8000", SelfModulate: "#0000ff", Tint: "#00ff00"})
	child := tintTestNode(t, group, "child", &sceneformat.ObjectDoc{ID: "child", Modulate: "#ffff00", SelfModulate: "#80ffff", Tint: "#ff00ff"})
	plain := tintTestNode(t, group, "plain", &sceneformat.ObjectDoc{ID: "plain"})
	modelNode := tintTestNode(t, child, "mesh", nil)

	// group: modulate #ff8000 x selfModulate #0000ff x tint #00ff00.
	if got, want := baseColorXYZ(tintTestDrawable(group, white)), linearRGB(0, 0, 0); !nearVec3(got, want) {
		t.Errorf("group base color = %v, want %v", got, want)
	}
	// plain inherits only the group's modulate, not its selfModulate or tint.
	if got, want := baseColorXYZ(tintTestDrawable(plain, white)), linearRGB(1, 128.0/255, 0); !nearVec3(got, want) {
		t.Errorf("plain child base color = %v, want the group's modulate %v", got, want)
	}
	// child: group modulate #ff8000 x own modulate #ffff00 x selfModulate #80ffff x tint #ff00ff.
	want := linearRGB(128.0/255, 0, 0)
	if got := baseColorXYZ(tintTestDrawable(child, white)); !nearVec3(got, want) {
		t.Errorf("child base color = %v, want %v", got, want)
	}
	// A node made for one of the child's model nodes takes the child's color.
	if got := baseColorXYZ(tintTestDrawable(modelNode, white)); !nearVec3(got, want) {
		t.Errorf("model node base color = %v, want its object's %v", got, want)
	}
}

func TestDrawUniformReadsLiveTint(t *testing.T) {
	white := MaterialFromFile(&resource.Material{BaseColor: "#ffffff"})
	doc := &sceneformat.ObjectDoc{ID: "box"}
	d := tintTestDrawable(tintTestNode(t, nil, "box", doc), white)
	if got := baseColorXYZ(d); got != white.BaseColor.XYZ() {
		t.Fatalf("untinted base color = %v, want %v", got, white.BaseColor.XYZ())
	}
	doc.Tint = "#ff0000"
	if got, want := baseColorXYZ(d), linearRGB(1, 0, 0); !nearVec3(got, want) {
		t.Fatalf("base color after writing Tint = %v, want %v", got, want)
	}
}
