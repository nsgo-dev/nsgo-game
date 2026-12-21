package cutscene

import (
	"fmt"
	"io/fs"
	"math"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/camera"
	"github.com/nsgo-dev/nsgo-game/pkg/gltf"
	"github.com/nsgo-dev/nsgo-game/pkg/l10n"
	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/particles"
	"github.com/nsgo-dev/nsgo-game/pkg/resource"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
	"github.com/nsgo-dev/nsgo-game/pkg/sound"
	"github.com/nsgo-dev/nsgo/audio"
)

// DialogueLine is the dialogue cue active at the current timeline position.
type DialogueLine struct {
	// ID is the localization line ID (for example "intro.knight.01"), empty when no dialogue clip is active.
	ID string
	// Speaker is the clip's optional speaker name.
	Speaker string
	// Text is the localized text resolved from the l10n catalog, or ID when no catalog is configured.
	Text string
	// Active reports whether a dialogue clip is active.
	Active bool
}

// TimelineTarget connects a TimelinePlayer to a scene, localization catalog, audio callbacks and mixer.
type TimelineTarget struct {
	// Scene, when non-nil, is the built 2D scene whose objects and camera the player drives directly.
	// Actor clips update BuiltObject.Doc.X/Y and call BuiltObject.Sync; camera clips update Scene.Camera.
	Scene *sceneformat.BuiltScene
	// Scene3D, when non-nil, connects the player to a 3D scene (scenemodel.Built, scenemodel.Renderer, node lookup, anim3d state machines and gameplay camera for blendOut).
	Scene3D *Scene3DTarget
	// Doc, when non-nil and Scene/Scene3D are nil, is a SceneDoc whose objects and camera the player drives directly.
	Doc *sceneformat.SceneDoc
	// Catalog, when non-nil, resolves dialogue clip line IDs into localized text for ActiveDialogue and OnDialogue.
	Catalog *l10n.Catalog
	// Locale is the BCP-47 locale tag passed to Catalog.T; when empty, Catalog.FallbackLocale is used.
	Locale string
	// Mixer, when non-nil, plays music clips through sound.Mixer when OnMusic is nil.
	Mixer *sound.Mixer
	// AudioSource maps a clip's Source path to an audio.Source when playing through Mixer; when nil, audio.Source{URI: source} is used.
	AudioSource func(source string) audio.Source
	// FS, when non-nil, reads animation resources, nested cutscene files and particle definitions referenced by animation and control tracks when their dedicated loader callback is nil.
	FS fs.FS
	// CutscenePath optionally records this cutscene's project-relative path so self-referential nested cutscenes are detected as cycles immediately.
	CutscenePath string
	// LoadAnimation, when non-nil, loads a *resource.Animation for an "animation" track clip; when nil, FS is read and parsed with resource.ParseAs[*resource.Animation].
	LoadAnimation func(path string) (*resource.Animation, error)
	// LoadCutscene, when non-nil, loads a nested Cutscene for a "control" track cutscene clip; when nil, FS is read and parsed with Parse.
	LoadCutscene func(path string) (Cutscene, error)
	// LoadParticles, when non-nil, loads a particles.Config for a "control" track particle clip; when nil, FS is read and parsed with particles.UnmarshalConfigYAML.
	LoadParticles func(path string) (particles.Config, error)
	// LoadParticles3D, when non-nil, loads a particles.Emitter3DConfig for a "control" track particles3d clip; when nil, FS is read and parsed with particles.UnmarshalConfig3DYAMLWith, which loads the surface of a "mesh" emission shape from the model its meshPath names in FS, and the binary field files it names are read from FS with particles.LoadFieldFiles3D.
	LoadParticles3D func(path string) (particles.Emitter3DConfig, error)
	// OnActorState is called whenever an actor track's active state changes (and with "" when leaving a state clip).
	OnActorState func(actorID, state string)
	// OnDialogue is called whenever the active dialogue line changes.
	OnDialogue func(line DialogueLine)
	// OnSound is called once when Update crosses a sound clip's Start (never during Seek).
	OnSound func(clip Clip, group string, volume float32)
	// LipSync maps target object IDs (matching a sound track's or clip's Target, or "" for untargeted sound clips) to LipSyncBinders driven by active voice clips.
	// In 3D scenes, targeted objects with morph targets automatically receive a default scenemodel.LipSyncBinder (configured by LipSyncOptions) when omitted from LipSync.
	LipSync map[string]*scenemodel.LipSyncBinder
	// LipSyncOptions configures automatically created LipSyncBinders for targeted 3D sound clips.
	LipSyncOptions scenemodel.LipSyncOptions
	// VisemeTracks maps sound clip Source paths to precomputed deterministic sound.VisemeTracks used during both Update and Seek.
	VisemeTracks map[string]sound.VisemeTrack
	// LoadVisemes optionally loads or computes a sound.VisemeTrack for a targeted sound clip's Source path when VisemeTracks has no entry.
	LoadVisemes func(source string) (sound.VisemeTrack, error)
	// VoiceAnalyzer optionally provides live real-time viseme weights during Update when an active targeted sound clip has no precomputed VisemeTrack.
	VoiceAnalyzer *sound.Analyzer
	// OnVisemes is optionally called whenever an active sound clip evaluates viseme weights for target (and with silence when leaving a clip or resetting).
	OnVisemes func(target string, weights sound.VisemeWeights)
	// OnMusic is called once when Update crosses a music clip's Start (never during Seek).
	OnMusic func(clip Clip, group string, volume float32)
	// OnMusicStop is called when an active music clip ends or the cutscene ends, skips or stops.
	OnMusicStop func(clip Clip, fadeOut time.Duration)
	// OnSignal is called once when Update crosses a signal track marker (never during Seek), and in timeline order when Skip is called for unfired markers with onSkip: fire.
	OnSignal func(name string, args map[string]any)
	// OnActivation is called whenever an activation track's target visibility changes.
	OnActivation func(target string, active bool)
	// OnDriverError is called once per driver track, until Reset, when the track's expression fails to evaluate (such as a division by zero or sqrt of a negative number). The channel stays at its undriven value for that frame.
	OnDriverError func(track int, err error)
	// OnRagdollError is called once per ragdoll track, until Reset, when the track cannot build its ragdoll at a clip's start (such as a static collider whose physics material or mesh fails to resolve, or a bone that earlier tracks scale non-uniformly). The bones keep the pose earlier tracks give while that clip is active.
	OnRagdollError func(track int, err error)
	// OnControlParticles is called when a control track's particle emitter becomes active or inactive (allowing the game to bind an atlas/frames or observe lifecycle).
	OnControlParticles func(clip Clip, emitter *particles.Emitter, active bool)
	// OnControlParticles3D is called when a control track's 3D particle emitter becomes active or inactive.
	OnControlParticles3D func(clip Clip, emitter *particles.Emitter3D, active bool)
	// OnDone is called once when the cutscene finishes, is skipped or is stopped.
	OnDone func(Result)
	// Director, when non-nil, automatically receives a cutscene VirtualCamera while the timeline plays and disables it on finish, skip, stop, or reset so the Director blends back to gameplay.
	Director *camera.Director
	// CutscenePriority is the priority assigned to the timeline's VirtualCamera on Director (defaults to 1000 when 0).
	CutscenePriority int
}

