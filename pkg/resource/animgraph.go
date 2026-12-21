package resource

import (
	"fmt"
	"math"

	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
)

// AnimGraph is a text-authored 3D animation graph with layers, state machines, blend spaces, one-shots, blend/additive nodes, time modifiers, named bone masks, and optional post-animation skeleton modifiers.
type AnimGraph struct {
	Header    `yaml:",inline"`
	Name      string              `yaml:"name,omitempty"`
	Model     string              `yaml:"model"`
	Params    []AnimGraphParam    `yaml:"params,omitempty"`
	Root      AnimGraphRoot       `yaml:"root"`
	Modifiers []AnimGraphModifier `yaml:"modifiers,omitempty"`
}

// AnimGraphParam declares one parameter the game sets to drive the graph, by name and type ("float", "bool" or "trigger").
type AnimGraphParam struct {
	Name string `yaml:"name"`
	Type string `yaml:"type"`
}

// AnimGraphRoot is the graph's layers, blended in order.
type AnimGraphRoot struct {
	Layers []AnimGraphLayer `yaml:"layers"`
}

// AnimGraphLayer is one layer of the graph: exactly one pose source (machine, oneShot, clip, blend1d, blend2d, blend or add), optionally modified by timeScale/timeSeek, masked to a branch or set of bones by name, weighted, and combined with the layers below it by Mode.
type AnimGraphLayer struct {
	Name        string              `yaml:"name"`
	Machine     *AnimGraphMachine   `yaml:"machine,omitempty"`
	OneShot     *AnimGraphOneShot   `yaml:"oneShot,omitempty"`
	Clip        string              `yaml:"clip,omitempty"`
	Blend1D     *AnimGraphBlend1D   `yaml:"blend1d,omitempty"`
	Blend2D     *AnimGraphBlend2D   `yaml:"blend2d,omitempty"`
	Blend       *AnimGraphBlend     `yaml:"blend,omitempty"`
	Add         *AnimGraphAdd       `yaml:"add,omitempty"`
	Loop        *bool               `yaml:"loop,omitempty"`
	TimeScale   *AnimGraphTimeScale `yaml:"timeScale,omitempty"`
	TimeSeek    *AnimGraphTimeSeek  `yaml:"timeSeek,omitempty"`
	Mask        *AnimGraphMask      `yaml:"mask,omitempty"`
	Mode        string              `yaml:"mode,omitempty"`
	Weight      *float32            `yaml:"weight,omitempty"`
	WeightParam string              `yaml:"weightParam,omitempty"`
}

// AnimGraphMachine is a state machine that starts in Entry and moves between States along Transitions.
type AnimGraphMachine struct {
	Entry       string                `yaml:"entry"`
	States      []AnimGraphState      `yaml:"states"`
	Transitions []AnimGraphTransition `yaml:"transitions,omitempty"`
}

// AnimGraphState is one state of a machine, playing a clip, a 1D blend space, or a 2D blend space, with optional loop override, speed, timeScale and timeSeek modifiers.
type AnimGraphState struct {
	Name      string              `yaml:"name"`
	Clip      string              `yaml:"clip,omitempty"`
	Blend1D   *AnimGraphBlend1D   `yaml:"blend1d,omitempty"`
	Blend2D   *AnimGraphBlend2D   `yaml:"blend2d,omitempty"`
	Loop      *bool               `yaml:"loop,omitempty"`
	Speed     float32             `yaml:"speed,omitempty"`
	TimeScale *AnimGraphTimeScale `yaml:"timeScale,omitempty"`
	TimeSeek  *AnimGraphTimeSeek  `yaml:"timeSeek,omitempty"`
}

// AnimGraphBlend1D blends the clips of Samples by the value of the float parameter Param.
type AnimGraphBlend1D struct {
	Param   string            `yaml:"param"`
	Samples []AnimGraphSample `yaml:"samples"`
}

// AnimGraphSample places a clip at the value At of a 1D blend's parameter, with an optional normalized foot-phase offset.
type AnimGraphSample struct {
	At              float32 `yaml:"at"`
	Clip            string  `yaml:"clip"`
	FootPhaseOffset float32 `yaml:"footPhaseOffset,omitempty"`
}

// AnimGraphBlend2D blends the clips of Samples by two float parameters ParamX and ParamY.
type AnimGraphBlend2D struct {
	ParamX  string              `yaml:"paramX"`
	ParamY  string              `yaml:"paramY"`
	Samples []AnimGraphSample2D `yaml:"samples"`
}

// AnimGraphSample2D places a clip at the 2D coordinate (X, Y) of a 2D blend space, with an optional normalized foot-phase offset.
type AnimGraphSample2D struct {
	X               float32 `yaml:"x"`
	Y               float32 `yaml:"y"`
	Clip            string  `yaml:"clip"`
	FootPhaseOffset float32 `yaml:"footPhaseOffset,omitempty"`
}

// AnimGraphBlend blends between two clips A and B by Weight (in [0, 1]) or a float parameter Param.
type AnimGraphBlend struct {
	A      string   `yaml:"a"`
	B      string   `yaml:"b"`
	Param  string   `yaml:"param,omitempty"`
	Weight *float32 `yaml:"weight,omitempty"`
	Loop   *bool    `yaml:"loop,omitempty"`
}

// AnimGraphAdd applies an additive clip (optionally computed relative to the reference clip Ref at time 0) at Amount (in [0, 1]) or a float parameter Param.
type AnimGraphAdd struct {
	Clip   string   `yaml:"clip"`
	Ref    string   `yaml:"ref,omitempty"`
	Param  string   `yaml:"param,omitempty"`
	Amount *float32 `yaml:"amount,omitempty"`
	Loop   *bool    `yaml:"loop,omitempty"`
}

// AnimGraphTimeScale scales playback speed by a fixed non-negative Scale, a float parameter Param, or both multiplied together.
type AnimGraphTimeScale struct {
	Scale *float32 `yaml:"scale,omitempty"`
	Param string   `yaml:"param,omitempty"`
}

