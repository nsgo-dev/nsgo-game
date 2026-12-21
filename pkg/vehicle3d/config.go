package vehicle3d

import (
	"bytes"
	"fmt"
	"io"
	"math"

	"github.com/nsgo-dev/nsgo-game/internal/yamlzero"
	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"go.yaml.in/yaml/v3"
)

const (
	fixVehicleConfig = "write the vehicle config as version: 1 YAML with valid chassis and wheel settings"
	fixVehicleGhost  = "write the vehicle ghost as version: 1 YAML with valid rate, interval and frames"
)

// ConfigVersion is the Config schema version written by EncodeConfig and accepted by ParseConfig.
const ConfigVersion = 1

// maxWheels bounds Config.Wheels so a malformed file cannot ask for unbounded work per step.
const maxWheels = 32

// maxGears bounds TransmissionConfig.GearRatios so a malformed file cannot ask for unbounded gears.
const maxGears = 16

// maxSteerCurvePoints bounds Config.SteerCurve so a malformed file cannot ask for unbounded interpolation work.
const maxSteerCurvePoints = 32

// minWheelWidth is the minimum non-zero WheelConfig.Width in meters so cylinder
// wheel casts always satisfy physics3d's non-degenerate cylinder axis check.
const minWheelWidth = 1e-3

// WheelCastMode selects the geometry swept from each wheel anchor to find ground contact.
type WheelCastMode string

const (
	// WheelCastRay casts a single ray along the suspension axis (default when empty).
	WheelCastRay WheelCastMode = "ray"
	// WheelCastSphere sweeps a sphere of WheelConfig.Radius along the suspension travel.
	WheelCastSphere WheelCastMode = "sphere"
	// WheelCastCylinder sweeps a steered wheel cylinder of WheelConfig.Radius and WheelConfig.Width along the suspension travel.
	WheelCastCylinder WheelCastMode = "cylinder"
)

// AntiRollBarConfig couples a left and right wheel on an axle so asymmetric
// suspension compression transfers roll-resisting load across the axle (sway bar).
type AntiRollBarConfig struct {
	// LeftWheel is the index into Config.Wheels for the left wheel.
	LeftWheel int `yaml:"leftWheel"`
	// RightWheel is the index into Config.Wheels for the right wheel (distinct from LeftWheel).
	RightWheel int `yaml:"rightWheel"`
	// Stiffness is the anti-roll bar spring rate in newtons per meter of left-right compression difference (>= 0).
	Stiffness float32 `yaml:"stiffness"`
}

// SteerCurvePoint is one (speed, scale) sample on a speed-sensitive steering curve.
type SteerCurvePoint struct {
	// Speed is the forward speed magnitude in m/s (>= 0).
	Speed float32 `yaml:"speed"`
	// Scale multiplies MaxSteerAngle at Speed, in [0, 1].
	Scale float32 `yaml:"scale"`
}

// TireCurveConfig configures longitudinal and lateral slip-dependent tire grip
// curves: full peak grip up to optimal slip, transitioning smoothly to a lower
// kinetic sliding grip plateau at high slip.
type TireCurveConfig struct {
	// LongitudinalPeakSlip is the longitudinal slip ratio at peak traction, in (0, 0.99] (0 defaults to 0.12).
	LongitudinalPeakSlip float32 `yaml:"longitudinalPeakSlip,omitempty"`
	// LongitudinalPeakGrip scales tire friction at LongitudinalPeakSlip (> 0; 0 defaults to 1.0).
	LongitudinalPeakGrip float32 `yaml:"longitudinalPeakGrip,omitempty"`
	// LongitudinalSlideSlip is the longitudinal slip ratio where grip reaches LongitudinalSlideGrip, in (LongitudinalPeakSlip, 1] (0 defaults to max(0.6, min(1.0, LongitudinalPeakSlip+0.2))).
	LongitudinalSlideSlip float32 `yaml:"longitudinalSlideSlip,omitempty"`
	// LongitudinalSlideGrip scales tire friction in full longitudinal slip, in (0, LongitudinalPeakGrip] (0 defaults to 0.75 * LongitudinalPeakGrip).
	LongitudinalSlideGrip float32 `yaml:"longitudinalSlideGrip,omitempty"`
	// LateralPeakSlipAngle is the lateral slip angle in degrees at peak cornering grip, in (0, 60] (0 defaults to 10).
	LateralPeakSlipAngle float32 `yaml:"lateralPeakSlipAngle,omitempty"`
	// LateralPeakGrip scales lateral tire friction at LateralPeakSlipAngle (> 0; 0 defaults to 1.0).
	LateralPeakGrip float32 `yaml:"lateralPeakGrip,omitempty"`
	// LateralSlideSlipAngle is the lateral slip angle in degrees where lateral grip reaches LateralSlideGrip, in (LateralPeakSlipAngle, 90] (0 defaults to max(30, min(90, LateralPeakSlipAngle+15))).
	LateralSlideSlipAngle float32 `yaml:"lateralSlideSlipAngle,omitempty"`
	// LateralSlideGrip scales lateral tire friction in full lateral slide, in (0, LateralPeakGrip] (0 defaults to 0.72 * LateralPeakGrip).
	LateralSlideGrip float32 `yaml:"lateralSlideGrip,omitempty"`
}

// DifferentialConfig couples two driven wheels with open, limited-slip (LSD), or locked torque distribution.
type DifferentialConfig struct {
	// LeftWheel is the index into Config.Wheels for the left output shaft.
	LeftWheel int `yaml:"leftWheel"`
	// RightWheel is the index into Config.Wheels for the right output shaft (distinct from LeftWheel).
	RightWheel int `yaml:"rightWheel"`
	// TorqueSplit is this differential's share of total drive torque (>= 0; 0 splits equally across all differentials).
	TorqueSplit float32 `yaml:"torqueSplit,omitempty"`
	// LimitedSlipRatio is the maximum torque bias ratio between the slower/higher-grip wheel and the faster/slipping wheel (>= 0).
	// Values <= 1 act as an open differential; values > 1 act as a limited-slip differential (for example 2.0-4.0). Ignored when Locked is true.
	LimitedSlipRatio float32 `yaml:"limitedSlipRatio,omitempty"`
	// Locked rigidly locks the axle so a high-grip wheel can transmit up to the full axle drive torque even when the opposite wheel slips or lifts.
	Locked bool `yaml:"locked,omitempty"`
}

// TorquePoint is one (RPM, torque) sample on an engine torque curve.
type TorquePoint struct {
	// RPM is the engine speed in revolutions per minute (>= 0).
	RPM float32 `yaml:"rpm"`
	// Torque is the engine torque in newton-meters at RPM (>= 0).
	Torque float32 `yaml:"torque"`
}

// TransmissionMode selects automatic or manual gear shifting.
type TransmissionMode string

const (
	// TransmissionAuto shifts automatically using RPM or speed thresholds with hysteresis.
	TransmissionAuto TransmissionMode = "auto"
	// TransmissionManual holds the gear selected via ShiftUp, ShiftDown, or SetGear.
	TransmissionManual TransmissionMode = "manual"
)

