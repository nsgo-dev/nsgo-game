package scenemodel

import (
	"cmp"
	"errors"
	"fmt"
	"image"
	"maps"
	"math"
	pathpkg "path"
	"slices"
	"strings"

	"github.com/nsgo-dev/nsgo-game/internal/csscolor"
	"github.com/nsgo-dev/nsgo-game/pkg/gltf"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/postfx"
	"github.com/nsgo-dev/nsgo-game/pkg/quality"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo/core"
)

// Light is a 3D light built from a scene object (sceneformat.ObjectDoc.Light) or from a KHR_lights_punctual light of its model (sceneformat.ObjectDoc.ModelLights), attached to its scene3d.Node so moving or rotating the node updates the light's world position and direction (-Z in local space).
type Light struct {
	// Node is the scene3d node placing and aiming the light.
	Node *scene3d.Node
	// Object is the ID of the scene object the light belongs to.
	Object string
	// ModelNode is the name of the glTF node a light imported from the object's model with ObjectDoc.ModelLights hangs on, and "" for a light the scene file declares.
	ModelNode string
	// Doc is a copy of the source light definition.
	Doc sceneformat.LightDoc
	// Projector is the decoded cookie texture loaded for a spot or point light that set Doc.Projector, or nil.
	Projector *Texture
	// Extras, when not empty, is the JSON text ExportGLB with ExportOptions.Lights and ExportOptions.ResourceExtras writes as the KHR_lights_punctual light's extras, which gltf.Load reads into gltf.Light.Extras. It is a string so Light stays comparable; Build leaves it empty.
	Extras string
}

// LightFade returns the light and shadow contribution in [0, 1] for a point or spot light at camera distance d. A zero Begin and Length leave the light at full strength; Length zero cuts off at Begin; Shadow zero follows Begin; and the shadow factor never exceeds the light factor.
func LightFade(f sceneformat.FadeSettings, d float32) (light, shadow float32) {
	begin := sanitizeFadeParam(f.Begin)
	length := sanitizeFadeParam(f.Length)
	shadowBegin := sanitizeFadeParam(f.Shadow)
	if begin == 0 && length == 0 && shadowBegin == 0 {
		return 1, 1
	}
	if d < 0 || math.IsNaN(float64(d)) || math.IsInf(float64(d), -1) {
		d = 0
	}
	light = 1
	if begin != 0 || length != 0 {
		light = fadeAmount(begin, length, d)
	}
	shadow = light
	if shadowBegin != 0 {
		shadow = min(shadow, fadeAmount(shadowBegin, length, d))
	}
	return light, shadow
}

func sanitizeFadeParam(v float32) float32 {
	if v <= 0 || math.IsNaN(float64(v)) || math.IsInf(float64(v), 0) {
		return 0
	}
	return v
}

func fadeAmount(begin, length, distance float32) float32 {
	if distance < begin {
		return 1
	}
	if length <= 0 || distance-begin >= length {
		return 0
	}
	t := (distance - begin) / length
	if t <= 0 {
		return 1
	}
	if t >= 1 {
		return 0
	}
	return 1 - t*t*(3-2*t)
}

// Camera is a 3D camera built from a scene object (sceneformat.ObjectDoc.Camera), attached to its scene3d.Node so moving or rotating the node updates the camera's viewpoint.
type Camera struct {
	// Node is the scene3d node placing and orienting the camera.
	Node *scene3d.Node
	// Object is the ID of the scene object the camera belongs to.
	Object string
	// ModelNode is the glTF node name when this camera comes from a model. It is empty for scene-file cameras.
	ModelNode string
	// ModelCamera reports whether this camera came from a glTF model, including an unnamed model node.
	ModelCamera bool
	// Doc is a copy of the source camera definition.
	Doc sceneformat.Camera3DDoc
	// LayerMask is the 32-bit bitmask of 3D render layers this camera sees; 0 defaults to Doc.EffectiveLayerMask() (which defaults zero to scene3d.LayerAll).
	LayerMask uint32
	// FocusNode is the node of Doc.DOF.FocusObject, whose world position sets the focus distance; nil when the camera names none.
	FocusNode *scene3d.Node
	// Extras, when not empty, is the JSON text ExportGLB with ExportOptions.Cameras and ExportOptions.ResourceExtras writes as the glTF camera's extras, which gltf.Load reads into gltf.Camera.Extras. It is a string so Camera stays comparable; Build leaves it empty.
	Extras string
	// source is the glTF camera a model camera was made from, whose values ExportGLB writes while Doc still describes it; nil for a scene-file camera.
	source *gltf.Camera
}

// EffectiveLayerMask returns c.LayerMask when non-zero, otherwise c.Doc.EffectiveLayerMask() (which defaults zero to scene3d.LayerAll).
func (c *Camera) EffectiveLayerMask() uint32 {
	if c == nil {
		return scene3d.LayerAll
	}
	if c.LayerMask != 0 {
		return c.LayerMask
	}
	return c.Doc.EffectiveLayerMask()
}

// DepthOfField resolves the camera's authored dof for cam, the *scene3d.Camera built from c (SceneCamera), whose projection supplies the clip planes and projection kind. Omitted focusDistance and focusRange take render3d.DefaultDepthOfFieldConfig's values; maxBlur is an output-pixel radius, multiplied by pixelScale for a render at pixelScale times the output resolution (a value <= 0 means 1). A focusObject sets FocusDistance to the object's depth along cam's view direction, at least cam's near plane. An fStop sets LensBlur from the thin-lens formula, a fraction of the frame height that needs no pixelScale. It returns false when the camera has no dof, its maxBlur and fStop are 0, or an fStop camera focuses no farther than its focal length.
func (c *Camera) DepthOfField(cam *scene3d.Camera, pixelScale float32) (render3d.DepthOfFieldConfig, bool) {
	if c == nil || c.Doc.DOF == nil || (c.Doc.DOF.MaxBlur <= 0 && c.Doc.DOF.FStop <= 0) {
		return render3d.DepthOfFieldConfig{}, false
	}
	if pixelScale <= 0 {
		pixelScale = 1
	}
	dof := render3d.DefaultDepthOfFieldConfig()
	focusDistance := c.Doc.DOF.FocusDistance
	if focusDistance > 0 {
		dof.FocusDistance = focusDistance
	}
	focusRange := c.Doc.DOF.FocusRange
	if focusRange > 0 {
		dof.FocusRange = focusRange
	}
	if c.Doc.DOF.MaxBlur > 0 {
		dof.MaxBlurRadius = c.Doc.DOF.MaxBlur * pixelScale
	}
	if cam != nil {
		fromCamera := render3d.DepthOfFieldConfigFromCamera(cam, dof.FocusDistance, dof.FocusRange, dof.MaxBlurRadius)
		dof.Near, dof.Far, dof.Orthographic = fromCamera.Near, fromCamera.Far, fromCamera.Orthographic
	}
	if c.FocusNode == nil && c.Doc.DOF.FStop <= 0 {
		return dof, true
	}
	view := cam
	if view == nil {
		view = c.SceneCamera(1)
	}
	if c.FocusNode != nil {
		depth := c.FocusNode.WorldTransform().Pos.Sub(view.Pos).Dot(view.Forward())
		dof.FocusDistance = max(depth, view.Projection.Near, 1e-4)
	}
	if fStop := c.Doc.DOF.FStop; fStop > 0 {
		zoom := view.Projection.Zoom
		if math.IsNaN(float64(zoom)) || math.IsInf(float64(zoom), 0) || zoom <= 0 {
			zoom = 1
		}
		var tanHalf float32
		if view.Projection.Kind == scene3d.ProjectionPerspective && view.Projection.Asymmetric &&
			view.Projection.TanBottom < view.Projection.TanTop &&
			!math.IsNaN(float64(view.Projection.TanBottom)) && !math.IsNaN(float64(view.Projection.TanTop)) &&
			!math.IsInf(float64(view.Projection.TanBottom), 0) && !math.IsInf(float64(view.Projection.TanTop), 0) {
			tanHalf = (view.Projection.TanTop - view.Projection.TanBottom) * 0.5 / zoom
		} else {
			tanHalf = float32(math.Tan(float64(view.Projection.FOVY)/2)) / zoom
		}
		focal := float32(12) / tanHalf
		if c.Doc.FocalLength != nil {
			focal = *c.Doc.FocalLength * zoom
		}
		focusMM := dof.FocusDistance * 1000
		if focusMM <= focal || tanHalf <= 0 {
			return render3d.DepthOfFieldConfig{}, false
		}
		// Thin lens: the blur disc at infinity is focal^2 / (fStop * (focus - focal)) across on the sensor, whose frame is 2 * focal * tan(fovY/2) tall.
		dof.LensBlur = focal / (4 * fStop * (focusMM - focal) * tanHalf)
	}
	return dof, true
}

// SceneCamera constructs a *scene3d.Camera from c's current node world transform and projection settings for the given viewport aspect ratio (width / height).
func (c *Camera) SceneCamera(aspect float32) *scene3d.Camera {
	if c == nil {
		return nil
	}
	if aspect <= 0 {
		aspect = 1
	}
	near := c.Doc.EffectiveNear()
	far := c.Doc.EffectiveFar()
	var cam *scene3d.Camera
	if c.Doc.EffectiveProjection() == sceneformat.ProjectionOrthographic {
		if c.Doc.HasAsymmetricOrtho() {
			cam = scene3d.NewOrthographicCamera(math3d.Vec3Zero(), c.Doc.EffectiveOrthoHeight(), aspect, near, far)
			cam.Projection = scene3d.AsymmetricOrthographicProjection(
				*c.Doc.OrthoLeft, *c.Doc.OrthoRight, *c.Doc.OrthoBottom, *c.Doc.OrthoTop, near, far,
			)
			cam.Projection.Aspect = aspect
		} else {
			cam = scene3d.NewOrthographicCamera(math3d.Vec3Zero(), c.Doc.EffectiveOrthoHeight(), aspect, near, far)
		}
	} else {
		cam = scene3d.NewPerspectiveCamera(math3d.Vec3Zero(), math3d.DegToRad(c.Doc.FOVYDegrees(aspect)), aspect, near, far)
	}
	if c.Doc.Zoom != nil {
		cam.Projection.Zoom = *c.Doc.Zoom
	}
	cam.Projection.ShiftX = c.Doc.EffectiveShiftX()
	cam.Projection.ShiftY = c.Doc.EffectiveShiftY()
	cam.LayerMask = c.EffectiveLayerMask()
	if c.Node != nil {
		cam.SyncFromNode(c.Node)
	}
	return cam
}

