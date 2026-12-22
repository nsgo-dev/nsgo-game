package anim3d

import (
	"bytes"
	"errors"
	"io"
	"maps"
	"slices"
	"sort"
	"strconv"
	"strings"
	"unicode"

	"github.com/nsgo-dev/nsgo-game/internal/yamlzero"
	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"go.yaml.in/yaml/v3"
)

// fixBoneMap is the fix a bone map load error gets when no more specific one applies.
const fixBoneMap = "write the bone map as YAML with type: boneMap, version: 1, a profile and bones mapping roles to the model's bone names"

// HumanoidBones names the roles of the built-in humanoid profile, each after its parent, with Unity Humanoid's and VRM's names: the body from Hips to Head with an optional UpperChest between Chest and Neck, each arm from the shoulder (clavicle, hanging from UpperChest) to the hand, each leg from the upper leg to the toes, the jaw and eyes under Head, and three bones per finger, proximal to distal, under each hand. The roles in HumanoidOptionalBones are ones many rigs lack.
var HumanoidBones = []string{"Hips", "Spine", "Chest", "UpperChest", "Neck", "Head",
	"LeftShoulder", "LeftUpperArm", "LeftLowerArm", "LeftHand",
	"RightShoulder", "RightUpperArm", "RightLowerArm", "RightHand",
	"LeftUpperLeg", "LeftLowerLeg", "LeftFoot", "LeftToes",
	"RightUpperLeg", "RightLowerLeg", "RightFoot", "RightToes",
	"Jaw", "LeftEye", "RightEye",
	"LeftThumbProximal", "LeftThumbIntermediate", "LeftThumbDistal",
	"LeftIndexProximal", "LeftIndexIntermediate", "LeftIndexDistal",
	"LeftMiddleProximal", "LeftMiddleIntermediate", "LeftMiddleDistal",
	"LeftRingProximal", "LeftRingIntermediate", "LeftRingDistal",
	"LeftLittleProximal", "LeftLittleIntermediate", "LeftLittleDistal",
	"RightThumbProximal", "RightThumbIntermediate", "RightThumbDistal",
	"RightIndexProximal", "RightIndexIntermediate", "RightIndexDistal",
	"RightMiddleProximal", "RightMiddleIntermediate", "RightMiddleDistal",
	"RightRingProximal", "RightRingIntermediate", "RightRingDistal",
	"RightLittleProximal", "RightLittleIntermediate", "RightLittleDistal"}

// HumanoidOptionalBones names the humanoid roles many rigs lack: UpperChest, the shoulders, toes, jaw, eyes and fingers. GuessBoneMap leaves them out of the roles it reports missing.
var HumanoidOptionalBones = slices.DeleteFunc(slices.Clone(HumanoidBones), func(r string) bool { return slices.Contains(humanoidCoreBones, r) })

// humanoidCoreBones are the humanoid roles nearly every rig has, which GuessBoneMap reports when it cannot map them.
var humanoidCoreBones = []string{"Hips", "Spine", "Chest", "Neck", "Head", "LeftUpperArm", "LeftLowerArm", "LeftHand", "RightUpperArm", "RightLowerArm", "RightHand", "LeftUpperLeg", "LeftLowerLeg", "LeftFoot", "RightUpperLeg", "RightLowerLeg", "RightFoot"}

// humanoidBranchRoles are the humanoid roles that branch off their parent's line rather than continue it, so Retarget never aims the parent at them: the jaw and eyes under Head, and every finger but the middle one under each hand, which aims along the middle finger.
var humanoidBranchRoles = map[string]bool{
	"Jaw": true, "LeftEye": true, "RightEye": true,
	"LeftThumbProximal": true, "LeftIndexProximal": true, "LeftRingProximal": true, "LeftLittleProximal": true,
	"RightThumbProximal": true, "RightIndexProximal": true, "RightRingProximal": true, "RightLittleProximal": true,
}

// QuadrupedBones names the roles of the built-in quadruped profile, each after its parent: the spine from Hips to Head, then each front leg from the shoulder blade (hanging from Chest) to the toe and each hind leg from the upper leg (hanging from Hips) to the toe. Left and right are the animal's own; its tail is the profile's Tail chain.
var QuadrupedBones = []string{"Hips", "Spine", "Chest", "Neck", "Head",
	"FrontLeftShoulder", "FrontLeftUpperLeg", "FrontLeftLowerLeg", "FrontLeftFoot", "FrontLeftToe",
	"FrontRightShoulder", "FrontRightUpperLeg", "FrontRightLowerLeg", "FrontRightFoot", "FrontRightToe",
	"HindLeftUpperLeg", "HindLeftLowerLeg", "HindLeftFoot", "HindLeftToe",
	"HindRightUpperLeg", "HindRightLowerLeg", "HindRightFoot", "HindRightToe"}

