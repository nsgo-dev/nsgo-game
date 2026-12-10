package anim3d

import (
	"bytes"
	"errors"
	"io"
	"sort"
	"strings"

	"github.com/nsgo-dev/game/internal/yamlzero"
	"github.com/nsgo-dev/game/pkg/loaderr"
	"go.yaml.in/yaml/v3"
)

// fixBoneMap is the fix a bone map load error gets when no more specific one applies.
const fixBoneMap = "write the bone map as YAML with type: boneMap, version: 1, a profile and bones mapping roles to the model's bone names"

// HumanoidBones names the standard humanoid profile.
var HumanoidBones = []string{"Hips", "Spine", "Chest", "Neck", "Head", "LeftUpperArm", "LeftLowerArm", "LeftHand", "RightUpperArm", "RightLowerArm", "RightHand", "LeftUpperLeg", "LeftLowerLeg", "LeftFoot", "RightUpperLeg", "RightLowerLeg", "RightFoot"}

// BoneMap maps the bones of a humanoid profile, by role name such as "Hips" or "LeftHand", to the bone names of one model's rig, so animations authored for the profile drive the model. It is a YAML file of type boneMap and version 1.
type BoneMap struct {
	Type    string            `yaml:"type"`
	Version int               `yaml:"version"`
	Profile string            `yaml:"profile"`
	Bones   map[string]string `yaml:"bones"`
}

// Validate reports an error unless the map has type boneMap and version 1, every role and bone name is non-empty and no two roles name the same bone, which would both drive one joint. Its errors are *loaderr.Error values naming the field at fault.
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

// GuessBoneMap proposes a humanoid map from bone names such as Mixamo's ("mixamorig:LeftHand", "mixamorig:LeftUpLeg"), game-style ones ("pelvis", "thigh_l", "calf_r", "forearm_l") or side-suffixed ones ("hand_l", "Hand.R"), and reports the profile's roles it could not map, sorted. A role is mapped only to a bone on the same side and never to a bone an earlier role in HumanoidBones took. A bone whose name equals the role is preferred, then the first bone whose name contains it, then the first alias in boneRoleAliases that a bone's name equals.
func GuessBoneMap(names []string) (BoneMap, []string) {
	m := BoneMap{Type: "boneMap", Version: 1, Profile: "humanoid", Bones: map[string]string{}}
	parsed := make([]boneName, len(names))
	for i, n := range names {
		parsed[i] = parseBoneName(n)
	}
	used := make([]bool, len(names))
	for _, role := range HumanoidBones {
		want := parseBoneName(role)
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
		for _, alias := range boneRoleAliases[want.base] {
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
		if match >= 0 {
			m.Bones[role] = names[match]
			used[match] = true
		}
	}
	var missing []string
	for _, r := range HumanoidBones {
		if m.Bones[r] == "" {
			missing = append(missing, r)
		}
	}
	sort.Strings(missing)
	return m, missing
}

// boneRoleAliases lists, per role base (the role without its side, lower case), the bone bases other rig conventions use for it, most specific first. An alias matches only a bone base equal to it, so "leg" names Mixamo's LeftLeg but never LeftUpLeg, and "arm" names LeftArm but never LeftForeArm. Chest prefers the topmost spine bone, the one the neck and shoulders hang from.
var boneRoleAliases = map[string][]string{
	"hips":     {"pelvis", "hip"},
	"chest":    {"upperchest", "spine2", "spine03", "spine02", "spine1"},
	"upperarm": {"arm"},
	"lowerarm": {"forearm", "elbow"},
	"upperleg": {"upleg", "thigh"},
	"lowerleg": {"leg", "shin", "calf", "knee"},
}

// boneName is a bone or role name reduced for matching: its side ("left", "right" or "") and the rest, lower case without a namespace or separators.
type boneName struct {
	side, base string
}

// parseBoneName splits name into its side and base: "mixamorig:LeftUpLeg" is left "upleg", "hand_r" and "Hand.R" are right "hand", and "Spine1" is "spine1" with no side.
func parseBoneName(name string) boneName {
	if i := strings.LastIndexByte(name, ':'); i >= 0 {
		name = name[i+1:]
	}
	n := strings.ToLower(name)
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

var boneNameSepReplacer = strings.NewReplacer("_", "", "-", "", " ", "", ".", "")
