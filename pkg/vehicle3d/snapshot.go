package vehicle3d

import (
	"errors"
	"fmt"

	"github.com/nsgo-dev/nsgo-game/internal/detmath"
	"github.com/nsgo-dev/nsgo-game/pkg/physics3d"
)

// SnapshotVersion is the schema version stored in Snapshot.
const SnapshotVersion = 1

// WheelSnapshot captures one wheel's dynamic runtime state.
type WheelSnapshot struct {
	Contact             bool           `json:"contact,omitempty"`
	ContactPoint        physics3d.Vec3 `json:"contactPoint"`
	ContactNormal       physics3d.Vec3 `json:"contactNormal"`
	GroundID            int            `json:"groundID,omitempty"`
	GroundTriMeshID     int            `json:"groundTriMeshID,omitempty"`
	GroundHeightfieldID int            `json:"groundHeightfieldID,omitempty"`
	GroundVoxelID       int            `json:"groundVoxelID,omitempty"`
	MaterialIndex       int            `json:"materialIndex,omitempty"`
	SuspensionLength    float32        `json:"suspensionLength"`
	SuspensionForce     float32        `json:"suspensionForce"`
	SteerAngle          float32        `json:"steerAngle"`
	SpinSpeed           float32        `json:"spinSpeed"`
	SpinAngle           float32        `json:"spinAngle"`
	Sliding             bool           `json:"sliding,omitempty"`
	SlipRatio           float32        `json:"slipRatio,omitempty"`
	SlipAngle           float32        `json:"slipAngle,omitempty"`
	SkidIntensity       float32        `json:"skidIntensity,omitempty"`
	DriveImpulse        float32        `json:"driveImpulse,omitempty"`
}

// Snapshot captures the complete deterministic runtime state of a Vehicle
// (steering, input, ray mask, drivetrain, assists, track/motorcycle state, and every wheel's suspension and spin state).
// Pair it with physics3d.World.Save/Restore to save and restore the full vehicle
// simulation cleanly as JSON.
type Snapshot struct {
	Version int                 `json:"version"`
	BodyID  int                 `json:"bodyID"`
	RayMask physics3d.LayerMask `json:"rayMask"`
	Input   Input               `json:"input"`
	Steer   float32             `json:"steer"`
	Wheels  []WheelSnapshot     `json:"wheels,omitempty"`

	Gear            int         `json:"gear,omitempty"`
	EngineRPM       float32     `json:"engineRPM,omitempty"`
	Clutch          float32     `json:"clutch,omitempty"`
	ShiftTimer      float32     `json:"shiftTimer,omitempty"`
	ShiftCooldown   float32     `json:"shiftCooldown,omitempty"`
	Assists         AssistState `json:"assists,omitzero"`
	LeftTrackSpeed  float32     `json:"leftTrackSpeed,omitempty"`
	RightTrackSpeed float32     `json:"rightTrackSpeed,omitempty"`
	LeanAngle       float32     `json:"leanAngle,omitempty"`
	TargetLean      float32     `json:"targetLean,omitempty"`
}

