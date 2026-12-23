package animclip_test

import (
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/animclip"
	"github.com/nsgo-dev/nsgo-game/pkg/resource"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
)

func TestLightCameraMaterialUVAndVisibleProperties(t *testing.T) {
	specs := []struct {
		name     string
		kind     animclip.Kind
		isMat    bool
		isLight  bool
		isCamera bool
	}{
		{animclip.PropertyVisible, animclip.KindBool, false, false, false},
		{animclip.PropertyMaterialUVOffsetX, animclip.KindFloat, true, false, false},
		{animclip.PropertyMaterialUVOffsetY, animclip.KindFloat, true, false, false},
		{animclip.PropertyMaterialUVScaleX, animclip.KindFloat, true, false, false},
		{animclip.PropertyMaterialUVScaleY, animclip.KindFloat, true, false, false},
		{animclip.PropertyMaterialUVRotation, animclip.KindFloat, true, false, false},
		{animclip.PropertyLightColor, animclip.KindColor, false, true, false},
		{animclip.PropertyLightIntensity, animclip.KindFloat, false, true, false},
		{animclip.PropertyLightRange, animclip.KindFloat, false, true, false},
		{animclip.PropertyLightInnerCone, animclip.KindFloat, false, true, false},
		{animclip.PropertyLightOuterCone, animclip.KindFloat, false, true, false},
		{animclip.PropertyCameraFOV, animclip.KindFloat, false, false, true},
		{animclip.PropertyCameraOrthoHeight, animclip.KindFloat, false, false, true},
		{animclip.PropertyCameraNear, animclip.KindFloat, false, false, true},
		{animclip.PropertyCameraFar, animclip.KindFloat, false, false, true},
	}

	objNames := make(map[string]bool)
	for _, p := range animclip.ObjectProperties() {
		objNames[p.Name] = true
	}

	for _, s := range specs {
		p, err := animclip.Lookup(nil, s.name)
		if err != nil {
			t.Fatalf("Lookup(nil, %q) = %v", s.name, err)
		}
		if p.Kind != s.kind || p.IsMaterial() != s.isMat || p.IsLight() != s.isLight || p.IsCamera() != s.isCamera || p.IsComponent() {
			t.Fatalf("Lookup(nil, %q) = %+v, want kind=%v mat=%v light=%v cam=%v", s.name, p, s.kind, s.isMat, s.isLight, s.isCamera)
		}
		if !objNames[s.name] {
			t.Errorf("%q missing from ObjectProperties()", s.name)
		}
	}

	// Check validates ranges and key kinds.
	valid := &resource.Animation{
		Header: resource.NewHeader(resource.KindAnimation),
		Length: 1,
		Tracks: []resource.Track{
			{Property: animclip.PropertyVisible, Keys: []resource.Key{{Time: 0, Value: 1}, {Time: 1, Value: 0}}},
			{Property: animclip.PropertyMaterialUVOffsetX, Keys: []resource.Key{{Time: 0, Value: -2}, {Time: 1, Value: 3}}},
			{Property: animclip.PropertyMaterialUVScaleY, Keys: []resource.Key{{Time: 0, Value: 1}, {Time: 1, Value: 4}}},
			{Property: animclip.PropertyMaterialUVRotation, Keys: []resource.Key{{Time: 0, Value: 0}, {Time: 1, Value: 1.5}}},
			{Property: animclip.PropertyLightColor, Colors: []resource.ColorKey{{Time: 0, Color: "#ffffff"}, {Time: 1, Color: "#ff8040"}}},
			{Property: animclip.PropertyLightIntensity, Keys: []resource.Key{{Time: 0, Value: 0}, {Time: 1, Value: 5}}},
			{Property: animclip.PropertyLightRange, Keys: []resource.Key{{Time: 0, Value: 1}, {Time: 1, Value: 20}}},
			{Property: animclip.PropertyLightInnerCone, Keys: []resource.Key{{Time: 0, Value: 5}, {Time: 1, Value: 20}}},
			{Property: animclip.PropertyLightOuterCone, Keys: []resource.Key{{Time: 0, Value: 15}, {Time: 1, Value: 45}}},
			{Property: animclip.PropertyCameraFOV, Keys: []resource.Key{{Time: 0, Value: 60}, {Time: 1, Value: 30}}},
			{Property: animclip.PropertyCameraOrthoHeight, Keys: []resource.Key{{Time: 0, Value: 10}, {Time: 1, Value: 4}}},
			{Property: animclip.PropertyCameraNear, Keys: []resource.Key{{Time: 0, Value: -5}, {Time: 1, Value: 0.5}}},
			{Property: animclip.PropertyCameraFar, Keys: []resource.Key{{Time: 0, Value: 50}, {Time: 1, Value: 500}}},
		},
	}
	if err := animclip.Check(valid, nil); err != nil {
		t.Fatalf("Check(valid) = %v", err)
	}

	bad := []struct {
		name  string
		track resource.Track
		want  string
	}{
		{"negative intensity", resource.Track{Property: animclip.PropertyLightIntensity, Keys: []resource.Key{{Time: 0, Value: -1}}}, "minimum"},
		{"negative range", resource.Track{Property: animclip.PropertyLightRange, Keys: []resource.Key{{Time: 0, Value: -0.5}}}, "minimum"},
		{"outerCone zero", resource.Track{Property: animclip.PropertyLightOuterCone, Keys: []resource.Key{{Time: 0, Value: 0}}}, "minimum"},
		{"outerCone > 90", resource.Track{Property: animclip.PropertyLightOuterCone, Keys: []resource.Key{{Time: 0, Value: 95}}}, "maximum"},
		{"light.color numeric", resource.Track{Property: animclip.PropertyLightColor, Keys: []resource.Key{{Time: 0, Value: 1}}}, "color keys"},
		{"camera.fov zero", resource.Track{Property: animclip.PropertyCameraFOV, Keys: []resource.Key{{Time: 0, Value: 0}}}, "minimum"},
		{"camera.fov 180", resource.Track{Property: animclip.PropertyCameraFOV, Keys: []resource.Key{{Time: 0, Value: 180}}}, "maximum"},
		{"camera.orthoHeight zero", resource.Track{Property: animclip.PropertyCameraOrthoHeight, Keys: []resource.Key{{Time: 0, Value: 0}}}, "minimum"},
		{"visible fractional", resource.Track{Property: animclip.PropertyVisible, Keys: []resource.Key{{Time: 0, Value: 0.5}}}, "0 or 1"},
	}
	for _, tc := range bad {
		clip := &resource.Animation{Header: resource.NewHeader(resource.KindAnimation), Length: 1, Tracks: []resource.Track{tc.track}}
		err := animclip.Check(clip, nil)
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: Check err = %v, want substring %q", tc.name, err, tc.want)
		}
	}

	// BindDoc drives light.*, camera.*, and visible on SceneDoc objects, and rejects mismatched kinds.
	doc := &sceneformat.SceneDoc{
		Version: 4,
		Layers: []sceneformat.LayerDoc{{
			Name: "main",
			Objects: []sceneformat.ObjectDoc{
				{ID: "spot", Light: &sceneformat.LightDoc{Kind: sceneformat.LightSpot}},
				{ID: "sun", Light: &sceneformat.LightDoc{Kind: sceneformat.LightDirectional}},
				{ID: "cam", Camera: &sceneformat.Camera3DDoc{Projection: sceneformat.ProjectionPerspective}},
			},
		}},
	}
	docClip := &resource.Animation{
		Header: resource.NewHeader(resource.KindAnimation),
		Length: 1,
		Tracks: []resource.Track{
			{Target: "spot", Property: animclip.PropertyLightIntensity, Keys: []resource.Key{{Time: 0, Value: 1}, {Time: 1, Value: 5}}},
			{Target: "spot", Property: animclip.PropertyLightColor, Colors: []resource.ColorKey{{Time: 0, Color: "#000000"}, {Time: 1, Color: "#ff0000"}}},
			{Target: "cam", Property: animclip.PropertyCameraFOV, Keys: []resource.Key{{Time: 0, Value: 60}, {Time: 1, Value: 30}}},
			{Target: "cam", Property: animclip.PropertyVisible, Keys: []resource.Key{{Time: 0, Value: 1}, {Time: 1, Value: 0}}},
		},
	}
	p, err := animclip.NewPlayer(docClip, nil, animclip.BindDoc(doc, "spot"))
	if err != nil {
		t.Fatalf("NewPlayer(BindDoc): %v", err)
	}
	p.Seek(time.Second)
	if got := doc.Layers[0].Objects[0].Light.EffectiveIntensity(); got != 5 {
		t.Fatalf("spot intensity = %v, want 5", got)
	}
	if got := doc.Layers[0].Objects[0].Light.Color; got != "#ff0000" {
		t.Fatalf("spot color = %q, want #ff0000", got)
	}
	if got := doc.Layers[0].Objects[2].Camera.EffectiveFOV(); got != 30 {
		t.Fatalf("cam fov = %v, want 30", got)
	}
	if doc.Layers[0].Objects[2].IsVisible() {
		t.Fatal("cam visible = true, want false")
	}

	// BindDoc rejects directional range and perspective orthoHeight.
	for _, badTrack := range []resource.Track{
		{Target: "sun", Property: animclip.PropertyLightRange, Keys: []resource.Key{{Time: 0, Value: 10}}},
		{Target: "cam", Property: animclip.PropertyCameraOrthoHeight, Keys: []resource.Key{{Time: 0, Value: 5}}},
	} {
		c := &resource.Animation{Header: resource.NewHeader(resource.KindAnimation), Length: 1, Tracks: []resource.Track{badTrack}}
		if _, err := animclip.NewPlayer(c, nil, animclip.BindDoc(doc, "spot")); err == nil {
			t.Errorf("BindDoc accepted invalid track %+v, want error", badTrack)
		}
	}

	// BindScene (2D) refuses light.* and camera.*.
	doc2D := &sceneformat.SceneDoc{
		Version: 4,
		Layers:  []sceneformat.LayerDoc{{Name: "main", Objects: []sceneformat.ObjectDoc{{ID: "hero"}}}},
	}
	built2D, err := sceneformat.Build(doc2D, nil)
	if err != nil {
		t.Fatalf("sceneformat.Build: %v", err)
	}
	for _, prop := range []string{animclip.PropertyLightIntensity, animclip.PropertyCameraFOV, "morph.blink"} {
		c := &resource.Animation{
			Header: resource.NewHeader(resource.KindAnimation),
			Length: 1,
			Tracks: []resource.Track{{Target: "hero", Property: prop, Keys: []resource.Key{{Time: 0, Value: 1}}}},
		}
		if _, err := animclip.NewPlayer(c, nil, animclip.BindScene(built2D, "hero")); err == nil {
			t.Errorf("BindScene(2D) accepted %q, want error", prop)
		}
	}
}

