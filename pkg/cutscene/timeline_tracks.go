package cutscene

import (
	"cmp"
	"fmt"
	"io/fs"
	"maps"
	"math"
	"path"
	"slices"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo-game/internal/csscolor"
	"github.com/nsgo-dev/nsgo-game/pkg/animclip"
	"github.com/nsgo-dev/nsgo-game/pkg/gltf"
	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"github.com/nsgo-dev/nsgo-game/pkg/math2d"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/particles"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/resource"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
	"github.com/nsgo-dev/nsgo-game/pkg/sprite"
	"github.com/nsgo-dev/nsgo/core"
)

const (
	controlParticleStep           = time.Second / 60
	maxControlParticleSimSteps    = 3600 // cap deterministic Seek/Update replay at 60s of 60Hz ticks
	maxControlParticleSimDuration = maxControlParticleSimSteps * controlParticleStep
	maxTotalNestedCutscenes       = 256 // cap total nested cutscene instances across diamond DAGs
)

type nestingState struct {
	depth       int
	visited     map[string]bool
	chain       []string
	totalNested *int
}

type objectSnapshot struct {
	x, y, posZ         float32
	originX, originY   float32
	rotation           float32
	rotX, rotY, rotZ   float32
	scaleX             *float32
	scaleY             *float32
	scaleZ             *float32
	flipX, flipY       bool
	alpha              *float32
	effAlpha           float32
	tint               string
	spriteFrame        string
	hasSprite          bool
	components         map[string]map[string]any
	camera             *sceneformat.Camera3DDoc
	touchedByAnimation bool
	touchedByActivate  bool
	light              *sceneformat.LightDoc
	morphWeights       map[string]float32
}

type morphKey struct {
	objID  string
	target string
}

// morphStateKey names what a morphDrawableState weighs: a drawable, or with a level above 0 that coarser LOD level of it.
type morphStateKey struct {
	drawable *scenemodel.Drawable
	level    int
}

type morphDrawableState struct {
	morphStateKey
	init []float32
	// levels are the weights the drawable's coarser LOD levels have of their own at rest, by level, and follows reports that the level this state is for has none.
	levels     [][]float32
	follows    bool
	cur        []float32
	gltfSum    []float64
	gltfWeight float64
}

type morphTargetRef struct {
	state *morphDrawableState
	index int
}

type animClipRuntime struct {
	trackIdx int
	clipIdx  int
	target   string
	clip     Clip
	anim     *resource.Animation
}

type nestedCutsceneRuntime struct {
	trackIdx int
	clipIdx  int
	clip     Clip
	player   *TimelinePlayer
}

type particleControlRuntime struct {
	trackIdx           int
	clipIdx            int
	target             string
	clip               Clip
	emitter            *particles.Emitter
	baseX              float32
	baseY              float32
	baseRot            float32
	frameNames         []string
	flipbookFrameNames []string
	resolvedAtlas      *sprite.Atlas
	resolvedFrames     []sprite.Frame
	resolvedFlipbook   []sprite.Frame
	simTime            time.Duration
	lastTarget         time.Duration
	stepCount          uint64
	active             bool
}

type particle3DControlRuntime struct {
	trackIdx   int
	clipIdx    int
	target     string
	clip       Clip
	emitter    *particles.Emitter3D
	basePos    math3d.Vec3
	baseRot    math3d.Quat
	simTime    time.Duration
	lastTarget time.Duration
	stepCount  uint64
	active     bool
}

type customClipRuntime struct {
	trackIdx int
	clipIdx  int
	clip     Clip
	eval     TrackEvaluator
	active   bool
}

type pendingSignal struct {
	at       time.Duration
	order    int
	player   *TimelinePlayer
	trackIdx int
	markIdx  int
	marker   Marker
}

func cloneFloat32PtrCopy(p *float32) *float32 {
	if p == nil {
		return nil
	}
	v := *p
	return &v
}

func ptrFloat32(v float32) *float32 {
	return &v
}

func snapshotObjectDoc(o *sceneformat.ObjectDoc) *objectSnapshot {
	snap := &objectSnapshot{
		x:        o.X,
		y:        o.Y,
		posZ:     o.PosZ,
		originX:  o.OriginX,
		originY:  o.OriginY,
		rotation: o.Rotation,
		rotX:     o.RotX,
		rotY:     o.RotY,
		rotZ:     o.RotZ,
		scaleX:   cloneFloat32PtrCopy(o.ScaleX),
		scaleY:   cloneFloat32PtrCopy(o.ScaleY),
		scaleZ:   cloneFloat32PtrCopy(o.ScaleZ),
		flipX:    o.FlipX,
		flipY:    o.FlipY,
		alpha:    cloneFloat32PtrCopy(o.Alpha),
		effAlpha: o.EffectiveAlpha(),
		tint:     o.Tint,
	}
	if o.Camera != nil {
		snap.camera = o.Camera.Clone()
	}
	if o.Sprite != nil {
		snap.hasSprite = true
		snap.spriteFrame = o.Sprite.Frame
	}
	if o.Light != nil {
		snap.light = o.Light.Clone()
	}
	if o.MorphWeights != nil {
		snap.morphWeights = maps.Clone(o.MorphWeights)
	}
	return snap
}

func (p *TimelinePlayer) snapshotComponentField(id, comp, field string) {
	o := p.docObjects[id]
	snap := p.initObjects[id]
	if o == nil || snap == nil || o.Components == nil {
		return
	}
	raw, ok := o.Components[comp]
	if !ok {
		return
	}
	cm, ok := raw.(map[string]any)
	if !ok {
		return
	}
	val, exists := cm[field]
	if !exists {
		return
	}
	if snap.components == nil {
		snap.components = make(map[string]map[string]any)
	}
	if snap.components[comp] == nil {
		snap.components[comp] = make(map[string]any)
	}
	if _, saved := snap.components[comp][field]; !saved {
		snap.components[comp][field] = val
	}
}

func (p *TimelinePlayer) restoreObjectSnapshot(id string) {
	o := p.docObjects[id]
	snap := p.initObjects[id]
	if snap == nil {
		return
	}
	if snap.camera != nil {
		if o != nil && o.Camera != nil {
			*o.Camera = *snap.camera.Clone()
		}
		if c := p.cameras3D[id]; c != nil {
			c.Doc = *snap.camera.Clone()
		}
	}
	if o == nil {
		return
	}
	o.X = snap.x
	o.Y = snap.y
	o.PosZ = snap.posZ
	o.OriginX = snap.originX
	o.OriginY = snap.originY
	o.Rotation = snap.rotation
	o.RotX = snap.rotX
	o.RotY = snap.rotY
	o.RotZ = snap.rotZ
	o.ScaleX = cloneFloat32PtrCopy(snap.scaleX)
	o.ScaleY = cloneFloat32PtrCopy(snap.scaleY)
	o.ScaleZ = cloneFloat32PtrCopy(snap.scaleZ)
	o.FlipX = snap.flipX
	o.FlipY = snap.flipY
	o.Alpha = cloneFloat32PtrCopy(snap.alpha)
	o.Tint = snap.tint
	if snap.hasSprite && o.Sprite != nil {
		o.Sprite.Frame = snap.spriteFrame
	}
	if snap.light != nil && o.Light != nil {
		*o.Light = *snap.light.Clone()
		if light := p.lights3D[id]; light != nil {
			light.Doc = *o.Light.Clone()
		}
	}
	if snap.morphWeights != nil {
		o.MorphWeights = maps.Clone(snap.morphWeights)
	} else {
		o.MorphWeights = nil
	}
	for comp, fields := range snap.components {
		if cm, ok := o.Components[comp].(map[string]any); ok {
			for k, v := range fields {
				cm[k] = v
			}
		}
	}
	if bo := p.builtObjects[id]; bo != nil {
		bo.Sync()
	}
}