// TransmissionConfig configures a multi-gear gearbox, final drive, clutch engagement, and engine RPM / torque curve.
type TransmissionConfig struct {
	// Mode selects "auto" (default when empty) or "manual" shifting.
	Mode TransmissionMode `yaml:"mode,omitempty"`
	// GearRatios lists forward gear ratios from 1st gear upward (1 to 16 entries, each > 0).
	GearRatios []float32 `yaml:"gearRatios,flow"`
	// ReverseRatio is the reverse gear ratio (>= 0; 0 defaults to GearRatios[0]).
	ReverseRatio float32 `yaml:"reverseRatio,omitempty"`
	// FinalDrive is the final-drive gear ratio (> 0).
	FinalDrive float32 `yaml:"finalDrive"`
	// MinRPM is the idle engine speed in RPM (> 0).
	MinRPM float32 `yaml:"minRPM"`
	// MaxRPM is the redline engine speed in RPM (> MinRPM).
	MaxRPM float32 `yaml:"maxRPM"`
	// ShiftUpRPM is the engine RPM threshold to upshift in auto mode (0 defaults to MinRPM + 0.85*(MaxRPM-MinRPM)).
	ShiftUpRPM float32 `yaml:"shiftUpRPM,omitempty"`
	// ShiftDownRPM is the engine RPM threshold to downshift in auto mode (0 defaults to MinRPM + 0.35*(MaxRPM-MinRPM)).
	ShiftDownRPM float32 `yaml:"shiftDownRPM,omitempty"`
	// ShiftUpSpeed optionally sets per-gear forward speeds in m/s for auto upshifts (length 0 or len(GearRatios)-1, strictly ascending).
	ShiftUpSpeed []float32 `yaml:"shiftUpSpeed,flow,omitempty"`
	// ShiftDownSpeed optionally sets per-gear forward speeds in m/s for auto downshifts (length 0 or len(GearRatios)-1, each < ShiftUpSpeed when both are set).
	ShiftDownSpeed []float32 `yaml:"shiftDownSpeed,flow,omitempty"`
	// ShiftTime is the clutch disengagement duration during a gear shift in seconds (>= 0).
	ShiftTime float32 `yaml:"shiftTime,omitempty"`
	// ShiftCooldown is the minimum time between automatic shifts in seconds (>= 0), preventing gear hunting.
	ShiftCooldown float32 `yaml:"shiftCooldown,omitempty"`
	// TorqueCurve maps ascending engine RPM to torque in N·m (at least 2 points when set); values between points are linearly interpolated.
	TorqueCurve []TorquePoint `yaml:"torqueCurve,omitempty"`
	// PeakTorque is the fallback peak engine torque in N·m when TorqueCurve is empty (>= 0; 0 derives it from Config.EngineForce).
	PeakTorque float32 `yaml:"peakTorque,omitempty"`
	// Efficiency scales engine torque reaching the wheels, in (0, 1] (0 defaults to 0.85).
	Efficiency float32 `yaml:"efficiency,omitempty"`
}

// ABSConfig configures Anti-lock Braking System modulation.
type ABSConfig struct {
	// Enabled activates ABS.
	Enabled bool `yaml:"enabled,omitempty"`
	// SlipThreshold is the braking slip ratio magnitude above which ABS modulates brake force, in (0, 1] (0 defaults to 0.15).
	SlipThreshold float32 `yaml:"slipThreshold,omitempty"`
	// MinSpeed is the speed in m/s below which ABS disengages so the vehicle can stop completely (>= 0; 0 defaults to 1.5).
	MinSpeed float32 `yaml:"minSpeed,omitempty"`
	// ReleaseFactor caps longitudinal brake impulse as a fraction of each wheel's friction limit while ABS intervenes, in (0, 1] (0 defaults to 0.82).
	ReleaseFactor float32 `yaml:"releaseFactor,omitempty"`
}

// TCSConfig configures Traction Control System torque limiting.
type TCSConfig struct {
	// Enabled activates TCS.
	Enabled bool `yaml:"enabled,omitempty"`
	// SlipThreshold is the drive slip ratio above which TCS cuts drive torque, in (0, 1] (0 defaults to 0.12).
	SlipThreshold float32 `yaml:"slipThreshold,omitempty"`
	// MaxCut is the maximum fraction of drive torque TCS may cut, in (0, 1] (0 defaults to 0.85).
	MaxCut float32 `yaml:"maxCut,omitempty"`
}

// ESCConfig configures Electronic Stability Control yaw-rate stabilization.
type ESCConfig struct {
	// Enabled activates ESC.
	Enabled bool `yaml:"enabled,omitempty"`
	// YawRateGain scales corrective differential braking per rad/s of yaw-rate error (>= 0; 0 defaults to 1.0).
	YawRateGain float32 `yaml:"yawRateGain,omitempty"`
	// Deadzone is the yaw-rate error in rad/s below which ESC does not intervene (>= 0; 0 defaults to 0.15).
	Deadzone float32 `yaml:"deadzone,omitempty"`
	// MaxBrake is the maximum fraction of a wheel's friction limit ESC may apply as corrective braking, in (0, 1] (0 defaults to 0.8).
	MaxBrake float32 `yaml:"maxBrake,omitempty"`
	// MinSpeed is the planar speed in m/s below which ESC stays inactive (>= 0; 0 defaults to 3.0).
	MinSpeed float32 `yaml:"minSpeed,omitempty"`
}

// AssistsConfig groups optional ABS, TCS, and ESC driver assists.
type AssistsConfig struct {
	ABS ABSConfig `yaml:"abs,omitempty"`
	TCS TCSConfig `yaml:"tcs,omitempty"`
	ESC ESCConfig `yaml:"esc,omitempty"`
}

// TrackConfig configures a differential-drive tracked (tank) controller with coupled left and right belts.
type TrackConfig struct {
	// LeftWheels lists the Config.Wheels indices belonging to the left track belt (non-empty).
	LeftWheels []int `yaml:"leftWheels,flow"`
	// RightWheels lists the Config.Wheels indices belonging to the right track belt (non-empty, disjoint from LeftWheels).
	RightWheels []int `yaml:"rightWheels,flow"`
	// TurnTorqueScale scales differential steering command mixing (>= 0; 0 defaults to 1.0).
	TurnTorqueScale float32 `yaml:"turnTorqueScale,omitempty"`
	// PivotSpeedThreshold is the speed in m/s below which steering engages full counter-rotating neutral-steer pivot turning (>= 0; 0 defaults to 1.5).
	PivotSpeedThreshold float32 `yaml:"pivotSpeedThreshold,omitempty"`
	// TrackInertia is the rotational inertia of each track belt in kg·m² (>= 0; 0 defaults to 20.0).
	TrackInertia float32 `yaml:"trackInertia,omitempty"`
	// LateralGripScale scales lateral friction of tracked road wheels relative to their longitudinal friction (>= 0; 0 defaults to 0.5).
	LateralGripScale float32 `yaml:"lateralGripScale,omitempty"`
}

// MotorcycleConfig configures a two-wheel lean-stabilized motorcycle controller with speed-dependent counter-steering.
type MotorcycleConfig struct {
	// MaxLeanAngle is the maximum target lean angle in degrees, in (0, 65] (0 defaults to 45).
	MaxLeanAngle float32 `yaml:"maxLeanAngle,omitempty"`
	// LeanSpring is the roll stabilization proportional gain in N·m/rad (>= 0; 0 computes an inertia-scaled default).
	LeanSpring float32 `yaml:"leanSpring,omitempty"`
	// LeanDamping is the roll stabilization derivative gain in N·m·s/rad (>= 0; 0 computes an inertia-scaled default).
	LeanDamping float32 `yaml:"leanDamping,omitempty"`
	// LeanSmoothing is the target lean angle smoothing time constant in seconds (>= 0; 0 defaults to 0.12).
	LeanSmoothing float32 `yaml:"leanSmoothing,omitempty"`
	// CounterSteerSpeed is the forward speed in m/s above which counter-steering and high-speed steer attenuation engage (>= 0; 0 defaults to 5.0).
	CounterSteerSpeed float32 `yaml:"counterSteerSpeed,omitempty"`
	// CounterSteerGain scales the brief outward steer offset during lean initiation (>= 0; 0 defaults to 0.25).
	CounterSteerGain float32 `yaml:"counterSteerGain,omitempty"`
	// MinSteerFactor scales MaxSteerAngle at high speed, in (0, 1] (0 defaults to 0.25).
	MinSteerFactor float32 `yaml:"minSteerFactor,omitempty"`
}

