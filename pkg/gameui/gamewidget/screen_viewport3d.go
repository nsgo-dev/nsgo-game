package gamewidget

import (
	"errors"
	"fmt"
	"math"
	"slices"
	"strconv"

	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo/core"
	"go.yaml.in/yaml/v3"
)

// ScreenCamera3DDoc configures the initial 3D camera, turntable/orbit, or orthographic top-down minimap
// preset on a viewport3d node in a *.screen.yaml document.
type ScreenCamera3DDoc struct {
	// Preset selects how the camera is constructed: custom (default), turntable, minimap (orthographic top-down), or scene (the scene file's active camera; orbit fields and interaction do not move it).
	Preset string `yaml:"preset,omitempty" schema:"enum=custom|turntable|minimap|scene"`
	// Target is the 3D world point [x, y, z] the camera looks at or orbits around.
	Target *[3]float32 `yaml:"target,omitempty" schema:"minItems=3,maxItems=3"`
	// Distance is the initial distance from Target in perspective modes (or altitude above Target in minimap mode, max(20, orthoHeight) when omitted).
	Distance float32 `yaml:"distance,omitempty" schema:"exclusiveMinimum=0"`
	// MinDistance is the closest zoom distance allowed in perspective modes.
	MinDistance float32 `yaml:"minDistance,omitempty" schema:"exclusiveMinimum=0"`
	// MaxDistance is the farthest zoom distance allowed in perspective modes.
	MaxDistance float32 `yaml:"maxDistance,omitempty" schema:"exclusiveMinimum=0"`
	// Yaw is the initial horizontal azimuth angle in radians around +Y.
	Yaw float32 `yaml:"yaw,omitempty"`
	// Pitch is the initial elevation angle in radians above the XZ plane.
	Pitch float32 `yaml:"pitch,omitempty"`
	// FOV is the vertical field of view in degrees (0..180) for perspective modes (0 defaults to 45 degrees).
	FOV float32 `yaml:"fov,omitempty" schema:"exclusiveMinimum=0,exclusiveMaximum=180"`
	// OrthoHeight is the vertical world span for orthographic minimap cameras (0 defaults to 20).
	OrthoHeight float32 `yaml:"orthoHeight,omitempty" schema:"exclusiveMinimum=0"`
	// Near is the near clip plane distance (0 defaults to 0.1).
	Near float32 `yaml:"near,omitempty" schema:"exclusiveMinimum=0"`
	// Far is the far clip plane distance (0 defaults to 1000).
	Far float32 `yaml:"far,omitempty" schema:"exclusiveMinimum=0"`
	// AutoRotateSpeed rotates the camera continuously around +Y in radians per second when non-zero.
	AutoRotateSpeed float32 `yaml:"autoRotateSpeed,omitempty"`
}