type vec2 struct {
	x, y float32
}

type camPose struct {
	x, y, zoom float32
	hasZoom    bool
}

type activeMusic struct {
	clip  Clip
	end   time.Duration
	music *sound.Music
}

// TimelinePlayer runs a version 2 timeline cutscene deterministically on gameloop.Loop's fixed steps against a scene.
//
// Call Play to begin, Update(dt) on each fixed loop step, Seek(at) to scrub to any timestamp without firing audio or completion callbacks, and Skip or Stop to end early.
type TimelinePlayer struct {
	c      Cutscene
	target TimelineTarget
	length time.Duration

	// Scene objects indexed by ID for O(1) updates.
	builtObjects map[string]*sceneformat.BuiltObject
	docObjects   map[string]*sceneformat.ObjectDoc

	// Initial scene state captured at construction so Seek and Reset are exact and repeatable.
	initActors  map[string]vec2
	initObjects map[string]*objectSnapshot
	initCam     camPose
	hadCam      bool

	// Tracks grouped by kind for fast evaluation.
	actorTracks            map[string]*Track
	actorOrder             []string
	camTracks              []*Track
	activationTracks       map[string]*Track
	activationOrder        []string
	animCache              map[string]*resource.Animation
	animClips              []animClipRuntime
	gltfTracks             []gltfAnimTrackRuntime
	gltfRestByNode         map[*scene3d.Node]math3d.Transform
	gltfRestNodes          []gltfRestNode
	gltfPointerRestByModel map[*scenemodel.Model]*gltfModelPointerRest
	gltfPointerRest        []*gltfModelPointerRest
	// gltfSources caches the glTF documents gltfSource clips name, by path.
	gltfSources        map[string]*gltf.Document
	nestedCutscenes    []nestedCutsceneRuntime
	controlParticles   []*particleControlRuntime
	controlParticles3D []*particle3DControlRuntime
	customClips        []*customClipRuntime
	ikTracks           []ikTrackRuntime
	aimTracks          []aimTrackRuntime
	copyTracks         []copyTrackRuntime
	constraintOrder    []constraintTrackRef
	splineIKTracks     []splineIKTrackRuntime
	ragdollTracks      []ragdollTrackRuntime
	parentTracks       []parentTrackRuntime
	springTracks       []springTrackRuntime
	stretchTracks      []stretchTrackRuntime
	driverTracks       []driverTrackRuntime
	sim                *simRuntime
	touchedOrder       []string
	limitedOrder       []string

	// Live playback state.
	playing     bool
	started     bool
	done        bool
	steppedOnce bool
	elapsed     time.Duration
	skippable   bool
	gen         uint64

	curActors        map[string]vec2
	actorStates      map[string]string
	activationActive map[string]bool
	curCam           camPose
	hasCamPose       bool
	dialogue         DialogueLine

	// Audio and signal trigger tracking indexed by [trackIndex][itemIndex].
	fired          [][]bool
	markerFired    [][]bool
	playingMus     []*activeMusic
	lipSyncClips   []lipSyncClipRuntime
	lipSyncBinders map[string]*scenemodel.LipSyncBinder
	lipSyncOrder   []string
	lipSyncLast    map[string]sound.VisemeWeights
	lipSyncSnap    sound.AnalyzerSnapshot
	stepDT         time.Duration
	onStateHook    func()
	// poseGen increments on every applyPose, Reset and finish so a re-entrant callback (Skip/Stop/Seek/Reset) aborts the stale outer applyPose without overwriting the newer state.
	poseGen uint64

	// 3D mode state (populated when running against a 3D scene or 3D actions).
	mode3D             bool
	nodes3D            map[string]*scene3d.Node
	initNodes3D        map[string]math3d.Transform
	initVisible3D      map[string]bool
	initDoc3D          map[string]docPose3D
	initActors3D       map[string]actorPose3D
	curActors3D        map[string]actorPose3D
	initAnimStates     map[string]string
	paths3D            map[string]*path3DCurve
	cameras3D          map[string]*scenemodel.Camera
	lights3D           map[string]*scenemodel.Light
	materials3D        map[string][]*scenemodel.Material // each built part's Material and its coarser LOD levels' own (scenemodel.PartLOD.Material), which material tracks animate alike
	initMaterials3D    map[string][]scenemodel.Material
	materialTouchOrder []string
	drawables3D        map[string][]*scenemodel.Drawable
	morphStates        map[*scenemodel.Drawable]*morphDrawableState
	morphOrder         []*morphDrawableState
	morphBindings      map[morphKey][]morphTargetRef
	docParents         map[string]*sceneformat.ObjectDoc
	initCam3D          scene3d.Camera
	curCam3D           scene3d.Camera
	hadCam3D           bool
	hasCam3DPose       bool
	aspect3D           float32
	near3D             float32
	far3D              float32
	dirVCam            *camera.VirtualCamera

	// baseCam3DID is the scene camera object initCam3D was taken from, empty for GameplayCamera or no scene camera; baseCam3DAnimated reports that a camera.* animation curve keys its lens.
	baseCam3DID       string
	baseCam3DAnimated bool
}