// Config is a car's tuning: chassis mass and box, engine, brakes, steering, drag and wheels. Lengths are meters, masses kilograms, forces newtons and angles degrees.
//
// Positions are in chassis space relative to the center of mass (the chassis body's Pos), with -Z forward, +X right and +Y up.
type Config struct {
	// Version is the schema version; it must equal ConfigVersion.
	Version int `yaml:"version"`
	// Name optionally labels the car.
	Name string `yaml:"name,omitempty"`
	// Mass is the chassis mass in kilograms (> 0).
	Mass float32 `yaml:"mass"`
	// ChassisHalfExtents are the half sizes of the chassis collision box (each > 0).
	ChassisHalfExtents [3]float32 `yaml:"chassisHalfExtents,flow"`
	// ChassisOffset moves the chassis box relative to the center of mass; a positive Y lowers the center of mass inside the box, which steadies the car.
	ChassisOffset [3]float32 `yaml:"chassisOffset,flow"`
	// EngineForce is the total forward drive force at full throttle and standstill, split evenly over the drive wheels (>= 0).
	EngineForce float32 `yaml:"engineForce"`
	// ReverseForce is the total drive force at full reverse throttle (>= 0).
	ReverseForce float32 `yaml:"reverseForce"`
	// MaxSpeed is the forward speed in m/s at which the engine force fades to zero (> 0).
	MaxSpeed float32 `yaml:"maxSpeed"`
	// MaxReverseSpeed is the reverse speed in m/s at which the reverse force fades to zero (> 0).
	MaxReverseSpeed float32 `yaml:"maxReverseSpeed"`
	// BrakeForce is the total braking force at full brake, split evenly over the brake wheels (>= 0).
	BrakeForce float32 `yaml:"brakeForce"`
	// HandbrakeGrip scales the lateral grip of handbrake wheels while the handbrake is held, in [0, 1]; lower values slide more.
	HandbrakeGrip float32 `yaml:"handbrakeGrip"`
	// MaxSteerAngle is the largest steering angle of steered wheels in degrees, in [0, 80].
	MaxSteerAngle float32 `yaml:"maxSteerAngle"`
	// SteerRate is how fast steered wheels turn toward the requested angle, in degrees per second (> 0).
	SteerRate float32 `yaml:"steerRate"`
	// Drag is the aerodynamic drag coefficient: the drag force is Drag * speed² against the velocity (>= 0).
	Drag float32 `yaml:"drag"`
	// Downforce is the aerodynamic downforce coefficient: the downward force along the chassis' down axis is Downforce * forwardSpeed² (>= 0).
	Downforce float32 `yaml:"downforce,omitempty"`
	// RollingResistance is the rolling resistance coefficient applied against each grounded wheel's rolling speed, as a fraction of its load (>= 0).
	RollingResistance float32 `yaml:"rollingResistance"`
	// RollInfluence scales how much lateral tire force rolls the chassis, in [0, 1]: 0 applies it at the center of mass' height, 1 at the contact point.
	RollInfluence float32 `yaml:"rollInfluence"`
	// AngularDamping damps the chassis' angular velocity (>= 0), as physics3d.Body.AngularDamping.
	AngularDamping float32 `yaml:"angularDamping"`
	// WheelCast selects "ray" (default when empty), "sphere", or "cylinder" wheel contact sweeps.
	WheelCast WheelCastMode `yaml:"wheelCast,omitempty"`
	// Ackermann blends geometric Ackermann steering in [0, 1] (0 = parallel steered wheels, 1 = full Ackermann so the inner wheel steers tighter than the outer wheel).
	Ackermann float32 `yaml:"ackermann,omitempty"`
	// HighSpeedSteerFactor optionally attenuates MaxSteerAngle linearly down toward this factor at MaxSpeed, in (0, 1] (0 disables linear attenuation; SteerCurve takes precedence when set).
	HighSpeedSteerFactor float32 `yaml:"highSpeedSteerFactor,omitempty"`
	// SteerCurve optionally maps strictly ascending speeds in m/s to steering angle scale factors in [0, 1] (at least 2 points when set); takes precedence over HighSpeedSteerFactor.
	SteerCurve []SteerCurvePoint `yaml:"steerCurve,omitempty"`
	// Wheels lists the wheels in a fixed order (1 to 32, unique names).
	Wheels []WheelConfig `yaml:"wheels"`
	// AntiRollBars optionally couples pairs of left/right wheels to resist chassis roll during cornering without stiffening symmetric two-wheel bump compression; mutually exclusive with Motorcycle.
	AntiRollBars []AntiRollBarConfig `yaml:"antiRollBars,omitempty"`
	// TireCurve optionally enables slip-ratio and slip-angle dependent tire grip curves; mutually exclusive with Track.
	TireCurve *TireCurveConfig `yaml:"tireCurve,omitempty"`
	// Differentials optionally couples pairs of driven wheels with open, limited-slip, or locked torque distribution.
	Differentials []DifferentialConfig `yaml:"differentials,omitempty"`
	// Transmission optionally enables a multi-gear gearbox, final drive, and engine RPM / torque curve.
	Transmission *TransmissionConfig `yaml:"transmission,omitempty"`
	// Assists optionally configures ABS, TCS, and ESC electronic driver assists.
	Assists *AssistsConfig `yaml:"assists,omitempty"`
	// Track optionally enables the differential-drive tracked (tank) controller; mutually exclusive with Motorcycle, Differentials, Assists, and TireCurve.
	Track *TrackConfig `yaml:"track,omitempty"`
	// Motorcycle optionally enables the two-wheel lean-stabilized motorcycle controller (requires exactly 2 wheels); mutually exclusive with Track and AntiRollBars.
	Motorcycle *MotorcycleConfig `yaml:"motorcycle,omitempty"`
}

// WheelConfig describes one wheel: where its suspension is mounted, its spring and damper, its tire and which inputs it receives.
type WheelConfig struct {
	// Name identifies the wheel, such as "front-left"; names are unique within a Config.
	Name string `yaml:"name"`
	// Anchor is the top of the suspension in chassis space, relative to the center of mass.
	Anchor [3]float32 `yaml:"anchor,flow"`
	// Radius is the wheel radius (> 0).
	Radius float32 `yaml:"radius"`
	// Width is the wheel tire width in meters used when Config.WheelCast is "cylinder" (0 defaults to 0.6 * Radius; non-zero values must be >= 0.001).
	Width float32 `yaml:"width,omitempty"`
	// RestLength is the suspension length with no load (>= 0); the wheel ray is RestLength + Radius long.
	RestLength float32 `yaml:"restLength"`
	// Stiffness is the spring rate in newtons per meter of compression (> 0).
	Stiffness float32 `yaml:"stiffness"`
	// Damping is the damper rate in newton-seconds per meter (>= 0).
	Damping float32 `yaml:"damping"`
	// MaxForce caps the suspension force in newtons; 0 leaves it uncapped.
	MaxForce float32 `yaml:"maxForce,omitempty"`
	// Friction is the tire's friction coefficient: the combined tire force stays within Friction times the wheel's load (>= 0).
	Friction float32 `yaml:"friction"`
	// Steer marks a wheel turned by steering input.
	Steer bool `yaml:"steer,omitempty"`
	// Drive marks a wheel driven by the engine.
	Drive bool `yaml:"drive,omitempty"`
	// Brake marks a wheel slowed by brake input.
	Brake bool `yaml:"brake,omitempty"`
	// Handbrake marks a wheel locked by the handbrake.
	Handbrake bool `yaml:"handbrake,omitempty"`
}

// ReferenceConfig returns the tuning of the reference car: a 1200 kg rear-wheel-drive hatchback with four wheels, about 0.5 g of acceleration, 1 g of braking and a 40 m/s top speed.
func ReferenceConfig() Config {
	wheel := func(name string, x, z float32, front bool) WheelConfig {
		return WheelConfig{
			Name:       name,
			Anchor:     [3]float32{x, -0.1, z},
			Radius:     0.35,
			RestLength: 0.3,
			Stiffness:  30000,
			Damping:    4000,
			MaxForce:   20000,
			Friction:   1.2,
			Steer:      front,
			Drive:      !front,
			Brake:      true,
			Handbrake:  !front,
		}
	}
	return Config{
		Version:            ConfigVersion,
		Name:               "reference",
		Mass:               1200,
		ChassisHalfExtents: [3]float32{0.9, 0.3, 2},
		ChassisOffset:      [3]float32{0, 0.2, 0},
		EngineForce:        6000,
		ReverseForce:       3000,
		MaxSpeed:           40,
		MaxReverseSpeed:    8,
		BrakeForce:         12000,
		HandbrakeGrip:      0.4,
		MaxSteerAngle:      30,
		SteerRate:          120,
		Drag:               0.4,
		RollingResistance:  0.015,
		RollInfluence:      0.1,
		AngularDamping:     0.5,
		Wheels: []WheelConfig{
			wheel("front-left", -0.8, -1.3, true),
			wheel("front-right", 0.8, -1.3, true),
			wheel("rear-left", -0.8, 1.3, false),
			wheel("rear-right", 0.8, 1.3, false),
		},
	}
}

