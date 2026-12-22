# Agent Note: Humanoid bone maps name shoulders, toes, fingers, jaw and eyes, and one-bone chains get a rest correction

Status: implemented

## Problem

The humanoid profile had the 17 body and limb roles only, so clavicles, toes, fingers, the jaw and eyes stayed at rest unless both bone maps named them as custom chains with names every pipeline had to agree on (#4236). Kiln mapped clavicles that way, and a one-bone chain was driven with the identity rest correction: a clavicle resting 20 degrees higher on the destination kept that offset through the whole clip, so a shrug came out tilted.

## Decision

- `HumanoidBones` (`pkg/anim3d/bonemap.go`) lists 55 roles with Unity Humanoid and VRM names: `UpperChest` between `Chest` and `Neck`, `{Left,Right}Shoulder` under `UpperChest` with the upper arms under them, `{Left,Right}Toes` under the feet, `Jaw` and `{Left,Right}Eye` under `Head`, and `{Left,Right}{Thumb,Index,Middle,Ring,Little}{Proximal,Intermediate,Distal}` under the hands. Parents follow the real skeleton; the old roles keep their relative order, so earlier roles still win a bone in `GuessBoneMap`.
- `HumanoidOptionalBones` names the 38 new roles. `GuessBoneMap` maps them when a rig has them but never reports them missing, so its `missing` result is the same 17-role report callers already print.
- `parseBoneName` drops the prefixes of Rigify deform bones (`DEF-`), VRoid's VRM bones (`J_Bip_`, `J_Adj_`, then `L_`, `R_` or `C_`) and MetaHuman face bones (`FACIAL_`). Finger aliases are generated per finger and segment: Mixamo `handindex1`, VRoid `index1`, Unreal and Rigify `index01`, Rigify `findex01`, with `pinky` for the little finger. Shoulders alias `clavicle` and `collar`; toes alias `toebase`, `toe` and Unreal's `ball`.
- Retarget's aim rule stays "the next mapped role down the line of first children", with one humanoid table on top: `humanoidBranchRoles` (the jaw, eyes and every proximal finger but the middle) never become a parent's first child. Without it the head would aim at the jaw and the hand at the thumb, whose offsets vary between rigs far more than the bones' own direction. A role with no aim inherits the correction of its nearest mapped ancestor, not only its direct parent, because optional roles such as `UpperChest` and the shoulders now sit between mapped roles and are usually unmapped.
- `chainDrives` (`pkg/anim3d/retarget.go`) gives a one-bone chain a direction from the rig: `restAim` returns the direction to the bone's farthest child bone, counting only joints the rig addresses as bones, so a prop or socket node parented to a clavicle cannot steer its aim. A one-bone destination chain is corrected from that direction to the source's first bone (its first segment, or its own `restAim` for a one-bone source); a one-bone source chain corrects every destination segment toward its `restAim`. Without a child on either side the correction stays the identity.

## Alternatives considered

- **Keep the 17 roles and let pipelines agree on chain names** — the issue's status quo and needs no format change, but every exporter and importer must agree on names such as `LeftClavicle`; Unity, VRM and Unreal already define these as roles.
- **Report optional roles missing too** — truthful, but a rig without fingers would print 30 finger warnings and bury a missing foot; callers can diff `HumanoidOptionalBones` against `Bones` when they want the full list.
- **Order the fingers Middle-first instead of a branch table** — needs no extra table, but it cannot fix the head, whose children are all face bones, and it breaks the Unity order readers expect.
- **Aim leaf roles (head, toes, fingertips) at their farthest rig child too** — would correct them like one-bone chains, but a head's children differ wildly between rigs (`HeadTop_End` above, face bones in front), so a mismatch would rotate the head by tens of degrees; leaf roles keep their ancestor's correction. Chains opt in explicitly, so they take the rig child.
- **Aim one-bone chains at their farthest child node, joint or not** — the first implementation; a prop node parented to the bone (a shoulder pad, a weapon socket) is usually farther than the continuing bone and identical on both rigs, which cancels the correction.
- **Aim one-bone chains at their first rig child** — simpler, but Unreal clavicles and upper arms carry corrective and twist joints near the joint; the farthest child is the continuing bone.
- **Read sides written inside humanoid names generally** (`Bip01 L Thigh`) — rejected again as in [the bone profiles note](2026-12-11-anim3d-bone-profiles-and-chains-3875.md): it would change existing guesses. The prefix list only touches names that start with a known rig prefix.

## Consequences

- **Benefits**: retargeted mocap moves clavicles, toes, fingers, jaw and eyes on characters whose maps name them; Kiln and other pipelines can write standard role names; a one-bone chain lifts to where the source's points, matching multi-bone chains and roles. Existing 17-role maps, guesses and retargets keep their results, except that a hand with a mapped middle finger and a foot with mapped toes now aim at them instead of inheriting the forearm's or shin's correction, and a role whose parent role is unmapped (a head without a neck) inherits its nearest mapped ancestor's correction instead of none.
- **Costs and known limits**: VRM 1.0 names its thumb `Metacarpal`, `Proximal`, `Distal`, one step off Unity's, so a rig named that way maps its thumb one segment out. Mixamo's `Spine2` stays `Chest`, so `UpperChest` maps only by name. Corrections fix a bone's direction, not its twist. A one-bone chain with several far children (a head with face bones) aims at whichever is farthest. Bone maps naming the new roles are refused by earlier engine versions.

## Verification

- `pkg/anim3d/humanoid_roles_test.go`: `TestRetargetShoulderRestsApart` (clavicles resting 20 degrees apart, as the `LeftShoulder` role and as a one-bone chain, lift to within 1e-3 rad of the source; the role case fails against the 17-role profile and the chain case against the identity correction), `TestRetargetHumanoidBranchRolesDoNotAim`, `TestRetargetOneBoneChainAimsAtBonesOnly` (a skinned rig whose clavicle also carries a farther non-joint shoulder pad node).
- `pkg/anim3d/bonemap_test.go`: `TestGuessBoneMapMapsOptionalHumanoidRoles` (Mixamo, Unreal with MetaHuman face bones, Rigify, VRoid), `TestHumanoidProfileOptionalRoles`.
- `pkg/anim3d/profile_test.go`: `TestRetargetTailChainAcrossBoneCounts` gains one-bone source and destination chains at another angle than the other rig's.
