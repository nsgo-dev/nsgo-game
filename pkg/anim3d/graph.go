package anim3d

import (
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/animclip"
	"github.com/nsgo-dev/nsgo-game/pkg/gltf"
	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/resource"
)

const fixAnimGraph = "write a valid version: 1 animgraph resource referencing clips and bones from the model"

// Compile-time check that *Graph implements PoseSampler.
var _ PoseSampler = (*Graph)(nil)

// Graph is a runtime 3D animation graph instantiated from a *resource.AnimGraph
// and bound to a *gltf.Document's animations and skin hierarchy.
//
// Parameters can be set by their declared name ("speed", "airborne", "attack")
// or by path ("parameters/speed", "parameters/locomotion/blend_position",
// "parameters/upper/weight", "parameters/upper/fire").
type Graph struct {
	res   *resource.AnimGraph
	stack *LayerStack

	paramTypes map[string]animclip.ParamType
	floats     map[string]float32
	floatGen   map[string]uint64
	bools      map[string]bool
	triggers   map[string]bool

	machines     []*StateMachine
	machinesByID map[string]*StateMachine

	layers       []*graphLayer
	layersByName map[string]*graphLayer
	nodesByName  map[string]*graphNodeRef

	rig            *Rig
	modStack       *ModifierStack
	modBinds       []modifierBinding
	footPlacements []*FootPlacement
	springBones    []*SpringBones
}

type modifierBinding struct {
	index          int
	baseInfluence  float32
	influenceParam string
	manualOverride bool
}

type graphLayer struct {
	name        string
	layerIndex  int
	baseWeight  float32
	weightParam string
	weightFixed bool // true after explicit parameters/<layer>/weight override

	machine *StateMachine
	oneShot *OneShot
	fire    string
	add     *AddNode
	addBind *floatBinding
	blend   *BlendNode
	bndBind *floatBinding

	blend1Ds   []*blend1DBinding
	blend2Ds   []*blend2DBinding
	timeScales []*timeScaleBinding
	timeSeeks  []*timeSeekBinding
}

type graphNodeRef struct {
	layer     *graphLayer
	blend1D   *blend1DBinding
	blend2D   *blend2DBinding
	timeScale *timeScaleBinding
	timeSeek  *timeSeekBinding
}

type blend1DBinding struct {
	bs    *BlendSpace1D
	param string
}

type blend2DBinding struct {
	bs     *BlendSpace2D
	paramX string
	paramY string
}

type floatBinding struct {
	param      string
	fixedValue float32
	override   *float32
}

type timeScaleBinding struct {
	node       *TimeScale
	param      string
	hasScale   bool
	fixedScale float32
	override   *float32
}

type timeSeekBinding struct {
	node    *TimeSeek
	param   string
	lastGen uint64
}

// LoadGraph loads the animgraph resource at path from lib, resolves every clip
// by glTF animation name and every bone mask through doc's skin (or node
// hierarchy when doc has no skins), compiles transition conditions with
// animclip.CompileCondition, and returns the ready-to-update Graph.
//
// Any schema, clip, bone, or parameter error is returned as a *loaderr.Error
// naming path and the line and column of the offending field when available.
func LoadGraph(lib *resource.Library, path string, doc *gltf.Document) (*Graph, error) {
	if lib == nil {
		return nil, loaderr.Locate(fmt.Errorf("anim3d: nil resource library"), path, nil, "pass a non-nil *resource.Library to LoadGraph")
	}
	if doc == nil {
		return nil, loaderr.Locate(ErrNilDocument, path, nil, "pass a loaded *gltf.Document to LoadGraph")
	}
	ag, err := resource.LoadAs[*resource.AnimGraph](lib, path)
	if err != nil {
		return nil, loaderr.WithFile(err, path)
	}
	raw, _ := lib.Source(path)
	g, err := buildGraph(ag, doc, nil)
	if err != nil {
		return nil, loaderr.Locate(err, path, raw, fixAnimGraph)
	}
	return g, nil
}

// ParseGraph parses raw YAML bytes as an animgraph resource and binds it to
// doc, locating any schema, clip, bone, or parameter error to its line and
// column in data.
func ParseGraph(data []byte, doc *gltf.Document) (*Graph, error) {
	if doc == nil {
		return nil, loaderr.Locate(ErrNilDocument, "", data, "pass a loaded *gltf.Document to ParseGraph")
	}
	ag, err := resource.ParseAs[*resource.AnimGraph](data)
	if err != nil {
		return nil, err
	}
	g, err := buildGraph(ag, doc, nil)
	if err != nil {
		return nil, loaderr.Locate(err, "", data, fixAnimGraph)
	}
	return g, nil
}

// BuildGraph validates ag and binds it to doc's clips and skeleton. Errors are
// *loaderr.Error values naming the field path at fault.
func BuildGraph(ag *resource.AnimGraph, doc *gltf.Document) (*Graph, error) {
	if ag == nil {
		return nil, loaderr.Errorf("", "provide a non-nil *resource.AnimGraph", "anim3d: nil animgraph")
	}
	if doc == nil {
		return nil, ErrNilDocument
	}
	if err := ag.Validate(); err != nil {
		return nil, err
	}
	return buildGraph(ag, doc, nil)
}

// BuildGraphWithLibrary is BuildGraph with clips from lib as well as doc's own animations: a clip name doc has no animation for resolves in lib, so a graph can play clips from animation-only files, retargeted onto doc's skeleton with Library.Retarget when they were authored on another rig. A lib clip whose joints do not fit doc's nodes is an error naming the field that uses it.
func BuildGraphWithLibrary(ag *resource.AnimGraph, doc *gltf.Document, lib *Library) (*Graph, error) {
	if ag == nil {
		return nil, loaderr.Errorf("", "provide a non-nil *resource.AnimGraph", "anim3d: nil animgraph")
	}
	if doc == nil {
		return nil, ErrNilDocument
	}
	if err := ag.Validate(); err != nil {
		return nil, err
	}
	return buildGraph(ag, doc, lib)
}

