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
				"LeftShoulder": "mixamorig:LeftShoulder", "RightShoulder": "mixamorig:RightShoulder", "LeftIndexProximal": "mixamorig:LeftHandIndex1",
				"LeftToes": "mixamorig:LeftToeBase", "RightToes": "mixamorig:RightToeBase",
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
				"LeftShoulder": "clavicle_l", "RightShoulder": "clavicle_r",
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

// TestGuessBoneMapMapsOptionalHumanoidRoles is #4236's first acceptance test: the shoulders, toes, fingers, jaw and eyes of Mixamo, Unreal, Rigify and VRoid rigs map to the humanoid profile's optional roles, and a rig without them reports only the core roles missing.
func TestGuessBoneMapMapsOptionalHumanoidRoles(t *testing.T) {
	cases := []struct {
		name  string
		bones []string
		want  map[string]string
	}{
		{
			name: "mixamo",
			bones: []string{
				"mixamorig:Hips", "mixamorig:Spine", "mixamorig:Spine1", "mixamorig:Spine2", "mixamorig:Neck", "mixamorig:Head", "mixamorig:HeadTop_End", "mixamorig:Jaw", "mixamorig:LeftEye", "mixamorig:RightEye",
				"mixamorig:LeftShoulder", "mixamorig:LeftArm", "mixamorig:LeftForeArm", "mixamorig:LeftHand",
				"mixamorig:LeftHandThumb1", "mixamorig:LeftHandThumb2", "mixamorig:LeftHandThumb3", "mixamorig:LeftHandThumb4",
				"mixamorig:LeftHandIndex1", "mixamorig:LeftHandIndex2", "mixamorig:LeftHandIndex3",
				"mixamorig:LeftHandMiddle1", "mixamorig:LeftHandMiddle2", "mixamorig:LeftHandMiddle3",
				"mixamorig:LeftHandRing1", "mixamorig:LeftHandRing2", "mixamorig:LeftHandRing3",
				"mixamorig:LeftHandPinky1", "mixamorig:LeftHandPinky2", "mixamorig:LeftHandPinky3",
				"mixamorig:LeftUpLeg", "mixamorig:LeftLeg", "mixamorig:LeftFoot", "mixamorig:LeftToeBase", "mixamorig:LeftToe_End",
			},
			want: map[string]string{
				"Head": "mixamorig:Head", "Jaw": "mixamorig:Jaw", "LeftEye": "mixamorig:LeftEye", "RightEye": "mixamorig:RightEye",
				"LeftShoulder": "mixamorig:LeftShoulder", "LeftUpperArm": "mixamorig:LeftArm", "LeftHand": "mixamorig:LeftHand",
				"LeftThumbProximal": "mixamorig:LeftHandThumb1", "LeftThumbIntermediate": "mixamorig:LeftHandThumb2", "LeftThumbDistal": "mixamorig:LeftHandThumb3",
				"LeftIndexProximal": "mixamorig:LeftHandIndex1", "LeftMiddleIntermediate": "mixamorig:LeftHandMiddle2", "LeftRingDistal": "mixamorig:LeftHandRing3",
				"LeftLittleProximal": "mixamorig:LeftHandPinky1", "LeftLittleDistal": "mixamorig:LeftHandPinky3",
				"LeftFoot": "mixamorig:LeftFoot", "LeftToes": "mixamorig:LeftToeBase",
			},
		},
		{
			name: "unreal",
			bones: []string{
				"pelvis", "spine_01", "spine_02", "spine_03", "neck_01", "head", "FACIAL_C_Jaw", "FACIAL_L_Eye", "FACIAL_R_Eye",
				"clavicle_l", "upperarm_l", "lowerarm_l", "hand_l", "thumb_01_l", "thumb_02_l", "thumb_03_l", "index_01_l", "pinky_01_l", "pinky_02_l",
				"clavicle_r", "upperarm_r", "lowerarm_r", "hand_r", "middle_01_r", "ring_03_r",
				"thigh_l", "calf_l", "foot_l", "ball_l", "thigh_r", "calf_r", "foot_r", "ball_r",
			},
			want: map[string]string{
				"Chest": "spine_03", "Head": "head", "Jaw": "FACIAL_C_Jaw", "LeftEye": "FACIAL_L_Eye", "RightEye": "FACIAL_R_Eye",
				"LeftShoulder": "clavicle_l", "RightShoulder": "clavicle_r",
				"LeftThumbProximal": "thumb_01_l", "LeftThumbIntermediate": "thumb_02_l", "LeftThumbDistal": "thumb_03_l", "LeftIndexProximal": "index_01_l",
				"LeftLittleProximal": "pinky_01_l", "LeftLittleIntermediate": "pinky_02_l", "RightMiddleProximal": "middle_01_r", "RightRingDistal": "ring_03_r",
				"LeftToes": "ball_l", "RightToes": "ball_r",
			},
		},
		{
			name: "rigify",
			bones: []string{
				"DEF-spine", "DEF-jaw", "DEF-shoulder.L", "DEF-upper_arm.L", "DEF-forearm.L", "DEF-hand.L",
				"DEF-thumb.01.L", "DEF-thumb.02.L", "DEF-f_index.01.L", "DEF-f_middle.02.L", "DEF-f_pinky.03.L",
				"DEF-thigh.L", "DEF-shin.L", "DEF-foot.L", "DEF-toe.L",
			},
			want: map[string]string{
				"Jaw": "DEF-jaw", "LeftShoulder": "DEF-shoulder.L", "LeftUpperArm": "DEF-upper_arm.L", "LeftLowerArm": "DEF-forearm.L", "LeftHand": "DEF-hand.L",
				"LeftThumbProximal": "DEF-thumb.01.L", "LeftThumbIntermediate": "DEF-thumb.02.L", "LeftIndexProximal": "DEF-f_index.01.L",
				"LeftMiddleIntermediate": "DEF-f_middle.02.L", "LeftLittleDistal": "DEF-f_pinky.03.L",
				"LeftUpperLeg": "DEF-thigh.L", "LeftLowerLeg": "DEF-shin.L", "LeftFoot": "DEF-foot.L", "LeftToes": "DEF-toe.L",
			},
		},
		{
			name: "vroid",
			bones: []string{
				"Root", "J_Bip_C_Hips", "J_Bip_C_Spine", "J_Bip_C_Chest", "J_Bip_C_UpperChest", "J_Bip_C_Neck", "J_Bip_C_Head", "J_Adj_L_FaceEye", "J_Adj_R_FaceEye",
				"J_Bip_L_Shoulder", "J_Bip_L_UpperArm", "J_Bip_L_LowerArm", "J_Bip_L_Hand",
				"J_Bip_L_Thumb1", "J_Bip_L_Thumb2", "J_Bip_L_Thumb3", "J_Bip_L_Index1", "J_Bip_L_Middle1", "J_Bip_L_Ring2", "J_Bip_L_Little3",
				"J_Bip_R_Shoulder", "J_Bip_R_UpperArm", "J_Bip_R_LowerArm", "J_Bip_R_Hand",
				"J_Bip_L_UpperLeg", "J_Bip_L_LowerLeg", "J_Bip_L_Foot", "J_Bip_L_ToeBase",
				"J_Bip_R_UpperLeg", "J_Bip_R_LowerLeg", "J_Bip_R_Foot", "J_Bip_R_ToeBase",
			},
			want: map[string]string{
				"Hips": "J_Bip_C_Hips", "Spine": "J_Bip_C_Spine", "Chest": "J_Bip_C_Chest", "UpperChest": "J_Bip_C_UpperChest", "Neck": "J_Bip_C_Neck", "Head": "J_Bip_C_Head",
				"LeftEye": "J_Adj_L_FaceEye", "RightEye": "J_Adj_R_FaceEye",
				"LeftShoulder": "J_Bip_L_Shoulder", "LeftUpperArm": "J_Bip_L_UpperArm", "LeftLowerArm": "J_Bip_L_LowerArm", "LeftHand": "J_Bip_L_Hand",
				"RightShoulder": "J_Bip_R_Shoulder", "RightUpperArm": "J_Bip_R_UpperArm", "RightLowerArm": "J_Bip_R_LowerArm", "RightHand": "J_Bip_R_Hand",
				"LeftThumbProximal": "J_Bip_L_Thumb1", "LeftThumbIntermediate": "J_Bip_L_Thumb2", "LeftThumbDistal": "J_Bip_L_Thumb3",
				"LeftIndexProximal": "J_Bip_L_Index1", "LeftMiddleProximal": "J_Bip_L_Middle1", "LeftRingIntermediate": "J_Bip_L_Ring2", "LeftLittleDistal": "J_Bip_L_Little3",
				"LeftUpperLeg": "J_Bip_L_UpperLeg", "LeftLowerLeg": "J_Bip_L_LowerLeg", "LeftFoot": "J_Bip_L_Foot", "LeftToes": "J_Bip_L_ToeBase",
				"RightUpperLeg": "J_Bip_R_UpperLeg", "RightLowerLeg": "J_Bip_R_LowerLeg", "RightFoot": "J_Bip_R_Foot", "RightToes": "J_Bip_R_ToeBase",
			},
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			m, missing := GuessBoneMap(c.bones)
			for role, bone := range c.want {
				if m.Bones[role] != bone {
					t.Errorf("Bones[%s] = %q, want %q", role, m.Bones[role], bone)
				}
			}
			for _, r := range missing {
				if slices.Contains(HumanoidOptionalBones, r) {
					t.Errorf("optional role %s reported missing", r)
				}
			}
			if err := m.Validate(); err != nil {
				t.Fatal(err)
			}
		})
	}
	// A rig with only the core bones maps no optional role and reports none missing.
	_, missing := GuessBoneMap([]string{"Hips", "Spine", "Chest", "Neck", "Head"})
	want := []string{"LeftFoot", "LeftHand", "LeftLowerArm", "LeftLowerLeg", "LeftUpperArm", "LeftUpperLeg", "RightFoot", "RightHand", "RightLowerArm", "RightLowerLeg", "RightUpperArm", "RightUpperLeg"}
	if !slices.Equal(missing, want) {
		t.Fatalf("missing = %v, want %v", missing, want)
	}
}

