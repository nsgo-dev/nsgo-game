package anim3d

import (
	"slices"
	"testing"
)

func TestBoneMapRoundTripAndGuess(t *testing.T) {
	m, missing := GuessBoneMap([]string{"mixamorig:Hips", "mixamorig:Spine", "mixamorig:Head"})
	if m.Bones["Hips"] == "" {
		t.Fatal("hips not mapped")
	}
	if len(missing) == 0 {
		t.Fatal("expected missing bones")
	}
	b, e := EncodeBoneMap(m)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = DecodeBoneMap(b); e != nil {
		t.Fatal(e)
	}
}

func TestGuessBoneMapKeepsSidesAndPrefersExactNames(t *testing.T) {
	names := []string{"mixamorig:RightHand", "mixamorig:LeftHandIndex1", "mixamorig:LeftHand", "mixamorig:Spine2", "mixamorig:Spine1", "mixamorig:Spine", "upperarm_r", "upperarm_l", "Foot.R", "Foot.L"}
	m, missing := GuessBoneMap(names)
	want := map[string]string{
		"LeftHand":      "mixamorig:LeftHand",
		"RightHand":     "mixamorig:RightHand",
		"Spine":         "mixamorig:Spine",
		"LeftUpperArm":  "upperarm_l",
		"RightUpperArm": "upperarm_r",
		"LeftFoot":      "Foot.L",
		"RightFoot":     "Foot.R",
	}
	for role, bone := range want {
		if m.Bones[role] != bone {
			t.Errorf("Bones[%s] = %q, want %q", role, m.Bones[role], bone)
		}
	}
	for _, r := range missing {
		if _, ok := want[r]; ok {
			t.Errorf("%s reported missing", r)
		}
	}
	// A right-side bone never fills a left role, even when it is the only hand.
	if m, _ := GuessBoneMap([]string{"RightHand"}); m.Bones["LeftHand"] != "" {
		t.Fatalf("LeftHand mapped to %q", m.Bones["LeftHand"])
	}
}

func TestGuessBoneMapMapsMixamoAndGameStyleRigs(t *testing.T) {
	cases := []struct {
		name  string
		bones []string
		want  map[string]string
	}{
		{
			name: "mixamo",
			bones: []string{
				"mixamorig:Hips", "mixamorig:Spine", "mixamorig:Spine1", "mixamorig:Spine2", "mixamorig:Neck", "mixamorig:Head", "mixamorig:HeadTop_End",
				"mixamorig:LeftShoulder", "mixamorig:LeftArm", "mixamorig:LeftForeArm", "mixamorig:LeftHand", "mixamorig:LeftHandIndex1",
				"mixamorig:RightShoulder", "mixamorig:RightArm", "mixamorig:RightForeArm", "mixamorig:RightHand",
				"mixamorig:LeftUpLeg", "mixamorig:LeftLeg", "mixamorig:LeftFoot", "mixamorig:LeftToeBase",
				"mixamorig:RightUpLeg", "mixamorig:RightLeg", "mixamorig:RightFoot", "mixamorig:RightToeBase",
			},
			want: map[string]string{
				"Hips": "mixamorig:Hips", "Spine": "mixamorig:Spine", "Chest": "mixamorig:Spine2", "Neck": "mixamorig:Neck", "Head": "mixamorig:Head",
				"LeftUpperArm": "mixamorig:LeftArm", "LeftLowerArm": "mixamorig:LeftForeArm", "LeftHand": "mixamorig:LeftHand",
				"RightUpperArm": "mixamorig:RightArm", "RightLowerArm": "mixamorig:RightForeArm", "RightHand": "mixamorig:RightHand",
				"LeftUpperLeg": "mixamorig:LeftUpLeg", "LeftLowerLeg": "mixamorig:LeftLeg", "LeftFoot": "mixamorig:LeftFoot",
				"RightUpperLeg": "mixamorig:RightUpLeg", "RightLowerLeg": "mixamorig:RightLeg", "RightFoot": "mixamorig:RightFoot",
			},
		},
		{
			name: "game style",
			bones: []string{
				"root", "pelvis", "spine_01", "spine_02", "spine_03", "neck_01", "head",
				"clavicle_l", "upperarm_l", "forearm_l", "hand_l", "clavicle_r", "upperarm_r", "lowerarm_r", "hand_r",
				"thigh_l", "shin_l", "foot_l", "thigh_r", "calf_r", "foot_r",
			},
			want: map[string]string{
				"Hips": "pelvis", "Spine": "spine_01", "Chest": "spine_03", "Neck": "neck_01", "Head": "head",
				"LeftUpperArm": "upperarm_l", "LeftLowerArm": "forearm_l", "LeftHand": "hand_l",
				"RightUpperArm": "upperarm_r", "RightLowerArm": "lowerarm_r", "RightHand": "hand_r",
				"LeftUpperLeg": "thigh_l", "LeftLowerLeg": "shin_l", "LeftFoot": "foot_l",
				"RightUpperLeg": "thigh_r", "RightLowerLeg": "calf_r", "RightFoot": "foot_r",
			},
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			m, missing := GuessBoneMap(c.bones)
			if len(missing) != 0 {
				t.Errorf("missing roles %v", missing)
			}
			for _, role := range HumanoidBones {
				if m.Bones[role] != c.want[role] {
					t.Errorf("Bones[%s] = %q, want %q", role, m.Bones[role], c.want[role])
				}
			}
			if err := m.Validate(); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestGuessBoneMapAliasesNeverReuseABone(t *testing.T) {
	// Spine takes spine1 by containment, so Chest must not take it again through its spine1 alias.
	m, missing := GuessBoneMap([]string{"Hips", "Spine1"})
	if m.Bones["Spine"] != "Spine1" || m.Bones["Chest"] != "" {
		t.Fatalf("Spine = %q, Chest = %q; want Spine1 and unmapped", m.Bones["Spine"], m.Bones["Chest"])
	}
	if err := m.Validate(); err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(missing, "Chest") {
		t.Fatalf("missing = %v, want Chest", missing)
	}
	// Exact and contained role names still win over aliases.
	m, _ = GuessBoneMap([]string{"pelvis", "Hips", "LeftUpperLeg", "LeftUpLeg"})
	if m.Bones["Hips"] != "Hips" || m.Bones["LeftUpperLeg"] != "LeftUpperLeg" {
		t.Fatalf("Hips = %q, LeftUpperLeg = %q", m.Bones["Hips"], m.Bones["LeftUpperLeg"])
	}
}