func buildGraph(ag *resource.AnimGraph, doc *gltf.Document, lib *Library) (*Graph, error) {
	parents, _, err := buildNodeOrder(doc.Nodes)
	if err != nil {
		return nil, err
	}

	clipsByName := make(map[string]*Clip, len(doc.Animations))
	for i := range doc.Animations {
		c, err := clipFromGLTF(doc, i, true)
		if err != nil {
			return nil, err
		}
		if _, exists := clipsByName[c.Name]; !exists {
			clipsByName[c.Name] = c
		}
	}

	boneIndex := buildBoneNameIndex(doc)

	paramTypes := make(map[string]animclip.ParamType, len(ag.Params))
	for _, p := range ag.Params {
		switch p.Type {
		case "float":
			paramTypes[p.Name] = animclip.ParamFloat
		case "bool":
			paramTypes[p.Name] = animclip.ParamBool
		case "trigger":
			paramTypes[p.Name] = animclip.ParamTrigger
		}
	}

	g := &Graph{
		res:          ag,
		stack:        NewLayerStack(len(doc.Nodes)),
		paramTypes:   paramTypes,
		floats:       make(map[string]float32),
		floatGen:     make(map[string]uint64),
		bools:        make(map[string]bool),
		triggers:     make(map[string]bool),
		machinesByID: make(map[string]*StateMachine),
		layersByName: make(map[string]*graphLayer, len(ag.Root.Layers)),
		nodesByName:  make(map[string]*graphNodeRef),
	}

	rig, err := NewRig(doc, 0)
	if err != nil {
		return nil, err
	}
	g.rig = rig
	g.stack.rest = rig.restLocal

	lookupClip := func(name, fieldPath string, loop bool) (*Clip, error) {
		base, ok := clipsByName[name]
		if !ok {
			if base, ok = lib.Clip(name); ok && base.jointCount() > len(doc.Nodes) {
				return nil, loaderr.Errorf(fieldPath, "retarget the library onto this model's rig with Library.Retarget", "anim3d: animgraph library clip %q animates %d joints, but the model has %d nodes", name, base.jointCount(), len(doc.Nodes))
			}
		}
		if !ok {
			return nil, loaderr.Errorf(fieldPath, "set clip to the name of an animation in the model", "anim3d: animgraph references unknown clip %q", name)
		}
		cp := *base
		cp.Loop = loop
		return &cp, nil
	}

	resolveBone := func(name, fieldPath string) (int, error) {
		idx, ok := boneIndex[name]
		if !ok {
			return -1, loaderr.Errorf(fieldPath, "set bone name to a joint present in the model's skin", "anim3d: animgraph references unknown bone %q", name)
		}
		return idx, nil
	}

	for i, l := range ag.Root.Layers {
		lPath := fmt.Sprintf("root.layers[%d]", i)
		gl := &graphLayer{
			name:        l.Name,
			layerIndex:  i,
			baseWeight:  1,
			weightParam: l.WeightParam,
		}
		if l.Weight != nil {
			gl.baseWeight = math3d.Clamp(*l.Weight, 0, 1)
		}
		nodeRef := &graphNodeRef{layer: gl}

		var mask *BoneMask
		if l.Mask != nil {
			mask = NewBoneMask(len(doc.Nodes), 0)
			if l.Mask.Branch != "" {
				idx, err := resolveBone(l.Mask.Branch, lPath+".mask.branch")
				if err != nil {
					return nil, err
				}
				mask.SetBranch(parents, idx, l.Mask.Weight)
			}
			for j, bw := range l.Mask.Bones {
				idx, err := resolveBone(bw.Bone, fmt.Sprintf("%s.mask.bones[%d].bone", lPath, j))
				if err != nil {
					return nil, err
				}
				mask.SetJoint(idx, bw.Weight)
			}
		}

		mode := LayerOverride
		if l.Mode == "additive" || (l.Mode == "" && l.Add != nil) {
			mode = LayerAdditive
		}

		resolveClip := lookupClip
		if i == 0 && mode == LayerOverride {
			// A sparse base state (including a face-only clip) needs bind transforms before blending. Additive layers still sample deltas.
			resolveClip = func(name, path string, loop bool) (*Clip, error) {
				c, err := lookupClip(name, path, loop)
				if err == nil {
					c.rest = rig.restLocal
				}
				return c, err
			}
		}
		var (
			sampler PoseSampler
			refPose *Pose
		)

		switch {
		case l.Machine != nil:
			sm, stateNodes, b1s, b2s, tss, tks, err := g.buildMachine(l.Machine, lPath+".machine", resolveClip)
			if err != nil {
				return nil, err
			}
			gl.machine = sm
			gl.blend1Ds = append(gl.blend1Ds, b1s...)
			gl.blend2Ds = append(gl.blend2Ds, b2s...)
			gl.timeScales = append(gl.timeScales, tss...)
			gl.timeSeeks = append(gl.timeSeeks, tks...)
			g.machines = append(g.machines, sm)
			g.machinesByID[l.Name] = sm
			for name, ref := range stateNodes {
				ref.layer = gl
				if _, exists := g.nodesByName[name]; !exists {
					g.nodesByName[name] = ref
				}
			}
			sampler = sm

		case l.OneShot != nil:
			clip, err := resolveClip(l.OneShot.Clip, lPath+".oneShot.clip", false)
			if err != nil {
				return nil, err
			}
			os := NewOneShot(clip, graphDurationFromSeconds(l.OneShot.FadeIn), graphDurationFromSeconds(l.OneShot.FadeOut))
			gl.oneShot = os
			gl.fire = l.OneShot.Fire
			sampler = os

		case l.Clip != "":
			loop := true
			if l.Loop != nil {
				loop = *l.Loop
			}
			clip, err := resolveClip(l.Clip, lPath+".clip", loop)
			if err != nil {
				return nil, err
			}
			sampler = newClipSampler(clip, loop)

		case l.Blend1D != nil:
			loop := true
			if l.Loop != nil {
				loop = *l.Loop
			}
			bs, err := buildBlend1D(l.Blend1D, lPath+".blend1d", loop, resolveClip)
			if err != nil {
				return nil, err
			}
			bind := &blend1DBinding{bs: bs, param: l.Blend1D.Param}
			gl.blend1Ds = append(gl.blend1Ds, bind)
			nodeRef.blend1D = bind
			sampler = bs

		case l.Blend2D != nil:
			loop := true
			if l.Loop != nil {
				loop = *l.Loop
			}
			bs, err := buildBlend2D(l.Blend2D, lPath+".blend2d", loop, resolveClip)
			if err != nil {
				return nil, err
			}
			bind := &blend2DBinding{bs: bs, paramX: l.Blend2D.ParamX, paramY: l.Blend2D.ParamY}
			gl.blend2Ds = append(gl.blend2Ds, bind)
			nodeRef.blend2D = bind
			sampler = bs

		case l.Blend != nil:
			loop := true
			if l.Blend.Loop != nil {
				loop = *l.Blend.Loop
			} else if l.Loop != nil {
				loop = *l.Loop
			}
			clipA, err := resolveClip(l.Blend.A, lPath+".blend.a", loop)
			if err != nil {
				return nil, err
			}
			clipB, err := resolveClip(l.Blend.B, lPath+".blend.b", loop)
			if err != nil {
				return nil, err
			}
			w := float32(0.5)
			if l.Blend.Weight != nil {
				w = *l.Blend.Weight
			} else if l.Blend.Param != "" {
				w = 0
			}
			bn := NewBlendNode(newClipSampler(clipA, loop), newClipSampler(clipB, loop), w)
			gl.blend = bn
			gl.bndBind = &floatBinding{param: l.Blend.Param, fixedValue: w}
			sampler = bn

		case l.Add != nil:
			loop := true
			if l.Add.Loop != nil {
				loop = *l.Add.Loop
			} else if l.Loop != nil {
				loop = *l.Loop
			}
			clip, err := resolveClip(l.Add.Clip, lPath+".add.clip", loop)
			if err != nil {
				return nil, err
			}
			if l.Add.Ref != "" {
				rc, err := resolveClip(l.Add.Ref, lPath+".add.ref", false)
				if err != nil {
					return nil, err
				}
				rp := rc.Sample(0)
				refPose = &rp
			}
			amt := float32(1)
			if l.Add.Amount != nil {
				amt = *l.Add.Amount
			} else if l.Add.Param != "" {
				amt = 0
			}
			an := &AddNode{
				Clip:   clip,
				Amount: math3d.Clamp(amt, 0, 1),
				Loop:   loop,
			}
			gl.add = an
			gl.addBind = &floatBinding{param: l.Add.Param, fixedValue: amt}
			sampler = an
		}

		if l.TimeSeek != nil {
			var tk *TimeSeek
			if cs, ok := sampler.(*clipSampler); ok {
				tk = NewTimeSeek(cs.clip)
				tk.Loop = cs.loop
			} else {
				tk = NewTimeSeekSampler(sampler)
			}
			if l.TimeSeek.Time != nil {
				tk.Seek(graphDurationFromSeconds(*l.TimeSeek.Time))
			}
			tkBind := &timeSeekBinding{node: tk, param: l.TimeSeek.Param}
			gl.timeSeeks = append(gl.timeSeeks, tkBind)
			nodeRef.timeSeek = tkBind
			sampler = tk
		}

		if l.TimeScale != nil {
			initScale := float32(1)
			if l.TimeScale.Scale != nil {
				initScale = *l.TimeScale.Scale
			} else if l.TimeScale.Param != "" {
				initScale = 0
			}
			ts := NewTimeScale(sampler, initScale)
			tsBind := &timeScaleBinding{
				node:       ts,
				param:      l.TimeScale.Param,
				hasScale:   l.TimeScale.Scale != nil,
				fixedScale: initScale,
			}
			gl.timeScales = append(gl.timeScales, tsBind)
			nodeRef.timeScale = tsBind
			sampler = ts
		}

		g.stack.AddLayer(AnimLayer{
			Name:          l.Name,
			Mode:          mode,
			Weight:        gl.baseWeight,
			Mask:          mask,
			ReferencePose: refPose,
			Sampler:       sampler,
		})

		g.layers = append(g.layers, gl)
		g.layersByName[l.Name] = gl
		if existing := g.nodesByName[l.Name]; existing != nil && existing.layer == gl {
			if nodeRef.blend1D == nil {
				nodeRef.blend1D = existing.blend1D
			}
			if nodeRef.blend2D == nil {
				nodeRef.blend2D = existing.blend2D
			}
			if nodeRef.timeScale == nil {
				nodeRef.timeScale = existing.timeScale
			}
			if nodeRef.timeSeek == nil {
				nodeRef.timeSeek = existing.timeSeek
			}
		}
		g.nodesByName[l.Name] = nodeRef
	}

	if len(ag.Modifiers) > 0 {
		resolveModBone := func(name, fieldPath string) (int, error) {
			idx, ok := rig.BoneIndex(name)
			if !ok {
				return -1, loaderr.Errorf(fieldPath, "set bone name to a joint present in the model's skin", "anim3d: animgraph modifier references unknown bone %q", name)
			}
			return idx, nil
		}
		if err := g.buildModifiers(ag.Modifiers, doc, rig, resolveModBone); err != nil {
			return nil, err
		}
	}

	g.syncBindings()
	return g, nil
}