// Built-in profile names.
const (
	ProfileHumanoid  = "humanoid"
	ProfileQuadruped = "quadruped"
)

// BoneRole is one role of a bone profile and the role it hangs from, empty for a root.
type BoneRole struct {
	Name   string `yaml:"name"`
	Parent string `yaml:"parent,omitempty"`
}

// BoneProfile is a skeleton layout that bone maps name roles of. Each role is listed after its parent, and the first role is the root whose translation Retarget carries as root motion. Chains names the chains, such as "Tail", that GuessProfileBoneMap looks for; Retarget transfers any chain both maps name, listed or not.
type BoneProfile struct {
	Name   string
	Roles  []BoneRole
	Chains []string
}

var (
	humanoidParent  = humanoidParents()
	quadrupedParent = map[string]string{
		"Spine": "Hips", "Chest": "Spine", "Neck": "Chest", "Head": "Neck",
		"FrontLeftShoulder": "Chest", "FrontLeftUpperLeg": "FrontLeftShoulder", "FrontLeftLowerLeg": "FrontLeftUpperLeg", "FrontLeftFoot": "FrontLeftLowerLeg", "FrontLeftToe": "FrontLeftFoot",
		"FrontRightShoulder": "Chest", "FrontRightUpperLeg": "FrontRightShoulder", "FrontRightLowerLeg": "FrontRightUpperLeg", "FrontRightFoot": "FrontRightLowerLeg", "FrontRightToe": "FrontRightFoot",
		"HindLeftUpperLeg": "Hips", "HindLeftLowerLeg": "HindLeftUpperLeg", "HindLeftFoot": "HindLeftLowerLeg", "HindLeftToe": "HindLeftFoot",
		"HindRightUpperLeg": "Hips", "HindRightLowerLeg": "HindRightUpperLeg", "HindRightFoot": "HindRightLowerLeg", "HindRightToe": "HindRightFoot",
	}
)

// humanoidParents returns the parent of every humanoid role but Hips.
func humanoidParents() map[string]string {
	p := map[string]string{
		"Spine": "Hips", "Chest": "Spine", "UpperChest": "Chest", "Neck": "UpperChest", "Head": "Neck",
		"Jaw": "Head", "LeftEye": "Head", "RightEye": "Head",
	}
	for _, side := range []string{"Left", "Right"} {
		p[side+"Shoulder"] = "UpperChest"
		p[side+"UpperArm"] = side + "Shoulder"
		p[side+"LowerArm"] = side + "UpperArm"
		p[side+"Hand"] = side + "LowerArm"
		p[side+"UpperLeg"] = "Hips"
		p[side+"LowerLeg"] = side + "UpperLeg"
		p[side+"Foot"] = side + "LowerLeg"
		p[side+"Toes"] = side + "Foot"
		for _, finger := range []string{"Thumb", "Index", "Middle", "Ring", "Little"} {
			parent := side + "Hand"
			for _, seg := range []string{"Proximal", "Intermediate", "Distal"} {
				p[side+finger+seg] = parent
				parent = side + finger + seg
			}
		}
	}
	return p
}

// BuiltinBoneProfile returns the built-in profile named name, ProfileHumanoid or ProfileQuadruped. Each call returns a fresh copy.
func BuiltinBoneProfile(name string) (BoneProfile, bool) {
	var names []string
	var parent map[string]string
	var chains []string
	switch name {
	case ProfileHumanoid:
		names, parent = HumanoidBones, humanoidParent
	case ProfileQuadruped:
		names, parent, chains = QuadrupedBones, quadrupedParent, []string{"Tail"}
	default:
		return BoneProfile{}, false
	}
	p := BoneProfile{Name: name, Roles: make([]BoneRole, len(names)), Chains: chains}
	for i, n := range names {
		p.Roles[i] = BoneRole{Name: n, Parent: parent[n]}
	}
	return p, true
}