// TimelineFieldError identifies the timeline field that caused a scene-target
// refusal while preserving the historical error text returned by the player.
// It also exposes the same field through errors.As as a *loaderr.Error.
type TimelineFieldError struct {
	Field   string
	Message string
	Err     error
}

// Error returns the historical timeline refusal message.
func (e *TimelineFieldError) Error() string { return e.Message }

// Unwrap returns the underlying load error, when one was recorded.
func (e *TimelineFieldError) Unwrap() error { return e.Err }

// As exposes the timeline field as a load error for errors.As callers.
func (e *TimelineFieldError) As(target any) bool {
	if p, ok := target.(**loaderr.Error); ok {
		*p = &loaderr.Error{Field: e.Field, Problem: e.Message}
		return true
	}
	return false
}

func timelineFieldError(field, message string) error {
	return &TimelineFieldError{Field: field, Message: message}
}

func timelineFieldErrorWrap(field, message string, err error) error {
	return &TimelineFieldError{Field: field, Message: message, Err: err}
}

// NewTimelinePlayer validates c as a timeline cutscene, resolves its scene objects against target.Scene, target.Scene3D or target.Doc (when provided), snapshots initial poses and returns a player positioned at time 0.
func NewTimelinePlayer(c Cutscene, target TimelineTarget) (*TimelinePlayer, error) {
	nesting := &nestingState{
		visited:     make(map[string]bool),
		totalNested: new(int),
	}
	if root := cleanNestedPath(target.CutscenePath); root != "" {
		nesting.visited[root] = true
		nesting.chain = []string{root}
	}
	return newTimelinePlayer(c, target, nesting)
}

func newTimelinePlayer(c Cutscene, target TimelineTarget, nesting *nestingState) (*TimelinePlayer, error) {
	if err := check(c); err != nil {
		return nil, err
	}
	if c.EffectiveKind() != KindTimeline {
		return nil, timelineFieldError("kind", "cutscene: video cutscene cannot be played with TimelinePlayer")
	}
	has2D, has3D := cutsceneHasDimensions(c)
	p := &TimelinePlayer{
		c:            c,
		target:       target,
		length:       time.Duration(c.Length),
		builtObjects: make(map[string]*sceneformat.BuiltObject),
		docObjects:   make(map[string]*sceneformat.ObjectDoc),
		initActors:   make(map[string]vec2),
		initObjects:  make(map[string]*objectSnapshot),
		actorTracks:  make(map[string]*Track),
		curActors:    make(map[string]vec2),
		actorStates:  make(map[string]string),
		skippable:    c.Skippable && c.SkipAfter <= 0,
		fired:        make([][]bool, len(c.Tracks)),
	}

	if err := p.init3D(has2D, has3D); err != nil {
		return nil, err
	}

	// Index 2D scene objects when running in 2D mode.
	hasScene2D := !p.mode3D && (target.Scene != nil || target.Doc != nil)
	if !p.mode3D {
		if target.Scene != nil {
			if p.docParents == nil {
				p.docParents = make(map[string]*sceneformat.ObjectDoc)
			}
			for id, bo := range target.Scene.Objects {
				if bo != nil && bo.Doc != nil {
					p.builtObjects[id] = bo
					p.docObjects[id] = bo.Doc
					if id != "" && bo.Parent != nil && bo.Parent.Doc != nil {
						p.docParents[id] = bo.Parent.Doc
					}
					initPos := clampVec2Limits(bo.Doc.Limits, vec2{x: bo.Doc.X, y: bo.Doc.Y})
					p.initActors[id] = initPos
					p.curActors[id] = initPos
					p.initObjects[id] = snapshotObjectDoc(bo.Doc)
				}
			}
			if target.Scene.Camera != nil {
				p.hadCam = true
				p.initCam = camPose{
					x:       target.Scene.Camera.X,
					y:       target.Scene.Camera.Y,
					zoom:    target.Scene.Camera.EffectiveZoom(),
					hasZoom: target.Scene.Camera.Zoom != nil,
				}
			} else {
				p.initCam = camPose{zoom: 1}
			}
		} else if target.Doc != nil {
			if p.docParents == nil {
				p.docParents = make(map[string]*sceneformat.ObjectDoc)
			}
			for li := range target.Doc.Layers {
				sceneformat.WalkObjects(target.Doc.Layers[li].Objects, func(o, parent *sceneformat.ObjectDoc) bool {
					p.docObjects[o.ID] = o
					if o.ID != "" && parent != nil {
						p.docParents[o.ID] = parent
					}
					initPos := clampVec2Limits(o.Limits, vec2{x: o.X, y: o.Y})
					p.initActors[o.ID] = initPos
					p.curActors[o.ID] = initPos
					p.initObjects[o.ID] = snapshotObjectDoc(o)
					return true
				})
			}
			if target.Doc.Camera != nil {
				p.hadCam = true
				p.initCam = camPose{
					x:       target.Doc.Camera.X,
					y:       target.Doc.Camera.Y,
					zoom:    target.Doc.Camera.EffectiveZoom(),
					hasZoom: target.Doc.Camera.Zoom != nil,
				}
			} else {
				p.initCam = camPose{zoom: 1}
			}
		} else {
			p.initCam = camPose{zoom: 1}
		}
		p.curCam = p.initCam
	}

	hasScene := hasScene2D || (p.mode3D && (target.Doc != nil || (target.Scene3D != nil && (target.Scene3D.Built != nil || target.Scene3D.Node != nil || target.Scene3D.Doc != nil))))

	// Validate 2D object targets against the scene and group tracks.
	for ti := range p.c.Tracks {
		tr := &p.c.Tracks[ti]
		p.fired[ti] = make([]bool, len(tr.Clips))
		switch tr.Kind {
		case TrackActor:
			if hasScene2D && p.docObjects[tr.Target] == nil {
				return nil, timelineFieldError(loaderr.Path("tracks", ti, "target"), fmt.Sprintf("cutscene: track %d: scene has no actor object %q", ti, tr.Target))
			}
			if _, dup := p.actorTracks[tr.Target]; dup {
				return nil, timelineFieldError(loaderr.Path("tracks", ti, "target"), fmt.Sprintf("cutscene: track %d: duplicate actor track for target %q", ti, tr.Target))
			}
			p.actorTracks[tr.Target] = tr
			p.actorOrder = append(p.actorOrder, tr.Target)
		case TrackCamera:
			if hasScene2D {
				for ci := range tr.Clips {
					cl := &tr.Clips[ci]
					if cl.Target != "" && p.docObjects[cl.Target] == nil {
						return nil, timelineFieldError(loaderr.Path("tracks", ti, "clips", ci, "target"), fmt.Sprintf("cutscene: track %d clip %d: scene has no camera target %q", ti, ci, cl.Target))
					}
				}
			}
			p.camTracks = append(p.camTracks, tr)
		}
	}
	if err := p.initExtendedTracks(hasScene, nesting); err != nil {
		return nil, err
	}
	if err := p.prepareParentTracks(); err != nil {
		return nil, err
	}
	if err := p.initLipSync(); err != nil {
		return nil, err
	}
	p.collectLimitedObjects()
	if target.Director != nil {
		pri := target.CutscenePriority
		if pri == 0 {
			pri = 1000
		}
		vc := p.VirtualCamera()
		vc.SetEnabled(false)
		target.Director.Add(vc, pri)
	}
	return p, nil
}