func (g *Graph) buildModifiers(
	defs []resource.AnimGraphModifier,
	doc *gltf.Document,
	rig *Rig,
	resolveBone func(name, fieldPath string) (int, error),
) error {
	mods := make([]Modifier, 0, len(defs))
	binds := make([]modifierBinding, 0, len(defs))
	var fps []*FootPlacement
	var sbs []*SpringBones

	vec3FromSlice := func(v []float32) math3d.Vec3 {
		if len(v) < 3 {
			return math3d.Vec3{}
		}
		return math3d.Vec3{X: v[0], Y: v[1], Z: v[2]}
	}

	for i, d := range defs {
		mPath := fmt.Sprintf("modifiers[%d]", i)
		baseInf := float32(1)
		if d.Influence != nil {
			baseInf = math3d.Clamp(*d.Influence, 0, 1)
		}

		switch {
		case d.LookAt != nil:
			if _, err := resolveBone(d.LookAt.Bone, mPath+".lookAt.bone"); err != nil {
				return err
			}
			mods = append(mods, &LookAt{
				Bone:     d.LookAt.Bone,
				Forward:  vec3FromSlice(d.LookAt.Forward),
				Up:       vec3FromSlice(d.LookAt.Up),
				MaxYaw:   d.LookAt.MaxYaw,
				MaxPitch: d.LookAt.MaxPitch,
				Smooth:   d.LookAt.Smooth,
			})

		case d.TwoBoneIK != nil:
			ik := d.TwoBoneIK
			rIdx, err := resolveBone(ik.Root, mPath+".twoBoneIK.root")
			if err != nil {
				return err
			}
			mIdx, err := resolveBone(ik.Mid, mPath+".twoBoneIK.mid")
			if err != nil {
				return err
			}
			tIdx, err := resolveBone(ik.Tip, mPath+".twoBoneIK.tip")
			if err != nil {
				return err
			}
			if !rig.IsDescendant(rIdx, mIdx) {
				return loaderr.Errorf(mPath+".twoBoneIK.mid", "set mid to a descendant of root in the skeleton", "anim3d: animgraph twoBoneIK mid %q is not a descendant of root %q", ik.Mid, ik.Root)
			}
			if !rig.IsDescendant(mIdx, tIdx) {
				return loaderr.Errorf(mPath+".twoBoneIK.tip", "set tip to a descendant of mid in the skeleton", "anim3d: animgraph twoBoneIK tip %q is not a descendant of mid %q", ik.Tip, ik.Mid)
			}
			if ik.PoleBone != "" {
				if _, err := resolveBone(ik.PoleBone, mPath+".twoBoneIK.poleBone"); err != nil {
					return err
				}
			}
			mods = append(mods, &TwoBoneIK{
				Root:     ik.Root,
				Mid:      ik.Mid,
				Tip:      ik.Tip,
				PoleBone: ik.PoleBone,
			})

		case d.ChainIK != nil:
			ch := d.ChainIK
			rIdx, err := resolveBone(ch.Root, mPath+".chainIK.root")
			if err != nil {
				return err
			}
			tIdx, err := resolveBone(ch.Tip, mPath+".chainIK.tip")
			if err != nil {
				return err
			}
			chain, ok := rig.chainByIndex(rIdx, tIdx)
			if !ok || len(chain) < 2 {
				return loaderr.Errorf(mPath+".chainIK.tip", "set tip to a descendant of root in the skeleton", "anim3d: animgraph chainIK tip %q is not a descendant of root %q", ch.Tip, ch.Root)
			}
			solver := FABRIK
			if ch.Solver == "ccd" {
				solver = CCD
			}
			var limits []JointLimit
			if len(ch.Limits) > 0 {
				limits = make([]JointLimit, len(ch.Limits))
				for j, lim := range ch.Limits {
					lPath := fmt.Sprintf("%s.chainIK.limits[%d].bone", mPath, j)
					lIdx, err := resolveBone(lim.Bone, lPath)
					if err != nil {
						return err
					}
					inChain := false
					for _, cIdx := range chain {
						if cIdx == lIdx {
							inChain = true
							break
						}
					}
					if !inChain {
						return loaderr.Errorf(lPath, "set bone to a joint on the chain from root to tip", "anim3d: animgraph chainIK limit bone %q is not on the chain from %q to %q", lim.Bone, ch.Root, ch.Tip)
					}
					limits[j] = JointLimit{
						Bone:     lim.Bone,
						Axis:     vec3FromSlice(lim.Axis),
						MinAngle: lim.MinAngle,
						MaxAngle: lim.MaxAngle,
					}
				}
			}
			mods = append(mods, &ChainIK{
				Root:       ch.Root,
				Tip:        ch.Tip,
				Solver:     solver,
				Iterations: ch.Iterations,
				Tolerance:  ch.Tolerance,
				Limits:     limits,
			})

		case d.FootPlacement != nil:
			fpDef := d.FootPlacement
			validateFootChain := func(prefix, foot, upper, lower, pole string) error {
				footIdx, upperIdx, lowerIdx := -1, -1, -1
				var err error
				if foot != "" {
					if footIdx, err = resolveBone(foot, prefix+".foot"); err != nil {
						return err
					}
				}
				if upper != "" {
					if upperIdx, err = resolveBone(upper, prefix+".upperLeg"); err != nil {
						return err
					}
				}
				if lower != "" {
					if lowerIdx, err = resolveBone(lower, prefix+".lowerLeg"); err != nil {
						return err
					}
				}
				if pole != "" {
					if _, err = resolveBone(pole, prefix+".poleBone"); err != nil {
						return err
					}
				}
				if footIdx >= 0 {
					effLower := lowerIdx
					if effLower < 0 {
						effLower = rig.Parent(footIdx)
					}
					if lowerIdx >= 0 && !rig.IsDescendant(lowerIdx, footIdx) {
						return loaderr.Errorf(prefix+".lowerLeg", "set lowerLeg to an ancestor of foot in the skeleton", "anim3d: animgraph footPlacement foot %q is not a descendant of lowerLeg %q", foot, lower)
					}
					if upperIdx >= 0 {
						if effLower >= 0 {
							if !rig.IsDescendant(upperIdx, effLower) {
								return loaderr.Errorf(prefix+".upperLeg", "set upperLeg to an ancestor of lowerLeg in the skeleton", "anim3d: animgraph footPlacement lowerLeg %q is not a descendant of upperLeg %q", rig.BoneName(effLower), upper)
							}
						} else if !rig.IsDescendant(upperIdx, footIdx) {
							return loaderr.Errorf(prefix+".upperLeg", "set upperLeg to an ancestor of foot in the skeleton", "anim3d: animgraph footPlacement foot %q is not a descendant of upperLeg %q", foot, upper)
						}
					}
				}
				return nil
			}
			if fpDef.Pelvis != "" {
				if _, err := resolveBone(fpDef.Pelvis, mPath+".footPlacement.pelvis"); err != nil {
					return err
				}
			}
			if err := validateFootChain(mPath+".footPlacement", fpDef.Foot, fpDef.UpperLeg, fpDef.LowerLeg, fpDef.PoleBone); err != nil {
				return err
			}
			var feet []FootConfig
			if len(fpDef.Feet) > 0 {
				feet = make([]FootConfig, len(fpDef.Feet))
				for j, f := range fpDef.Feet {
					fPath := fmt.Sprintf("%s.footPlacement.feet[%d]", mPath, j)
					if err := validateFootChain(fPath, f.Foot, f.UpperLeg, f.LowerLeg, f.PoleBone); err != nil {
						return err
					}
					feet[j] = FootConfig{
						Foot:       f.Foot,
						UpperLeg:   f.UpperLeg,
						LowerLeg:   f.LowerLeg,
						PoleBone:   f.PoleBone,
						FootHeight: f.FootHeight,
					}
				}
			}
			fp := &FootPlacement{
				Foot:            fpDef.Foot,
				Feet:            feet,
				Pelvis:          fpDef.Pelvis,
				UpperLeg:        fpDef.UpperLeg,
				LowerLeg:        fpDef.LowerLeg,
				PoleBone:        fpDef.PoleBone,
				RayUp:           fpDef.RayUp,
				RayDown:         fpDef.RayDown,
				FootHeight:      fpDef.FootHeight,
				MaxPelvisOffset: fpDef.MaxPelvisOffset,
				MaxFootTilt:     fpDef.MaxFootTilt,
				Up:              vec3FromSlice(fpDef.Up),
			}
			fps = append(fps, fp)
			mods = append(mods, fp)

		case d.SpringBones != nil:
			sbDef := d.SpringBones
			var sb *SpringBones
			if sbDef.FromGLTF {
				loaded, err := SpringBonesFromGLTF(doc)
				if err != nil {
					return loaderr.Errorf(mPath+".springBones.fromGLTF", "provide a valid VRMC_springBone 1.0 extension in the model", "anim3d: animgraph springBones fromGLTF: %w", err)
				}
				sb = loaded
			} else {
				sb = NewSpringBones(rig)
			}
			if len(sbDef.Wind) == 3 {
				sb.SetWind(vec3FromSlice(sbDef.Wind))
			}
			for j, chDef := range sbDef.Chains {
				cPath := fmt.Sprintf("%s.springBones.chains[%d]", mPath, j)
				if chDef.Center != "" {
					if _, err := resolveBone(chDef.Center, cPath+".center"); err != nil {
						return err
					}
				}
				var chainIndices []int
				if chDef.Root != "" && chDef.Tip != "" {
					rIdx, err := resolveBone(chDef.Root, cPath+".root")
					if err != nil {
						return err
					}
					tIdx, err := resolveBone(chDef.Tip, cPath+".tip")
					if err != nil {
						return err
					}
					var ok bool
					chainIndices, ok = rig.chainByIndex(rIdx, tIdx)
					if !ok || len(chainIndices) < 2 {
						return loaderr.Errorf(cPath+".tip", "set tip to a descendant of root in the skeleton", "anim3d: animgraph springBones tip %q is not a descendant of root %q", chDef.Tip, chDef.Root)
					}
				}
				var joints []SpringJoint
				if len(chDef.Joints) > 0 {
					joints = make([]SpringJoint, len(chDef.Joints))
					prevJointIdx := -1
					for k, jtDef := range chDef.Joints {
						jPath := fmt.Sprintf("%s.joints[%d].bone", cPath, k)
						jIdx, err := resolveBone(jtDef.Bone, jPath)
						if err != nil {
							return err
						}
						if len(chainIndices) > 0 {
							inChain := false
							for _, idx := range chainIndices {
								if idx == jIdx {
									inChain = true
									break
								}
							}
							if !inChain {
								return loaderr.Errorf(jPath, "set bone to a joint on the chain from root to tip", "anim3d: animgraph springBones joint %q is not on the chain from %q to %q", jtDef.Bone, chDef.Root, chDef.Tip)
							}
						} else if k > 0 {
							if chain, ok := rig.chainByIndex(prevJointIdx, jIdx); !ok || len(chain) < 2 {
								return loaderr.Errorf(jPath, "list springBones joints in descending parent-to-child hierarchy order", "anim3d: animgraph springBones joint %q is not a descendant of %q", jtDef.Bone, chDef.Joints[k-1].Bone)
							}
						}
						prevJointIdx = jIdx
						stiffness := chDef.Stiffness
						if jtDef.Stiffness != nil {
							stiffness = *jtDef.Stiffness
						}
						drag := chDef.Drag
						if jtDef.Drag != nil {
							drag = *jtDef.Drag
						}
						radius := chDef.Radius
						if jtDef.Radius != nil {
							radius = *jtDef.Radius
						}
						gravity := vec3FromSlice(chDef.Gravity)
						if len(jtDef.Gravity) == 3 {
							gravity = vec3FromSlice(jtDef.Gravity)
						}
						rotAxis := vec3FromSlice(chDef.RotationAxis)
						if len(jtDef.RotationAxis) == 3 {
							rotAxis = vec3FromSlice(jtDef.RotationAxis)
						}
						joints[k] = SpringJoint{
							Bone:         jtDef.Bone,
							Stiffness:    stiffness,
							Drag:         drag,
							Gravity:      gravity,
							Radius:       radius,
							RotationAxis: rotAxis,
						}
					}
				}
				sb.AddChain(SpringChain{
					Name:           chDef.Name,
					Root:           chDef.Root,
					Tip:            chDef.Tip,
					Center:         chDef.Center,
					Stiffness:      chDef.Stiffness,
					Drag:           chDef.Drag,
					Gravity:        vec3FromSlice(chDef.Gravity),
					Radius:         chDef.Radius,
					RotationAxis:   vec3FromSlice(chDef.RotationAxis),
					Joints:         joints,
					ColliderGroups: chDef.ColliderGroups,
				})
			}
			for j, colDef := range sbDef.Colliders {
				colPath := fmt.Sprintf("%s.springBones.colliders[%d]", mPath, j)
				if colDef.Bone != "" {
					if _, err := resolveBone(colDef.Bone, colPath+".bone"); err != nil {
						return err
					}
				}
				switch {
				case colDef.Sphere != nil:
					sb.AddCollider(SphereCollider{
						Bone:   colDef.Bone,
						Offset: vec3FromSlice(colDef.Sphere.Offset),
						Radius: colDef.Sphere.Radius,
						Inside: colDef.Sphere.Inside,
						Group:  colDef.Group,
					})
				case colDef.Capsule != nil:
					sb.AddCollider(CapsuleCollider{
						Bone:   colDef.Bone,
						Offset: vec3FromSlice(colDef.Capsule.Offset),
						Tail:   vec3FromSlice(colDef.Capsule.Tail),
						Radius: colDef.Capsule.Radius,
						Inside: colDef.Capsule.Inside,
						Group:  colDef.Group,
					})
				case colDef.Plane != nil:
					sb.AddCollider(PlaneCollider{
						Bone:   colDef.Bone,
						Offset: vec3FromSlice(colDef.Plane.Offset),
						Normal: vec3FromSlice(colDef.Plane.Normal),
						Group:  colDef.Group,
					})
				}
			}
			sbs = append(sbs, sb)
			mods = append(mods, sb.Modifier())
		}

		binds = append(binds, modifierBinding{
			index:          i,
			baseInfluence:  baseInf,
			influenceParam: d.InfluenceParam,
		})
	}

	g.modStack = NewModifierStack(rig, mods...)
	g.modBinds = binds
	g.footPlacements = fps
	g.springBones = sbs
	for _, b := range binds {
		g.modStack.SetInfluence(b.index, b.baseInfluence)
	}
	return nil
}

