package lightbake

import (
	"errors"
	"fmt"
	"math"

	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
)

// ApplySceneCamera sets Panorama, DepthOfField, Aperture and Shutter from what the scene file gives camera c, for a render from cam, the camera c.SceneCamera returned. An option the file leaves out keeps its value. Set Width and Height first, since the blur of an fStop panorama depends on them.
//
// A camera's motionBlur is in frames, whose length the scene file does not know: pose moves the scene to a time in frames from the one being rendered and returns the camera then, as [CameraShutter.Pose] does. A nil pose renders a still, without motion blur.
//
// Equirectangular and mirror-ball panoramas have no lens, so their depth of field is left out, as in Blender.
func (o *CameraRenderOptions) ApplySceneCamera(c *scenemodel.Camera, cam *scene3d.Camera, pose func(frames float64) (*scene3d.Camera, error)) error {
	if c == nil || cam == nil {
		return errors.New("lightbake: nil scene camera")
	}
	if p := c.Doc.Panorama; p != nil {
		panorama, err := scenePanorama(p)
		if err != nil {
			return err
		}
		o.Panorama = panorama
	}
	lensless := o.Panorama.Kind == PanoramaEquirectangular || o.Panorama.Kind == PanoramaMirrorBall
	if lensless {
		o.DepthOfField, o.Aperture = nil, CameraAperture{}
	} else if dof, ok := c.DepthOfField(cam, 1); ok {
		if fStop := float64(c.Doc.DOF.FStop); fStop > 0 && o.Panorama.Kind != PanoramaNone {
			// LensBlur is a fraction of the frame's height, which a panorama maps to angles in its own way, so take it from the radius of the opening.
			p, err := o.Panorama.normalized()
			if err != nil {
				return err
			}
			if o.Width <= 0 || o.Height <= 0 {
				return errors.New("lightbake: set Width and Height before applying a panoramic scene camera with an fStop")
			}
			full := *o
			full.Panorama, full.DepthOfField = p, nil
			pc := newPanoramaCamera(cam, full)
			_, step := pc.axisSteps()
			dof.LensBlur = float32(sceneFocalLength(c, cam, p) / (2 * fStop) / 1000 / (pc.height * float64(dof.FocusDistance) * step))
		}
		o.DepthOfField = &dof
		o.Aperture.Blades = c.Doc.DOF.Blades
		o.Aperture.BladeRotation = float64(c.Doc.DOF.BladeRotation) * math.Pi / 180
	}
	if m := c.Doc.MotionBlur; m != nil && pose != nil {
		opens, closes := m.Interval()
		o.Shutter = &CameraShutter{Open: opens, Close: closes, Steps: m.Steps, Pose: pose}
	}
	return nil
}

// sceneFocalLength returns the focal length in millimeters that c's fStop divides: that of an equisolid fisheye, the authored one, or the one a 24 mm tall frame gives the field of view, as [scenemodel.Camera.DepthOfField] takes it.
func sceneFocalLength(c *scenemodel.Camera, cam *scene3d.Camera, p CameraPanorama) float64 {
	switch {
	case p.Kind == PanoramaFisheyeEquisolid:
		return p.FocalLength
	case c.Doc.FocalLength != nil:
		return float64(*c.Doc.FocalLength)
	}
	return 12 / math.Tan(float64(cam.Projection.FOVY)/2)
}

func scenePanorama(d *sceneformat.PanoramaDoc) (CameraPanorama, error) {
	rad := func(degrees float32) float64 { return float64(degrees) * math.Pi / 180 }
	k := d.Polynomial
	p := CameraPanorama{
		LongitudeMin: rad(d.LongitudeMin), LongitudeMax: rad(d.LongitudeMax),
		LatitudeMin: rad(d.LatitudeMin), LatitudeMax: rad(d.LatitudeMax),
		HeightMin: float64(d.HeightMin), HeightMax: float64(d.HeightMax),
		FieldOfView: rad(d.FieldOfView),
		FocalLength: float64(d.FocalLength),
		SensorSize:  float64(d.SensorSize),
		Polynomial:  [5]float64{float64(k.K0), float64(k.K1), float64(k.K2), float64(k.K3), float64(k.K4)},
	}
	for kind := PanoramaEquirectangular; kind <= PanoramaCylindrical; kind++ {
		if kind.String() == string(d.Kind) {
			p.Kind = kind
			return p, nil
		}
	}
	return CameraPanorama{}, fmt.Errorf("lightbake: unknown panorama kind %q", d.Kind)
}