// Validate checks that cfg uses ConfigVersion and that every value is finite and within the range its field documents.
func (cfg *Config) Validate() error {
	if cfg == nil {
		return loaderr.Errorf("", fixVehicleConfig, "vehicle3d: nil config")
	}
	if cfg.Version != ConfigVersion {
		return loaderr.Errorf("version", fmt.Sprintf("set version to %d", ConfigVersion), "vehicle3d: unsupported config version %d (want %d)", cfg.Version, ConfigVersion)
	}
	if err := positive("mass", "mass", cfg.Mass); err != nil {
		return err
	}
	for i, e := range cfg.ChassisHalfExtents {
		if err := positive(loaderr.Path("chassisHalfExtents", i), fmt.Sprintf("chassisHalfExtents[%d]", i), e); err != nil {
			return err
		}
	}
	for i, o := range cfg.ChassisOffset {
		if !finite(o) {
			return loaderr.Errorf(loaderr.Path("chassisOffset", i), "set chassisOffset components to finite numbers", "vehicle3d: chassisOffset[%d] must be finite", i)
		}
	}
	for _, f := range []struct {
		name string
		v    float32
	}{
		{"engineForce", cfg.EngineForce},
		{"reverseForce", cfg.ReverseForce},
		{"brakeForce", cfg.BrakeForce},
		{"drag", cfg.Drag},
		{"downforce", cfg.Downforce},
		{"rollingResistance", cfg.RollingResistance},
		{"angularDamping", cfg.AngularDamping},
	} {
		if err := nonNegative(f.name, f.name, f.v); err != nil {
			return err
		}
	}
	for _, f := range []struct {
		name string
		v    float32
	}{
		{"maxSpeed", cfg.MaxSpeed},
		{"maxReverseSpeed", cfg.MaxReverseSpeed},
		{"steerRate", cfg.SteerRate},
	} {
		if err := positive(f.name, f.name, f.v); err != nil {
			return err
		}
	}
	if err := inRange("handbrakeGrip", cfg.HandbrakeGrip, 0, 1); err != nil {
		return err
	}
	if err := inRange("rollInfluence", cfg.RollInfluence, 0, 1); err != nil {
		return err
	}
	if err := inRange("maxSteerAngle", cfg.MaxSteerAngle, 0, 80); err != nil {
		return err
	}
	switch cfg.WheelCast {
	case "", WheelCastRay, WheelCastSphere, WheelCastCylinder:
	default:
		return loaderr.Errorf("wheelCast", `set wheelCast to "ray", "sphere", or "cylinder"`, "vehicle3d: unsupported wheelCast %q", cfg.WheelCast)
	}
	if err := inRange("ackermann", cfg.Ackermann, 0, 1); err != nil {
		return err
	}
	if err := zeroOrInRange("highSpeedSteerFactor", "highSpeedSteerFactor", cfg.HighSpeedSteerFactor, 0, 1); err != nil {
		return err
	}
	if err := validateSteerCurve(cfg.SteerCurve); err != nil {
		return err
	}
	if len(cfg.Wheels) == 0 {
		return loaderr.Errorf("wheels", "add at least one wheel under wheels", "vehicle3d: config has no wheels")
	}
	if len(cfg.Wheels) > maxWheels {
		return loaderr.Errorf("wheels", fmt.Sprintf("reduce wheels to at most %d entries", maxWheels), "vehicle3d: config has %d wheels (max %d)", len(cfg.Wheels), maxWheels)
	}
	seen := make(map[string]struct{}, len(cfg.Wheels))
	for i := range cfg.Wheels {
		w := &cfg.Wheels[i]
		wPath := loaderr.Path("wheels", i)
		if w.Name == "" {
			return loaderr.Errorf(loaderr.Join(wPath, "name"), "give the wheel a non-empty name", "vehicle3d: wheel %d has an empty name", i)
		}
		if _, dup := seen[w.Name]; dup {
			return loaderr.Errorf(loaderr.Join(wPath, "name"), "give each wheel a unique name", "vehicle3d: duplicate wheel name %q", w.Name)
		}
		seen[w.Name] = struct{}{}
		if err := w.validateAt(wPath); err != nil {
			return err
		}
	}
	if cfg.Track != nil && cfg.Motorcycle != nil {
		return loaderr.Errorf("motorcycle", "configure either track or motorcycle, not both", "vehicle3d: track and motorcycle cannot both be set")
	}
	if cfg.Track != nil && len(cfg.Differentials) > 0 {
		return loaderr.Errorf("differentials", "omit differentials when track is set; tracked mode uses belt differential steering", "vehicle3d: differentials cannot be combined with track")
	}
	if cfg.Track != nil && cfg.Assists != nil {
		return loaderr.Errorf("assists", "omit assists when track is set; ABS/TCS/ESC apply only to wheeled vehicles", "vehicle3d: assists cannot be combined with track")
	}
	if cfg.Track != nil && cfg.TireCurve != nil {
		return loaderr.Errorf("tireCurve", "omit tireCurve when track is set; tracked belts use track.lateralGripScale instead of wheeled tire curves", "vehicle3d: tireCurve cannot be combined with track")
	}
	if cfg.Motorcycle != nil && len(cfg.AntiRollBars) > 0 {
		return loaderr.Errorf("antiRollBars", "omit antiRollBars when motorcycle is set; single-track motorcycles have no left-right axles", "vehicle3d: antiRollBars cannot be combined with motorcycle")
	}
	if err := validateAntiRollBars(cfg.AntiRollBars, len(cfg.Wheels)); err != nil {
		return err
	}
	if cfg.TireCurve != nil {
		if err := cfg.TireCurve.validate(); err != nil {
			return err
		}
	}
	if err := validateDifferentials(cfg.Differentials, len(cfg.Wheels)); err != nil {
		return err
	}
	if cfg.Transmission != nil {
		if err := cfg.Transmission.validate(); err != nil {
			return err
		}
	}
	if cfg.Assists != nil {
		if err := cfg.Assists.validate(); err != nil {
			return err
		}
	}
	if cfg.Track != nil {
		if err := cfg.Track.validate(len(cfg.Wheels)); err != nil {
			return err
		}
	}
	if cfg.Motorcycle != nil {
		if err := cfg.Motorcycle.validate(len(cfg.Wheels)); err != nil {
			return err
		}
	}
	return nil
}

func validateSteerCurve(curve []SteerCurvePoint) error {
	if len(curve) == 0 {
		return nil
	}
	if len(curve) == 1 {
		return loaderr.Errorf("steerCurve", "provide at least 2 points in steerCurve, or omit it", "vehicle3d: steerCurve must have at least 2 points")
	}
	if len(curve) > maxSteerCurvePoints {
		return loaderr.Errorf("steerCurve", fmt.Sprintf("reduce steerCurve to at most %d points", maxSteerCurvePoints), "vehicle3d: steerCurve has %d points (max %d)", len(curve), maxSteerCurvePoints)
	}
	for i, pt := range curve {
		pPath := loaderr.Path("steerCurve", i)
		if err := nonNegative(loaderr.Join(pPath, "speed"), "speed", pt.Speed); err != nil {
			return err
		}
		if !finite(pt.Scale) || pt.Scale < 0 || pt.Scale > 1 {
			return loaderr.Errorf(loaderr.Join(pPath, "scale"), "set scale to a finite number in [0, 1]", "vehicle3d: steerCurve[%d].scale must be in [0, 1], got %v", i, pt.Scale)
		}
		if i > 0 && pt.Speed <= curve[i-1].Speed {
			return loaderr.Errorf(loaderr.Join(pPath, "speed"), "order steerCurve points by strictly ascending speed", "vehicle3d: steerCurve[%d].speed (%v) must be > steerCurve[%d].speed (%v)", i, pt.Speed, i-1, curve[i-1].Speed)
		}
	}
	return nil
}