func (g *Graph) buildMachine(
	m *resource.AnimGraphMachine,
	path string,
	resolveClip func(name, fieldPath string, loop bool) (*Clip, error),
) (*StateMachine, map[string]*graphNodeRef, []*blend1DBinding, []*blend2DBinding, []*timeScaleBinding, []*timeSeekBinding, error) {
	sm := NewStateMachine(m.Entry)
	stateNodes := make(map[string]*graphNodeRef, len(m.States))
	var b1s []*blend1DBinding
	var b2s []*blend2DBinding
	var tss []*timeScaleBinding
	var tks []*timeSeekBinding

	for i, st := range m.States {
		sPath := fmt.Sprintf("%s.states[%d]", path, i)
		loop := true
		if st.Loop != nil {
			loop = *st.Loop
		}
		ref := &graphNodeRef{}
		state := State{Name: st.Name, Speed: st.Speed}
		hasWrap := st.TimeScale != nil || st.TimeSeek != nil

		var wrapped PoseSampler
		switch {
		case st.Clip != "":
			clip, err := resolveClip(st.Clip, sPath+".clip", loop)
			if err != nil {
				return nil, nil, nil, nil, nil, nil, err
			}
			if hasWrap {
				wrapped = newClipSampler(clip, loop)
			} else {
				state.Clip = clip
			}

		case st.Blend1D != nil:
			bs, err := buildBlend1D(st.Blend1D, sPath+".blend1d", loop, resolveClip)
			if err != nil {
				return nil, nil, nil, nil, nil, nil, err
			}
			bind := &blend1DBinding{bs: bs, param: st.Blend1D.Param}
			b1s = append(b1s, bind)
			ref.blend1D = bind
			if hasWrap {
				wrapped = bs
			} else {
				state.Blend1D = bs
				state.ParamName = st.Blend1D.Param
			}

		case st.Blend2D != nil:
			bs, err := buildBlend2D(st.Blend2D, sPath+".blend2d", loop, resolveClip)
			if err != nil {
				return nil, nil, nil, nil, nil, nil, err
			}
			bind := &blend2DBinding{bs: bs, paramX: st.Blend2D.ParamX, paramY: st.Blend2D.ParamY}
			b2s = append(b2s, bind)
			ref.blend2D = bind
			if hasWrap {
				wrapped = bs
			} else {
				state.Blend2D = bs
				state.ParamXName = st.Blend2D.ParamX
				state.ParamYName = st.Blend2D.ParamY
			}
		}

		if hasWrap {
			if st.TimeSeek != nil {
				var tk *TimeSeek
				if cs, ok := wrapped.(*clipSampler); ok {
					tk = NewTimeSeek(cs.clip)
					tk.Loop = cs.loop
				} else {
					tk = NewTimeSeekSampler(wrapped)
				}
				if st.TimeSeek.Time != nil {
					tk.Seek(graphDurationFromSeconds(*st.TimeSeek.Time))
				}
				tkBind := &timeSeekBinding{node: tk, param: st.TimeSeek.Param}
				tks = append(tks, tkBind)
				ref.timeSeek = tkBind
				wrapped = tk
			}
			if st.TimeScale != nil {
				initScale := float32(1)
				if st.TimeScale.Scale != nil {
					initScale = *st.TimeScale.Scale
				} else if st.TimeScale.Param != "" {
					initScale = 0
				}
				ts := NewTimeScale(wrapped, initScale)
				tsBind := &timeScaleBinding{
					node:       ts,
					param:      st.TimeScale.Param,
					hasScale:   st.TimeScale.Scale != nil,
					fixedScale: initScale,
				}
				tss = append(tss, tsBind)
				ref.timeScale = tsBind
				wrapped = ts
			}
			state.Sampler = wrapped
		}

		sm.AddState(state)
		stateNodes[st.Name] = ref
	}

	for i, tr := range m.Transitions {
		tPath := fmt.Sprintf("%s.transitions[%d]", path, i)
		var whenFn func() bool
		if expr := strings.TrimSpace(tr.When); expr != "" {
			cond, err := animclip.CompileCondition(expr, g.paramTypes)
			if err != nil {
				return nil, nil, nil, nil, nil, nil, loaderr.Errorf(tPath+".when", "reference declared parameters with valid condition syntax", "anim3d: animgraph transition %s -> %s condition %q: %v", tr.From, tr.To, tr.When, err)
			}
			whenFn = func() bool {
				return cond.Eval(g.evalFloat, g.evalBool)
			}
		}
		from := tr.From
		if from == animclip.AnyState {
			from = ""
		}
		sm.AddTransition(Transition{
			From:          from,
			To:            tr.To,
			BlendDuration: graphDurationFromSeconds(tr.XFade),
			When:          whenFn,
			ExitTime:      tr.ExitTime,
		})
	}

	return sm, stateNodes, b1s, b2s, tss, tks, nil
}

