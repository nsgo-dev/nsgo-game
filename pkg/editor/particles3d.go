package editor

import (
	"bytes"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/editor/thumbcache"
	"github.com/nsgo-dev/nsgo-game/pkg/gameloop"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/particles"
	"github.com/nsgo-dev/nsgo/core"
)

// ErrNoParticles3D is returned by 3D Particle VFX editor operations when no 3D emitter is open.
var ErrNoParticles3D = errors.New("editor: no 3D particle emitter is open")

// Particles3DCurveKind selects which lifetime or emission curve the 3D Particle VFX panel edits.
type Particles3DCurveKind string

const (
	// Particles3DCurveSize edits Emitter3DConfig.SizeCurve.
	Particles3DCurveSize Particles3DCurveKind = "size"
	// Particles3DCurveSizeMax edits Emitter3DConfig.SizeCurveMax.
	Particles3DCurveSizeMax Particles3DCurveKind = "sizeMax"
	// Particles3DCurveAlpha edits Emitter3DConfig.AlphaCurve.
	Particles3DCurveAlpha Particles3DCurveKind = "alpha"
	// Particles3DCurveAlphaMax edits Emitter3DConfig.AlphaCurveMax.
	Particles3DCurveAlphaMax Particles3DCurveKind = "alphaMax"
	// Particles3DCurveRotation edits Emitter3DConfig.RotationCurve.
	Particles3DCurveRotation Particles3DCurveKind = "rotation"
	// Particles3DCurveRotationMax edits Emitter3DConfig.RotationCurveMax.
	Particles3DCurveRotationMax Particles3DCurveKind = "rotationMax"
	// Particles3DCurveRate edits Emitter3DConfig.RateCurve.
	Particles3DCurveRate Particles3DCurveKind = "rate"
	// Particles3DCurveOrbit edits Emitter3DConfig.OrbitVelocity.
	Particles3DCurveOrbit Particles3DCurveKind = "orbit"
	// Particles3DCurveRadial edits Emitter3DConfig.RadialAccel.
	Particles3DCurveRadial Particles3DCurveKind = "radial"
	// Particles3DCurveTangential edits Emitter3DConfig.TangentialAccel.
	Particles3DCurveTangential Particles3DCurveKind = "tangential"
	// Particles3DCurveDamping edits Emitter3DConfig.Damping.
	Particles3DCurveDamping Particles3DCurveKind = "damping"
	// Particles3DCurveColor edits Emitter3DConfig.ColorCurve.
	Particles3DCurveColor Particles3DCurveKind = "color"
	// Particles3DCurveStartColor edits Emitter3DConfig.StartColor.
	Particles3DCurveStartColor Particles3DCurveKind = "startColor"
	// Particles3DCurveTrailWidth edits Emitter3DConfig.Trail.WidthCurve.
	Particles3DCurveTrailWidth Particles3DCurveKind = "trailWidth"
	// Particles3DCurveTrailColor edits Emitter3DConfig.Trail.ColorCurve.
	Particles3DCurveTrailColor Particles3DCurveKind = "trailColor"
)

// Particles3DHandleKind identifies an interactive 3D emitter shape gizmo handle in the preview viewport.
type Particles3DHandleKind string

const (
	// Particles3DHandleNone represents no active shape gizmo handle.
	Particles3DHandleNone Particles3DHandleKind = ""
	// Particles3DHandleRadius drags the radius of a sphere, hemisphere, cone, or ring emitter shape.
	Particles3DHandleRadius Particles3DHandleKind = "radius"
	// Particles3DHandleConeAngle drags the half-angle of a cone emitter shape.
	Particles3DHandleConeAngle Particles3DHandleKind = "coneAngle"
	// Particles3DHandleConeLength drags the frustum length of a cone emitter shape.
	Particles3DHandleConeLength Particles3DHandleKind = "coneLength"
	// Particles3DHandleBoxX drags the width (X extent) of a box emitter shape.
	Particles3DHandleBoxX Particles3DHandleKind = "boxX"
	// Particles3DHandleBoxY drags the height (Y extent) of a box emitter shape.
	Particles3DHandleBoxY Particles3DHandleKind = "boxY"
	// Particles3DHandleBoxZ drags the depth (Z extent) of a box emitter shape.
	Particles3DHandleBoxZ Particles3DHandleKind = "boxZ"
)

// Particles3DCamera describes the orbit camera for the 3D Particle VFX preview viewport.
type Particles3DCamera struct {
	// Yaw is the horizontal orbit angle in radians around +Y.
	Yaw float32
	// Pitch is the vertical elevation angle in radians clamped to [-1.48, 1.48].
	Pitch float32
	// Distance is the camera distance from Target in world units clamped to [0.5, 100].
	Distance float32
	// Target is the world-space look-at center.
	Target math3d.Vec3
	// FOV is the vertical field of view in radians (defaults to 50 degrees when <= 0).
	FOV float32
}

// DefaultParticles3DCamera returns the default orbit camera framing the 3D particle emitter origin.
func DefaultParticles3DCamera() Particles3DCamera {
	return Particles3DCamera{
		Yaw:      0.65,
		Pitch:    0.38,
		Distance: 7.5,
		Target:   math3d.Vec3{Y: 0.8},
		FOV:      float32(50 * math.Pi / 180),
	}
}

// Particles3DDiagnostic reports a live validation error or warning on the open 3D particle VFX config.
type Particles3DDiagnostic struct {
	Field    string
	Severity GraphDiagnosticSeverity
	Message  string
}

type particles3DCurveDrag struct {
	active     bool
	kind       Particles3DCurveKind
	index      int
	beforeRoot particles.Emitter3DConfig
	changed    bool
	minY, maxY float32
}

type particles3DShapeDrag struct {
	active      bool
	handle      Particles3DHandleKind
	beforeRoot  particles.Emitter3DConfig
	startShape  particles.Shape3D
	startX      float32
	startY      float32
	axisDX      float32
	axisDY      float32
	screenScale float32
	changed     bool
}

type particles3DBurstDrag struct {
	active  bool
	index   int
	before  []particles.Burst
	changed bool
}

type particles3DOrbitDrag struct {
	active       bool
	lastX, lastY float32
}

type particles3DScrubDrag struct {
	active     bool
	wasPlaying bool
}

type particles3DEditorState struct {
	cfg           particles.Emitter3DConfig
	path          string
	relPath       string
	saved         []byte
	dirty         bool
	dirtyValid    bool
	subPath       []int
	preview       *particles.Emitter3D
	playing       bool
	loop          bool
	duration      time.Duration
	elapsed       time.Duration
	previewStop   func()
	camera        Particles3DCamera
	showGrid      bool
	showGizmos    bool
	activeCurve   Particles3DCurveKind
	selectedStop  int
	bursts        []particles.Burst
	burstFired    []int
	selectedBurst int
	activeSection string
	viewportSize  core.Size
	curveSize     core.Size
	burstSize     core.Size
	scrubSize     core.Size
	curveDrag     particles3DCurveDrag
	shapeDrag     particles3DShapeDrag
	burstDrag     particles3DBurstDrag
	orbitDrag     particles3DOrbitDrag
	scrubDrag     particles3DScrubDrag
}

const (
	defaultParticles3DDuration  = 3 * time.Second
	minParticles3DDuration      = 100 * time.Millisecond
	maxParticles3DDuration      = 60 * time.Second
	particles3DSeekStep         = time.Second / 60
	minParticles3DBurstInterval = 10 * time.Millisecond
	maxParticles3DStepDT        = 250 * time.Millisecond
	maxParticles3DBurstsPerStep = 64
	particles3DMinPitch         = -1.48
	particles3DMaxPitch         = 1.48
	particles3DMinDist          = 0.5
	particles3DMaxDist          = 100.0
	particles3DMaxArc           = float32(2 * math.Pi)
	particles3DMaxConeAngle     = float32(math.Pi / 2)
)

func defaultParticles3DOpaqueWhite() core.Color {
	v := uint32(math.MaxUint32)
	return core.Color(v)
}

func defaultParticles3DConfig() particles.Emitter3DConfig {
	base2D := defaultParticleConfig()
	return particles.Emitter3DConfig{
		Space:        particles.SpaceWorld,
		Direction:    math3d.Vec3{Y: 1},
		Shape:        particles.Cone(0.4, 0.35),
		Billboard:    particles.BillboardSpherical,
		Blend:        particles.BlendAlpha,
		Rate:         32,
		MaxParticles: 256,
		LifetimeMin:  600 * time.Millisecond,
		LifetimeMax:  1200 * time.Millisecond,
		SpeedMin:     2.0,
		SpeedMax:     4.2,
		Spread:       0.25,
		Drag:         0.2,
		Gravity:      math3d.Vec3{Y: -2.4},
		SizeMin:      0.16,
		SizeMax:      0.32,
		SizeCurve: particles.FloatCurve{
			{T: 0, Value: 1},
			{T: 1, Value: 0.2},
		},
		AlphaCurve: particles.FloatCurve{
			{T: 0, Value: 1},
			{T: 0.75, Value: 0.85},
			{T: 1, Value: 0},
		},
		ColorCurve: slices.Clone(base2D.ColorCurve),
		Seed:       1,
	}
}

// cloneEmitter3DConfig returns a complete deep copy of cfg, preserving every field including unexported Shape3D internals.
func cloneEmitter3DConfig(cfg particles.Emitter3DConfig) particles.Emitter3DConfig {
	return particles.NewEmitter3D(cfg).Config()
}

// Particles3DOpen reports whether the 3D Particle VFX editor panel currently has an emitter open.
func (e *Editor) Particles3DOpen() bool {
	return e != nil && e.particles3D != nil
}

// Particles3D returns a deep copy of the root Emitter3DConfig open in the 3D Particle VFX editor, or nil when closed.
func (e *Editor) Particles3D() *particles.Emitter3DConfig {
	if e == nil || e.particles3D == nil {
		return nil
	}
	cp := cloneEmitter3DConfig(e.particles3D.cfg)
	return &cp
}

// particles3DActiveTargetReadOnly returns a read-only pointer to the active Emitter3DConfig without deep-cloning.
// Callers must not mutate the returned config or any slices/pointers reachable from it.
func (e *Editor) particles3DActiveTargetReadOnly() *particles.Emitter3DConfig {
	if e == nil || e.particles3D == nil {
		return nil
	}
	target := resolveParticles3DTarget(&e.particles3D.cfg, e.particles3D.subPath)
	if target == nil {
		return &e.particles3D.cfg
	}
	return target
}

// Particles3DActiveConfig returns a deep copy of the currently targeted Emitter3DConfig (the root or the selected nested sub-emitter), or nil when closed.
func (e *Editor) Particles3DActiveConfig() *particles.Emitter3DConfig {
	target := e.particles3DActiveTargetReadOnly()
	if target == nil {
		return nil
	}
	cp := cloneEmitter3DConfig(*target)
	return &cp
}

// Particles3DTargetPath returns a copy of the nested sub-emitter index path currently edited (empty for the root emitter).
func (e *Editor) Particles3DTargetPath() []int {
	if e == nil || e.particles3D == nil || len(e.particles3D.subPath) == 0 {
		return nil
	}
	return slices.Clone(e.particles3D.subPath)
}

// SetParticles3DTargetPath selects either the root emitter (empty path) or a nested sub-emitter config by index path.
func (e *Editor) SetParticles3DTargetPath(subPath []int) error {
	if e == nil || e.particles3D == nil {
		return ErrNoParticles3D
	}
	e.CancelParticles3DInteractions()
	if resolveParticles3DTarget(&e.particles3D.cfg, subPath) == nil {
		return fmt.Errorf("editor: invalid 3D sub-emitter path %v", subPath)
	}
	e.particles3D.subPath = slices.Clone(subPath)
	e.particles3D.selectedStop = -1
	e.clampParticles3DActiveCurve()
	e.particles3DConfigRev++
	e.notify()
	return nil
}

func resolveParticles3DTarget(root *particles.Emitter3DConfig, subPath []int) *particles.Emitter3DConfig {
	cur := root
	for _, idx := range subPath {
		if idx < 0 || idx >= len(cur.SubEmitters) {
			return nil
		}
		cur = &cur.SubEmitters[idx].Config
	}
	return cur
}

func (e *Editor) clampParticles3DSubPath() {
	if e == nil || e.particles3D == nil {
		return
	}
	cur := &e.particles3D.cfg
	valid := 0
	for _, idx := range e.particles3D.subPath {
		if idx < 0 || idx >= len(cur.SubEmitters) {
			break
		}
		cur = &cur.SubEmitters[idx].Config
		valid++
	}
	if valid < len(e.particles3D.subPath) {
		e.particles3D.subPath = slices.Clone(e.particles3D.subPath[:valid])
	}
}

func (e *Editor) clampParticles3DActiveCurve() {
	if e == nil || e.particles3D == nil {
		return
	}
	if e.particles3D.activeCurve == "" {
		e.particles3D.activeCurve = Particles3DCurveSize
	}
	target := resolveParticles3DTarget(&e.particles3D.cfg, e.particles3D.subPath)
	if target != nil && target.Trail == nil &&
		(e.particles3D.activeCurve == Particles3DCurveTrailWidth || e.particles3D.activeCurve == Particles3DCurveTrailColor) {
		e.particles3D.activeCurve = Particles3DCurveSize
		e.particles3D.selectedStop = -1
	}
}

