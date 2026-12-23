package scenemodel

import (
	"encoding/json"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
)

type exportGLTFPerspective struct {
	AspectRatio float32 `json:"aspectRatio,omitempty"`
	YFOV        float32 `json:"yfov"`
	ZFar        float32 `json:"zfar,omitempty"`
	ZNear       float32 `json:"znear"`
}

type exportGLTFOrthographic struct {
	XMag  float32 `json:"xmag"`
	YMag  float32 `json:"ymag"`
	ZFar  float32 `json:"zfar"`
	ZNear float32 `json:"znear"`
}

type exportGLTFCamera struct {
	Name         string                  `json:"name,omitempty"`
	Type         string                  `json:"type"`
	Perspective  *exportGLTFPerspective  `json:"perspective,omitempty"`
	Orthographic *exportGLTFOrthographic `json:"orthographic,omitempty"`
	Extras       json.RawMessage         `json:"extras,omitempty"`
}

// sceneCameraToGLTF converts a scene camera object into a glTF camera named after its object, or fallbackName when it has none: an orthographic camera with half its orthoHeight as xmag and ymag, or a perspective camera with its field of view, defaulting a non-positive size or field of view and a far plane not past the near plane.
func sceneCameraToGLTF(cam *Camera, fallbackName string) (exportGLTFCamera, error) {
	name := cam.Object
	if name == "" {
		name = fallbackName
	}
	near := cam.Doc.EffectiveNear()
	far := cam.Doc.EffectiveFar()
	if err := encodeFiniteFloat32("camera near", near); err != nil {
		return exportGLTFCamera{}, err
	}
	if err := encodeFiniteFloat32("camera far", far); err != nil {
		return exportGLTFCamera{}, err
	}
	gc := exportGLTFCamera{Name: name}
	if cam.Doc.EffectiveProjection() == sceneformat.ProjectionOrthographic {
		orthoH := cam.Doc.EffectiveOrthoHeight()
		if err := encodeFiniteFloat32("camera orthoHeight", orthoH); err != nil {
			return exportGLTFCamera{}, err
		}
		halfH := orthoH * 0.5
		if halfH <= 0 {
			halfH = 1
		}
		if near < 0 {
			near = 0
		}
		if far <= near {
			far = near + 1000
		}
		gc.Type = "orthographic"
		gc.Orthographic = &exportGLTFOrthographic{
			XMag:  canonFloat32(halfH),
			YMag:  canonFloat32(halfH),
			ZNear: canonFloat32(near),
			ZFar:  canonFloat32(far),
		}
		return gc, nil
	}
	fov := math3d.DegToRad(cam.Doc.EffectiveFOV())
	if err := encodeFiniteFloat32("camera fov", fov); err != nil {
		return exportGLTFCamera{}, err
	}
	if fov <= 0 {
		fov = math3d.DegToRad(60)
	}
	if near <= 0 {
		near = 0.1
	}
	if far <= near {
		far = near + 1000
	}
	gc.Type = "perspective"
	gc.Perspective = &exportGLTFPerspective{
		YFOV:  canonFloat32(fov),
		ZNear: canonFloat32(near),
		ZFar:  canonFloat32(far),
	}
	return gc, nil
}

// projectionCameraToGLTF converts proj, such as a GLBCameraNode's projection, into a glTF camera named name, defaulting unset sizes, aspect, field of view and clip planes.
func projectionCameraToGLTF(name string, proj scene3d.Projection) (exportGLTFCamera, error) {
	gc := exportGLTFCamera{Name: name}
	aspect := proj.Aspect
	if err := encodeFiniteFloat32("camera aspect", aspect); err != nil {
		return exportGLTFCamera{}, err
	}
	near := proj.Near
	far := proj.Far
	if err := encodeFiniteFloat32("camera near", near); err != nil {
		return exportGLTFCamera{}, err
	}
	if err := encodeFiniteFloat32("camera far", far); err != nil {
		return exportGLTFCamera{}, err
	}
	if proj.Kind == scene3d.ProjectionOrthographic {
		orthoH := proj.OrthoHeight
		if err := encodeFiniteFloat32("camera orthoHeight", orthoH); err != nil {
			return exportGLTFCamera{}, err
		}
		if orthoH <= 0 {
			orthoH = 2
		}
		if aspect <= 0 {
			aspect = 1
		}
		if near == 0 && far == 0 {
			near, far = 0.1, 1000
		} else {
			if near < 0 {
				near = 0
			}
			if far <= near {
				far = near + 1000
			}
		}
		halfH := orthoH * 0.5
		gc.Type = "orthographic"
		gc.Orthographic = &exportGLTFOrthographic{
			XMag:  canonFloat32(halfH * aspect),
			YMag:  canonFloat32(halfH),
			ZNear: canonFloat32(near),
			ZFar:  canonFloat32(far),
		}
		return gc, nil
	}
	fovY := proj.FOVY
	if err := encodeFiniteFloat32("camera fovY", fovY); err != nil {
		return exportGLTFCamera{}, err
	}
	if fovY <= 0 {
		fovY = math3d.DegToRad(60)
	}
	if near <= 0 {
		near = 0.1
	}
	if far <= near {
		far = near + 1000
	}
	gc.Type = "perspective"
	p := &exportGLTFPerspective{
		YFOV:  canonFloat32(fovY),
		ZNear: canonFloat32(near),
		ZFar:  canonFloat32(far),
	}
	if aspect > 0 {
		p.AspectRatio = canonFloat32(aspect)
	}
	gc.Perspective = p
	return gc, nil
}
