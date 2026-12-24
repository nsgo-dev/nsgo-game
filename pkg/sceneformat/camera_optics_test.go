package sceneformat_test

import (
	"errors"
	"math"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
)

const opticsSceneYAML = `version: 4
layers:
  - name: world
    objects:
      - id: cam
        camera:
          dof:
            maxBlur: 4
            blades: 6
            bladeRotation: 15
          panorama:
            kind: equirectangular
            longitudeMin: -90
            longitudeMax: 90
          motionBlur:
            shutter: 0.5
            position: start
            steps: 5
`

func TestCameraOpticsRoundTrip(t *testing.T) {
	doc, err := sceneformat.Parse([]byte(opticsSceneYAML))
	if err != nil {
		t.Fatal(err)
	}
	cam := doc.Layers[0].Objects[0].Camera
	if cam.DOF.Blades != 6 || cam.DOF.BladeRotation != 15 || *cam.Panorama != (sceneformat.PanoramaDoc{Kind: sceneformat.PanoramaEquirectangular, LongitudeMin: -90, LongitudeMax: 90}) || *cam.MotionBlur != (sceneformat.MotionBlurDoc{Shutter: 0.5, Position: sceneformat.ShutterStart, Steps: 5}) {
		t.Fatalf("parsed camera = %+v", cam)
	}
	out, err := sceneformat.Encode(doc)
	if err != nil {
		t.Fatal(err)
	}
	again, err := sceneformat.Parse(out)
	if err != nil {
		t.Fatalf("%v in\n%s", err, out)
	}
	got := again.Layers[0].Objects[0].Camera
	if *got.DOF != *cam.DOF || *got.Panorama != *cam.Panorama || *got.MotionBlur != *cam.MotionBlur {
		t.Fatalf("round trip changed the camera:\n%s", out)
	}
	if strings.Contains(string(out), "polynomial") {
		t.Errorf("an unset polynomial is written:\n%s", out)
	}
	clone := cam.Clone()
	clone.Panorama.LongitudeMin, clone.MotionBlur.Steps = 0, 0
	if cam.Panorama.LongitudeMin != -90 || cam.MotionBlur.Steps != 5 {
		t.Error("Clone shares the optics")
	}
}