func TestHumanoidProfileOptionalRoles(t *testing.T) {
	p, _ := BuiltinBoneProfile(ProfileHumanoid)
	if len(p.Roles) != 55 || len(HumanoidOptionalBones) != 38 {
		t.Fatalf("%d roles, %d optional; want 55 and 38", len(p.Roles), len(HumanoidOptionalBones))
	}
	seen := map[string]bool{}
	for _, r := range p.Roles {
		if r.Parent != "" && !seen[r.Parent] {
			t.Errorf("role %s comes before its parent %s", r.Name, r.Parent)
		}
		seen[r.Name] = true
	}
	for _, r := range HumanoidOptionalBones {
		if !seen[r] {
			t.Errorf("optional role %s is not a humanoid role", r)
		}
	}
	for r := range humanoidBranchRoles {
		if !seen[r] {
			t.Errorf("branch role %s is not a humanoid role", r)
		}
	}
	m := BoneMap{Type: "boneMap", Version: 1, Profile: ProfileHumanoid, Bones: map[string]string{"UpperChest": "spine_03", "LeftShoulder": "clavicle_l", "RightLittleDistal": "pinky_03_r", "Jaw": "jaw"}}
	b, err := EncodeBoneMap(m)
	if err != nil {
		t.Fatal(err)
	}
	if back, err := DecodeBoneMap(b); err != nil || len(back.Bones) != 4 || back.Bones["RightLittleDistal"] != "pinky_03_r" {
		t.Fatalf("round trip = %+v, %v", back, err)
	}
}