func (e *Editor) clampParticles3DSelectedStop() {
	if e == nil || e.particles3D == nil || e.particles3D.selectedStop < 0 {
		return
	}
	target := e.particles3DActiveTargetReadOnly()
	if target == nil {
		e.particles3D.selectedStop = -1
		return
	}
	kind := e.particles3D.activeCurve
	if isParticles3DColorCurve(kind) {
		ref, err := colorCurve3DRef(target, kind)
		if err != nil || e.particles3D.selectedStop >= len(*ref) {
			e.particles3D.selectedStop = -1
		}
		return
	}
	ref, err := floatCurve3DRef(target, kind)
	if err != nil || e.particles3D.selectedStop >= len(*ref) {
		e.particles3D.selectedStop = -1
	}
}

// Particles3DPath returns the OS file path of the open *.particles3d.yaml asset, or "".
func (e *Editor) Particles3DPath() string {
	if e == nil || e.particles3D == nil {
		return ""
	}
	return e.particles3D.path
}

// Particles3DDirty reports whether the open 3D particle emitter differs from the canonical YAML it was opened from or last saved to.
func (e *Editor) Particles3DDirty() bool {
	if e == nil || e.particles3D == nil {
		return false
	}
	if !e.particles3D.dirtyValid {
		data, err := particles.MarshalConfig3DYAML(e.particles3D.cfg)
		e.particles3D.dirty = err != nil || !bytes.Equal(data, e.particles3D.saved)
		e.particles3D.dirtyValid = true
	}
	return e.particles3D.dirty
}

// NewParticles3D opens a new starter 3D particle VFX asset in the 3D Particle VFX panel as an undoable command.
func (e *Editor) NewParticles3D() error {
	if e == nil {
		return errors.New("editor: nil editor")
	}
	if e.playing {
		return ErrPlaying
	}
	e.CancelParticles3DInteractions()
	cfg := defaultParticles3DConfig()
	saved, err := particles.MarshalConfig3DYAML(cfg)
	if err != nil {
		return err
	}
	e.swapParticles3D("New 3D particle VFX", &cfg, "", "", saved)
	e.revealPanelIfHiddenOrInactive(PanelParticles3D)
	e.notify()
	return nil
}

// OpenParticles3DYAML parses data as a versioned *.particles3d.yaml asset and opens it in the 3D Particle VFX editor as an undoable command.
func (e *Editor) OpenParticles3DYAML(data []byte) error {
	return e.openParticles3D(data, "", "")
}

// OpenParticles3DFile reads a *.particles3d.yaml file from disk and opens it in the 3D Particle VFX editor as an undoable command.
func (e *Editor) OpenParticles3DFile(filePath string) error {
	if e == nil {
		return errors.New("editor: nil editor")
	}
	data, err := os.ReadFile(filePath)
	if err != nil {
		return err
	}
	rel, _ := e.projectRel(filePath)
	return e.openParticles3D(data, filePath, rel)
}

// OpenParticles3DProjectFile opens relPath (slash-separated from the open project root) in the 3D Particle VFX editor, refusing paths escaping the project root.
func (e *Editor) OpenParticles3DProjectFile(relPath string) error {
	if e == nil || e.Project == nil || e.ProjectPath == "" {
		return ErrNoProject
	}
	abs, err := e.projectFile(relPath)
	if err != nil {
		return err
	}
	if err := verifyFileWithinProjectRoot(filepath.Dir(e.ProjectPath), abs); err != nil {
		return err
	}
	data, err := os.ReadFile(abs)
	if err != nil {
		return err
	}
	return e.openParticles3D(data, abs, relPath)
}

func (e *Editor) openParticles3D(data []byte, filePath, relPath string) error {
	if e == nil {
		return errors.New("editor: nil editor")
	}
	if e.playing {
		return ErrPlaying
	}
	var root string
	if e.ProjectPath != "" {
		root = filepath.Dir(e.ProjectPath)
	}
	cfg, err := thumbcache.ParseParticles3D(root, data)
	if err != nil {
		if filePath != "" {
			return fmt.Errorf("%s: %w", filePath, err)
		}
		return err
	}
	canonical, err := particles.MarshalConfig3DYAML(cfg)
	if err != nil {
		return err
	}
	e.CancelParticles3DInteractions()
	label := "Open 3D particle VFX"
	if relPath != "" {
		label += " " + relPath
	} else if filePath != "" {
		label += " " + filepath.Base(filePath)
	}
	e.swapParticles3D(label, &cfg, filePath, relPath, canonical)
	e.revealPanelIfHiddenOrInactive(PanelParticles3D)
	e.notify()
	return nil
}

// CloseParticles3D closes the open 3D Particle VFX panel as an undoable command.
func (e *Editor) CloseParticles3D() error {
	if e == nil || e.particles3D == nil {
		return nil
	}
	if e.playing {
		return ErrPlaying
	}
	e.CancelParticles3DInteractions()
	e.swapParticles3D("Close 3D particle VFX", nil, "", "", nil)
	return nil
}

// SaveParticles3DYAML validates and encodes the open 3D particle emitter as canonical deterministic YAML.
func (e *Editor) SaveParticles3DYAML() ([]byte, error) {
	if e == nil || e.particles3D == nil {
		return nil, ErrNoParticles3D
	}
	return particles.MarshalConfig3DYAML(e.particles3D.cfg)
}

// SaveParticles3DFile encodes the open 3D particle emitter to canonical YAML, writes it atomically to filePath, remembers filePath, and clears dirty state.
func (e *Editor) SaveParticles3DFile(filePath string) error {
	if e == nil || e.particles3D == nil {
		return ErrNoParticles3D
	}
	if e.playing {
		return ErrPlaying
	}
	e.commitActiveParticles3DDrags()
	data, err := e.SaveParticles3DYAML()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(filePath), 0o755); err != nil {
		return err
	}
	if err := writeFileAtomic(filePath, data); err != nil {
		return err
	}
	e.particles3D.path = filePath
	if rel, ok := e.projectRel(filePath); ok {
		e.particles3D.relPath = rel
	} else {
		e.particles3D.relPath = ""
	}
	e.particles3D.saved = data
	e.particles3D.dirty = false
	e.particles3D.dirtyValid = true
	e.particles3DConfigRev++
	e.filesRev++
	e.invalidateProjectIndex()
	e.s3d.stale = true
	e.Status = "Saved 3D particle VFX " + filePath
	e.notify()
	e.CheckProblems()
	return nil
}

// SaveParticles3D persists the open 3D particle emitter via OnSaveParticles3D or Particles3DPath.
func (e *Editor) SaveParticles3D() error {
	if e == nil || e.particles3D == nil {
		return ErrNoParticles3D
	}
	if e.playing {
		return ErrPlaying
	}
	e.commitActiveParticles3DDrags()
	if e.OnSaveParticles3D != nil {
		data, err := e.SaveParticles3DYAML()
		if err != nil {
			return err
		}
		if err := e.OnSaveParticles3D(data); err != nil {
			return err
		}
		e.particles3D.saved = data
		e.particles3D.dirty = false
		e.particles3D.dirtyValid = true
		e.particles3DConfigRev++
		e.Status = "Saved 3D particle VFX"
		e.notify()
		return nil
	}
	if e.particles3D.path == "" {
		return errors.New("editor: 3D particle emitter has no file path; pass one to SaveParticles3DFile or set OnSaveParticles3D")
	}
	return e.SaveParticles3DFile(e.particles3D.path)
}

func (e *Editor) commitActiveParticles3DDrags() {
	_ = e.EndParticles3DCurveDrag()
	_ = e.EndParticles3DShapeHandleDrag()
	_ = e.EndParticles3DBurstDrag()
	e.EndParticles3DOrbitDrag()
	e.EndParticles3DScrubDrag()
}

// Particles3DDiagnostics validates the open 3D particle emitter config and returns live errors and warnings.
func (e *Editor) Particles3DDiagnostics() []Particles3DDiagnostic {
	if e == nil || e.particles3D == nil {
		return nil
	}
	return validateParticles3DDiagnostics(&e.particles3D.cfg, e.particles3D.bursts)
}

func validateParticles3DDiagnostics(cfg *particles.Emitter3DConfig, bursts []particles.Burst) []Particles3DDiagnostic {
	if cfg == nil {
		return nil
	}
	var diags []Particles3DDiagnostic
	if _, err := particles.MarshalConfig3DYAML(*cfg); err != nil {
		diags = append(diags, Particles3DDiagnostic{
			Severity: GraphDiagError,
			Message:  err.Error(),
		})
	}
	if cfg.LifetimeMax > 0 && cfg.LifetimeMax < cfg.LifetimeMin {
		diags = append(diags, Particles3DDiagnostic{
			Field:    "lifetimeMax",
			Severity: GraphDiagWarning,
			Message:  "lifetimeMax is less than lifetimeMin",
		})
	}
	if cfg.SpeedMax < cfg.SpeedMin && cfg.SpeedMax != 0 {
		diags = append(diags, Particles3DDiagnostic{
			Field:    "speedMax",
			Severity: GraphDiagWarning,
			Message:  "speedMax is less than speedMin",
		})
	}
	if cfg.SizeMax > 0 && cfg.SizeMax < cfg.SizeMin {
		diags = append(diags, Particles3DDiagnostic{
			Field:    "sizeMax",
			Severity: GraphDiagWarning,
			Message:  "sizeMax is less than sizeMin",
		})
	}
	if cfg.Rate <= 0 && len(bursts) == 0 {
		diags = append(diags, Particles3DDiagnostic{
			Field:    "rate",
			Severity: GraphDiagWarning,
			Message:  "rate is 0 with no preview bursts configured",
		})
	}
	if cfg.Simulation == particles.SimulationGPU && cfg.MaxParticles > particles.MaxParticlesLimit && cfg.FallbackMaxParticles == 0 {
		diags = append(diags, Particles3DDiagnostic{
			Field:    "fallbackMaxParticles",
			Severity: GraphDiagWarning,
			Message:  fmt.Sprintf("GPU maxParticles (%d) exceeds CPU cap (%d); set fallbackMaxParticles for non-compute devices", cfg.MaxParticles, particles.MaxParticlesLimit),
		})
	}
	if cfg.Shape.String() == "mesh" && strings.TrimSpace(cfg.Shape.MeshPath()) == "" && cfg.Shape.Surface() == nil {
		diags = append(diags, Particles3DDiagnostic{
			Field:    "shape.meshPath",
			Severity: GraphDiagWarning,
			Message:  "mesh shape has no meshPath set",
		})
	}
	return diags
}

// EditParticles3D applies edit to a deep copy of the currently targeted Emitter3DConfig (root or active sub-emitter), validates it through particles.MarshalConfig3DYAML, records an undoable command, and reloads the live preview emitter.
func (e *Editor) EditParticles3D(label string, edit func(cfg *particles.Emitter3DConfig) error) error {
	if e == nil || e.particles3D == nil {
		return ErrNoParticles3D
	}
	if e.playing {
		return ErrPlaying
	}
	e.CancelParticles3DInteractions()
	before := cloneEmitter3DConfig(e.particles3D.cfg)
	after := cloneEmitter3DConfig(e.particles3D.cfg)
	target := resolveParticles3DTarget(&after, e.particles3D.subPath)
	if target == nil {
		return fmt.Errorf("editor: invalid 3D sub-emitter path %v", e.particles3D.subPath)
	}
	if err := edit(target); err != nil {
		return err
	}
	if _, err := particles.MarshalConfig3DYAML(after); err != nil {
		return err
	}
	if reflect.DeepEqual(before, after) {
		return nil
	}
	e.History.Execute(&particles3DEditCmd{
		ed:     e,
		label:  label,
		before: before,
		after:  cloneEmitter3DConfig(after),
	})
	return nil
}

func (e *Editor) swapParticles3D(label string, cfg *particles.Emitter3DConfig, filePath, relPath string, saved []byte) {
	var beforeCfg *particles.Emitter3DConfig
	var beforePath, beforeRel string
	var beforeSaved []byte
	var beforeBursts []particles.Burst
	if e.particles3D != nil {
		cp := cloneEmitter3DConfig(e.particles3D.cfg)
		beforeCfg = &cp
		beforePath = e.particles3D.path
		beforeRel = e.particles3D.relPath
		beforeSaved = slices.Clone(e.particles3D.saved)
		beforeBursts = slices.Clone(e.particles3D.bursts)
	}
	var afterCfg *particles.Emitter3DConfig
	if cfg != nil {
		cp := cloneEmitter3DConfig(*cfg)
		afterCfg = &cp
	}
	e.History.Execute(&particles3DSwapCmd{
		ed:           e,
		label:        label,
		beforeCfg:    beforeCfg,
		beforePath:   beforePath,
		beforeRel:    beforeRel,
		beforeSaved:  beforeSaved,
		beforeBursts: beforeBursts,
		afterCfg:     afterCfg,
		afterPath:    filePath,
		afterRel:     relPath,
		afterSaved:   slices.Clone(saved),
	})
}

type particles3DSwapCmd struct {
	ed           *Editor
	label        string
	beforeCfg    *particles.Emitter3DConfig
	beforePath   string
	beforeRel    string
	beforeSaved  []byte
	beforeBursts []particles.Burst
	afterCfg     *particles.Emitter3DConfig
	afterPath    string
	afterRel     string
	afterSaved   []byte
	afterBursts  []particles.Burst
}

func (c *particles3DSwapCmd) Label() string { return c.label }
func (c *particles3DSwapCmd) Do() {
	c.apply(c.afterCfg, c.afterPath, c.afterRel, c.afterSaved, c.afterBursts)
}
func (c *particles3DSwapCmd) Undo() {
	c.apply(c.beforeCfg, c.beforePath, c.beforeRel, c.beforeSaved, c.beforeBursts)
}