func TestBindDocConeAndPlaneTrackOrderIndependence(t *testing.T) {
	// Track order must not clamp innerCone against stale outerCone or far against stale near.
	for _, innerFirst := range []bool{true, false} {
		outerInit := float32(30)
		nearInit := float32(50)
		farInit := float32(100)
		doc := &sceneformat.SceneDoc{
			Version: 4,
			Layers: []sceneformat.LayerDoc{{
				Name: "main",
				Objects: []sceneformat.ObjectDoc{
					{ID: "spot", Light: &sceneformat.LightDoc{Kind: sceneformat.LightSpot, InnerCone: 5, OuterCone: &outerInit}},
					{ID: "cam", Camera: &sceneformat.Camera3DDoc{Projection: sceneformat.ProjectionPerspective, Near: &nearInit, Far: &farInit}},
				},
			}},
		}
		tInner := resource.Track{Target: "spot", Property: animclip.PropertyLightInnerCone, Keys: []resource.Key{{Time: 0, Value: 5}, {Time: 1, Value: 40}}}
		tOuter := resource.Track{Target: "spot", Property: animclip.PropertyLightOuterCone, Keys: []resource.Key{{Time: 0, Value: 30}, {Time: 1, Value: 60}}}
		tNear := resource.Track{Target: "cam", Property: animclip.PropertyCameraNear, Keys: []resource.Key{{Time: 0, Value: 50}, {Time: 1, Value: 5}}}
		tFar := resource.Track{Target: "cam", Property: animclip.PropertyCameraFar, Keys: []resource.Key{{Time: 0, Value: 100}, {Time: 1, Value: 20}}}
		tracks := []resource.Track{tInner, tOuter, tFar, tNear}
		if !innerFirst {
			tracks = []resource.Track{tOuter, tInner, tNear, tFar}
		}
		clip := &resource.Animation{Header: resource.NewHeader(resource.KindAnimation), Length: 1, Tracks: tracks}
		p, err := animclip.NewPlayer(clip, nil, animclip.BindDoc(doc, "spot"))
		if err != nil {
			t.Fatalf("NewPlayer(innerFirst=%v): %v", innerFirst, err)
		}
		p.Seek(time.Second)
		spot := doc.Layers[0].Objects[0].Light
		cam := doc.Layers[0].Objects[1].Camera
		if spot.InnerCone != 40 || spot.EffectiveOuterCone() != 60 {
			t.Fatalf("innerFirst=%v: spot cones = (%v, %v), want (40, 60)", innerFirst, spot.InnerCone, spot.EffectiveOuterCone())
		}
		if cam.EffectiveNear() != 5 || cam.EffectiveFar() != 20 {
			t.Fatalf("innerFirst=%v: cam planes = (%v, %v), want (5, 20)", innerFirst, cam.EffectiveNear(), cam.EffectiveFar())
		}
	}
}