func TestCameraOpticsValidation(t *testing.T) {
	nan := float32(math.NaN())
	check := func(name, field string, cam sceneformat.Camera3DDoc) {
		t.Helper()
		doc := &sceneformat.SceneDoc{Version: 4, Layers: []sceneformat.LayerDoc{{Name: "a", Objects: []sceneformat.ObjectDoc{{ID: "c", Camera: &cam}}}}}
		err := sceneformat.Validate(doc)
		if field == "" {
			if err != nil {
				t.Errorf("%s: %v", name, err)
			}
			return
		}
		var fe *sceneformat.FieldError
		if !errors.As(err, &fe) || strings.Join(fe.Path, ".") != "layers.0.objects.0.camera."+field {
			t.Errorf("%s: error %v, want one at %s", name, err, field)
		}
	}
	panorama := func(p sceneformat.PanoramaDoc) sceneformat.Camera3DDoc {
		return sceneformat.Camera3DDoc{Panorama: &p}
	}
	check("mirror ball", "", panorama(sceneformat.PanoramaDoc{Kind: sceneformat.PanoramaMirrorBall}))
	check("equidistant", "", panorama(sceneformat.PanoramaDoc{Kind: sceneformat.PanoramaFisheyeEquidistant, FieldOfView: 360}))
	check("equisolid", "", panorama(sceneformat.PanoramaDoc{Kind: sceneformat.PanoramaFisheyeEquisolid, FocalLength: 8, SensorSize: 24}))
	check("polynomial", "", panorama(sceneformat.PanoramaDoc{Kind: sceneformat.PanoramaFisheyePolynomial, Polynomial: sceneformat.PanoramaPolynomialDoc{K1: 0.1}}))
	check("cylindrical", "", panorama(sceneformat.PanoramaDoc{Kind: sceneformat.PanoramaCylindrical, HeightMin: -2, HeightMax: 1}))
	check("no kind", "panorama.kind", panorama(sceneformat.PanoramaDoc{}))
	check("unused field", "panorama.fieldOfView", panorama(sceneformat.PanoramaDoc{Kind: sceneformat.PanoramaEquirectangular, FieldOfView: 90}))
	check("NaN", "panorama.fieldOfView", panorama(sceneformat.PanoramaDoc{Kind: sceneformat.PanoramaFisheyeEquidistant, FieldOfView: nan}))
	check("latitude beyond the pole", "panorama.latitudeMax", panorama(sceneformat.PanoramaDoc{Kind: sceneformat.PanoramaEquirectangular, LatitudeMax: 91}))
	check("longitudes reversed", "panorama.longitudeMax", panorama(sceneformat.PanoramaDoc{Kind: sceneformat.PanoramaEquirectangular, LongitudeMin: 90, LongitudeMax: -90}))
	check("more than a turn", "panorama.longitudeMax", panorama(sceneformat.PanoramaDoc{Kind: sceneformat.PanoramaCylindrical, LongitudeMin: -200, LongitudeMax: 200}))
	check("empty polynomial", "panorama.polynomial", panorama(sceneformat.PanoramaDoc{Kind: sceneformat.PanoramaFisheyePolynomial, Polynomial: sceneformat.PanoramaPolynomialDoc{K0: 1}}))
	check("polynomial lens without k1", "panorama.polynomial.k1", sceneformat.Camera3DDoc{DOF: &sceneformat.DOFDoc{MaxBlur: 1}, Panorama: &sceneformat.PanoramaDoc{Kind: sceneformat.PanoramaFisheyePolynomial, Polynomial: sceneformat.PanoramaPolynomialDoc{K2: 1}}})
	check("orthographic", "panorama", sceneformat.Camera3DDoc{Projection: sceneformat.ProjectionOrthographic, Panorama: &sceneformat.PanoramaDoc{Kind: sceneformat.PanoramaMirrorBall}})

	check("two blades", "dof.blades", sceneformat.Camera3DDoc{DOF: &sceneformat.DOFDoc{Blades: 2}})
	check("rotation without blades", "dof.bladeRotation", sceneformat.Camera3DDoc{DOF: &sceneformat.DOFDoc{BladeRotation: 5}})
	check("NaN rotation", "dof.bladeRotation", sceneformat.Camera3DDoc{DOF: &sceneformat.DOFDoc{Blades: 5, BladeRotation: nan}})

	check("shutter", "", sceneformat.Camera3DDoc{MotionBlur: &sceneformat.MotionBlurDoc{Shutter: 0.5}})
	check("no shutter", "motionBlur.shutter", sceneformat.Camera3DDoc{MotionBlur: &sceneformat.MotionBlurDoc{}})
	check("position", "motionBlur.position", sceneformat.Camera3DDoc{MotionBlur: &sceneformat.MotionBlurDoc{Shutter: 1, Position: "middle"}})
	check("one step", "motionBlur.steps", sceneformat.Camera3DDoc{MotionBlur: &sceneformat.MotionBlurDoc{Shutter: 1, Steps: 1}})
}

func TestMotionBlurInterval(t *testing.T) {
	for position, want := range map[sceneformat.ShutterPosition][2]float64{"": {-0.25, 0.25}, sceneformat.ShutterCenter: {-0.25, 0.25}, sceneformat.ShutterStart: {0, 0.5}, sceneformat.ShutterEnd: {-0.5, 0}} {
		opens, closes := (&sceneformat.MotionBlurDoc{Shutter: 0.5, Position: position}).Interval()
		if got := [2]float64{opens, closes}; got != want {
			t.Errorf("position %q: %v, want %v", position, got, want)
		}
	}
}

func TestMergeCameraOptics(t *testing.T) {
	makeDoc := func(cam *sceneformat.Camera3DDoc) *sceneformat.SceneDoc {
		return &sceneformat.SceneDoc{Version: sceneformat.CurrentVersion, Layers: []sceneformat.LayerDoc{{Name: "world", Objects: []sceneformat.ObjectDoc{{ID: "cam", Camera: cam}}}}}
	}
	res, err := sceneformat.Merge(makeDoc(&sceneformat.Camera3DDoc{}),
		makeDoc(&sceneformat.Camera3DDoc{Panorama: &sceneformat.PanoramaDoc{Kind: sceneformat.PanoramaMirrorBall}}),
		makeDoc(&sceneformat.Camera3DDoc{MotionBlur: &sceneformat.MotionBlurDoc{Shutter: 0.5}}))
	if err != nil || len(res.Conflicts) != 0 {
		t.Fatalf("Merge: %v, conflicts %+v", err, res.Conflicts)
	}
	if got := res.Doc.Layers[0].Objects[0].Camera; got.Panorama == nil || got.MotionBlur == nil {
		t.Fatalf("merged camera = %+v, want both sides' optics", got)
	}
}