// BoneMap maps the roles of a bone profile, such as "Hips" or "LeftHand" of the humanoid one, to the bone names of one model's rig, so animations authored for the profile drive the model. It is a YAML file of type boneMap and version 1.
//
// Profile names a built-in profile (ProfileHumanoid or ProfileQuadruped) or, with Roles, a custom one. Chains maps chain names such as "Tail", "LeftWing" or "LeftEar" to the model's bones from the chain's base to its tip; Retarget carries a chain onto the destination's chain of the same name whatever the two bone counts.
type BoneMap struct {
	Type    string `yaml:"type"`
	Version int    `yaml:"version"`
	Profile string `yaml:"profile"`
	// Roles defines a custom profile's roles, each after its parent; it is empty for a built-in profile.
	Roles  []BoneRole          `yaml:"roles,omitempty"`
	Bones  map[string]string   `yaml:"bones"`
	Chains map[string][]string `yaml:"chains,omitempty"`
}

// ResolveProfile returns the profile m names: its Roles under its Profile name, or the built-in profile when Roles is empty. A name that is neither built in nor given roles is an error.
func (m BoneMap) ResolveProfile() (BoneProfile, error) {
	if len(m.Roles) > 0 {
		return BoneProfile{Name: m.Profile, Roles: slices.Clone(m.Roles), Chains: slices.Sorted(maps.Keys(m.Chains))}, nil
	}
	if p, ok := BuiltinBoneProfile(m.Profile); ok {
		return p, nil
	}
	return BoneProfile{}, loaderr.Errorf("profile", "name humanoid or quadruped, or list the custom profile's roles", "anim3d: bone map profile %q is not built in and the map lists no roles", m.Profile)
}

// Validate reports an error unless the map has type boneMap and version 1, every role, chain and bone name is non-empty and no bone is named twice across roles and chains, which would both drive one joint. Custom Roles need a profile name that is not built in, unique names, each parent listed before the role, and every mapped role among them. Its errors are *loaderr.Error values naming the field at fault.
func (m BoneMap) Validate() error {
	if m.Type != "boneMap" {
		return loaderr.Errorf("type", "set type: boneMap", "anim3d: bone map requires type boneMap and version 1")
	}
	if m.Version != 1 {
		return loaderr.Errorf("version", "set version: 1", "anim3d: bone map requires type boneMap and version 1")
	}
	roles := make([]string, 0, len(m.Bones))
	for k := range m.Bones {
		roles = append(roles, k)
	}
	sort.Strings(roles)
	roleOf := make(map[string]string, len(roles))
	for _, k := range roles {
		if strings.TrimSpace(k) == "" || strings.TrimSpace(m.Bones[k]) == "" {
			return loaderr.Errorf(loaderr.Path("bones", k), "name both the role and the model's bone", "anim3d: bone map contains an empty name")
		}
		if first, dup := roleOf[m.Bones[k]]; dup {
			return loaderr.Errorf(loaderr.Path("bones", k), "map each bone to one role", "anim3d: bone map maps both %s and %s to bone %q", first, k, m.Bones[k])
		}
		roleOf[m.Bones[k]] = k
	}
	for _, c := range slices.Sorted(maps.Keys(m.Chains)) {
		if strings.TrimSpace(c) == "" || len(m.Chains[c]) == 0 {
			return loaderr.Errorf(loaderr.Path("chains", c), "name the chain and list its bones from base to tip", "anim3d: bone map chain %q is unnamed or has no bones", c)
		}
		for i, b := range m.Chains[c] {
			at := loaderr.Path("chains", c, i)
			if strings.TrimSpace(b) == "" {
				return loaderr.Errorf(at, "name the model's bone", "anim3d: bone map chain %s contains an empty name", c)
			}
			if first, dup := roleOf[b]; dup {
				return loaderr.Errorf(at, "map each bone to one role or chain", "anim3d: bone map maps both %s and chain %s to bone %q", first, c, b)
			}
			roleOf[b] = "chain " + c
		}
	}
	if len(m.Roles) == 0 {
		return nil
	}
	if _, builtin := BuiltinBoneProfile(m.Profile); builtin || strings.TrimSpace(m.Profile) == "" {
		return loaderr.Errorf("profile", "give the custom profile a name of its own, or drop roles to use the built-in one", "anim3d: bone map lists roles for profile %q, which is empty or built in", m.Profile)
	}
	seen := make(map[string]bool, len(m.Roles))
	for i, r := range m.Roles {
		at := loaderr.Path("roles", i)
		switch {
		case strings.TrimSpace(r.Name) == "":
			return loaderr.Errorf(at, "name every role", "anim3d: bone map role %d has no name", i)
		case seen[r.Name]:
			return loaderr.Errorf(at, "list each role once", "anim3d: bone map lists role %s twice", r.Name)
		case r.Parent != "" && !seen[r.Parent]:
			return loaderr.Errorf(at, "list each role after its parent", "anim3d: bone map role %s has parent %q, which no earlier role names", r.Name, r.Parent)
		}
		seen[r.Name] = true
	}
	for _, k := range roles {
		if !seen[k] {
			return loaderr.Errorf(loaderr.Path("bones", k), "map only roles the profile lists", "anim3d: bone map maps role %s, which profile %s does not list", k, m.Profile)
		}
	}
	return nil
}