func TestRegisteredLightAndCameraComponentsKeepTheirFields(t *testing.T) {
	reg := sceneformat.NewComponentRegistry()
	reg.MustRegister(sceneformat.ComponentType{Name: "light", Fields: []sceneformat.Field{{Name: "intensity", Kind: sceneformat.FieldFloat}}})
	reg.MustRegister(sceneformat.ComponentType{Name: "camera", Fields: []sceneformat.Field{{Name: "fov", Kind: sceneformat.FieldFloat}}})

	for _, name := range []string{animclip.PropertyLightIntensity, animclip.PropertyCameraFOV} {
		p, err := animclip.Lookup(reg, name)
		if err != nil || !p.IsComponent() || p.IsLight() || p.IsCamera() {
			t.Fatalf("Lookup(reg, %q) = %+v, %v, want the registered component field", name, p, err)
		}
	}
	// A built-in name the registered component has no field for stays the 3D property.
	if p, err := animclip.Lookup(reg, animclip.PropertyLightRange); err != nil || p.IsComponent() || !p.IsLight() {
		t.Fatalf("Lookup(reg, %q) = %+v, %v, want the built-in light property", animclip.PropertyLightRange, p, err)
	}

	clip := &resource.Animation{
		Header: resource.NewHeader(resource.KindAnimation),
		Length: 1,
		Tracks: []resource.Track{
			{Property: animclip.PropertyLightIntensity, Keys: []resource.Key{{Time: 0, Value: 0}, {Time: 1, Value: 4}}},
			{Property: animclip.PropertyCameraFOV, Keys: []resource.Key{{Time: 0, Value: 10}, {Time: 1, Value: 30}}},
		},
	}
	doc := &sceneformat.SceneDoc{Version: 1, Layers: []sceneformat.LayerDoc{{Name: "main", Objects: []sceneformat.ObjectDoc{{
		ID:         "hero",
		Components: map[string]any{"light": map[string]any{"intensity": 0.0}, "camera": map[string]any{"fov": 10.0}},
	}}}}}
	p, err := animclip.NewPlayer(clip, reg, animclip.BindDoc(doc, "hero"))
	if err != nil {
		t.Fatalf("NewPlayer(BindDoc) with light and camera components: %v", err)
	}
	p.Seek(500 * time.Millisecond)
	comps := doc.Layers[0].Objects[0].Components
	if got := comps["light"].(map[string]any)["intensity"]; got != 2.0 {
		t.Fatalf("light.intensity component field = %v, want 2", got)
	}
	if got := comps["camera"].(map[string]any)["fov"]; got != 20.0 {
		t.Fatalf("camera.fov component field = %v, want 20", got)
	}
}