func validateScreenCamera3D(nodeID string, c *ScreenCamera3DDoc, fieldPath func(...any) string) error {
	if c == nil {
		return nil
	}
	if c.Preset != "" {
		if _, ok := ParseSubViewport3DCameraPreset(c.Preset); !ok {
			return loaderr.Errorf(fieldPath("camera", "preset"), "use one of custom, turntable, minimap, or scene", "gameui: node %q camera has unknown preset %q", nodeID, c.Preset)
		}
	}
	if c.Target != nil {
		for i, v := range *c.Target {
			if !isFinite32(v) {
				return loaderr.Errorf(fieldPath("camera", "target", i), "set camera.target coordinates to finite numbers", "gameui: node %q camera.target[%d] must be finite", nodeID, i)
			}
		}
	}
	if !isNonNegFinite32(c.Distance) {
		return loaderr.Errorf(fieldPath("camera", "distance"), "set camera.distance to a positive finite number", "gameui: node %q camera.distance must be positive, got %v", nodeID, c.Distance)
	}
	if !isNonNegFinite32(c.MinDistance) {
		return loaderr.Errorf(fieldPath("camera", "minDistance"), "set camera.minDistance to a positive finite number", "gameui: node %q camera.minDistance must be positive, got %v", nodeID, c.MinDistance)
	}
	if !isNonNegFinite32(c.MaxDistance) {
		return loaderr.Errorf(fieldPath("camera", "maxDistance"), "set camera.maxDistance to a positive finite number", "gameui: node %q camera.maxDistance must be positive, got %v", nodeID, c.MaxDistance)
	}
	if c.MinDistance > 0 && c.MaxDistance > 0 && c.MinDistance > c.MaxDistance {
		return loaderr.Errorf(fieldPath("camera", "maxDistance"), "set camera.maxDistance greater than or equal to camera.minDistance", "gameui: node %q camera distance range [%v, %v] requires minDistance <= maxDistance", nodeID, c.MinDistance, c.MaxDistance)
	}
	if !isFinite32(c.Yaw) {
		return loaderr.Errorf(fieldPath("camera", "yaw"), "set camera.yaw to a finite angle in radians", "gameui: node %q camera.yaw must be finite", nodeID)
	}
	if !isFinite32(c.Pitch) {
		return loaderr.Errorf(fieldPath("camera", "pitch"), "set camera.pitch to a finite angle in radians", "gameui: node %q camera.pitch must be finite", nodeID)
	}
	if !isNonNegFinite32(c.FOV) || c.FOV >= 180 {
		return loaderr.Errorf(fieldPath("camera", "fov"), "set camera.fov to a vertical field of view in degrees between 0 and 180 (exclusive)", "gameui: node %q camera.fov must be in (0, 180), got %v", nodeID, c.FOV)
	}
	if !isNonNegFinite32(c.OrthoHeight) {
		return loaderr.Errorf(fieldPath("camera", "orthoHeight"), "set camera.orthoHeight to a positive finite number", "gameui: node %q camera.orthoHeight must be positive, got %v", nodeID, c.OrthoHeight)
	}
	if !isNonNegFinite32(c.Near) {
		return loaderr.Errorf(fieldPath("camera", "near"), "set camera.near to a positive finite clip plane distance", "gameui: node %q camera.near must be positive, got %v", nodeID, c.Near)
	}
	if !isNonNegFinite32(c.Far) {
		return loaderr.Errorf(fieldPath("camera", "far"), "set camera.far to a positive finite clip plane distance", "gameui: node %q camera.far must be positive, got %v", nodeID, c.Far)
	}
	if c.Near > 0 && c.Far > 0 && c.Near >= c.Far {
		return loaderr.Errorf(fieldPath("camera", "far"), "set camera.far greater than camera.near", "gameui: node %q camera clip range [%v, %v] requires near < far", nodeID, c.Near, c.Far)
	}
	if !isFinite32(c.AutoRotateSpeed) {
		return loaderr.Errorf(fieldPath("camera", "autoRotateSpeed"), "set camera.autoRotateSpeed to a finite angular speed in radians per second", "gameui: node %q camera.autoRotateSpeed must be finite", nodeID)
	}
	return nil
}

func checkScreenYAMLPositiveCamera3D(cam *yaml.Node, camPath []any) error {
	if cam == nil || cam.Kind != yaml.MappingNode {
		return nil
	}
	for j := 0; j+1 < len(cam.Content); j += 2 {
		k := cam.Content[j]
		v := cam.Content[j+1]
		switch k.Value {
		case "target":
			if v.Kind == yaml.SequenceNode && len(v.Content) != 3 {
				fp := append(slices.Clone(camPath), "target")
				return &loaderr.Error{
					Line:    v.Line,
					Column:  v.Column,
					Field:   loaderr.Path(fp...),
					Problem: fmt.Sprintf("gameui: viewport3d camera.target must have 3 elements [x, y, z], got %d", len(v.Content)),
					Fix:     "set camera.target to a 3-element array [x, y, z], or omit it",
				}
			}
		case "distance", "minDistance", "maxDistance", "fov", "orthoHeight", "near", "far":
			fv, err := strconv.ParseFloat(v.Value, 64)
			if (err == nil || errors.Is(err, strconv.ErrRange)) && (fv <= 0 || float32(fv) <= 0) {
				fp := append(slices.Clone(camPath), k.Value)
				return &loaderr.Error{
					Line:    v.Line,
					Column:  v.Column,
					Field:   loaderr.Path(fp...),
					Problem: fmt.Sprintf("gameui: viewport3d camera.%s must be positive, got %s", k.Value, v.Value),
					Fix:     fmt.Sprintf("set camera.%s to a positive number, or omit it", k.Value),
				}
			}
		}
	}
	return nil
}

func cloneScreenCamera3D(c *ScreenCamera3DDoc) *ScreenCamera3DDoc {
	if c == nil {
		return nil
	}
	cp := *c
	if c.Target != nil {
		t := *c.Target
		cp.Target = &t
	}
	return &cp
}