// EncodeBoneMap validates m and writes it as canonical YAML with two-space indentation.
func EncodeBoneMap(m BoneMap) ([]byte, error) {
	if err := m.Validate(); err != nil {
		return nil, err
	}
	var b bytes.Buffer
	e := yaml.NewEncoder(&b)
	e.SetIndent(2)
	if err := e.Encode(yamlzero.Clean(m)); err != nil {
		return nil, err
	}
	return b.Bytes(), e.Close()
}

// DecodeBoneMap reads a bone map from YAML, refusing unknown fields and a second document, and validates it. Its errors are *loaderr.Error values with the line and field at fault.
func DecodeBoneMap(data []byte) (BoneMap, error) {
	m, err := decodeBoneMap(data)
	if err != nil {
		return m, loaderr.Locate(err, "", data, fixBoneMap)
	}
	return m, nil
}

func decodeBoneMap(data []byte) (BoneMap, error) {
	var m BoneMap
	d := yaml.NewDecoder(bytes.NewReader(data))
	d.KnownFields(true)
	if err := d.Decode(&m); err != nil {
		if errors.Is(err, io.EOF) {
			return m, loaderr.Errorf("", fixBoneMap, "anim3d: empty bone map")
		}
		return m, err
	}
	var extra yaml.Node
	if err := d.Decode(&extra); !errors.Is(err, io.EOF) {
		if err != nil {
			return m, err
		}
		return m, &loaderr.Error{Line: extra.Line, Column: extra.Column, Problem: "anim3d: unexpected second YAML document", Fix: "keep one YAML document in the bone map"}
	}
	return m, m.Validate()
}

// GuessBoneMap proposes a humanoid map from bone names such as Mixamo's ("mixamorig:LeftHand", "mixamorig:LeftUpLeg", "mixamorig:LeftHandThumb1"), Unreal's ("pelvis", "thigh_l", "clavicle_l", "ball_l", "index_01_l"), Rigify's deform bones ("DEF-shoulder.L", "DEF-f_index.01.L"), VRoid's VRM bones ("J_Bip_L_UpperArm", "J_Adj_L_FaceEye") or side-suffixed ones ("hand_l", "Hand.R"), and reports the profile's roles it could not map, sorted, leaving out HumanoidOptionalBones. A role is mapped only to a bone on the same side and never to a bone an earlier role in HumanoidBones took. A bone whose name equals the role is preferred, then the first bone whose name contains it, then the first alias in boneRoleAliases that a bone's name equals.
func GuessBoneMap(names []string) (BoneMap, []string) {
	p, _ := BuiltinBoneProfile(ProfileHumanoid)
	return GuessProfileBoneMap(p, names)
}