// AnimGraphTimeSeek seeks playback to a fixed non-negative Time (in seconds) or a float parameter Param.
type AnimGraphTimeSeek struct {
	Time  *float32 `yaml:"time,omitempty"`
	Param string   `yaml:"param,omitempty"`
}

// AnimGraphTransition moves a machine from From (a state name or "*" for any state) to To when its condition holds, cross-fading over XFade seconds. ExitTime, when above 0, holds the transition back until the source state has played that fraction of its clip or blend cycle since it was entered (1 is its end, above 1 counts loops); with When also set, both must hold. A transition with neither When nor ExitTime is only followed by Travel.
type AnimGraphTransition struct {
	From     string  `yaml:"from"`
	To       string  `yaml:"to"`
	When     string  `yaml:"when,omitempty"`
	ExitTime float32 `yaml:"exitTime,omitempty"`
	XFade    float32 `yaml:"xfade,omitempty"`
}

// AnimGraphOneShot plays a clip once when its fire trigger parameter is set, fading in and out over the given seconds and returning automatically when done.
type AnimGraphOneShot struct {
	Clip    string  `yaml:"clip"`
	Fire    string  `yaml:"fire"`
	FadeIn  float32 `yaml:"fadeIn,omitempty"`
	FadeOut float32 `yaml:"fadeOut,omitempty"`
}

// AnimGraphMask limits a layer to the skeleton branch rooted at Branch (at Weight) and/or explicit per-bone weights in Bones, all addressed by bone name.
type AnimGraphMask struct {
	Branch string                `yaml:"branch,omitempty"`
	Weight float32               `yaml:"weight,omitempty"`
	Bones  []AnimGraphBoneWeight `yaml:"bones,omitempty"`
}

// AnimGraphBoneWeight sets the blend weight (in [0, 1]) of one named bone in an AnimGraphMask.
type AnimGraphBoneWeight struct {
	Bone   string  `yaml:"bone"`
	Weight float32 `yaml:"weight"`
}

// AnimGraphModifier defines one post-animation skeleton modifier applied in
// declaration order after the graph's layers. Exactly one of LookAt, TwoBoneIK,
// ChainIK, FootPlacement, or SpringBones must be set.
type AnimGraphModifier struct {
	Name           string                  `yaml:"name,omitempty"`
	Influence      *float32                `yaml:"influence,omitempty"`
	InfluenceParam string                  `yaml:"influenceParam,omitempty"`
	LookAt         *AnimGraphLookAt        `yaml:"lookAt,omitempty"`
	TwoBoneIK      *AnimGraphTwoBoneIK     `yaml:"twoBoneIK,omitempty"`
	ChainIK        *AnimGraphChainIK       `yaml:"chainIK,omitempty"`
	FootPlacement  *AnimGraphFootPlacement `yaml:"footPlacement,omitempty"`
	SpringBones    *AnimGraphSpringBones   `yaml:"springBones,omitempty"`
}

// AnimGraphLookAt aims Bone's local Forward axis toward its runtime world-space
// target within MaxYaw and MaxPitch radians, optionally smoothed at Smooth (1/s).
type AnimGraphLookAt struct {
	Bone     string    `yaml:"bone"`
	Forward  []float32 `yaml:"forward,omitempty"`
	Up       []float32 `yaml:"up,omitempty"`
	MaxYaw   float32   `yaml:"maxYaw,omitempty"`
	MaxPitch float32   `yaml:"maxPitch,omitempty"`
	Smooth   float32   `yaml:"smooth,omitempty"`
}

// AnimGraphTwoBoneIK configures a two-bone inverse kinematics chain (Root -> Mid -> Tip)
// with an optional PoleBone to steer the hinge bend plane.
type AnimGraphTwoBoneIK struct {
	Root     string `yaml:"root"`
	Mid      string `yaml:"mid"`
	Tip      string `yaml:"tip"`
	PoleBone string `yaml:"poleBone,omitempty"`
}

// AnimGraphChainIK configures an arbitrary bone chain (Root .. Tip) solved by
// "fabrik" (default) or "ccd", with optional per-joint Limits.
type AnimGraphChainIK struct {
	Root       string                `yaml:"root"`
	Tip        string                `yaml:"tip"`
	Solver     string                `yaml:"solver,omitempty"`
	Iterations int                   `yaml:"iterations,omitempty"`
	Tolerance  float32               `yaml:"tolerance,omitempty"`
	Limits     []AnimGraphJointLimit `yaml:"limits,omitempty"`
}

// AnimGraphJointLimit constrains one bone's rotation relative to its rest pose
// inside a ChainIK modifier.
type AnimGraphJointLimit struct {
	Bone     string    `yaml:"bone"`
	Axis     []float32 `yaml:"axis,omitempty"`
	MinAngle float32   `yaml:"minAngle,omitempty"`
	MaxAngle float32   `yaml:"maxAngle,omitempty"`
}

// AnimGraphFootPlacement configures ground ray-cast foot placement and pelvis
// height adjustment by bone name; the Ray callback is attached at runtime.
type AnimGraphFootPlacement struct {
	Foot            string          `yaml:"foot,omitempty"`
	Feet            []AnimGraphFoot `yaml:"feet,omitempty"`
	Pelvis          string          `yaml:"pelvis,omitempty"`
	UpperLeg        string          `yaml:"upperLeg,omitempty"`
	LowerLeg        string          `yaml:"lowerLeg,omitempty"`
	PoleBone        string          `yaml:"poleBone,omitempty"`
	RayUp           float32         `yaml:"rayUp,omitempty"`
	RayDown         float32         `yaml:"rayDown,omitempty"`
	FootHeight      float32         `yaml:"footHeight,omitempty"`
	MaxPelvisOffset float32         `yaml:"maxPelvisOffset,omitempty"`
	MaxFootTilt     float32         `yaml:"maxFootTilt,omitempty"`
	Up              []float32       `yaml:"up,omitempty"`
}