// VirtualCamera returns a camera.VirtualCamera that reflects this timeline player's current 2D or 3D camera pose.
// When TimelineTarget.Director is set, the VirtualCamera is registered automatically at CutscenePriority, enabled on Play, and disabled on Reset/Finish/Skip/Stop.
func (p *TimelinePlayer) VirtualCamera() *camera.VirtualCamera {
	if p == nil {
		return nil
	}
	if p.dirVCam != nil {
		return p.dirVCam
	}
	name := "cutscene"
	if p.c.Scene != "" {
		name = "cutscene:" + p.c.Scene
	}
	if p.mode3D {
		p.dirVCam = camera.NewFunc3D(name, func(time.Duration) scene3d.Camera {
			cam, ok := p.Camera3D()
			if ok {
				return cam
			}
			return p.initCam3D
		})
	} else {
		p.dirVCam = camera.NewFunc2D(name, func(time.Duration) camera.Pose2D {
			x, y, z, _ := p.CameraState()
			if z <= 0 {
				z = 1
			}
			return camera.Pose2D{X: x, Y: y, Zoom: z}
		})
	}
	return p.dirVCam
}

// Cutscene returns the cutscene definition p plays.
func (p *TimelinePlayer) Cutscene() Cutscene { return p.c }

// Length returns the cutscene's total duration.
func (p *TimelinePlayer) Length() time.Duration { return p.length }

// Time returns the current playback position in [0, Length].
func (p *TimelinePlayer) Time() time.Duration { return p.elapsed }

// Playing reports whether playback is active.
func (p *TimelinePlayer) Playing() bool { return p.playing }

// Done reports whether playback has ended (finished, skipped or stopped).
func (p *TimelinePlayer) Done() bool { return p.done }

// CanSkip reports whether the cutscene is currently playing and can be skipped now.
func (p *TimelinePlayer) CanSkip() bool { return p.playing && p.skippable }

// ActiveDialogue returns the dialogue line active at the current position.
func (p *TimelinePlayer) ActiveDialogue() DialogueLine { return p.dialogue }

// ActorState returns the active animation state of actorID, or "" when none is active.
func (p *TimelinePlayer) ActorState(actorID string) string { return p.actorStates[actorID] }

// ActorPosition returns the current (x, y) position of actorID and whether it is tracked.
func (p *TimelinePlayer) ActorPosition(actorID string) (x, y float32, ok bool) {
	v, ok := p.curActors[actorID]
	return v.x, v.y, ok
}

// CameraState returns the camera's current (x, y, zoom) and whether the timeline has set the camera.
func (p *TimelinePlayer) CameraState() (x, y, zoom float32, ok bool) {
	return p.curCam.x, p.curCam.y, p.curCam.zoom, p.hasCamPose || p.hadCam
}

// Play starts or resumes playback from the current position. A finished cutscene stays finished until Reset is called.
func (p *TimelinePlayer) Play() {
	if p.done || p.playing {
		return
	}
	p.playing = true
	p.started = true
	if p.dirVCam != nil && p.target.Director != nil {
		if p.c.BlendOut > 0 {
			p.target.Director.SetBlendOverride(p.dirVCam, nil, camera.BlendDef{Style: camera.BlendCut})
		}
		p.dirVCam.SetEnabled(true)
	}
	p.applyPose(p.elapsed, true, true)
	p.notifyHook()
}

// Pause pauses playback at the current position without ending the cutscene.
func (p *TimelinePlayer) Pause() {
	if !p.playing {
		return
	}
	p.playing = false
	p.notifyHook()
}

