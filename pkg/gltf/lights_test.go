package gltf

import (
	"math"
	"strings"
	"testing"
)

func TestLoadKHRLightsPunctual(t *testing.T) {
	data := []byte(`{"asset":{"version":"2.0"},"extensionsRequired":["KHR_lights_punctual"],"extensions":{"KHR_lights_punctual":{"lights":[{"name":"sun","type":"directional"},{"type":"point","color":[0.2,0.4,0.8],"intensity":3,"range":5},{"type":"spot","spot":{"innerConeAngle":0.1,"outerConeAngle":0.6}}]}},"nodes":[{"name":"lamp","extensions":{"KHR_lights_punctual":{"light":2}}}]}`)
	doc, err := Load(data, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(doc.Lights) != 3 || doc.Lights[0].Color != [3]float32{1, 1, 1} || doc.Lights[0].Intensity != 1 {
		t.Fatalf("lights = %#v", doc.Lights)
	}
	if doc.Lights[2].OuterCone == 0.0 || doc.Nodes[0].Light != 2 {
		t.Fatalf("spot/node = %#v, %d", doc.Lights[2], doc.Nodes[0].Light)
	}
}

func TestLoadKHRLightsPunctualValidation(t *testing.T) {
	tests := []struct {
		name, light, want string
	}{
		{"bad type", `{"type":"area"}`, "type"},
		{"negative intensity", `{"type":"point","intensity":-1}`, "intensity"},
		{"bad cone", `{"type":"spot","spot":{"innerConeAngle":1,"outerConeAngle":0.5}}`, "spot"},
		{"equal cones", `{"type":"spot","spot":{"innerConeAngle":0.5,"outerConeAngle":0.5}}`, "lights[0].spot"},
		{"outer past pi/2", `{"type":"spot","spot":{"outerConeAngle":1.6}}`, "lights[0].spot"},
		{"spot without spot", `{"type":"spot"}`, "lights[0].spot"},
		{"spot on point", `{"type":"point","spot":{}}`, "lights[0].spot"},
		{"zero range", `{"type":"point","range":0}`, "lights[0].range"},
		{"short color", `{"type":"point","color":[1,1]}`, "lights[0].color"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			data := []byte(`{"asset":{"version":"2.0"},"extensions":{"KHR_lights_punctual":{"lights":[` + tc.light + `]}}}`)
			_, err := Load(data, nil)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("Load error = %v, want path containing %q", err, tc.want)
			}
		})
	}
}

func TestLoadKHRLightsPunctualRejectsNodeIndex(t *testing.T) {
	data := []byte(`{"asset":{"version":"2.0"},"extensions":{"KHR_lights_punctual":{"lights":[{"type":"point"}]}},"nodes":[{"extensions":{"KHR_lights_punctual":{"light":1}}}]}`)
	_, err := Load(data, nil)
	if err == nil || !strings.Contains(err.Error(), "nodes[0]") {
		t.Fatalf("Load error = %v, want nodes[0] path", err)
	}
}

func TestLoadKHRLightsPunctualDefaults(t *testing.T) {
	data := []byte(`{"asset":{"version":"2.0"},"extensions":{"KHR_lights_punctual":{"lights":[{"type":"point"},{"type":"point","range":2.5},{"type":"spot","spot":{}}]}},"nodes":[{"name":"plain"}]}`)
	doc, err := Load(data, nil)
	if err != nil {
		t.Fatal(err)
	}
	if l := doc.Lights[0]; l.Range != 0 || l.Intensity != 1 || l.Color != [3]float32{1, 1, 1} {
		t.Fatalf("point without range = %+v, want unbounded white of 1", l)
	}
	if l := doc.Lights[1]; l.Range != 2.5 {
		t.Fatalf("point range = %v, want 2.5", l.Range)
	}
	if l := doc.Lights[2]; l.InnerCone != 0 || l.OuterCone != float32(math.Pi/4) {
		t.Fatalf("spot cones = %v, %v, want 0 and pi/4", l.InnerCone, l.OuterCone)
	}
	if doc.Nodes[0].Light != -1 {
		t.Fatalf("unlit node Light = %d, want -1", doc.Nodes[0].Light)
	}
}

func TestLoadKHRLightsPunctualRequired(t *testing.T) {
	data := []byte(`{"asset":{"version":"2.0"},"extensionsUsed":["KHR_lights_punctual"],"extensionsRequired":["KHR_lights_punctual"],"extensions":{"KHR_lights_punctual":{"lights":[{"type":"directional"}]}}}`)
	if _, err := Load(data, nil); err != nil {
		t.Fatalf("Load with KHR_lights_punctual required: %v", err)
	}
}