func canonicalizeScreenCamera3D(c *ScreenCamera3DDoc) *ScreenCamera3DDoc {
	if c == nil {
		return nil
	}
	cp := cloneScreenCamera3D(c)
	if cp.Preset == "" &&
		cp.Target == nil &&
		cp.Distance == 0 &&
		cp.MinDistance == 0 &&
		cp.MaxDistance == 0 &&
		cp.Yaw == 0 &&
		cp.Pitch == 0 &&
		cp.FOV == 0 &&
		cp.OrthoHeight == 0 &&
		cp.Near == 0 &&
		cp.Far == 0 &&
		cp.AutoRotateSpeed == 0 {
		return nil
	}
	return cp
}

func buildSubViewport3DNode(n ScreenNodeDoc, width float32, bgColor core.Color, hidden bool, opts ScreenBuildOptions) (*SubViewport3D, error) {
	vp := NewSubViewport3D(nil)
	vp.ScenePath = n.Scene
	vp.Width = width
	vp.Height = n.Height
	vp.Hidden = hidden
	vp.FocusOrder = n.FocusOrder
	vp.Background = bgColor
	vp.CornerRadius = n.CornerRadius
	vp.TransparentBackground = n.TransparentBackground
	vp.MSAA = n.MSAA
	vp.RefreshRate = n.RefreshRate

	if n.RenderMode != "" {
		if m, ok := ParseSubViewport3DMode(n.RenderMode); ok {
			vp.Mode = m
		}
	}
	if n.UpdateMode != "" {
		if m, ok := ParseSubViewport3DUpdateMode(n.UpdateMode); ok {
			vp.UpdateMode = m
		}
	}
	if n.Interaction != "" {
		if m, ok := ParseSubViewport3DInteraction(n.Interaction); ok {
			vp.Interaction = m
		}
	}
	if n.Camera != nil {
		if n.Camera.Preset != "" {
			if p, ok := ParseSubViewport3DCameraPreset(n.Camera.Preset); ok {
				vp.Preset = p
			}
		}
		if n.Camera.Target != nil {
			vp.Orbit.Target = math3d.Vec3{X: n.Camera.Target[0], Y: n.Camera.Target[1], Z: n.Camera.Target[2]}
		}
		if n.Camera.Distance > 0 {
			vp.Orbit.Distance = n.Camera.Distance
		}
		if n.Camera.MinDistance > 0 {
			vp.Orbit.MinDistance = n.Camera.MinDistance
		} else if n.Camera.Distance > 0 && n.Camera.Distance < vp.Orbit.MinDistance {
			vp.Orbit.MinDistance = n.Camera.Distance
		}
		if n.Camera.MaxDistance > 0 {
			vp.Orbit.MaxDistance = n.Camera.MaxDistance
		} else if n.Camera.Distance > 0 && n.Camera.Distance > vp.Orbit.MaxDistance {
			vp.Orbit.MaxDistance = n.Camera.Distance
		}
		vp.Orbit.Yaw = n.Camera.Yaw
		vp.Orbit.Pitch = n.Camera.Pitch
		if n.Camera.FOV > 0 {
			vp.Orbit.FOVY = n.Camera.FOV * math.Pi / 180
		}
		if n.Camera.OrthoHeight > 0 {
			vp.Orbit.OrthoHeight = n.Camera.OrthoHeight
			if n.Camera.OrthoHeight < vp.Orbit.MinOrthoHeight {
				vp.Orbit.MinOrthoHeight = n.Camera.OrthoHeight
			}
			if n.Camera.OrthoHeight > vp.Orbit.MaxOrthoHeight {
				vp.Orbit.MaxOrthoHeight = n.Camera.OrthoHeight
			}
		}
		if n.Camera.Near > 0 {
			vp.Orbit.Near = n.Camera.Near
		}
		if n.Camera.Far > 0 {
			vp.Orbit.Far = n.Camera.Far
		}
		if vp.Preset == SubViewport3DPresetMinimap && n.Camera.Distance <= 0 {
			vp.Orbit.Distance = minimapAltitude(vp.Orbit.effectiveOrthoHeight())
		}
		vp.Orbit.AutoRotateSpeed = n.Camera.AutoRotateSpeed
	}
	if opts.Viewports3D != nil {
		renderer, err := opts.Viewports3D(n)
		if err != nil {
			return nil, fmt.Errorf("gameui: node %q viewport3d: %w", n.ID, err)
		}
		if renderer != nil {
			vp.SetRenderer(renderer)
		}
	}
	return vp, nil
}