func TestBindDocLightColorClearsAndRestoresColorLinear(t *testing.T) {
	origLin := [3]float32{0.8123, 0.4417, 0.1009}
	doc := &sceneformat.SceneDoc{
		Version: 4,
		Layers: []sceneformat.LayerDoc{{
			Name: "main",
			Objects: []sceneformat.ObjectDoc{{
				ID:    "lamp",
				Light: &sceneformat.LightDoc{Kind: sceneformat.LightPoint, ColorLinear: &origLin},
			}},
		}},
	}
	clip := &resource.Animation{
		Header: resource.NewHeader(resource.KindAnimation),
		Length: 1,
		Tracks: []resource.Track{{
			Target:   "lamp",
			Property: animclip.PropertyLightColor,
			Colors:   []resource.ColorKey{{Time: 0, Color: "#000000"}, {Time: 1, Color: "#ff0000"}},
		}},
	}
	p, err := animclip.NewPlayer(clip, nil, animclip.BindDoc(doc, "lamp"))
	if err != nil {
		t.Fatalf("NewPlayer(BindDoc): %v", err)
	}
	p.CaptureBaseline()
	p.Seek(time.Second)
	light := doc.Layers[0].Objects[0].Light
	if light.Color != "#ff0000" || light.ColorLinear != nil {
		t.Fatalf("after Seek: Color=%q ColorLinear=%v, want #ff0000 and nil", light.Color, light.ColorLinear)
	}
	if err := sceneformat.Validate(doc); err != nil {
		t.Fatalf("doc invalid after Seek: %v", err)
	}
	p.RestoreBaseline()
	if light.Color != "" || light.ColorLinear == nil || *light.ColorLinear != origLin {
		t.Fatalf("after RestoreBaseline: Color=%q ColorLinear=%v, want empty and %v", light.Color, light.ColorLinear, origLin)
	}
}