func validateAntiRollBars(bars []AntiRollBarConfig, nWheels int) error {
	if len(bars) == 0 {
		return nil
	}
	used := make([]bool, nWheels)
	for i := range bars {
		b := &bars[i]
		bPath := loaderr.Path("antiRollBars", i)
		if b.LeftWheel < 0 || b.LeftWheel >= nWheels {
			return loaderr.Errorf(loaderr.Join(bPath, "leftWheel"), fmt.Sprintf("set leftWheel to a wheel index in [0, %d]", nWheels-1), "vehicle3d: antiRollBar %d: leftWheel %d out of range [0, %d]", i, b.LeftWheel, nWheels-1)
		}
		if b.RightWheel < 0 || b.RightWheel >= nWheels {
			return loaderr.Errorf(loaderr.Join(bPath, "rightWheel"), fmt.Sprintf("set rightWheel to a wheel index in [0, %d]", nWheels-1), "vehicle3d: antiRollBar %d: rightWheel %d out of range [0, %d]", i, b.RightWheel, nWheels-1)
		}
		if b.LeftWheel == b.RightWheel {
			return loaderr.Errorf(loaderr.Join(bPath, "rightWheel"), "use two distinct wheel indices for leftWheel and rightWheel", "vehicle3d: antiRollBar %d: leftWheel and rightWheel both reference wheel %d", i, b.LeftWheel)
		}
		if used[b.LeftWheel] {
			return loaderr.Errorf(loaderr.Join(bPath, "leftWheel"), "assign each wheel to at most one anti-roll bar", "vehicle3d: antiRollBar %d: duplicate wheel index %d", i, b.LeftWheel)
		}
		if used[b.RightWheel] {
			return loaderr.Errorf(loaderr.Join(bPath, "rightWheel"), "assign each wheel to at most one anti-roll bar", "vehicle3d: antiRollBar %d: duplicate wheel index %d", i, b.RightWheel)
		}
		used[b.LeftWheel] = true
		used[b.RightWheel] = true
		if err := nonNegative(loaderr.Join(bPath, "stiffness"), "stiffness", b.Stiffness); err != nil {
			return err
		}
	}
	return nil
}

func (tc *TireCurveConfig) effectiveLongitudinal() (peakSlip, peakGrip, slideSlip, slideGrip float32) {
	peakSlip = tc.LongitudinalPeakSlip
	if peakSlip == 0 {
		peakSlip = 0.12
	}
	peakGrip = tc.LongitudinalPeakGrip
	if peakGrip == 0 {
		peakGrip = 1.0
	}
	slideSlip = tc.LongitudinalSlideSlip
	if slideSlip == 0 {
		slideSlip = max(float32(0.6), min(float32(1.0), peakSlip+0.2))
	}
	slideGrip = tc.LongitudinalSlideGrip
	if slideGrip == 0 {
		slideGrip = float32(0.75 * peakGrip)
	}
	return peakSlip, peakGrip, slideSlip, slideGrip
}

func (tc *TireCurveConfig) effectiveLateral() (peakDeg, peakGrip, slideDeg, slideGrip float32) {
	peakDeg = tc.LateralPeakSlipAngle
	if peakDeg == 0 {
		peakDeg = 10
	}
	peakGrip = tc.LateralPeakGrip
	if peakGrip == 0 {
		peakGrip = 1.0
	}
	slideDeg = tc.LateralSlideSlipAngle
	if slideDeg == 0 {
		slideDeg = max(float32(30), min(float32(90), peakDeg+15))
	}
	slideGrip = tc.LateralSlideGrip
	if slideGrip == 0 {
		slideGrip = float32(0.72 * peakGrip)
	}
	return peakDeg, peakGrip, slideDeg, slideGrip
}

func (tc *TireCurveConfig) validate() error {
	const base = "tireCurve"
	if err := zeroOrInRange(loaderr.Join(base, "longitudinalPeakSlip"), "longitudinalPeakSlip", tc.LongitudinalPeakSlip, 0, 0.99); err != nil {
		return err
	}
	if err := nonNegative(loaderr.Join(base, "longitudinalPeakGrip"), "longitudinalPeakGrip", tc.LongitudinalPeakGrip); err != nil {
		return err
	}
	if err := zeroOrInRange(loaderr.Join(base, "longitudinalSlideSlip"), "longitudinalSlideSlip", tc.LongitudinalSlideSlip, 0, 1); err != nil {
		return err
	}
	if err := nonNegative(loaderr.Join(base, "longitudinalSlideGrip"), "longitudinalSlideGrip", tc.LongitudinalSlideGrip); err != nil {
		return err
	}
	lPeakSlip, lPeakGrip, lSlideSlip, lSlideGrip := tc.effectiveLongitudinal()
	if lSlideSlip <= lPeakSlip {
		return loaderr.Errorf(loaderr.Join(base, "longitudinalSlideSlip"), "set longitudinalSlideSlip strictly above longitudinalPeakSlip", "vehicle3d: tireCurve: longitudinalSlideSlip (%v) must be > longitudinalPeakSlip (%v)", lSlideSlip, lPeakSlip)
	}
	if lSlideGrip > lPeakGrip {
		return loaderr.Errorf(loaderr.Join(base, "longitudinalSlideGrip"), "set longitudinalSlideGrip <= longitudinalPeakGrip", "vehicle3d: tireCurve: longitudinalSlideGrip (%v) must be <= longitudinalPeakGrip (%v)", lSlideGrip, lPeakGrip)
	}

	if err := zeroOrInRange(loaderr.Join(base, "lateralPeakSlipAngle"), "lateralPeakSlipAngle", tc.LateralPeakSlipAngle, 0, 60); err != nil {
		return err
	}
	if err := nonNegative(loaderr.Join(base, "lateralPeakGrip"), "lateralPeakGrip", tc.LateralPeakGrip); err != nil {
		return err
	}
	if err := zeroOrInRange(loaderr.Join(base, "lateralSlideSlipAngle"), "lateralSlideSlipAngle", tc.LateralSlideSlipAngle, 0, 90); err != nil {
		return err
	}
	if err := nonNegative(loaderr.Join(base, "lateralSlideGrip"), "lateralSlideGrip", tc.LateralSlideGrip); err != nil {
		return err
	}
	latPeakDeg, latPeakGrip, latSlideDeg, latSlideGrip := tc.effectiveLateral()
	if latSlideDeg <= latPeakDeg {
		return loaderr.Errorf(loaderr.Join(base, "lateralSlideSlipAngle"), "set lateralSlideSlipAngle strictly above lateralPeakSlipAngle", "vehicle3d: tireCurve: lateralSlideSlipAngle (%v) must be > lateralPeakSlipAngle (%v)", latSlideDeg, latPeakDeg)
	}
	if latSlideGrip > latPeakGrip {
		return loaderr.Errorf(loaderr.Join(base, "lateralSlideGrip"), "set lateralSlideGrip <= lateralPeakGrip", "vehicle3d: tireCurve: lateralSlideGrip (%v) must be <= lateralPeakGrip (%v)", latSlideGrip, latPeakGrip)
	}
	return nil
}