// GuessProfileBoneMap proposes a map for profile p from bone names as GuessBoneMap does for the humanoid profile, and reports the roles and chains it could not map, sorted, except the humanoid profile's optional roles. Outside the humanoid profile a side may also sit inside a name ("FrontLeftFoot", "front_left_foot"), and the quadruped profile knows aliases from humanoid-style names (a front leg's "upperarm", "forearm" and "hand", a hind leg's "thigh", "calf" and "foot"). Each of p's chains takes, in names order, the unmapped bones on the chain's side whose name starts with the chain's ("Tail" takes "tail_01", "tail_02"). A profile that is not built in is written into the map's Roles.
func GuessProfileBoneMap(p BoneProfile, names []string) (BoneMap, []string) {
	m := BoneMap{Type: "boneMap", Version: 1, Profile: p.Name, Bones: map[string]string{}}
	_, builtin := BuiltinBoneProfile(p.Name)
	if !builtin {
		m.Roles = slices.Clone(p.Roles)
	}
	parse, aliases := parseBoneName, boneRoleAliases
	if p.Name != ProfileHumanoid {
		parse = parseInnerSideBoneName
		if p.Name == ProfileQuadruped {
			aliases = quadrupedRoleAliases
		} else {
			aliases = nil
		}
	}
	parsed := make([]boneName, len(names))
	for i, n := range names {
		parsed[i] = parse(n)
	}
	used := make([]bool, len(names))
	var missing []string
	for _, r := range p.Roles {
		want := parse(r.Name)
		match := -1
		for i, b := range parsed {
			if used[i] || b.side != want.side || !strings.Contains(b.base, want.base) {
				continue
			}
			if b.base == want.base {
				match = i
				break
			}
			if match < 0 {
				match = i
			}
		}
		for _, alias := range aliases[want.base] {
			if match >= 0 {
				break
			}
			for i, b := range parsed {
				if !used[i] && b.side == want.side && b.base == alias {
					match = i
					break
				}
			}
		}
		switch {
		case match >= 0:
			m.Bones[r.Name] = names[match]
			used[match] = true
		case p.Name != ProfileHumanoid || slices.Contains(humanoidCoreBones, r.Name):
			missing = append(missing, r.Name)
		}
	}
	for _, c := range p.Chains {
		want := parse(c)
		var bones []string
		for i, b := range parsed {
			if !used[i] && b.side == want.side && strings.HasPrefix(b.base, want.base) {
				bones = append(bones, names[i])
				used[i] = true
			}
		}
		if len(bones) == 0 {
			missing = append(missing, c)
			continue
		}
		if m.Chains == nil {
			m.Chains = map[string][]string{}
		}
		m.Chains[c] = bones
	}
	sort.Strings(missing)
	return m, missing
}

// boneRoleAliases lists, per role base (the role without its side, lower case), the bone bases other rig conventions use for it, most specific first. An alias matches only a bone base equal to it, so "leg" names Mixamo's LeftLeg but never LeftUpLeg, and "arm" names LeftArm but never LeftForeArm. Chest prefers the topmost spine bone, the one the neck and shoulders hang from. withFingerRoleAliases adds the finger bones' aliases.
var boneRoleAliases = withFingerRoleAliases(map[string][]string{
	"hips":     {"pelvis", "hip"},
	"spine":    {"lowerback", "abdomen", "waist"},
	"chest":    {"upperchest", "spine2", "spine03", "spine02", "spine1", "upperback", "thorax", "torso"},
	"shoulder": {"clavicle", "collar", "collarbone"},
	"upperarm": {"arm", "humerus"},
	"lowerarm": {"forearm", "elbow", "radius"},
	"hand":     {"wrist"},
	"upperleg": {"upleg", "thigh", "femur", "hip"},
	"lowerleg": {"leg", "shin", "calf", "knee", "tibia"},
	"foot":     {"ankle"},
	"toes":     {"toebase", "toe", "ball", "toe0", "toe01"},
})

// withFingerRoleAliases adds to aliases the names of each finger bone, numbered from 1 at the proximal bone: Mixamo's "handindex1", VRoid's "index1", Unreal's and Rigify's "index01" and Rigify's "findex01", with "pinky" for the little finger.
func withFingerRoleAliases(aliases map[string][]string) map[string][]string {
	fingers := []struct {
		role  string
		names []string
	}{{"thumb", []string{"thumb"}}, {"index", []string{"index"}}, {"middle", []string{"middle"}}, {"ring", []string{"ring"}}, {"little", []string{"little", "pinky"}}}
	for _, f := range fingers {
		for k, seg := range []string{"proximal", "intermediate", "distal"} {
			n := strconv.Itoa(k + 1)
			var a []string
			for _, name := range f.names {
				a = append(a, "hand"+name+n, name+n, name+"0"+n, "f"+name+"0"+n)
			}
			aliases[f.role+seg] = a
		}
	}
	return aliases
}

