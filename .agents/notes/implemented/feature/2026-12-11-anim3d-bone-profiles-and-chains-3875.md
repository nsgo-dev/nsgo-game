# Agent Note: Bone maps name quadruped and custom profiles, and retarget chains

Status: implemented

## Problem

Retargeting knew one profile. `GuessBoneMap` always wrote `profile: humanoid`, `Retarget` refused any other profile, and the parent and aim tables behind its rest correction were humanoid-only. A clip for one quadruped could not drive another, and tails, wings and ears never transferred, even between two humanoids that both had a tail (#3875). Kiln's quadruped autorig had to invent bone names that mapped only its spine.

## Decision

- `BoneProfile` (`pkg/anim3d/bonemap.go`) is a role list with parents, parents first, plus chain names to guess. The first role is the root that carries root motion, which keeps Hips' behaviour for both built-in profiles without a separate field.
- `BuiltinBoneProfile` returns `humanoid` and `quadruped` as fresh copies. The quadruped roles are Hips to Head, `Front{Left,Right}{Shoulder,UpperLeg,LowerLeg,Foot,Toe}` and `Hind{Left,Right}{UpperLeg,LowerLeg,Foot,Toe}`, with the tail as the `Tail` chain; the names match Kiln's autorig so its rigs map by exact name.
- A custom profile lives in the bone map itself (`roles:`), so a `.bonemap.yaml` stays self-describing. Validate refuses roles under a built-in name, a parent after its role and a mapped role the list lacks; built-in profiles keep the old lenient Validate, and Retarget checks their roles as before.
- The rest-correction aim is now derived: a role aims at the next mapped role down its line of first children in profile order, and root roles keep their own orientation. For the humanoid order this is exactly the former `humanoidAim` table, so humanoid results are unchanged. The humanoid profile's optional roles add branch roles that never serve as an aim, and one-bone chains aim at their rig child ([humanoid optional roles](2026-12-21-anim3d-humanoid-optional-roles-4236.md)).
- `chains:` maps chain names to bones from base to tip, and Retarget transfers every chain both maps name, matched by name. Each chain is normalised by rest length; a destination segment takes the source's model-space rotation at its midpoint, slerped between the source segments' midpoints, and a rest correction toward the source direction there. Sampling at segment midpoints keeps a uniform curl's chord direction exact across bone counts, which sampling at joints does not.
- Both maps must name the same profile (and the same roles for a custom one).
- `GuessProfileBoneMap` generalises `GuessBoneMap`; outside the humanoid profile it also reads a side written as a whole word inside a name (`FrontLeftFoot`), and the quadruped profile has humanoid-style aliases (a front leg's `upperarm`, `forearm`, `hand`). `GuessBoneMap` delegates with the humanoid parser and aliases untouched.

## Alternatives considered

- **A global profile registry (`RegisterBoneProfile`)** — rejected: mutable package state, and a map file would not say what its roles mean without the program that registered them.
- **Allow mixed profiles, transferring the roles whose names agree** — rejected: a humanoid `LeftFoot` and a quadruped role of the same name would mean different limbs; matching a humanoid clip onto a quadruped spine stays possible through a humanoid map of the quadruped.
- **Chains as numbered roles (`Tail1`..`Tail3`) in the profile** — rejected: tails and wings vary in bone count, which is what the issue asks to transfer.
- **Position-based chain transfer (resample the source curve and aim each bone)** — rejected: it loses twist along the chain, which wings need.
- **Middle-of-name sides for the humanoid guess too** — rejected: it would change existing humanoid guesses.

## Consequences

- **Benefits**: quadruped clips retarget between rigs of different names and proportions; tails and other extra chains transfer between chains of different lengths; existing humanoid maps, guesses and retargets are unchanged.
- **Costs and known limits**: chains match by name only; a chain transfers rotations, not its length, so a much shorter tail curls the same, not farther. Ground contact is kept through the root-height ratio, so legs out of proportion with the hips still slide or float. Bone map files using `roles` or `chains` are refused by earlier engine versions as unknown fields.

## Verification

- `pkg/anim3d/profile_test.go`: `TestRetargetQuadrupedAcrossRigs` (a trot on a dog drives a larger, longer hound with guessed game-style names; every toe stays at 1.4 times the source height each frame and on the ground at rest), `TestRetargetTailChainAcrossBoneCounts` (three-bone tail onto five bones points the same way; equal counts match exactly; hands still match), `TestBoneMapProfilesAndChains`, `TestBuiltinBoneProfiles`.
- `pkg/anim3d/retarget_test.go` humanoid tests unchanged except for the error text of non-humanoid profiles; `testdata/quadruped.bonemap.yaml` and `testdata/bird.bonemap.yaml` pass the format conformance run.