// Save captures a deep, deterministic, JSON-serializable snapshot of v.
func (v *Vehicle) Save() Snapshot {
	if v == nil {
		return Snapshot{Version: SnapshotVersion}
	}
	snap := Snapshot{
		Version:         SnapshotVersion,
		RayMask:         v.RayMask,
		Input:           v.input,
		Steer:           v.steer,
		Wheels:          make([]WheelSnapshot, len(v.Wheels)),
		Gear:            v.gear,
		EngineRPM:       v.rpm,
		Clutch:          v.clutch,
		ShiftTimer:      v.shiftTimer,
		ShiftCooldown:   v.shiftCooldown,
		Assists:         v.assistState,
		LeftTrackSpeed:  v.leftTrackSpeed,
		RightTrackSpeed: v.rightTrackSpeed,
		LeanAngle:       v.leanAngle,
		TargetLean:      v.targetLean,
	}
	if v.Body != nil {
		snap.BodyID = v.Body.ID
	}
	for i := range v.Wheels {
		w := &v.Wheels[i]
		ws := WheelSnapshot{
			Contact:          w.Contact,
			ContactPoint:     w.ContactPoint,
			ContactNormal:    w.ContactNormal,
			MaterialIndex:    w.MaterialIndex,
			SuspensionLength: w.SuspensionLength,
			SuspensionForce:  w.SuspensionForce,
			SteerAngle:       w.SteerAngle,
			SpinSpeed:        w.SpinSpeed,
			SpinAngle:        w.SpinAngle,
			Sliding:          w.Sliding,
			SlipRatio:        w.SlipRatio,
			SlipAngle:        w.SlipAngle,
			SkidIntensity:    w.SkidIntensity,
			DriveImpulse:     w.DriveImpulse,
		}
		if w.Ground != nil {
			ws.GroundID = w.Ground.ID
		}
		if w.GroundTriMesh != nil {
			ws.GroundTriMeshID = w.GroundTriMesh.ID
		}
		if w.GroundHeightfield != nil {
			ws.GroundHeightfieldID = w.GroundHeightfield.ID
		}
		if w.GroundVoxel != nil {
			ws.GroundVoxelID = w.GroundVoxel.ID
		}
		snap.Wheels[i] = ws
	}
	return snap
}