func (c *particles3DSwapCmd) apply(cfg *particles.Emitter3DConfig, filePath, relPath string, saved []byte, bursts []particles.Burst) {
	e := c.ed
	e.stopParticles3DPreviewLoop()
	e.particles3DOpenGen++
	e.particles3DConfigRev++
	if cfg == nil {
		e.particles3D = nil
		e.Status = c.label
		return
	}
	cloned := cloneEmitter3DConfig(*cfg)
	em := particles.NewEmitter3D(previewSafeEmitter3DConfig(cloned))
	st := &particles3DEditorState{
		cfg:           cloned,
		path:          filePath,
		relPath:       relPath,
		saved:         slices.Clone(saved),
		preview:       em,
		playing:       true,
		loop:          true,
		duration:      defaultParticles3DDuration,
		camera:        DefaultParticles3DCamera(),
		showGrid:      true,
		showGizmos:    true,
		activeCurve:   Particles3DCurveSize,
		selectedStop:  -1,
		bursts:        slices.Clone(bursts),
		burstFired:    make([]int, len(bursts)),
		selectedBurst: -1,
		activeSection: "shape",
	}
	e.particles3D = st
	e.startParticles3DPreviewLoop()
	e.Status = c.label
}

// previewSafeEmitter3DConfig returns a CPU-preview-safe copy of cfg (respecting FallbackMaxParticles and CPU particle cap recursively across sub-emitters).
func previewSafeEmitter3DConfig(cfg particles.Emitter3DConfig) particles.Emitter3DConfig {
	out := cloneEmitter3DConfig(cfg)
	if out.Simulation == particles.SimulationGPU && out.FallbackMaxParticles > 0 {
		out.MaxParticles = out.FallbackMaxParticles
	}
	if out.MaxParticles > particles.MaxParticlesLimit {
		out.MaxParticles = particles.MaxParticlesLimit
	}
	for i := range out.SubEmitters {
		out.SubEmitters[i].Config = previewSafeEmitter3DConfig(out.SubEmitters[i].Config)
	}
	return out
}

type particles3DEditCmd struct {
	ed     *Editor
	label  string
	before particles.Emitter3DConfig
	after  particles.Emitter3DConfig
}

func (c *particles3DEditCmd) Label() string { return c.label }
func (c *particles3DEditCmd) Do()           { c.apply(c.after) }
func (c *particles3DEditCmd) Undo()         { c.apply(c.before) }

func (c *particles3DEditCmd) apply(cfg particles.Emitter3DConfig) {
	e := c.ed
	if e.particles3D == nil {
		return
	}
	prevSeed := e.particles3D.cfg.Seed
	e.particles3D.cfg = cloneEmitter3DConfig(cfg)
	e.particles3D.dirtyValid = false
	e.particles3D.curveDrag = particles3DCurveDrag{}
	e.particles3D.shapeDrag = particles3DShapeDrag{}
	e.clampParticles3DSubPath()
	e.clampParticles3DActiveCurve()
	e.clampParticles3DSelectedStop()
	e.particles3DConfigRev++
	if prevSeed != e.particles3D.cfg.Seed {
		e.seekParticles3DInternal(e.particles3D.elapsed)
	} else {
		e.syncParticles3DPreviewConfig()
	}
	e.Status = c.label
}

func (e *Editor) syncParticles3DPreviewConfig() {
	if e == nil || e.particles3D == nil || e.particles3D.preview == nil {
		return
	}
	e.particles3D.preview.ReloadConfig(previewSafeEmitter3DConfig(e.particles3D.cfg))
}

// ---- Playback, Loop, Seed, Scrubber & Preview Burst Scheduling ----

// Particles3DPreview returns the live preview particles.Emitter3D, or nil when the panel is closed.
func (e *Editor) Particles3DPreview() *particles.Emitter3D {
	if e == nil || e.particles3D == nil {
		return nil
	}
	return e.particles3D.preview
}

// Particles3DPlaying reports whether the 3D particle preview playback loop is running.
func (e *Editor) Particles3DPlaying() bool {
	return e != nil && e.particles3D != nil && e.particles3D.playing
}

// Particles3DLoop reports whether the 3D particle preview wraps deterministically at Particles3DDuration.
func (e *Editor) Particles3DLoop() bool {
	return e != nil && e.particles3D != nil && e.particles3D.loop
}

// SetParticles3DLoop enables or disables looping at Particles3DDuration during live preview playback.
func (e *Editor) SetParticles3DLoop(loop bool) {
	if e == nil || e.particles3D == nil || e.particles3D.loop == loop {
		return
	}
	e.particles3D.loop = loop
	e.notify()
}

// Particles3DDuration returns the timeline/scrubber duration of the 3D particle preview.
func (e *Editor) Particles3DDuration() time.Duration {
	if e == nil || e.particles3D == nil || e.particles3D.duration <= 0 {
		return defaultParticles3DDuration
	}
	return e.particles3D.duration
}

// SetParticles3DDuration sets the scrubber and loop duration in [100ms, 60s].
func (e *Editor) SetParticles3DDuration(d time.Duration) error {
	if e == nil || e.particles3D == nil {
		return ErrNoParticles3D
	}
	if d < minParticles3DDuration || d > maxParticles3DDuration {
		return fmt.Errorf("editor: 3D particle preview duration must be between %v and %v", minParticles3DDuration, maxParticles3DDuration)
	}
	e.particles3D.duration = d
	e.particles3DConfigRev++
	if e.particles3D.elapsed > d {
		e.SeekParticles3D(d)
		return nil
	}
	e.notify()
	return nil
}

// Particles3DElapsed returns the current simulated elapsed time of the 3D particle preview.
func (e *Editor) Particles3DElapsed() time.Duration {
	if e == nil || e.particles3D == nil {
		return 0
	}
	return e.particles3D.elapsed
}

// PlayParticles3D starts or resumes live 3D particle preview playback.
func (e *Editor) PlayParticles3D() error {
	if e == nil || e.particles3D == nil {
		return ErrNoParticles3D
	}
	if e.particles3D.playing {
		return nil
	}
	e.particles3D.playing = true
	e.startParticles3DPreviewLoop()
	e.Status = "Playing 3D particle preview"
	e.notify()
	return nil
}

// PauseParticles3D pauses the live 3D particle preview while keeping live particles visible.
func (e *Editor) PauseParticles3D() {
	if e == nil || e.particles3D == nil || !e.particles3D.playing {
		return
	}
	e.stopParticles3DPreviewLoop()
	e.Status = "Paused 3D particle preview"
	e.notify()
}

// RestartParticles3D resets the live preview emitter, PRNG seed, elapsed time, and burst schedule back to t=0.
func (e *Editor) RestartParticles3D() {
	if e == nil || e.particles3D == nil || e.particles3D.preview == nil {
		return
	}
	e.resetParticles3DPreviewInternal()
	e.Status = "Restarted 3D particle preview"
	e.notify()
}

func (e *Editor) resetParticles3DPreviewInternal() {
	st := e.particles3D
	if st == nil || st.preview == nil {
		return
	}
	st.preview.ReloadConfig(previewSafeEmitter3DConfig(st.cfg))
	st.preview.Reset()
	st.elapsed = 0
	if len(st.burstFired) != len(st.bursts) {
		st.burstFired = make([]int, len(st.bursts))
	} else {
		clear(st.burstFired)
	}
}

// StepParticles3D advances the live 3D particle preview by dt (even while paused), firing any scheduled preview bursts along the way.
func (e *Editor) StepParticles3D(dt time.Duration) {
	if e == nil || e.particles3D == nil || e.particles3D.preview == nil || dt <= 0 {
		return
	}
	e.stepParticles3DInternal(dt, false)
	e.notify()
}

func (e *Editor) stepParticles3DInternal(dt time.Duration, fromLoop bool) {
	st := e.particles3D
	if st == nil || st.preview == nil || dt <= 0 {
		return
	}
	if dt > maxParticles3DStepDT {
		dt = maxParticles3DStepDT
	}
	if st.loop && st.duration > 0 && st.elapsed >= st.duration {
		e.resetParticles3DPreviewInternal()
	}
	prev := st.elapsed
	var next time.Duration
	if math.MaxInt64-int64(prev) < int64(dt) {
		next = time.Duration(math.MaxInt64)
	} else {
		next = prev + dt
	}
	e.fireScheduledBursts3D(prev, next)
	st.preview.Step(dt)
	st.elapsed = next
	if st.loop && st.duration > 0 && st.elapsed > st.duration {
		overflow := st.elapsed % st.duration
		e.seekParticles3DInternal(overflow)
	}
	if fromLoop {
		e.particles3DStepRev = e.revision + 1
	}
}

func (e *Editor) fireScheduledBursts3D(prev, next time.Duration) {
	st := e.particles3D
	if st == nil || st.preview == nil || len(st.bursts) == 0 {
		return
	}
	if len(st.burstFired) != len(st.bursts) {
		st.burstFired = make([]int, len(st.bursts))
	}
	for i, b := range st.bursts {
		if b.Count <= 0 || b.Time < 0 {
			continue
		}
		maxCycles := b.Cycles
		if maxCycles == 0 {
			maxCycles = 1
		}
		k := st.burstFired[i]
		if maxCycles > 0 && k >= maxCycles {
			continue
		}
		iv := b.Interval
		if maxCycles != 1 && iv > 0 && iv < minParticles3DBurstInterval {
			iv = minParticles3DBurstInterval
		}
		// Jump k past prev via integer division instead of stepping one-by-one from 0.
		if b.Time < prev {
			if maxCycles == 1 || iv <= 0 {
				if k == 0 {
					st.burstFired[i] = 1
				}
				continue
			}
			diff := int64(prev) - int64(b.Time)
			minK64 := (diff-1)/int64(iv) + 1
			if minK64 > int64(math.MaxInt) {
				continue
			}
			if int(minK64) > k {
				k = int(minK64)
				st.burstFired[i] = k
			}
		}
		fired := 0
		for fired < maxParticles3DBurstsPerStep {
			if maxCycles > 0 && k >= maxCycles {
				break
			}
			var fireAt time.Duration
			if k == 0 {
				fireAt = b.Time
			} else {
				if iv <= 0 {
					break
				}
				if int64(k) > (math.MaxInt64-int64(b.Time))/int64(iv) {
					break
				}
				fireAt = b.Time + time.Duration(k)*iv
			}
			if fireAt > next {
				break
			}
			if fireAt >= prev || (prev == 0 && fireAt == 0) {
				st.preview.Burst(b.Count)
				fired++
			}
			k++
			st.burstFired[i] = k
		}
		if fired >= maxParticles3DBurstsPerStep && iv > 0 && next >= b.Time {
			pastNext := (int64(next)-int64(b.Time))/int64(iv) + 1
			if pastNext > int64(k) && pastNext <= int64(math.MaxInt) {
				if maxCycles > 0 && int(pastNext) > maxCycles {
					st.burstFired[i] = maxCycles
				} else {
					st.burstFired[i] = int(pastNext)
				}
			}
		}
	}
}

// SeekParticles3D deterministically resets the preview emitter to t=0 with the configured Seed and simulates forward in fixed 1/60s steps to target.
func (e *Editor) SeekParticles3D(target time.Duration) {
	if e == nil || e.particles3D == nil || e.particles3D.preview == nil {
		return
	}
	e.seekParticles3DInternal(target)
	e.notify()
}

func (e *Editor) seekParticles3DInternal(target time.Duration) {
	st := e.particles3D
	if st == nil || st.preview == nil {
		return
	}
	if target < 0 {
		target = 0
	}
	maxDur := min(e.Particles3DDuration(), maxParticles3DDuration)
	if target > maxDur {
		target = maxDur
	}
	e.resetParticles3DPreviewInternal()
	if target == 0 {
		e.fireScheduledBursts3D(0, 0)
		return
	}
	var cur time.Duration
	for cur < target {
		step := particles3DSeekStep
		if rem := target - cur; rem < step {
			step = rem
		}
		next := cur + step
		e.fireScheduledBursts3D(cur, next)
		st.preview.Step(step)
		cur = next
	}
	st.elapsed = target
}

// BurstParticles3DPreview immediately emits count particles into the live 3D preview emitter.
func (e *Editor) BurstParticles3DPreview(count int) {
	if e == nil || e.particles3D == nil || e.particles3D.preview == nil || count <= 0 {
		return
	}
	e.particles3D.preview.Burst(count)
	e.notify()
}

func (e *Editor) startParticles3DPreviewLoop() {
	if e == nil || e.particles3D == nil || !e.particles3D.playing || e.scope == nil || e.particles3D.previewStop != nil {
		return
	}
	loop := &gameloop.Loop{
		Rate: e.PlayRate,
		Update: func(dt time.Duration) {
			if e.particles3D == nil || !e.particles3D.playing {
				return
			}
			e.stepParticles3DInternal(dt, true)
			e.notify()
		},
	}
	e.scope.Run(func() {
		e.particles3D.previewStop = loop.Run(e.scope)
	})
}

func (e *Editor) stopParticles3DPreviewLoop() {
	if e == nil || e.particles3D == nil {
		return
	}
	e.particles3D.playing = false
	if e.particles3D.previewStop != nil {
		e.particles3D.previewStop()
		e.particles3D.previewStop = nil
	}
}

// ---- Orbit Camera & Viewport Toggles ----