// Environment is the resolved 3D environment built from sceneformat.SceneDoc.Environment, ready to drive render3d's sky, ambient fill, image-based lighting, fog, tone mapping and exposure.
type Environment struct {
	// Present reports whether the scene declared an environment section.
	Present bool
	// Doc is a copy of SceneDoc.Environment when Present is true.
	Doc sceneformat.EnvironmentDoc
	// Ambient is the linear ambient fill light.
	Ambient render3d.AmbientLight
	// Hemisphere is the two-color sky/ground fill light built from Doc.Hemisphere.
	Hemisphere render3d.HemisphereLight
	// SkyKind is the resolved sky kind, or empty when Doc.Sky is nil.
	SkyKind sceneformat.SkyKind
	// SkyColor is the linear RGB color of a SkyColor sky.
	SkyColor math3d.Vec3
	// SkyClearColor is the display-space clear color for SkyColor, tone-mapped with exposure and the operator but not ColorAdjust, for a Renderer drawing straight to the screen.
	SkyClearColor core.Color
	// SkyZenith and SkyHorizon are the linear RGB zenith and horizon colors of a SkyGradient sky; SetGradientSky changes them at runtime.
	SkyZenith, SkyHorizon math3d.Vec3
	// SkyCubemap is the linear HDR cubemap for SkyGradient, SkyProcedural, SkyHDR, SkyPhysical or SkyStudio skies, or nil. A Renderer uploads it when it is created and again whenever a frame is prepared after the field points to a different cubemap of the same face size, as SetGradientSky leaves it.
	SkyCubemap *render3d.HDRCubemap
	// IBLIrradiance is the L2 spherical-harmonic diffuse irradiance when IBLIntensity > 0.
	IBLIrradiance render3d.IrradianceSH
	// IBLPrefilter is the GGX prefiltered specular cubemap when IBLIntensity > 0.
	IBLPrefilter *render3d.HDRCubemap
	// IBLIntensity is the effective IBL multiplier (>= 0).
	IBLIntensity float32
	// BackgroundBlurriness blurs the rendered skybox backdrop in [0, 1] by sampling higher cubemap mip levels without affecting IBL lighting.
	BackgroundBlurriness float32
	// BackgroundIntensity scales the rendered skybox backdrop radiance independently of IBL lighting and scene exposure (default 1).
	BackgroundIntensity float32
	// GroundedSkybox holds optional ground-projected skybox dome parameters resolved from Doc.Sky.GroundProjection (zero when disabled).
	GroundedSkybox render3d.GroundedSkyboxParams
	// Fog is the resolved render3d.Fog configuration.
	Fog render3d.Fog
	// HasFog reports whether distance or height fog is active.
	HasFog bool
	// ToneMap holds the tone mapping operator, exposure, and resolved color adjustments; PostTarget applies all of them and uploads LUTImage into ToneMap.Adjust.LUT.
	ToneMap render3d.ToneMapOptions
	// ColorAdjust holds the resolved post-tone-map brightness, contrast, saturation and LUT strength.
	ColorAdjust render3d.ColorAdjust
	// LUTPath is the project-relative LUT path from Doc.Adjustments.LUT, or empty.
	LUTPath string
	// LUTImage is the decoded N*N × N RGBA8 2D strip LUT image loaded from LUTPath, ready for render3d.UploadLUTImage.
	LUTImage *image.NRGBA
	// AutoExposure holds the resolved render3d.AutoExposure configuration from Doc.AutoExposure.
	AutoExposure render3d.AutoExposure
	// HasAutoExposure reports whether auto exposure is enabled for this environment.
	HasAutoExposure bool
	// SSR holds the resolved render3d.SSRConfig from Doc.SSR.
	SSR render3d.SSRConfig
	// HasSSR reports whether screen-space reflections are enabled for this environment.
	HasSSR bool
	// SSAO holds the resolved render3d.SSAOConfig from Doc.SSAO (render3d.DefaultSSAOConfig with non-zero radius, intensity and samples applied); Renderer fills the active camera's projection matrix and clip planes in at render time with render3d.SSAOConfigFromCamera semantics.
	SSAO render3d.SSAOConfig
	// HasSSAO reports whether screen-space ambient occlusion is enabled for this environment: true whenever Doc.SSAO is set, since a zero field there keeps the default rather than turning the effect off.
	HasSSAO bool
	// Bloom holds the resolved render3d.BloomConfig from Doc.Glow.
	Bloom render3d.BloomConfig
	// HasBloom reports whether bloom/glow is enabled for this environment (Doc.Glow is set with positive intensity).
	HasBloom bool
	// Antialiasing is the anti-aliasing mode Doc.Antialiasing asks for, render3d.AANone when it is empty or "none". Renderer does not apply it by itself, because the caller owns the render target (RenderImage and ImageRenderer, which own theirs, apply it; see RenderImageOptions.Antialiasing): for an MSAA mode, create the target with Antialiasing.SampleCount() (render3d.NewMSAATarget) and pass the same count as RendererOptions.SampleCount; for render3d.AAFXAA, draw into a single-sampled texture and run render3d.FXAAPass over it.
	Antialiasing render3d.AAMode
	// Lens holds the resolved camera lens and film-response post-processing settings from Doc.Lens.
	Lens Lens
	// HasLens reports whether any lens pass in Lens is enabled.
	HasLens bool
	// ScreenEffects is the compiled post-tone-map CPU screen-effect chain built from Doc.ScreenEffects, or nil when none are declared.
	ScreenEffects *postfx.Chain
	// ScreenEffectUniforms holds the per-effect uniforms matching ScreenEffects.
	ScreenEffectUniforms []core.Uniforms

	bakedSkyFP             skyIBLFingerprint
	hasBakedSkyFP          bool
	hasBackgroundIntensity bool
	// skyZenithSrc and skyHorizonSrc are the sky document strings SkyZenith and SkyHorizon were parsed from, so a renderer re-baking a gradient sky for sky.update re-parses them only after the document changes and otherwise keeps the colors SetGradientSky set.
	skyZenithSrc, skyHorizonSrc string
}

// RequiresToneMapPass reports whether this environment carries color adjustments, a LUT, bloom or auto exposure, which only a PostTarget applies: the in-shader tone map of a Renderer drawing straight to the screen leaves them out. RenderImage uses it to choose its HDR path, and a render loop can use it the same way to decide whether to draw through a PostTarget.
func (e Environment) RequiresToneMapPass() bool {
	return e.ColorAdjust.Enabled || e.LUTImage != nil || e.HasBloom || e.HasAutoExposure
}

// ForQuality returns a copy of e adjusted for preset: when preset disables bloom, SSR, SSAO or auto exposure (such as quality.DefaultPreset(quality.Low)), HasBloom, HasSSR, HasSSAO (following preset.Effects) and HasAutoExposure / AutoExposure.Enabled are turned off while color adjustments and tone mapping stay intact.
func (e Environment) ForQuality(preset quality.Preset) Environment {
	if !preset.AllowBloom() {
		e.HasBloom = false
	}
	if !preset.AllowSSR() {
		e.HasSSR = false
	}
	if !preset.Effects {
		e.HasSSAO = false
	}
	if !preset.AllowAutoExposure() {
		e.HasAutoExposure = false
		e.AutoExposure.Enabled = false
	}
	return e
}

// HasSceneLighting reports whether the built scene declares any 3D lights, an environment section, baked reflection/light probes, or baked lightmaps.
func (b *Built) HasSceneLighting() bool {
	return b != nil && (len(b.Lights) > 0 || b.Environment.Present || b.HasBakedProbes() || b.HasLightmaps())
}

// ActiveCameraObject returns the scene's active visible, enabled 3D camera object: the one marked Current, or the first visible, enabled 3D camera in document order when none is marked.
func (b *Built) ActiveCameraObject() (*Camera, bool) {
	if b == nil || len(b.Cameras) == 0 {
		return nil, false
	}
	var firstScene, firstModel *Camera
	for _, c := range b.Cameras {
		if c == nil || c.Node == nil || !c.Node.EffectiveVisible() || !c.Node.EffectiveEnabled() {
			continue
		}
		if c.Doc.Current {
			return c, true
		}
		if !c.ModelCamera {
			if firstScene == nil {
				firstScene = c
			}
		} else if firstModel == nil {
			firstModel = c
		}
	}
	if firstScene != nil {
		return firstScene, true
	}
	if firstModel != nil {
		return firstModel, true
	}
	return nil, false
}

// ActiveCamera builds a *scene3d.Camera from the scene's active 3D camera object (ActiveCameraObject) for the given aspect ratio (width / height).
func (b *Built) ActiveCamera(aspect float32) (*scene3d.Camera, bool) {
	c, ok := b.ActiveCameraObject()
	if !ok {
		return nil, false
	}
	return c.SceneCamera(aspect), true
}

// ActiveDepthOfField is Camera.DepthOfField for the active camera (ActiveCameraObject) at the given viewport aspect ratio (width / height).
func (b *Built) ActiveDepthOfField(aspect, pixelScale float32) (render3d.DepthOfFieldConfig, bool) {
	if b == nil {
		return render3d.DepthOfFieldConfig{}, false
	}
	c, ok := b.ActiveCameraObject()
	if !ok {
		return render3d.DepthOfFieldConfig{}, false
	}
	return c.DepthOfField(c.SceneCamera(aspect), pixelScale)
}

func (b *Built) activeCameraPos() math3d.Vec3 {
	if cam, ok := b.ActiveCameraObject(); ok && cam != nil && cam.Node != nil {
		return cam.Node.WorldTransform().Pos
	}
	return math3d.Vec3{}
}

// LightRig evaluates every visible, enabled light node in b at its current world transform and returns a render3d.LightRig combining b.Environment.Ambient with the scene's directional, point and spot lights. Point and spot lights apply LightDoc.Fade against the active 3D camera position (or the world origin when the scene has no active 3D camera), dropping lights whose fade factor reaches zero. Within each category, shadow-casting lights whose shadows have not faded out come first so slot 0 matches render3d's shadow sampling slots. When point or spot lights exceed render3d.MaxPointLights or render3d.MaxSpotLights, slot 0 keeps the first shadow caster and the remaining slots pick the lights nearest the active 3D camera; use [Built.LightRigNear] to pass a specific camera position, or [Built.SceneLights] for clustered forward lighting.
func (b *Built) LightRig() render3d.LightRig {
	if b == nil {
		return render3d.LightRig{}
	}
	return b.LightRigNear(b.activeCameraPos())
}

// LightRigNear is [Built.LightRig] using cameraPos for LightDoc.Fade distance falloff and to choose the nearest point and spot lights whenever a category exceeds render3d.MaxPointLights (16) or render3d.MaxSpotLights (8). When a category fits within its cap, lights keep document order with shadow casters first.
func (b *Built) LightRigNear(cameraPos math3d.Vec3) render3d.LightRig {
	return b.lightRigNear(cameraPos, false, nil)
}

// DynamicLightRig evaluates every visible, enabled light node in b excluding lights marked bake: "static",
// with Ambient set to zero. Renderer binds this rig for baked lightmapped static parts so static-baked
// lights are not evaluated a second time at runtime while dynamic lights still illuminate those parts.
func (b *Built) DynamicLightRig() render3d.LightRig {
	if b == nil {
		return render3d.LightRig{}
	}
	rig := b.lightRigNear(b.activeCameraPos(), true, nil)
	rig.Ambient = render3d.AmbientLight{}
	return rig
}