// AnimGraphFoot configures one leg/foot chain inside AnimGraphFootPlacement.Feet.
type AnimGraphFoot struct {
	Foot       string  `yaml:"foot"`
	UpperLeg   string  `yaml:"upperLeg,omitempty"`
	LowerLeg   string  `yaml:"lowerLeg,omitempty"`
	PoleBone   string  `yaml:"poleBone,omitempty"`
	FootHeight float32 `yaml:"footHeight,omitempty"`
}

// AnimGraphSpringBones configures a post-animation spring-bone secondary-motion
// modifier in an AnimGraph. Chains can be authored explicitly in Chains and/or
// imported from the model's VRMC_springBone extension via FromGLTF.
type AnimGraphSpringBones struct {
	FromGLTF  bool                      `yaml:"fromGLTF,omitempty"`
	Wind      []float32                 `yaml:"wind,omitempty"`
	Chains    []AnimGraphSpringChain    `yaml:"chains,omitempty"`
	Colliders []AnimGraphSpringCollider `yaml:"colliders,omitempty"`
}

// AnimGraphSpringChain describes one secondary-motion bone chain in an AnimGraph.
// Specify either Root and Tip (with optional per-joint overrides in Joints) or
// an explicit list of at least two Joints.
type AnimGraphSpringChain struct {
	Name           string                 `yaml:"name,omitempty"`
	Root           string                 `yaml:"root,omitempty"`
	Tip            string                 `yaml:"tip,omitempty"`
	Center         string                 `yaml:"center,omitempty"`
	Stiffness      float32                `yaml:"stiffness,omitempty"`
	Drag           float32                `yaml:"drag,omitempty"`
	Gravity        []float32              `yaml:"gravity,omitempty"`
	Radius         float32                `yaml:"radius,omitempty"`
	RotationAxis   []float32              `yaml:"rotationAxis,omitempty"`
	Joints         []AnimGraphSpringJoint `yaml:"joints,omitempty"`
	ColliderGroups []string               `yaml:"colliderGroups,omitempty"`
}

// AnimGraphSpringJoint configures one joint inside AnimGraphSpringChain.Joints.
type AnimGraphSpringJoint struct {
	Bone         string    `yaml:"bone"`
	Stiffness    *float32  `yaml:"stiffness,omitempty"`
	Drag         *float32  `yaml:"drag,omitempty"`
	Gravity      []float32 `yaml:"gravity,omitempty"`
	Radius       *float32  `yaml:"radius,omitempty"`
	RotationAxis []float32 `yaml:"rotationAxis,omitempty"`
}

// AnimGraphSpringCollider attaches a sphere, capsule, or plane collider to Bone
// (or the model root when Bone is empty) inside AnimGraphSpringBones.
type AnimGraphSpringCollider struct {
	Bone    string                  `yaml:"bone,omitempty"`
	Group   string                  `yaml:"group,omitempty"`
	Sphere  *AnimGraphSpringSphere  `yaml:"sphere,omitempty"`
	Capsule *AnimGraphSpringCapsule `yaml:"capsule,omitempty"`
	Plane   *AnimGraphSpringPlane   `yaml:"plane,omitempty"`
}

// AnimGraphSpringSphere configures a sphere collider in bone local space.
type AnimGraphSpringSphere struct {
	Offset []float32 `yaml:"offset,omitempty"`
	Radius float32   `yaml:"radius"`
	Inside bool      `yaml:"inside,omitempty"`
}

// AnimGraphSpringCapsule configures a capsule collider from Offset to Tail in bone local space.
type AnimGraphSpringCapsule struct {
	Offset []float32 `yaml:"offset,omitempty"`
	Tail   []float32 `yaml:"tail,omitempty"`
	Radius float32   `yaml:"radius"`
	Inside bool      `yaml:"inside,omitempty"`
}

// AnimGraphSpringPlane configures a plane collider through Offset with outward Normal in bone local space.
type AnimGraphSpringPlane struct {
	Offset []float32 `yaml:"offset,omitempty"`
	Normal []float32 `yaml:"normal,omitempty"`
}

// Kind returns KindAnimGraph.
func (a *AnimGraph) Kind() Kind { return KindAnimGraph }