// Particles3DCameraState returns the current preview orbit camera settings.
func (e *Editor) Particles3DCameraState() Particles3DCamera {
	if e == nil || e.particles3D == nil {
		return DefaultParticles3DCamera()
	}
	return e.particles3D.camera
}

// OrbitParticles3DCamera rotates the preview orbit camera by (dYaw, dPitch) radians, clamping pitch to avoid gimbal lock.
func (e *Editor) OrbitParticles3DCamera(dYaw, dPitch float32) {
	if e == nil || e.particles3D == nil || !isFiniteFloat32(dYaw) || !isFiniteFloat32(dPitch) {
		return
	}
	cam := &e.particles3D.camera
	cam.Yaw += dYaw
	cam.Pitch = clampFloat32(cam.Pitch+dPitch, particles3DMinPitch, particles3DMaxPitch)
	e.notify()
}

// ZoomParticles3DCamera scales the preview camera orbit distance by factor (> 0), clamped to [0.5, 100].
func (e *Editor) ZoomParticles3DCamera(factor float32) {
	if e == nil || e.particles3D == nil || !isFiniteFloat32(factor) || factor <= 0 {
		return
	}
	cam := &e.particles3D.camera
	cam.Distance = clampFloat32(cam.Distance*factor, particles3DMinDist, particles3DMaxDist)
	e.notify()
}

// ResetParticles3DCamera restores the preview camera to DefaultParticles3DCamera.
func (e *Editor) ResetParticles3DCamera() {
	if e == nil || e.particles3D == nil {
		return
	}
	e.particles3D.camera = DefaultParticles3DCamera()
	e.notify()
}

// Particles3DShowGrid reports whether the preview viewport draws the XZ reference ground grid.
func (e *Editor) Particles3DShowGrid() bool {
	return e != nil && e.particles3D != nil && e.particles3D.showGrid
}

// SetParticles3DShowGrid toggles the preview viewport's reference ground grid.
func (e *Editor) SetParticles3DShowGrid(on bool) {
	if e == nil || e.particles3D == nil || e.particles3D.showGrid == on {
		return
	}
	e.particles3D.showGrid = on
	e.notify()
}

// Particles3DShowGizmos reports whether the preview viewport draws wireframe emitter shape, collider, and attractor gizmos.
func (e *Editor) Particles3DShowGizmos() bool {
	return e != nil && e.particles3D != nil && e.particles3D.showGizmos
}

// SetParticles3DShowGizmos toggles wireframe shape, collider, and attractor gizmos in the preview viewport.
func (e *Editor) SetParticles3DShowGizmos(on bool) {
	if e == nil || e.particles3D == nil || e.particles3D.showGizmos == on {
		return
	}
	e.particles3D.showGizmos = on
	e.notify()
}

// BeginParticles3DOrbitDrag starts an orbit camera drag at viewport coordinates (x, y).
func (e *Editor) BeginParticles3DOrbitDrag(x, y float32) {
	if e == nil || e.particles3D == nil || !isFiniteFloat32(x) || !isFiniteFloat32(y) {
		return
	}
	e.CancelParticles3DInteractions()
	e.particles3D.orbitDrag = particles3DOrbitDrag{active: true, lastX: x, lastY: y}
}

// UpdateParticles3DOrbitDrag orbits the preview camera from the delta since the previous drag position.
func (e *Editor) UpdateParticles3DOrbitDrag(x, y float32) {
	if e == nil || e.particles3D == nil || !e.particles3D.orbitDrag.active || !isFiniteFloat32(x) || !isFiniteFloat32(y) {
		return
	}
	dx := x - e.particles3D.orbitDrag.lastX
	dy := y - e.particles3D.orbitDrag.lastY
	e.particles3D.orbitDrag.lastX = x
	e.particles3D.orbitDrag.lastY = y
	e.OrbitParticles3DCamera(-dx*0.01, dy*0.01)
}

// EndParticles3DOrbitDrag finishes any active orbit camera drag.
func (e *Editor) EndParticles3DOrbitDrag() {
	if e == nil || e.particles3D == nil {
		return
	}
	e.particles3D.orbitDrag = particles3DOrbitDrag{}
}

// ---- Scrubber Drag ----

// BeginParticles3DScrubDrag starts dragging the playback scrubber, pausing live playback until release.
func (e *Editor) BeginParticles3DScrubDrag() {
	if e == nil || e.particles3D == nil {
		return
	}
	e.CancelParticles3DInteractions()
	wasPlaying := e.particles3D.playing
	if wasPlaying {
		e.stopParticles3DPreviewLoop()
	}
	e.particles3D.scrubDrag = particles3DScrubDrag{active: true, wasPlaying: wasPlaying}
}

// UpdateParticles3DScrubDrag seeks the preview deterministically to target while dragging the scrubber.
func (e *Editor) UpdateParticles3DScrubDrag(target time.Duration) {
	if e == nil || e.particles3D == nil || !e.particles3D.scrubDrag.active {
		return
	}
	e.SeekParticles3D(target)
}

// EndParticles3DScrubDrag ends an active scrubber drag and resumes playback if it was running before scrubbing.
func (e *Editor) EndParticles3DScrubDrag() {
	if e == nil || e.particles3D == nil || !e.particles3D.scrubDrag.active {
		return
	}
	wasPlaying := e.particles3D.scrubDrag.wasPlaying
	e.particles3D.scrubDrag = particles3DScrubDrag{}
	if wasPlaying {
		_ = e.PlayParticles3D()
	}
}

// CancelParticles3DScrubDrag cancels an active scrubber drag without resuming playback.
func (e *Editor) CancelParticles3DScrubDrag() bool {
	if e == nil || e.particles3D == nil || !e.particles3D.scrubDrag.active {
		return false
	}
	e.particles3D.scrubDrag = particles3DScrubDrag{}
	e.notify()
	return true
}

// ---- Draggable 3D Emitter Shape Handles ----

func defaultParticles3DHandleScreenAxis(handle Particles3DHandleKind) (float32, float32) {
	switch handle {
	case Particles3DHandleConeLength, Particles3DHandleBoxY:
		return 0, -1
	default:
		return 1, 0
	}
}

// BeginParticles3DShapeHandleDrag starts dragging a 3D emitter shape gizmo handle with coalesced single-undo commit on release.
func (e *Editor) BeginParticles3DShapeHandleDrag(handle Particles3DHandleKind, startX, startY, screenScale float32) error {
	axisDX, axisDY := defaultParticles3DHandleScreenAxis(handle)
	return e.beginParticles3DShapeHandleDragProjected(handle, startX, startY, axisDX, axisDY, screenScale)
}

func (e *Editor) beginParticles3DShapeHandleDragProjected(handle Particles3DHandleKind, startX, startY, axisDX, axisDY, screenScale float32) error {
	if e == nil || e.particles3D == nil {
		return ErrNoParticles3D
	}
	if e.playing {
		return ErrPlaying
	}
	if handle == Particles3DHandleNone || !isFiniteFloat32(startX) || !isFiniteFloat32(startY) {
		return errors.New("editor: invalid shape handle drag parameters")
	}
	if !isFiniteFloat32(axisDX) || !isFiniteFloat32(axisDY) || axisDX*axisDX+axisDY*axisDY < 1e-6 {
		axisDX, axisDY = defaultParticles3DHandleScreenAxis(handle)
	} else {
		l := float32(math.Sqrt(float64(axisDX)*float64(axisDX) + float64(axisDY)*float64(axisDY)))
		axisDX /= l
		axisDY /= l
	}
	if !isFiniteFloat32(screenScale) || screenScale <= 1e-4 {
		screenScale = 40
	}
	e.CancelParticles3DInteractions()
	target := resolveParticles3DTarget(&e.particles3D.cfg, e.particles3D.subPath)
	if target == nil {
		return fmt.Errorf("editor: invalid 3D sub-emitter path %v", e.particles3D.subPath)
	}
	e.particles3D.shapeDrag = particles3DShapeDrag{
		active:      true,
		handle:      handle,
		beforeRoot:  cloneEmitter3DConfig(e.particles3D.cfg),
		startShape:  target.Shape,
		startX:      startX,
		startY:      startY,
		axisDX:      axisDX,
		axisDY:      axisDY,
		screenScale: screenScale,
	}
	e.notify()
	return nil
}

// UpdateParticles3DShapeHandleDrag updates the active emitter shape parameter from current pointer coordinates (x, y).
func (e *Editor) UpdateParticles3DShapeHandleDrag(x, y float32) error {
	if e == nil || e.particles3D == nil || !e.particles3D.shapeDrag.active {
		return nil
	}
	if !isFiniteFloat32(x) || !isFiniteFloat32(y) {
		return errors.New("editor: shape handle coordinates must be finite")
	}
	sd := &e.particles3D.shapeDrag
	target := resolveParticles3DTarget(&e.particles3D.cfg, e.particles3D.subPath)
	if target == nil {
		return nil
	}
	delta := ((x-sd.startX)*sd.axisDX + (y-sd.startY)*sd.axisDY) / sd.screenScale
	round2 := func(v float32) float32 {
		return float32(math.Round(float64(v)*100) / 100)
	}
	s := sd.startShape
	var next particles.Shape3D
	switch sd.handle {
	case Particles3DHandleRadius:
		r := max(float32(0), round2(s.Radius()+delta))
		next = rebuildShape3DWithParams(s, s.String(), r, s.Angle(), s.ConeLength(), s.Width(), s.Height(), s.Depth())
	case Particles3DHandleConeAngle:
		ang := clampFloat32(round2(s.Angle()+delta*0.6), 0, particles3DMaxConeAngle)
		next = rebuildShape3DWithParams(s, "cone", s.Radius(), ang, s.ConeLength(), 0, 0, 0)
	case Particles3DHandleConeLength:
		baseLen := s.ConeLength()
		if baseLen <= 0 {
			baseLen = 1.5
		}
		l := max(float32(0), round2(baseLen+delta))
		next = rebuildShape3DWithParams(s, "cone", s.Radius(), s.Angle(), l, 0, 0, 0)
	case Particles3DHandleBoxX:
		w := max(float32(0), round2(s.Width()+delta*2))
		next = rebuildShape3DWithParams(s, "box", 0, 0, 0, w, s.Height(), s.Depth())
	case Particles3DHandleBoxY:
		h := max(float32(0), round2(s.Height()+delta*2))
		next = rebuildShape3DWithParams(s, "box", 0, 0, 0, s.Width(), h, s.Depth())
	case Particles3DHandleBoxZ:
		d := max(float32(0), round2(s.Depth()+delta*2))
		next = rebuildShape3DWithParams(s, "box", 0, 0, 0, s.Width(), s.Height(), d)
	default:
		return nil
	}
	if !reflect.DeepEqual(target.Shape, next) {
		target.Shape = next
		sd.changed = true
		e.particles3D.dirtyValid = false
		e.particles3DConfigRev++
		e.syncParticles3DPreviewConfig()
		e.notify()
	}
	return nil
}

// EndParticles3DShapeHandleDrag commits an active shape gizmo handle drag as a single undoable command.
func (e *Editor) EndParticles3DShapeHandleDrag() error {
	if e == nil || e.particles3D == nil || !e.particles3D.shapeDrag.active {
		return nil
	}
	sd := e.particles3D.shapeDrag
	e.particles3D.shapeDrag = particles3DShapeDrag{}
	if !sd.changed {
		e.particles3D.cfg = sd.beforeRoot
		e.particles3D.dirtyValid = false
		e.particles3DConfigRev++
		e.syncParticles3DPreviewConfig()
		e.notify()
		return nil
	}
	after := cloneEmitter3DConfig(e.particles3D.cfg)
	if reflect.DeepEqual(sd.beforeRoot, after) {
		e.particles3D.cfg = sd.beforeRoot
		e.particles3D.dirtyValid = false
		e.particles3DConfigRev++
		e.syncParticles3DPreviewConfig()
		e.notify()
		return nil
	}
	e.particles3D.cfg = sd.beforeRoot
	e.History.Execute(&particles3DEditCmd{
		ed:     e,
		label:  "Resize 3D emitter shape",
		before: sd.beforeRoot,
		after:  cloneEmitter3DConfig(after),
	})
	return nil
}

// CancelParticles3DShapeHandleDrag aborts an active shape gizmo handle drag and restores the pre-drag config without recording history.
func (e *Editor) CancelParticles3DShapeHandleDrag() bool {
	if e == nil || e.particles3D == nil || !e.particles3D.shapeDrag.active {
		return false
	}
	before := e.particles3D.shapeDrag.beforeRoot
	e.particles3D.shapeDrag = particles3DShapeDrag{}
	e.particles3D.cfg = before
	e.particles3D.dirtyValid = false
	e.particles3DConfigRev++
	e.syncParticles3DPreviewConfig()
	e.notify()
	return true
}

// CancelParticles3DInteractions cancels any active 3D particle orbit, shape handle, curve, burst, or scrubber drag cleanly.
func (e *Editor) CancelParticles3DInteractions() bool {
	if e == nil || e.particles3D == nil {
		return false
	}
	any := false
	if e.particles3D.orbitDrag.active {
		e.particles3D.orbitDrag = particles3DOrbitDrag{}
		any = true
	}
	if e.CancelParticles3DShapeHandleDrag() {
		any = true
	}
	if e.CancelParticles3DCurveDrag() {
		any = true
	}
	if e.CancelParticles3DBurstDrag() {
		any = true
	}
	if e.CancelParticles3DScrubDrag() {
		any = true
	}
	return any
}

// ---- Shape Builder Helper ----