func validateDifferentials(diffs []DifferentialConfig, nWheels int) error {
	if len(diffs) == 0 {
		return nil
	}
	used := make([]bool, nWheels)
	for i := range diffs {
		d := &diffs[i]
		dPath := loaderr.Path("differentials", i)
		if d.LeftWheel < 0 || d.LeftWheel >= nWheels {
			return loaderr.Errorf(loaderr.Join(dPath, "leftWheel"), fmt.Sprintf("set leftWheel to a wheel index in [0, %d]", nWheels-1), "vehicle3d: differential %d: leftWheel %d out of range [0, %d]", i, d.LeftWheel, nWheels-1)
		}
		if d.RightWheel < 0 || d.RightWheel >= nWheels {
			return loaderr.Errorf(loaderr.Join(dPath, "rightWheel"), fmt.Sprintf("set rightWheel to a wheel index in [0, %d]", nWheels-1), "vehicle3d: differential %d: rightWheel %d out of range [0, %d]", i, d.RightWheel, nWheels-1)
		}
		if d.LeftWheel == d.RightWheel {
			return loaderr.Errorf(loaderr.Join(dPath, "rightWheel"), "use two distinct wheel indices for leftWheel and rightWheel", "vehicle3d: differential %d: leftWheel and rightWheel both reference wheel %d", i, d.LeftWheel)
		}
		if used[d.LeftWheel] {
			return loaderr.Errorf(loaderr.Join(dPath, "leftWheel"), "assign each wheel to at most one differential", "vehicle3d: differential %d: duplicate wheel index %d", i, d.LeftWheel)
		}
		if used[d.RightWheel] {
			return loaderr.Errorf(loaderr.Join(dPath, "rightWheel"), "assign each wheel to at most one differential", "vehicle3d: differential %d: duplicate wheel index %d", i, d.RightWheel)
		}
		used[d.LeftWheel] = true
		used[d.RightWheel] = true
		if err := nonNegative(loaderr.Join(dPath, "torqueSplit"), "torqueSplit", d.TorqueSplit); err != nil {
			return err
		}
		if err := nonNegative(loaderr.Join(dPath, "limitedSlipRatio"), "limitedSlipRatio", d.LimitedSlipRatio); err != nil {
			return err
		}
	}
	return nil
}

func (tr *TransmissionConfig) validate() error {
	const base = "transmission"
	switch tr.Mode {
	case "", TransmissionAuto, TransmissionManual:
	default:
		return loaderr.Errorf(loaderr.Join(base, "mode"), `set mode to "auto" or "manual"`, "vehicle3d: transmission: unsupported mode %q", tr.Mode)
	}
	if len(tr.GearRatios) == 0 {
		return loaderr.Errorf(loaderr.Join(base, "gearRatios"), "add at least one positive gear ratio under gearRatios", "vehicle3d: transmission: gearRatios must not be empty")
	}
	if len(tr.GearRatios) > maxGears {
		return loaderr.Errorf(loaderr.Join(base, "gearRatios"), fmt.Sprintf("reduce gearRatios to at most %d entries", maxGears), "vehicle3d: transmission: gearRatios has %d entries (max %d)", len(tr.GearRatios), maxGears)
	}
	for i, r := range tr.GearRatios {
		if err := positive(loaderr.Join(base, "gearRatios", i), fmt.Sprintf("gearRatios[%d]", i), r); err != nil {
			return err
		}
	}
	if err := nonNegative(loaderr.Join(base, "reverseRatio"), "reverseRatio", tr.ReverseRatio); err != nil {
		return err
	}
	if err := positive(loaderr.Join(base, "finalDrive"), "finalDrive", tr.FinalDrive); err != nil {
		return err
	}
	if err := positive(loaderr.Join(base, "minRPM"), "minRPM", tr.MinRPM); err != nil {
		return err
	}
	if !finite(tr.MaxRPM) || tr.MaxRPM <= tr.MinRPM {
		return loaderr.Errorf(loaderr.Join(base, "maxRPM"), "set maxRPM to a finite number > minRPM", "vehicle3d: transmission: maxRPM (%v) must be finite and > minRPM (%v)", tr.MaxRPM, tr.MinRPM)
	}
	if err := nonNegative(loaderr.Join(base, "shiftUpRPM"), "shiftUpRPM", tr.ShiftUpRPM); err != nil {
		return err
	}
	if tr.ShiftUpRPM > 0 && (tr.ShiftUpRPM <= tr.MinRPM || tr.ShiftUpRPM > tr.MaxRPM) {
		return loaderr.Errorf(loaderr.Join(base, "shiftUpRPM"), "set shiftUpRPM in (minRPM, maxRPM]", "vehicle3d: transmission: shiftUpRPM (%v) must be in (%v, %v]", tr.ShiftUpRPM, tr.MinRPM, tr.MaxRPM)
	}
	if err := nonNegative(loaderr.Join(base, "shiftDownRPM"), "shiftDownRPM", tr.ShiftDownRPM); err != nil {
		return err
	}
	if tr.ShiftDownRPM > 0 && (tr.ShiftDownRPM < tr.MinRPM || tr.ShiftDownRPM >= tr.MaxRPM) {
		return loaderr.Errorf(loaderr.Join(base, "shiftDownRPM"), "set shiftDownRPM in [minRPM, maxRPM)", "vehicle3d: transmission: shiftDownRPM (%v) must be in [%v, %v)", tr.ShiftDownRPM, tr.MinRPM, tr.MaxRPM)
	}
	upRPM, downRPM := tr.effectiveShiftRPMs()
	if downRPM >= upRPM {
		return loaderr.Errorf(loaderr.Join(base, "shiftDownRPM"), "set shiftDownRPM strictly below shiftUpRPM", "vehicle3d: transmission: shiftDownRPM (%v) must be < shiftUpRPM (%v)", downRPM, upRPM)
	}
	nShifts := len(tr.GearRatios) - 1
	if len(tr.ShiftUpSpeed) != 0 && len(tr.ShiftUpSpeed) != nShifts {
		return loaderr.Errorf(loaderr.Join(base, "shiftUpSpeed"), fmt.Sprintf("provide %d shiftUpSpeed entries (one per upshift)", nShifts), "vehicle3d: transmission: shiftUpSpeed length %d (want 0 or %d)", len(tr.ShiftUpSpeed), nShifts)
	}
	for i, s := range tr.ShiftUpSpeed {
		if err := positive(loaderr.Join(base, "shiftUpSpeed", i), fmt.Sprintf("shiftUpSpeed[%d]", i), s); err != nil {
			return err
		}
		if i > 0 && s <= tr.ShiftUpSpeed[i-1] {
			return loaderr.Errorf(loaderr.Join(base, "shiftUpSpeed", i), "order shiftUpSpeed strictly ascending", "vehicle3d: transmission: shiftUpSpeed[%d] (%v) must be > shiftUpSpeed[%d] (%v)", i, s, i-1, tr.ShiftUpSpeed[i-1])
		}
	}
	if len(tr.ShiftDownSpeed) != 0 && len(tr.ShiftDownSpeed) != nShifts {
		return loaderr.Errorf(loaderr.Join(base, "shiftDownSpeed"), fmt.Sprintf("provide %d shiftDownSpeed entries (one per downshift)", nShifts), "vehicle3d: transmission: shiftDownSpeed length %d (want 0 or %d)", len(tr.ShiftDownSpeed), nShifts)
	}
	for i, s := range tr.ShiftDownSpeed {
		if err := nonNegative(loaderr.Join(base, "shiftDownSpeed", i), fmt.Sprintf("shiftDownSpeed[%d]", i), s); err != nil {
			return err
		}
		if i > 0 && s < tr.ShiftDownSpeed[i-1] {
			return loaderr.Errorf(loaderr.Join(base, "shiftDownSpeed", i), "order shiftDownSpeed non-decreasing", "vehicle3d: transmission: shiftDownSpeed[%d] (%v) must be >= shiftDownSpeed[%d] (%v)", i, s, i-1, tr.ShiftDownSpeed[i-1])
		}
		if len(tr.ShiftUpSpeed) > 0 && s >= tr.ShiftUpSpeed[i] {
			return loaderr.Errorf(loaderr.Join(base, "shiftDownSpeed", i), "set each shiftDownSpeed strictly below the matching shiftUpSpeed", "vehicle3d: transmission: shiftDownSpeed[%d] (%v) must be < shiftUpSpeed[%d] (%v)", i, s, i, tr.ShiftUpSpeed[i])
		}
	}
	if err := nonNegative(loaderr.Join(base, "shiftTime"), "shiftTime", tr.ShiftTime); err != nil {
		return err
	}
	if err := nonNegative(loaderr.Join(base, "shiftCooldown"), "shiftCooldown", tr.ShiftCooldown); err != nil {
		return err
	}
	if err := nonNegative(loaderr.Join(base, "peakTorque"), "peakTorque", tr.PeakTorque); err != nil {
		return err
	}
	if err := zeroOrInRange(loaderr.Join(base, "efficiency"), "efficiency", tr.Efficiency, 0, 1); err != nil {
		return err
	}
	if len(tr.TorqueCurve) == 1 {
		return loaderr.Errorf(loaderr.Join(base, "torqueCurve"), "provide at least 2 points in torqueCurve, or omit it", "vehicle3d: transmission: torqueCurve must have at least 2 points")
	}
	for i, pt := range tr.TorqueCurve {
		pPath := loaderr.Join(base, "torqueCurve", i)
		if err := nonNegative(loaderr.Join(pPath, "rpm"), "rpm", pt.RPM); err != nil {
			return err
		}
		if err := nonNegative(loaderr.Join(pPath, "torque"), "torque", pt.Torque); err != nil {
			return err
		}
		if i > 0 && pt.RPM <= tr.TorqueCurve[i-1].RPM {
			return loaderr.Errorf(loaderr.Join(pPath, "rpm"), "order torqueCurve points by strictly ascending rpm", "vehicle3d: transmission: torqueCurve[%d].rpm (%v) must be > torqueCurve[%d].rpm (%v)", i, pt.RPM, i-1, tr.TorqueCurve[i-1].RPM)
		}
	}
	return nil
}