// Reset rewinds to time 0, restores initial actor, object and camera poses, stops active cutscene music and clears done state.
func (p *TimelinePlayer) Reset() {
	p.poseGen++
	p.gen++
	p.stopAllMusic(0)
	p.stopAllNestedMusic(0)
	p.playing = false
	p.started = false
	p.done = false
	p.steppedOnce = false
	p.elapsed = 0
	p.skippable = p.c.Skippable && p.c.SkipAfter <= 0
	if p.dirVCam != nil && p.target.Director != nil {
		p.dirVCam.SetEnabled(false)
	}
	for ti := range p.fired {
		clear(p.fired[ti])
	}
	p.resetExtendedTracks()
	p.resetLipSync()
	if p.mode3D {
		p.reset3D()
	} else {
		for _, id := range p.limitedOrder {
			p.restoreObjectSnapshot(id)
			if bo := p.builtObjects[id]; bo != nil {
				bo.Sync()
			}
		}
		for _, id := range p.actorOrder {
			initPos := p.initActors[id]
			p.curActors[id] = initPos
			p.writeActorPos(id, initPos)
			if p.actorStates[id] != "" {
				p.actorStates[id] = ""
				if p.target.OnActorState != nil {
					p.target.OnActorState(id, "")
				}
			}
		}
		p.curCam = p.initCam
		p.hasCamPose = false
		if p.hadCam {
			p.writeCamera(p.initCam)
		}
	}
	if p.dialogue.Active {
		p.dialogue = DialogueLine{}
		if p.target.OnDialogue != nil {
			p.target.OnDialogue(DialogueLine{})
		}
	}
	p.notifyHook()
}

// Update advances a playing timeline cutscene by dt on a fixed gameloop.Loop step.
func (p *TimelinePlayer) Update(dt time.Duration) {
	if !p.playing || p.done || dt <= 0 {
		return
	}
	prev := p.elapsed
	next := prev + dt
	if next < prev || next > p.length {
		next = p.length
	}
	firstStep := !p.steppedOnce
	p.steppedOnce = true
	p.elapsed = next
	if p.c.Skippable && p.elapsed >= time.Duration(p.c.SkipAfter) {
		p.skippable = true
	}

	gen := p.gen
	p.stepDT = dt
	p.applyPose(p.elapsed, true, false)
	p.stepDT = 0
	if p.gen != gen || p.done || !p.playing {
		return
	}
	p.stepNestedCutscenes(prev, p.elapsed, firstStep)
	if p.gen != gen || p.done || !p.playing {
		return
	}
	p.syncDialogue(p.elapsed, true)
	if p.gen != gen || p.done || !p.playing {
		return
	}
	p.fireAudio(prev, p.elapsed, firstStep)
	if p.gen != gen || p.done || !p.playing {
		return
	}
	p.fireSignals(prev, p.elapsed, firstStep)
	if p.gen != gen || p.done || !p.playing {
		return
	}
	p.notifyHook()

	if p.gen == gen && !p.done && p.playing && p.elapsed >= p.length {
		p.finish(Finished, true)
	}
}

// Seek jumps directly to timestamp at (clamped to [0, Length]) and applies all actor, animation, activation, control, camera, dialogue and custom track states deterministically without firing signals, sound, music or completion callbacks.
func (p *TimelinePlayer) Seek(at time.Duration) {
	if at < 0 {
		at = 0
	}
	if at > p.length {
		at = p.length
	}
	p.gen++
	p.elapsed = at
	p.skippable = p.c.Skippable && at >= time.Duration(p.c.SkipAfter)
	p.applyPose(at, true, true)
	p.notifyHook()
}

// Skip ends playback with Skipped if the cutscene is playing and CanSkip reports true, applying the timeline's final poses deterministically (including BlendOut) while reporting the timestamp at which the player skipped.
// Any unfired signal markers with onSkip: fire (including those in nested cutscenes) fire in timeline order before OnDone.
func (p *TimelinePlayer) Skip() bool {
	if !p.CanSkip() {
		return false
	}
	// Mark ended before applying final poses so a re-entrant callback (OnActorPose3D / OnActorState / OnDialogue) cannot recurse into Skip or Stop.
	p.playing = false
	p.started = false
	p.done = true
	p.applyFinalForSkip()
	p.finish(Skipped, true)
	return true
}

// applyFinalForSkip applies the timeline's final poses at p.length without firing audio or changing p.elapsed.
func (p *TimelinePlayer) applyFinalForSkip() {
	p.applyPose(p.length, true, true)
}

// Stop ends playback with Stopped regardless of Skippable, reporting whether the cutscene was active (playing or paused mid-cutscene).
func (p *TimelinePlayer) Stop() bool {
	if !p.playing && (!p.started || p.done) {
		return false
	}
	p.finish(Stopped, true)
	return true
}

// stopQuiet ends playback without invoking OnDone, used when a parent scope or scene exits.
func (p *TimelinePlayer) stopQuiet() {
	if !p.playing && p.done {
		return
	}
	p.finish(Stopped, false)
}

// skipQuiet ends playback with Skipped without invoking OnDone, applying final poses and firing any unfired onSkip: fire markers.
func (p *TimelinePlayer) skipQuiet() {
	if !p.playing && p.done {
		return
	}
	p.playing = false
	p.started = false
	p.done = true
	p.applyFinalForSkip()
	p.finish(Skipped, false)
}