func rebuildShape3DWithParams(prev particles.Shape3D, kind string, radius, angle, coneLen, w, h, d float32) particles.Shape3D {
	var s particles.Shape3D
	switch kind {
	case "sphere":
		s = particles.Sphere(max(float32(0), radius))
		if prev.EmitFrom == particles.EmitFromShell {
			s = s.Shell()
		} else if prev.EmitFrom == particles.EmitFromVolume {
			s = s.Volume()
		}
		if prev.HasThickness() && s.EmitFrom != particles.EmitFromShell {
			s = s.Thickness(clamp01f32(prev.ThicknessValue()))
		}
		if arc := prev.ArcAngle(); arc > 0 && arc <= particles3DMaxArc {
			s = s.Arc(arc)
		}
	case "hemisphere":
		s = particles.Hemisphere(max(float32(0), radius))
		if prev.EmitFrom == particles.EmitFromShell {
			s = s.Shell()
		} else if prev.EmitFrom == particles.EmitFromVolume {
			s = s.Volume()
		}
		if prev.HasThickness() && s.EmitFrom != particles.EmitFromShell {
			s = s.Thickness(clamp01f32(prev.ThicknessValue()))
		}
		if arc := prev.ArcAngle(); arc > 0 && arc <= particles3DMaxArc {
			s = s.Arc(arc)
		}
	case "box":
		s = particles.Box(max(float32(0), w), max(float32(0), h), max(float32(0), d))
		switch prev.EmitFrom {
		case particles.EmitFromVolume:
			s = s.Volume()
		case particles.EmitFromSurface:
			s = s.EmitSurface()
		case particles.EmitFromEdges:
			s = s.Edges()
		}
	case "cone":
		s = particles.Cone(max(float32(0), radius), clampFloat32(angle, 0, particles3DMaxConeAngle))
		if coneLen > 0 {
			s = s.Length(coneLen)
		}
		switch prev.EmitFrom {
		case particles.EmitFromBase:
			s = s.Base()
		case particles.EmitFromVolume:
			s = s.Volume()
		case particles.EmitFromSurface:
			s = s.EmitSurface()
		}
		if arc := prev.ArcAngle(); arc > 0 && arc <= particles3DMaxArc {
			s = s.Arc(arc)
		}
	case "ring":
		s = particles.Ring3D(max(float32(0), radius))
		if arc := prev.ArcAngle(); arc > 0 && arc <= particles3DMaxArc {
			s = s.Arc(arc)
		}
	case "points":
		pts := prev.Points()
		norms := prev.PointNormals()
		if len(pts) == 0 {
			pts = []math3d.Vec3{{X: -0.5}, {X: 0.5}}
		}
		if len(norms) == len(pts) {
			s = particles.PointsWithNormals3D(pts, norms)
		} else {
			s = particles.Points3D(pts)
		}
	case "mesh":
		s = particles.MeshShape3D(prev.MeshPath(), prev.Surface())
	default:
		s = particles.Point3D()
	}
	s.Offset = prev.Offset
	s.Rotation = prev.Rotation
	s.Scale = prev.Scale
	return s
}

// ---- Structured Undoable Field Setters ----

// SetParticles3DSimulation sets Emitter3DConfig.Simulation ("", "cpu", or "gpu").
func (e *Editor) SetParticles3DSimulation(sim string) error {
	return e.EditParticles3D("Set 3D simulation mode", func(cfg *particles.Emitter3DConfig) error {
		cfg.Simulation = sim
		if sim != particles.SimulationGPU && cfg.MaxParticles > particles.MaxParticlesLimit {
			cfg.MaxParticles = particles.MaxParticlesLimit
		}
		return nil
	})
}

// SetParticles3DFallbackMaxParticles sets Emitter3DConfig.FallbackMaxParticles in [0, particles.MaxParticlesLimit].
func (e *Editor) SetParticles3DFallbackMaxParticles(n int) error {
	if n < 0 || n > particles.MaxParticlesLimit {
		return fmt.Errorf("editor: fallbackMaxParticles %d out of [0, %d]", n, particles.MaxParticlesLimit)
	}
	return e.EditParticles3D("Set fallback max particles", func(cfg *particles.Emitter3DConfig) error {
		cfg.FallbackMaxParticles = n
		return nil
	})
}

// SetParticles3DSpace sets Emitter3DConfig.Space to SpaceWorld or SpaceLocal.
func (e *Editor) SetParticles3DSpace(space particles.SimulationSpace) error {
	return e.EditParticles3D("Set 3D simulation space", func(cfg *particles.Emitter3DConfig) error {
		cfg.Space = space
		return nil
	})
}

// SetParticles3DPosition sets Emitter3DConfig.Position to a finite 3D vector.
func (e *Editor) SetParticles3DPosition(pos math3d.Vec3) error {
	if !pos.IsFinite() {
		return errors.New("editor: 3D position must be finite")
	}
	return e.EditParticles3D("Set 3D emitter position", func(cfg *particles.Emitter3DConfig) error {
		cfg.Position = pos
		return nil
	})
}

// SetParticles3DDirection sets Emitter3DConfig.Direction to a finite 3D vector.
func (e *Editor) SetParticles3DDirection(dir math3d.Vec3) error {
	if !dir.IsFinite() {
		return errors.New("editor: 3D direction must be finite")
	}
	return e.EditParticles3D("Set 3D emitter direction", func(cfg *particles.Emitter3DConfig) error {
		cfg.Direction = dir
		return nil
	})
}

// SetParticles3DDirectionMode sets Emitter3DConfig.DirectionMode.
func (e *Editor) SetParticles3DDirectionMode(mode particles.DirectionMode) error {
	return e.EditParticles3D("Set 3D direction mode", func(cfg *particles.Emitter3DConfig) error {
		cfg.DirectionMode = mode
		return nil
	})
}

// SetParticles3DSpherize sets Emitter3DConfig.Spherize in [0, 1].
func (e *Editor) SetParticles3DSpherize(v float32) error {
	if !isFiniteFloat32(v) || v < 0 || v > 1 {
		return errors.New("editor: spherize must be finite and in [0, 1]")
	}
	return e.EditParticles3D("Set 3D spherize", func(cfg *particles.Emitter3DConfig) error {
		cfg.Spherize = v
		return nil
	})
}

// SetParticles3DRandomizeDirection sets Emitter3DConfig.RandomizeDirection in [0, 1].
func (e *Editor) SetParticles3DRandomizeDirection(v float32) error {
	if !isFiniteFloat32(v) || v < 0 || v > 1 {
		return errors.New("editor: randomizeDirection must be finite and in [0, 1]")
	}
	return e.EditParticles3D("Set 3D randomize direction", func(cfg *particles.Emitter3DConfig) error {
		cfg.RandomizeDirection = v
		return nil
	})
}

// SetParticles3DShape sets Emitter3DConfig.Shape.
func (e *Editor) SetParticles3DShape(shape particles.Shape3D) error {
	return e.EditParticles3D("Set 3D emitter shape", func(cfg *particles.Emitter3DConfig) error {
		cfg.Shape = shape
		return nil
	})
}

// SetParticles3DRate sets Emitter3DConfig.Rate in [0, particles.MaxRateLimit].
func (e *Editor) SetParticles3DRate(rate float32) error {
	if !isFiniteFloat32(rate) || rate < 0 || rate > particles.MaxRateLimit {
		return fmt.Errorf("editor: 3D rate must be finite and in [0, %d]", particles.MaxRateLimit)
	}
	return e.EditParticles3D("Set 3D emission rate", func(cfg *particles.Emitter3DConfig) error {
		cfg.Rate = rate
		return nil
	})
}

// SetParticles3DRateCurveDuration sets Emitter3DConfig.RateCurveDuration to a non-negative duration.
func (e *Editor) SetParticles3DRateCurveDuration(d time.Duration) error {
	if d < 0 {
		return errors.New("editor: rateCurveDuration must be non-negative")
	}
	return e.EditParticles3D("Set 3D rate curve duration", func(cfg *particles.Emitter3DConfig) error {
		cfg.RateCurveDuration = d
		return nil
	})
}

// SetParticles3DMaxParticles sets Emitter3DConfig.MaxParticles respecting the active CPU or GPU particle limit.
func (e *Editor) SetParticles3DMaxParticles(n int) error {
	if n < 0 {
		return errors.New("editor: maxParticles must be non-negative")
	}
	return e.EditParticles3D("Set 3D max particles", func(cfg *particles.Emitter3DConfig) error {
		cfg.MaxParticles = n
		return nil
	})
}

// SetParticles3DOverflow sets Emitter3DConfig.Overflow.
func (e *Editor) SetParticles3DOverflow(policy particles.OverflowPolicy) error {
	return e.EditParticles3D("Set 3D overflow policy", func(cfg *particles.Emitter3DConfig) error {
		cfg.Overflow = policy
		return nil
	})
}

// SetParticles3DMaxTotalParticles sets Emitter3DConfig.MaxTotalParticles in [0, particles.MaxParticlesLimit].
func (e *Editor) SetParticles3DMaxTotalParticles(n int) error {
	if n < 0 || n > particles.MaxParticlesLimit {
		return fmt.Errorf("editor: maxTotalParticles must be in [0, %d]", particles.MaxParticlesLimit)
	}
	return e.EditParticles3D("Set 3D max total particles", func(cfg *particles.Emitter3DConfig) error {
		cfg.MaxTotalParticles = n
		return nil
	})
}

// SetParticles3DSeed sets Emitter3DConfig.Seed.
func (e *Editor) SetParticles3DSeed(seed uint64) error {
	return e.EditParticles3D("Set 3D emitter seed", func(cfg *particles.Emitter3DConfig) error {
		cfg.Seed = seed
		return nil
	})
}

// SetParticles3DLifetime sets Emitter3DConfig.LifetimeMin and LifetimeMax.
func (e *Editor) SetParticles3DLifetime(minLife, maxLife time.Duration) error {
	if minLife < 0 || maxLife < 0 {
		return errors.New("editor: 3D lifetime must be non-negative")
	}
	return e.EditParticles3D("Set 3D lifetime", func(cfg *particles.Emitter3DConfig) error {
		cfg.LifetimeMin, cfg.LifetimeMax = minLife, maxLife
		return nil
	})
}

// SetParticles3DSpeed sets Emitter3DConfig.SpeedMin and SpeedMax.
func (e *Editor) SetParticles3DSpeed(minSpd, maxSpd float32) error {
	if !isFiniteFloat32(minSpd) || !isFiniteFloat32(maxSpd) {
		return errors.New("editor: 3D speed must be finite")
	}
	return e.EditParticles3D("Set 3D speed", func(cfg *particles.Emitter3DConfig) error {
		cfg.SpeedMin, cfg.SpeedMax = minSpd, maxSpd
		return nil
	})
}

// SetParticles3DSpread sets Emitter3DConfig.Spread in radians (>= 0).
func (e *Editor) SetParticles3DSpread(rad float32) error {
	if !isFiniteFloat32(rad) || rad < 0 {
		return errors.New("editor: 3D spread must be finite and non-negative")
	}
	return e.EditParticles3D("Set 3D spread", func(cfg *particles.Emitter3DConfig) error {
		cfg.Spread = rad
		return nil
	})
}

// SetParticles3DDrag sets Emitter3DConfig.Drag (>= 0).
func (e *Editor) SetParticles3DDrag(drag float32) error {
	if !isFiniteFloat32(drag) || drag < 0 {
		return errors.New("editor: 3D drag must be finite and non-negative")
	}
	return e.EditParticles3D("Set 3D drag", func(cfg *particles.Emitter3DConfig) error {
		cfg.Drag = drag
		return nil
	})
}

// SetParticles3DGravity sets Emitter3DConfig.Gravity to a finite 3D acceleration vector.
func (e *Editor) SetParticles3DGravity(g math3d.Vec3) error {
	if !g.IsFinite() {
		return errors.New("editor: 3D gravity must be finite")
	}
	return e.EditParticles3D("Set 3D gravity", func(cfg *particles.Emitter3DConfig) error {
		cfg.Gravity = g
		return nil
	})
}

// SetParticles3DSize sets Emitter3DConfig.SizeMin and SizeMax.
func (e *Editor) SetParticles3DSize(minSz, maxSz float32) error {
	if !isFiniteFloat32(minSz) || !isFiniteFloat32(maxSz) {
		return errors.New("editor: 3D size must be finite")
	}
	return e.EditParticles3D("Set 3D size", func(cfg *particles.Emitter3DConfig) error {
		cfg.SizeMin, cfg.SizeMax = minSz, maxSz
		return nil
	})
}

// SetParticles3DSizeScale sets Emitter3DConfig.SizeScaleMin and SizeScaleMax.
func (e *Editor) SetParticles3DSizeScale(lo, hi math3d.Vec3) error {
	if !lo.IsFinite() || !hi.IsFinite() {
		return errors.New("editor: 3D size scale must be finite")
	}
	return e.EditParticles3D("Set 3D size scale", func(cfg *particles.Emitter3DConfig) error {
		cfg.SizeScaleMin, cfg.SizeScaleMax = lo, hi
		return nil
	})
}

// SetParticles3DInitialRotation sets Emitter3DConfig.InitialRotationMin and InitialRotationMax.
func (e *Editor) SetParticles3DInitialRotation(lo, hi float32) error {
	if !isFiniteFloat32(lo) || !isFiniteFloat32(hi) {
		return errors.New("editor: 3D initial rotation must be finite")
	}
	return e.EditParticles3D("Set 3D initial rotation", func(cfg *particles.Emitter3DConfig) error {
		cfg.InitialRotationMin, cfg.InitialRotationMax = lo, hi
		return nil
	})
}

