package sceneformat_test

import (
	"bytes"
	"math"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
)

func cameraLensScene(fields string) []byte {
	return []byte("version: 4\nlayers:\n  - name: a\n    objects:\n      - id: c\n        camera:\n" + fields)
}

func TestCameraLensFieldsRoundTrip(t *testing.T) {
	data := cameraLensScene("          focalLength: 35\n          sensorWidth: 23.5\n          sensorHeight: 15.6\n          sensorFit: vertical\n          shiftX: 0.1\n          shiftY: -0.25\n")
	doc, err := sceneformat.Parse(data)
	if err != nil {
		t.Fatal(err)
	}
	c := doc.Layers[0].Objects[0].Camera
	if c.FocalLength == nil || *c.FocalLength != 35 || c.SensorWidth == nil || *c.SensorWidth != 23.5 || c.SensorHeight == nil || *c.SensorHeight != 15.6 || c.SensorFit != scene3d.SensorFitVertical || c.EffectiveShiftX() != 0.1 || c.EffectiveShiftY() != -0.25 {
		t.Fatalf("lens fields not decoded: %+v", c)
	}
	out, err := sceneformat.Encode(doc)
	if err != nil {
		t.Fatal(err)
	}
	again, err := sceneformat.Parse(out)
	if err != nil {
		t.Fatal(err)
	}
	out2, err := sceneformat.Encode(again)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(out, out2) {
		t.Fatalf("round trip changed output:\n%s\n---\n%s", out, out2)
	}
	clone := c.Clone()
	*clone.FocalLength = 85
	*clone.SensorWidth = 36
	*clone.SensorHeight = 24
	*clone.ShiftX = 0.5
	if *c.FocalLength != 35 || *c.SensorWidth != 23.5 || *c.SensorHeight != 15.6 || *c.ShiftX != 0.1 {
		t.Fatal("Clone shares lens pointers with the original")
	}
}

func TestCameraLensValidation(t *testing.T) {
	cases := []struct {
		name, fields, want string
	}{
		{"fov_and_focal", "          fov: 40\n          focalLength: 50\n", "cannot set both fov and focalLength"},
		{"sensor_width_without_focal", "          sensorWidth: 36\n", "sensorWidth requires focalLength"},
		{"sensor_height_without_focal", "          sensorHeight: 24\n", "sensorHeight requires focalLength"},
		{"sensor_width_zero_without_focal", "          sensorWidth: 0\n", "sensorWidth 0 must be finite and positive"},
		{"fit_without_focal", "          sensorFit: auto\n", "sensorFit requires focalLength"},
		{"focal_zero", "          focalLength: 0\n", "focalLength 0 must be finite and positive"},
		{"focal_negative", "          focalLength: -35\n", "focalLength -35 must be finite and positive"},
		{"focal_nan", "          focalLength: .nan\n", "focalLength NaN must be finite and positive"},
		{"focal_inf", "          focalLength: .inf\n", "focalLength +Inf must be finite and positive"},
		{"sensor_width_zero", "          focalLength: 50\n          sensorWidth: 0\n", "sensorWidth 0 must be finite and positive"},
		{"sensor_width_neg", "          focalLength: 50\n          sensorWidth: -36\n", "sensorWidth -36 must be finite and positive"},
		{"sensor_width_nan", "          focalLength: 50\n          sensorWidth: .nan\n", "sensorWidth NaN must be finite and positive"},
		{"sensor_height_zero", "          focalLength: 50\n          sensorHeight: 0\n", "sensorHeight 0 must be finite and positive"},
		{"sensor_height_neg", "          focalLength: 50\n          sensorHeight: -1\n", "sensorHeight -1 must be finite and positive"},
		{"sensor_height_inf", "          focalLength: 50\n          sensorHeight: .inf\n", "sensorHeight +Inf must be finite and positive"},
		{"bad_fit", "          focalLength: 50\n          sensorFit: diagonal\n", "sensorFit \"diagonal\" is invalid"},
		{"ortho_focal", "          projection: orthographic\n          focalLength: 50\n", "orthographic camera cannot set focalLength"},
		{"ortho_sensor_width", "          projection: orthographic\n          sensorWidth: 36\n", "orthographic camera cannot set sensorWidth"},
		{"ortho_sensor_height", "          projection: orthographic\n          sensorHeight: 24\n", "orthographic camera cannot set sensorHeight"},
		{"ortho_sensor_fit", "          projection: orthographic\n          sensorFit: auto\n", "orthographic camera cannot set sensorFit"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := sceneformat.Parse(cameraLensScene(tc.fields))
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("Parse error = %v, want substring %q", err, tc.want)
			}
		})
	}
	nan := float32(math.NaN())
	doc := &sceneformat.SceneDoc{Version: 4, Layers: []sceneformat.LayerDoc{{Name: "a", Objects: []sceneformat.ObjectDoc{{ID: "c", Camera: &sceneformat.Camera3DDoc{FocalLength: &nan}}}}}}
	if err := sceneformat.Validate(doc); err == nil {
		t.Fatal("Validate accepted NaN focalLength")
	}
}