func (b *Built) lightRigNear(cameraPos math3d.Vec3, skipStatic bool, projectors map[*Texture]*render3d.GPUTexture) render3d.LightRig {
	if b == nil {
		return render3d.LightRig{}
	}
	rig := render3d.LightRig{
		Ambient:    b.Environment.Ambient,
		Hemisphere: b.Environment.Hemisphere,
	}
	if skipStatic {
		rig.Hemisphere = render3d.HemisphereLight{}
	}
	hasHemiObj := false
	type rankedPoint struct {
		light  render3d.PointLight
		shadow bool
		tile   int32
		order  int
		distSq float32
	}
	type rankedSpot struct {
		light  render3d.SpotLight
		shadow bool
		tile   int32
		order  int
		distSq float32
	}
	var dirShadow, dirOther []render3d.DirectionalLight
	var ptShadow, ptOther []rankedPoint
	var spotShadow, spotOther []rankedSpot
	// ptTileCount and shadowTileCount count the point and spot/area lights given shadow atlas tiles so far, in document order as shadowLights assigns them.
	ptTileCount := 0
	shadowTileCount := 0

	for idx, l := range b.Lights {
		if l == nil || l.Node == nil || !l.Node.EffectiveVisible() || !l.Node.EffectiveEnabled() {
			continue
		}
		wt := l.Node.WorldTransform()
		lightFade, shadowFade := float32(1), float32(1)
		if l.Doc.Kind == sceneformat.LightPoint || l.Doc.Kind == sceneformat.LightSpot || l.Doc.Kind == sceneformat.LightArea {
			lightFade, shadowFade = LightFade(l.Doc.Fade, wt.Pos.Sub(cameraPos).Len())
			if lightFade <= 0 {
				continue
			}
		}
		rot := wt.Rot.Norm()
		dir := rot.RotateVec3(math3d.Vec3Forward())
		if dir.LenSq() <= 1e-12 {
			dir = math3d.Vec3Forward()
		}
		col := lightLinearColor(&l.Doc)
		intensity := l.Doc.EffectiveIntensity() * lightFade
		if skipStatic && l.Doc.Bake == "static" {
			// A skipped light keeps the shadow atlas tile shadowLights gives it, so later lights keep the tiles the renderer draws for them.
			if l.Doc.Kind == sceneformat.LightPoint && l.Doc.Shadows && shadowFade > 0 && ptTileCount < render3d.MaxShadowedPointLights {
				ptTileCount++
			}
			if shadowTileCount < render3d.MaxShadowedSpotLights && holdsShadowTile(l, wt, dir, col, intensity, shadowFade) {
				shadowTileCount++
			}
			continue
		}

		switch l.Doc.Kind {
		case sceneformat.LightDirectional:
			dl := render3d.DirectionalLight{
				Direction:   dir,
				Color:       col,
				Intensity:   intensity,
				LightMask:   l.Doc.LightMask,
				SpecularCut: l.Doc.SpecularCut(),
				ShadowMask:  l.Doc.ShadowMask,
				Angle:       math3d.DegToRad(l.Doc.Angle),
			}
			if l.Doc.Shadows {
				dirShadow = append(dirShadow, dl)
			} else {
				dirOther = append(dirOther, dl)
			}
		case sceneformat.LightPoint:
			var proj *render3d.GPUTexture
			if l.Projector != nil && projectors != nil {
				proj = projectors[l.Projector]
			}
			pl := render3d.PointLight{
				Position:    wt.Pos,
				Color:       col,
				Intensity:   intensity,
				Range:       l.Doc.Range,
				LightMask:   l.Doc.LightMask,
				SpecularCut: l.Doc.SpecularCut(),
				ShadowMask:  l.Doc.ShadowMask,
				Rotation:    rot,
				Projector:   proj,
			}
			castsShadow := l.Doc.Shadows && shadowFade > 0
			rp := rankedPoint{light: pl, shadow: castsShadow, tile: -1, order: idx, distSq: wt.Pos.Sub(cameraPos).LenSq()}
			if castsShadow && ptTileCount < render3d.MaxShadowedPointLights {
				rp.tile = int32(ptTileCount)
				ptTileCount++
			}
			if castsShadow {
				ptShadow = append(ptShadow, rp)
			} else {
				ptOther = append(ptOther, rp)
			}
		case sceneformat.LightSpot:
			var proj *render3d.GPUTexture
			if l.Projector != nil && projectors != nil {
				proj = projectors[l.Projector]
			}
			sl := render3d.SpotLight{
				Position:       wt.Pos,
				Direction:      dir,
				Up:             lightNodeUp(rot),
				Color:          col,
				Intensity:      intensity,
				Range:          l.Doc.Range,
				InnerConeAngle: math3d.DegToRad(l.Doc.InnerCone),
				OuterConeAngle: math3d.DegToRad(l.Doc.EffectiveOuterCone()),
				LightMask:      l.Doc.LightMask,
				SpecularCut:    l.Doc.SpecularCut(),
				ShadowMask:     l.Doc.ShadowMask,
				Projector:      proj,
			}
			castsShadow := l.Doc.Shadows && shadowFade > 0
			rs := rankedSpot{light: sl, shadow: castsShadow, tile: -1, order: idx, distSq: wt.Pos.Sub(cameraPos).LenSq()}
			if castsShadow && shadowTileCount < render3d.MaxShadowedSpotLights {
				rs.tile = int32(shadowTileCount)
				shadowTileCount++
			}
			if castsShadow {
				spotShadow = append(spotShadow, rs)
			} else {
				spotOther = append(spotOther, rs)
			}
		case sceneformat.LightArea:
			if shadowTileCount < render3d.MaxShadowedSpotLights && holdsShadowTile(l, wt, dir, col, intensity, shadowFade) {
				shadowTileCount++
			}
		case sceneformat.LightHemisphere:
			if !hasHemiObj {
				rig.Hemisphere = render3d.HemisphereLight{
					SkyColor:    col,
					GroundColor: lightGroundLinearColor(&l.Doc),
					Up:          lightNodeUp(rot),
					Intensity:   intensity,
				}
				hasHemiObj = true
			}
		}
	}

	dirAll := append(dirShadow, dirOther...)
	if len(dirAll) > render3d.MaxDirectionalLights {
		dirAll = dirAll[:render3d.MaxDirectionalLights]
	}
	rig.Directional = dirAll

	ptAll := append(ptShadow, ptOther...)
	nPtShadow := 0
	for _, rp := range ptShadow {
		if rp.tile >= 0 {
			nPtShadow++
		}
	}
	if len(ptAll) > render3d.MaxPointLights {
		// Keep slots 0..nPtShadow-1 on the first shadowed point lights in document order so ShadowedPointLights() matches rig.Point[:nPtShadow].
		slices.SortFunc(ptAll[nPtShadow:], func(a, b rankedPoint) int {
			if c := cmp.Compare(a.distSq, b.distSq); c != 0 {
				return c
			}
			if a.shadow != b.shadow {
				if a.shadow {
					return -1
				}
				return 1
			}
			return cmp.Compare(a.order, b.order)
		})
		ptAll = ptAll[:render3d.MaxPointLights]
	}
	if len(ptAll) > 0 {
		rig.Point = make([]render3d.PointLight, len(ptAll))
		rig.PointShadowTiles = make([]int32, len(ptAll))
		for i, rp := range ptAll {
			rig.Point[i] = rp.light
			rig.PointShadowTiles[i] = rp.tile
		}
	}

	spotAll := append(spotShadow, spotOther...)
	nSpotShadow := 0
	for _, rs := range spotShadow {
		if rs.tile >= 0 {
			nSpotShadow++
		}
	}
	if len(spotAll) > render3d.MaxSpotLights {
		// Keep slots 0..nSpotShadow-1 on the first shadowed spot lights in document order so ShadowedSpotLights() matches rig.Spot[:nSpotShadow].
		slices.SortFunc(spotAll[nSpotShadow:], func(a, b rankedSpot) int {
			if c := cmp.Compare(a.distSq, b.distSq); c != 0 {
				return c
			}
			if a.shadow != b.shadow {
				if a.shadow {
					return -1
				}
				return 1
			}
			return cmp.Compare(a.order, b.order)
		})
		spotAll = spotAll[:render3d.MaxSpotLights]
	}
	if len(spotAll) > 0 {
		rig.Spot = make([]render3d.SpotLight, len(spotAll))
		rig.SpotShadowTiles = make([]int32, len(spotAll))
		for i, rs := range spotAll {
			rig.Spot[i] = rs.light
			rig.SpotShadowTiles[i] = rs.tile
		}
	}
	return rig
}

// sceneLightScratch holds reusable slices for zero-allocation PrepareScene light extraction.
type sceneLightScratch struct {
	dirShadow     []render3d.DirectionalLight
	dirOther      []render3d.DirectionalLight
	rigDirs       []render3d.DirectionalLight
	rigPoints     []render3d.PointLight
	rigPointTiles []int32
	rigSpots      []render3d.SpotLight
	rigSpotTiles  []int32
}

// SceneLights evaluates every visible, enabled light node in b at its current world transform and splits them for clustered forward lighting (render3d.ClusteredLightSystem): rig keeps b.Environment.Ambient, up to render3d.MaxDirectionalLights directional lights (shadow casters first), up to render3d.MaxShadowedPointLights shadow-casting point lights in document order in slots 0..N-1 with matching rig.PointShadowTiles, and up to render3d.MaxShadowedSpotLights shadow-casting spot lights in document order in slots 0..N-1 with matching rig.SpotShadowTiles; local holds every other visible point, spot and area light as a render3d.ClusterLight without truncating at 16 or 8.
func (b *Built) SceneLights() (rig render3d.LightRig, local []render3d.ClusterLight) {
	rig, local, _ = b.appendSceneLights(nil, nil)
	return rig, local
}

// appendSceneLights is SceneLights appending local lights onto dst[:0] and returning any validation error from converting a mutated LightDoc.
func (b *Built) appendSceneLights(dst []render3d.ClusterLight, sc *sceneLightScratch) (render3d.LightRig, []render3d.ClusterLight, error) {
	return b.appendSceneLightsFiltered(dst, sc, false, nil)
}

// appendSceneLightsFiltered is appendSceneLights that, when skipStatic is set, drops ambient light and lights whose contribution is already baked into lightmaps, and attaches GPU projector textures from projectors when non-nil.
func (b *Built) appendSceneLightsFiltered(dst []render3d.ClusterLight, sc *sceneLightScratch, skipStatic bool, projectors map[*Texture]*render3d.GPUTexture) (render3d.LightRig, []render3d.ClusterLight, error) {
	return b.appendSceneLightsFilteredNear(dst, sc, skipStatic, projectors, b.activeCameraPos())
}