// Validate checks the header, the model path, that parameters have unique names and a type of float, bool or trigger, and that layers have unique names and exactly one pose source whose states, transitions, blends, parameters, time modifiers, masks, weights and modes are consistent, returning a *loaderr.Error naming the field at fault.
func (a *AnimGraph) Validate() error {
	if a == nil {
		return loaderr.Errorf("", "provide animgraph", "resource: nil animgraph")
	}
	if err := a.Header.validate(KindAnimGraph); err != nil {
		return err
	}
	if !validResourcePath(a.Model) {
		return loaderr.Errorf("model", "set model to the slash-separated project-relative path of a model", "resource: animgraph model path %q is invalid", a.Model)
	}
	params := make(map[string]string, len(a.Params))
	for i, p := range a.Params {
		path := fmt.Sprintf("params[%d]", i)
		if _, dup := params[p.Name]; p.Name == "" || dup {
			return loaderr.Errorf(path+".name", "give every parameter a unique non-empty name", "resource: animgraph parameter %d has an empty or duplicate name %q", i, p.Name)
		}
		switch p.Type {
		case "float", "bool", "trigger":
		default:
			return loaderr.Errorf(path+".type", "set type to float, bool or trigger", "resource: animgraph parameter %q type %q is invalid", p.Name, p.Type)
		}
		params[p.Name] = p.Type
	}
	if len(a.Root.Layers) == 0 {
		return loaderr.Errorf("root.layers", "add at least one layer", "resource: animgraph has no layers")
	}
	layers := make(map[string]bool, len(a.Root.Layers))
	for i, l := range a.Root.Layers {
		path := fmt.Sprintf("root.layers[%d]", i)
		if l.Name == "" || layers[l.Name] {
			return loaderr.Errorf(path+".name", "give every layer a unique non-empty name", "resource: animgraph layer %d has an empty or duplicate name %q", i, l.Name)
		}
		layers[l.Name] = true
		sources := 0
		if l.Machine != nil {
			sources++
		}
		if l.OneShot != nil {
			sources++
		}
		if l.Clip != "" {
			sources++
		}
		if l.Blend1D != nil {
			sources++
		}
		if l.Blend2D != nil {
			sources++
		}
		if l.Blend != nil {
			sources++
		}
		if l.Add != nil {
			sources++
		}
		if sources != 1 {
			return loaderr.Errorf(path, "give the layer exactly one of machine, oneShot, clip, blend1d, blend2d, blend or add", "resource: animgraph layer %q must have exactly one pose source", l.Name)
		}
		if l.Machine != nil {
			if err := l.Machine.validate(path+".machine", params); err != nil {
				return err
			}
		}
		if o := l.OneShot; o != nil {
			if o.Clip == "" {
				return loaderr.Errorf(path+".oneShot.clip", "set clip to the name of an animation in the model", "resource: animgraph layer %q one-shot has no clip", l.Name)
			}
			if params[o.Fire] != "trigger" {
				return loaderr.Errorf(path+".oneShot.fire", "set fire to a parameter declared with type trigger", "resource: animgraph layer %q one-shot fire %q is not a trigger parameter", l.Name, o.Fire)
			}
			if err := checkNonNegative(path+".oneShot.fadeIn", "animgraph one-shot fadeIn", o.FadeIn); err != nil {
				return err
			}
			if err := checkNonNegative(path+".oneShot.fadeOut", "animgraph one-shot fadeOut", o.FadeOut); err != nil {
				return err
			}
		}
		if l.Blend1D != nil {
			if err := l.Blend1D.validate(path+".blend1d", fmt.Sprintf("layer %q", l.Name), params); err != nil {
				return err
			}
		}
		if l.Blend2D != nil {
			if err := l.Blend2D.validate(path+".blend2d", fmt.Sprintf("layer %q", l.Name), params); err != nil {
				return err
			}
		}
		if b := l.Blend; b != nil {
			if err := b.validate(path+".blend", l.Name, params); err != nil {
				return err
			}
		}
		if ad := l.Add; ad != nil {
			if err := ad.validate(path+".add", l.Name, params); err != nil {
				return err
			}
		}
		if l.TimeScale != nil {
			if err := l.TimeScale.validate(path+".timeScale", fmt.Sprintf("layer %q", l.Name), params); err != nil {
				return err
			}
		}
		if l.TimeSeek != nil {
			if err := l.TimeSeek.validate(path+".timeSeek", fmt.Sprintf("layer %q", l.Name), params); err != nil {
				return err
			}
		}
		if m := l.Mask; m != nil {
			if m.Branch == "" && len(m.Bones) == 0 {
				return loaderr.Errorf(path+".mask.branch", "set branch to the name of the bone that roots the masked branch, or list explicit bones", "resource: animgraph layer %q mask has no branch or bones", l.Name)
			}
			if !isFinite(m.Weight) || m.Weight < 0 || m.Weight > 1 {
				return loaderr.Errorf(path+".mask.weight", "set weight to a number in [0, 1]", "resource: animgraph layer %q mask weight %v must be in [0, 1]", l.Name, m.Weight)
			}
			for j, bw := range m.Bones {
				bPath := fmt.Sprintf("%s.mask.bones[%d]", path, j)
				if bw.Bone == "" {
					return loaderr.Errorf(bPath+".bone", "set bone to a bone name in the model's skeleton", "resource: animgraph layer %q mask bone %d has no name", l.Name, j)
				}
				if !isFinite(bw.Weight) || bw.Weight < 0 || bw.Weight > 1 {
					return loaderr.Errorf(bPath+".weight", "set weight to a number in [0, 1]", "resource: animgraph layer %q mask bone %q weight %v must be in [0, 1]", l.Name, bw.Bone, bw.Weight)
				}
			}
		}
		switch l.Mode {
		case "", "override", "additive":
		default:
			return loaderr.Errorf(path+".mode", "set mode to override or additive, or omit it", "resource: animgraph layer %q mode %q is invalid", l.Name, l.Mode)
		}
		if l.Weight != nil && (!isFinite(*l.Weight) || *l.Weight < 0 || *l.Weight > 1) {
			return loaderr.Errorf(path+".weight", "set weight to a number in [0, 1]", "resource: animgraph layer %q weight %v must be in [0, 1]", l.Name, *l.Weight)
		}
		if l.WeightParam != "" && params[l.WeightParam] != "float" {
			return loaderr.Errorf(path+".weightParam", "set weightParam to a parameter declared with type float", "resource: animgraph layer %q weightParam %q is not a float parameter", l.Name, l.WeightParam)
		}
	}
	if err := validateAnimGraphModifiers(a.Modifiers, params); err != nil {
		return err
	}
	return nil
}