func buildBlend1D(
	b *resource.AnimGraphBlend1D,
	path string,
	loop bool,
	resolveClip func(name, fieldPath string, loop bool) (*Clip, error),
) (*BlendSpace1D, error) {
	samples := make([]BlendSample1D, len(b.Samples))
	for j, smp := range b.Samples {
		clip, err := resolveClip(smp.Clip, fmt.Sprintf("%s.samples[%d].clip", path, j), loop)
		if err != nil {
			return nil, err
		}
		samples[j] = BlendSample1D{
			Param:           smp.At,
			Clip:            clip,
			FootPhaseOffset: smp.FootPhaseOffset,
		}
	}
	bs := NewBlendSpace1D(samples...)
	bs.ParamName = b.Param
	return bs, nil
}

func buildBlend2D(
	b *resource.AnimGraphBlend2D,
	path string,
	loop bool,
	resolveClip func(name, fieldPath string, loop bool) (*Clip, error),
) (*BlendSpace2D, error) {
	samples := make([]BlendSample2D, len(b.Samples))
	for j, smp := range b.Samples {
		clip, err := resolveClip(smp.Clip, fmt.Sprintf("%s.samples[%d].clip", path, j), loop)
		if err != nil {
			return nil, err
		}
		samples[j] = BlendSample2D{
			X:               smp.X,
			Y:               smp.Y,
			Clip:            clip,
			FootPhaseOffset: smp.FootPhaseOffset,
		}
	}
	bs := NewBlendSpace2D(samples...)
	bs.ParamXName = b.ParamX
	bs.ParamYName = b.ParamY
	return bs, nil
}