func (p *TimelinePlayer) finish(reason Reason, notify bool) {
	p.poseGen++
	p.gen++
	p.playing = false
	p.started = false
	p.done = true
	if p.dirVCam != nil && p.target.Director != nil {
		if p.c.BlendOut <= 0 || reason == Stopped {
			p.target.Director.SetBlendOverride(p.dirVCam, nil, p.target.Director.DefaultBlend)
		}
		p.dirVCam.SetEnabled(false)
	}
	if reason == Skipped {
		p.fireSkipSignals()
	}
	p.stopAllMusic(0)
	p.stopAllNestedMusic(0)
	p.finishLipSync(notify)
	if p.dialogue.Active {
		p.dialogue = DialogueLine{}
		if p.target.OnDialogue != nil {
			p.target.OnDialogue(DialogueLine{})
		}
	}
	p.notifyHook()
	if notify && p.target.OnDone != nil {
		p.target.OnDone(Result{Reason: reason, Position: p.elapsed})
	}
}

func (p *TimelinePlayer) notifyHook() {
	if p.onStateHook != nil {
		p.onStateHook()
	}
}

// restorePose3D restores base snapshots for objects and nodes touched by animation, activation, parent, ragdoll, constraint (aim and copy), stretch, ik, splineik or spring tracks before actors and animations write over them.
func (p *TimelinePlayer) restorePose3D() {
	p.restoreParentTracks()
	p.restoreRagdollBones()
	p.restoreIKJoints()
	p.restoreAimTracks()
	p.restoreGLTFNodes()
	p.restoreCopyTracks()
	p.restoreSplineIKJoints()
	p.restoreSpringJoints()
	p.restoreStretchTracks()
	p.restoreMaterials3D()
	p.resetMorphWorkingWeights()
	for _, id := range p.touchedOrder {
		p.restoreObjectSnapshot(id)
		if snap := p.initObjects[id]; snap != nil && snap.touchedByAnimation {
			if n, initTr := p.nodes3D[id], p.initNodes3D[id]; n != nil {
				n.Local = initTr
			}
		}
	}
}

// applyPose evaluates all pose tracks purely at timestamp at.
func (p *TimelinePlayer) applyPose(at time.Duration, notify, fromSeek bool) {
	gen := p.gen
	p.poseGen++
	poseGen := p.poseGen
	if p.mode3D {
		// Bring spring simulations to at first: it poses the scene at earlier step times, so it runs before this frame's pose is built.
		p.advanceSprings(at)
		p.restorePose3D()
		p.applyPose3D(at, notify, poseGen, fromSeek)
		if p.gen != gen || p.poseGen != poseGen {
			return
		}
		p.evalControlParticles(at, notify)
		if p.gen != gen || p.poseGen != poseGen {
			return
		}
		if fromSeek {
			p.seekNestedCutscenes(at)
			if p.gen != gen || p.poseGen != poseGen {
				return
			}
		}
		p.evalCustomTracks(at)
		return
	}
	// 0. Restore base snapshots for objects touched by animation or activation tracks.
	for _, id := range p.touchedOrder {
		p.restoreObjectSnapshot(id)
	}

	// 1. Evaluate actors first so animations and camera tracks see live actor positions.
	for _, id := range p.actorOrder {
		pos, state := p.evalActor(id, at)
		p.curActors[id] = pos
		p.writeActorPos(id, pos)
		if prev := p.actorStates[id]; prev != state {
			p.actorStates[id] = state
			if notify && p.target.OnActorState != nil {
				p.target.OnActorState(id, state)
				if p.gen != gen || p.poseGen != poseGen {
					return
				}
			}
		}
	}

	// 2. Evaluate animation tracks (blending over base/actor poses with easeIn/easeOut weights).
	alphaWritten := p.evalAnimations(at)
	p.evalLipSync(at, p.stepDT, fromSeek, notify)
	if p.gen != gen || p.poseGen != poseGen {
		return
	}

	// 3. Evaluate activation tracks (controlling visibility during clips).
	p.evalActivations(at, notify, alphaWritten)
	if p.gen != gen || p.poseGen != poseGen {
		return
	}

	// 3a. Evaluate driver tracks in dependency order over actors, animations and activations, before limits, control and camera tracks. A 2D camera follow clip reads the target's actor track, not the scene object, so it does not see driven (or animated) positions.
	if !p.evalDriverTracks(at) || p.gen != gen || p.poseGen != poseGen {
		return
	}

	// 3b. Enforce per-object transform limits after actors, animations, activations and drivers, before control and camera tracks.
	p.applyLimits2D()
	// 4. Evaluate control tracks (particles always sync here; nested cutscenes seek here when fromSeek is true, and step in stepNestedCutscenes during Update).
	p.evalControlParticles(at, notify)
	if p.gen != gen || p.poseGen != poseGen {
		return
	}
	if fromSeek {
		p.seekNestedCutscenes(at)
		if p.gen != gen || p.poseGen != poseGen {
			return
		}
	}

	// 5. Evaluate camera tracks.
	if len(p.camTracks) > 0 {
		cam := p.evalCamera(at)
		p.curCam = cam
		p.hasCamPose = true
		p.writeCamera(cam)
	}

	// 6. Evaluate dialogue tracks (when fromSeek is true; during Update, syncDialogue runs after stepNestedCutscenes so nested dialogue is visible too).
	if fromSeek {
		p.syncDialogue(at, notify)
		if p.gen != gen || p.poseGen != poseGen {
			return
		}
	}

	// 7. Evaluate custom registered tracks.
	p.evalCustomTracks(at)
}

func (p *TimelinePlayer) syncDialogue(at time.Duration, notify bool) {
	dl := p.evalDialogue(at)
	if dl != p.dialogue {
		p.dialogue = dl
		if notify && p.target.OnDialogue != nil {
			p.target.OnDialogue(dl)
		}
	}
}