// quadrupedRoleAliases is boneRoleAliases for the quadruped profile, keyed by role base without its side ("frontupperleg"): humanoid-style names of the legs, paws and shoulder blades.
var quadrupedRoleAliases = map[string][]string{
	"hips":          {"pelvis", "hip"},
	"chest":         {"upperchest", "spine2", "spine03", "spine02", "spine1"},
	"frontshoulder": {"shoulder", "scapula", "clavicle"},
	"frontupperleg": {"upperarm", "humerus", "arm"},
	"frontlowerleg": {"lowerarm", "forearm", "elbow"},
	"frontfoot":     {"hand", "frontpaw", "forepaw", "wrist"},
	"fronttoe":      {"finger", "fingers", "fronttoes"},
	"hindupperleg":  {"upperleg", "upleg", "thigh"},
	"hindlowerleg":  {"lowerleg", "leg", "shin", "calf"},
	"hindfoot":      {"foot", "hindpaw", "hock"},
	"hindtoe":       {"toe", "toes", "toebase", "hindtoes"},
}

// boneName is a bone or role name reduced for matching: its side ("left", "right" or "") and the rest, lower case without a namespace or separators.
type boneName struct {
	side, base string
}

// parseBoneName splits name into its side and base: "mixamorig:LeftUpLeg" is left "upleg", "hand_r" and "Hand.R" are right "hand", "Spine1" is "spine1" with no side, and a prefix in rigBonePrefixes is dropped, so "DEF-toe.L" and "J_Bip_L_ToeBase" are left "toe" and "toebase".
func parseBoneName(name string) boneName {
	if i := strings.LastIndexByte(name, ':'); i >= 0 {
		name = name[i+1:]
	}
	n := strings.ToLower(name)
	for _, p := range rigBonePrefixes {
		if strings.HasPrefix(n, p.prefix) && len(n) > len(p.prefix) {
			n = n[len(p.prefix):]
			if p.sided {
				n = strings.TrimPrefix(n, "c_")
			}
			break
		}
	}
	var b boneName
	for _, sep := range []string{"_", ".", "-", " "} {
		switch {
		case strings.HasSuffix(n, sep+"l"):
			b.side, n = "left", strings.TrimSuffix(n, sep+"l")
		case strings.HasSuffix(n, sep+"r"):
			b.side, n = "right", strings.TrimSuffix(n, sep+"r")
		case strings.HasPrefix(n, "l"+sep):
			b.side, n = "left", strings.TrimPrefix(n, "l"+sep)
		case strings.HasPrefix(n, "r"+sep):
			b.side, n = "right", strings.TrimPrefix(n, "r"+sep)
		}
		if b.side != "" {
			break
		}
	}
	if strings.ContainsAny(n, "_- .") {
		n = boneNameSepReplacer.Replace(n)
	}
	if b.side == "" {
		for _, side := range []string{"left", "right"} {
			if strings.HasPrefix(n, side) || strings.HasSuffix(n, side) {
				b.side = side
				n = strings.TrimSuffix(strings.TrimPrefix(n, side), side)
				break
			}
		}
	}
	b.base = n
	return b
}

// rigBonePrefixes are the lower-case bone name prefixes of rig conventions that parseBoneName drops: Rigify's deform bones (DEF-), VRoid's VRM body and adjustment bones (J_Bip_, J_Adj_) and MetaHuman's face bones (FACIAL_). A sided prefix is followed by L_ or R_ for a side, or C_ for the centre, which is dropped too.
var rigBonePrefixes = []struct {
	prefix string
	sided  bool
}{{"def-", false}, {"j_bip_", true}, {"j_adj_", true}, {"facial_", true}}

var boneNameSepReplacer = strings.NewReplacer("_", "", "-", "", " ", "", ".", "")

// parseInnerSideBoneName is parseBoneName that also finds a side written as a whole word inside the name: "FrontLeftFoot", "front_left_foot" and "Front.Left.Foot" are left "frontfoot".
func parseInnerSideBoneName(name string) boneName {
	b := parseBoneName(name)
	if b.side != "" {
		return b
	}
	if i := strings.LastIndexByte(name, ':'); i >= 0 {
		name = name[i+1:]
	}
	var words []string
	start := 0
	for i, r := range name {
		switch {
		case strings.ContainsRune("_-. ", r):
			words = append(words, name[start:i])
			start = i + 1
		case i > start && unicode.IsUpper(r) && unicode.IsLower(rune(name[i-1])):
			words = append(words, name[start:i])
			start = i
		}
	}
	words = append(words, name[start:])
	var base strings.Builder
	for _, w := range words {
		lw := strings.ToLower(w)
		if b.side == "" && (lw == "left" || lw == "right") {
			b.side = lw
			continue
		}
		base.WriteString(lw)
	}
	if b.side != "" {
		b.base = base.String()
	}
	return b
}
