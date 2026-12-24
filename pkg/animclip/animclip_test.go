package animclip_test

import (
	"math"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/animclip"
	"github.com/nsgo-dev/nsgo-game/pkg/resource"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/sprite"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

func TestMain(m *testing.M) { nsgotest.Main(m) }

func bodyRegistry(t testing.TB) *sceneformat.ComponentRegistry {
	t.Helper()
	reg := sceneformat.NewComponentRegistry()
	if err := reg.Register(sceneformat.ComponentType{
		Name: "body",
		Fields: []sceneformat.Field{
			{Name: "solid", Kind: sceneformat.FieldBool, Default: true},
			{Name: "speed", Kind: sceneformat.FieldFloat, Default: 32.0, Min: sceneformat.Float64(0), Max: sceneformat.Float64(100), Doc: "Top speed."},
			{Name: "layer", Kind: sceneformat.FieldInt, Default: 1, Min: sceneformat.Float64(0), Max: sceneformat.Float64(31)},
			{Name: "tag", Kind: sceneformat.FieldString},
		},
	}); err != nil {
		t.Fatal(err)
	}
	return reg
}

func TestLookup(t *testing.T) {
	reg := bodyRegistry(t)
	for _, name := range []string{"x", "alpha", "flipX", "scaleZ"} {
		p, err := animclip.Lookup(reg, name)
		if err != nil || p.Name != name || p.IsComponent() {
			t.Fatalf("Lookup(%q) = %+v, %v", name, p, err)
		}
	}
	p, err := animclip.Lookup(reg, "body.speed")
	if err != nil || p.Component != "body" || p.Field != "speed" || p.Kind != animclip.KindFloat || *p.Min != 0 || *p.Max != 100 || p.Doc != "Top speed." {
		t.Fatalf("Lookup(body.speed) = %+v, %v", p, err)
	}
	if p, err := animclip.Lookup(reg, "body.layer"); err != nil || p.Kind != animclip.KindInt {
		t.Fatalf("Lookup(body.layer) = %+v, %v", p, err)
	}
	if p, err := animclip.Lookup(reg, "body.solid"); err != nil || p.Kind != animclip.KindBool {
		t.Fatalf("Lookup(body.solid) = %+v, %v", p, err)
	}
	for name, want := range map[string]string{
		"z":           "not an object property",
		"body.tag":    "string field",
		"body.sped":   "no field",
		"wheel.speed": "not registered",
	} {
		if _, err := animclip.Lookup(reg, name); err == nil || !strings.Contains(err.Error(), want) {
			t.Fatalf("Lookup(%q) err = %v, want %q", name, err, want)
		}
	}
	if _, err := animclip.Lookup(nil, "body.speed"); err == nil || !strings.Contains(err.Error(), "registry") {
		t.Fatalf("Lookup without a registry err = %v", err)
	}
}

func TestPropertiesListsObjectFieldsThenKeyableComponentFields(t *testing.T) {
	var names []string
	for _, p := range animclip.Properties(bodyRegistry(t)) {
		names = append(names, p.Name)
	}
	objects := len(animclip.ObjectProperties())
	if names[0] != "x" || len(names) != objects+3 {
		t.Fatalf("Properties = %v", names)
	}
	if got := names[objects:]; !slices.Equal(got, []string{"body.solid", "body.speed", "body.layer"}) {
		t.Fatalf("component properties = %v", got)
	}
	if got := len(animclip.Properties(nil)); got != objects {
		t.Fatalf("Properties(nil) has %d, want %d", got, objects)
	}
}

func TestConvertAndCheckValue(t *testing.T) {
	reg := bodyRegistry(t)
	speed, _ := animclip.Lookup(reg, "body.speed")
	layer, _ := animclip.Lookup(reg, "body.layer")
	solid, _ := animclip.Lookup(reg, "body.solid")
	cases := []struct {
		p    animclip.Property
		in   float64
		want float64
	}{
		{speed, 50.5, 50.5}, {speed, -3, 0}, {speed, 120, 100},
		{layer, 2.5, 3}, {layer, 2.49, 2}, {layer, 40, 31},
		{solid, 0.5, 1}, {solid, 0.49, 0},
	}
	for _, c := range cases {
		if got := c.p.Convert(c.in); got != c.want {
			t.Fatalf("%s.Convert(%v) = %v, want %v", c.p.Name, c.in, got, c.want)
		}
	}
	for _, bad := range []struct {
		p    animclip.Property
		v    float64
		want string
	}{
		{solid, 0.5, "0 or 1"}, {layer, 1.5, "whole"}, {speed, 101, "maximum"}, {speed, -1, "minimum"}, {speed, math.Inf(1), "finite"},
	} {
		if err := bad.p.CheckValue(bad.v); err == nil || !strings.Contains(err.Error(), bad.want) {
			t.Fatalf("%s.CheckValue(%v) = %v, want %q", bad.p.Name, bad.v, err, bad.want)
		}
	}

	// An int field without a range still refuses a key a Go int cannot hold, which would convert differently on each platform.
	unbounded := sceneformat.NewComponentRegistry()
	unbounded.MustRegister(sceneformat.ComponentType{Name: "score", Fields: []sceneformat.Field{{Name: "points", Kind: sceneformat.FieldInt}}})
	points, err := animclip.Lookup(unbounded, "score.points")
	if err != nil {
		t.Fatalf("Lookup score.points: %v", err)
	}
	for _, v := range []float64{1e20, -1e20, -float64(math.MinInt)} {
		if err := points.CheckValue(v); err == nil || !strings.Contains(err.Error(), "Go int") {
			t.Fatalf("points.CheckValue(%v) = %v, want a Go int range error", v, err)
		}
	}
	if err := points.CheckValue(float64(math.MinInt)); err != nil {
		t.Fatalf("points.CheckValue(MinInt) = %v", err)
	}
	if err := animclip.Check(&resource.Animation{Header: resource.NewHeader(resource.KindAnimation), Length: 1, Tracks: []resource.Track{{Property: "score.points", Keys: []resource.Key{{Time: 0, Value: 1e20}}}}}, unbounded); err == nil || !strings.Contains(err.Error(), "Go int") {
		t.Fatalf("Check of a 1e20 int key = %v", err)
	}
}

func TestGetAndSetEveryProperty(t *testing.T) {
	reg := bodyRegistry(t)
	o := &sceneformat.ObjectDoc{
		ID:     "hero",
		Sprite: &sceneformat.SpriteRef{Atlas: "actors", Frame: "hero"},
		Light:  &sceneformat.LightDoc{Kind: sceneformat.LightSpot},
		Camera: &sceneformat.Camera3DDoc{Projection: sceneformat.ProjectionPerspective},
	}
	orthoObj := &sceneformat.ObjectDoc{
		ID:     "ortho",
		Camera: &sceneformat.Camera3DDoc{Projection: sceneformat.ProjectionOrthographic},
	}
	for _, p := range animclip.Properties(reg) {
		if p.IsMaterial() {
			if p.Kind == animclip.KindColor {
				if _, err := p.GetColor(o, reg); err == nil || !strings.Contains(err.Error(), p.Name) {
					t.Fatalf("%s: GetColor err = %v, want error naming %q", p.Name, err, p.Name)
				}
			} else {
				if _, err := p.Get(o, reg); err == nil || !strings.Contains(err.Error(), p.Name) {
					t.Fatalf("%s: Get err = %v, want error naming %q", p.Name, err, p.Name)
				}
			}
			continue
		}
		targetObj := o
		if p.Name == animclip.PropertyCameraOrthoHeight {
			targetObj = orthoObj
		}
		if p.Kind == animclip.KindFrame {
			p.SetFrame(targetObj, "hero_1")
			got, err := p.GetFrame(targetObj)
			if err != nil || got != "hero_1" {
				t.Fatalf("%s: GetFrame after SetFrame = %q, %v", p.Name, got, err)
			}
			continue
		}
		if p.Kind == animclip.KindColor {
			p.SetColor(targetObj, core.RGB(0xff4040))
			got, err := p.GetColor(targetObj, reg)
			if err != nil || got != "#ff4040" {
				t.Fatalf("%s: GetColor after SetColor = %q, %v", p.Name, got, err)
			}
			continue
		}
		want := 0.75
		if p.Kind != animclip.KindFloat {
			want = 1
		}
		if p.Name == animclip.PropertyCameraFar {
			want = 50
		}
		p.Set(targetObj, want)
		got, err := p.Get(targetObj, reg)
		if err != nil || got != want {
			t.Fatalf("%s: Get after Set(%v) = %v, %v", p.Name, want, got, err)
		}
	}
	body := o.Components["body"].(map[string]any)
	if body["solid"] != true || body["layer"] != 1 || body["speed"] != 0.75 {
		t.Fatalf("body = %#v, want Go bool, int and float64 values", body)
	}
	fresh := &sceneformat.ObjectDoc{ID: "slime"}
	speed, _ := animclip.Lookup(reg, "body.speed")
	if v, err := speed.Get(fresh, reg); err != nil || v != 32 {
		t.Fatalf("unset speed = %v, %v, want the default 32", v, err)
	}
	scale, _ := animclip.Lookup(reg, "scaleX")
	if v, _ := scale.Get(fresh, reg); v != 1 {
		t.Fatalf("unset scaleX = %v, want 1", v)
	}
}

func TestCheckRefusesKeysTheirPropertyCannotTake(t *testing.T) {
	reg := bodyRegistry(t)
	clip := func(property string, value float32) *resource.Animation {
		return &resource.Animation{Header: resource.NewHeader(resource.KindAnimation), Length: 1, Tracks: []resource.Track{{Property: property, Keys: []resource.Key{{Time: 0, Value: value}}}}}
	}
	if err := animclip.Check(clip("body.layer", 3), reg); err != nil {
		t.Fatalf("Check of a valid clip: %v", err)
	}
	for _, c := range []struct {
		property string
		value    float32
		want     string
	}{
		{"body.solid", 0.5, "0 or 1"},
		{"body.layer", 0.5, "whole"},
		{"alpha", 2, "maximum"},
		{"body.tag", 0, "cannot be keyed"},
		{"bogus", 0, "not an object property"},
	} {
		err := animclip.Check(clip(c.property, c.value), reg)
		if err == nil || !strings.Contains(err.Error(), c.want) || strings.Count(err.Error(), "animclip:") != 1 {
			t.Fatalf("Check(%s = %v) = %v, want %q once prefixed", c.property, c.value, err, c.want)
		}
	}
}

const walkClip = `type: animation
version: 1
name: Walk
length: 2
tracks:
  - property: x
    keys:
      - time: 0
        value: 10
      - time: 0.5
        value: 30
        interp: smooth
      - time: 1.5
        value: 20
        interp: step
      - time: 1.8
        value: 0
  - target: lamp
    property: alpha
    keys:
      - time: 1
        value: 0.25
  - property: body.layer
    keys:
      - time: 0
        value: 0
      - time: 2
        value: 5
events:
  - time: 0.5
    name: step
  - time: 1.5
    name: step
  - time: 2
    name: end
`

func parseClip(t testing.TB, src string) *resource.Animation {
	t.Helper()
	clip, err := resource.ParseAs[*resource.Animation]([]byte(src))
	if err != nil {
		t.Fatalf("parse clip: %v", err)
	}
	return clip
}

func recorder(out map[string]float64) animclip.Binder {
	return func(target string, p animclip.Property) (func(float64), error) {
		key := target + "/" + p.Name
		return func(v float64) { out[key] = v }, nil
	}
}

func TestPlayerPlaysWhatSampleComputes(t *testing.T) {
	reg := bodyRegistry(t)
	clip := parseClip(t, walkClip)
	got := map[string]float64{}
	p, err := animclip.NewPlayer(clip, reg, recorder(got))
	if err != nil {
		t.Fatal(err)
	}
	if p.Length() != 2*time.Second {
		t.Fatalf("Length = %v", p.Length())
	}
	for ms := 0; ms <= 2000; ms += 25 {
		at := time.Duration(ms) * time.Millisecond
		p.Seek(at)
		want := map[string]float64{}
		clip.Sample(float32(at.Seconds()), func(target, property string, v float32) {
			want[target+"/"+property] = float64(v)
		})
		for key, w := range want {
			if key == "/body.layer" {
				// Sample keeps the unrounded number, and float32 time can put it on the other side of a half.
				continue
			}
			if g := got[key]; !(math.Abs(g-w) <= 1e-5) {
				t.Fatalf("at %v %s = %v, Sample gives %v", at, key, got[key], w)
			}
		}
	}
	// The step key holds 20 until the next key, which then takes over.
	p.Seek(1799 * time.Millisecond)
	if got["/x"] != 20 {
		t.Fatalf("x just before the key after a step = %v, want 20", got["/x"])
	}
	p.Seek(1800 * time.Millisecond)
	if got["/x"] != 0 {
		t.Fatalf("x on the key after a step = %v, want 0", got["/x"])
	}
	p.Seek(time.Second)
	if got["/body.layer"] != 3 {
		t.Fatalf("body.layer at 1s = %v, want 2.5 rounded to 3", got["/body.layer"])
	}
	// A track holds its only key's value before and after it.
	p.Seek(0)
	if got["lamp/alpha"] != 0.25 {
		t.Fatalf("lamp alpha before its key = %v, want 0.25", got["lamp/alpha"])
	}
}

func TestPlayerUpdateMatchesSeekAndFiresEvents(t *testing.T) {
	reg := bodyRegistry(t)
	clip := parseClip(t, walkClip)
	played := map[string]float64{}
	p, err := animclip.NewPlayer(clip, reg, recorder(played))
	if err != nil {
		t.Fatal(err)
	}
	var events []string
	p.OnEvent = func(name string) { events = append(events, name+"@"+p.Time().String()) }
	sought := map[string]float64{}
	ref, err := animclip.NewPlayer(clip, reg, recorder(sought))
	if err != nil {
		t.Fatal(err)
	}
	ref.OnEvent = func(name string) { t.Fatalf("Seek fired event %q", name) }

	p.Play()
	step := time.Second / 60
	for !p.Done() {
		p.Update(step)
		ref.Seek(p.Time())
		for k, v := range sought {
			if played[k] != v {
				t.Fatalf("at %v %s played %v, sought %v", p.Time(), k, played[k], v)
			}
		}
	}
	if p.Playing() || p.Time() != 2*time.Second {
		t.Fatalf("after the end: playing %t at %v", p.Playing(), p.Time())
	}
	// An event fires on the first step that reaches its time.
	crossing := func(at time.Duration) string { return min((at+step-1)/step*step, 2*time.Second).String() }
	if want := []string{"step@" + crossing(500*time.Millisecond), "step@" + crossing(1500*time.Millisecond), "end@2s"}; !slices.Equal(events, want) {
		t.Fatalf("events = %v, want %v", events, want)
	}
}

func TestPlayerLoops(t *testing.T) {
	clip := parseClip(t, walkClip)
	clip.Loop = true
	got := map[string]float64{}
	p, err := animclip.NewPlayer(clip, bodyRegistry(t), recorder(got))
	if err != nil {
		t.Fatal(err)
	}
	if !p.Loop() {
		t.Fatal("Loop = false for a looping clip")
	}
	var steps int
	p.OnEvent = func(name string) {
		if name == "step" {
			steps++
		}
	}
	p.Play()
	for range 5 {
		p.Update(500 * time.Millisecond)
	}
	if p.Done() || !p.Playing() || p.Time() != 500*time.Millisecond {
		t.Fatalf("looping clip after 2.5s: done %t playing %t at %v", p.Done(), p.Playing(), p.Time())
	}
	if steps != 3 {
		t.Fatalf("step events = %d, want 3 over 2.5s", steps)
	}
	p.Seek(2500 * time.Millisecond)
	if p.Time() != 500*time.Millisecond || got["/x"] != 30 {
		t.Fatalf("Seek(2.5s) on a loop: at %v x %v, want 0.5s and 30", p.Time(), got["/x"])
	}
	p.Seek(-500 * time.Millisecond)
	if p.Time() != 1500*time.Millisecond {
		t.Fatalf("Seek(-0.5s) on a loop: at %v, want 1.5s", p.Time())
	}
	p.Seek(p.Length())
	if p.Time() != p.Length() {
		t.Fatalf("Seek(Length) on a loop: at %v, want the end %v", p.Time(), p.Length())
	}
	end := map[string]float64{}
	ref, err := animclip.NewPlayer(clip, bodyRegistry(t), recorder(end))
	if err != nil {
		t.Fatalf("NewPlayer: %v", err)
	}
	ref.SetLoop(false)
	ref.Seek(ref.Length())
	if got["/x"] != end["/x"] {
		t.Fatalf("Seek(Length) on a loop posed x %v, want the end pose %v", got["/x"], end["/x"])
	}
	p.SetLoop(false)
	p.Seek(5 * time.Second)
	if p.Time() != 2*time.Second || p.Loop() {
		t.Fatalf("Seek past the end without loop: at %v loop %t", p.Time(), p.Loop())
	}
}

func TestNewPlayerRefusesWhatItCannotBind(t *testing.T) {
	reg := bodyRegistry(t)
	clip := parseClip(t, walkClip)
	doc := &sceneformat.SceneDoc{Version: 1, Layers: []sceneformat.LayerDoc{{Name: "main", Objects: []sceneformat.ObjectDoc{{ID: "hero"}}}}}
	if _, err := animclip.NewPlayer(clip, reg, animclip.BindDoc(doc, "hero")); err == nil || !strings.Contains(err.Error(), `no object "lamp"`) {
		t.Fatalf("NewPlayer without the lamp: %v", err)
	}
	if _, err := animclip.NewPlayer(clip, nil, recorder(map[string]float64{})); err == nil || !strings.Contains(err.Error(), "registry") {
		t.Fatalf("NewPlayer of a component track without a registry: %v", err)
	}
	if _, err := animclip.NewPlayer(clip, reg, nil); err == nil {
		t.Fatal("NewPlayer with a nil binder succeeded")
	}
	nilSetter := func(string, animclip.Property) (func(float64), error) { return nil, nil }
	if _, err := animclip.NewPlayer(clip, reg, nilSetter); err == nil || !strings.Contains(err.Error(), "no setter") {
		t.Fatalf("NewPlayer with a binder that returns no setter: %v", err)
	}
}

func TestBindSceneKeepsSpritesInStep(t *testing.T) {
	reg := bodyRegistry(t)
	half := float32(0.5)
	doc := &sceneformat.SceneDoc{Version: 1, Layers: []sceneformat.LayerDoc{{Name: "main", Objects: []sceneformat.ObjectDoc{
		{ID: "hero", Sprite: &sceneformat.SpriteRef{Atlas: "actors", Frame: "hero"}},
		{ID: "lamp", Sprite: &sceneformat.SpriteRef{Atlas: "actors", Frame: "hero"}, Material: "glass.material.yaml"},
	}}}}
	built, err := sceneformat.Build(doc, resolver{
		atlas: &sprite.Atlas{Image: core.ImageSource{URI: "asset:actors.png"}, Frames: map[string]sprite.Frame{"hero": {Name: "hero", W: 16, H: 16, Width: 16, Height: 16}}},
		mat:   &resource.Material{Header: resource.NewHeader(resource.KindMaterial), Opacity: &half},
	})
	if err != nil {
		t.Fatal(err)
	}
	p, err := animclip.NewPlayer(parseClip(t, walkClip), reg, animclip.BindScene(built, "hero"))
	if err != nil {
		t.Fatal(err)
	}
	p.Seek(time.Second)
	hero, lamp := built.Object("hero"), built.Object("lamp")
	if hero.Doc.X != 25 || hero.Sprite.X != 25 {
		t.Fatalf("hero x = %v, sprite %v, want 25", hero.Doc.X, hero.Sprite.X)
	}
	if lamp.Doc.EffectiveAlpha() != 0.25 || lamp.Sprite.Alpha != 0.125 {
		t.Fatalf("lamp alpha = %v, sprite %v, want 0.25 and 0.125 through the material", lamp.Doc.EffectiveAlpha(), lamp.Sprite.Alpha)
	}
	if got := hero.Doc.Components["body"].(map[string]any)["layer"]; got != 3 {
		t.Fatalf("hero body.layer = %#v, want int 3 (2.5 rounded)", got)
	}
	built.SyncMaterials()
	if lamp.Sprite.Alpha != 0.125 {
		t.Fatalf("SyncMaterials changed the lamp's alpha to %v", lamp.Sprite.Alpha)
	}
}

func TestBindSceneFrameTrackAppliesEachFramePivot(t *testing.T) {
	atlas := &sprite.Atlas{Image: core.ImageSource{URI: "asset:hero.png"}, Frames: map[string]sprite.Frame{
		"stand": {Name: "stand", W: 16, H: 32, Width: 16, Height: 32, PivotX: 8, PivotY: 32},
		"lunge": {Name: "lunge", X: 16, W: 40, H: 30, Width: 40, Height: 30, PivotX: 12, PivotY: 30},
	}}
	doc := &sceneformat.SceneDoc{Version: 4, Layers: []sceneformat.LayerDoc{{Name: "main", Objects: []sceneformat.ObjectDoc{
		{ID: "hero", X: 100, Y: 50, Sprite: &sceneformat.SpriteRef{Atlas: "hero", Frame: "stand"}},
		{ID: "fixed", X: 100, Y: 50, OriginX: 2, OriginY: 3, Sprite: &sceneformat.SpriteRef{Atlas: "hero", Frame: "stand"}},
	}}}}
	built, err := sceneformat.Build(doc, resolver{atlas: atlas})
	if err != nil {
		t.Fatal(err)
	}
	clip := parseClip(t, `type: animation
version: 1
length: 1
loop: true
tracks:
  - property: sprite.frame
    frames:
      - {time: 0, frame: stand}
      - {time: 0.5, frame: lunge}
`)
	hero, fixed := built.Object("hero"), built.Object("fixed")
	heroPlayer, err := animclip.NewPlayer(clip, nil, animclip.BindScene(built, "hero"))
	if err != nil {
		t.Fatal(err)
	}
	fixedPlayer, err := animclip.NewPlayer(clip, nil, animclip.BindScene(built, "fixed"))
	if err != nil {
		t.Fatal(err)
	}
	heroPlayer.CaptureBaseline()
	for _, step := range []struct {
		at             time.Duration
		frame          string
		pivotX, pivotY float32
	}{
		{750 * time.Millisecond, "lunge", 12, 30},
		{250 * time.Millisecond, "stand", 8, 32},
		{600 * time.Millisecond, "lunge", 12, 30},
	} {
		heroPlayer.Seek(step.at)
		fixedPlayer.Seek(step.at)
		if hero.Doc.Sprite.Frame != step.frame || hero.Sprite.Frame.Name != step.frame {
			t.Fatalf("at %v hero shows %q (document %q), want %q", step.at, hero.Sprite.Frame.Name, hero.Doc.Sprite.Frame, step.frame)
		}
		if hero.Sprite.OriginX != step.pivotX || hero.Sprite.OriginY != step.pivotY || hero.Sprite.X != 100 || hero.Sprite.Y != 50 {
			t.Fatalf("at %v hero draws origin (%v, %v) at (%v, %v), want %q's pivot (%v, %v) at (100, 50)", step.at, hero.Sprite.OriginX, hero.Sprite.OriginY, hero.Sprite.X, hero.Sprite.Y, step.frame, step.pivotX, step.pivotY)
		}
		if fixed.Sprite.Frame.Name != step.frame || fixed.Sprite.OriginX != 2 || fixed.Sprite.OriginY != 3 {
			t.Fatalf("at %v the object with originX/originY shows %q about (%v, %v), want %q about (2, 3)", step.at, fixed.Sprite.Frame.Name, fixed.Sprite.OriginX, fixed.Sprite.OriginY, step.frame)
		}
	}
	heroPlayer.RestoreBaseline()
	if hero.Sprite.Frame.Name != "stand" || hero.Sprite.OriginX != 8 || hero.Sprite.OriginY != 32 {
		t.Fatalf("after RestoreBaseline hero shows %q about (%v, %v), want stand about its pivot (8, 32)", hero.Sprite.Frame.Name, hero.Sprite.OriginX, hero.Sprite.OriginY)
	}
}

type resolver struct {
	atlas *sprite.Atlas
	mat   *resource.Material
}

func (r resolver) Atlas(string) (*sprite.Atlas, error)         { return r.atlas, nil }
func (r resolver) Material(string) (*resource.Material, error) { return r.mat, nil }

func TestSecondsUsesTheShortestDecimal(t *testing.T) {
	if got := animclip.Seconds(0.1); got != 100*time.Millisecond {
		t.Fatalf("Seconds(0.1) = %v", got)
	}
	if got := animclip.KeyValue(9.81); got != 9.81 {
		t.Fatalf("KeyValue(9.81) = %v", got)
	}
	if got := animclip.Seconds(float32(math.Inf(1))); got != math.MaxInt64 {
		t.Fatalf("Seconds(+Inf) = %v", got)
	}
}

func FuzzPlayerSeek(f *testing.F) {
	f.Add([]byte(walkClip), int64(time.Second))
	f.Add([]byte("type: animation\nversion: 1\nlength: 0.5\nloop: true\ntracks:\n  - {property: rotation, keys: [{time: 0.25, value: 3}]}\n"), int64(-7))
	reg := bodyRegistry(f)
	f.Fuzz(func(t *testing.T, data []byte, at int64) {
		clip, err := resource.ParseAs[*resource.Animation](data)
		if err != nil || animclip.Check(clip, reg) != nil {
			return
		}
		got := map[string]float64{}
		p, err := animclip.NewPlayer(clip, reg, recorder(got))
		if err != nil {
			return
		}
		p.Seek(time.Duration(at))
		if p.Time() < 0 || p.Time() > p.Length() {
			t.Fatalf("Seek(%v) put the player at %v, outside [0, %v]", time.Duration(at), p.Time(), p.Length())
		}
		for i := range clip.Tracks {
			tr := &clip.Tracks[i]
			prop, _ := animclip.Lookup(reg, tr.Property)
			if prop.Kind == animclip.KindFrame {
				v, ok := got[tr.Target+"/"+tr.Property]
				if !ok || math.IsNaN(v) || !(v >= 0) || !(v < float64(len(tr.Frames))) {
					t.Fatalf("frame track %d at %v = %v (written %t), outside [0, %d)", i, p.Time(), v, ok, len(tr.Frames))
				}
				continue
			}
			lo, hi := math.Inf(1), math.Inf(-1)
			for _, k := range tr.Keys {
				v := animclip.KeyValue(k.Value)
				lo, hi = min(lo, v), max(hi, v)
			}
			lo, hi = prop.Convert(lo), prop.Convert(hi)
			tol := 1e-9 * (math.Abs(lo) + math.Abs(hi) + 1)
			v, ok := got[tr.Target+"/"+tr.Property]
			if !ok || math.IsNaN(v) || !(v >= lo-tol) || !(v <= hi+tol) {
				t.Fatalf("track %d at %v = %v (written %t), outside its keys' [%v, %v]", i, p.Time(), v, ok, lo, hi)
			}
		}
	})
}

func BenchmarkPlayerUpdate(b *testing.B) {
	clip := parseClip(b, walkClip)
	clip.Loop = true
	p, err := animclip.NewPlayer(clip, bodyRegistry(b), func(string, animclip.Property) (func(float64), error) {
		return func(float64) {}, nil
	})
	if err != nil {
		b.Fatal(err)
	}
	p.Play()
	b.ReportAllocs()
	for b.Loop() {
		p.Update(time.Second / 60)
	}
}

func TestBindSceneMovesChildrenWithTheirParent(t *testing.T) {
	reg := bodyRegistry(t)
	doc := &sceneformat.SceneDoc{Version: 1, Layers: []sceneformat.LayerDoc{{Name: "main", Objects: []sceneformat.ObjectDoc{
		{ID: "hero", Sprite: &sceneformat.SpriteRef{Atlas: "actors", Frame: "hero"}, Children: []sceneformat.ObjectDoc{
			{ID: "hat", X: 4, Sprite: &sceneformat.SpriteRef{Atlas: "actors", Frame: "hero"}},
		}},
	}}}}
	built, err := sceneformat.Build(doc, resolver{
		atlas: &sprite.Atlas{Image: core.ImageSource{URI: "asset:actors.png"}, Frames: map[string]sprite.Frame{"hero": {Name: "hero", W: 16, H: 16, Width: 16, Height: 16}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	clip := parseClip(t, `type: animation
version: 1
name: Fade
length: 1
tracks:
  - property: x
    keys:
      - time: 0
        value: 10
      - time: 1
        value: 30
  - property: alpha
    keys:
      - time: 1
        value: 0.5
  - target: hat
    property: y
    keys:
      - time: 1
        value: 2
`)
	p, err := animclip.NewPlayer(clip, reg, animclip.BindScene(built, "hero"))
	if err != nil {
		t.Fatal(err)
	}
	p.Seek(time.Second)
	hero, hat := built.Object("hero"), built.Object("hat")
	if hero.Sprite.X != 30 || hero.Sprite.Alpha != 0.5 {
		t.Fatalf("hero sprite x %v alpha %v, want 30 and 0.5", hero.Sprite.X, hero.Sprite.Alpha)
	}
	if hat.Sprite.X != 34 || hat.Sprite.Y != 2 || hat.Sprite.Alpha != 0.5 || hat.WorldAlpha != 0.5 {
		t.Fatalf("hat sprite (%v, %v) alpha %v world alpha %v, want (34, 2) and 0.5 under its parent", hat.Sprite.X, hat.Sprite.Y, hat.Sprite.Alpha, hat.WorldAlpha)
	}

	// BindDoc finds a nested object by its ID too.
	doc2 := &sceneformat.SceneDoc{Version: 1, Layers: []sceneformat.LayerDoc{{Name: "main", Objects: []sceneformat.ObjectDoc{
		{ID: "hero", Children: []sceneformat.ObjectDoc{{ID: "hat"}}},
	}}}}
	p, err = animclip.NewPlayer(clip, reg, animclip.BindDoc(doc2, "hero"))
	if err != nil {
		t.Fatalf("NewPlayer on a nested target: %v", err)
	}
	p.Seek(time.Second)
	if got := doc2.Layers[0].Objects[0].Children[0].Y; got != 2 {
		t.Fatalf("nested hat y = %v, want 2", got)
	}
}

func TestMaterialPropertiesLookupCheckAndRefuseIn2D(t *testing.T) {
	specs := []struct {
		name   string
		kind   animclip.Kind
		hasMin bool
		min    float64
		hasMax bool
		max    float64
	}{
		{animclip.PropertyMaterialBaseColor, animclip.KindColor, false, 0, false, 0},
		{animclip.PropertyMaterialOpacity, animclip.KindFloat, true, 0, true, 1},
		{animclip.PropertyMaterialMetallic, animclip.KindFloat, true, 0, true, 1},
		{animclip.PropertyMaterialRoughness, animclip.KindFloat, true, 0, true, 1},
		{animclip.PropertyMaterialEmissive, animclip.KindColor, false, 0, false, 0},
		{animclip.PropertyMaterialEmissiveStrength, animclip.KindFloat, true, 0, false, 0},
	}

	objNames := make(map[string]bool)
	for _, p := range animclip.ObjectProperties() {
		objNames[p.Name] = true
	}
	propNames := make(map[string]bool)
	for _, p := range animclip.Properties(nil) {
		propNames[p.Name] = true
	}

	for _, s := range specs {
		p, err := animclip.Lookup(nil, s.name)
		if err != nil {
			t.Fatalf("Lookup(nil, %q) = %v, want no error without registry", s.name, err)
		}
		if p.Kind != s.kind || !p.IsMaterial() || p.IsComponent() {
			t.Fatalf("Lookup(nil, %q) = %+v, want kind=%v material=true component=false", s.name, p, s.kind)
		}
		if (p.Min != nil) != s.hasMin || (s.hasMin && *p.Min != s.min) {
			t.Fatalf("Lookup(nil, %q) Min = %v, want hasMin=%v (%v)", s.name, p.Min, s.hasMin, s.min)
		}
		if (p.Max != nil) != s.hasMax || (s.hasMax && *p.Max != s.max) {
			t.Fatalf("Lookup(nil, %q) Max = %v, want hasMax=%v (%v)", s.name, p.Max, s.hasMax, s.max)
		}
		if !objNames[s.name] || !propNames[s.name] {
			t.Fatalf("%q missing from ObjectProperties (%v) or Properties(nil) (%v)", s.name, objNames[s.name], propNames[s.name])
		}
	}

	// Valid clip combining all 6 material properties passes Check without a registry.
	valid := &resource.Animation{
		Header: resource.NewHeader(resource.KindAnimation),
		Length: 2,
		Tracks: []resource.Track{
			{Property: animclip.PropertyMaterialBaseColor, Colors: []resource.ColorKey{{Time: 0, Color: "#808080"}, {Time: 2, Color: "#ff402080"}}},
			{Property: animclip.PropertyMaterialOpacity, Keys: []resource.Key{{Time: 0, Value: 1}, {Time: 2, Value: 0.25}}},
			{Property: animclip.PropertyMaterialMetallic, Keys: []resource.Key{{Time: 0, Value: 0}, {Time: 2, Value: 1}}},
			{Property: animclip.PropertyMaterialRoughness, Keys: []resource.Key{{Time: 0, Value: 0.2}, {Time: 2, Value: 0.9}}},
			{Property: animclip.PropertyMaterialEmissive, Colors: []resource.ColorKey{{Time: 0, Color: "#000000"}, {Time: 2, Color: "#ff6020"}}},
			{Property: animclip.PropertyMaterialEmissiveStrength, Keys: []resource.Key{{Time: 0, Value: 0}, {Time: 2, Value: 5}}},
		},
	}
	if err := animclip.Check(valid, nil); err != nil {
		t.Fatalf("Check(valid material clip) = %v", err)
	}

	// Invalid values and mismatched track types are refused by Check.
	badCases := []struct {
		name  string
		track resource.Track
		want  string
	}{
		{"opacity below 0", resource.Track{Property: animclip.PropertyMaterialOpacity, Keys: []resource.Key{{Time: 0, Value: -0.1}}}, "minimum"},
		{"opacity above 1", resource.Track{Property: animclip.PropertyMaterialOpacity, Keys: []resource.Key{{Time: 0, Value: 1.1}}}, "maximum"},
		{"metallic below 0", resource.Track{Property: animclip.PropertyMaterialMetallic, Keys: []resource.Key{{Time: 0, Value: -0.01}}}, "minimum"},
		{"metallic above 1", resource.Track{Property: animclip.PropertyMaterialMetallic, Keys: []resource.Key{{Time: 0, Value: 1.5}}}, "maximum"},
		{"roughness below 0", resource.Track{Property: animclip.PropertyMaterialRoughness, Keys: []resource.Key{{Time: 0, Value: -0.2}}}, "minimum"},
		{"roughness above 1", resource.Track{Property: animclip.PropertyMaterialRoughness, Keys: []resource.Key{{Time: 0, Value: 1.2}}}, "maximum"},
		{"emissiveStrength below 0", resource.Track{Property: animclip.PropertyMaterialEmissiveStrength, Keys: []resource.Key{{Time: 0, Value: -0.5}}}, "minimum"},
		{"baseColor with numeric keys", resource.Track{Property: animclip.PropertyMaterialBaseColor, Keys: []resource.Key{{Time: 0, Value: 1}}}, "color keys"},
		{"emissive with numeric keys", resource.Track{Property: animclip.PropertyMaterialEmissive, Keys: []resource.Key{{Time: 0, Value: 1}}}, "color keys"},
		{"metallic with color keys", resource.Track{Property: animclip.PropertyMaterialMetallic, Colors: []resource.ColorKey{{Time: 0, Color: "#ffffff"}}}, "numeric keys"},
		{"emissiveStrength with color keys", resource.Track{Property: animclip.PropertyMaterialEmissiveStrength, Colors: []resource.ColorKey{{Time: 0, Color: "#ffffff"}}}, "numeric keys"},
	}
	for _, tc := range badCases {
		t.Run(tc.name, func(t *testing.T) {
			clip := &resource.Animation{
				Header: resource.NewHeader(resource.KindAnimation),
				Length: 1,
				Tracks: []resource.Track{tc.track},
			}
			if err := animclip.Check(clip, nil); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("Check(%s) = %v, want error containing %q", tc.name, err, tc.want)
			}
		})
	}

	// Out-of-range non-finite numeric check directly through Property.CheckValue.
	for _, name := range []string{animclip.PropertyMaterialOpacity, animclip.PropertyMaterialMetallic, animclip.PropertyMaterialRoughness, animclip.PropertyMaterialEmissiveStrength} {
		p, _ := animclip.Lookup(nil, name)
		for _, bad := range []float64{math.NaN(), math.Inf(1), math.Inf(-1)} {
			if err := p.CheckValue(bad); err == nil || !strings.Contains(err.Error(), "finite") {
				t.Fatalf("%s.CheckValue(%v) = %v, want finite error", name, bad, err)
			}
		}
	}

	// 2D BindScene and BindDoc must report every material property they cannot apply instead of skipping it.
	doc := &sceneformat.SceneDoc{
		Version: 1,
		Layers: []sceneformat.LayerDoc{{
			Name:    "main",
			Objects: []sceneformat.ObjectDoc{{ID: "hero", Sprite: &sceneformat.SpriteRef{Atlas: "actors", Frame: "hero"}}},
		}},
	}
	built, err := sceneformat.Build(doc, resolver{
		atlas: &sprite.Atlas{Image: core.ImageSource{URI: "asset:actors.png"}, Frames: map[string]sprite.Frame{"hero": {Name: "hero", W: 16, H: 16, Width: 16, Height: 16}}},
	})
	if err != nil {
		t.Fatalf("sceneformat.Build: %v", err)
	}
	for _, tr := range valid.Tracks {
		single := &resource.Animation{
			Header: resource.NewHeader(resource.KindAnimation),
			Length: 2,
			Tracks: []resource.Track{tr},
		}
		if _, err := animclip.NewPlayer(single, nil, animclip.BindScene(built, "hero")); err == nil || !strings.Contains(err.Error(), tr.Property) {
			t.Fatalf("BindScene(%s) err = %v, want error naming %q", tr.Property, err, tr.Property)
		}
		if _, err := animclip.NewPlayer(single, nil, animclip.BindDoc(doc, "hero")); err == nil || !strings.Contains(err.Error(), tr.Property) {
			t.Fatalf("BindDoc(%s) err = %v, want error naming %q", tr.Property, err, tr.Property)
		}
	}
}