func (p *TimelinePlayer) evalActor(id string, at time.Duration) (vec2, string) {
	pos := p.initActors[id]
	tr := p.actorTracks[id]
	if tr == nil {
		return pos, ""
	}
	activeState := ""
	for i := range tr.Clips {
		cl := &tr.Clips[i]
		start := time.Duration(cl.Start)
		dur := time.Duration(cl.Duration)
		end := start + dur
		if at < start {
			break
		}
		u := 1.0
		if at < end && dur > 0 {
			u = float64(at-start) / float64(dur)
		}
		active := at >= start && (at < end || (at == p.length && end == p.length))
		switch cl.Action {
		case ActionState:
			if active {
				activeState = cl.State
			}
		case ActionWalk, ActionDrop:
			fromX, fromY := pos.x, pos.y
			if cl.FromX != nil {
				fromX = *cl.FromX
			}
			if cl.FromY != nil {
				fromY = *cl.FromY
			}
			toX, toY := fromX, fromY
			if cl.ToX != nil {
				toX = *cl.ToX
			}
			if cl.ToY != nil {
				toY = *cl.ToY
			}
			e := cl.Easing.At(u)
			pos.x = lerpEased(fromX, toX, e)
			pos.y = lerpEased(fromY, toY, e)
			if active && cl.State != "" {
				activeState = cl.State
			}
		case ActionPatrol:
			fromX, fromY := pos.x, pos.y
			if cl.FromX != nil {
				fromX = *cl.FromX
			}
			if cl.FromY != nil {
				fromY = *cl.FromY
			}
			toX, toY := fromX, fromY
			if cl.ToX != nil {
				toX = *cl.ToX
			}
			if cl.ToY != nil {
				toY = *cl.ToY
			}
			elapsed := min(at, end) - start
			factor := patrolFactor(fromX, fromY, toX, toY, elapsed, u, cl.Speed, cl.Easing)
			pos.x = lerpEased(fromX, toX, factor)
			pos.y = lerpEased(fromY, toY, factor)
			if active && cl.State != "" {
				activeState = cl.State
			}
		}
	}
	return pos, activeState
}

func patrolFactor(fromX, fromY, toX, toY float32, elapsed time.Duration, u float64, speed *float32, easing Easing) float64 {
	dist := math.Hypot(float64(toX-fromX), float64(toY-fromY))
	if dist == 0 {
		return 0
	}
	if speed != nil && *speed > 0 {
		phase := (float64(*speed) * elapsed.Seconds()) / dist
		if math.IsNaN(phase) || math.IsInf(phase, 0) {
			return 0
		}
		cycle := math.Mod(phase, 2)
		if cycle < 0 {
			cycle += 2
		}
		if cycle >= 1 {
			return easing.At(2 - cycle)
		}
		return easing.At(cycle)
	}
	// Default: one full round-trip (from -> to -> from) over the clip duration.
	phase := 2 * u
	if phase <= 1 {
		return easing.At(phase)
	}
	return easing.At(2 - phase)
}

func (p *TimelinePlayer) targetPos2DAt(id string, evalT time.Duration) vec2 {
	pos, _ := p.evalActor(id, evalT)
	if o := p.docObjects[id]; o != nil && len(o.Limits) > 0 {
		pos = clampVec2Limits(o.Limits, pos)
	}
	return pos
}

func (p *TimelinePlayer) evalCamera(at time.Duration) camPose {
	cam := p.initCam
	for _, tr := range p.camTracks {
		for i := range tr.Clips {
			cl := &tr.Clips[i]
			start := time.Duration(cl.Start)
			dur := time.Duration(cl.Duration)
			end := start + dur
			if at < start {
				break
			}
			evalT := min(at, end)
			u := 1.0
			if at < end && dur > 0 {
				u = float64(at-start) / float64(dur)
			}
			switch cl.Action {
			case ActionHold:
				if cl.Target != "" {
					pos := p.targetPos2DAt(cl.Target, evalT)
					cam.x = pos.x + cl.OffsetX
					cam.y = pos.y + cl.OffsetY
				} else {
					if cl.ToX != nil {
						cam.x = *cl.ToX
					}
					if cl.ToY != nil {
						cam.y = *cl.ToY
					}
				}
				if cl.Zoom != nil {
					cam.zoom = *cl.Zoom
					cam.hasZoom = true
				}
			case ActionFollow:
				pos := p.targetPos2DAt(cl.Target, evalT)
				cam.x = pos.x + cl.OffsetX
				cam.y = pos.y + cl.OffsetY
				if cl.Zoom != nil {
					cam.zoom = *cl.Zoom
					cam.hasZoom = true
				}
			case ActionPan:
				startX, startY, startZoom := cam.x, cam.y, cam.zoom
				if cl.FromX != nil {
					startX = *cl.FromX
				}
				if cl.FromY != nil {
					startY = *cl.FromY
				}
				endX, endY, endZoom := startX, startY, startZoom
				if cl.Target != "" {
					pos := p.targetPos2DAt(cl.Target, evalT)
					endX = pos.x + cl.OffsetX
					endY = pos.y + cl.OffsetY
				} else {
					if cl.ToX != nil {
						endX = *cl.ToX
					}
					if cl.ToY != nil {
						endY = *cl.ToY
					}
				}
				if cl.Zoom != nil {
					endZoom = *cl.Zoom
					cam.hasZoom = true
				}
				e := cl.Easing.At(u)
				cam.x = lerpEased(startX, endX, e)
				cam.y = lerpEased(startY, endY, e)
				// Zoom keeps the clamped lerp, so an overshooting easing holds it between its endpoints and never drives it to zero or below.
				cam.zoom = lerpFloat32(startZoom, endZoom, e)
			}
		}
	}
	return cam
}