// validate checks that the machine's states have unique names and exactly one of a clip, blend1d or blend2d, that Entry and every transition name a state (or "*" for transition From) and give finite non-negative exitTime and xfade values, and that blends and modifiers read declared float parameters with valid values.
func (m *AnimGraphMachine) validate(path string, params map[string]string) error {
	if len(m.States) == 0 {
		return loaderr.Errorf(path+".states", "add at least one state", "resource: animgraph machine has no states")
	}
	states := make(map[string]bool, len(m.States))
	for i, st := range m.States {
		sPath := fmt.Sprintf("%s.states[%d]", path, i)
		if st.Name == "" || states[st.Name] {
			return loaderr.Errorf(sPath+".name", "give every state a unique non-empty name", "resource: animgraph state %d has an empty or duplicate name %q", i, st.Name)
		}
		states[st.Name] = true
		sources := 0
		if st.Clip != "" {
			sources++
		}
		if st.Blend1D != nil {
			sources++
		}
		if st.Blend2D != nil {
			sources++
		}
		if sources != 1 {
			return loaderr.Errorf(sPath, "give the state exactly one of clip, blend1d or blend2d", "resource: animgraph state %q must have exactly one of clip, blend1d and blend2d", st.Name)
		}
		if !isFinite(st.Speed) {
			return loaderr.Errorf(sPath+".speed", "set speed to a finite number", "resource: animgraph state %q speed %v must be finite", st.Name, st.Speed)
		}
		if st.Blend1D != nil {
			if err := st.Blend1D.validate(sPath+".blend1d", fmt.Sprintf("state %q", st.Name), params); err != nil {
				return err
			}
		}
		if st.Blend2D != nil {
			if err := st.Blend2D.validate(sPath+".blend2d", fmt.Sprintf("state %q", st.Name), params); err != nil {
				return err
			}
		}
		if st.TimeScale != nil {
			if err := st.TimeScale.validate(sPath+".timeScale", fmt.Sprintf("state %q", st.Name), params); err != nil {
				return err
			}
		}
		if st.TimeSeek != nil {
			if err := st.TimeSeek.validate(sPath+".timeSeek", fmt.Sprintf("state %q", st.Name), params); err != nil {
				return err
			}
		}
	}
	if !states[m.Entry] {
		return loaderr.Errorf(path+".entry", "set entry to the name of a state in this machine", "resource: animgraph machine entry %q is not a state", m.Entry)
	}
	for i, t := range m.Transitions {
		tPath := fmt.Sprintf("%s.transitions[%d]", path, i)
		if t.From != "*" && !states[t.From] {
			return loaderr.Errorf(tPath+".from", "set from to the name of a state in this machine, or * for any state", "resource: animgraph transition %d from %q is not a state", i, t.From)
		}
		if !states[t.To] {
			return loaderr.Errorf(tPath+".to", "set to to the name of a state in this machine", "resource: animgraph transition %d to %q is not a state", i, t.To)
		}
		if err := checkNonNegative(tPath+".exitTime", "animgraph transition exitTime", t.ExitTime); err != nil {
			return err
		}
		if err := checkNonNegative(tPath+".xfade", "animgraph transition xfade", t.XFade); err != nil {
			return err
		}
	}
	return nil
}

func (b *AnimGraphBlend1D) validate(path, owner string, params map[string]string) error {
	if params[b.Param] != "float" {
		return loaderr.Errorf(path+".param", "set param to a parameter declared with type float", "resource: animgraph %s blends by %q, which is not a float parameter", owner, b.Param)
	}
	if len(b.Samples) == 0 {
		return loaderr.Errorf(path+".samples", "add at least one sample", "resource: animgraph %s blend has no samples", owner)
	}
	for j, smp := range b.Samples {
		smpPath := fmt.Sprintf("%s.samples[%d]", path, j)
		if smp.Clip == "" {
			return loaderr.Errorf(smpPath+".clip", "set clip to the name of an animation in the model", "resource: animgraph %s sample %d has no clip", owner, j)
		}
		if !isFinite(smp.At) || (j > 0 && smp.At <= b.Samples[j-1].At) {
			return loaderr.Errorf(smpPath+".at", "give samples finite positions in increasing order", "resource: animgraph %s sample %d at %v must be finite and after the previous sample", owner, j, smp.At)
		}
		if !isFinite(smp.FootPhaseOffset) {
			return loaderr.Errorf(smpPath+".footPhaseOffset", "set footPhaseOffset to a finite number", "resource: animgraph %s sample %d footPhaseOffset %v must be finite", owner, j, smp.FootPhaseOffset)
		}
	}
	return nil
}

func (b *AnimGraphBlend2D) validate(path, owner string, params map[string]string) error {
	if params[b.ParamX] != "float" {
		return loaderr.Errorf(path+".paramX", "set paramX to a parameter declared with type float", "resource: animgraph %s blend2d paramX %q is not a float parameter", owner, b.ParamX)
	}
	if params[b.ParamY] != "float" {
		return loaderr.Errorf(path+".paramY", "set paramY to a parameter declared with type float", "resource: animgraph %s blend2d paramY %q is not a float parameter", owner, b.ParamY)
	}
	if len(b.Samples) == 0 {
		return loaderr.Errorf(path+".samples", "add at least one sample", "resource: animgraph %s blend2d has no samples", owner)
	}
	for j, smp := range b.Samples {
		smpPath := fmt.Sprintf("%s.samples[%d]", path, j)
		if smp.Clip == "" {
			return loaderr.Errorf(smpPath+".clip", "set clip to the name of an animation in the model", "resource: animgraph %s blend2d sample %d has no clip", owner, j)
		}
		if !isFinite(smp.X) {
			return loaderr.Errorf(smpPath+".x", "set x to a finite number", "resource: animgraph %s blend2d sample %d x %v must be finite", owner, j, smp.X)
		}
		if !isFinite(smp.Y) {
			return loaderr.Errorf(smpPath+".y", "set y to a finite number", "resource: animgraph %s blend2d sample %d y %v must be finite", owner, j, smp.Y)
		}
		if !isFinite(smp.FootPhaseOffset) {
			return loaderr.Errorf(smpPath+".footPhaseOffset", "set footPhaseOffset to a finite number", "resource: animgraph %s blend2d sample %d footPhaseOffset %v must be finite", owner, j, smp.FootPhaseOffset)
		}
	}
	return nil
}

func (b *AnimGraphBlend) validate(path, layerName string, params map[string]string) error {
	if b.A == "" {
		return loaderr.Errorf(path+".a", "set a to the name of an animation in the model", "resource: animgraph layer %q blend has no clip a", layerName)
	}
	if b.B == "" {
		return loaderr.Errorf(path+".b", "set b to the name of an animation in the model", "resource: animgraph layer %q blend has no clip b", layerName)
	}
	if b.Param != "" && params[b.Param] != "float" {
		return loaderr.Errorf(path+".param", "set param to a parameter declared with type float", "resource: animgraph layer %q blend param %q is not a float parameter", layerName, b.Param)
	}
	if b.Weight != nil && (!isFinite(*b.Weight) || *b.Weight < 0 || *b.Weight > 1) {
		return loaderr.Errorf(path+".weight", "set weight to a number in [0, 1]", "resource: animgraph layer %q blend weight %v must be in [0, 1]", layerName, *b.Weight)
	}
	return nil
}

