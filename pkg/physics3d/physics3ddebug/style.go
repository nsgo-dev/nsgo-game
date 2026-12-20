package physics3ddebug

import "github.com/nsgo-dev/nsgo/core"

const defaultSphereSegments = 24

// DebugStyle configures the colors, stroke width, and tessellation used by
// physics3d debug drawing functions. Zero-valued fields fall back to
// DefaultDebugStyle().
type DebugStyle struct {
	BoxColor     core.Color
	SphereColor  core.Color
	CapsuleColor core.Color
	// HullColor draws convex hulls.
	HullColor core.Color
	// CylinderColor draws cylinders.
	CylinderColor  core.Color
	ContactColor   core.Color
	NormalColor    core.Color
	RayColor       core.Color
	LineWidth      float32
	SphereSegments int
	NormalLength   float32
	// DepthNO clips at the near plane of an OpenGL-style [-1, 1] depth projection (clip z >= -w), such as math3d.PerspectiveNO or math3d.OrthoNO, as render3d.ProjectSegmentNO does. By default lines and markers clip for [0, 1] depth (clip z >= 0), matching math3d.Perspective, math3d.Ortho and the render3d cameras.
	DepthNO bool
}

// DefaultDebugStyle returns a high-contrast DebugStyle suitable for overlaying
// 3D collider wireframes on a game scene.
func DefaultDebugStyle() DebugStyle {
	return DebugStyle{
		BoxColor:       core.RGB(0x22C55E),
		SphereColor:    core.RGB(0x38BDF8),
		CapsuleColor:   core.RGB(0xFACC15),
		HullColor:      core.RGB(0xA78BFA),
		CylinderColor:  core.RGB(0x2DD4BF),
		ContactColor:   core.RGB(0xEF4444),
		NormalColor:    core.RGB(0xF97316),
		RayColor:       core.RGB(0xE879F9),
		LineWidth:      1.5,
		SphereSegments: defaultSphereSegments,
		NormalLength:   0.5,
	}
}