// Restore restores v's steering, input, ray mask, and wheel states from snap.
// When world is non-nil, v.Body and each wheel's Ground, GroundTriMesh,
// GroundHeightfield, and GroundVoxel pointers are relinked by ID against
// world.Bodies(), world.TriMeshes(), world.Heightfields(), and
// world.VoxelColliders(). If a non-zero static collider ID in snap does not
// exist in world, Restore returns an error without mutating v.
func (v *Vehicle) Restore(snap Snapshot, world *physics3d.World) error {
	if v == nil {
		return errors.New("vehicle3d: cannot restore nil Vehicle")
	}
	if snap.Version != SnapshotVersion {
		return fmt.Errorf("vehicle3d: unsupported Snapshot version %d (want %d)", snap.Version, SnapshotVersion)
	}
	if len(snap.Wheels) != len(v.Wheels) {
		return fmt.Errorf("vehicle3d: snapshot has %d wheels (want %d)", len(snap.Wheels), len(v.Wheels))
	}
	if err := v.validateSnapshot(snap); err != nil {
		return err
	}

	var bodyByID map[int]*physics3d.Body
	var triMeshByID map[int]*physics3d.TriMeshCollider
	var hfByID map[int]*physics3d.HeightfieldCollider
	var voxelByID map[int]*physics3d.VoxelCollider
	var relinkBody *physics3d.Body
	if world != nil {
		bodies := world.Bodies()
		bodyByID = make(map[int]*physics3d.Body, len(bodies))
		for _, b := range bodies {
			if b != nil {
				bodyByID[b.ID] = b
			}
		}
		if meshes := world.TriMeshes(); len(meshes) > 0 {
			triMeshByID = make(map[int]*physics3d.TriMeshCollider, len(meshes))
			for _, tm := range meshes {
				if tm != nil {
					triMeshByID[tm.ID] = tm
				}
			}
		}
		if hfs := world.Heightfields(); len(hfs) > 0 {
			hfByID = make(map[int]*physics3d.HeightfieldCollider, len(hfs))
			for _, hf := range hfs {
				if hf != nil {
					hfByID[hf.ID] = hf
				}
			}
		}
		if voxels := world.VoxelColliders(); len(voxels) > 0 {
			voxelByID = make(map[int]*physics3d.VoxelCollider, len(voxels))
			for _, vc := range voxels {
				if vc != nil {
					voxelByID[vc.ID] = vc
				}
			}
		}
		for i, ws := range snap.Wheels {
			if ws.GroundTriMeshID != 0 && triMeshByID[ws.GroundTriMeshID] == nil {
				return fmt.Errorf("vehicle3d: snapshot wheel %d references unknown groundTriMeshID %d", i, ws.GroundTriMeshID)
			}
			if ws.GroundHeightfieldID != 0 && hfByID[ws.GroundHeightfieldID] == nil {
				return fmt.Errorf("vehicle3d: snapshot wheel %d references unknown groundHeightfieldID %d", i, ws.GroundHeightfieldID)
			}
			if ws.GroundVoxelID != 0 && voxelByID[ws.GroundVoxelID] == nil {
				return fmt.Errorf("vehicle3d: snapshot wheel %d references unknown groundVoxelID %d", i, ws.GroundVoxelID)
			}
		}
		if snap.BodyID != 0 {
			relinkBody = bodyByID[snap.BodyID]
		}
	}

	if relinkBody != nil {
		v.Body = relinkBody
	}

	v.RayMask = snap.RayMask
	v.input = snap.Input
	v.steer = snap.Steer
	v.gear = snap.Gear
	v.rpm = snap.EngineRPM
	v.clutch = snap.Clutch
	v.shiftTimer = snap.ShiftTimer
	v.shiftCooldown = snap.ShiftCooldown
	// Legacy v1 snapshots omit extended transmission fields (leaving RPM, Clutch, and ShiftTimer all zero);
	// initialize RPM and clutch to idle-engaged defaults so stepping resumes cleanly.
	if tr := v.cfg.Transmission; tr != nil && snap.EngineRPM == 0 && snap.Clutch == 0 && snap.ShiftTimer == 0 {
		v.rpm = tr.MinRPM
		v.clutch = 1
	}
	v.assistState = snap.Assists
	v.leftTrackSpeed = snap.LeftTrackSpeed
	v.rightTrackSpeed = snap.RightTrackSpeed
	v.leanAngle = snap.LeanAngle
	v.targetLean = snap.TargetLean
	for i := range v.Wheels {
		ws := snap.Wheels[i]
		w := &v.Wheels[i]
		w.Contact = ws.Contact
		w.ContactPoint = ws.ContactPoint
		w.ContactNormal = ws.ContactNormal
		if bodyByID != nil && ws.GroundID != 0 {
			w.Ground = bodyByID[ws.GroundID]
		} else {
			w.Ground = nil
		}
		if triMeshByID != nil && ws.GroundTriMeshID != 0 {
			w.GroundTriMesh = triMeshByID[ws.GroundTriMeshID]
		} else {
			w.GroundTriMesh = nil
		}
		if hfByID != nil && ws.GroundHeightfieldID != 0 {
			w.GroundHeightfield = hfByID[ws.GroundHeightfieldID]
		} else {
			w.GroundHeightfield = nil
		}
		if voxelByID != nil && ws.GroundVoxelID != 0 {
			w.GroundVoxel = voxelByID[ws.GroundVoxelID]
		} else {
			w.GroundVoxel = nil
		}
		w.MaterialIndex = ws.MaterialIndex
		w.SuspensionLength = ws.SuspensionLength
		w.SuspensionForce = ws.SuspensionForce
		w.SteerAngle = ws.SteerAngle
		w.SpinSpeed = ws.SpinSpeed
		w.SpinAngle = ws.SpinAngle
		w.Sliding = ws.Sliding
		w.SlipRatio = ws.SlipRatio
		w.SlipAngle = ws.SlipAngle
		w.SkidIntensity = ws.SkidIntensity
		w.DriveImpulse = ws.DriveImpulse
	}
	return nil
}