func (p *TimelinePlayer) evalDialogue(at time.Duration) DialogueLine {
	for ti := range p.c.Tracks {
		tr := &p.c.Tracks[ti]
		if tr.Kind != TrackDialogue {
			continue
		}
		for ci := range tr.Clips {
			cl := &tr.Clips[ci]
			start := time.Duration(cl.Start)
			end := start + time.Duration(cl.Duration)
			if at >= start && (at < end || (at == p.length && end == p.length)) {
				text := cl.Line
				if p.target.Catalog != nil {
					loc := p.target.Locale
					if loc == "" {
						loc = p.target.Catalog.FallbackLocale()
					}
					text = p.target.Catalog.T(loc, cl.Line)
				}
				return DialogueLine{
					ID:      cl.Line,
					Speaker: cl.Speaker,
					Text:    text,
					Active:  true,
				}
			}
		}
	}
	for i := range p.nestedCutscenes {
		nc := &p.nestedCutscenes[i]
		start := time.Duration(nc.clip.Start)
		end := start + time.Duration(nc.clip.Duration)
		if at >= start && (at < end || (at == p.length && end == p.length)) {
			if dl := nc.player.ActiveDialogue(); dl.Active {
				return dl
			}
		}
	}
	return DialogueLine{}
}

func (p *TimelinePlayer) fireAudio(prev, cur time.Duration, firstStep bool) {
	gen := p.gen
	// Stop any music clips whose end time was reached.
	if len(p.playingMus) > 0 {
		remaining := p.playingMus[:0]
		for i, am := range p.playingMus {
			if cur >= am.end {
				p.stopMusicEntry(am, time.Duration(am.clip.FadeOut))
				if p.gen != gen {
					return
				}
				continue
			}
			remaining = append(remaining, p.playingMus[i])
		}
		p.playingMus = remaining
	}

	for ti := range p.c.Tracks {
		tr := &p.c.Tracks[ti]
		if tr.Kind != TrackSound && tr.Kind != TrackMusic {
			continue
		}
		for ci := range tr.Clips {
			if p.gen != gen {
				return
			}
			if p.fired[ti][ci] {
				continue
			}
			cl := tr.Clips[ci]
			start := time.Duration(cl.Start)
			triggered := (firstStep && prev == 0 && start == 0) || (start > prev && start <= cur)
			if !triggered {
				continue
			}
			p.fired[ti][ci] = true
			vol := float32(1)
			if cl.Volume != nil {
				vol = *cl.Volume
			}
			if tr.Kind == TrackSound {
				group := effectiveAudioGroup(cl.Group, tr.Group, p.c.Group, "sfx")
				if p.target.OnSound != nil {
					p.target.OnSound(cl, group, vol)
					if p.gen != gen {
						return
					}
				}
				continue
			}
			group := effectiveAudioGroup(cl.Group, tr.Group, p.c.Group, "music")
			am := &activeMusic{clip: cl, end: start + time.Duration(cl.Duration)}
			if p.target.OnMusic != nil {
				p.target.OnMusic(cl, group, vol)
				if p.gen != gen {
					return
				}
			} else if p.target.Mixer != nil {
				src := audio.Source{URI: cl.Source}
				if p.target.AudioSource != nil {
					src = p.target.AudioSource(cl.Source)
				}
				mu := p.target.Mixer.Music(group)
				mu.Loop = cl.Loop
				mu.Play(src, time.Duration(cl.FadeIn))
				am.music = mu
			}
			if cur >= am.end {
				p.stopMusicEntry(am, time.Duration(cl.FadeOut))
				if p.gen != gen {
					return
				}
			} else {
				p.playingMus = append(p.playingMus, am)
			}
		}
	}
}

func (p *TimelinePlayer) stopMusicEntry(am *activeMusic, fadeOut time.Duration) {
	if am.music != nil {
		am.music.Stop(fadeOut)
		am.music = nil
	}
	if p.target.OnMusicStop != nil {
		p.target.OnMusicStop(am.clip, fadeOut)
	}
}

func (p *TimelinePlayer) stopAllMusic(fadeOut time.Duration) {
	for _, am := range p.playingMus {
		p.stopMusicEntry(am, fadeOut)
	}
	clear(p.playingMus)
	p.playingMus = p.playingMus[:0]
}

func effectiveAudioGroup(clipGroup, trackGroup, cutsceneGroup, fallback string) string {
	switch {
	case clipGroup != "":
		return clipGroup
	case trackGroup != "":
		return trackGroup
	case cutsceneGroup != "":
		return cutsceneGroup
	default:
		return fallback
	}
}

func (p *TimelinePlayer) writeActorPos(id string, pos vec2) {
	if bo := p.builtObjects[id]; bo != nil && bo.Doc != nil {
		bo.Doc.X = pos.x
		bo.Doc.Y = pos.y
		bo.Sync()
		return
	}
	if o := p.docObjects[id]; o != nil {
		o.X = pos.x
		o.Y = pos.y
	}
}

func (p *TimelinePlayer) writeCamera(cam camPose) {
	var dst *sceneformat.CameraDoc
	if p.target.Scene != nil {
		if p.target.Scene.Camera == nil {
			p.target.Scene.Camera = &sceneformat.CameraDoc{}
		}
		dst = p.target.Scene.Camera
	} else if p.target.Doc != nil {
		if p.target.Doc.Camera == nil {
			p.target.Doc.Camera = &sceneformat.CameraDoc{}
		}
		dst = p.target.Doc.Camera
	}
	if dst == nil {
		return
	}
	dst.X = cam.x
	dst.Y = cam.y
	if cam.hasZoom {
		z := cam.zoom
		dst.Zoom = &z
	}
}

func lerpFloat32(a, b float32, t float64) float32 {
	if t <= 0 {
		return a
	}
	if t >= 1 {
		return b
	}
	return float32(float64(a) + float64((float64(b)-float64(a))*t))
}

// lerpEased is lerpFloat32 for an eased progress that may leave [0, 1]: an overshooting easing such as back_out or elastic_out carries the value past b (or behind a) instead of holding at the endpoint, while progress inside [0, 1] gives exactly what lerpFloat32 gives.
func lerpEased(a, b float32, e float64) float32 {
	if e >= 0 && e <= 1 {
		return lerpFloat32(a, b, e)
	}
	return float32(float64(a) + (float64(b)-float64(a))*e)
}