func (b *Built) appendSceneLightsFilteredNear(dst []render3d.ClusterLight, sc *sceneLightScratch, skipStatic bool, projectors map[*Texture]*render3d.GPUTexture, cameraPos math3d.Vec3) (render3d.LightRig, []render3d.ClusterLight, error) {
	dst = dst[:0]
	if b == nil {
		return render3d.LightRig{}, dst, nil
	}
	rig := render3d.LightRig{
		Ambient:    b.Environment.Ambient,
		Hemisphere: b.Environment.Hemisphere,
	}
	if skipStatic {
		rig.Ambient = render3d.AmbientLight{}
		rig.Hemisphere = render3d.HemisphereLight{}
	}
	hasHemiObj := false
	var dirShadow, dirOther []render3d.DirectionalLight
	var rigPointTiles, rigSpotTiles []int32
	if sc != nil {
		dirShadow = sc.dirShadow[:0]
		dirOther = sc.dirOther[:0]
		rig.Point = sc.rigPoints[:0]
		rigPointTiles = sc.rigPointTiles[:0]
		rig.Spot = sc.rigSpots[:0]
		rigSpotTiles = sc.rigSpotTiles[:0]
	}
	var firstErr error
	// ptTileCount and shadowTileCount count the point and spot/area lights given shadow atlas tiles so far, in document order as shadowLights assigns them.
	ptTileCount := 0
	shadowTileCount := 0

	for _, l := range b.Lights {
		if l == nil || l.Node == nil || !l.Node.EffectiveVisible() || !l.Node.EffectiveEnabled() {
			continue
		}
		wt := l.Node.WorldTransform()
		lightFade, shadowFade := float32(1), float32(1)
		if l.Doc.Kind == sceneformat.LightPoint || l.Doc.Kind == sceneformat.LightSpot || l.Doc.Kind == sceneformat.LightArea {
			lightFade, shadowFade = LightFade(l.Doc.Fade, wt.Pos.Sub(cameraPos).Len())
			if lightFade <= 0 {
				continue
			}
		}
		rot := wt.Rot.Norm()
		dir := rot.RotateVec3(math3d.Vec3Forward())
		if dir.LenSq() <= 1e-12 {
			dir = math3d.Vec3Forward()
		}
		col := lightLinearColor(&l.Doc)
		intensity := l.Doc.EffectiveIntensity() * lightFade
		if skipStatic && l.Doc.Bake == "static" {
			// A skipped light keeps the shadow atlas tile shadowLights gives it, so later lights keep the tiles the renderer draws for them.
			if l.Doc.Kind == sceneformat.LightPoint && l.Doc.Shadows && shadowFade > 0 && ptTileCount < render3d.MaxShadowedPointLights {
				ptTileCount++
			}
			if shadowTileCount < render3d.MaxShadowedSpotLights && holdsShadowTile(l, wt, dir, col, intensity, shadowFade) {
				shadowTileCount++
			}
			continue
		}

		switch l.Doc.Kind {
		case sceneformat.LightDirectional:
			dl := render3d.DirectionalLight{
				Direction:   dir,
				Color:       col,
				Intensity:   intensity,
				LightMask:   l.Doc.LightMask,
				SpecularCut: l.Doc.SpecularCut(),
				ShadowMask:  l.Doc.ShadowMask,
				Angle:       math3d.DegToRad(l.Doc.Angle),
			}
			if l.Doc.Shadows {
				dirShadow = append(dirShadow, dl)
			} else {
				dirOther = append(dirOther, dl)
			}
		case sceneformat.LightPoint:
			var proj *render3d.GPUTexture
			if l.Projector != nil && projectors != nil {
				proj = projectors[l.Projector]
			}
			pl := render3d.PointLight{
				Position:    wt.Pos,
				Color:       col,
				Intensity:   intensity,
				Range:       l.Doc.Range,
				LightMask:   l.Doc.LightMask,
				SpecularCut: l.Doc.SpecularCut(),
				ShadowMask:  l.Doc.ShadowMask,
				Rotation:    rot,
				Projector:   proj,
			}
			if l.Doc.Shadows && shadowFade > 0 && ptTileCount < render3d.MaxShadowedPointLights {
				rig.Point = append(rig.Point, pl)
				rigPointTiles = append(rigPointTiles, int32(ptTileCount))
				ptTileCount++
				continue
			}
			cl, err := render3d.ClusterLightFromPoint(pl)
			if err != nil {
				if firstErr == nil {
					firstErr = fmt.Errorf("light %q: %w", l.Object, err)
				}
				continue
			}
			dst = append(dst, cl)
		case sceneformat.LightSpot:
			var proj *render3d.GPUTexture
			if l.Projector != nil && projectors != nil {
				proj = projectors[l.Projector]
			}
			sl := render3d.SpotLight{
				Position:       wt.Pos,
				Direction:      dir,
				Up:             lightNodeUp(rot),
				Color:          col,
				Intensity:      intensity,
				Range:          l.Doc.Range,
				InnerConeAngle: math3d.DegToRad(l.Doc.InnerCone),
				OuterConeAngle: math3d.DegToRad(l.Doc.EffectiveOuterCone()),
				LightMask:      l.Doc.LightMask,
				SpecularCut:    l.Doc.SpecularCut(),
				ShadowMask:     l.Doc.ShadowMask,
				Projector:      proj,
			}
			if l.Doc.Shadows && shadowFade > 0 && shadowTileCount < render3d.MaxShadowedSpotLights {
				rig.Spot = append(rig.Spot, sl)
				rigSpotTiles = append(rigSpotTiles, int32(shadowTileCount))
				shadowTileCount++
				continue
			}
			cl, err := render3d.ClusterLightFromSpot(sl)
			if err != nil {
				if firstErr == nil {
					firstErr = fmt.Errorf("light %q: %w", l.Object, err)
				}
				continue
			}
			dst = append(dst, cl)
		case sceneformat.LightArea:
			al, ok := areaLightAt(l, wt, dir, col, intensity)
			if !ok {
				continue
			}
			if l.Projector != nil && projectors != nil {
				al.Projector = projectors[l.Projector]
			}
			cl, err := render3d.ClusterLightFromArea(al)
			if err != nil {
				if firstErr == nil {
					firstErr = fmt.Errorf("light %q: %w", l.Object, err)
				}
				continue
			}
			if l.Doc.Shadows && shadowFade > 0 && shadowTileCount < render3d.MaxShadowedSpotLights {
				cl.ShadowTile = int32(shadowTileCount)
				shadowTileCount++
			}
			dst = append(dst, cl)
		case sceneformat.LightHemisphere:
			if !hasHemiObj {
				rig.Hemisphere = render3d.HemisphereLight{
					SkyColor:    col,
					GroundColor: lightGroundLinearColor(&l.Doc),
					Up:          lightNodeUp(rot),
					Intensity:   intensity,
				}
				hasHemiObj = true
			}
		}
	}

	var dirAll []render3d.DirectionalLight
	if sc != nil {
		sc.dirShadow = dirShadow
		sc.dirOther = dirOther
		sc.rigPoints = rig.Point
		sc.rigPointTiles = rigPointTiles
		sc.rigSpots = rig.Spot
		sc.rigSpotTiles = rigSpotTiles
		dirAll = append(sc.rigDirs[:0], dirShadow...)
		dirAll = append(dirAll, dirOther...)
		if len(dirAll) > render3d.MaxDirectionalLights {
			dirAll = dirAll[:render3d.MaxDirectionalLights]
		}
		sc.rigDirs = dirAll
	} else {
		dirAll = append(dirShadow, dirOther...)
		if len(dirAll) > render3d.MaxDirectionalLights {
			dirAll = dirAll[:render3d.MaxDirectionalLights]
		}
	}
	rig.Directional = dirAll
	if len(rigPointTiles) > 0 {
		rig.PointShadowTiles = rigPointTiles
	}
	if len(rigSpotTiles) > 0 {
		rig.SpotShadowTiles = rigSpotTiles
	}
	return rig, dst, firstErr
}

// lightNodeUp returns the light node's rotated local +Y axis so a spot light's projector cookie right/up follow the node's local +X/+Y.
func lightNodeUp(rot math3d.Quat) math3d.Vec3 {
	up := rot.RotateVec3(math3d.Vec3Up())
	if up.LenSq() <= 1e-12 {
		return math3d.Vec3Up()
	}
	return up
}

// holdsShadowTile reports whether light l, at world transform wt facing dir, takes a spot shadow atlas tile while tiles remain: a spot or valid area light with shadows: true whose shadow has not faded out.
func holdsShadowTile(l *Light, wt math3d.Transform, dir, col math3d.Vec3, intensity, shadowFade float32) bool {
	if !l.Doc.Shadows || shadowFade <= 0 {
		return false
	}
	switch l.Doc.Kind {
	case sceneformat.LightSpot:
		return true
	case sceneformat.LightArea:
		al, ok := areaLightAt(l, wt, dir, col, intensity)
		return ok && al.Validate() == nil
	}
	return false
}

// areaLightAt returns area light l at world transform wt facing dir, or false when the transform's scale flattens it to nothing.
func areaLightAt(l *Light, wt math3d.Transform, dir, col math3d.Vec3, intensity float32) (render3d.AreaLight, bool) {
	if l.Doc.Portal {
		// A portal emits nothing; it only guides path-traced renders to the sky.
		return render3d.AreaLight{}, false
	}
	right := wt.Rot.Norm().RotateVec3(math3d.Vec3Right())
	if right.LenSq() <= 1e-12 {
		right = math3d.Vec3Right()
	}
	scaleX := float32(math.Abs(float64(wt.Scale.X)))
	scaleY := float32(math.Abs(float64(wt.Scale.Y)))
	if l.Doc.Shape == sceneformat.AreaSphere {
		if l.Doc.Size[0] > 0 && scaleX == 0 {
			return render3d.AreaLight{}, false
		}
	} else if l.Doc.Size[0] > 0 && l.Doc.Size[1] > 0 && (scaleX == 0 || scaleY == 0) {
		return render3d.AreaLight{}, false
	}
	al := render3d.AreaLight{
		Position:    wt.Pos,
		Direction:   dir,
		Right:       right,
		Width:       l.Doc.Size[0] * scaleX,
		Height:      l.Doc.Size[1] * scaleY,
		Shape:       areaShape(l.Doc.Shape),
		TwoSided:    l.Doc.TwoSided,
		Color:       col,
		Intensity:   intensity,
		Range:       l.Doc.Range,
		LightMask:   l.Doc.LightMask,
		SpecularCut: l.Doc.SpecularCut(),
	}
	if l.Doc.OuterCone != nil {
		al.ShadowConeAngle = math3d.DegToRad(*l.Doc.OuterCone)
	}
	return al, true
}

// areaShape maps a scene file's area light shape to render3d's, defaulting to a rectangle.
func areaShape(s sceneformat.AreaShape) render3d.AreaShape {
	switch s {
	case sceneformat.AreaDisk:
		return render3d.AreaShapeDisk
	case sceneformat.AreaTube:
		return render3d.AreaShapeTube
	case sceneformat.AreaSphere:
		return render3d.AreaShapeSphere
	default:
		return render3d.AreaShapeRect
	}
}

// ShadowDiagnostic reports visible, enabled shadow-casting lights of one kind that exceed the renderer's shadow budget and are therefore lit without shadows.
type ShadowDiagnostic struct {
	// Kind is the light kind whose shadow limit was exceeded. Spot and area lights share the spot shadow atlas, so a diagnostic about it has Kind spot, or area when any of its lights is an area light.
	Kind sceneformat.LightKind
	// Limit is the maximum number of shadow-casting lights of Kind that cast shadows (render3d.MaxShadowedSpotLights for spot, render3d.MaxShadowedPointLights for point, 1 for directional).
	Limit int
	// Requested is the total number of visible, enabled lights of Kind with shadows: true.
	Requested int
	// DroppedObjects lists the scene object IDs of the lights beyond Limit in document order (lit without shadows).
	DroppedObjects []string
}

// String formats d as a human-readable warning naming the light kind, count, limit, and unshadowed object IDs.
func (d ShadowDiagnostic) String() string {
	dropped := d.Requested - d.Limit
	if dropped <= 0 {
		return ""
	}
	kind := string(d.Kind)
	if d.Kind == sceneformat.LightArea {
		kind = "spot and area"
	}
	if len(d.DroppedObjects) > 0 {
		return fmt.Sprintf("scene has %d shadow-casting %s lights, exceeding the %d-light shadow limit (%d lit without shadows: %s)", d.Requested, kind, d.Limit, dropped, strings.Join(d.DroppedObjects, ", "))
	}
	return fmt.Sprintf("scene has %d shadow-casting %s lights, exceeding the %d-light shadow limit (%d lit without shadows)", d.Requested, kind, d.Limit, dropped)
}

// ShadowDiagnostics inspects visible, enabled shadow-casting lights in b and returns one ShadowDiagnostic for each shadow budget exceeded (render3d.MaxShadowedSpotLights for spot and area lights together, render3d.MaxShadowedPointLights for point lights, and 1 for directional lights). It returns nil when every kind fits within its shadow budget.
func (b *Built) ShadowDiagnostics() []ShadowDiagnostic {
	if b == nil {
		return nil
	}
	var dirObjs, ptObjs, spotObjs []string
	hasArea := false
	for _, l := range b.Lights {
		if l == nil || !l.Doc.Shadows || l.Node == nil || !l.Node.EffectiveVisible() || !l.Node.EffectiveEnabled() {
			continue
		}
		switch l.Doc.Kind {
		case sceneformat.LightDirectional:
			dirObjs = append(dirObjs, l.Object)
		case sceneformat.LightPoint:
			ptObjs = append(ptObjs, l.Object)
		case sceneformat.LightSpot:
			spotObjs = append(spotObjs, l.Object)
		case sceneformat.LightArea:
			if l.Doc.Portal {
				continue
			}
			spotObjs = append(spotObjs, l.Object)
			hasArea = true
		}
	}
	var out []ShadowDiagnostic
	if len(dirObjs) > 1 {
		out = append(out, ShadowDiagnostic{
			Kind:           sceneformat.LightDirectional,
			Limit:          1,
			Requested:      len(dirObjs),
			DroppedObjects: dirObjs[1:],
		})
	}
	if len(ptObjs) > render3d.MaxShadowedPointLights {
		out = append(out, ShadowDiagnostic{
			Kind:           sceneformat.LightPoint,
			Limit:          render3d.MaxShadowedPointLights,
			Requested:      len(ptObjs),
			DroppedObjects: ptObjs[render3d.MaxShadowedPointLights:],
		})
	}
	if len(spotObjs) > render3d.MaxShadowedSpotLights {
		kind := sceneformat.LightSpot
		if hasArea {
			kind = sceneformat.LightArea
		}
		out = append(out, ShadowDiagnostic{
			Kind:           kind,
			Limit:          render3d.MaxShadowedSpotLights,
			Requested:      len(spotObjs),
			DroppedObjects: spotObjs[render3d.MaxShadowedSpotLights:],
		})
	}
	return out
}