func (v *Vehicle) validateSnapshot(snap Snapshot) error {
	if tr := v.cfg.Transmission; tr != nil {
		if snap.Gear < -1 || snap.Gear > len(tr.GearRatios) {
			return fmt.Errorf("vehicle3d: snapshot gear %d out of range [-1, %d]", snap.Gear, len(tr.GearRatios))
		}
	} else if snap.Gear != 0 {
		return fmt.Errorf("vehicle3d: snapshot gear %d requires a configured transmission", snap.Gear)
	}
	if !finite(snap.EngineRPM) || snap.EngineRPM < 0 {
		return fmt.Errorf("vehicle3d: snapshot engineRPM must be finite and >= 0, got %v", snap.EngineRPM)
	}
	if !finite(snap.Clutch) || snap.Clutch < 0 || snap.Clutch > 1 {
		return fmt.Errorf("vehicle3d: snapshot clutch must be finite and in [0, 1], got %v", snap.Clutch)
	}
	if !finite(snap.ShiftTimer) || snap.ShiftTimer < 0 {
		return fmt.Errorf("vehicle3d: snapshot shiftTimer must be finite and >= 0, got %v", snap.ShiftTimer)
	}
	if !finite(snap.ShiftCooldown) || snap.ShiftCooldown < 0 {
		return fmt.Errorf("vehicle3d: snapshot shiftCooldown must be finite and >= 0, got %v", snap.ShiftCooldown)
	}
	if !finite(snap.Assists.TCSCut) || snap.Assists.TCSCut < 0 || snap.Assists.TCSCut > 1 {
		return fmt.Errorf("vehicle3d: snapshot assists.tcsCut must be finite and in [0, 1], got %v", snap.Assists.TCSCut)
	}
	if !finite(snap.Assists.ESCYawError) {
		return fmt.Errorf("vehicle3d: snapshot assists.escYawError must be finite, got %v", snap.Assists.ESCYawError)
	}
	for _, f := range []struct {
		name string
		val  float32
	}{
		{"leftTrackSpeed", snap.LeftTrackSpeed},
		{"rightTrackSpeed", snap.RightTrackSpeed},
		{"leanAngle", snap.LeanAngle},
		{"targetLean", snap.TargetLean},
	} {
		if !finite(f.val) {
			return fmt.Errorf("vehicle3d: snapshot %s must be finite, got %v", f.name, f.val)
		}
	}
	for i, ws := range snap.Wheels {
		if ws.GroundTriMeshID < 0 {
			return fmt.Errorf("vehicle3d: snapshot wheel %d groundTriMeshID must be >= 0, got %d", i, ws.GroundTriMeshID)
		}
		if ws.GroundHeightfieldID < 0 {
			return fmt.Errorf("vehicle3d: snapshot wheel %d groundHeightfieldID must be >= 0, got %d", i, ws.GroundHeightfieldID)
		}
		if ws.GroundVoxelID < 0 {
			return fmt.Errorf("vehicle3d: snapshot wheel %d groundVoxelID must be >= 0, got %d", i, ws.GroundVoxelID)
		}
		if !finite(ws.SlipRatio) {
			return fmt.Errorf("vehicle3d: snapshot wheel %d slipRatio must be finite, got %v", i, ws.SlipRatio)
		}
		if !finite(ws.SlipAngle) {
			return fmt.Errorf("vehicle3d: snapshot wheel %d slipAngle must be finite, got %v", i, ws.SlipAngle)
		}
		if !finite(ws.SkidIntensity) || ws.SkidIntensity < 0 || ws.SkidIntensity > 1 {
			return fmt.Errorf("vehicle3d: snapshot wheel %d skidIntensity must be finite and in [0, 1], got %v", i, ws.SkidIntensity)
		}
		if !finite(ws.DriveImpulse) {
			return fmt.Errorf("vehicle3d: snapshot wheel %d driveImpulse must be finite, got %v", i, ws.DriveImpulse)
		}
	}
	return nil
}