// buildBoneNameIndex builds a bone-name to glTF node-index map. When doc has
// one or more skins, only nodes listed in a skin's Joints (or Skeleton) are
// registered as bones; when doc has no skins, every named node is registered.
func buildBoneNameIndex(doc *gltf.Document) map[string]int {
	idx := make(map[string]int)
	if len(doc.Skins) > 0 {
		add := func(nodeIdx int) {
			if nodeIdx < 0 || nodeIdx >= len(doc.Nodes) {
				return
			}
			name := doc.Nodes[nodeIdx].Name
			if name == "" {
				return
			}
			if _, exists := idx[name]; !exists {
				idx[name] = nodeIdx
			}
		}
		for s := range doc.Skins {
			skin := &doc.Skins[s]
			if skin.Skeleton >= 0 {
				add(skin.Skeleton)
			}
			for _, j := range skin.Joints {
				add(j)
			}
		}
		return idx
	}
	for i := range doc.Nodes {
		name := doc.Nodes[i].Name
		if name == "" {
			continue
		}
		if _, exists := idx[name]; !exists {
			idx[name] = i
		}
	}
	return idx
}

func (g *Graph) evalFloat(name string) float64 {
	return float64(g.floats[name])
}

func (g *Graph) evalBool(name string) bool {
	if g.paramTypes[name] == animclip.ParamTrigger {
		return g.triggers[name]
	}
	return g.bools[name]
}

// SetFloat sets a float parameter by its declared name (e.g. "speed") or by
// path (e.g. "parameters/speed", "parameters/locomotion/blend_position",
// "parameters/locomotion/blend_position.x", "parameters/upper/weight",
// "parameters/base/time_scale", "parameters/base/time_seek",
// "parameters/recoil/add_amount", "parameters/mix/blend_amount").
// Non-finite values and unknown names are ignored.
func (g *Graph) SetFloat(name string, value float32) {
	if g == nil || math.IsNaN(float64(value)) || math.IsInf(float64(value), 0) {
		return
	}
	if rest, ok := strings.CutPrefix(name, "parameters/"); ok {
		if nodeName, prop, hasProp := strings.Cut(rest, "/"); hasProp {
			g.setNodeFloat(nodeName, prop, value)
			return
		}
		name = rest
	}
	if g.paramTypes[name] != animclip.ParamFloat {
		return
	}
	g.floats[name] = value
	g.floatGen[name]++
}

func (g *Graph) setNodeFloat(nodeName, prop string, value float32) {
	ref := g.nodesByName[nodeName]
	if ref == nil {
		return
	}
	switch prop {
	case "blend_position":
		if ref.blend1D != nil {
			g.floats[ref.blend1D.param] = value
			g.floatGen[ref.blend1D.param]++
			ref.blend1D.bs.SetParam(value)
		}
	case "blend_position.x":
		if ref.blend2D != nil {
			g.floats[ref.blend2D.paramX] = value
			g.floatGen[ref.blend2D.paramX]++
			_, y := ref.blend2D.bs.Params()
			ref.blend2D.bs.SetParams(value, y)
		}
	case "blend_position.y":
		if ref.blend2D != nil {
			g.floats[ref.blend2D.paramY] = value
			g.floatGen[ref.blend2D.paramY]++
			x, _ := ref.blend2D.bs.Params()
			ref.blend2D.bs.SetParams(x, value)
		}
	case "time_scale":
		if ref.timeScale != nil {
			v := value
			if v < 0 {
				v = 0
			}
			ref.timeScale.override = &v
			ref.timeScale.node.SetScale(v)
		}
	case "time_seek", "seek":
		if ref.timeSeek != nil {
			if value < 0 {
				value = 0
			}
			ref.timeSeek.node.Seek(graphDurationFromSeconds(value))
			if ref.timeSeek.param != "" {
				ref.timeSeek.lastGen = g.floatGen[ref.timeSeek.param]
			}
		}
	case "weight":
		if ref.layer != nil {
			ref.layer.baseWeight = math3d.Clamp(value, 0, 1)
			ref.layer.weightFixed = true
		}
	case "add_amount":
		if ref.layer != nil && ref.layer.addBind != nil {
			v := math3d.Clamp(value, 0, 1)
			ref.layer.addBind.override = &v
			if ref.layer.add != nil {
				ref.layer.add.SetAmount(v)
			}
		}
	case "blend_amount":
		if ref.layer != nil && ref.layer.bndBind != nil {
			v := math3d.Clamp(value, 0, 1)
			ref.layer.bndBind.override = &v
			if ref.layer.blend != nil {
				ref.layer.blend.SetWeight(v)
			}
		}
	}
}