// ShadowedPointLights returns the visible, enabled point lights with shadows: true whose shadows have not faded out relative to the active 3D camera and that hold one of the renderer's render3d.MaxShadowedPointLights point shadow atlas tiles, in document order, matching the leading slots of LightRig.Point.
func (b *Built) ShadowedPointLights() []render3d.PointLight {
	if b == nil {
		return nil
	}
	_, _, pts, ptCount, _, _, _ := b.shadowLights(b.activeCameraPos())
	if ptCount == 0 {
		return nil
	}
	out := make([]render3d.PointLight, ptCount)
	for i := range ptCount {
		out[i] = pts[i].light
	}
	return out
}

// ShadowedSpotLights returns the visible, enabled spot lights with shadows: true whose shadows have not faded out relative to the active 3D camera and that hold one of the renderer's render3d.MaxShadowedSpotLights spot shadow atlas tiles, in document order, matching the leading slots of LightRig.Spot. Shadowed area lights take tiles from the same atlas in document order, so with any of them a spot light's tile index can differ from its index here (see LightRig.SpotShadowTiles).
func (b *Built) ShadowedSpotLights() []render3d.SpotLight {
	if b == nil {
		return nil
	}
	_, _, _, _, spots, n, _ := b.shadowLights(b.activeCameraPos())
	var out []render3d.SpotLight
	for i := range n {
		if !spots[i].isArea {
			out = append(out, spots[i].light)
		}
	}
	return out
}

// ShadowLights returns the first visible shadow-casting directional, point and spot lights in b whose shadows have not faded out relative to the active 3D camera, matching slot 0 of each LightRig slice. For all shadow-casting point or spot lights, see [Built.ShadowedPointLights] and [Built.ShadowedSpotLights].
func (b *Built) ShadowLights() (dir *render3d.DirectionalLight, point *render3d.PointLight, spot *render3d.SpotLight) {
	if b == nil {
		return nil, nil, nil
	}
	d, hasDir, pts, ptCount, spots, n, _ := b.shadowLights(b.activeCameraPos())
	if hasDir {
		dir = &d
	}
	if ptCount > 0 {
		p := pts[0].light
		point = &p
	}
	for i := range n {
		if !spots[i].isArea {
			s := spots[i].light
			spot = &s
			break
		}
	}
	return dir, point, spot
}

// shadowedPoint pairs one point light holding a point shadow atlas tile with its LightDoc.Shadow settings and distance shadow fade factor.
type shadowedPoint struct {
	light    render3d.PointLight
	settings sceneformat.ShadowSettings
	fade     float32
}

// shadowedSpot pairs one light holding a spot shadow atlas tile, a spot light or, when isArea is set, an area light (whose light then only carries the ShadowMask), with its LightDoc.Shadow settings and distance shadow fade factor.
type shadowedSpot struct {
	light    render3d.SpotLight
	area     render3d.AreaLight
	isArea   bool
	settings sceneformat.ShadowSettings
	fade     float32
}

// shadowLightSettings holds the directional light's LightDoc.Shadow settings and dropped-caster counts of the lights shadowLights inspects.
type shadowLightSettings struct {
	dir                                   sceneformat.ShadowSettings
	dirDropped, pointDropped, spotDropped int
}

// shadowLights collects the first visible shadow-casting directional light, up to render3d.MaxShadowedPointLights shadow-casting point lights, and up to render3d.MaxShadowedSpotLights shadow-casting spot and area lights in document order with each light's shadow settings and distance fade, and counts of any extra active shadow-casting lights beyond each kind's limit. It allocates nothing.
func (b *Built) shadowLights(cameraPos math3d.Vec3) (dir render3d.DirectionalLight, hasDir bool, points [render3d.MaxShadowedPointLights]shadowedPoint, ptCount int, spots [render3d.MaxShadowedSpotLights]shadowedSpot, spotCount int, settings shadowLightSettings) {
	if b == nil {
		return dir, false, points, 0, spots, 0, settings
	}
	for _, l := range b.Lights {
		if l == nil || !l.Doc.Shadows || l.Node == nil || !l.Node.EffectiveVisible() || !l.Node.EffectiveEnabled() {
			continue
		}
		wt := l.Node.WorldTransform()
		lightFade, shadowFade := float32(1), float32(1)
		if l.Doc.Kind == sceneformat.LightPoint || l.Doc.Kind == sceneformat.LightSpot || l.Doc.Kind == sceneformat.LightArea {
			lightFade, shadowFade = LightFade(l.Doc.Fade, wt.Pos.Sub(cameraPos).Len())
			if shadowFade <= 0 || lightFade <= 0 {
				continue
			}
		}
		rot := wt.Rot.Norm()
		fwd := rot.RotateVec3(math3d.Vec3Forward())
		if fwd.LenSq() <= 1e-12 {
			fwd = math3d.Vec3Forward()
		}
		col := lightLinearColor(&l.Doc)
		intensity := l.Doc.EffectiveIntensity() * lightFade
		switch l.Doc.Kind {
		case sceneformat.LightDirectional:
			if !hasDir {
				dir = render3d.DirectionalLight{
					Direction:   fwd,
					Color:       col,
					Intensity:   intensity,
					LightMask:   l.Doc.LightMask,
					SpecularCut: l.Doc.SpecularCut(),
					ShadowMask:  l.Doc.ShadowMask,
					Angle:       math3d.DegToRad(l.Doc.Angle),
				}
				hasDir = true
				settings.dir = l.Doc.Shadow
			} else {
				settings.dirDropped++
			}
		case sceneformat.LightPoint:
			if ptCount < render3d.MaxShadowedPointLights {
				points[ptCount] = shadowedPoint{
					light: render3d.PointLight{
						Position:    wt.Pos,
						Color:       col,
						Intensity:   intensity,
						Range:       l.Doc.Range,
						LightMask:   l.Doc.LightMask,
						SpecularCut: l.Doc.SpecularCut(),
						ShadowMask:  l.Doc.ShadowMask,
					},
					settings: l.Doc.Shadow,
					fade:     shadowFade,
				}
				ptCount++
			} else {
				settings.pointDropped++
			}
		case sceneformat.LightSpot:
			if spotCount < render3d.MaxShadowedSpotLights {
				spots[spotCount] = shadowedSpot{
					light: render3d.SpotLight{
						Position:       wt.Pos,
						Direction:      fwd,
						Up:             lightNodeUp(rot),
						Color:          col,
						Intensity:      intensity,
						Range:          l.Doc.Range,
						InnerConeAngle: math3d.DegToRad(l.Doc.InnerCone),
						OuterConeAngle: math3d.DegToRad(l.Doc.EffectiveOuterCone()),
						LightMask:      l.Doc.LightMask,
						SpecularCut:    l.Doc.SpecularCut(),
						ShadowMask:     l.Doc.ShadowMask,
					},
					settings: l.Doc.Shadow,
					fade:     shadowFade,
				}
				spotCount++
			} else {
				settings.spotDropped++
			}
		case sceneformat.LightArea:
			al, ok := areaLightAt(l, wt, fwd, col, intensity)
			if !ok || al.Validate() != nil {
				continue
			}
			if spotCount < render3d.MaxShadowedSpotLights {
				spots[spotCount] = shadowedSpot{light: render3d.SpotLight{ShadowMask: l.Doc.ShadowMask}, area: al, isArea: true, settings: l.Doc.Shadow, fade: shadowFade}
				spotCount++
			} else {
				settings.spotDropped++
			}
		}
	}
	return dir, hasDir, points, ptCount, spots, spotCount, settings
}

// WorldBounds returns the union of the world-space AABBs of every visible, enabled drawable and terrain in b, or false when b has none. A skinned drawable, whether its Skin comes from a glTF skin or from ObjectDoc.Skin, contributes the bounds of its vertices skinned by the joints' current pose (after its morph targets), computed as Renderer poses them, and an instanced drawable (Drawable.Instances) contributes its morphed parts at every instance, so the result is the box Renderer culls with and fits the directional shadow to (DirectionalShadowRegion) for the same pose. Posing skinned and morphed drawables on the CPU costs time in proportion to their vertex count.
func (b *Built) WorldBounds() (math3d.AABB, bool) {
	if b == nil {
		return math3d.AABB{}, false
	}
	bounds := math3d.AABBEmpty()
	any := false
	var skinMatBuf [render3d.MaxSkinJoints]math3d.Mat4
	var scratch skinScratch
	for _, d := range b.Drawables {
		if !d.Node.EffectiveVisible() || !d.Node.EffectiveEnabled() {
			continue
		}
		if d.Skin != nil {
			jointMats := d.Skin.JointMatrices(skinMatBuf[:0], d.Node)
			world := drawableWorldMatrix(d)
			for pi := range d.Parts {
				_, pb := d.posePart(pi, jointMats, &scratch)
				if pb.Empty() {
					continue
				}
				bounds = bounds.Union(pb.Transform(world))
				any = true
			}
			continue
		}
		world := d.Node.WorldMatrix()
		if d.Instances != nil {
			local := math3d.AABBEmpty()
			for pi := range d.Parts {
				local = local.Union(d.morphedPartBounds(pi, &scratch))
			}
			if ib := d.Instances.bounds(local); !ib.Empty() {
				bounds = bounds.Union(ib.Transform(world))
				any = true
			}
			continue
		}
		for pi := range d.Parts {
			bounds = bounds.Union(d.morphedPartBounds(pi, &scratch).Transform(world))
			any = true
		}
	}
	for _, t := range b.TerrainList {
		if t == nil || t.Node == nil || t.Heightmap == nil || !t.Node.EffectiveVisible() || !t.Node.EffectiveEnabled() {
			continue
		}
		if tb := t.Heightmap.Bounds(); !tb.Empty() {
			bounds = bounds.Union(tb.Transform(t.Node.WorldMatrix()))
			any = true
		}
	}
	return bounds, any
}

// morphedPartBounds returns the bounds of part pi's vertices at d's morph weights, before any skinning, in the space of its node.
func (d *Drawable) morphedPartBounds(pi int, sc *skinScratch) math3d.AABB {
	return render3d.Mesh{Positions: d.morphedPartPositions(pi, sc)}.Bounds()
}

// morphedPartPositions returns part pi's vertices at d's morph weights, before any skinning, in the space of its node. They live in sc until the next call, or are the Mesh's own when it draws unchanged, which costs no blend.
func (d *Drawable) morphedPartPositions(pi int, sc *skinScratch) []math3d.Vec3 {
	p := &d.Parts[pi]
	// As in PosedMesh, Mesh holds the shape at the weights the part was built at, so zero weights still need a blend when those are not zero.
	if p.morph != nil && (anyNonZero(d.morphWeights) || anyNonZero(p.morph.Weights)) {
		sc.morphPos, sc.morphNrm = evalMorphMeshCPU(partMorph(p), d.morphWeights, sc.morphPos, sc.morphNrm)
		if len(sc.morphPos) == len(p.Mesh.Positions) {
			return sc.morphPos
		}
	}
	return p.Mesh.Positions
}

var (
	errNoHDRResolver = errors.New("naming an HDR sky requires an HDRResolver")
	errNoLUTResolver = errors.New("naming an environment LUT requires a LUTResolver")
)

// antialiasingMode maps a validated sceneformat.EnvironmentDoc.Antialiasing value to its render3d.AAMode; empty and "none" are render3d.AANone.
func antialiasingMode(s string) render3d.AAMode {
	switch s {
	case "fxaa":
		return render3d.AAFXAA
	case "smaa":
		return render3d.AASMAA
	case "taa":
		return render3d.AATAA
	case "msaa2x":
		return render3d.AAMSAA2x
	case "msaa4x":
		return render3d.AAMSAA4x
	}
	return render3d.AANone
}