// SetParticles3DRotationSpeed sets Emitter3DConfig.RotationSpeedMin and RotationSpeedMax.
func (e *Editor) SetParticles3DRotationSpeed(lo, hi float32) error {
	if !isFiniteFloat32(lo) || !isFiniteFloat32(hi) {
		return errors.New("editor: 3D rotation speed must be finite")
	}
	return e.EditParticles3D("Set 3D rotation speed", func(cfg *particles.Emitter3DConfig) error {
		cfg.RotationSpeedMin, cfg.RotationSpeedMax = lo, hi
		return nil
	})
}

// SetParticles3DAngularVelocity sets Emitter3DConfig.AngularVelocityMin and AngularVelocityMax.
func (e *Editor) SetParticles3DAngularVelocity(lo, hi math3d.Vec3) error {
	if !lo.IsFinite() || !hi.IsFinite() {
		return errors.New("editor: 3D angular velocity must be finite")
	}
	return e.EditParticles3D("Set 3D angular velocity", func(cfg *particles.Emitter3DConfig) error {
		cfg.AngularVelocityMin, cfg.AngularVelocityMax = lo, hi
		return nil
	})
}

// SetParticles3DAlignToVelocity toggles Emitter3DConfig.AlignToVelocity.
func (e *Editor) SetParticles3DAlignToVelocity(on bool) error {
	return e.EditParticles3D("Toggle align to velocity", func(cfg *particles.Emitter3DConfig) error {
		cfg.AlignToVelocity = on
		return nil
	})
}

// SetParticles3DBillboard sets Emitter3DConfig.Billboard.
func (e *Editor) SetParticles3DBillboard(mode particles.BillboardMode3D) error {
	return e.EditParticles3D("Set 3D billboard mode", func(cfg *particles.Emitter3DConfig) error {
		cfg.Billboard = mode
		return nil
	})
}

// SetParticles3DBlend sets Emitter3DConfig.Blend.
func (e *Editor) SetParticles3DBlend(mode particles.ParticleBlendMode) error {
	return e.EditParticles3D("Set 3D blend mode", func(cfg *particles.Emitter3DConfig) error {
		cfg.Blend = mode
		return nil
	})
}

// SetParticles3DStretchFactor sets Emitter3DConfig.StretchFactor.
func (e *Editor) SetParticles3DStretchFactor(v float32) error {
	if !isFiniteFloat32(v) {
		return errors.New("editor: stretchFactor must be finite")
	}
	return e.EditParticles3D("Set 3D stretch factor", func(cfg *particles.Emitter3DConfig) error {
		cfg.StretchFactor = v
		return nil
	})
}

// SetParticles3DAxis sets Emitter3DConfig.Axis for cylindrical billboarding.
func (e *Editor) SetParticles3DAxis(axis math3d.Vec3) error {
	if !axis.IsFinite() {
		return errors.New("editor: billboard axis must be finite")
	}
	return e.EditParticles3D("Set 3D billboard axis", func(cfg *particles.Emitter3DConfig) error {
		cfg.Axis = axis
		return nil
	})
}

// SetParticles3DColor sets Emitter3DConfig.Color.
func (e *Editor) SetParticles3DColor(col core.Color) error {
	return e.EditParticles3D("Set 3D base color", func(cfg *particles.Emitter3DConfig) error {
		cfg.Color = col
		return nil
	})
}

// SetParticles3DFlipbook sets Emitter3DConfig.Flipbook.
func (e *Editor) SetParticles3DFlipbook(fb particles.Flipbook3D) error {
	if fb.Columns < 0 || fb.Rows < 0 || !isFiniteFloat32(fb.FPS) || fb.FPS < 0 || !isFiniteFloat32(fb.Offset) || fb.Offset < 0 {
		return errors.New("editor: flipbook parameters must be finite and non-negative")
	}
	return e.EditParticles3D("Set 3D flipbook", func(cfg *particles.Emitter3DConfig) error {
		cfg.Flipbook = fb
		return nil
	})
}

// SetParticles3DTurbulence sets Emitter3DConfig.Turbulence.
func (e *Editor) SetParticles3DTurbulence(t particles.Turbulence3D) error {
	if !isFiniteFloat32(t.Strength) || t.Strength < 0 || !isFiniteFloat32(t.Scale) || t.Scale < 0 || !isFiniteFloat32(t.Speed) {
		return errors.New("editor: turbulence parameters must be finite and strength/scale non-negative")
	}
	return e.EditParticles3D("Set 3D turbulence", func(cfg *particles.Emitter3DConfig) error {
		cfg.Turbulence = t
		return nil
	})
}

// SetParticles3DCollisionRadius sets Emitter3DConfig.CollisionRadius (>= 0).
func (e *Editor) SetParticles3DCollisionRadius(r float32) error {
	if !isFiniteFloat32(r) || r < 0 {
		return errors.New("editor: collisionRadius must be finite and non-negative")
	}
	return e.EditParticles3D("Set 3D collision radius", func(cfg *particles.Emitter3DConfig) error {
		cfg.CollisionRadius = r
		return nil
	})
}

// AddParticles3DCollider appends c to Emitter3DConfig.Colliders.
func (e *Editor) AddParticles3DCollider(c particles.Collider3D) error {
	return e.EditParticles3D("Add 3D collider", func(cfg *particles.Emitter3DConfig) error {
		cfg.Colliders = append(cfg.Colliders, c)
		return nil
	})
}

// SetParticles3DCollider updates Emitter3DConfig.Colliders[index].
func (e *Editor) SetParticles3DCollider(index int, c particles.Collider3D) error {
	return e.EditParticles3D("Edit 3D collider", func(cfg *particles.Emitter3DConfig) error {
		if index < 0 || index >= len(cfg.Colliders) {
			return fmt.Errorf("editor: 3D collider index %d out of range", index)
		}
		cfg.Colliders[index] = c
		return nil
	})
}

// RemoveParticles3DCollider removes Emitter3DConfig.Colliders[index].
func (e *Editor) RemoveParticles3DCollider(index int) error {
	return e.EditParticles3D("Remove 3D collider", func(cfg *particles.Emitter3DConfig) error {
		if index < 0 || index >= len(cfg.Colliders) {
			return fmt.Errorf("editor: 3D collider index %d out of range", index)
		}
		cfg.Colliders = slices.Delete(cfg.Colliders, index, index+1)
		if len(cfg.Colliders) == 0 {
			cfg.Colliders = nil
		}
		return nil
	})
}

// AddParticles3DAttractor appends a to Emitter3DConfig.Attractors.
func (e *Editor) AddParticles3DAttractor(a particles.Attractor3D) error {
	return e.EditParticles3D("Add 3D attractor", func(cfg *particles.Emitter3DConfig) error {
		cfg.Attractors = append(cfg.Attractors, a)
		return nil
	})
}

// SetParticles3DAttractor updates Emitter3DConfig.Attractors[index].
func (e *Editor) SetParticles3DAttractor(index int, a particles.Attractor3D) error {
	return e.EditParticles3D("Edit 3D attractor", func(cfg *particles.Emitter3DConfig) error {
		if index < 0 || index >= len(cfg.Attractors) {
			return fmt.Errorf("editor: 3D attractor index %d out of range", index)
		}
		cfg.Attractors[index] = a
		return nil
	})
}

// RemoveParticles3DAttractor removes Emitter3DConfig.Attractors[index].
func (e *Editor) RemoveParticles3DAttractor(index int) error {
	return e.EditParticles3D("Remove 3D attractor", func(cfg *particles.Emitter3DConfig) error {
		if index < 0 || index >= len(cfg.Attractors) {
			return fmt.Errorf("editor: 3D attractor index %d out of range", index)
		}
		cfg.Attractors = slices.Delete(cfg.Attractors, index, index+1)
		if len(cfg.Attractors) == 0 {
			cfg.Attractors = nil
		}
		return nil
	})
}

// SetParticles3DTrailEnabled enables Emitter3DConfig.Trail with defaults or clears it when disabled.
func (e *Editor) SetParticles3DTrailEnabled(enabled bool) error {
	return e.EditParticles3D("Toggle 3D particle trail", func(cfg *particles.Emitter3DConfig) error {
		if !enabled {
			cfg.Trail = nil
			return nil
		}
		if cfg.Trail == nil {
			cfg.Trail = &particles.Trail3DConfig{
				Mode:           particles.Trail3DRibbon,
				MaxPoints:      24,
				Lifetime:       400 * time.Millisecond,
				MinDistance:    0.05,
				Width:          0.18,
				RadialSegments: 6,
				Color:          defaultParticles3DOpaqueWhite(),
			}
		}
		return nil
	})
}

// SetParticles3DTrail replaces Emitter3DConfig.Trail.
func (e *Editor) SetParticles3DTrail(tr *particles.Trail3DConfig) error {
	return e.EditParticles3D("Edit 3D particle trail", func(cfg *particles.Emitter3DConfig) error {
		if tr == nil {
			cfg.Trail = nil
			return nil
		}
		cp := *tr
		cp.WidthCurve = slices.Clone(tr.WidthCurve)
		cp.ColorCurve = slices.Clone(tr.ColorCurve)
		cfg.Trail = &cp
		return nil
	})
}

// AddParticles3DDrawPass appends dp to Emitter3DConfig.DrawPasses.
func (e *Editor) AddParticles3DDrawPass(dp particles.DrawPass3D) error {
	return e.EditParticles3D("Add 3D draw pass", func(cfg *particles.Emitter3DConfig) error {
		cfg.DrawPasses = append(cfg.DrawPasses, dp)
		return nil
	})
}

// SetParticles3DDrawPass updates Emitter3DConfig.DrawPasses[index].
func (e *Editor) SetParticles3DDrawPass(index int, dp particles.DrawPass3D) error {
	return e.EditParticles3D("Edit 3D draw pass", func(cfg *particles.Emitter3DConfig) error {
		if index < 0 || index >= len(cfg.DrawPasses) {
			return fmt.Errorf("editor: 3D draw pass index %d out of range", index)
		}
		cfg.DrawPasses[index] = dp
		return nil
	})
}

// RemoveParticles3DDrawPass removes Emitter3DConfig.DrawPasses[index].
func (e *Editor) RemoveParticles3DDrawPass(index int) error {
	return e.EditParticles3D("Remove 3D draw pass", func(cfg *particles.Emitter3DConfig) error {
		if index < 0 || index >= len(cfg.DrawPasses) {
			return fmt.Errorf("editor: 3D draw pass index %d out of range", index)
		}
		cfg.DrawPasses = slices.Delete(cfg.DrawPasses, index, index+1)
		if len(cfg.DrawPasses) == 0 {
			cfg.DrawPasses = nil
		}
		return nil
	})
}

// AddParticles3DSubEmitter appends rule to Emitter3DConfig.SubEmitters.
func (e *Editor) AddParticles3DSubEmitter(rule particles.SubEmitterRule3D) error {
	return e.EditParticles3D("Add 3D sub-emitter", func(cfg *particles.Emitter3DConfig) error {
		r := rule
		r.Config = cloneEmitter3DConfig(rule.Config)
		cfg.SubEmitters = append(cfg.SubEmitters, r)
		return nil
	})
}

// SetParticles3DSubEmitter updates trigger metadata on Emitter3DConfig.SubEmitters[index].
func (e *Editor) SetParticles3DSubEmitter(index int, mode particles.SubEmitterMode3D, amount int, frequency, inheritVelocity float32) error {
	return e.EditParticles3D("Edit 3D sub-emitter", func(cfg *particles.Emitter3DConfig) error {
		if index < 0 || index >= len(cfg.SubEmitters) {
			return fmt.Errorf("editor: 3D sub-emitter index %d out of range", index)
		}
		cfg.SubEmitters[index].Mode = mode
		cfg.SubEmitters[index].Amount = amount
		cfg.SubEmitters[index].Frequency = frequency
		cfg.SubEmitters[index].InheritVelocity = inheritVelocity
		return nil
	})
}

// RemoveParticles3DSubEmitter removes Emitter3DConfig.SubEmitters[index].
func (e *Editor) RemoveParticles3DSubEmitter(index int) error {
	return e.EditParticles3D("Remove 3D sub-emitter", func(cfg *particles.Emitter3DConfig) error {
		if index < 0 || index >= len(cfg.SubEmitters) {
			return fmt.Errorf("editor: 3D sub-emitter index %d out of range", index)
		}
		cfg.SubEmitters = slices.Delete(cfg.SubEmitters, index, index+1)
		if len(cfg.SubEmitters) == 0 {
			cfg.SubEmitters = nil
		}
		return nil
	})
}

// ---- Curve & Color Gradient Editing ----

// Particles3DActiveCurve returns the currently selected curve kind in the 3D Particle VFX curve editor.
func (e *Editor) Particles3DActiveCurve() Particles3DCurveKind {
	if e == nil || e.particles3D == nil || e.particles3D.activeCurve == "" {
		return Particles3DCurveSize
	}
	return e.particles3D.activeCurve
}

// SetParticles3DActiveCurve switches the active curve in the 3D Particle VFX curve editor and clears stop selection.
func (e *Editor) SetParticles3DActiveCurve(kind Particles3DCurveKind) {
	if e == nil || e.particles3D == nil || e.particles3D.activeCurve == kind {
		return
	}
	e.CancelParticles3DCurveDrag()
	e.particles3D.activeCurve = kind
	e.particles3D.selectedStop = -1
	e.particles3DConfigRev++
	e.notify()
}