func (a *AnimGraphAdd) validate(path, layerName string, params map[string]string) error {
	if a.Clip == "" {
		return loaderr.Errorf(path+".clip", "set clip to the name of an animation in the model", "resource: animgraph layer %q add has no clip", layerName)
	}
	if a.Param != "" && params[a.Param] != "float" {
		return loaderr.Errorf(path+".param", "set param to a parameter declared with type float", "resource: animgraph layer %q add param %q is not a float parameter", layerName, a.Param)
	}
	if a.Amount != nil && (!isFinite(*a.Amount) || *a.Amount < 0 || *a.Amount > 1) {
		return loaderr.Errorf(path+".amount", "set amount to a number in [0, 1]", "resource: animgraph layer %q add amount %v must be in [0, 1]", layerName, *a.Amount)
	}
	return nil
}

func (ts *AnimGraphTimeScale) validate(path, owner string, params map[string]string) error {
	if ts.Scale == nil && ts.Param == "" {
		return loaderr.Errorf(path, "set scale, param, or both on timeScale", "resource: animgraph %s timeScale sets neither scale nor param", owner)
	}
	if ts.Scale != nil {
		if err := checkNonNegative(path+".scale", "animgraph timeScale scale", *ts.Scale); err != nil {
			return err
		}
	}
	if ts.Param != "" && params[ts.Param] != "float" {
		return loaderr.Errorf(path+".param", "set param to a parameter declared with type float", "resource: animgraph %s timeScale param %q is not a float parameter", owner, ts.Param)
	}
	return nil
}

func (ts *AnimGraphTimeSeek) validate(path, owner string, params map[string]string) error {
	if ts.Time == nil && ts.Param == "" {
		return loaderr.Errorf(path, "set time, param, or both on timeSeek", "resource: animgraph %s timeSeek sets neither time nor param", owner)
	}
	if ts.Time != nil {
		if err := checkNonNegative(path+".time", "animgraph timeSeek time", *ts.Time); err != nil {
			return err
		}
	}
	if ts.Param != "" && params[ts.Param] != "float" {
		return loaderr.Errorf(path+".param", "set param to a parameter declared with type float", "resource: animgraph %s timeSeek param %q is not a float parameter", owner, ts.Param)
	}
	return nil
}

func validateAnimGraphModifiers(mods []AnimGraphModifier, params map[string]string) error {
	names := make(map[string]bool, len(mods))
	for i, m := range mods {
		path := fmt.Sprintf("modifiers[%d]", i)
		if m.Name != "" {
			if names[m.Name] {
				return loaderr.Errorf(path+".name", "give every named modifier a unique name", "resource: animgraph modifier %d has duplicate name %q", i, m.Name)
			}
			names[m.Name] = true
		}
		if m.Influence != nil && (!isFinite(*m.Influence) || *m.Influence < 0 || *m.Influence > 1) {
			return loaderr.Errorf(path+".influence", "set influence to a number in [0, 1]", "resource: animgraph modifier %d influence %v must be in [0, 1]", i, *m.Influence)
		}
		if m.InfluenceParam != "" && params[m.InfluenceParam] != "float" {
			return loaderr.Errorf(path+".influenceParam", "set influenceParam to a parameter declared with type float", "resource: animgraph modifier %d influenceParam %q is not a float parameter", i, m.InfluenceParam)
		}
		kinds := 0
		if m.LookAt != nil {
			kinds++
		}
		if m.TwoBoneIK != nil {
			kinds++
		}
		if m.ChainIK != nil {
			kinds++
		}
		if m.FootPlacement != nil {
			kinds++
		}
		if m.SpringBones != nil {
			kinds++
		}
		if kinds != 1 {
			return loaderr.Errorf(path, "give the modifier exactly one of lookAt, twoBoneIK, chainIK, footPlacement or springBones", "resource: animgraph modifier %d must set exactly one modifier kind", i)
		}
		if m.LookAt != nil {
			if err := m.LookAt.validate(path + ".lookAt"); err != nil {
				return err
			}
		}
		if m.TwoBoneIK != nil {
			if err := m.TwoBoneIK.validate(path + ".twoBoneIK"); err != nil {
				return err
			}
		}
		if m.ChainIK != nil {
			if err := m.ChainIK.validate(path + ".chainIK"); err != nil {
				return err
			}
		}
		if m.FootPlacement != nil {
			if err := m.FootPlacement.validate(path + ".footPlacement"); err != nil {
				return err
			}
		}
		if m.SpringBones != nil {
			if err := m.SpringBones.validate(path + ".springBones"); err != nil {
				return err
			}
		}
	}
	return nil
}

func validateNonZeroVec3(path, where string, v []float32) error {
	if len(v) == 0 {
		return nil
	}
	if len(v) != 3 {
		return loaderr.Errorf(path, "provide a 3-element [x, y, z] vector", "resource: %s must have 3 elements, got %d", where, len(v))
	}
	var lenSq float64
	for _, c := range v {
		if !isFinite(c) {
			return loaderr.Errorf(path, "use finite coordinates", "resource: %s contains non-finite component %v", where, c)
		}
		lenSq += float64(c) * float64(c)
	}
	if lenSq < 1e-12 {
		return loaderr.Errorf(path, "use a non-zero direction vector", "resource: %s must not be the zero vector", where)
	}
	return nil
}

