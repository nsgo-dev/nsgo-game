package scenemodel

import "github.com/nsgo-dev/nsgo-game/pkg/sceneformat"

// RayKinds is a set of the kinds of rays the path tracer (lightbake.RenderCamera) sends into a scene.
type RayKinds uint8

const (
	// RayCamera is a ray from the camera, also after it passed through alpha-blended surfaces or cutout holes.
	RayCamera RayKinds = 1 << iota
	// RayDiffuse is a ray that left a surface by diffuse reflection, subsurface scattering or sheen.
	RayDiffuse
	// RayGlossy is a ray that left a surface by specular reflection.
	RayGlossy
	// RayTransmission is a ray that crossed a refracting surface.
	RayTransmission
	// RayShadow is a ray toward a light, which an object it sees blocks.
	RayShadow

	// RayPaths is every kind of ray that carries light to the camera, all but RayShadow.
	RayPaths = RayCamera | RayDiffuse | RayGlossy | RayTransmission
)

// RayFlags is how an object takes part in a path-traced image, from ObjectDoc.RayVisibility, Holdout and ShadowCatcher. The zero value is an ordinary object that every ray sees. The rasterizer ignores it.
type RayFlags struct {
	// Hidden is the kinds of rays that pass through the object as if it were not there.
	Hidden RayKinds
	// Holdout makes the object cut a hole in the image where the camera sees it.
	Holdout bool
	// ShadowCatcher makes the object invisible in the image but for the shadows other objects cast on it.
	ShadowCatcher bool
}

func rayFlagsFromDoc(o *sceneformat.ObjectDoc) RayFlags {
	f := RayFlags{Holdout: o.Holdout, ShadowCatcher: o.ShadowCatcher}
	v := o.RayVisibility
	if v == nil {
		return f
	}
	for _, k := range []struct {
		seen *bool
		kind RayKinds
	}{
		{v.Camera, RayCamera},
		{v.Diffuse, RayDiffuse},
		{v.Glossy, RayGlossy},
		{v.Transmission, RayTransmission},
		{v.Shadow, RayShadow},
	} {
		if k.seen != nil && !*k.seen {
			f.Hidden |= k.kind
		}
	}
	return f
}