// Particles3DSelectedStop returns the selected curve stop index, or -1 when none is selected.
func (e *Editor) Particles3DSelectedStop() int {
	if e == nil || e.particles3D == nil {
		return -1
	}
	return e.particles3D.selectedStop
}

// SelectParticles3DStop selects a curve stop index (-1 clears selection).
func (e *Editor) SelectParticles3DStop(index int) {
	if e == nil || e.particles3D == nil {
		return
	}
	e.particles3D.selectedStop = index
	e.particles3DConfigRev++
	e.notify()
}

func isParticles3DColorCurve(kind Particles3DCurveKind) bool {
	return kind == Particles3DCurveColor || kind == Particles3DCurveStartColor || kind == Particles3DCurveTrailColor
}

func floatCurve3DRef(cfg *particles.Emitter3DConfig, kind Particles3DCurveKind) (*particles.FloatCurve, error) {
	switch kind {
	case Particles3DCurveSize:
		return &cfg.SizeCurve, nil
	case Particles3DCurveSizeMax:
		return &cfg.SizeCurveMax, nil
	case Particles3DCurveAlpha:
		return &cfg.AlphaCurve, nil
	case Particles3DCurveAlphaMax:
		return &cfg.AlphaCurveMax, nil
	case Particles3DCurveRotation:
		return &cfg.RotationCurve, nil
	case Particles3DCurveRotationMax:
		return &cfg.RotationCurveMax, nil
	case Particles3DCurveRate:
		return &cfg.RateCurve, nil
	case Particles3DCurveOrbit:
		return &cfg.OrbitVelocity, nil
	case Particles3DCurveRadial:
		return &cfg.RadialAccel, nil
	case Particles3DCurveTangential:
		return &cfg.TangentialAccel, nil
	case Particles3DCurveDamping:
		return &cfg.Damping, nil
	case Particles3DCurveTrailWidth:
		if cfg.Trail == nil {
			return nil, errors.New("editor: 3D trail is not enabled")
		}
		return &cfg.Trail.WidthCurve, nil
	default:
		return nil, fmt.Errorf("editor: %q is not a 3D float curve", kind)
	}
}

func colorCurve3DRef(cfg *particles.Emitter3DConfig, kind Particles3DCurveKind) (*particles.ColorCurve, error) {
	switch kind {
	case Particles3DCurveColor:
		return &cfg.ColorCurve, nil
	case Particles3DCurveStartColor:
		return &cfg.StartColor, nil
	case Particles3DCurveTrailColor:
		if cfg.Trail == nil {
			return nil, errors.New("editor: 3D trail is not enabled")
		}
		return &cfg.Trail.ColorCurve, nil
	default:
		return nil, fmt.Errorf("editor: %q is not a 3D color curve", kind)
	}
}

func curve3DYBounds(kind Particles3DCurveKind, curve particles.FloatCurve) (minY, maxY float32) {
	switch kind {
	case Particles3DCurveAlpha, Particles3DCurveAlphaMax:
		return 0, 1
	case Particles3DCurveRotation, Particles3DCurveRotationMax, Particles3DCurveOrbit, Particles3DCurveRadial, Particles3DCurveTangential:
		minY, maxY = -4, 4
	default:
		minY, maxY = 0, 2
	}
	for _, s := range curve {
		if !isFiniteFloat32(s.Value) {
			continue
		}
		if s.Value < minY {
			minY = s.Value
		}
		if s.Value > maxY {
			maxY = s.Value
		}
	}
	if maxY-minY < 0.1 {
		maxY = minY + 1
	}
	return minY, maxY
}

// AddParticles3DFloatStop inserts a keyframe stop (t, val) into the named 3D float curve sorted by T and returns its index.
func (e *Editor) AddParticles3DFloatStop(kind Particles3DCurveKind, t, val float32) (int, error) {
	if !isFiniteFloat32(t) || !isFiniteFloat32(val) {
		return -1, errors.New("editor: 3D curve stop must be finite")
	}
	t = clamp01f32(t)
	if kind == Particles3DCurveAlpha || kind == Particles3DCurveAlphaMax {
		val = clamp01f32(val)
	}
	inserted := -1
	err := e.EditParticles3D("Add 3D curve stop", func(cfg *particles.Emitter3DConfig) error {
		ref, err := floatCurve3DRef(cfg, kind)
		if err != nil {
			return err
		}
		stop := particles.FloatStop{T: t, Value: val}
		idx := len(*ref)
		for i, s := range *ref {
			if t < s.T {
				idx = i
				break
			}
		}
		*ref = slices.Insert(*ref, idx, stop)
		inserted = idx
		return nil
	})
	if err == nil && e.particles3D != nil {
		e.particles3D.selectedStop = inserted
		e.particles3DConfigRev++
		e.notify()
	}
	return inserted, err
}

// SetParticles3DFloatStop updates the stop at index in the named 3D float curve, keeping stops sorted by T, and returns its new index.
func (e *Editor) SetParticles3DFloatStop(kind Particles3DCurveKind, index int, t, val float32) (int, error) {
	if !isFiniteFloat32(t) || !isFiniteFloat32(val) {
		return -1, errors.New("editor: 3D curve stop must be finite")
	}
	t = clamp01f32(t)
	if kind == Particles3DCurveAlpha || kind == Particles3DCurveAlphaMax {
		val = clamp01f32(val)
	}
	newIdx := index
	err := e.EditParticles3D("Edit 3D curve stop", func(cfg *particles.Emitter3DConfig) error {
		ref, err := floatCurve3DRef(cfg, kind)
		if err != nil {
			return err
		}
		if index < 0 || index >= len(*ref) {
			return fmt.Errorf("editor: 3D curve stop %d out of range", index)
		}
		ease := (*ref)[index].Ease
		stops := slices.Delete(slices.Clone(*ref), index, index+1)
		stop := particles.FloatStop{T: t, Value: val, Ease: ease}
		idx := len(stops)
		for i, s := range stops {
			if t < s.T {
				idx = i
				break
			}
		}
		*ref = slices.Insert(stops, idx, stop)
		newIdx = idx
		return nil
	})
	if err == nil && e.particles3D != nil {
		e.particles3D.selectedStop = newIdx
		e.particles3DConfigRev++
		e.notify()
	}
	return newIdx, err
}

// RemoveParticles3DFloatStop removes stop index from the named 3D float curve.
func (e *Editor) RemoveParticles3DFloatStop(kind Particles3DCurveKind, index int) error {
	err := e.EditParticles3D("Remove 3D curve stop", func(cfg *particles.Emitter3DConfig) error {
		ref, err := floatCurve3DRef(cfg, kind)
		if err != nil {
			return err
		}
		if index < 0 || index >= len(*ref) {
			return fmt.Errorf("editor: 3D curve stop %d out of range", index)
		}
		*ref = slices.Delete(*ref, index, index+1)
		if len(*ref) == 0 {
			*ref = nil
		}
		return nil
	})
	if err == nil && e.particles3D != nil {
		e.particles3D.selectedStop = -1
		e.particles3DConfigRev++
		e.notify()
	}
	return err
}

// AddParticles3DColorStop inserts a color stop (t, col) into the named 3D color gradient sorted by T and returns its index.
func (e *Editor) AddParticles3DColorStop(kind Particles3DCurveKind, t float32, col core.Color) (int, error) {
	if !isFiniteFloat32(t) {
		return -1, errors.New("editor: 3D color stop time must be finite")
	}
	t = clamp01f32(t)
	inserted := -1
	err := e.EditParticles3D("Add 3D color stop", func(cfg *particles.Emitter3DConfig) error {
		ref, err := colorCurve3DRef(cfg, kind)
		if err != nil {
			return err
		}
		stop := particles.ColorStop{T: t, Color: col}
		idx := len(*ref)
		for i, s := range *ref {
			if t < s.T {
				idx = i
				break
			}
		}
		*ref = slices.Insert(*ref, idx, stop)
		inserted = idx
		return nil
	})
	if err == nil && e.particles3D != nil {
		e.particles3D.selectedStop = inserted
		e.particles3DConfigRev++
		e.notify()
	}
	return inserted, err
}

// SetParticles3DColorStop updates color stop index in the named 3D color gradient, keeping stops sorted by T, and returns its new index.
func (e *Editor) SetParticles3DColorStop(kind Particles3DCurveKind, index int, t float32, col core.Color) (int, error) {
	if !isFiniteFloat32(t) {
		return -1, errors.New("editor: 3D color stop time must be finite")
	}
	t = clamp01f32(t)
	newIdx := index
	err := e.EditParticles3D("Edit 3D color stop", func(cfg *particles.Emitter3DConfig) error {
		ref, err := colorCurve3DRef(cfg, kind)
		if err != nil {
			return err
		}
		if index < 0 || index >= len(*ref) {
			return fmt.Errorf("editor: 3D color stop %d out of range", index)
		}
		ease := (*ref)[index].Ease
		stops := slices.Delete(slices.Clone(*ref), index, index+1)
		stop := particles.ColorStop{T: t, Color: col, Ease: ease}
		idx := len(stops)
		for i, s := range stops {
			if t < s.T {
				idx = i
				break
			}
		}
		*ref = slices.Insert(stops, idx, stop)
		newIdx = idx
		return nil
	})
	if err == nil && e.particles3D != nil {
		e.particles3D.selectedStop = newIdx
		e.particles3DConfigRev++
		e.notify()
	}
	return newIdx, err
}

// RemoveParticles3DColorStop removes color stop index from the named 3D color gradient.
func (e *Editor) RemoveParticles3DColorStop(kind Particles3DCurveKind, index int) error {
	err := e.EditParticles3D("Remove 3D color stop", func(cfg *particles.Emitter3DConfig) error {
		ref, err := colorCurve3DRef(cfg, kind)
		if err != nil {
			return err
		}
		if index < 0 || index >= len(*ref) {
			return fmt.Errorf("editor: 3D color stop %d out of range", index)
		}
		*ref = slices.Delete(*ref, index, index+1)
		if len(*ref) == 0 {
			*ref = nil
		}
		return nil
	})
	if err == nil && e.particles3D != nil {
		e.particles3D.selectedStop = -1
		e.particles3DConfigRev++
		e.notify()
	}
	return err
}

// BeginParticles3DCurveDrag begins dragging stop index on kind, snapshotting Y bounds so the plot does not rescale mid-drag.
func (e *Editor) BeginParticles3DCurveDrag(kind Particles3DCurveKind, index int) error {
	if e == nil || e.particles3D == nil {
		return ErrNoParticles3D
	}
	if e.playing {
		return ErrPlaying
	}
	e.CancelParticles3DInteractions()
	target := resolveParticles3DTarget(&e.particles3D.cfg, e.particles3D.subPath)
	if target == nil {
		return fmt.Errorf("editor: invalid 3D sub-emitter path %v", e.particles3D.subPath)
	}
	var minY, maxY float32
	if isParticles3DColorCurve(kind) {
		ref, err := colorCurve3DRef(target, kind)
		if err != nil || index < 0 || index >= len(*ref) {
			return fmt.Errorf("editor: 3D color stop %d out of range", index)
		}
	} else {
		ref, err := floatCurve3DRef(target, kind)
		if err != nil || index < 0 || index >= len(*ref) {
			return fmt.Errorf("editor: 3D curve stop %d out of range", index)
		}
		minY, maxY = curve3DYBounds(kind, *ref)
	}
	e.particles3D.selectedStop = index
	e.particles3DConfigRev++
	e.particles3D.curveDrag = particles3DCurveDrag{
		active:     true,
		kind:       kind,
		index:      index,
		beforeRoot: cloneEmitter3DConfig(e.particles3D.cfg),
		minY:       minY,
		maxY:       maxY,
	}
	e.notify()
	return nil
}

// beginParticles3DCurveInsertFloatDrag inserts a stop into a float curve and starts dragging it under a single undo snapshot.
func (e *Editor) beginParticles3DCurveInsertFloatDrag(kind Particles3DCurveKind, t, val, minY, maxY float32) error {
	if e == nil || e.particles3D == nil {
		return ErrNoParticles3D
	}
	if e.playing {
		return ErrPlaying
	}
	if !isFiniteFloat32(t) || !isFiniteFloat32(val) {
		return errors.New("editor: 3D curve stop must be finite")
	}
	e.CancelParticles3DInteractions()
	beforeRoot := cloneEmitter3DConfig(e.particles3D.cfg)
	target := resolveParticles3DTarget(&e.particles3D.cfg, e.particles3D.subPath)
	if target == nil {
		return fmt.Errorf("editor: invalid 3D sub-emitter path %v", e.particles3D.subPath)
	}
	ref, err := floatCurve3DRef(target, kind)
	if err != nil {
		return err
	}
	t = clamp01f32(t)
	if kind == Particles3DCurveAlpha || kind == Particles3DCurveAlphaMax {
		val = clamp01f32(val)
	}
	idx := len(*ref)
	for i, s := range *ref {
		if t < s.T {
			idx = i
			break
		}
	}
	*ref = slices.Insert(*ref, idx, particles.FloatStop{T: t, Value: val})
	e.particles3D.selectedStop = idx
	e.particles3D.dirtyValid = false
	e.particles3DConfigRev++
	e.particles3D.curveDrag = particles3DCurveDrag{
		active:     true,
		kind:       kind,
		index:      idx,
		beforeRoot: beforeRoot,
		changed:    true,
		minY:       minY,
		maxY:       maxY,
	}
	e.syncParticles3DPreviewConfig()
	e.notify()
	return nil
}