// buildEnvironment converts a validated sceneformat.EnvironmentDoc into a runtime Environment, loading any HDR sky panorama through resolver when it implements HDRResolver and any color-grading LUT through resolver when it implements LUTResolver (or ImageResolver for strip images).
func buildEnvironment(doc *sceneformat.EnvironmentDoc, resolver ModelResolver) (Environment, error) {
	if doc == nil {
		return Environment{
			BackgroundIntensity:    1,
			hasBackgroundIntensity: true,
			ToneMap: render3d.ToneMapOptions{
				Operator: render3d.ToneMapNone,
				Exposure: 1,
			},
		}, nil
	}
	env := Environment{
		Present: true,
		Doc:     *doc.Clone(),
		Ambient: render3d.AmbientLight{
			Color:     parseCSSLinearRGB(doc.EffectiveAmbientColor()),
			Intensity: doc.EffectiveAmbientIntensity(),
		},
		IBLIntensity:           doc.EffectiveIBLIntensity(),
		BackgroundBlurriness:   doc.BackgroundBlurriness,
		BackgroundIntensity:    doc.EffectiveBackgroundIntensity(),
		hasBackgroundIntensity: true,
		ToneMap: render3d.ToneMapOptions{
			Operator: tonemapOperator(doc.EffectiveTonemapping()),
			Exposure: doc.EffectiveExposure(),
		},
	}

	if doc.Hemisphere != nil {
		up := doc.Hemisphere.EffectiveUp()
		h := render3d.HemisphereLight{
			SkyColor:    hemisphereSkyLinearColor(doc.Hemisphere),
			GroundColor: hemisphereGroundLinearColor(doc.Hemisphere),
			Up:          math3d.Vec3{X: up[0], Y: up[1], Z: up[2]},
			Intensity:   doc.Hemisphere.EffectiveIntensity(),
		}
		if err := h.Validate(); err != nil {
			return Environment{}, fmt.Errorf("scenemodel: environment hemisphere: %w", err)
		}
		env.Hemisphere = h
	}

	if doc.Adjustments != nil {
		adj := render3d.ColorAdjust{
			Enabled:     true,
			Brightness:  doc.Adjustments.EffectiveBrightness(),
			Contrast:    doc.Adjustments.EffectiveContrast(),
			Saturation:  doc.Adjustments.EffectiveSaturation(),
			Temperature: doc.Adjustments.Temperature,
			Tint:        doc.Adjustments.Tint,
			Lift:        doc.Adjustments.Lift,
			Gamma:       doc.Adjustments.Gamma,
			Gain:        doc.Adjustments.Gain,
			HueShift:    doc.Adjustments.HueShift,
			LUTStrength: doc.Adjustments.EffectiveLUTStrength(),
		}
		env.ColorAdjust = adj
		env.ToneMap.Adjust = adj
		env.LUTPath = doc.Adjustments.LUT
		if doc.Adjustments.LUT != "" {
			strip, err := resolveEnvironmentLUT(doc.Adjustments.LUT, resolver)
			if err != nil {
				return Environment{}, err
			}
			env.LUTImage = strip
		}
	}

	if doc.AutoExposure != nil {
		minEV, maxEV := doc.AutoExposure.EffectiveEVRange()
		ae := render3d.AutoExposure{
			Enabled: doc.AutoExposure.EffectiveEnabled(),
			MinEV:   minEV,
			MaxEV:   maxEV,
			Speed:   doc.AutoExposure.EffectiveSpeed(),
			Scale:   doc.AutoExposure.EffectiveScale(),
		}
		if err := ae.Validate(); err != nil {
			return Environment{}, fmt.Errorf("scenemodel: environment autoExposure: %w", err)
		}
		env.AutoExposure = ae
		env.HasAutoExposure = ae.Enabled
	}

	if doc.SSAO != nil {
		ssao := render3d.DefaultSSAOConfig()
		if doc.SSAO.Radius != 0 {
			ssao.Radius = doc.SSAO.Radius
		}
		if doc.SSAO.Intensity != 0 {
			ssao.Intensity = doc.SSAO.Intensity
		}
		if doc.SSAO.Samples != 0 {
			ssao.SampleCount = doc.SSAO.Samples
		}
		if err := ssao.Validate(); err != nil {
			return Environment{}, fmt.Errorf("scenemodel: environment ssao: %w", err)
		}
		env.SSAO, env.HasSSAO = ssao, true
	}

	if doc.SSR != nil {
		ssr := render3d.DefaultSSRConfig()
		ssr.MaxSteps = doc.SSR.EffectiveMaxSteps()
		ssr.FadeIn = doc.SSR.FadeIn
		ssr.FadeOut = doc.SSR.FadeOut
		ssr.DepthTolerance = doc.SSR.EffectiveDepthTolerance()
		ssr.RoughnessCutoff = doc.SSR.EffectiveRoughnessCutoff()
		if err := ssr.Validate(); err != nil {
			return Environment{}, fmt.Errorf("scenemodel: environment ssr: %w", err)
		}
		env.SSR = ssr
		env.HasSSR = doc.SSR.EffectiveEnabled()
	}
	if doc.Glow != nil {
		bloom := render3d.DefaultBloomConfig()
		if doc.Glow.Threshold != nil {
			bloom.Threshold = *doc.Glow.Threshold
		}
		if doc.Glow.SoftKnee != nil {
			bloom.SoftKnee = *doc.Glow.SoftKnee
		}
		if doc.Glow.Intensity != nil {
			bloom.Intensity = *doc.Glow.Intensity
		}
		if doc.Glow.Radius != 0 {
			bloom.Radius = float32(doc.Glow.Radius)
		}
		bloom.HalfRes = doc.Glow.HalfRes
		if err := bloom.Validate(); err != nil {
			return Environment{}, fmt.Errorf("scenemodel: environment glow: %w", err)
		}
		env.Bloom = bloom
		env.HasBloom = bloom.Intensity > 0
	}
	env.Antialiasing = antialiasingMode(doc.Antialiasing)
	if doc.Lens != nil {
		env.Lens, env.HasLens = resolveEnvironmentLens(doc.Lens)
	}

	if doc.Fog != nil {
		f := render3d.Fog{
			Mode:          fogMode(doc.Fog.EffectiveMode()),
			Color:         parseCSSLinearRGB(doc.Fog.EffectiveColor()),
			Start:         doc.Fog.Start,
			End:           doc.Fog.End,
			Density:       doc.Fog.Density,
			MaxOpacity:    doc.Fog.EffectiveMaxOpacity(),
			HeightEnabled: doc.Fog.HeightEnabled,
			HeightBase:    doc.Fog.HeightBase,
			HeightFalloff: doc.Fog.HeightFalloff,
			HeightDensity: doc.Fog.HeightDensity,
		}
		if err := f.Validate(); err != nil {
			return Environment{}, fmt.Errorf("scenemodel: environment fog: %w", err)
		}
		env.Fog = f
		env.HasFog = f.Mode != render3d.FogOff || f.HeightEnabled
	}

	if doc.Sky != nil {
		env.SkyKind = doc.Sky.Kind
		if doc.Sky.GroundProjection != nil {
			env.GroundedSkybox = render3d.GroundedSkyboxParams{
				Height: doc.Sky.GroundProjection.Height,
				Radius: doc.Sky.GroundProjection.Radius,
				Center: math3d.Vec3{
					X: doc.Sky.GroundProjection.Center[0],
					Y: doc.Sky.GroundProjection.Center[1],
					Z: doc.Sky.GroundProjection.Center[2],
				},
			}.Sanitize()
		}
		skyRotation, hasSkyRotation := SkyRotationMatrix(doc.Sky.Rotation)
		switch doc.Sky.Kind {
		case sceneformat.SkyColor:
			lin := parseCSSLinearRGB(doc.Sky.EffectiveColor())
			env.SkyColor = lin
			// The in-shader tone map applies only exposure and the operator to geometry, so the display clear color leaves out ColorAdjust to keep the background and meshes graded alike. A PostTarget grades both instead: under LinearOutput, Renderer.ClearColor and DrawSky use the linear SkyColor.
			env.SkyClearColor = skyClearColor(lin.Scale(env.BackgroundIntensity), env.ToneMap)
			if env.IBLIntensity > 0 {
				cube, err := solidHDRCubemap(lin, 4)
				if err != nil {
					return Environment{}, fmt.Errorf("scenemodel: environment sky IBL: %w", err)
				}
				if err := computeEnvIBL(&env, cube); err != nil {
					return Environment{}, err
				}
			}
		case sceneformat.SkyGradient:
			env.syncGradientSkyColors()
			cube, err := bakeGradientSky(doc.Sky, env.SkyZenith, env.SkyHorizon)
			if err != nil {
				return Environment{}, err
			}
			env.SkyCubemap = cube
			if env.IBLIntensity > 0 {
				if err := computeEnvIBL(&env, cube); err != nil {
					return Environment{}, err
				}
			}
		case sceneformat.SkyHDR:
			hr, ok := resolver.(HDRResolver)
			if !ok {
				return Environment{}, fmt.Errorf("scenemodel: environment sky hdr %q: %w", doc.Sky.HDR, errNoHDRResolver)
			}
			img, err := hr.HDR(doc.Sky.HDR)
			if err != nil {
				return Environment{}, fmt.Errorf("scenemodel: environment sky hdr %q: %w", doc.Sky.HDR, err)
			}
			if img == nil {
				return Environment{}, fmt.Errorf("scenemodel: environment sky hdr %q: HDRResolver returned nil", doc.Sky.HDR)
			}
			faceSize := hdrSkyFaceSize(img, doc.Sky.RadianceSize)
			bakeHDR := func(size int) (*render3d.HDRCubemap, error) {
				if hasSkyRotation {
					return render3d.CubemapFromHDREquirectangularRotated(img, size, skyRotation)
				}
				return render3d.CubemapFromHDREquirectangular(img, size)
			}
			cube, err := bakeHDR(faceSize)
			if err != nil {
				return Environment{}, fmt.Errorf("scenemodel: environment sky hdr %q: %w", doc.Sky.HDR, err)
			}
			env.SkyCubemap = cube
			if env.IBLIntensity > 0 {
				iblCube := cube
				if cube.Size != 32 {
					iblCube, err = bakeHDR(32)
					if err != nil {
						return Environment{}, fmt.Errorf("scenemodel: environment sky hdr IBL %q: %w", doc.Sky.HDR, err)
					}
				}
				if err := computeEnvIBL(&env, iblCube); err != nil {
					return Environment{}, err
				}
			}
		case sceneformat.SkyProcedural:
			// Baked in bakeProceduralSky after BuildWith finishes walking objects and lights, so the sun disk can follow the first visible directional light's world transform.
		case sceneformat.SkyStudio:
			faceSize := defaultStudioSkyFaceSize
			if doc.Sky.RadianceSize != 0 {
				faceSize = int(doc.Sky.RadianceSize)
			}
			var cube *render3d.HDRCubemap
			var err error
			if hasSkyRotation {
				cube, err = render3d.StudioEnvironmentHDRCubemapRotated(faceSize, skyRotation)
			} else {
				cube, err = render3d.StudioEnvironmentHDRCubemap(faceSize)
			}
			if err != nil {
				return Environment{}, fmt.Errorf("scenemodel: environment studio sky: %w", err)
			}
			env.SkyCubemap = cube
			if env.IBLIntensity > 0 {
				if err := computeEnvIBL(&env, cube); err != nil {
					return Environment{}, err
				}
			}
		}
		if doc.Sky.Kind != sceneformat.SkyProcedural && doc.Sky.Kind != sceneformat.SkyPhysical {
			env.bakedSkyFP = computeSkyFingerprint(&env, nil, nil)
			env.hasBakedSkyFP = true
		}
	}

	if len(doc.ScreenEffects) > 0 {
		chain, uniforms, err := buildScreenEffects(doc.ScreenEffects)
		if err != nil {
			return Environment{}, err
		}
		env.ScreenEffects = chain
		env.ScreenEffectUniforms = uniforms
	}
	return env, nil
}