func (tr *TransmissionConfig) effectiveShiftRPMs() (up, down float32) {
	span := tr.MaxRPM - tr.MinRPM
	up = tr.ShiftUpRPM
	if up == 0 {
		up = tr.MinRPM + float32(0.85*span)
	}
	down = tr.ShiftDownRPM
	if down == 0 {
		down = tr.MinRPM + float32(0.35*span)
	}
	return up, down
}

func (a *AssistsConfig) validate() error {
	if err := zeroOrInRange("assists.abs.slipThreshold", "abs.slipThreshold", a.ABS.SlipThreshold, 0, 1); err != nil {
		return err
	}
	if err := nonNegative("assists.abs.minSpeed", "abs.minSpeed", a.ABS.MinSpeed); err != nil {
		return err
	}
	if err := zeroOrInRange("assists.abs.releaseFactor", "abs.releaseFactor", a.ABS.ReleaseFactor, 0, 1); err != nil {
		return err
	}
	if err := zeroOrInRange("assists.tcs.slipThreshold", "tcs.slipThreshold", a.TCS.SlipThreshold, 0, 1); err != nil {
		return err
	}
	if err := zeroOrInRange("assists.tcs.maxCut", "tcs.maxCut", a.TCS.MaxCut, 0, 1); err != nil {
		return err
	}
	if err := nonNegative("assists.esc.yawRateGain", "esc.yawRateGain", a.ESC.YawRateGain); err != nil {
		return err
	}
	if err := nonNegative("assists.esc.deadzone", "esc.deadzone", a.ESC.Deadzone); err != nil {
		return err
	}
	if err := zeroOrInRange("assists.esc.maxBrake", "esc.maxBrake", a.ESC.MaxBrake, 0, 1); err != nil {
		return err
	}
	if err := nonNegative("assists.esc.minSpeed", "esc.minSpeed", a.ESC.MinSpeed); err != nil {
		return err
	}
	return nil
}

func (tc *TrackConfig) validate(nWheels int) error {
	const base = "track"
	if len(tc.LeftWheels) == 0 {
		return loaderr.Errorf(loaderr.Join(base, "leftWheels"), "add at least one wheel index to leftWheels", "vehicle3d: track: leftWheels must not be empty")
	}
	if len(tc.RightWheels) == 0 {
		return loaderr.Errorf(loaderr.Join(base, "rightWheels"), "add at least one wheel index to rightWheels", "vehicle3d: track: rightWheels must not be empty")
	}
	used := make([]bool, nWheels)
	for i, idx := range tc.LeftWheels {
		if idx < 0 || idx >= nWheels {
			return loaderr.Errorf(loaderr.Join(base, "leftWheels", i), fmt.Sprintf("set leftWheels[%d] to a wheel index in [0, %d]", i, nWheels-1), "vehicle3d: track: leftWheels[%d] = %d out of range [0, %d]", i, idx, nWheels-1)
		}
		if used[idx] {
			return loaderr.Errorf(loaderr.Join(base, "leftWheels", i), "list each wheel index at most once across leftWheels and rightWheels", "vehicle3d: track: duplicate wheel index %d in leftWheels", idx)
		}
		used[idx] = true
	}
	for i, idx := range tc.RightWheels {
		if idx < 0 || idx >= nWheels {
			return loaderr.Errorf(loaderr.Join(base, "rightWheels", i), fmt.Sprintf("set rightWheels[%d] to a wheel index in [0, %d]", i, nWheels-1), "vehicle3d: track: rightWheels[%d] = %d out of range [0, %d]", i, idx, nWheels-1)
		}
		if used[idx] {
			return loaderr.Errorf(loaderr.Join(base, "rightWheels", i), "list each wheel index at most once across leftWheels and rightWheels", "vehicle3d: track: duplicate wheel index %d in rightWheels", idx)
		}
		used[idx] = true
	}
	if err := nonNegative(loaderr.Join(base, "turnTorqueScale"), "turnTorqueScale", tc.TurnTorqueScale); err != nil {
		return err
	}
	if err := nonNegative(loaderr.Join(base, "pivotSpeedThreshold"), "pivotSpeedThreshold", tc.PivotSpeedThreshold); err != nil {
		return err
	}
	if err := nonNegative(loaderr.Join(base, "trackInertia"), "trackInertia", tc.TrackInertia); err != nil {
		return err
	}
	if err := nonNegative(loaderr.Join(base, "lateralGripScale"), "lateralGripScale", tc.LateralGripScale); err != nil {
		return err
	}
	return nil
}

func (mc *MotorcycleConfig) validate(nWheels int) error {
	const base = "motorcycle"
	if nWheels != 2 {
		return loaderr.Errorf("wheels", "configure exactly 2 wheels (front and rear) when motorcycle is set", "vehicle3d: motorcycle requires exactly 2 wheels, got %d", nWheels)
	}
	if err := zeroOrInRange(loaderr.Join(base, "maxLeanAngle"), "maxLeanAngle", mc.MaxLeanAngle, 0, 65); err != nil {
		return err
	}
	if err := nonNegative(loaderr.Join(base, "leanSpring"), "leanSpring", mc.LeanSpring); err != nil {
		return err
	}
	if err := nonNegative(loaderr.Join(base, "leanDamping"), "leanDamping", mc.LeanDamping); err != nil {
		return err
	}
	if err := nonNegative(loaderr.Join(base, "leanSmoothing"), "leanSmoothing", mc.LeanSmoothing); err != nil {
		return err
	}
	if err := nonNegative(loaderr.Join(base, "counterSteerSpeed"), "counterSteerSpeed", mc.CounterSteerSpeed); err != nil {
		return err
	}
	if err := nonNegative(loaderr.Join(base, "counterSteerGain"), "counterSteerGain", mc.CounterSteerGain); err != nil {
		return err
	}
	if err := zeroOrInRange(loaderr.Join(base, "minSteerFactor"), "minSteerFactor", mc.MinSteerFactor, 0, 1); err != nil {
		return err
	}
	return nil
}