// beginParticles3DCurveInsertColorDrag inserts a stop into a color curve and starts dragging it under a single undo snapshot.
func (e *Editor) beginParticles3DCurveInsertColorDrag(kind Particles3DCurveKind, t float32, col core.Color) error {
	if e == nil || e.particles3D == nil {
		return ErrNoParticles3D
	}
	if e.playing {
		return ErrPlaying
	}
	if !isFiniteFloat32(t) {
		return errors.New("editor: 3D color stop time must be finite")
	}
	e.CancelParticles3DInteractions()
	beforeRoot := cloneEmitter3DConfig(e.particles3D.cfg)
	target := resolveParticles3DTarget(&e.particles3D.cfg, e.particles3D.subPath)
	if target == nil {
		return fmt.Errorf("editor: invalid 3D sub-emitter path %v", e.particles3D.subPath)
	}
	ref, err := colorCurve3DRef(target, kind)
	if err != nil {
		return err
	}
	t = clamp01f32(t)
	idx := len(*ref)
	for i, s := range *ref {
		if t < s.T {
			idx = i
			break
		}
	}
	*ref = slices.Insert(*ref, idx, particles.ColorStop{T: t, Color: col})
	e.particles3D.selectedStop = idx
	e.particles3D.dirtyValid = false
	e.particles3DConfigRev++
	e.particles3D.curveDrag = particles3DCurveDrag{
		active:     true,
		kind:       kind,
		index:      idx,
		beforeRoot: beforeRoot,
		changed:    true,
	}
	e.syncParticles3DPreviewConfig()
	e.notify()
	return nil
}

// UpdateParticles3DCurveDrag updates the dragged curve or color stop live without recording history until EndParticles3DCurveDrag.
func (e *Editor) UpdateParticles3DCurveDrag(t, val float32) error {
	if e == nil || e.particles3D == nil || !e.particles3D.curveDrag.active {
		return nil
	}
	if !isFiniteFloat32(t) || !isFiniteFloat32(val) {
		return errors.New("editor: 3D curve stop coordinates must be finite")
	}
	d := &e.particles3D.curveDrag
	target := resolveParticles3DTarget(&e.particles3D.cfg, e.particles3D.subPath)
	if target == nil {
		return nil
	}
	t = clamp01f32(float32(math.Round(float64(t)*100) / 100))
	if isParticles3DColorCurve(d.kind) {
		ref, err := colorCurve3DRef(target, d.kind)
		if err != nil || d.index < 0 || d.index >= len(*ref) {
			return nil
		}
		cur := (*ref)[d.index]
		stops := slices.Delete(slices.Clone(*ref), d.index, d.index+1)
		cur.T = t
		idx := len(stops)
		for i, s := range stops {
			if t < s.T {
				idx = i
				break
			}
		}
		*ref = slices.Insert(stops, idx, cur)
		d.index = idx
		d.changed = true
		e.particles3D.selectedStop = idx
		e.particles3D.dirtyValid = false
		e.particles3DConfigRev++
		e.syncParticles3DPreviewConfig()
		e.notify()
		return nil
	}
	ref, err := floatCurve3DRef(target, d.kind)
	if err != nil || d.index < 0 || d.index >= len(*ref) {
		return nil
	}
	val = float32(math.Round(float64(val)*100) / 100)
	if d.kind == Particles3DCurveAlpha || d.kind == Particles3DCurveAlphaMax {
		val = clamp01f32(val)
	}
	cur := (*ref)[d.index]
	stops := slices.Delete(slices.Clone(*ref), d.index, d.index+1)
	cur.T = t
	cur.Value = val
	idx := len(stops)
	for i, s := range stops {
		if t < s.T {
			idx = i
			break
		}
	}
	*ref = slices.Insert(stops, idx, cur)
	d.index = idx
	d.changed = true
	e.particles3D.selectedStop = idx
	e.particles3D.dirtyValid = false
	e.particles3DConfigRev++
	e.syncParticles3DPreviewConfig()
	e.notify()
	return nil
}

// EndParticles3DCurveDrag commits an active curve or color stop drag as a single coalesced undoable command.
func (e *Editor) EndParticles3DCurveDrag() error {
	if e == nil || e.particles3D == nil || !e.particles3D.curveDrag.active {
		return nil
	}
	d := e.particles3D.curveDrag
	e.particles3D.curveDrag = particles3DCurveDrag{}
	if !d.changed {
		e.particles3D.cfg = d.beforeRoot
		e.particles3D.dirtyValid = false
		e.particles3DConfigRev++
		e.syncParticles3DPreviewConfig()
		e.notify()
		return nil
	}
	after := cloneEmitter3DConfig(e.particles3D.cfg)
	if reflect.DeepEqual(d.beforeRoot, after) {
		e.particles3D.cfg = d.beforeRoot
		e.particles3D.dirtyValid = false
		e.particles3DConfigRev++
		e.syncParticles3DPreviewConfig()
		e.notify()
		return nil
	}
	e.particles3D.cfg = d.beforeRoot
	e.History.Execute(&particles3DEditCmd{
		ed:     e,
		label:  "Drag 3D curve stop",
		before: d.beforeRoot,
		after:  cloneEmitter3DConfig(after),
	})
	return nil
}

// CancelParticles3DCurveDrag aborts an active curve or color stop drag and restores the pre-drag config without recording history.
func (e *Editor) CancelParticles3DCurveDrag() bool {
	if e == nil || e.particles3D == nil || !e.particles3D.curveDrag.active {
		return false
	}
	before := e.particles3D.curveDrag.beforeRoot
	e.particles3D.curveDrag = particles3DCurveDrag{}
	e.particles3D.cfg = before
	e.particles3D.dirtyValid = false
	e.clampParticles3DSelectedStop()
	e.particles3DConfigRev++
	e.syncParticles3DPreviewConfig()
	e.notify()
	return true
}

// ---- Preview Burst Timeline Editing ----

// Particles3DBursts returns a copy of the scheduled preview bursts for the 3D Particle VFX timeline.
func (e *Editor) Particles3DBursts() []particles.Burst {
	if e == nil || e.particles3D == nil || len(e.particles3D.bursts) == 0 {
		return nil
	}
	return slices.Clone(e.particles3D.bursts)
}

// Particles3DSelectedBurst returns the selected burst index in the preview burst timeline, or -1.
func (e *Editor) Particles3DSelectedBurst() int {
	if e == nil || e.particles3D == nil {
		return -1
	}
	return e.particles3D.selectedBurst
}

// SelectParticles3DBurst selects a burst index in the preview burst timeline (-1 clears selection).
func (e *Editor) SelectParticles3DBurst(index int) {
	if e == nil || e.particles3D == nil {
		return
	}
	if index < -1 || index >= len(e.particles3D.bursts) {
		index = -1
	}
	e.particles3D.selectedBurst = index
	e.particles3DConfigRev++
	e.notify()
}

type particles3DBurstCmd struct {
	ed     *Editor
	label  string
	before []particles.Burst
	after  []particles.Burst
}

func (c *particles3DBurstCmd) Label() string { return c.label }
func (c *particles3DBurstCmd) Do()           { c.apply(c.after) }
func (c *particles3DBurstCmd) Undo()         { c.apply(c.before) }

func (c *particles3DBurstCmd) apply(bursts []particles.Burst) {
	e := c.ed
	if e.particles3D == nil {
		return
	}
	e.particles3D.bursts = slices.Clone(bursts)
	e.particles3D.burstFired = make([]int, len(bursts))
	if e.particles3D.selectedBurst >= len(bursts) {
		e.particles3D.selectedBurst = len(bursts) - 1
	}
	e.particles3D.burstDrag = particles3DBurstDrag{}
	e.particles3DConfigRev++
	e.seekParticles3DInternal(e.particles3D.elapsed)
	e.Status = c.label
}

func (e *Editor) editParticles3DBursts(label string, mutate func(bs *[]particles.Burst) error) error {
	if e == nil || e.particles3D == nil {
		return ErrNoParticles3D
	}
	if e.playing {
		return ErrPlaying
	}
	e.CancelParticles3DInteractions()
	before := slices.Clone(e.particles3D.bursts)
	after := slices.Clone(e.particles3D.bursts)
	if err := mutate(&after); err != nil {
		return err
	}
	if reflect.DeepEqual(before, after) {
		return nil
	}
	e.History.Execute(&particles3DBurstCmd{
		ed:     e,
		label:  label,
		before: before,
		after:  slices.Clone(after),
	})
	return nil
}

// AddParticles3DBurst appends b to the 3D VFX preview burst timeline as an undoable command.
func (e *Editor) AddParticles3DBurst(b particles.Burst) error {
	if err := validateEditorParticleBurst(b); err != nil {
		return err
	}
	if b.Cycles == 0 {
		b.Cycles = 1
	}
	err := e.editParticles3DBursts("Add 3D preview burst", func(bs *[]particles.Burst) error {
		*bs = append(*bs, b)
		return nil
	})
	if err == nil && e.particles3D != nil {
		e.particles3D.selectedBurst = len(e.particles3D.bursts) - 1
		e.particles3DConfigRev++
		e.notify()
	}
	return err
}

// SetParticles3DBurst updates preview burst index as an undoable command.
func (e *Editor) SetParticles3DBurst(index int, b particles.Burst) error {
	if err := validateEditorParticleBurst(b); err != nil {
		return err
	}
	return e.editParticles3DBursts("Edit 3D preview burst", func(bs *[]particles.Burst) error {
		if index < 0 || index >= len(*bs) {
			return fmt.Errorf("editor: 3D burst index %d out of range", index)
		}
		(*bs)[index] = b
		return nil
	})
}

// RemoveParticles3DBurst removes preview burst index as an undoable command.
func (e *Editor) RemoveParticles3DBurst(index int) error {
	return e.editParticles3DBursts("Remove 3D preview burst", func(bs *[]particles.Burst) error {
		if index < 0 || index >= len(*bs) {
			return fmt.Errorf("editor: 3D burst index %d out of range", index)
		}
		*bs = slices.Delete(*bs, index, index+1)
		if len(*bs) == 0 {
			*bs = nil
		}
		return nil
	})
}

// BeginParticles3DBurstDrag begins dragging preview burst index along the burst timeline axis.
func (e *Editor) BeginParticles3DBurstDrag(index int) error {
	if e == nil || e.particles3D == nil {
		return ErrNoParticles3D
	}
	if e.playing {
		return ErrPlaying
	}
	if index < 0 || index >= len(e.particles3D.bursts) {
		return fmt.Errorf("editor: 3D burst index %d out of range", index)
	}
	e.CancelParticles3DInteractions()
	e.particles3D.selectedBurst = index
	e.particles3DConfigRev++
	e.particles3D.burstDrag = particles3DBurstDrag{
		active: true,
		index:  index,
		before: slices.Clone(e.particles3D.bursts),
	}
	e.notify()
	return nil
}

// UpdateParticles3DBurstDrag updates the dragged burst's start time in seconds live without recording history until EndParticles3DBurstDrag.
func (e *Editor) UpdateParticles3DBurstDrag(sec float64) error {
	if e == nil || e.particles3D == nil || !e.particles3D.burstDrag.active {
		return nil
	}
	if math.IsNaN(sec) || math.IsInf(sec, 0) {
		return errors.New("editor: burst time must be finite")
	}
	idx := e.particles3D.burstDrag.index
	if idx < 0 || idx >= len(e.particles3D.bursts) {
		return nil
	}
	maxSec := e.Particles3DDuration().Seconds()
	sec = math.Max(0, math.Min(maxSec, math.Round(sec*100)/100))
	t := durationOfSeconds(sec)
	if e.particles3D.bursts[idx].Time != t {
		e.particles3D.bursts[idx].Time = t
		e.particles3D.burstDrag.changed = true
		e.particles3DConfigRev++
		e.seekParticles3DInternal(e.particles3D.elapsed)
		e.notify()
	}
	return nil
}

// EndParticles3DBurstDrag commits an active burst timeline drag as a single coalesced undoable command.
func (e *Editor) EndParticles3DBurstDrag() error {
	if e == nil || e.particles3D == nil || !e.particles3D.burstDrag.active {
		return nil
	}
	d := e.particles3D.burstDrag
	e.particles3D.burstDrag = particles3DBurstDrag{}
	if !d.changed {
		e.particles3D.bursts = d.before
		e.particles3DConfigRev++
		e.seekParticles3DInternal(e.particles3D.elapsed)
		e.notify()
		return nil
	}
	after := slices.Clone(e.particles3D.bursts)
	if reflect.DeepEqual(d.before, after) {
		e.particles3D.bursts = d.before
		e.particles3DConfigRev++
		e.seekParticles3DInternal(e.particles3D.elapsed)
		e.notify()
		return nil
	}
	e.particles3D.bursts = d.before
	e.History.Execute(&particles3DBurstCmd{
		ed:     e,
		label:  "Move 3D preview burst",
		before: d.before,
		after:  after,
	})
	return nil
}

// CancelParticles3DBurstDrag aborts an active burst timeline drag and restores pre-drag bursts without recording history.
func (e *Editor) CancelParticles3DBurstDrag() bool {
	if e == nil || e.particles3D == nil || !e.particles3D.burstDrag.active {
		return false
	}
	before := e.particles3D.burstDrag.before
	e.particles3D.burstDrag = particles3DBurstDrag{}
	e.particles3D.bursts = before
	e.particles3DConfigRev++
	e.seekParticles3DInternal(e.particles3D.elapsed)
	e.notify()
	return true
}