func TestCameraFOVYDegrees(t *testing.T) {
	var none *sceneformat.Camera3DDoc
	if got := none.FOVYDegrees(16.0 / 9); got != 60 {
		t.Fatalf("nil camera FOVYDegrees = %v, want 60", got)
	}
	fov := &sceneformat.Camera3DDoc{FOV: sceneformat.Float32(42)}
	if got := fov.FOVYDegrees(9.0 / 16); got != 42 {
		t.Fatalf("fov camera FOVYDegrees = %v, want 42", got)
	}
	lens := &sceneformat.Camera3DDoc{FocalLength: sceneformat.Float32(50)}
	for _, tc := range []struct {
		aspect, want float32
	}{{16.0 / 9, 22.895}, {9.0 / 16, 39.598}} {
		if got := lens.FOVYDegrees(tc.aspect); !(math.Abs(float64(got-tc.want)) <= 0.01) {
			t.Fatalf("50 mm FOVYDegrees(%v) = %v, want about %v", tc.aspect, got, tc.want)
		}
	}
	vertical := &sceneformat.Camera3DDoc{FocalLength: sceneformat.Float32(24), SensorHeight: sceneformat.Float32(24), SensorFit: scene3d.SensorFitVertical}
	if got, want := vertical.FOVYDegrees(16.0/9), float32(2*math.Atan(0.5)*180/math.Pi); !(math.Abs(float64(got-want)) <= 1e-3) {
		t.Fatalf("vertical fit FOVYDegrees = %v, want %v", got, want)
	}
	horiz := &sceneformat.Camera3DDoc{FocalLength: sceneformat.Float32(50), SensorWidth: sceneformat.Float32(36), SensorFit: scene3d.SensorFitHorizontal}
	wantH := float32(2 * math.Atan(36.0/(2*50.0*(9.0/16.0))) * 180 / math.Pi)
	if got := horiz.FOVYDegrees(9.0 / 16); !(math.Abs(float64(got-wantH)) <= 1e-3) {
		t.Fatalf("horizontal fit 9:16 FOVYDegrees = %v, want %v", got, wantH)
	}
}

func TestMergeCameraLensFields(t *testing.T) {
	makeDoc := func(cam *sceneformat.Camera3DDoc) *sceneformat.SceneDoc {
		return &sceneformat.SceneDoc{
			Version: sceneformat.CurrentVersion,
			Layers:  []sceneformat.LayerDoc{{Name: "world", Objects: []sceneformat.ObjectDoc{{ID: "cam", Camera: cam}}}},
		}
	}
	base := makeDoc(&sceneformat.Camera3DDoc{FocalLength: sceneformat.Float32(50), SensorWidth: sceneformat.Float32(36)})
	ours := makeDoc(&sceneformat.Camera3DDoc{FocalLength: sceneformat.Float32(35), SensorWidth: sceneformat.Float32(36)})
	theirs := makeDoc(&sceneformat.Camera3DDoc{FocalLength: sceneformat.Float32(50), SensorWidth: sceneformat.Float32(23.5), SensorFit: scene3d.SensorFitHorizontal})
	res, err := sceneformat.Merge(base, ours, theirs)
	if err != nil {
		t.Fatalf("Merge: %v", err)
	}
	if len(res.Conflicts) != 0 {
		t.Fatalf("unexpected conflicts: %+v", res.Conflicts)
	}
	got := res.Doc.Layers[0].Objects[0].Camera
	if got.FocalLength == nil || *got.FocalLength != 35 || got.SensorWidth == nil || *got.SensorWidth != 23.5 || got.SensorFit != scene3d.SensorFitHorizontal {
		t.Fatalf("merged camera = %+v", got)
	}
}