const (
	// defaultProceduralSkyFaceSize is the cubemap face edge length in pixels used for SkyProcedural when SkyDoc.RadianceSize is zero.
	defaultProceduralSkyFaceSize = 128
	// defaultStudioSkyFaceSize is the cubemap face edge length in pixels used for SkyStudio when SkyDoc.RadianceSize is zero.
	defaultStudioSkyFaceSize = 64
	// proceduralSkyBaseSunRadiusDeg is the base angular radius in degrees scaled by SkyDoc.SunDiskScale.
	proceduralSkyBaseSunRadiusDeg = 1.5
)

// bakeProceduralSky bakes a SkyProcedural cubemap (and optional IBL when IBLIntensity > 0) after BuildWith has populated Built.Lights.
// The sun disk follows the first visible, enabled directional light's world -Z direction and linear color times intensity at build time; moving the light later does not re-bake the cubemap.
func bakeProceduralSky(env *Environment, lights []*Light, parent *scene3d.Node) error {
	if env == nil || env.SkyKind != sceneformat.SkyProcedural || env.Doc.Sky == nil {
		return nil
	}
	skyDoc := env.Doc.Sky
	sky := render3d.ProceduralSky{
		Top:      vec3ToArray(parseCSSLinearRGB(skyDoc.EffectiveTop())),
		Horizon:  vec3ToArray(parseCSSLinearRGB(skyDoc.EffectiveHorizon())),
		Ground:   vec3ToArray(parseCSSLinearRGB(skyDoc.EffectiveGround())),
		Curve:    skyDoc.EffectiveHorizonCurve(),
		Rotation: math3d.Vec3{X: skyDoc.Rotation[0], Y: skyDoc.Rotation[1], Z: skyDoc.Rotation[2]},
	}
	if skyDoc.SunDiskScale > 0 {
		parentWT := math3d.TransformIdentity()
		if parent != nil {
			parentWT = parent.WorldTransform()
		}
		for _, l := range lights {
			if l == nil || l.Node == nil || l.Doc.Kind != sceneformat.LightDirectional {
				continue
			}
			if !l.Node.EffectiveVisible() || !l.Node.EffectiveEnabled() {
				continue
			}
			wt := parentWT.Mul(l.Node.WorldTransform())
			dir := wt.Rot.Norm().RotateVec3(math3d.Vec3Forward())
			if dir.LenSq() <= 1e-12 {
				dir = math3d.Vec3Forward()
			}
			col := lightLinearColor(&l.Doc).Scale(l.Doc.EffectiveIntensity())
			radius := float32(min(float64(math3d.DegToRad(proceduralSkyBaseSunRadiusDeg))*float64(skyDoc.SunDiskScale), math.Pi))
			sky.SunDir = dir
			sky.SunColor = vec3ToArray(col)
			sky.SunAngularRadius = radius
			break
		}
	}
	faceSize := defaultProceduralSkyFaceSize
	if skyDoc.RadianceSize != 0 {
		faceSize = int(skyDoc.RadianceSize)
	}
	cube, err := render3d.ProceduralSkyHDRCubemap(sky, faceSize)
	if err != nil {
		return fmt.Errorf("scenemodel: environment procedural sky: %w", err)
	}
	env.SkyCubemap = cube
	if env.IBLIntensity > 0 {
		iblCube := cube
		if cube.Size > defaultProceduralSkyFaceSize {
			iblCube, err = render3d.ProceduralSkyHDRCubemap(sky, defaultProceduralSkyFaceSize)
			if err != nil {
				return fmt.Errorf("scenemodel: environment procedural sky IBL: %w", err)
			}
		}
		if err := computeEnvIBL(env, iblCube); err != nil {
			return err
		}
	}
	env.bakedSkyFP = computeSkyFingerprint(env, lights, parent)
	env.hasBakedSkyFP = true
	return nil
}

type screenEffectSpec struct {
	build    func() postfx.Effect
	uniforms map[string]string
	colors   map[string]bool
}

var screenEffectSpecs = map[string]screenEffectSpec{
	"vignette": {
		build: postfx.VignetteEffect,
		uniforms: map[string]string{
			"strength": "Strength",
			"radius":   "Radius",
			"softness": "Softness",
			"color":    "Color",
		},
		colors: map[string]bool{
			"color": true,
		},
	},
}

func finiteScreenEffectFloat(v any) (float64, bool) {
	switch n := v.(type) {
	case float64:
		return n, !math.IsNaN(n) && !math.IsInf(n, 0)
	case float32:
		f := float64(n)
		return f, !math.IsNaN(f) && !math.IsInf(f, 0)
	case int:
		return float64(n), true
	case int8:
		return float64(n), true
	case int16:
		return float64(n), true
	case int32:
		return float64(n), true
	case int64:
		return float64(n), true
	case uint:
		return float64(n), true
	case uint8:
		return float64(n), true
	case uint16:
		return float64(n), true
	case uint32:
		return float64(n), true
	case uint64:
		return float64(n), true
	default:
		return 0, false
	}
}

func buildScreenEffects(docs []sceneformat.ScreenEffectDoc) (*postfx.Chain, []core.Uniforms, error) {
	effects := make([]postfx.Effect, 0, len(docs))
	allUniforms := make([]core.Uniforms, 0, len(docs))
	for i, effect := range docs {
		spec, ok := screenEffectSpecs[effect.Effect]
		if !ok {
			return nil, nil, fmt.Errorf("scenemodel: environment screenEffects[%d]: unknown screen effect %q", i, effect.Effect)
		}
		fx := spec.build()
		if fx.Reference == nil {
			return nil, nil, fmt.Errorf("scenemodel: environment screenEffects[%d]: screen effect %q has no CPU reference", i, effect.Effect)
		}
		uniforms := core.Uniforms{}
		for _, name := range slices.Sorted(maps.Keys(effect.Uniforms)) {
			key, ok := spec.uniforms[name]
			if !ok {
				return nil, nil, fmt.Errorf("scenemodel: environment screenEffects[%d]: unknown %s uniform %q", i, effect.Effect, name)
			}
			value := effect.Uniforms[name]
			if spec.colors[name] {
				s, ok := value.(string)
				if !ok {
					return nil, nil, fmt.Errorf("scenemodel: environment screenEffects[%d]: %s uniform %s must be a CSS color string", i, effect.Effect, name)
				}
				c, err := csscolor.Parse(s)
				if err != nil {
					return nil, nil, fmt.Errorf("scenemodel: environment screenEffects[%d]: %s uniform %s %q: %w", i, effect.Effect, name, s, err)
				}
				uniforms[key] = c
			} else {
				f, ok := finiteScreenEffectFloat(value)
				if !ok {
					return nil, nil, fmt.Errorf("scenemodel: environment screenEffects[%d]: %s uniform %s must be a finite number", i, effect.Effect, name)
				}
				uniforms[key] = f
			}
		}
		effects = append(effects, fx)
		allUniforms = append(allUniforms, uniforms)
	}
	chain, err := postfx.Compile(effects...)
	if err != nil {
		return nil, nil, fmt.Errorf("scenemodel: compile screen effects: %w", err)
	}
	return chain, allUniforms, nil
}

func hdrSkyFaceSize(img *render3d.HDRImage, requested uint32) int {
	if requested != 0 {
		return int(requested)
	}
	face := img.Width / 4
	if face < 16 {
		return 16
	}
	if face > 1024 {
		return 1024
	}
	return face
}

// skyClearColor tone-maps a `sky: color` sky's linear color for display with tm's exposure and operator but not its ColorAdjust.
func skyClearColor(lin math3d.Vec3, tm render3d.ToneMapOptions) core.Color {
	tm.Adjust = render3d.ColorAdjust{}
	return srgbColorFromVec3(render3d.ApplyToneMap(lin, tm))
}

// gradientSkyFaceSize is the face size of a gradient sky's cubemap; the 3-band gradient is smooth enough that 16 texels reproduce it.
const gradientSkyFaceSize = 16

// bakeGradientSky bakes sky's gradient with the given linear zenith and horizon colors, its own ground color and its rotation.
func bakeGradientSky(sky *sceneformat.SkyDoc, zenith, horizon math3d.Vec3) (*render3d.HDRCubemap, error) {
	z, h := vec3ToArray(zenith), vec3ToArray(horizon)
	g := vec3ToArray(parseCSSLinearRGB(sky.EffectiveGround()))
	var cube *render3d.HDRCubemap
	var err error
	if rotation, ok := SkyRotationMatrix(sky.Rotation); ok {
		cube, err = render3d.GradientSkyHDRCubemapRotated(z, h, g, gradientSkyFaceSize, rotation)
	} else {
		cube, err = render3d.GradientSkyHDRCubemap(z, h, g, gradientSkyFaceSize)
	}
	if err != nil {
		return nil, fmt.Errorf("scenemodel: environment gradient sky: %w", err)
	}
	return cube, nil
}

// SetGradientSky re-bakes a SkyGradient sky with new linear RGB zenith and horizon colors, keeping the scene's ground color and sky rotation, and points SkyCubemap at the new cubemap so a Renderer drawing the scene uploads it on the next prepared frame. Colors equal to the current ones change nothing. It returns an error when the environment has no gradient sky or a color has a negative or non-finite channel. Image-based lighting keeps the sky the scene was built with unless the sky sets update, whose re-bakes keep these colors until the document's own zenith or horizon changes; IBLIntensity scales it.
func (e *Environment) SetGradientSky(zenith, horizon math3d.Vec3) error {
	if e == nil || e.SkyKind != sceneformat.SkyGradient || e.Doc.Sky == nil {
		return errors.New("scenemodel: SetGradientSky: environment has no gradient sky")
	}
	for _, c := range []struct {
		name string
		v    math3d.Vec3
	}{{"zenith", zenith}, {"horizon", horizon}} {
		if !validLinearRGB(c.v) {
			return fmt.Errorf("scenemodel: SetGradientSky: %s color must be finite and >= 0, got %v", c.name, c.v)
		}
	}
	if e.SkyCubemap != nil && zenith == e.SkyZenith && horizon == e.SkyHorizon {
		return nil
	}
	cube, err := bakeGradientSky(e.Doc.Sky, zenith, horizon)
	if err != nil {
		return err
	}
	e.SkyZenith, e.SkyHorizon, e.SkyCubemap = zenith, horizon, cube
	return nil
}

// syncGradientSkyColors re-parses SkyZenith and SkyHorizon from the sky document when its zenith or horizon string differs from the one they were last parsed from.
func (e *Environment) syncGradientSkyColors() {
	sky := e.Doc.Sky
	if z := sky.EffectiveZenith(); z != e.skyZenithSrc {
		e.SkyZenith, e.skyZenithSrc = parseCSSLinearRGB(z), z
	}
	if h := sky.EffectiveHorizon(); h != e.skyHorizonSrc {
		e.SkyHorizon, e.skyHorizonSrc = parseCSSLinearRGB(h), h
	}
}

func validLinearRGB(v math3d.Vec3) bool {
	for _, c := range [3]float32{v.X, v.Y, v.Z} {
		if f := float64(c); math.IsNaN(f) || math.IsInf(f, 0) || f < 0 {
			return false
		}
	}
	return true
}

// SkyRotationMatrix returns the matrix for sceneformat.SkyDoc.Rotation, Euler angles in radians composed as Rz * Ry * Rx about fixed axes like an object's rotX, rotY and rotZ. It reports false, with the identity, when all three angles are zero, so callers can keep the unrotated bakers.
func SkyRotationMatrix(rotation [3]float32) (math3d.Mat4, bool) {
	if rotation[0] == 0 && rotation[1] == 0 && rotation[2] == 0 {
		return math3d.Mat4Identity(), false
	}
	return math3d.RotateZ(rotation[2]).Mul(math3d.RotateY(rotation[1])).Mul(math3d.RotateX(rotation[0])), true
}