func validateRelativeAssetPath(relPath string) (string, error) {
	if strings.Contains(relPath, `\`) {
		return "", fmt.Errorf("invalid asset path %q: must use '/' separators", relPath)
	}
	if strings.HasPrefix(relPath, "/") || slices.Contains(strings.Split(relPath, "/"), "..") {
		return "", fmt.Errorf("invalid asset path %q: must be a relative path without '..' traversal", relPath)
	}
	cleaned := path.Clean(relPath)
	if !fs.ValidPath(cleaned) || cleaned == "." {
		return "", fmt.Errorf("invalid asset path %q: must be a valid relative path", relPath)
	}
	return cleaned, nil
}

func (p *TimelinePlayer) loadAnimationResource(relPath string) (*resource.Animation, error) {
	cleanPath, err := validateRelativeAssetPath(relPath)
	if err != nil {
		return nil, fmt.Errorf("load animation %q: %w", relPath, err)
	}
	if cached, ok := p.animCache[cleanPath]; ok {
		return cached, nil
	}
	var anim *resource.Animation
	if p.target.LoadAnimation != nil {
		anim, err = p.target.LoadAnimation(cleanPath)
	} else if p.target.FS != nil {
		data, rerr := fs.ReadFile(p.target.FS, cleanPath)
		if rerr != nil {
			return nil, fmt.Errorf("read animation %q: %w", relPath, rerr)
		}
		anim, err = resource.ParseAs[*resource.Animation](data)
	} else {
		return nil, fmt.Errorf("load animation %q: configure TimelineTarget.LoadAnimation or FS", relPath)
	}
	if err != nil {
		return nil, fmt.Errorf("load animation %q: %w", relPath, err)
	}
	if anim == nil {
		return nil, fmt.Errorf("load animation %q: loader returned nil animation", relPath)
	}
	if err := anim.Validate(); err != nil {
		return nil, fmt.Errorf("validate animation %q: %w", relPath, err)
	}
	p.animCache[cleanPath] = anim
	return anim, nil
}

func (p *TimelinePlayer) loadNestedCutscene(relPath string) (Cutscene, error) {
	cleanPath, err := validateRelativeAssetPath(relPath)
	if err != nil {
		return Cutscene{}, fmt.Errorf("load nested cutscene %q: %w", relPath, err)
	}
	if p.target.LoadCutscene != nil {
		c, err := p.target.LoadCutscene(cleanPath)
		if err != nil {
			return Cutscene{}, fmt.Errorf("load nested cutscene %q: %w", relPath, err)
		}
		return c, nil
	}
	if p.target.FS != nil {
		data, err := fs.ReadFile(p.target.FS, cleanPath)
		if err != nil {
			return Cutscene{}, fmt.Errorf("read nested cutscene %q: %w", relPath, err)
		}
		c, err := Parse(data)
		if err != nil {
			return Cutscene{}, fmt.Errorf("parse nested cutscene %q: %w", relPath, err)
		}
		return c, nil
	}
	return Cutscene{}, fmt.Errorf("load nested cutscene %q: configure TimelineTarget.LoadCutscene or FS", relPath)
}

func (p *TimelinePlayer) loadParticleConfig(relPath string) (particles.Config, error) {
	cleanPath, err := validateRelativeAssetPath(relPath)
	if err != nil {
		return particles.Config{}, fmt.Errorf("load particles %q: %w", relPath, err)
	}
	if p.target.LoadParticles != nil {
		cfg, err := p.target.LoadParticles(cleanPath)
		if err != nil {
			return particles.Config{}, fmt.Errorf("load particles %q: %w", relPath, err)
		}
		return cfg, nil
	}
	if p.target.FS != nil {
		data, err := fs.ReadFile(p.target.FS, cleanPath)
		if err != nil {
			return particles.Config{}, fmt.Errorf("read particles %q: %w", relPath, err)
		}
		cfg, err := particles.UnmarshalConfigYAML(data)
		if err != nil {
			return particles.Config{}, fmt.Errorf("parse particles %q: %w", relPath, err)
		}
		return cfg, nil
	}
	return particles.Config{}, fmt.Errorf("load particles %q: configure TimelineTarget.LoadParticles or FS", relPath)
}

func (p *TimelinePlayer) loadParticle3DConfig(relPath string) (particles.Emitter3DConfig, error) {
	cleanPath, err := validateRelativeAssetPath(relPath)
	if err != nil {
		return particles.Emitter3DConfig{}, fmt.Errorf("load 3D particles %q: %w", relPath, err)
	}
	if p.target.LoadParticles3D != nil {
		cfg, err := p.target.LoadParticles3D(cleanPath)
		if err != nil {
			return particles.Emitter3DConfig{}, fmt.Errorf("load 3D particles %q: %w", relPath, err)
		}
		return cfg, nil
	}
	if p.target.FS != nil {
		data, err := fs.ReadFile(p.target.FS, cleanPath)
		if err != nil {
			return particles.Emitter3DConfig{}, fmt.Errorf("read 3D particles %q: %w", relPath, err)
		}
		fsys := p.target.FS
		cfg, err := particles.UnmarshalConfig3DYAMLWith(data, particles.Config3DOptions{ResolveMeshSurface: func(meshPath string) (*particles.MeshSurface3D, error) {
			doc, err := gltf.LoadModelFS(fsys, meshPath)
			if err != nil {
				return nil, err
			}
			return particles.NewMeshSurface3D(doc.DrawableTriangles()), nil
		}})
		if err != nil {
			return particles.Emitter3DConfig{}, fmt.Errorf("parse 3D particles %q: %w", relPath, err)
		}
		readAsset := func(name string) ([]byte, error) { return fs.ReadFile(p.target.FS, name) }
		if err := particles.ResolvePointCaches3D(&cfg, readAsset); err != nil {
			return particles.Emitter3DConfig{}, fmt.Errorf("load 3D particles %q: %w", relPath, err)
		}
		if err := particles.LoadFieldFiles3D(p.target.FS, &cfg); err != nil {
			return particles.Emitter3DConfig{}, fmt.Errorf("load 3D particles %q: %w", relPath, err)
		}
		return cfg, nil
	}
	return particles.Emitter3DConfig{}, fmt.Errorf("load 3D particles %q: configure TimelineTarget.LoadParticles3D or FS", relPath)
}

func cleanNestedPath(p string) string {
	p = strings.TrimSpace(p)
	if p == "" {
		return ""
	}
	return path.Clean(strings.ReplaceAll(p, `\`, "/"))
}

func (p *TimelinePlayer) initExtendedTracks(hasScene bool, nesting *nestingState) error {
	p.animCache = make(map[string]*resource.Animation)
	p.activationActive = make(map[string]bool)
	p.activationTracks = make(map[string]*Track)
	p.markerFired = make([][]bool, len(p.c.Tracks))

	for ti := range p.c.Tracks {
		tr := &p.c.Tracks[ti]
		switch tr.Kind {
		case TrackSignal:
			p.markerFired[ti] = make([]bool, len(tr.Markers))

		case TrackActivation:
			if p.mode3D {
				p.trackObject3D(tr.Target)
			}
			if hasScene && p.docObjects[tr.Target] == nil {
				return timelineFieldError(loaderr.Path("tracks", ti, "target"), fmt.Sprintf("cutscene: track %d: scene has no activation target %q", ti, tr.Target))
			}
			p.activationTracks[tr.Target] = tr
			p.activationOrder = append(p.activationOrder, tr.Target)
			if snap := p.initObjects[tr.Target]; snap != nil {
				snap.touchedByActivate = true
			}
			p.activationActive[tr.Target] = p.initActivationActive(tr.Target)

		case TrackAnimation:
			if p.target.Scene3D == nil || p.target.Scene3D.Built == nil {
				for ci := range tr.Clips {
					if tr.Clips[ci].GLTFClip != "" {
						return timelineFieldError(loaderr.Path("tracks", ti, "clips", ci, "gltfClip"), fmt.Sprintf("cutscene: track %d clip %d: gltfClip %q requires Scene3DTarget.Built", ti, ci, tr.Clips[ci].GLTFClip))
					}
				}
			}
			if p.mode3D {
				p.trackObject3D(tr.Target)
			}
			if hasScene && p.docObjects[tr.Target] == nil {
				return timelineFieldError(loaderr.Path("tracks", ti, "target"), fmt.Sprintf("cutscene: track %d: scene has no animation target %q", ti, tr.Target))
			}
			var gltfClips []gltfClipRuntime
			for ci := range tr.Clips {
				cl := tr.Clips[ci]
				if cl.GLTFClip != "" {
					gc, err := p.initGLTFAnimClip(ti, ci, tr.Target, cl)
					if err != nil {
						return err
					}
					gltfClips = append(gltfClips, gc)
					continue
				}
				if snap := p.initObjects[tr.Target]; snap != nil {
					snap.touchedByAnimation = true
				}
				anim, err := p.loadAnimationResource(cl.Animation)
				if err != nil {
					return timelineFieldErrorWrap(loaderr.Path("tracks", ti, "clips", ci, "animation"), fmt.Sprintf("cutscene: track %d clip %d: %v", ti, ci, err), err)
				}
				if float64(time.Duration(cl.ClipOffset).Seconds()) > float64(anim.Length) {
					return timelineFieldError(loaderr.Path("tracks", ti, "clips", ci, "clipOffset"), fmt.Sprintf("cutscene: track %d clip %d: clipOffset %v exceeds animation length %gs", ti, ci, time.Duration(cl.ClipOffset), anim.Length))
				}
				for ai := range anim.Tracks {
					atr := &anim.Tracks[ai]
					if cl.Blend == BlendAdd && (len(atr.Frames) > 0 || len(atr.Colors) > 0 || atr.Property == "flipX" || atr.Property == "flipY") {
						return timelineFieldError(loaderr.Path("tracks", ti, "clips", ci, "blend"), fmt.Sprintf("cutscene: track %d clip %d: additive animation cannot key discrete property %q", ti, ci, atr.Property))
					}
					objID := atr.Target
					if objID == "" {
						objID = tr.Target
					}
					if p.mode3D {
						p.trackObject3D(objID)
					}
					if hasScene && p.docObjects[objID] == nil {
						return timelineFieldError(loaderr.Path("tracks", ti, "clips", ci, "animation"), fmt.Sprintf("cutscene: track %d clip %d: animation %q targets missing scene object %q", ti, ci, cl.Animation, objID))
					}
					if cl.Blend == BlendAdd {
						if comp, field, ok := strings.Cut(atr.Property, "."); ok {
							if obj := p.docObjects[objID]; obj != nil {
								if cm, ok := obj.Components[comp].(map[string]any); ok {
									if value, ok := cm[field]; ok {
										if _, ok := value.(bool); ok {
											return timelineFieldError(loaderr.Path("tracks", ti, "clips", ci, "blend"), fmt.Sprintf("cutscene: track %d clip %d: additive animation cannot key boolean component field %q", ti, ci, atr.Property))
										}
									}
								}
							}
						}
					}
					if snap := p.initObjects[objID]; snap != nil {
						snap.touchedByAnimation = true
					}
					if strings.HasPrefix(atr.Property, "light.") {
						if o := p.docObjects[objID]; hasScene && o != nil {
							if problem := lightTrackProblem(o, atr); problem != "" {
								return timelineFieldError(loaderr.Path("tracks", ti, "clips", ci, "animation"), fmt.Sprintf("cutscene: track %d clip %d: animation %q track %d (%s) on object %q: %s", ti, ci, cl.Animation, ai, atr.Property, objID, problem))
							}
						}
						continue
					}
					if hasScene && strings.HasPrefix(atr.Property, "camera.") {
						if err := p.validateCameraAnimation(objID, atr, ti, ci, ai, cl.Blend == BlendAdd); err != nil {
							return err
						}
						if objID == p.baseCam3DID && oCameraDoc(p, objID) != nil {
							p.baseCam3DAnimated = true
						}
					}
					if strings.HasPrefix(atr.Property, "material.") {
						problem := materialTrackProblem(atr, cl.Blend == BlendAdd)
						// A material key the player cannot apply would otherwise be accepted and dropped at eval: a 2D scene has no 3D material, and a built 3D object without drawable parts (a camera or light) has nothing to write.
						if problem == "" && hasScene && !p.mode3D {
							problem = "material properties drive a 3D material and cannot be keyed in a 2D scene"
						}
						if problem == "" && p.mode3D && p.target.Scene3D != nil && p.target.Scene3D.Built != nil && len(p.materials3D[objID]) == 0 {
							problem = "the object has no built mesh parts whose material the track could animate"
						}
						if problem != "" {
							return timelineFieldError(loaderr.Path("tracks", ti, "clips", ci, "animation"), fmt.Sprintf("cutscene: track %d clip %d: animation %q track %d (%s) on object %q: %s", ti, ci, cl.Animation, ai, atr.Property, objID, problem))
						}
						continue
					}
					if strings.HasPrefix(atr.Property, animclip.PropertyMorphPrefix) {
						if problem := p.bindMorphTrack(objID, atr, hasScene); problem != "" {
							return timelineFieldError(loaderr.Path("tracks", ti, "clips", ci, "animation"), fmt.Sprintf("cutscene: track %d clip %d: animation %q track %d (%s) on object %q: %s", ti, ci, cl.Animation, ai, atr.Property, objID, problem))
						}
						continue
					}
					if comp, field, isComp := strings.Cut(atr.Property, "."); isComp && atr.Property != "sprite.frame" {
						p.snapshotComponentField(objID, comp, field)
					}
				}
				p.animClips = append(p.animClips, animClipRuntime{
					trackIdx: ti,
					clipIdx:  ci,
					target:   tr.Target,
					clip:     cl,
					anim:     anim,
				})
			}
			if len(gltfClips) > 0 {
				p.gltfTracks = append(p.gltfTracks, gltfAnimTrackRuntime{
					trackIdx: ti,
					target:   tr.Target,
					clips:    gltfClips,
				})
			}

		case TrackControl:
			if tr.Target != "" && hasScene && !p.hasControlTarget(tr.Target) {
				return timelineFieldError(loaderr.Path("tracks", ti, "target"), fmt.Sprintf("cutscene: track %d: scene has no control target %q", ti, tr.Target))
			}
			for ci := range tr.Clips {
				cl := tr.Clips[ci]
				if cl.Cutscene != "" {
					norm, perr := validateRelativeAssetPath(cl.Cutscene)
					if perr != nil {
						return timelineFieldErrorWrap(loaderr.Path("tracks", ti, "clips", ci, "cutscene"), fmt.Sprintf("cutscene: track %d clip %d: %v", ti, ci, perr), perr)
					}
					if nesting.visited[norm] {
						chain := append(slices.Clone(nesting.chain), norm)
						return timelineFieldError(loaderr.Path("tracks", ti, "clips", ci, "cutscene"), fmt.Sprintf("cutscene: track %d clip %d: nested cutscene cycle detected (%s)", ti, ci, strings.Join(chain, " -> ")))
					}
					if nesting.depth+1 > MaxNestingDepth {
						return timelineFieldError(loaderr.Path("tracks", ti, "clips", ci, "cutscene"), fmt.Sprintf("cutscene: track %d clip %d: nested cutscene %q exceeds maximum depth %d", ti, ci, cl.Cutscene, MaxNestingDepth))
					}
					if nesting.totalNested != nil {
						*nesting.totalNested++
						if *nesting.totalNested > maxTotalNestedCutscenes {
							return timelineFieldError(loaderr.Path("tracks", ti, "clips", ci, "cutscene"), fmt.Sprintf("cutscene: track %d clip %d: nested cutscene %q exceeds maximum total nested instances (%d)", ti, ci, cl.Cutscene, maxTotalNestedCutscenes))
						}
					}
					nestedDoc, err := p.loadNestedCutscene(cl.Cutscene)
					if err != nil {
						return timelineFieldErrorWrap(loaderr.Path("tracks", ti, "clips", ci, "cutscene"), fmt.Sprintf("cutscene: track %d clip %d: %v", ti, ci, err), err)
					}
					if nestedDoc.EffectiveKind() != KindTimeline {
						return timelineFieldError(loaderr.Path("tracks", ti, "clips", ci, "cutscene"), fmt.Sprintf("cutscene: track %d clip %d: nested cutscene %q must be a timeline cutscene", ti, ci, cl.Cutscene))
					}
					childTarget := p.target
					childTarget.CutscenePath = norm
					childTarget.OnDone = nil
					childTarget.OnDialogue = nil
					childNesting := &nestingState{
						depth:       nesting.depth + 1,
						visited:     make(map[string]bool, len(nesting.visited)+1),
						chain:       append(slices.Clone(nesting.chain), norm),
						totalNested: nesting.totalNested,
					}
					for k, v := range nesting.visited {
						childNesting.visited[k] = v
					}
					childNesting.visited[norm] = true
					childPlayer, err := newTimelinePlayer(nestedDoc, childTarget, childNesting)
					if err != nil {
						return timelineFieldErrorWrap(loaderr.Path("tracks", ti, "clips", ci, "cutscene"), fmt.Sprintf("cutscene: track %d clip %d (%s): %v", ti, ci, cl.Cutscene, err), err)
					}
					p.nestedCutscenes = append(p.nestedCutscenes, nestedCutsceneRuntime{
						trackIdx: ti,
						clipIdx:  ci,
						clip:     cl,
						player:   childPlayer,
					})
					continue
				}
				if cl.Particles != "" {
					effTarget := cl.Target
					if effTarget == "" {
						effTarget = tr.Target
					}
					if effTarget != "" && hasScene && !p.hasControlTarget(effTarget) {
						return timelineFieldError(loaderr.Path("tracks", ti, "clips", ci, "target"), fmt.Sprintf("cutscene: track %d clip %d: scene has no particle target %q", ti, ci, effTarget))
					}
					cfg, err := p.loadParticleConfig(cl.Particles)
					if err != nil {
						return timelineFieldErrorWrap(loaderr.Path("tracks", ti, "clips", ci, "particles"), fmt.Sprintf("cutscene: track %d clip %d: %v", ti, ci, err), err)
					}
					if cfg.Seed == 0 {
						cfg.Seed = 1
					}
					var atlas *sprite.Atlas
					if effTarget != "" {
						if bo := p.builtObjects[effTarget]; bo != nil && bo.Atlas != nil {
							atlas = bo.Atlas
						}
					}
					em := &particles.Emitter{Atlas: atlas}
					em.ReloadConfig(cfg)
					p.controlParticles = append(p.controlParticles, &particleControlRuntime{
						trackIdx:           ti,
						clipIdx:            ci,
						target:             effTarget,
						clip:               cl,
						emitter:            em,
						baseX:              cfg.X,
						baseY:              cfg.Y,
						baseRot:            cfg.Rotation,
						frameNames:         slices.Clone(cfg.FrameNames),
						flipbookFrameNames: slices.Clone(cfg.Flipbook.FrameNames),
						resolvedAtlas:      em.Atlas,
						resolvedFrames:     slices.Clone(em.Frames),
						resolvedFlipbook:   slices.Clone(em.Flipbook.Frames),
					})
					continue
				}
				if cl.Particles3D != "" {
					if !p.mode3D {
						return timelineFieldError(loaderr.Path("tracks", ti, "clips", ci, "particles3d"), fmt.Sprintf("cutscene: track %d clip %d: particles3d clip is not valid in a 2D timeline", ti, ci))
					}
					effTarget := cl.Target
					if effTarget == "" {
						effTarget = tr.Target
					}
					if effTarget != "" && hasScene && !p.hasObject3D(effTarget) {
						return timelineFieldError(loaderr.Path("tracks", ti, "clips", ci, "target"), fmt.Sprintf("cutscene: track %d clip %d: 3D scene has no particle target %q", ti, ci, effTarget))
					}
					cfg, err := p.loadParticle3DConfig(cl.Particles3D)
					if err != nil {
						return timelineFieldErrorWrap(loaderr.Path("tracks", ti, "clips", ci, "particles3d"), fmt.Sprintf("cutscene: track %d clip %d: %v", ti, ci, err), err)
					}
					if cfg.Seed == 0 {
						cfg.Seed = 1
					}
					// Always simulate on CPU for deterministic Seek replay regardless of cfg.Simulation, so a "gpu" definition runs at its fallback cap.
					em := particles.NewEmitter3D(particles.CPUConfig3D(cfg))
					p.controlParticles3D = append(p.controlParticles3D, &particle3DControlRuntime{
						trackIdx: ti,
						clipIdx:  ci,
						target:   effTarget,
						clip:     cl,
						emitter:  em,
						basePos:  cfg.Position,
						baseRot:  cfg.Rotation,
					})
				}
			}

		default:
			if !IsBuiltinTrackKind(tr.Kind) {
				spec, ok := LookupTrackKind(tr.Kind)
				if !ok {
					return timelineFieldError(loaderr.Path("tracks", ti, "kind"), fmt.Sprintf("cutscene: track %d: track kind %q is not registered", ti, tr.Kind))
				}
				if tr.Target != "" && p.mode3D {
					p.trackObject3D(tr.Target)
				}
				if tr.Target != "" && hasScene && p.docObjects[tr.Target] == nil {
					return timelineFieldError(loaderr.Path("tracks", ti, "target"), fmt.Sprintf("cutscene: track %d (%s): scene has no target %q", ti, tr.Kind, tr.Target))
				}
				for ci := range tr.Clips {
					cl := tr.Clips[ci]
					ev, err := spec.New(TrackClipContext{
						Track:  *tr,
						Clip:   cloneClipForFactory(cl),
						Target: &p.target,
					})
					customPath := loaderr.Path("tracks", ti, "clips", ci, "custom")
					if err != nil {
						// Like checkCustomClip at load time, a *loaderr.Error from the factory names a field under custom.
						field := customPath
						if le, ok := loaderr.As(err); ok && le.Field != "" {
							field = loaderr.Join(customPath, le.Field)
						}
						return timelineFieldErrorWrap(field, fmt.Sprintf("cutscene: track %d clip %d (%s): %v", ti, ci, tr.Kind, err), err)
					}
					if ev == nil {
						return timelineFieldError(customPath, fmt.Sprintf("cutscene: track %d clip %d (%s): factory returned nil evaluator", ti, ci, tr.Kind))
					}
					p.customClips = append(p.customClips, &customClipRuntime{
						trackIdx: ti,
						clipIdx:  ci,
						clip:     cl,
						eval:     ev,
					})
				}
			}
		}
	}

	if err := p.initDriverTracks(hasScene); err != nil {
		return err
	}

	// Record deterministic restore order for objects touched by animation, activation or driver tracks.
	for id, snap := range p.initObjects {
		if snap.touchedByAnimation || snap.touchedByActivate {
			p.touchedOrder = append(p.touchedOrder, id)
		}
	}
	slices.Sort(p.touchedOrder)
	return nil
}

// initActivationActive reports whether activation target id is active before the timeline touches it: its scene3d.Node's visibility in 3D mode, otherwise whether its object's effective alpha is above zero.
func (p *TimelinePlayer) initActivationActive(id string) bool {
	if v, ok := p.initVisible3D[id]; ok {
		return v
	}
	if snap := p.initObjects[id]; snap != nil {
		return snap.effAlpha > 0
	}
	return true
}

// ObjectActive reports whether target is currently active on an activation track, and whether an activation track controls target.
func (p *TimelinePlayer) ObjectActive(target string) (active bool, ok bool) {
	if _, tracked := p.activationTracks[target]; !tracked {
		return false, false
	}
	return p.activationActive[target], true
}

func (p *TimelinePlayer) hasControlTarget(id string) bool {
	if p.mode3D {
		return p.hasObject3D(id)
	}
	return p.docObjects[id] != nil
}

// ActiveParticleEmitters returns the live particle emitters currently active on control tracks (including active nested cutscenes).
func (p *TimelinePlayer) ActiveParticleEmitters() []*particles.Emitter {
	var out []*particles.Emitter
	p.appendActiveParticleEmitters(&out)
	return out
}

func (p *TimelinePlayer) appendActiveParticleEmitters(out *[]*particles.Emitter) {
	for _, pc := range p.controlParticles {
		if pc.active && pc.emitter != nil {
			*out = append(*out, pc.emitter)
		}
	}
	for i := range p.nestedCutscenes {
		nc := &p.nestedCutscenes[i]
		start := time.Duration(nc.clip.Start)
		dur := time.Duration(nc.clip.Duration)
		end := start + dur
		if p.elapsed >= start && (p.elapsed < end || (p.elapsed == p.length && end == p.length)) {
			nc.player.appendActiveParticleEmitters(out)
		}
	}
}

// ActiveParticleEmitters3D returns the live 3D particle emitters currently active on control tracks (including active nested cutscenes).
func (p *TimelinePlayer) ActiveParticleEmitters3D() []*particles.Emitter3D {
	var out []*particles.Emitter3D
	p.appendActiveParticleEmitters3D(&out)
	return out
}

func (p *TimelinePlayer) appendActiveParticleEmitters3D(out *[]*particles.Emitter3D) {
	for _, pc := range p.controlParticles3D {
		if pc.active && pc.emitter != nil {
			*out = append(*out, pc.emitter)
		}
	}
	for i := range p.nestedCutscenes {
		nc := &p.nestedCutscenes[i]
		start := time.Duration(nc.clip.Start)
		dur := time.Duration(nc.clip.Duration)
		end := start + dur
		if p.elapsed >= start && (p.elapsed < end || (p.elapsed == p.length && end == p.length)) {
			nc.player.appendActiveParticleEmitters3D(out)
		}
	}
}

// DrawParticles draws every active control-track particle emitter (including emitters inside active nested cutscenes) into d.
func (p *TimelinePlayer) DrawParticles(d *core.Drawing) {
	if d == nil {
		return
	}
	for _, em := range p.ActiveParticleEmitters() {
		em.Draw(d)
	}
}

func clipBlendWeight(local, dur, easeIn, easeOut time.Duration, easing Easing) float64 {
	if dur <= 0 {
		return 1
	}
	w := 1.0
	if easeIn > 0 && local < easeIn {
		wIn := easing.At(float64(local) / float64(easeIn))
		if wIn < w {
			w = wIn
		}
	}
	if easeOut > 0 {
		rem := dur - local
		if rem < easeOut {
			wOut := easing.At(float64(rem) / float64(easeOut))
			if wOut < w {
				w = wOut
			}
		}
	}
	if w < 0 {
		return 0
	}
	if w > 1 {
		return 1
	}
	return w
}

func animationClipTime(anim *resource.Animation, clip Clip, local time.Duration) float32 {
	if anim == nil || anim.Length <= 0 {
		return 0
	}
	// A clip without retiming fields keeps the original float32 clip-local time so Animation.ClipTime wraps or clamps it exactly as before these fields existed.
	if clip.Speed == nil && clip.ClipOffset == 0 && !clip.Loop {
		return float32(local.Seconds())
	}
	speed := 1.0
	if clip.Speed != nil {
		speed = float64(*clip.Speed)
	}
	t := float64(time.Duration(clip.ClipOffset).Seconds()) + local.Seconds()*speed
	length := float64(anim.Length)
	if clip.Loop || anim.Loop {
		t = math.Mod(t, length)
		if t < 0 {
			t += length
		}
	} else {
		if t < 0 {
			t = 0
		}
		if t > length {
			t = length
		}
	}
	return float32(t)
}

func (p *TimelinePlayer) evalAnimations(at time.Duration) map[string]bool {
	if len(p.animClips) == 0 && len(p.gltfTracks) == 0 {
		return nil
	}
	alphaWritten := make(map[string]bool)
	dirty := make(map[string]bool)
	lightsWritten := make(map[string]bool)
	// In 3D mode the transform properties written to an object are also copied onto its scene3d.Node after every clip has blended, and material/alpha tracks blend into each part's Material and each of its LOD levels' own Material.
	var (
		nodeChannels map[string]uint8
		matAnims     map[string][]partMatAnim
	)
	if p.mode3D {
		nodeChannels = make(map[string]uint8)
		matAnims = make(map[string][]partMatAnim)
	}
	for i := range p.animClips {
		ac := &p.animClips[i]
		start := time.Duration(ac.clip.Start)
		dur := time.Duration(ac.clip.Duration)
		end := start + dur
		if at < start {
			continue
		}
		var (
			local  time.Duration
			weight float64
		)
		active := at >= start && (at < end || (at == p.length && end == p.length))
		if active {
			local = at - start
			weight = clipBlendWeight(local, dur, time.Duration(ac.clip.EaseIn), time.Duration(ac.clip.EaseOut), ac.clip.Easing)
		} else if ac.clip.effectiveHold(false) && ac.clip.EaseOut == 0 {
			local = dur
			weight = 1
		} else {
			continue
		}
		if weight <= 0 {
			continue
		}
		tSec := animationClipTime(ac.anim, ac.clip, local)
		ac.anim.Sample(tSec, func(target, property string, value float32) {
			id := target
			if id == "" {
				id = ac.target
			}
			if matAnims != nil && (property == "alpha" || strings.HasPrefix(property, "material.")) {
				p.applyAnimMaterialNumeric(matAnims, id, property, float64(value), weight, ac.clip.Blend == BlendAdd)
				if strings.HasPrefix(property, "material.") {
					return
				}
			}
			if p.applyAnimNumeric(id, property, float64(value), weight, ac.clip.Blend == BlendAdd) {
				dirty[id] = true
				if strings.HasPrefix(property, "light.") {
					lightsWritten[id] = true
				}
				if nodeChannels != nil {
					nodeChannels[id] |= animNodeChannel(property)
				}
				if property == "alpha" {
					alphaWritten[id] = true
				}
			}
		})
		ac.anim.SampleColors(tSec, func(target, property string, color core.Color) {
			id := target
			if id == "" {
				id = ac.target
			}
			if matAnims != nil && strings.HasPrefix(property, "material.") {
				p.applyAnimMaterialColor(matAnims, id, property, color, weight)
				return
			}
			if p.applyAnimColor(id, property, color, weight) {
				dirty[id] = true
				if property == "light.color" {
					lightsWritten[id] = true
				}
			}
		})
		if weight >= 0.5 {
			ac.anim.SampleFrames(tSec, func(target, property, frame string) {
				id := target
				if id == "" {
					id = ac.target
				}
				if p.applyAnimFrame(id, property, frame) {
					dirty[id] = true
				}
			})
		}
	}
	// Light values blend unclamped so the result does not depend on track order; once every clip has blended, the cones are made valid and the built light gets a copy.
	for id := range lightsWritten {
		o := p.docObjects[id]
		clampSpotCones(o.Light)
		if light := p.lights3D[id]; light != nil {
			light.Doc = *o.Light.Clone()
		}
	}
	for id := range dirty {
		if o := p.docObjects[id]; o != nil && !p.mode3D {
			p.curActors[id] = vec2{x: o.X, y: o.Y}
		}
		if bo := p.builtObjects[id]; bo != nil {
			bo.Sync()
		}
	}
	for id, channels := range nodeChannels {
		p.writeAnimNode3D(id, channels)
	}
	p.flushMatAnims(matAnims)
	p.evalGLTFAnimations(at)
	for _, ms := range p.morphOrder {
		if ms.gltfWeight > 0 {
			for i, sum := range ms.gltfSum {
				ms.cur[i] = float32((sum + max(0, 1-ms.gltfWeight)*float64(ms.cur[i])) / max(1, ms.gltfWeight))
			}
		}
	}
	p.applyMorphStates()
	return alphaWritten
}

func blendFloat32(base float32, target float64, weight float64) float32 {
	if weight >= 1 {
		return float32(target)
	}
	return float32(float64(base) + (target-float64(base))*weight)
}

func (p *TimelinePlayer) applyAnimNumeric(id, property string, val, weight float64, additive bool) bool {
	o := p.docObjects[id]
	if strings.HasPrefix(property, "camera.") && oCameraDoc(p, id) != nil {
		return p.applyCameraAnimNumeric(id, property, val, weight, additive)
	}
	if targetName, isMorph := strings.CutPrefix(property, animclip.PropertyMorphPrefix); isMorph {
		refs := p.morphBindings[morphKey{objID: id, target: targetName}]
		for _, ref := range refs {
			if additive {
				ref.state.cur[ref.index] += float32(val * weight)
			} else {
				ref.state.cur[ref.index] = blendFloat32(ref.state.cur[ref.index], val, weight)
			}
		}
		if o != nil {
			var next float32
			if len(refs) > 0 {
				next = refs[0].state.cur[refs[0].index]
			} else if additive {
				next = o.MorphWeights[targetName] + float32(val*weight)
			} else {
				next = blendFloat32(o.MorphWeights[targetName], val, weight)
			}
			if o.MorphWeights == nil {
				o.MorphWeights = make(map[string]float32)
			}
			o.MorphWeights[targetName] = next
		}
		return len(refs) > 0 || o != nil
	}
	if o == nil {
		return false
	}
	apply := func(base float32) float32 {
		if additive {
			return base + float32(val*weight)
		}
		return blendFloat32(base, val, weight)
	}
	applyScale := func(base float32) float32 {
		if additive {
			return base * float32(1+weight*(val-1))
		}
		return blendFloat32(base, val, weight)
	}
	switch property {
	case "light.intensity":
		if o.Light == nil {
			return false
		}
		v := max(apply(o.Light.EffectiveIntensity()), 0)
		o.Light.Intensity = &v
	case "light.range":
		if o.Light == nil || o.Light.Kind == sceneformat.LightDirectional {
			return false
		}
		o.Light.Range = max(apply(o.Light.Range), 0)
	case "light.innerCone":
		if o.Light == nil || o.Light.Kind != sceneformat.LightSpot {
			return false
		}
		o.Light.InnerCone = apply(o.Light.InnerCone)
	case "light.outerCone":
		if o.Light == nil || o.Light.Kind != sceneformat.LightSpot {
			return false
		}
		v := apply(o.Light.EffectiveOuterCone())
		o.Light.OuterCone = &v
	case "x":
		o.X = apply(o.X)
	case "y":
		o.Y = apply(o.Y)
	case "posZ":
		o.PosZ = apply(o.PosZ)
	case "originX":
		o.OriginX = apply(o.OriginX)
	case "originY":
		o.OriginY = apply(o.OriginY)
	case "rotation":
		o.Rotation = apply(o.Rotation)
	case "rotX":
		o.RotX = apply(o.RotX)
	case "rotY":
		o.RotY = apply(o.RotY)
	case "rotZ":
		o.RotZ = apply(o.RotZ)
	case "scaleX":
		v := applyScale(o.EffectiveScaleX())
		o.ScaleX = &v
	case "scaleY":
		v := applyScale(o.EffectiveScaleY())
		o.ScaleY = &v
	case "scaleZ":
		v := applyScale(o.EffectiveScaleZ())
		o.ScaleZ = &v
	case "alpha":
		v := apply(o.EffectiveAlpha())
		if v < 0 {
			v = 0
		}
		if v > 1 {
			v = 1
		}
		o.Alpha = &v
	case "flipX":
		if additive {
			return false
		}
		if weight >= 0.5 {
			o.FlipX = val >= 0.5
		}
	case "flipY":
		if additive {
			return false
		}
		if weight >= 0.5 {
			o.FlipY = val >= 0.5
		}
	default:
		comp, field, isComp := strings.Cut(property, ".")
		if !isComp || o.Components == nil {
			return false
		}
		cm, ok := o.Components[comp].(map[string]any)
		if !ok {
			return false
		}
		cur, exists := cm[field]
		if !exists {
			return false
		}
		next := func(c float64) float64 {
			if additive {
				return c + val*weight
			}
			return c + (val-c)*weight
		}
		nextUnsigned := func(c float64) float64 {
			return max(0, math.Round(next(c)))
		}
		switch c := cur.(type) {
		case float64:
			cm[field] = next(c)
		case float32:
			cm[field] = float32(next(float64(c)))
		case int:
			cm[field] = int(math.Round(next(float64(c))))
		case int8:
			cm[field] = int8(math.Round(next(float64(c))))
		case int16:
			cm[field] = int16(math.Round(next(float64(c))))
		case int32:
			cm[field] = int32(math.Round(next(float64(c))))
		case int64:
			cm[field] = int64(math.Round(next(float64(c))))
		case uint:
			cm[field] = uint(nextUnsigned(float64(c)))
		case uint8:
			cm[field] = uint8(nextUnsigned(float64(c)))
		case uint16:
			cm[field] = uint16(nextUnsigned(float64(c)))
		case uint32:
			cm[field] = uint32(nextUnsigned(float64(c)))
		case uint64:
			cm[field] = uint64(nextUnsigned(float64(c)))
		case bool:
			if additive {
				return false
			}
			if weight >= 0.5 {
				cm[field] = val >= 0.5
			}
		default:
			return false
		}
		return true
	}
	return true
}

func (p *TimelinePlayer) applyAnimColor(id, property string, color core.Color, weight float64) bool {
	o := p.docObjects[id]
	if o == nil {
		return false
	}
	switch property {
	case "light.color":
		if o.Light == nil {
			return false
		}
		if weight < 1 {
			color = blendLinearColor(parseColorOrWhite(o.Light.EffectiveColor()), color, weight)
		}
		// The animated CSS color replaces a full-precision ColorLinear, which would otherwise take precedence and hide the track.
		o.Light.Color = animclip.FormatColor(color)
		o.Light.ColorLinear = nil
		return true
	case animclip.PropertyTint:
		if weight < 1 {
			color = blendLinearColor(parseColorOrWhite(o.Tint), color, weight)
		}
		o.Tint = animclip.FormatColor(color)
		return true
	default:
		comp, field, isComp := strings.Cut(property, ".")
		if !isComp || o.Components == nil {
			return false
		}
		cm, ok := o.Components[comp].(map[string]any)
		if !ok {
			return false
		}
		cur, exists := cm[field]
		if !exists {
			return false
		}
		curStr, ok := cur.(string)
		if !ok {
			return false
		}
		if weight < 1 {
			color = blendLinearColor(parseColorOrWhite(curStr), color, weight)
		}
		cm[field] = animclip.FormatColor(color)
		return true
	}
}

// parseColorOrWhite parses a CSS color string, falling back to opaque white when empty or unparseable.
func parseColorOrWhite(css string) core.Color {
	if css == "" {
		return core.RGBA(0xffffff, 1)
	}
	c, err := csscolor.Parse(css)
	if err != nil {
		return core.RGBA(0xffffff, 1)
	}
	return c
}

type partMatAnim struct {
	init             scenemodel.Material
	baseRGB          math3d.Vec3
	baseColorAlpha   float32
	opacity          float32
	alpha            float32
	metallic         float32
	roughness        float32
	emissiveRGB      math3d.Vec3
	emissiveStrength float32
	uvScale          [2]float32
	uvOffset         [2]float32
	uvRotation       float32
	baseColorSet     bool
	opacitySet       bool
	alphaSet         bool
	metallicSet      bool
	roughnessSet     bool
	emissiveSet      bool
	emissiveStrSet   bool
	uvTransformSet   bool
	uvRotationSet    bool
}

func (p *TimelinePlayer) ensureMatAnim(matAnims map[string][]partMatAnim, id string) []partMatAnim {
	if states, ok := matAnims[id]; ok {
		return states
	}
	snaps := p.snapshotMaterials3D(id)
	if len(snaps) == 0 {
		return nil
	}
	states := make([]partMatAnim, len(snaps))
	for i, init := range snaps {
		uvt := init.UVTransform.Normalized()
		states[i] = partMatAnim{
			init:             init,
			baseRGB:          init.BaseColor.XYZ(),
			baseColorAlpha:   1,
			opacity:          1,
			alpha:            1,
			metallic:         init.Metallic,
			roughness:        init.Roughness,
			emissiveRGB:      init.Emissive,
			emissiveStrength: 1,
			uvScale:          uvt.Scale,
			uvOffset:         uvt.Offset,
			uvRotation:       init.UVRotation,
		}
	}
	matAnims[id] = states
	return states
}

// applyAnimMaterialNumeric blends val into every part state of id by weight, or adds val*weight to it when additive.
func (p *TimelinePlayer) applyAnimMaterialNumeric(matAnims map[string][]partMatAnim, id, property string, val, weight float64, additive bool) {
	states := p.ensureMatAnim(matAnims, id)
	if len(states) == 0 {
		return
	}
	apply := func(base float32) float32 {
		if additive {
			return base + float32(val*weight)
		}
		return blendFloat32(base, val, weight)
	}
	switch property {
	case "alpha":
		for i := range states {
			states[i].alpha = apply(states[i].alpha)
			states[i].alphaSet = true
		}
	case animclip.PropertyMaterialOpacity:
		for i := range states {
			states[i].opacity = apply(states[i].opacity)
			states[i].opacitySet = true
		}
	case animclip.PropertyMaterialMetallic:
		for i := range states {
			states[i].metallic = apply(states[i].metallic)
			states[i].metallicSet = true
		}
	case animclip.PropertyMaterialRoughness:
		for i := range states {
			states[i].roughness = apply(states[i].roughness)
			states[i].roughnessSet = true
		}
	case animclip.PropertyMaterialEmissiveStrength:
		for i := range states {
			states[i].emissiveStrength = apply(states[i].emissiveStrength)
			states[i].emissiveStrSet = true
		}
	case animclip.PropertyMaterialUVOffsetX:
		for i := range states {
			states[i].uvOffset[0] = apply(states[i].uvOffset[0])
			states[i].uvTransformSet = true
		}
	case animclip.PropertyMaterialUVOffsetY:
		for i := range states {
			states[i].uvOffset[1] = apply(states[i].uvOffset[1])
			states[i].uvTransformSet = true
		}
	case animclip.PropertyMaterialUVScaleX:
		for i := range states {
			states[i].uvScale[0] = apply(states[i].uvScale[0])
			states[i].uvTransformSet = true
		}
	case animclip.PropertyMaterialUVScaleY:
		for i := range states {
			states[i].uvScale[1] = apply(states[i].uvScale[1])
			states[i].uvTransformSet = true
		}
	case animclip.PropertyMaterialUVRotation:
		for i := range states {
			states[i].uvRotation = apply(states[i].uvRotation)
			states[i].uvRotationSet = true
		}
	}
}

func (p *TimelinePlayer) applyAnimMaterialColor(matAnims map[string][]partMatAnim, id, property string, color core.Color, weight float64) {
	states := p.ensureMatAnim(matAnims, id)
	if len(states) == 0 {
		return
	}
	rgb, a := colorToLinearRGBAlpha(color)
	switch property {
	case animclip.PropertyMaterialBaseColor:
		for i := range states {
			states[i].baseRGB = blendVec3(states[i].baseRGB, rgb, weight)
			states[i].baseColorAlpha = blendFloat32(states[i].baseColorAlpha, a, weight)
			states[i].baseColorSet = true
		}
	case animclip.PropertyMaterialEmissive:
		for i := range states {
			states[i].emissiveRGB = blendVec3(states[i].emissiveRGB, rgb, weight)
			states[i].emissiveSet = true
		}
	}
}

func (p *TimelinePlayer) flushMatAnims(matAnims map[string][]partMatAnim) {
	for id, states := range matAnims {
		mats := p.materials3D[id]
		for i := range min(len(mats), len(states)) {
			st := states[i]
			m := st.init
			if st.baseColorSet {
				m.BaseColor.X = clampUnit32(st.baseRGB.X)
				m.BaseColor.Y = clampUnit32(st.baseRGB.Y)
				m.BaseColor.Z = clampUnit32(st.baseRGB.Z)
			}
			if st.baseColorSet || st.opacitySet || st.alphaSet {
				w := clampUnit32(st.init.BaseColor.W * clampUnit32(st.baseColorAlpha) * clampUnit32(st.opacity) * clampUnit32(st.alpha))
				m.BaseColor.W = w
				if w < 1 {
					m.AlphaMode = render3d.AlphaBlend
				} else {
					m.AlphaMode = st.init.AlphaMode
				}
			}
			if st.metallicSet {
				m.Metallic = clampUnit32(st.metallic)
			}
			if st.roughnessSet {
				m.Roughness = clampUnit32(st.roughness)
			}
			if st.emissiveSet || st.emissiveStrSet {
				str := clampNonNeg32(st.emissiveStrength)
				m.Emissive = math3d.Vec3{
					X: clampNonNeg32(st.emissiveRGB.X) * str,
					Y: clampNonNeg32(st.emissiveRGB.Y) * str,
					Z: clampNonNeg32(st.emissiveRGB.Z) * str,
				}
			}
			if st.uvTransformSet {
				m.UVTransform = render3d.UVTransform{Scale: st.uvScale, Offset: st.uvOffset}
			}
			if st.uvRotationSet {
				m.UVRotation = st.uvRotation
			}
			*mats[i] = m
		}
	}
}

func colorToLinearRGBAlpha(c core.Color) (math3d.Vec3, float64) {
	r, g, b, a := c.Components()
	return math3d.Vec3{
		X: render3d.SRGBToLinearChannel(float32(r)),
		Y: render3d.SRGBToLinearChannel(float32(g)),
		Z: render3d.SRGBToLinearChannel(float32(b)),
	}, a
}

func blendVec3(base, target math3d.Vec3, weight float64) math3d.Vec3 {
	if weight >= 1 {
		return target
	}
	w := float32(weight)
	return math3d.Vec3{
		X: base.X + (target.X-base.X)*w,
		Y: base.Y + (target.Y-base.Y)*w,
		Z: base.Z + (target.Z-base.Z)*w,
	}
}

func clampUnit32(v float32) float32 {
	if math.IsNaN(float64(v)) || v <= 0 {
		return 0
	}
	if v >= 1 {
		return 1
	}
	return v
}

func clampNonNeg32(v float32) float32 {
	if math.IsNaN(float64(v)) || math.IsInf(float64(v), 0) || v <= 0 {
		return 0
	}
	return v
}

// materialTrackProblem says why the animation track tr cannot drive a 3D material property, or returns "" when it can. On an additive clip numeric keys are offsets, so they only need to be finite; the sum is clamped when the material is written.
func materialTrackProblem(tr *resource.Track, additive bool) string {
	prop, err := animclip.Lookup(nil, tr.Property)
	if err != nil || !prop.IsMaterial() {
		return "unknown material property (want material.baseColor, material.opacity, material.metallic, material.roughness, material.emissive, material.emissiveStrength, material.uvOffsetX, material.uvOffsetY, material.uvScaleX, material.uvScaleY or material.uvRotation)"
	}
	if prop.Kind == animclip.KindColor {
		if !tr.IsColorTrack() {
			return tr.Property + " needs a colors track"
		}
		for i, ck := range tr.Colors {
			if err := prop.CheckColor(ck.Color); err != nil {
				return fmt.Sprintf("color %d: %s", i, strings.TrimPrefix(err.Error(), "animclip: "))
			}
		}
		return ""
	}
	if len(tr.Keys) == 0 {
		return tr.Property + " needs a numeric keys track"
	}
	for i, k := range tr.Keys {
		if additive {
			if v := float64(k.Value); math.IsNaN(v) || math.IsInf(v, 0) {
				return fmt.Sprintf("key %d: offset must be finite", i)
			}
			continue
		}
		if err := prop.CheckValue(animclip.KeyValue(k.Value)); err != nil {
			return fmt.Sprintf("key %d: %s", i, strings.TrimPrefix(err.Error(), "animclip: "))
		}
	}
	return ""
}

// blendLinearColor mixes from toward to by weight in linear light, the space the renderer shades light colors in, so a partial blend between two colors does not dim through sRGB. Alpha mixes linearly.
func blendLinearColor(from, to core.Color, weight float64) core.Color {
	fr, fg, fb, fa := from.Components()
	tr, tg, tb, ta := to.Components()
	mix := func(a, b float64) uint32 {
		la := float64(render3d.SRGBToLinearChannel(float32(a)))
		lb := float64(render3d.SRGBToLinearChannel(float32(b)))
		srgb := render3d.LinearToSRGBChannel(float32(la + (lb-la)*weight))
		return uint32(math.Round(float64(srgb) * 255))
	}
	hex := mix(fr, tr)<<16 | mix(fg, tg)<<8 | mix(fb, tb)
	return core.RGBA(hex, float32(fa+(ta-fa)*weight))
}

// minOuterCone is the smallest outer cone half-angle, in degrees, an animated spot light keeps; LightDoc refuses 0.
const minOuterCone = 0.001

// clampSpotCones keeps an animated spot light's cones inside what LightDoc validation accepts: outerCone in (0, 90] and innerCone in [0, outerCone). The outer cone wins, so an inner cone keyed past it is pinned just below it.
func clampSpotCones(l *sceneformat.LightDoc) {
	if l.Kind != sceneformat.LightSpot {
		return
	}
	if l.OuterCone != nil {
		*l.OuterCone = min(max(*l.OuterCone, minOuterCone), 90)
	}
	outer := l.EffectiveOuterCone()
	l.InnerCone = max(l.InnerCone, 0)
	if l.InnerCone >= outer {
		l.InnerCone = math.Nextafter32(outer, 0)
	}
}

// lightTrackProblem says why the animation track tr cannot drive the light of scene object o, or returns "" when it can.
func lightTrackProblem(o *sceneformat.ObjectDoc, tr *resource.Track) string {
	switch tr.Property {
	case "light.color":
		if !tr.IsColorTrack() {
			return "light.color needs a colors track"
		}
	case "light.intensity", "light.range", "light.innerCone", "light.outerCone":
		if len(tr.Keys) == 0 {
			return tr.Property + " needs a numeric keys track"
		}
	default:
		return "unknown light property (want light.intensity, light.range, light.innerCone, light.outerCone or light.color)"
	}
	if o.Light == nil {
		return "the object has no light"
	}
	switch tr.Property {
	case "light.innerCone", "light.outerCone":
		if o.Light.Kind != sceneformat.LightSpot {
			return fmt.Sprintf("a %s light has no cone angles; only spot lights do", o.Light.Kind)
		}
	case "light.range":
		if o.Light.Kind == sceneformat.LightDirectional {
			return "a directional light has no range"
		}
	}
	return ""
}

// validateCameraAnimation checks a camera.* animation track against the object it keys. An object with a typed 3D camera accepts camera.fov, camera.orthoHeight, camera.near and camera.far within their projection's ranges; on an additive clip the keys are offsets, so they only need to be finite. An object with only a component map named camera keeps the generic component behavior.
func (p *TimelinePlayer) validateCameraAnimation(id string, tr *resource.Track, ti, ci, ai int, additive bool) error {
	propPath := loaderr.Path("tracks", ti, "clips", ci, "animation", "tracks", ai, "property")
	cam := oCameraDoc(p, id)
	if cam == nil {
		if o := p.docObjects[id]; o != nil {
			if _, ok := o.Components["camera"].(map[string]any); ok {
				return nil
			}
		}
		return timelineFieldError(propPath, fmt.Sprintf("cutscene: animation track property %q targets object %q, which has no 3D camera; fix: give %q a camera section or key a property it has", tr.Property, id, id))
	}
	field := strings.TrimPrefix(tr.Property, "camera.")
	if field != "fov" && field != "orthoHeight" && field != "near" && field != "far" {
		return timelineFieldError(propPath, fmt.Sprintf("cutscene: unsupported camera animation property %q; fix: use camera.fov, camera.orthoHeight, camera.near or camera.far", tr.Property))
	}
	ortho := cam.EffectiveProjection() == sceneformat.ProjectionOrthographic
	if field == "fov" && ortho {
		return timelineFieldError(propPath, fmt.Sprintf("cutscene: camera.fov keys orthographic camera %q; fix: key camera.orthoHeight or make the camera perspective", id))
	}
	if field == "orthoHeight" && !ortho {
		return timelineFieldError(propPath, fmt.Sprintf("cutscene: camera.orthoHeight keys perspective camera %q; fix: key camera.fov or make the camera orthographic", id))
	}
	for ki, key := range tr.Keys {
		valuePath := loaderr.Path("tracks", ti, "clips", ci, "animation", "tracks", ai, "keys", ki, "value")
		v := float64(key.Value)
		switch {
		case math.IsNaN(v) || math.IsInf(v, 0):
			return timelineFieldError(valuePath, fmt.Sprintf("cutscene: %s key value %v is not finite; fix: use a finite number", tr.Property, v))
		case additive:
		case field == "fov" && (v <= 0 || v >= 180):
			return timelineFieldError(valuePath, fmt.Sprintf("cutscene: camera.fov key value %v is outside (0, 180); fix: use a field of view in degrees between 0 and 180", v))
		case field == "orthoHeight" && v <= 0:
			return timelineFieldError(valuePath, fmt.Sprintf("cutscene: camera.orthoHeight key value %v is not positive; fix: use a height above 0", v))
		case field == "near" && !ortho && v <= 0:
			return timelineFieldError(valuePath, fmt.Sprintf("cutscene: camera.near key value %v is not positive on a perspective camera; fix: use a near plane above 0", v))
		}
	}
	return nil
}

func oCameraDoc(p *TimelinePlayer, id string) *sceneformat.Camera3DDoc {
	if o := p.docObjects[id]; o != nil && o.Camera != nil {
		return o.Camera
	}
	if c := p.cameras3D[id]; c != nil {
		return &c.Doc
	}
	return nil
}

func (p *TimelinePlayer) applyCameraAnimNumeric(id, property string, val, weight float64, additive bool) bool {
	cam := oCameraDoc(p, id)
	if cam == nil {
		return false
	}
	field := strings.TrimPrefix(property, "camera.")
	var cur float32
	switch field {
	case "fov":
		cur = cam.FOVYDegrees(p.aspect3D)
	case "orthoHeight":
		cur = cam.EffectiveOrthoHeight()
	case "near":
		cur = cam.EffectiveNear()
	case "far":
		cur = cam.EffectiveFar()
	default:
		return false
	}
	v := blendFloat32(cur, val, weight)
	if additive {
		v = cur + float32(val*weight)
	}
	switch field {
	case "fov":
		v = min(max(v, 0.001), 179.999)
		cam.FOV = &v
		cam.FocalLength = nil
		cam.SensorWidth = nil
		cam.SensorHeight = nil
		cam.SensorFit = ""
	case "orthoHeight":
		v = max(v, 0.001)
		cam.OrthoHeight = &v
	case "near":
		if cam.EffectiveProjection() == sceneformat.ProjectionPerspective {
			v = max(v, 0.001)
		}
		cam.Near = &v
		if cam.EffectiveFar() <= v {
			far := v + 0.001
			cam.Far = &far
		}
	case "far":
		near := cam.EffectiveNear()
		v = max(v, near+0.001)
		cam.Far = &v
	}
	if o := p.docObjects[id]; o != nil && o.Camera != nil {
		if c := p.cameras3D[id]; c != nil {
			c.Doc = *o.Camera.Clone()
		}
	}
	return true
}

func (p *TimelinePlayer) bindMorphDrawable(d *scenemodel.Drawable) *morphDrawableState {
	return p.bindMorphLevel(d, 0)
}

// bindMorphLevel returns the state of d's morph weights, or with a level above 0 of that coarser LOD level's own.
func (p *TimelinePlayer) bindMorphLevel(d *scenemodel.Drawable, level int) *morphDrawableState {
	if p.morphStates == nil {
		p.morphStates = make(map[morphStateKey]*morphDrawableState)
	}
	key := morphStateKey{drawable: d, level: level}
	ms := p.morphStates[key]
	if ms == nil {
		ms = &morphDrawableState{morphStateKey: key, init: d.MorphWeights()}
		if level > 0 {
			if own := d.LODMorphWeights(level); own != nil {
				ms.init = own
			} else {
				ms.follows = true
			}
		} else {
			for k := range d.LODNodes {
				ms.levels = append(ms.levels, d.LODMorphWeights(k))
			}
		}
		ms.cur = slices.Clone(ms.init)
		p.morphStates[key] = ms
		p.morphOrder = append(p.morphOrder, ms)
	}
	return ms
}

// applyMorphStates sets the current weights of every state, the drawables' before those of their LOD levels, which SetMorphWeights makes follow the drawable.
func (p *TimelinePlayer) applyMorphStates() {
	for _, ms := range p.morphOrder {
		if ms.level == 0 {
			_ = ms.drawable.SetMorphWeights(ms.cur)
		}
	}
	for _, ms := range p.morphOrder {
		if ms.level == 0 {
			continue
		}
		if ms.follows && ms.gltfWeight == 0 {
			_ = ms.drawable.SetLODMorphWeights(ms.level, nil)
		} else {
			_ = ms.drawable.SetLODMorphWeights(ms.level, ms.cur)
		}
	}
}

func (p *TimelinePlayer) resetMorphWorkingWeights() {
	for _, ms := range p.morphOrder {
		copy(ms.cur, ms.init)
		clear(ms.gltfSum)
		ms.gltfWeight = 0
	}
}

func (p *TimelinePlayer) restoreMorphDrawables() {
	p.resetMorphWorkingWeights()
	for _, ms := range p.morphOrder {
		if ms.level > 0 {
			continue
		}
		_ = ms.drawable.SetMorphWeights(ms.cur)
		for k, w := range ms.levels {
			if w != nil {
				_ = ms.drawable.SetLODMorphWeights(k, w)
			}
		}
	}
	for _, ms := range p.morphOrder {
		if ms.level == 0 {
			continue
		}
		w := ms.cur
		if ms.follows {
			w = nil
		}
		_ = ms.drawable.SetLODMorphWeights(ms.level, w)
	}
}

func (p *TimelinePlayer) morphDrawablesFor(id string) []*scenemodel.Drawable {
	if ds := p.drawables3D[id]; len(ds) > 0 {
		return ds
	}
	n := p.nodes3D[id]
	if n == nil {
		return nil
	}
	var out []*scenemodel.Drawable
	var walk func(cur *scene3d.Node)
	walk = func(cur *scene3d.Node) {
		if d, ok := scene3d.AttachmentAs[*scenemodel.Drawable](cur, scenemodel.AttachmentKey); ok && d != nil {
			out = append(out, d)
		}
		for _, ch := range cur.Children() {
			walk(ch)
		}
	}
	walk(n)
	return out
}

// bindMorphTrack validates a "morph.<target>" animation track against objID's model drawables and records the target bindings and initial weight snapshots. It returns "" on success or a user-facing problem description.
func (p *TimelinePlayer) bindMorphTrack(objID string, tr *resource.Track, hasScene bool) string {
	targetName, _ := strings.CutPrefix(tr.Property, animclip.PropertyMorphPrefix)
	if o := p.docObjects[objID]; o != nil && o.Components != nil {
		if _, hasComp := o.Components["morph"]; hasComp {
			return `collides with component "morph"; the "morph." prefix is reserved for 3D morph targets`
		}
	}
	if strings.TrimSpace(targetName) == "" {
		return `morph property must name a target after "morph."`
	}
	if len(tr.Keys) == 0 || len(tr.Colors) > 0 || len(tr.Frames) > 0 {
		return tr.Property + " needs a numeric keys track"
	}
	for ki, k := range tr.Keys {
		if math.IsNaN(float64(k.Value)) || math.IsInf(float64(k.Value), 0) {
			return fmt.Sprintf("key %d value %v must be finite", ki, k.Value)
		}
	}
	if !p.mode3D {
		return "morph targets require a 3D scene"
	}
	drawables := p.morphDrawablesFor(objID)
	hasBuilt := p.target.Scene3D != nil && (p.target.Scene3D.Built != nil || p.target.Scene3D.Node != nil)

	type matchedTarget struct {
		drawable *scenemodel.Drawable
		index    int
	}
	var matched []matchedTarget
	var avail []string
	availSeen := make(map[string]bool)
	for _, d := range drawables {
		names := d.MorphTargetNames()
		for _, name := range names {
			if !availSeen[name] {
				availSeen[name] = true
				avail = append(avail, name)
			}
		}
		if idx := d.MorphTargetIndex(targetName); idx >= 0 {
			matched = append(matched, matchedTarget{drawable: d, index: idx})
		}
	}
	if len(matched) == 0 {
		if hasBuilt || len(drawables) > 0 {
			if len(avail) == 0 {
				return "the object has no morph targets"
			}
			return fmt.Sprintf("model has no morph target %q (available: %s)", targetName, strings.Join(avail, ", "))
		}
		if hasScene {
			if o := p.docObjects[objID]; o == nil || o.Model == "" {
				return "the object has no model"
			}
		}
		return ""
	}
	if p.morphBindings == nil {
		p.morphBindings = make(map[morphKey][]morphTargetRef)
	}
	key := morphKey{objID: objID, target: targetName}
	existing := p.morphBindings[key]
	for _, m := range matched {
		ms := p.bindMorphDrawable(m.drawable)
		ref := morphTargetRef{state: ms, index: m.index}
		if !slices.Contains(existing, ref) {
			existing = append(existing, ref)
		}
	}
	p.morphBindings[key] = existing
	return ""
}
func (p *TimelinePlayer) applyAnimFrame(id, property, frame string) bool {
	if property != "sprite.frame" {
		return false
	}
	o := p.docObjects[id]
	if o == nil || o.Sprite == nil {
		return false
	}
	o.Sprite.Frame = frame
	return true
}

func (p *TimelinePlayer) evalActivations(at time.Duration, notify bool, alphaWritten map[string]bool) {
	gen := p.gen
	for _, id := range p.activationOrder {
		tr := p.activationTracks[id]
		active := false
		for ci := range tr.Clips {
			cl := &tr.Clips[ci]
			start := time.Duration(cl.Start)
			end := start + time.Duration(cl.Duration)
			if at < start {
				break
			}
			if at >= start && (at < end || (at == p.length && end == p.length)) {
				active = true
				break
			}
		}
		if o := p.docObjects[id]; o != nil {
			if !active {
				o.Alpha = ptrFloat32(0)
			} else if !alphaWritten[id] {
				if snap := p.initObjects[id]; snap != nil && snap.effAlpha > 0 {
					o.Alpha = cloneFloat32PtrCopy(snap.alpha)
				} else {
					o.Alpha = ptrFloat32(1)
				}
			}
			if bo := p.builtObjects[id]; bo != nil {
				bo.Sync()
			}
		}
		if n := p.nodes3D[id]; n != nil {
			n.Visible = active
		}
		if prev := p.activationActive[id]; prev != active {
			p.activationActive[id] = active
			if notify && p.target.OnActivation != nil {
				p.target.OnActivation(id, active)
				if p.gen != gen {
					return
				}
			}
		}
	}
}

func resolveParticleAtlasFrames(atlas *sprite.Atlas, names []string) []sprite.Frame {
	if atlas == nil || len(names) == 0 {
		return nil
	}
	frames := make([]sprite.Frame, 0, len(names))
	for _, name := range names {
		if f, ok := atlas.Frames[name]; ok {
			frames = append(frames, f)
		}
	}
	return frames
}

func sameSpriteFrame(a, b sprite.Frame) bool {
	return a.Name == b.Name &&
		a.X == b.X && a.Y == b.Y && a.W == b.W && a.H == b.H &&
		a.OffsetX == b.OffsetX && a.OffsetY == b.OffsetY &&
		a.Width == b.Width && a.Height == b.Height &&
		a.PivotX == b.PivotX && a.PivotY == b.PivotY &&
		a.FlipX == b.FlipX && a.FlipY == b.FlipY
}

func syncSubEmitterAtlas(parent *particles.Emitter, prevAtlas *sprite.Atlas) {
	for i, ch := range parent.Children() {
		if ch == nil || i >= len(parent.SubEmitters) || ch.Atlas != prevAtlas {
			continue
		}
		rule := parent.SubEmitters[i]
		ch.Atlas = parent.Atlas
		if ch.Atlas == nil {
			ch.Frames = nil
			ch.Flipbook.Frames = nil
		} else {
			if len(rule.Config.FrameNames) > 0 {
				ch.Frames = resolveParticleAtlasFrames(ch.Atlas, rule.Config.FrameNames)
			} else {
				ch.Frames = nil
			}
			if len(rule.Config.Flipbook.FrameNames) > 0 {
				ch.Flipbook.Frames = resolveParticleAtlasFrames(ch.Atlas, rule.Config.Flipbook.FrameNames)
			} else {
				ch.Flipbook.Frames = nil
			}
			if len(ch.Frames) == 0 && len(parent.Frames) > 0 {
				ch.Frames = append([]sprite.Frame(nil), parent.Frames...)
			}
		}
		syncSubEmitterAtlas(ch, prevAtlas)
	}
}

// syncAtlasFrames re-resolves frameNames and flipbook.frameNames when a host binds, clears, or swaps emitter.Atlas after construction (for example inside OnControlParticles), preserving any custom Frames the host assigned explicitly.
func (pc *particleControlRuntime) syncAtlasFrames() {
	em := pc.emitter
	if em == nil || em.Atlas == pc.resolvedAtlas {
		return
	}
	prevAtlas := pc.resolvedAtlas
	pc.resolvedAtlas = em.Atlas
	if len(pc.frameNames) > 0 && (len(em.Frames) == 0 || slices.EqualFunc(em.Frames, pc.resolvedFrames, sameSpriteFrame)) {
		resolved := resolveParticleAtlasFrames(em.Atlas, pc.frameNames)
		if len(resolved) > 0 {
			em.Frames = resolved
			pc.resolvedFrames = slices.Clone(resolved)
		} else {
			em.Frames = nil
			pc.resolvedFrames = nil
		}
	}
	if len(pc.flipbookFrameNames) > 0 && (len(em.Flipbook.Frames) == 0 || slices.EqualFunc(em.Flipbook.Frames, pc.resolvedFlipbook, sameSpriteFrame)) {
		resolved := resolveParticleAtlasFrames(em.Atlas, pc.flipbookFrameNames)
		if len(resolved) > 0 {
			em.Flipbook.Frames = resolved
			pc.resolvedFlipbook = slices.Clone(resolved)
		} else {
			em.Flipbook.Frames = nil
			pc.resolvedFlipbook = nil
		}
	}
	syncSubEmitterAtlas(em, prevAtlas)
}

func (p *TimelinePlayer) objectWorldTransform2D(id string) math2d.Affine {
	if bo := p.builtObjects[id]; bo != nil {
		return bo.World
	}
	return p.docWorldTransform2D(id)
}

func (p *TimelinePlayer) docWorldTransform2D(id string) math2d.Affine {
	o := p.docObjects[id]
	if o == nil {
		return math2d.Identity()
	}
	var stackBuf [8]*sceneformat.ObjectDoc
	chain := stackBuf[:0]
	for cur := o; cur != nil; {
		if slices.Contains(chain, cur) {
			break
		}
		chain = append(chain, cur)
		if cur.ID == "" {
			break
		}
		cur = p.docParents[cur.ID]
	}
	world := math2d.Identity()
	for i := len(chain) - 1; i >= 0; i-- {
		world = world.Mul(chain[i].LocalTransform())
	}
	return world
}

func affineRotation2D(m math2d.Affine) float32 {
	a, b, c, d := float64(m.A), float64(m.B), float64(m.C), float64(m.D)
	if !math.IsNaN(a) && !math.IsNaN(b) && math.Hypot(a, b) > 1e-12 {
		if r := math.Atan2(b, a); !math.IsNaN(r) {
			return float32(r)
		}
	}
	if !math.IsNaN(c) && !math.IsNaN(d) {
		if scaleY := math.Hypot(c, d); scaleY > 1e-12 {
			if r := math.Atan2(-c/scaleY, d/scaleY); !math.IsNaN(r) {
				return float32(r)
			}
		}
	}
	return 0
}

func (p *TimelinePlayer) placeParticle2D(pc *particleControlRuntime) {
	local := math2d.Vec2{X: pc.baseX + pc.clip.OffsetX, Y: pc.baseY + pc.clip.OffsetY}
	if pc.target == "" {
		pc.emitter.X = local.X
		pc.emitter.Y = local.Y
		pc.emitter.Rotation = pc.baseRot
		return
	}
	world := p.objectWorldTransform2D(pc.target)
	pos := world.TransformPoint(local)
	pc.emitter.X = pos.X
	pc.emitter.Y = pos.Y
	pc.emitter.Rotation = affineRotation2D(world) + pc.baseRot
}

func (p *TimelinePlayer) evalControlParticles(at time.Duration, notify bool) {
	gen := p.gen
	poseGen := p.poseGen
	for _, pc := range p.controlParticles {
		start := time.Duration(pc.clip.Start)
		dur := time.Duration(pc.clip.Duration)
		end := start + dur
		active := at >= start && (at < end || (at == p.length && end == p.length))
		if !active {
			if pc.active {
				pc.emitter.Reset()
				pc.simTime = 0
				pc.lastTarget = 0
				pc.active = false
				if notify && p.target.OnControlParticles != nil {
					p.target.OnControlParticles(pc.clip, pc.emitter, false)
					if p.gen != gen || p.poseGen != poseGen {
						return
					}
				}
			}
			continue
		}
		p.placeParticle2D(pc)

		rawTarget := at - start
		simTarget := min(rawTarget, maxControlParticleSimDuration)
		if !pc.active {
			pc.emitter.Reset()
			pc.simTime = 0
			pc.lastTarget = 0
			pc.active = true
			if notify && p.target.OnControlParticles != nil {
				p.target.OnControlParticles(pc.clip, pc.emitter, true)
				if p.gen != gen || p.poseGen != poseGen {
					return
				}
			}
			pc.syncAtlasFrames()
		} else {
			pc.syncAtlasFrames()
			if rawTarget < pc.lastTarget {
				pc.emitter.Reset()
				pc.simTime = 0
			}
		}
		pc.lastTarget = rawTarget
		for pc.simTime+controlParticleStep <= simTarget {
			pc.emitter.Update(controlParticleStep)
			pc.simTime += controlParticleStep
			pc.stepCount++
		}
	}
	for _, pc := range p.controlParticles3D {
		start := time.Duration(pc.clip.Start)
		dur := time.Duration(pc.clip.Duration)
		end := start + dur
		active := at >= start && (at < end || (at == p.length && end == p.length))
		if !active {
			if pc.active {
				pc.emitter.Reset()
				pc.simTime = 0
				pc.lastTarget = 0
				pc.active = false
				if notify && p.target.OnControlParticles3D != nil {
					p.target.OnControlParticles3D(pc.clip, pc.emitter, false)
					if p.gen != gen || p.poseGen != poseGen {
						return
					}
				}
			}
			continue
		}
		p.placeParticle3D(pc)

		rawTarget := at - start
		simTarget := min(rawTarget, maxControlParticleSimDuration)
		if !pc.active {
			pc.emitter.Reset()
			pc.simTime = 0
			pc.lastTarget = 0
			pc.active = true
			if notify && p.target.OnControlParticles3D != nil {
				p.target.OnControlParticles3D(pc.clip, pc.emitter, true)
				if p.gen != gen || p.poseGen != poseGen {
					return
				}
			}
		} else if rawTarget < pc.lastTarget {
			pc.emitter.Reset()
			pc.simTime = 0
		}
		pc.lastTarget = rawTarget
		for pc.simTime+controlParticleStep <= simTarget {
			pc.emitter.Step(controlParticleStep)
			pc.simTime += controlParticleStep
			pc.stepCount++
		}
	}
}

func (p *TimelinePlayer) placeParticle3D(pc *particle3DControlRuntime) {
	localPos := pc.basePos.Add(vec3Opt(pc.clip.Offset))
	rot := pc.baseRot
	if rot == (math3d.Quat{}) {
		rot = math3d.QuatIdentity()
	}
	if pc.target == "" {
		pc.emitter.Position = localPos
		pc.emitter.Rotation = rot
		return
	}
	world := p.objectWorldTransform3D(pc.target)
	pc.emitter.Position = world.TransformPoint(localPos)
	worldRot := world.Rot
	if worldRot == (math3d.Quat{}) {
		worldRot = math3d.QuatIdentity()
	}
	pc.emitter.Rotation = worldRot.Mul(rot).Norm()
}

func (p *TimelinePlayer) seekNestedCutscenes(at time.Duration) {
	gen := p.gen
	for i := range p.nestedCutscenes {
		nc := &p.nestedCutscenes[i]
		start := time.Duration(nc.clip.Start)
		dur := time.Duration(nc.clip.Duration)
		end := start + dur
		if at >= start && (at < end || (at == p.length && end == p.length)) {
			local := min(at-start, nc.player.length)
			nc.player.Seek(local)
			if p.gen != gen {
				return
			}
			continue
		}
		if at < start {
			// A seek before the control clip must remove any pose left by a
			// previous seek inside the clip. Reset restores the nested player's
			// initial snapshots, including 2D and 3D track state.
			nc.player.Reset()
			if p.gen != gen {
				return
			}
			continue
		}
		// Seeking after the clip still needs to evaluate the nested player's
		// final pose before stopping it. Otherwise the last in-window pose
		// remains visible until another operation resets the child.
		nc.player.Seek(min(dur, nc.player.length))
		if p.gen != gen {
			return
		}
		nc.player.stopAllMusic(0)
		nc.player.stopAllNestedMusic(0)
		nc.player.playing = false
	}
}

func (p *TimelinePlayer) stepNestedCutscenes(prev, cur time.Duration, firstStep bool) {
	gen := p.gen
	for i := range p.nestedCutscenes {
		nc := &p.nestedCutscenes[i]
		start := time.Duration(nc.clip.Start)
		dur := time.Duration(nc.clip.Duration)
		end := start + dur
		ch := nc.player

		if cur < start {
			if ch.playing {
				ch.stopAllMusic(0)
				ch.stopAllNestedMusic(0)
				ch.playing = false
			}
			continue
		}

		entering := (firstStep && prev == 0 && start == 0) || (prev < start && cur >= start)
		inSpan := prev < end
		if entering || inSpan {
			var localPrev time.Duration
			if entering {
				ch.playing = true
				ch.started = true
				ch.done = false
				ch.elapsed = 0
				ch.steppedOnce = false
				localPrev = 0
			} else {
				ch.playing = true
				localPrev = min(max(prev-start, 0), ch.length)
			}
			localCur := min(min(cur-start, dur), ch.length)
			if entering || localCur > localPrev {
				ch.stepRange(localPrev, localCur, entering)
				if p.gen != gen {
					return
				}
			}
		}

		if cur >= end && ch.playing {
			ch.stopAllMusic(0)
			ch.stopAllNestedMusic(0)
			ch.playing = false
		}
	}
}

func (p *TimelinePlayer) stepRange(prev, cur time.Duration, firstStep bool) {
	gen := p.gen
	p.elapsed = cur
	p.steppedOnce = true
	p.applyPose(cur, true, false)
	if p.gen != gen {
		return
	}
	p.stepNestedCutscenes(prev, cur, firstStep)
	if p.gen != gen {
		return
	}
	p.syncDialogue(cur, false)
	p.fireAudio(prev, cur, firstStep)
}

func (p *TimelinePlayer) evalCustomTracks(at time.Duration) {
	gen := p.gen
	for _, cc := range p.customClips {
		start := time.Duration(cc.clip.Start)
		dur := time.Duration(cc.clip.Duration)
		end := start + dur
		active := at >= start && (at < end || (at == p.length && end == p.length))
		if active {
			local := at - start
			weight := clipBlendWeight(local, dur, time.Duration(cc.clip.EaseIn), time.Duration(cc.clip.EaseOut), cc.clip.Easing)
			cc.active = true
			cc.eval.Evaluate(local, weight)
			if p.gen != gen {
				return
			}
			continue
		}
		if at >= end && cc.clip.effectiveHold(false) && cc.clip.EaseOut == 0 {
			cc.active = true
			cc.eval.Evaluate(dur, 1)
			if p.gen != gen {
				return
			}
			continue
		}
		if cc.active {
			cc.active = false
			if r, ok := cc.eval.(TrackResetter); ok {
				r.Reset()
				if p.gen != gen {
					return
				}
			}
		}
	}
}

func (p *TimelinePlayer) resetExtendedTracks() {
	for ti := range p.markerFired {
		clear(p.markerFired[ti])
	}
	for _, cc := range p.customClips {
		if cc.active {
			cc.active = false
			if r, ok := cc.eval.(TrackResetter); ok {
				r.Reset()
			}
		}
	}
	for _, pc := range p.controlParticles {
		wasActive := pc.active
		pc.emitter.Reset()
		pc.simTime = 0
		pc.lastTarget = 0
		pc.active = false
		if wasActive && p.target.OnControlParticles != nil {
			p.target.OnControlParticles(pc.clip, pc.emitter, false)
		}
	}
	for _, pc := range p.controlParticles3D {
		wasActive := pc.active
		pc.emitter.Reset()
		pc.simTime = 0
		pc.lastTarget = 0
		pc.active = false
		if wasActive && p.target.OnControlParticles3D != nil {
			p.target.OnControlParticles3D(pc.clip, pc.emitter, false)
		}
	}
	for i := range p.nestedCutscenes {
		p.nestedCutscenes[i].player.Reset()
	}
	p.resetDriverTracks()
	for _, id := range p.touchedOrder {
		p.restoreObjectSnapshot(id)
	}
	p.restoreGLTFNodes()
	for _, id := range p.activationOrder {
		initActive := p.initActivationActive(id)
		if n := p.nodes3D[id]; n != nil {
			n.Visible = initActive
		}
		if prev := p.activationActive[id]; prev != initActive {
			p.activationActive[id] = initActive
			if p.target.OnActivation != nil {
				p.target.OnActivation(id, initActive)
			}
		}
	}
}

func (p *TimelinePlayer) collectStepSignals(prev, cur time.Duration, firstStep bool, offset time.Duration, out *[]pendingSignal, nextOrder *int) {
	for ti := range p.c.Tracks {
		tr := &p.c.Tracks[ti]
		if tr.Kind != TrackSignal {
			continue
		}
		for mi := range tr.Markers {
			if p.markerFired[ti][mi] {
				continue
			}
			m := tr.Markers[mi]
			at := time.Duration(m.At)
			if (firstStep && prev == 0 && at == 0) || (at > prev && at <= cur) {
				*out = append(*out, pendingSignal{
					at:       offset + at,
					order:    *nextOrder,
					player:   p,
					trackIdx: ti,
					markIdx:  mi,
					marker:   m,
				})
				*nextOrder++
			}
		}
	}
	for i := range p.nestedCutscenes {
		nc := &p.nestedCutscenes[i]
		start := time.Duration(nc.clip.Start)
		dur := time.Duration(nc.clip.Duration)
		end := start + dur
		if cur < start {
			continue
		}
		entering := (firstStep && prev == 0 && start == 0) || (prev < start && cur >= start)
		inSpan := prev < end
		if !entering && !inSpan {
			continue
		}
		var localPrev time.Duration
		if !entering {
			localPrev = min(max(prev-start, 0), nc.player.length)
		}
		localCur := min(min(cur-start, dur), nc.player.length)
		if entering || localCur > localPrev {
			nc.player.collectStepSignals(localPrev, localCur, entering, offset+start, out, nextOrder)
		}
	}
}

func (p *TimelinePlayer) fireSignals(prev, cur time.Duration, firstStep bool) {
	gen := p.gen
	var due []pendingSignal
	order := 0
	p.collectStepSignals(prev, cur, firstStep, 0, &due, &order)
	if len(due) == 0 {
		return
	}
	slices.SortStableFunc(due, func(a, b pendingSignal) int {
		if c := cmp.Compare(a.at, b.at); c != 0 {
			return c
		}
		return cmp.Compare(a.order, b.order)
	})
	for _, s := range due {
		if p.gen != gen || p.done || !p.playing {
			return
		}
		if s.player.markerFired[s.trackIdx][s.markIdx] {
			continue
		}
		s.player.markerFired[s.trackIdx][s.markIdx] = true
		if p.target.OnSignal != nil {
			p.target.OnSignal(s.marker.Name, cloneAnyMap(s.marker.Args))
		}
	}
}

func (p *TimelinePlayer) collectSkipSignals(offset time.Duration, maxDur time.Duration, out *[]pendingSignal, nextOrder *int) {
	for ti := range p.c.Tracks {
		tr := &p.c.Tracks[ti]
		if tr.Kind != TrackSignal {
			continue
		}
		for mi := range tr.Markers {
			if p.markerFired[ti][mi] {
				continue
			}
			m := tr.Markers[mi]
			if m.OnSkip != SkipFire {
				continue
			}
			at := time.Duration(m.At)
			if maxDur >= 0 && at > maxDur {
				continue
			}
			*out = append(*out, pendingSignal{
				at:       offset + at,
				order:    *nextOrder,
				player:   p,
				trackIdx: ti,
				markIdx:  mi,
				marker:   m,
			})
			*nextOrder++
		}
	}
	for i := range p.nestedCutscenes {
		nc := &p.nestedCutscenes[i]
		start := time.Duration(nc.clip.Start)
		dur := time.Duration(nc.clip.Duration)
		if maxDur >= 0 && start > maxDur {
			continue
		}
		childMax := dur
		if maxDur >= 0 && start+childMax > maxDur {
			childMax = maxDur - start
		}
		nc.player.collectSkipSignals(offset+start, childMax, out, nextOrder)
	}
}

func (p *TimelinePlayer) fireSkipSignals() {
	gen := p.gen
	var due []pendingSignal
	order := 0
	p.collectSkipSignals(0, p.length, &due, &order)
	if len(due) == 0 {
		return
	}
	slices.SortStableFunc(due, func(a, b pendingSignal) int {
		if c := cmp.Compare(a.at, b.at); c != 0 {
			return c
		}
		return cmp.Compare(a.order, b.order)
	})
	for _, s := range due {
		if p.gen != gen {
			return
		}
		if s.player.markerFired[s.trackIdx][s.markIdx] {
			continue
		}
		s.player.markerFired[s.trackIdx][s.markIdx] = true
		if p.target.OnSignal != nil {
			p.target.OnSignal(s.marker.Name, cloneAnyMap(s.marker.Args))
		}
	}
}

func (p *TimelinePlayer) stopAllNestedMusic(fadeOut time.Duration) {
	for i := range p.nestedCutscenes {
		ch := p.nestedCutscenes[i].player
		ch.stopAllMusic(fadeOut)
		ch.stopAllNestedMusic(fadeOut)
		ch.playing = false
	}
}