// Float returns the current value of float parameter name (or path), or 0 when
// unset or unknown.
func (g *Graph) Float(name string) float32 {
	if g == nil {
		return 0
	}
	if rest, ok := strings.CutPrefix(name, "parameters/"); ok {
		if nodeName, prop, hasProp := strings.Cut(rest, "/"); hasProp {
			return g.nodeFloat(nodeName, prop)
		}
		name = rest
	}
	return g.floats[name]
}

func (g *Graph) nodeFloat(nodeName, prop string) float32 {
	ref := g.nodesByName[nodeName]
	if ref == nil {
		return 0
	}
	switch prop {
	case "blend_position":
		if ref.blend1D != nil {
			return g.floats[ref.blend1D.param]
		}
	case "blend_position.x":
		if ref.blend2D != nil {
			return g.floats[ref.blend2D.paramX]
		}
	case "blend_position.y":
		if ref.blend2D != nil {
			return g.floats[ref.blend2D.paramY]
		}
	case "time_scale":
		if ts := ref.timeScale; ts != nil {
			return g.effectiveTimeScale(ts)
		}
	case "time_seek", "seek":
		if tk := ref.timeSeek; tk != nil {
			if tk.param != "" && g.floatGen[tk.param] != tk.lastGen {
				v := g.floats[tk.param]
				if v < 0 {
					return 0
				}
				return v
			}
			return float32(tk.node.Time().Seconds())
		}
	case "weight":
		if ref.layer != nil {
			if ref.layer.weightParam != "" && !ref.layer.weightFixed {
				return clampUnit(g.floats[ref.layer.weightParam])
			}
			return ref.layer.baseWeight
		}
	case "add_amount":
		if ref.layer != nil && ref.layer.addBind != nil {
			return clampUnit(g.effectiveFloatBinding(ref.layer.addBind))
		}
	case "blend_amount":
		if ref.layer != nil && ref.layer.bndBind != nil {
			return clampUnit(g.effectiveFloatBinding(ref.layer.bndBind))
		}
	}
	return 0
}

// SetBool sets a declared bool parameter by name (or "parameters/<name>").
// Unknown or non-bool names are ignored.
func (g *Graph) SetBool(name string, value bool) {
	if g == nil {
		return
	}
	name = strings.TrimPrefix(name, "parameters/")
	if g.paramTypes[name] != animclip.ParamBool {
		return
	}
	g.bools[name] = value
}

// Bool returns the current value of bool parameter name, or false when unset or
// unknown.
func (g *Graph) Bool(name string) bool {
	if g == nil {
		return false
	}
	name = strings.TrimPrefix(name, "parameters/")
	return g.bools[name]
}

// Trigger pulses a declared trigger parameter by name (or "parameters/<name>" or
// "parameters/<layer>/fire"). Triggers are consumed by transitions and one-shot
// layers on the next Update(dt) with dt > 0, then cleared automatically.
func (g *Graph) Trigger(name string) {
	if g == nil {
		return
	}
	if rest, ok := strings.CutPrefix(name, "parameters/"); ok {
		if nodeName, prop, hasProp := strings.Cut(rest, "/"); hasProp {
			if prop == "fire" {
				if gl := g.layersByName[nodeName]; gl != nil && gl.fire != "" {
					g.triggers[gl.fire] = true
				}
			}
			return
		}
		name = rest
	}
	if g.paramTypes[name] != animclip.ParamTrigger {
		return
	}
	g.triggers[name] = true
}

// Travel requests the first machine layer containing state to travel along its
// shortest transition path to state. It returns false if no machine layer has a
// transition path to state.
func (g *Graph) Travel(state string) bool {
	if g == nil {
		return false
	}
	for _, sm := range g.machines {
		if sm.Travel(state) {
			return true
		}
	}
	return false
}

// TravelLayer requests the named machine layer to travel to state along its
// shortest transition path.
func (g *Graph) TravelLayer(layer, state string) bool {
	if g == nil {
		return false
	}
	sm := g.machinesByID[layer]
	if sm == nil {
		return false
	}
	return sm.Travel(state)
}

// HasState reports whether any machine layer of g has state, so SetState on that layer's Machine or Travel can reach it.
func (g *Graph) HasState(state string) bool {
	if g == nil {
		return false
	}
	for _, sm := range g.machines {
		if sm.HasState(state) {
			return true
		}
	}
	return false
}

// CurrentState returns the active state of the first machine layer, or "" when
// the graph has no machine layers.
func (g *Graph) CurrentState() string {
	if g == nil || len(g.machines) == 0 {
		return ""
	}
	return g.machines[0].CurrentState()
}

// LayerState returns the active state of the named machine layer, or "".
func (g *Graph) LayerState(layer string) string {
	if g == nil {
		return ""
	}
	if sm := g.machinesByID[layer]; sm != nil {
		return sm.CurrentState()
	}
	return ""
}

// Machine returns the underlying *StateMachine for the named layer, or nil.
func (g *Graph) Machine(layer string) *StateMachine {
	if g == nil {
		return nil
	}
	return g.machinesByID[layer]
}

// LayerStack returns the underlying *LayerStack evaluated by the graph.
func (g *Graph) LayerStack() *LayerStack {
	if g == nil {
		return nil
	}
	return g.stack
}

// Resource returns the *resource.AnimGraph definition that built g.
func (g *Graph) Resource() *resource.AnimGraph {
	if g == nil {
		return nil
	}
	return g.res
}

// Rig returns the skeleton *Rig bound to g from the glTF document.
func (g *Graph) Rig() *Rig {
	if g == nil {
		return nil
	}
	return g.rig
}

// Modifiers returns the *ModifierStack instantiated from the graph's optional
// modifiers section, or nil when the graph declares no modifiers.
func (g *Graph) Modifiers() *ModifierStack {
	if g == nil {
		return nil
	}
	return g.modStack
}

// SetModifierTarget assigns a world-space target position to bone on the
// graph's modifier stack. It is a no-op if the graph has no modifiers.
func (g *Graph) SetModifierTarget(bone string, targetWorld math3d.Vec3) {
	if g == nil || g.modStack == nil {
		return
	}
	g.modStack.SetTarget(bone, targetWorld)
}