func zeroOrInRange(field, name string, v, lo, hi float32) error {
	if !finite(v) || (v != 0 && (v <= lo || v > hi)) {
		return loaderr.Errorf(field, fmt.Sprintf("set %s to 0 (default) or a finite number in (%v, %v]", name, lo, hi), "vehicle3d: %s must be 0 or in (%v, %v], got %v", name, lo, hi, v)
	}
	return nil
}

func cloneConfig(cfg Config) Config {
	out := cfg
	out.Wheels = append([]WheelConfig(nil), cfg.Wheels...)
	if len(cfg.SteerCurve) > 0 {
		out.SteerCurve = append([]SteerCurvePoint(nil), cfg.SteerCurve...)
	} else {
		out.SteerCurve = nil
	}
	if len(cfg.AntiRollBars) > 0 {
		out.AntiRollBars = append([]AntiRollBarConfig(nil), cfg.AntiRollBars...)
	} else {
		out.AntiRollBars = nil
	}
	if cfg.TireCurve != nil {
		tc := *cfg.TireCurve
		out.TireCurve = &tc
	}
	if len(cfg.Differentials) > 0 {
		out.Differentials = append([]DifferentialConfig(nil), cfg.Differentials...)
	} else {
		out.Differentials = nil
	}
	if cfg.Transmission != nil {
		tr := *cfg.Transmission
		tr.GearRatios = append([]float32(nil), tr.GearRatios...)
		if len(tr.ShiftUpSpeed) > 0 {
			tr.ShiftUpSpeed = append([]float32(nil), tr.ShiftUpSpeed...)
		} else {
			tr.ShiftUpSpeed = nil
		}
		if len(tr.ShiftDownSpeed) > 0 {
			tr.ShiftDownSpeed = append([]float32(nil), tr.ShiftDownSpeed...)
		} else {
			tr.ShiftDownSpeed = nil
		}
		if len(tr.TorqueCurve) > 0 {
			tr.TorqueCurve = append([]TorquePoint(nil), tr.TorqueCurve...)
		} else {
			tr.TorqueCurve = nil
		}
		out.Transmission = &tr
	}
	if cfg.Assists != nil {
		a := *cfg.Assists
		out.Assists = &a
	}
	if cfg.Track != nil {
		tc := *cfg.Track
		tc.LeftWheels = append([]int(nil), tc.LeftWheels...)
		tc.RightWheels = append([]int(nil), tc.RightWheels...)
		out.Track = &tc
	}
	if cfg.Motorcycle != nil {
		mc := *cfg.Motorcycle
		out.Motorcycle = &mc
	}
	return out
}

func normalizeConfig(cfg *Config) {
	if len(cfg.SteerCurve) == 0 {
		cfg.SteerCurve = nil
	}
	if len(cfg.AntiRollBars) == 0 {
		cfg.AntiRollBars = nil
	}
	if len(cfg.Differentials) == 0 {
		cfg.Differentials = nil
	}
	if cfg.Transmission != nil {
		if len(cfg.Transmission.ShiftUpSpeed) == 0 {
			cfg.Transmission.ShiftUpSpeed = nil
		}
		if len(cfg.Transmission.ShiftDownSpeed) == 0 {
			cfg.Transmission.ShiftDownSpeed = nil
		}
		if len(cfg.Transmission.TorqueCurve) == 0 {
			cfg.Transmission.TorqueCurve = nil
		}
	}
}

func (w *WheelConfig) validateAt(wPath string) error {
	for i, a := range w.Anchor {
		if !finite(a) {
			return loaderr.Errorf(loaderr.Join(wPath, "anchor", i), "set anchor components to finite numbers", "vehicle3d: wheel %q: anchor[%d] must be finite", w.Name, i)
		}
	}
	if !finite(w.Radius) || w.Radius <= 0 {
		return loaderr.Errorf(loaderr.Join(wPath, "radius"), "set radius to a finite number > 0", "vehicle3d: wheel %q: radius must be finite and > 0, got %v", w.Name, w.Radius)
	}
	if !finite(w.Stiffness) || w.Stiffness <= 0 {
		return loaderr.Errorf(loaderr.Join(wPath, "stiffness"), "set stiffness to a finite number > 0", "vehicle3d: wheel %q: stiffness must be finite and > 0, got %v", w.Name, w.Stiffness)
	}
	if !finite(w.Width) || w.Width < 0 || (w.Width > 0 && w.Width < minWheelWidth) {
		return loaderr.Errorf(loaderr.Join(wPath, "width"), fmt.Sprintf("set width to 0 (default) or a finite number >= %g", minWheelWidth), "vehicle3d: wheel %q: width must be 0 or >= %g, got %v", w.Name, minWheelWidth, w.Width)
	}
	for _, f := range []struct {
		name string
		v    float32
	}{
		{"restLength", w.RestLength},
		{"damping", w.Damping},
		{"maxForce", w.MaxForce},
		{"friction", w.Friction},
	} {
		if !finite(f.v) || f.v < 0 {
			return loaderr.Errorf(loaderr.Join(wPath, f.name), fmt.Sprintf("set %s to a finite number >= 0", f.name), "vehicle3d: wheel %q: %s must be finite and >= 0, got %v", w.Name, f.name, f.v)
		}
	}
	return nil
}

func finite(v float32) bool {
	return !math.IsNaN(float64(v)) && !math.IsInf(float64(v), 0)
}

func positive(field, name string, v float32) error {
	if !finite(v) || v <= 0 {
		return loaderr.Errorf(field, fmt.Sprintf("set %s to a finite number > 0", name), "vehicle3d: %s must be finite and > 0, got %v", name, v)
	}
	return nil
}

func nonNegative(field, name string, v float32) error {
	if !finite(v) || v < 0 {
		return loaderr.Errorf(field, fmt.Sprintf("set %s to a finite number >= 0", name), "vehicle3d: %s must be finite and >= 0, got %v", name, v)
	}
	return nil
}

func inRange(name string, v, lo, hi float32) error {
	if !finite(v) || v < lo || v > hi {
		return loaderr.Errorf(name, fmt.Sprintf("set %s to a finite number in [%v, %v]", name, lo, hi), "vehicle3d: %s must be in [%v, %v], got %v", name, lo, hi, v)
	}
	return nil
}

// ParseConfig decodes a YAML car Config and validates it. Unknown fields and trailing YAML documents are rejected.
func ParseConfig(data []byte) (Config, error) {
	cfg, err := parseConfig(data)
	if err != nil {
		return Config{}, loaderr.Locate(err, "", data, fixVehicleConfig)
	}
	return cfg, nil
}

func parseConfig(data []byte) (Config, error) {
	var cfg Config
	if err := decodeStrict(data, &cfg, fixVehicleConfig); err != nil {
		return Config{}, err
	}
	if err := cfg.Validate(); err != nil {
		return Config{}, err
	}
	normalizeConfig(&cfg)
	yamlzero.Normalize(&cfg)
	return cfg, nil
}

// EncodeConfig validates cfg and serializes it as deterministic 2-space YAML that ParseConfig reads back unchanged.
func EncodeConfig(cfg Config) ([]byte, error) {
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	data, err := encodeYAML(&cfg)
	if err != nil {
		return nil, fmt.Errorf("vehicle3d: config: %w", err)
	}
	return data, nil
}

func decodeStrict(data []byte, out any, fix string) error {
	if len(bytes.TrimSpace(data)) == 0 {
		return loaderr.Errorf("", fix, "vehicle3d: empty document")
	}
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	if err := dec.Decode(out); err != nil {
		return fmt.Errorf("vehicle3d: decode: %w", err)
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		if err == nil {
			return loaderr.Errorf("", "keep one YAML document in the file; remove the trailing --- document", "vehicle3d: unexpected trailing YAML document")
		}
		return fmt.Errorf("vehicle3d: decode: %w", err)
	}
	return nil
}

func encodeYAML(v any) ([]byte, error) {
	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(yamlzero.Clean(v)); err != nil {
		_ = enc.Close()
		return nil, fmt.Errorf("encode: %w", err)
	}
	if err := enc.Close(); err != nil {
		return nil, fmt.Errorf("encode: %w", err)
	}
	return buf.Bytes(), nil
}