// Checksum returns a deterministic 64-bit FNV-1a hash of v's chassis pose,
// velocities, steering, input, and all wheel states.
func (v *Vehicle) Checksum() uint64 {
	h := detmath.NewHasher()
	// The domain keeps the name it had before the package was renamed vehicle3d: it versions the hash format, not the import path, and renaming it would only change every golden checksum.
	h.WriteString("vehicle.Vehicle.v1")
	if v == nil {
		return h.Sum64()
	}
	h.WriteUint32(uint32(v.RayMask))
	h.WriteFloat32(v.input.Throttle)
	h.WriteFloat32(v.input.Brake)
	h.WriteFloat32(v.input.Steer)
	h.WriteBool(v.input.Handbrake)
	h.WriteFloat32(v.steer)
	if v.Body != nil {
		h.WriteBool(true)
		h.WriteInt(v.Body.ID)
		h.WriteFloat32(v.Body.Pos.X)
		h.WriteFloat32(v.Body.Pos.Y)
		h.WriteFloat32(v.Body.Pos.Z)
		h.WriteFloat32(v.Body.Vel.X)
		h.WriteFloat32(v.Body.Vel.Y)
		h.WriteFloat32(v.Body.Vel.Z)
		h.WriteFloat32(v.Body.Rot.X)
		h.WriteFloat32(v.Body.Rot.Y)
		h.WriteFloat32(v.Body.Rot.Z)
		h.WriteFloat32(v.Body.Rot.W)
		h.WriteFloat32(v.Body.AngVel.X)
		h.WriteFloat32(v.Body.AngVel.Y)
		h.WriteFloat32(v.Body.AngVel.Z)
		h.WriteBool(v.Body.Sleeping)
	} else {
		h.WriteBool(false)
	}
	h.WriteInt(len(v.Wheels))
	for i := range v.Wheels {
		w := &v.Wheels[i]
		h.WriteBool(w.Contact)
		h.WriteFloat32(w.ContactPoint.X)
		h.WriteFloat32(w.ContactPoint.Y)
		h.WriteFloat32(w.ContactPoint.Z)
		h.WriteFloat32(w.ContactNormal.X)
		h.WriteFloat32(w.ContactNormal.Y)
		h.WriteFloat32(w.ContactNormal.Z)
		if w.Ground != nil {
			h.WriteInt(w.Ground.ID)
		} else {
			h.WriteInt(0)
		}
		h.WriteFloat32(w.SuspensionLength)
		h.WriteFloat32(w.SuspensionForce)
		h.WriteFloat32(w.SteerAngle)
		h.WriteFloat32(w.SpinSpeed)
		h.WriteFloat32(w.SpinAngle)
		h.WriteBool(w.Sliding)
	}
	if v.hasDrivetrainFeatures() {
		h.WriteString("ext.v1")
		h.WriteInt(v.gear)
		h.WriteFloat32(v.rpm)
		h.WriteFloat32(v.clutch)
		h.WriteFloat32(v.shiftTimer)
		h.WriteFloat32(v.shiftCooldown)
		h.WriteBool(v.assistState.ABSActive)
		h.WriteBool(v.assistState.TCSActive)
		h.WriteBool(v.assistState.ESCActive)
		h.WriteFloat32(v.assistState.TCSCut)
		h.WriteFloat32(v.assistState.ESCYawError)
		h.WriteFloat32(v.leftTrackSpeed)
		h.WriteFloat32(v.rightTrackSpeed)
		h.WriteFloat32(v.leanAngle)
		h.WriteFloat32(v.targetLean)
		for i := range v.Wheels {
			w := &v.Wheels[i]
			h.WriteFloat32(w.SlipRatio)
			h.WriteFloat32(w.DriveImpulse)
		}
	}
	if v.hasExtendedDynamics() {
		h.WriteString("ext.v2")
		for i := range v.Wheels {
			w := &v.Wheels[i]
			if w.GroundTriMesh != nil {
				h.WriteInt(w.GroundTriMesh.ID)
			} else {
				h.WriteInt(0)
			}
			if w.GroundHeightfield != nil {
				h.WriteInt(w.GroundHeightfield.ID)
			} else {
				h.WriteInt(0)
			}
			if w.GroundVoxel != nil {
				h.WriteInt(w.GroundVoxel.ID)
			} else {
				h.WriteInt(0)
			}
			h.WriteInt(w.MaterialIndex)
			h.WriteFloat32(w.SlipRatio)
			h.WriteFloat32(w.SlipAngle)
			h.WriteFloat32(w.SkidIntensity)
			h.WriteFloat32(w.DriveImpulse)
		}
	}
	return h.Sum64()
}