// SetModifierPoleTarget assigns an explicit world-space pole position to bone
// on the graph's modifier stack. It is a no-op if the graph has no modifiers.
func (g *Graph) SetModifierPoleTarget(bone string, poleWorld math3d.Vec3) {
	if g == nil || g.modStack == nil {
		return
	}
	g.modStack.SetPoleTarget(bone, poleWorld)
}

// SetModifierInfluence overrides the influence weight of modifier index on the
// graph's modifier stack, taking precedence over any YAML influenceParam.
func (g *Graph) SetModifierInfluence(index int, weight float32) {
	if g == nil || g.modStack == nil || index < 0 || index >= len(g.modBinds) {
		return
	}
	g.modBinds[index].manualOverride = true
	g.modStack.SetInfluence(index, weight)
}

// SetFootPlacementRay attaches a ground ray-cast callback to every FootPlacement
// modifier declared in the graph.
func (g *Graph) SetFootPlacementRay(fn RayFunc) {
	if g == nil {
		return
	}
	for _, fp := range g.footPlacements {
		fp.Ray = fn
	}
}

// SetSpringWind sets the external world-space wind force vector on every
// SpringBones modifier declared in the graph.
func (g *Graph) SetSpringWind(wind math3d.Vec3) {
	if g == nil {
		return
	}
	for _, sb := range g.springBones {
		sb.SetWind(wind)
	}
}

// ApplyModifiers synchronizes modifier influence parameters and applies the
// graph's modifier stack to pose under modelWorld for step dt. If the graph
// declares no modifiers, pose is returned unchanged.
func (g *Graph) ApplyModifiers(pose Pose, modelWorld math3d.Mat4, dt time.Duration) Pose {
	if g == nil || g.modStack == nil {
		return pose
	}
	g.syncModifierBindings()
	sec := float32(0)
	if dt > 0 {
		sec = float32(dt.Seconds())
	}
	return g.modStack.ApplyStep(pose, modelWorld, sec)
}

// OnEvent registers a callback invoked synchronously whenever any machine layer
// fires an animation event during Update.
func (g *Graph) OnEvent(fn func(FiredEvent)) {
	if g == nil {
		return
	}
	for _, sm := range g.machines {
		sm.OnEvent(fn)
	}
}

// DrainEvents returns all FiredEvents collected across all machine layers since
// the last DrainEvents call.
func (g *Graph) DrainEvents() []FiredEvent {
	if g == nil {
		return nil
	}
	var out []FiredEvent
	for _, sm := range g.machines {
		out = append(out, sm.DrainEvents()...)
	}
	return out
}

// Update synchronizes graph parameters, fires triggered one-shot layers,
// advances all layers by dt, clears consumed triggers, and returns the composed
// Pose. Update(0) is a paused step that evaluates the current pose without
// advancing time or consuming triggers.
func (g *Graph) Update(dt time.Duration) Pose {
	if g == nil {
		return Pose{}
	}
	if dt < 0 {
		dt = 0
	}
	g.syncBindings()
	if dt == 0 {
		return g.stack.Evaluate()
	}
	for _, gl := range g.layers {
		if gl.oneShot != nil && gl.fire != "" && g.triggers[gl.fire] {
			gl.oneShot.Fire()
		}
	}
	pose := g.stack.Update(dt)
	clear(g.triggers)
	return pose
}

// Pose evaluates the graph's composed Pose without advancing time.
func (g *Graph) Pose() Pose {
	if g == nil {
		return Pose{}
	}
	g.syncBindings()
	return g.stack.Evaluate()
}

func (g *Graph) effectiveFloatBinding(fb *floatBinding) float32 {
	if fb.override != nil {
		return *fb.override
	}
	if fb.param != "" {
		return g.floats[fb.param]
	}
	return fb.fixedValue
}

func (g *Graph) effectiveTimeScale(ts *timeScaleBinding) float32 {
	var s float32
	switch {
	case ts.override != nil:
		s = *ts.override
	case ts.param != "":
		s = g.floats[ts.param]
		if ts.hasScale {
			s *= ts.fixedScale
		}
	default:
		s = ts.fixedScale
	}
	if math.IsNaN(float64(s)) || math.IsInf(float64(s), 0) || s < 0 {
		return 0
	}
	return s
}

func (g *Graph) syncBindings() {
	for _, sm := range g.machines {
		for name, v := range g.floats {
			sm.SetParam(name, v)
		}
	}
	for _, gl := range g.layers {
		for _, b := range gl.blend1Ds {
			b.bs.SetParam(g.floats[b.param])
		}
		for _, b := range gl.blend2Ds {
			b.bs.SetParams(g.floats[b.paramX], g.floats[b.paramY])
		}
		if gl.add != nil && gl.addBind != nil {
			gl.add.SetAmount(g.effectiveFloatBinding(gl.addBind))
		}
		if gl.blend != nil && gl.bndBind != nil {
			gl.blend.SetWeight(g.effectiveFloatBinding(gl.bndBind))
		}
		if gl.weightParam != "" && !gl.weightFixed {
			w := clampUnit(g.floats[gl.weightParam])
			g.stack.SetLayerWeight(gl.name, w)
		} else {
			g.stack.SetLayerWeight(gl.name, gl.baseWeight)
		}
		for _, ts := range gl.timeScales {
			ts.node.SetScale(g.effectiveTimeScale(ts))
		}
		for _, tk := range gl.timeSeeks {
			if tk.param == "" {
				continue
			}
			if gen := g.floatGen[tk.param]; gen != tk.lastGen {
				tk.lastGen = gen
				tk.node.Seek(graphDurationFromSeconds(g.floats[tk.param]))
			}
		}
	}
	g.syncModifierBindings()
}

func (g *Graph) syncModifierBindings() {
	if g.modStack == nil {
		return
	}
	for _, b := range g.modBinds {
		if b.manualOverride {
			continue
		}
		if b.influenceParam != "" {
			g.modStack.SetInfluence(b.index, clampUnit(g.floats[b.influenceParam]))
		} else {
			g.modStack.SetInfluence(b.index, b.baseInfluence)
		}
	}
}

// graphDurationFromSeconds converts a YAML-authored float32 second value (such
// as 0.1 or 0.12) into an exact time.Duration via its shortest decimal
// representation, avoiding 1ns float32 rounding drift (e.g. 0.1s -> 100ms
// instead of 100ms+1ns).
func graphDurationFromSeconds(sec float32) time.Duration {
	f := float64(sec)
	if sec <= 0 || math.IsNaN(f) || math.IsInf(f, 0) {
		return 0
	}
	if dec, err := strconv.ParseFloat(strconv.FormatFloat(f, 'g', -1, 32), 64); err == nil {
		f = dec
	}
	ns := f * float64(time.Second)
	if ns >= float64(math.MaxInt64/2) {
		return time.Duration(math.MaxInt64 / 2)
	}
	return time.Duration(math.Round(ns))
}