func (l *AnimGraphLookAt) validate(path string) error {
	if l.Bone == "" {
		return loaderr.Errorf(path+".bone", "set bone to a bone name in the model's skeleton", "resource: animgraph lookAt has no bone")
	}
	if err := validateNonZeroVec3(path+".forward", "animgraph lookAt forward", l.Forward); err != nil {
		return err
	}
	if err := validateNonZeroVec3(path+".up", "animgraph lookAt up", l.Up); err != nil {
		return err
	}
	if !isFinite(l.MaxYaw) || l.MaxYaw < 0 || float64(l.MaxYaw) > math.Pi+1e-5 {
		return loaderr.Errorf(path+".maxYaw", "set maxYaw to a number in [0, pi]", "resource: animgraph lookAt maxYaw %v must be in [0, pi]", l.MaxYaw)
	}
	if !isFinite(l.MaxPitch) || l.MaxPitch < 0 || float64(l.MaxPitch) > math.Pi/2+1e-5 {
		return loaderr.Errorf(path+".maxPitch", "set maxPitch to a number in [0, pi/2]", "resource: animgraph lookAt maxPitch %v must be in [0, pi/2]", l.MaxPitch)
	}
	if err := checkNonNegative(path+".smooth", "animgraph lookAt smooth", l.Smooth); err != nil {
		return err
	}
	return nil
}

func (ik *AnimGraphTwoBoneIK) validate(path string) error {
	if ik.Root == "" {
		return loaderr.Errorf(path+".root", "set root to a bone name in the model's skeleton", "resource: animgraph twoBoneIK has no root bone")
	}
	if ik.Mid == "" {
		return loaderr.Errorf(path+".mid", "set mid to a bone name in the model's skeleton", "resource: animgraph twoBoneIK has no mid bone")
	}
	if ik.Tip == "" {
		return loaderr.Errorf(path+".tip", "set tip to a bone name in the model's skeleton", "resource: animgraph twoBoneIK has no tip bone")
	}
	return nil
}

func (c *AnimGraphChainIK) validate(path string) error {
	if c.Root == "" {
		return loaderr.Errorf(path+".root", "set root to a bone name in the model's skeleton", "resource: animgraph chainIK has no root bone")
	}
	if c.Tip == "" {
		return loaderr.Errorf(path+".tip", "set tip to a bone name in the model's skeleton", "resource: animgraph chainIK has no tip bone")
	}
	switch c.Solver {
	case "", "fabrik", "ccd":
	default:
		return loaderr.Errorf(path+".solver", "set solver to fabrik or ccd, or omit it", "resource: animgraph chainIK solver %q is invalid", c.Solver)
	}
	if c.Iterations < 0 {
		return loaderr.Errorf(path+".iterations", "set iterations to a non-negative integer", "resource: animgraph chainIK iterations %d must be non-negative", c.Iterations)
	}
	if err := checkNonNegative(path+".tolerance", "animgraph chainIK tolerance", c.Tolerance); err != nil {
		return err
	}
	for i, lim := range c.Limits {
		lPath := fmt.Sprintf("%s.limits[%d]", path, i)
		if lim.Bone == "" {
			return loaderr.Errorf(lPath+".bone", "set bone to a bone name in the chain", "resource: animgraph chainIK limit %d has no bone", i)
		}
		if err := validateNonZeroVec3(lPath+".axis", "animgraph chainIK limit axis", lim.Axis); err != nil {
			return err
		}
		if !isFinite(lim.MinAngle) || float64(lim.MinAngle) < -math.Pi-1e-5 || float64(lim.MinAngle) > math.Pi+1e-5 {
			return loaderr.Errorf(lPath+".minAngle", "set minAngle to a number in [-pi, pi]", "resource: animgraph chainIK limit %q minAngle %v must be in [-pi, pi]", lim.Bone, lim.MinAngle)
		}
		if !isFinite(lim.MaxAngle) || float64(lim.MaxAngle) < -math.Pi-1e-5 || float64(lim.MaxAngle) > math.Pi+1e-5 {
			return loaderr.Errorf(lPath+".maxAngle", "set maxAngle to a number in [-pi, pi]", "resource: animgraph chainIK limit %q maxAngle %v must be in [-pi, pi]", lim.Bone, lim.MaxAngle)
		}
		if lim.MinAngle > lim.MaxAngle {
			return loaderr.Errorf(lPath+".minAngle", "set minAngle <= maxAngle", "resource: animgraph chainIK limit %q minAngle %v exceeds maxAngle %v", lim.Bone, lim.MinAngle, lim.MaxAngle)
		}
	}
	return nil
}

func (fp *AnimGraphFootPlacement) validate(path string) error {
	if fp.Foot == "" && len(fp.Feet) == 0 {
		return loaderr.Errorf(path+".foot", "set foot or list entries in feet", "resource: animgraph footPlacement has no foot or feet")
	}
	for i, f := range fp.Feet {
		fPath := fmt.Sprintf("%s.feet[%d]", path, i)
		if f.Foot == "" {
			return loaderr.Errorf(fPath+".foot", "set foot to a bone name in the model's skeleton", "resource: animgraph footPlacement foot %d has no bone name", i)
		}
		if !isFinite(f.FootHeight) {
			return loaderr.Errorf(fPath+".footHeight", "set footHeight to a finite number", "resource: animgraph footPlacement foot %q footHeight %v must be finite", f.Foot, f.FootHeight)
		}
	}
	if err := checkNonNegative(path+".rayUp", "animgraph footPlacement rayUp", fp.RayUp); err != nil {
		return err
	}
	if err := checkNonNegative(path+".rayDown", "animgraph footPlacement rayDown", fp.RayDown); err != nil {
		return err
	}
	if !isFinite(fp.FootHeight) {
		return loaderr.Errorf(path+".footHeight", "set footHeight to a finite number", "resource: animgraph footPlacement footHeight %v must be finite", fp.FootHeight)
	}
	if err := checkNonNegative(path+".maxPelvisOffset", "animgraph footPlacement maxPelvisOffset", fp.MaxPelvisOffset); err != nil {
		return err
	}
	if !isFinite(fp.MaxFootTilt) || fp.MaxFootTilt < 0 || float64(fp.MaxFootTilt) > math.Pi/2+1e-5 {
		return loaderr.Errorf(path+".maxFootTilt", "set maxFootTilt to a number in [0, pi/2]", "resource: animgraph footPlacement maxFootTilt %v must be in [0, pi/2]", fp.MaxFootTilt)
	}
	if err := validateNonZeroVec3(path+".up", "animgraph footPlacement up", fp.Up); err != nil {
		return err
	}
	return nil
}