func resolveEnvironmentLUT(lutPath string, resolver ModelResolver) (*image.NRGBA, error) {
	if lr, ok := resolver.(LUTResolver); ok {
		strip, err := lr.LUT(lutPath)
		if err != nil {
			return nil, fmt.Errorf("scenemodel: environment adjustments lut %q: %w", lutPath, err)
		}
		if strip == nil {
			return nil, fmt.Errorf("scenemodel: environment adjustments lut %q: LUTResolver returned nil", lutPath)
		}
		if _, err := render3d.ValidateLUTStripDimensions(strip.Bounds().Dx(), strip.Bounds().Dy()); err != nil {
			return nil, fmt.Errorf("scenemodel: environment adjustments lut %q: %w", lutPath, err)
		}
		return strip, nil
	}
	ext := pathpkg.Ext(lutPath)
	if !strings.EqualFold(ext, ".cube") && !strings.EqualFold(ext, ".3dl") {
		if ir, ok := resolver.(ImageResolver); ok {
			img, err := ir.Image(lutPath)
			if err != nil {
				return nil, fmt.Errorf("scenemodel: environment adjustments lut %q: %w", lutPath, err)
			}
			strip, err := lutStripFromImage(img)
			if err != nil {
				return nil, fmt.Errorf("scenemodel: environment adjustments lut %q: %w", lutPath, err)
			}
			return strip, nil
		}
	}
	return nil, fmt.Errorf("scenemodel: environment adjustments lut %q: %w", lutPath, errNoLUTResolver)
}

// physicalSkyDefaultSun is the direction toward the sun of a physical sky in a scene without a directional light: 45 degrees above the horizon toward -Z.
var physicalSkyDefaultSun = math3d.Vec3{Y: 1, Z: -1}.Norm()

// physicalSkyGroundAlbedo is the linear albedo of the ground a physical sky shows below the horizon.
var physicalSkyGroundAlbedo = [3]float32{0.2, 0.2, 0.2}

// physicalSkyDefaultFaceSize is the cubemap face size of a physical sky whose radianceSize is 0, the same as for an HDR sky.
const physicalSkyDefaultFaceSize = 32

// bakePhysicalSky bakes b's SkyPhysical sky into Environment.SkyCubemap, and its image-based lighting when IBLIntensity > 0. It runs once the objects are built, because the sun is the first visible, enabled directional light in b.Lights: its color times its intensity, shining from the direction opposite the one it points in. Without one, the sun is white with intensity 1 at physicalSkyDefaultSun. Light directions are taken in the scene's own frame, before Build attaches the layers to their parent.
func (b *Built) bakePhysicalSky() error {
	env := &b.Environment
	if env.SkyKind != sceneformat.SkyPhysical || env.Doc.Sky == nil {
		return nil
	}
	sky := env.Doc.Sky
	p := render3d.PhysicalSky{
		SunDirection: physicalSkyDefaultSun,
		SunColor:     [3]float32{1, 1, 1},
		SunDiskScale: sky.SunDiskScale,
		Rotation:     physicalSkyRotation(sky.Rotation),
		GroundColor:  physicalSkyGroundAlbedo,
		Atmosphere:   physicalSkyAtmosphere(sky.Atmosphere),
	}
	for _, l := range b.Lights {
		if l == nil || l.Node == nil || l.Doc.Kind != sceneformat.LightDirectional || !l.Node.EffectiveVisible() || !l.Node.EffectiveEnabled() {
			continue
		}
		dir := l.Node.WorldTransform().Rot.Norm().RotateVec3(math3d.Vec3Forward())
		if dir.LenSq() > 1e-12 {
			p.SunDirection = dir.Scale(-1)
		}
		p.SunColor = vec3ToArray(lightLinearColor(&l.Doc).Scale(l.Doc.EffectiveIntensity()))
		break
	}
	size := physicalSkyDefaultFaceSize
	if sky.RadianceSize != 0 {
		size = int(sky.RadianceSize)
	}
	cube, err := render3d.PhysicalSkyHDRCubemap(p, size)
	if err != nil {
		return fmt.Errorf("scenemodel: environment physical sky: %w", err)
	}
	env.SkyCubemap = cube
	if env.IBLIntensity > 0 {
		iblCube := cube
		if cube.Size > physicalSkyDefaultFaceSize {
			iblCube, err = render3d.PhysicalSkyHDRCubemap(p, physicalSkyDefaultFaceSize)
			if err != nil {
				return fmt.Errorf("scenemodel: environment physical sky IBL: %w", err)
			}
		}
		if err := computeEnvIBL(env, iblCube); err != nil {
			return err
		}
	}
	env.bakedSkyFP = computeSkyFingerprint(env, b.Lights, nil)
	env.hasBakedSkyFP = true
	return nil
}

// physicalSkyAtmosphere converts SkyDoc.Atmosphere to the render3d atmosphere, keeping EarthAtmosphere's value for each omitted field, or returns nil when the scene sets no atmosphere.
func physicalSkyAtmosphere(doc *sceneformat.SkyAtmosphereDoc) *render3d.PhysicalSkyAtmosphere {
	if doc == nil {
		return nil
	}
	a := render3d.EarthAtmosphere()
	for _, f := range []struct {
		dst *float64
		src *float32
	}{
		{&a.PlanetRadius, doc.PlanetRadius},
		{&a.AtmosphereHeight, doc.AtmosphereHeight},
		{&a.ObserverAltitude, doc.ObserverAltitude},
		{&a.RayleighScaleHeight, doc.RayleighScaleHeight},
		{&a.MieScattering, doc.MieScattering},
		{&a.MieScaleHeight, doc.MieScaleHeight},
		{&a.MieG, doc.MieG},
	} {
		if f.src != nil {
			*f.dst = float64(*f.src)
		}
	}
	for _, f := range []struct {
		dst *[3]float64
		src *[3]float32
	}{
		{&a.RayleighScattering, doc.RayleighScattering},
		{&a.OzoneAbsorption, doc.OzoneAbsorption},
	} {
		if f.src != nil {
			*f.dst = [3]float64{float64(f.src[0]), float64(f.src[1]), float64(f.src[2])}
		}
	}
	return &a
}

// physicalSkyRotation converts SkyDoc.Rotation, radians about the X, Y and Z axes, to a quaternion in the same order as an object's rotX, rotY and rotZ (Rz * Ry * Rx).
func physicalSkyRotation(r [3]float32) math3d.Quat {
	rx := math3d.QuatFromAxisAngle(math3d.Vec3{X: 1}, r[0])
	ry := math3d.QuatFromAxisAngle(math3d.Vec3{Y: 1}, r[1])
	rz := math3d.QuatFromAxisAngle(math3d.Vec3{Z: 1}, r[2])
	return rz.Mul(ry).Mul(rx)
}

func computeEnvIBL(env *Environment, cube *render3d.HDRCubemap) error {
	sh, err := render3d.ComputeIrradianceSHHDR(cube)
	if err != nil {
		return fmt.Errorf("scenemodel: environment IBL irradiance: %w", err)
	}
	prefilter, err := render3d.PrefilterEnvironmentHDR(cube, render3d.PrefilterOptions{
		BaseSize:    16,
		MipLevels:   4,
		SampleCount: 16,
	})
	if err != nil {
		return fmt.Errorf("scenemodel: environment IBL prefilter: %w", err)
	}
	env.IBLIrradiance = sh
	env.IBLPrefilter = prefilter
	return nil
}

func solidHDRCubemap(rgb math3d.Vec3, size int) (*render3d.HDRCubemap, error) {
	cm, err := render3d.NewHDRCubemap(size)
	if err != nil {
		return nil, err
	}
	col := [3]float32{rgb.X, rgb.Y, rgb.Z}
	for face := range 6 {
		for i := range cm.Faces[face] {
			cm.Faces[face][i] = col
		}
	}
	return cm, nil
}

func parseCSSLinearRGB(css string) math3d.Vec3 {
	rgb, err := csscolor.ParseLinearRGB(css)
	if err != nil {
		return math3d.Vec3{X: 1, Y: 1, Z: 1}
	}
	return math3d.Vec3{X: rgb[0], Y: rgb[1], Z: rgb[2]}
}

// lightLinearColor returns a scene light's linear RGB tint: its ColorLinear when set or its CSS color converted to linear light, multiplied component-wise by render3d.BlackbodyColor of its temperature when one is set. Intensity stays separate.
func lightLinearColor(doc *sceneformat.LightDoc) math3d.Vec3 {
	var c math3d.Vec3
	if doc != nil && doc.ColorLinear != nil {
		c = math3d.Vec3{X: doc.ColorLinear[0], Y: doc.ColorLinear[1], Z: doc.ColorLinear[2]}
	} else {
		c = parseCSSLinearRGB(doc.EffectiveColor())
	}
	if doc != nil && doc.Temperature != nil {
		t := render3d.BlackbodyColor(*doc.Temperature)
		c.X *= t.X
		c.Y *= t.Y
		c.Z *= t.Z
	}
	return c
}

func lightGroundLinearColor(doc *sceneformat.LightDoc) math3d.Vec3 {
	if doc != nil && doc.GroundColorLinear != nil {
		return math3d.Vec3{X: doc.GroundColorLinear[0], Y: doc.GroundColorLinear[1], Z: doc.GroundColorLinear[2]}
	}
	return parseCSSLinearRGB(doc.EffectiveGroundColor())
}

func hemisphereSkyLinearColor(doc *sceneformat.HemisphereDoc) math3d.Vec3 {
	if doc != nil && doc.SkyColorLinear != nil {
		return math3d.Vec3{X: doc.SkyColorLinear[0], Y: doc.SkyColorLinear[1], Z: doc.SkyColorLinear[2]}
	}
	return parseCSSLinearRGB(doc.EffectiveSkyColor())
}

func hemisphereGroundLinearColor(doc *sceneformat.HemisphereDoc) math3d.Vec3 {
	if doc != nil && doc.GroundColorLinear != nil {
		return math3d.Vec3{X: doc.GroundColorLinear[0], Y: doc.GroundColorLinear[1], Z: doc.GroundColorLinear[2]}
	}
	return parseCSSLinearRGB(doc.EffectiveGroundColor())
}

func vec3ToArray(v math3d.Vec3) [3]float32 {
	return [3]float32{v.X, v.Y, v.Z}
}

func srgbColorFromVec3(v math3d.Vec3) core.Color {
	clampByte := func(x float32) uint32 {
		if x <= 0 || math.IsNaN(float64(x)) {
			return 0
		}
		if x >= 1 {
			return 255
		}
		return uint32(math.Round(float64(x) * 255))
	}
	hex := (clampByte(v.X) << 16) | (clampByte(v.Y) << 8) | clampByte(v.Z)
	return core.RGBA(hex, 1)
}

func fogMode(m sceneformat.FogMode) render3d.FogMode {
	switch m {
	case sceneformat.FogLinear:
		return render3d.FogLinear
	case sceneformat.FogExp:
		return render3d.FogExp
	case sceneformat.FogExp2:
		return render3d.FogExp2
	default:
		return render3d.FogOff
	}
}

func tonemapOperator(m sceneformat.TonemapMode) render3d.ToneMapOperator {
	switch m {
	case sceneformat.TonemapReinhard:
		return render3d.ToneMapReinhard
	case sceneformat.TonemapACES:
		return render3d.ToneMapACES
	case sceneformat.TonemapNeutral:
		return render3d.ToneMapNeutral
	case sceneformat.TonemapAgX:
		return render3d.ToneMapAgX
	default:
		return render3d.ToneMapNone
	}
}