func validateFiniteVec3(path, where string, v []float32) error {
	if len(v) == 0 {
		return nil
	}
	if len(v) != 3 {
		return loaderr.Errorf(path, "provide a 3-element [x, y, z] vector", "resource: %s must have 3 elements, got %d", where, len(v))
	}
	for _, c := range v {
		if !isFinite(c) {
			return loaderr.Errorf(path, "use finite coordinates", "resource: %s contains non-finite component %v", where, c)
		}
	}
	return nil
}

func (sb *AnimGraphSpringBones) validate(path string) error {
	if !sb.FromGLTF && len(sb.Chains) == 0 {
		return loaderr.Errorf(path+".chains", "list at least one chain or set fromGLTF: true", "resource: animgraph springBones has no chains and fromGLTF is false")
	}
	if err := validateFiniteVec3(path+".wind", "animgraph springBones wind", sb.Wind); err != nil {
		return err
	}
	for i, ch := range sb.Chains {
		cPath := fmt.Sprintf("%s.chains[%d]", path, i)
		hasRootTip := ch.Root != "" || ch.Tip != ""
		if hasRootTip {
			if ch.Root == "" {
				return loaderr.Errorf(cPath+".root", "set root to a bone name in the model's skeleton", "resource: animgraph springBones chain %d has tip without root", i)
			}
			if ch.Tip == "" {
				return loaderr.Errorf(cPath+".tip", "set tip to a bone name in the model's skeleton", "resource: animgraph springBones chain %d has root without tip", i)
			}
		} else if len(ch.Joints) < 2 {
			return loaderr.Errorf(cPath+".joints", "set root and tip or list at least two joints", "resource: animgraph springBones chain %d must specify root/tip or at least two joints", i)
		}
		if err := checkNonNegative(cPath+".stiffness", "animgraph springBones stiffness", ch.Stiffness); err != nil {
			return err
		}
		if !isFinite(ch.Drag) || ch.Drag < 0 || ch.Drag > 1 {
			return loaderr.Errorf(cPath+".drag", "set drag to a number in [0, 1]", "resource: animgraph springBones chain %d drag %v must be in [0, 1]", i, ch.Drag)
		}
		if err := validateFiniteVec3(cPath+".gravity", "animgraph springBones gravity", ch.Gravity); err != nil {
			return err
		}
		if err := checkNonNegative(cPath+".radius", "animgraph springBones radius", ch.Radius); err != nil {
			return err
		}
		if err := validateNonZeroVec3(cPath+".rotationAxis", "animgraph springBones rotationAxis", ch.RotationAxis); err != nil {
			return err
		}
		for j, jt := range ch.Joints {
			jPath := fmt.Sprintf("%s.joints[%d]", cPath, j)
			if jt.Bone == "" {
				return loaderr.Errorf(jPath+".bone", "set bone to a bone name in the model's skeleton", "resource: animgraph springBones chain %d joint %d has no bone", i, j)
			}
			if jt.Stiffness != nil {
				if err := checkNonNegative(jPath+".stiffness", "animgraph springBones joint stiffness", *jt.Stiffness); err != nil {
					return err
				}
			}
			if jt.Drag != nil && (!isFinite(*jt.Drag) || *jt.Drag < 0 || *jt.Drag > 1) {
				return loaderr.Errorf(jPath+".drag", "set drag to a number in [0, 1]", "resource: animgraph springBones chain %d joint %q drag %v must be in [0, 1]", i, jt.Bone, *jt.Drag)
			}
			if err := validateFiniteVec3(jPath+".gravity", "animgraph springBones joint gravity", jt.Gravity); err != nil {
				return err
			}
			if jt.Radius != nil {
				if err := checkNonNegative(jPath+".radius", "animgraph springBones joint radius", *jt.Radius); err != nil {
					return err
				}
			}
			if err := validateNonZeroVec3(jPath+".rotationAxis", "animgraph springBones joint rotationAxis", jt.RotationAxis); err != nil {
				return err
			}
		}
	}
	for i, col := range sb.Colliders {
		cPath := fmt.Sprintf("%s.colliders[%d]", path, i)
		kinds := 0
		if col.Sphere != nil {
			kinds++
		}
		if col.Capsule != nil {
			kinds++
		}
		if col.Plane != nil {
			kinds++
		}
		if kinds != 1 {
			return loaderr.Errorf(cPath, "set exactly one of sphere, capsule or plane on the collider", "resource: animgraph springBones collider %d must set exactly one shape", i)
		}
		if col.Sphere != nil {
			if err := validateFiniteVec3(cPath+".sphere.offset", "animgraph springBones sphere offset", col.Sphere.Offset); err != nil {
				return err
			}
			if err := checkNonNegative(cPath+".sphere.radius", "animgraph springBones sphere radius", col.Sphere.Radius); err != nil {
				return err
			}
		}
		if col.Capsule != nil {
			if err := validateFiniteVec3(cPath+".capsule.offset", "animgraph springBones capsule offset", col.Capsule.Offset); err != nil {
				return err
			}
			if err := validateFiniteVec3(cPath+".capsule.tail", "animgraph springBones capsule tail", col.Capsule.Tail); err != nil {
				return err
			}
			if err := checkNonNegative(cPath+".capsule.radius", "animgraph springBones capsule radius", col.Capsule.Radius); err != nil {
				return err
			}
		}
		if col.Plane != nil {
			if err := validateFiniteVec3(cPath+".plane.offset", "animgraph springBones plane offset", col.Plane.Offset); err != nil {
				return err
			}
			if err := validateNonZeroVec3(cPath+".plane.normal", "animgraph springBones plane normal", col.Plane.Normal); err != nil {
				return err
			}
		}
	}
	return nil
}
