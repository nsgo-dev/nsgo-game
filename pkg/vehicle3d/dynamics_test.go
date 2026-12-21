package vehicle3d_test

import (
	"encoding/json"
	"math"
	"reflect"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/physics3d"
	"github.com/nsgo-dev/nsgo-game/pkg/vehicle3d"
)

type flatTestVoxelGrid struct {
	size float32
	minX int
	maxX int
	minZ int
	maxZ int
	maxY int
}

func (g flatTestVoxelGrid) VoxelSize() float32 { return g.size }

func (g flatTestVoxelGrid) IsSolid(x, y, z int) bool {
	return x >= g.minX && x <= g.maxX && z >= g.minZ && z <= g.maxZ && y <= g.maxY && y >= g.maxY-2
}

func TestDynamicsConfigRoundTripAndCopyIsolation(t *testing.T) {
	fullCfg := vehicle3d.ReferenceConfig()
	fullCfg.WheelCast = vehicle3d.WheelCastCylinder
	fullCfg.Downforce = 2.5
	fullCfg.Ackermann = 0.85
	fullCfg.HighSpeedSteerFactor = 0.35
	fullCfg.SteerCurve = []vehicle3d.SteerCurvePoint{
		{Speed: 0, Scale: 1.0},
		{Speed: 15, Scale: 0.7},
		{Speed: 35, Scale: 0.25},
	}
	fullCfg.Wheels[0].Width = 0.24
	fullCfg.Wheels[1].Width = 0.24
	fullCfg.Wheels[2].Width = 0.28
	fullCfg.Wheels[3].Width = 0.28
	fullCfg.AntiRollBars = []vehicle3d.AntiRollBarConfig{
		{LeftWheel: 0, RightWheel: 1, Stiffness: 18000},
		{LeftWheel: 2, RightWheel: 3, Stiffness: 15000},
	}
	fullCfg.TireCurve = &vehicle3d.TireCurveConfig{
		LongitudinalPeakSlip:  0.14,
		LongitudinalPeakGrip:  1.1,
		LongitudinalSlideSlip: 0.65,
		LongitudinalSlideGrip: 0.78,
		LateralPeakSlipAngle:  11,
		LateralPeakGrip:       1.05,
		LateralSlideSlipAngle: 32,
		LateralSlideGrip:      0.72,
	}

	emptyCurveCfg := vehicle3d.ReferenceConfig()
	emptyCurveCfg.WheelCast = vehicle3d.WheelCastSphere
	emptyCurveCfg.TireCurve = &vehicle3d.TireCurveConfig{}

	for name, cfg := range map[string]vehicle3d.Config{
		"full-dynamics": fullCfg,
		"empty-curve":   emptyCurveCfg,
	} {
		t.Run(name, func(t *testing.T) {
			raw, err := vehicle3d.EncodeConfig(cfg)
			if err != nil {
				t.Fatalf("EncodeConfig: %v", err)
			}
			got, err := vehicle3d.ParseConfig(raw)
			if err != nil {
				t.Fatalf("ParseConfig: %v\n%s", err, raw)
			}
			if !reflect.DeepEqual(got, cfg) {
				t.Fatalf("round-trip mismatch:\n got %+v\nwant %+v", got, cfg)
			}
			again, err := vehicle3d.EncodeConfig(got)
			if err != nil {
				t.Fatalf("second EncodeConfig: %v", err)
			}
			if string(raw) != string(again) {
				t.Fatal("EncodeConfig is not deterministic")
			}
		})
	}

	// Verify New and Config deep-copy all new slices and sub-config pointers.
	w := physics3d.NewWorld()
	car, err := vehicle3d.New(w, fullCfg, physics3d.Vec3{Y: 1}, physics3d.QuatIdentity())
	if err != nil {
		t.Fatalf("vehicle3d.New: %v", err)
	}
	fullCfg.AntiRollBars[0].Stiffness = 999999
	fullCfg.SteerCurve[0].Scale = 0.01
	fullCfg.TireCurve.LongitudinalPeakGrip = 9.9
	gotCfg := car.Config()
	if gotCfg.AntiRollBars[0].Stiffness == 999999 || gotCfg.SteerCurve[0].Scale == 0.01 || gotCfg.TireCurve.LongitudinalPeakGrip == 9.9 {
		t.Fatal("Vehicle shared mutable dynamics config state with caller")
	}
	gotCfg.AntiRollBars[0].Stiffness = 123
	gotCfg.SteerCurve[1].Scale = 0.1
	gotCfg.TireCurve.LateralPeakGrip = 7.7
	if c2 := car.Config(); c2.AntiRollBars[0].Stiffness == 123 || c2.SteerCurve[1].Scale == 0.1 || c2.TireCurve.LateralPeakGrip == 7.7 {
		t.Fatal("mutating Vehicle.Config() return value mutated internal dynamics config")
	}
}

func TestDynamicsConfigValidateRejectsInvalid(t *testing.T) {
	nan := float32(math.NaN())
	inf := float32(math.Inf(1))

	cases := map[string]func(*vehicle3d.Config){
		"bad wheelCast":   func(c *vehicle3d.Config) { c.WheelCast = "box" },
		"neg width":       func(c *vehicle3d.Config) { c.Wheels[0].Width = -0.1 },
		"tiny width 1e-7": func(c *vehicle3d.Config) { c.Wheels[0].Width = 1e-7 },
		"tiny width 5e-4": func(c *vehicle3d.Config) { c.Wheels[0].Width = 5e-4 },
		"nan width":       func(c *vehicle3d.Config) { c.Wheels[0].Width = nan },
		"moto with arb": func(c *vehicle3d.Config) {
			c.Wheels = c.Wheels[:2]
			c.Motorcycle = &vehicle3d.MotorcycleConfig{}
			c.AntiRollBars = []vehicle3d.AntiRollBarConfig{{LeftWheel: 0, RightWheel: 1, Stiffness: 5000}}
		},
		"track with tireCurve": func(c *vehicle3d.Config) {
			c.Track = &vehicle3d.TrackConfig{LeftWheels: []int{0, 2}, RightWheels: []int{1, 3}}
			c.TireCurve = &vehicle3d.TireCurveConfig{}
		},
		"neg downforce":      func(c *vehicle3d.Config) { c.Downforce = -1 },
		"inf downforce":      func(c *vehicle3d.Config) { c.Downforce = inf },
		"neg ackermann":      func(c *vehicle3d.Config) { c.Ackermann = -0.1 },
		"ackermann > 1":      func(c *vehicle3d.Config) { c.Ackermann = 1.2 },
		"nan ackermann":      func(c *vehicle3d.Config) { c.Ackermann = nan },
		"neg highSpeedSteer": func(c *vehicle3d.Config) { c.HighSpeedSteerFactor = -0.1 },
		"highSpeedSteer > 1": func(c *vehicle3d.Config) { c.HighSpeedSteerFactor = 1.5 },
		"steerCurve 1 pt":    func(c *vehicle3d.Config) { c.SteerCurve = []vehicle3d.SteerCurvePoint{{Speed: 0, Scale: 1}} },
		"steerCurve unsorted": func(c *vehicle3d.Config) {
			c.SteerCurve = []vehicle3d.SteerCurvePoint{{Speed: 10, Scale: 1}, {Speed: 10, Scale: 0.5}}
		},
		"steerCurve neg speed": func(c *vehicle3d.Config) {
			c.SteerCurve = []vehicle3d.SteerCurvePoint{{Speed: -1, Scale: 1}, {Speed: 10, Scale: 0.5}}
		},
		"steerCurve scale > 1": func(c *vehicle3d.Config) {
			c.SteerCurve = []vehicle3d.SteerCurvePoint{{Speed: 0, Scale: 1.2}, {Speed: 10, Scale: 0.5}}
		},
		"steerCurve too many": func(c *vehicle3d.Config) { c.SteerCurve = make([]vehicle3d.SteerCurvePoint, 33) },
		"arb left oob": func(c *vehicle3d.Config) {
			c.AntiRollBars = []vehicle3d.AntiRollBarConfig{{LeftWheel: -1, RightWheel: 1, Stiffness: 1000}}
		},
		"arb right oob": func(c *vehicle3d.Config) {
			c.AntiRollBars = []vehicle3d.AntiRollBarConfig{{LeftWheel: 0, RightWheel: 4, Stiffness: 1000}}
		},
		"arb same wheel": func(c *vehicle3d.Config) {
			c.AntiRollBars = []vehicle3d.AntiRollBarConfig{{LeftWheel: 1, RightWheel: 1, Stiffness: 1000}}
		},
		"arb duplicate wheel": func(c *vehicle3d.Config) {
			c.AntiRollBars = []vehicle3d.AntiRollBarConfig{{LeftWheel: 0, RightWheel: 1, Stiffness: 1000}, {LeftWheel: 1, RightWheel: 2, Stiffness: 1000}}
		},
		"arb neg stiffness": func(c *vehicle3d.Config) {
			c.AntiRollBars = []vehicle3d.AntiRollBarConfig{{LeftWheel: 0, RightWheel: 1, Stiffness: -10}}
		},
		"arb nan stiffness": func(c *vehicle3d.Config) {
			c.AntiRollBars = []vehicle3d.AntiRollBarConfig{{LeftWheel: 0, RightWheel: 1, Stiffness: nan}}
		},
		"tire longPeak > 0.99": func(c *vehicle3d.Config) { c.TireCurve = &vehicle3d.TireCurveConfig{LongitudinalPeakSlip: 1.0} },
		"tire longSlide <= peak": func(c *vehicle3d.Config) {
			c.TireCurve = &vehicle3d.TireCurveConfig{LongitudinalPeakSlip: 0.3, LongitudinalSlideSlip: 0.3}
		},
		"tire longSlideGrip > pk": func(c *vehicle3d.Config) {
			c.TireCurve = &vehicle3d.TireCurveConfig{LongitudinalPeakGrip: 1.0, LongitudinalSlideGrip: 1.2}
		},
		"tire latPeak > 60": func(c *vehicle3d.Config) { c.TireCurve = &vehicle3d.TireCurveConfig{LateralPeakSlipAngle: 65} },
		"tire latSlide <= peak": func(c *vehicle3d.Config) {
			c.TireCurve = &vehicle3d.TireCurveConfig{LateralPeakSlipAngle: 15, LateralSlideSlipAngle: 10}
		},
		"tire latSlideGrip > pk": func(c *vehicle3d.Config) {
			c.TireCurve = &vehicle3d.TireCurveConfig{LateralPeakGrip: 1.0, LateralSlideGrip: 1.1}
		},
		"tire neg grip": func(c *vehicle3d.Config) { c.TireCurve = &vehicle3d.TireCurveConfig{LateralPeakGrip: -0.5} },
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			cfg := vehicle3d.ReferenceConfig()
			mutate(&cfg)
			if err := cfg.Validate(); err == nil {
				t.Errorf("%s: Validate accepted invalid config", name)
			}
			if _, err := vehicle3d.EncodeConfig(cfg); err == nil {
				t.Errorf("%s: EncodeConfig accepted invalid config", name)
			}
		})
	}
}

func TestParseConfigRejectsUnknownDynamicsFields(t *testing.T) {
	cfg := vehicle3d.ReferenceConfig()
	cfg.AntiRollBars = []vehicle3d.AntiRollBarConfig{{LeftWheel: 0, RightWheel: 1, Stiffness: 15000}}
	cfg.SteerCurve = []vehicle3d.SteerCurvePoint{{Speed: 0, Scale: 1}, {Speed: 30, Scale: 0.3}}
	cfg.TireCurve = &vehicle3d.TireCurveConfig{LongitudinalPeakSlip: 0.12}
	raw, err := vehicle3d.EncodeConfig(cfg)
	if err != nil {
		t.Fatal(err)
	}
	base := string(raw)

	docs := map[string]string{
		"antiRollBars": strings.Replace(base, "stiffness: 15000", "stiffness: 15000\n    bogusArb: 1", 1),
		"steerCurve":   strings.Replace(base, "scale: 0.3", "scale: 0.3\n    bogusSteer: 1", 1),
		"tireCurve":    strings.Replace(base, "longitudinalPeakSlip: 0.12", "longitudinalPeakSlip: 0.12\n  bogusTire: 1", 1),
	}
	for name, doc := range docs {
		t.Run(name, func(t *testing.T) {
			if _, err := vehicle3d.ParseConfig([]byte(doc)); err == nil {
				t.Fatalf("ParseConfig accepted unknown field in %s", name)
			}
		})
	}
}

func TestWheelSphereAndCylinderCastsClimbCurbAndSpanCrack(t *testing.T) {
	// 1. Curb climbing: a 0.20 m step sits ahead of a vehicle whose front wheels extend
	// past the lower bumper (bottom at ~0.15 m, 5 cm below the 0.20 m curb top).
	// Single-ray casts cannot detect the step before the axle crosses it, so the bumper
	// hits the vertical curb face and stalls; sphere and cylinder casts engage the curb
	// edge ahead of the axle and smoothly lift the chassis onto the curb.
	runCurb := func(mode vehicle3d.WheelCastMode) (finalZ float32, climbed bool) {
		w := physics3d.NewWorld()
		w.AddBody(physics3d.NewStaticBody(box(50, 1, 100), physics3d.Vec3{Y: -1}))
		// Curb slab starting at z = -8, top at y = 0.20.
		w.AddBody(physics3d.NewStaticBody(box(20, 0.10, 20), physics3d.Vec3{Y: 0.10, Z: -28}))

		cfg := vehicle3d.ReferenceConfig()
		cfg.WheelCast = mode
		cfg.ChassisHalfExtents = [3]float32{0.85, 0.25, 1.35}
		cfg.ChassisOffset = [3]float32{0, -0.25, 0}
		for i := range cfg.Wheels {
			cfg.Wheels[i].Width = 0.24
			cfg.Wheels[i].Drive = true
		}
		car, err := vehicle3d.New(w, cfg, physics3d.Vec3{Y: 0.65}, physics3d.QuatIdentity())
		if err != nil {
			t.Fatal(err)
		}
		drive(w, car, vehicle3d.Input{}, rate)
		drive(w, car, vehicle3d.Input{Throttle: 0.40}, 7*rate)
		return car.Body.Pos.Z, car.Body.Pos.Z < -12 && car.Body.Pos.Y > 0.76
	}

	rayZ, rayClimbed := runCurb(vehicle3d.WheelCastRay)
	sphereZ, sphereClimbed := runCurb(vehicle3d.WheelCastSphere)
	cylZ, cylClimbed := runCurb(vehicle3d.WheelCastCylinder)

	if rayClimbed {
		t.Fatalf("expected single-ray cast to snag on curb, but ray reached z=%v", rayZ)
	}
	if !sphereClimbed {
		t.Fatalf("sphere wheel cast failed to climb curb smoothly: z=%v (ray z=%v)", sphereZ, rayZ)
	}
	if !cylClimbed {
		t.Fatalf("cylinder wheel cast failed to climb curb smoothly: z=%v (ray z=%v)", cylZ, rayZ)
	}

	// 2. Narrow crack bridging: a 0.14 m gap between road slabs (smaller than wheel diameter 0.70 m).
	// Single-ray drops out of contact over the gap; sphere and cylinder casts maintain contact.
	runCrack := func(mode vehicle3d.WheelCastMode) (droppedSteps int) {
		w := physics3d.NewWorld()
		// Slab A: z in [-6.0, +40.0], Slab B: z in [-46.14, -6.14] => 0.14 m crack in [-6.14, -6.0].
		w.AddBody(physics3d.NewStaticBody(box(20, 1, 23), physics3d.Vec3{Y: -1, Z: 17}))
		w.AddBody(physics3d.NewStaticBody(box(20, 1, 20), physics3d.Vec3{Y: -1, Z: -26.14}))

		cfg := vehicle3d.ReferenceConfig()
		cfg.WheelCast = mode
		for i := range cfg.Wheels {
			cfg.Wheels[i].Width = 0.24
		}
		car, err := vehicle3d.New(w, cfg, physics3d.Vec3{Y: 0.65}, physics3d.QuatIdentity())
		if err != nil {
			t.Fatal(err)
		}
		drive(w, car, vehicle3d.Input{}, rate)
		for range 3 * rate {
			car.SetInput(vehicle3d.Input{Throttle: 0.35})
			car.Step(w, dt)
			w.Step(dt)
			if car.Body.Pos.Z < -3 && car.Body.Pos.Z > -10 && car.Grounded() < 4 {
				droppedSteps++
			}
		}
		return droppedSteps
	}

	if d := runCrack(vehicle3d.WheelCastRay); d == 0 {
		t.Fatal("expected single-ray cast to lose contact over the narrow crack")
	}
	if d := runCrack(vehicle3d.WheelCastSphere); d != 0 {
		t.Fatalf("sphere wheel cast dropped into narrow crack for %d steps", d)
	}
	if d := runCrack(vehicle3d.WheelCastCylinder); d != 0 {
		t.Fatalf("cylinder wheel cast dropped into narrow crack for %d steps", d)
	}

	// 3. Cylinder width contact: a thin beam offset laterally by 0.08 m from the wheel centerline
	// is hit by a 0.24 m wide cylinder cast, whereas a centerline ray misses it.
	for _, mode := range []vehicle3d.WheelCastMode{vehicle3d.WheelCastRay, vehicle3d.WheelCastCylinder} {
		w := physics3d.NewWorld()
		// Support only under front-left wheel shifted +0.08 m in X (half-width 0.04 m -> [x+0.04, x+0.12]).
		// Wheel 0 anchor X = -0.8 => strip spans [-0.76, -0.68], missing centerline x = -0.80.
		w.AddBody(physics3d.NewStaticBody(box(0.04, 1, 5), physics3d.Vec3{X: -0.72, Y: -1, Z: -1.3}))
		cfg := vehicle3d.ReferenceConfig()
		cfg.WheelCast = mode
		cfg.Wheels[0].Width = 0.24
		car, err := vehicle3d.New(w, cfg, physics3d.Vec3{Y: 0.65}, physics3d.QuatIdentity())
		if err != nil {
			t.Fatal(err)
		}
		car.Step(w, dt)
		if mode == vehicle3d.WheelCastRay && car.Wheels[0].Contact {
			t.Fatal("ray cast unexpectedly hit laterally offset beam")
		}
		if mode == vehicle3d.WheelCastCylinder && !car.Wheels[0].Contact {
			t.Fatal("cylinder cast missed beam inside tire width")
		}
	}

	// 4. Vertical side wall right next to a wheel sphere/cylinder must not generate upward launch force
	// when no ground exists, AND must not mask the road beneath when ground IS present.
	for _, mode := range []vehicle3d.WheelCastMode{vehicle3d.WheelCastSphere, vehicle3d.WheelCastCylinder} {
		// 4a. Side wall only (airborne).
		w := physics3d.NewWorld()
		w.AddBody(physics3d.NewStaticBody(box(0.2, 5, 20), physics3d.Vec3{X: -1.2, Y: 0, Z: 0}))
		cfg := vehicle3d.ReferenceConfig()
		cfg.WheelCast = mode
		car, err := vehicle3d.New(w, cfg, physics3d.Vec3{Y: 2.0}, physics3d.QuatIdentity())
		if err != nil {
			t.Fatal(err)
		}
		car.Step(w, dt)
		if car.Wheels[0].Contact || car.Wheels[0].SuspensionForce > 0 {
			t.Fatalf("%s treated vertical side wall as ground support: contact=%v force=%v",
				mode, car.Wheels[0].Contact, car.Wheels[0].SuspensionForce)
		}

		// 4b. Grazing vertical guardrail WITH flat road underneath: must fall back past the T=0 wall hit
		// and keep ground contact on the road rather than collapsing the corner airborne.
		wRoad := physics3d.NewWorld()
		road := wRoad.AddBody(physics3d.NewStaticBody(box(20, 1, 20), physics3d.Vec3{Y: -1}))
		guardrail := wRoad.AddBody(physics3d.NewStaticBody(box(0.2, 5, 20), physics3d.Vec3{X: -1.25, Y: 2, Z: 0}))
		cfgRoad := vehicle3d.ReferenceConfig()
		cfgRoad.WheelCast = mode
		for i := range cfgRoad.Wheels {
			cfgRoad.Wheels[i].Width = 0.6
		}
		carRoad, err := vehicle3d.New(wRoad, cfgRoad, physics3d.Vec3{Y: 0.65}, physics3d.QuatIdentity())
		if err != nil {
			t.Fatal(err)
		}
		carRoad.Step(wRoad, dt)
		if !carRoad.Wheels[0].Contact || carRoad.Wheels[0].Ground != road || carRoad.Wheels[0].Ground == guardrail {
			t.Fatalf("%s grazing vertical guardrail lost road contact: contact=%v ground=%v (want road=%v)",
				mode, carRoad.Wheels[0].Contact, carRoad.Wheels[0].Ground, road)
		}
		if carRoad.Wheels[0].SuspensionForce <= 0 {
			t.Fatalf("%s grazing vertical guardrail produced zero suspension force", mode)
		}
	}

	// 5. Steered cylinder cast rotates the cylinder axle with SteerAngle.
	// Unsteered cylinder at x=-0.8 (Width=0.40, halfW=0.20) misses a narrow post at dx=+0.26 (spanning [0.24, 0.28]);
	// steered 45 deg right, post sits at s_axle=0.184 < 0.20 and s_fwd=0.184 with vertical rim reach 0.298 > 0.25.
	runSteeredCyl := func(steer float32) bool {
		w := physics3d.NewWorld()
		w.AddBody(physics3d.NewStaticBody(box(0.02, 1, 0.02), physics3d.Vec3{X: -0.8 + 0.26, Y: -1, Z: -1.3}))
		cfg := vehicle3d.ReferenceConfig()
		cfg.WheelCast = vehicle3d.WheelCastCylinder
		cfg.MaxSteerAngle = 45
		cfg.SteerRate = 3600
		cfg.Wheels[0].Width = 0.40
		car, err := vehicle3d.New(w, cfg, physics3d.Vec3{Y: 0.65}, physics3d.QuatIdentity())
		if err != nil {
			t.Fatal(err)
		}
		car.SetInput(vehicle3d.Input{Steer: steer})
		car.Step(w, dt)
		return car.Wheels[0].Contact
	}
	if runSteeredCyl(0) {
		t.Fatal("unsteered cylinder unexpectedly hit laterally offset post outside its half-width")
	}
	if !runSteeredCyl(1) {
		t.Fatal("steered cylinder did not rotate its swept shape to hit post under steered tread")
	}
}

func TestAntiRollBarsReduceCornerRollWithoutStiffeningSymmetricBump(t *testing.T) {
	// 1. Sustained cornering: anti-roll bars measurably reduce chassis roll angle.
	measureCornerRoll := func(arbStiffness float32) (peakRoll float32, forceTransfer float32) {
		w := physics3d.NewWorld()
		w.AddBody(physics3d.NewStaticBody(box(2000, 1, 2000), physics3d.Vec3{Y: -1}))
		cfg := vehicle3d.ReferenceConfig()
		cfg.RollInfluence = 0.85
		cfg.AngularDamping = 0.2
		for i := range cfg.Wheels {
			cfg.Wheels[i].Stiffness = 18000
			cfg.Wheels[i].Damping = 2500
		}
		if arbStiffness > 0 {
			cfg.AntiRollBars = []vehicle3d.AntiRollBarConfig{
				{LeftWheel: 0, RightWheel: 1, Stiffness: arbStiffness},
				{LeftWheel: 2, RightWheel: 3, Stiffness: arbStiffness},
			}
		}
		car, err := vehicle3d.New(w, cfg, physics3d.Vec3{Y: 0.75}, physics3d.QuatIdentity())
		if err != nil {
			t.Fatal(err)
		}
		drive(w, car, vehicle3d.Input{}, rate)
		car.Body.Vel = physics3d.Vec3{Z: -16}
		for range 2 * rate {
			car.SetInput(vehicle3d.Input{Throttle: 0.25, Steer: 0.65})
			car.Step(w, dt)
			w.Step(dt)
			right := car.Body.Rot.RotateVec(physics3d.Vec3{X: 1})
			up := car.Up()
			roll := float32(math.Abs(math.Atan2(float64(-right.Y), float64(up.Y))))
			if roll > peakRoll {
				peakRoll = roll
			}
			// Turning right shifts load to left (outside) wheels.
			diff := (car.Wheels[0].SuspensionForce - car.Wheels[1].SuspensionForce) +
				(car.Wheels[2].SuspensionForce - car.Wheels[3].SuspensionForce)
			if diff > forceTransfer {
				forceTransfer = diff
			}
		}
		return peakRoll, forceTransfer
	}

	noARBRoll, _ := measureCornerRoll(0)
	arbRoll, _ := measureCornerRoll(25000)
	if noARBRoll <= 0.04 {
		t.Fatalf("baseline cornering roll too small to measure: %v rad", noARBRoll)
	}
	if arbRoll >= noARBRoll*0.75 {
		t.Fatalf("anti-roll bars did not meaningfully reduce roll: noARB=%v rad, withARB=%v rad", noARBRoll, arbRoll)
	}

	// Verify direct left-right suspension force transfer on an asymmetric one-wheel bump.
	measureAsymStep := func(arbStiffness float32) (leftF, rightF float32) {
		w := physics3d.NewWorld()
		w.AddBody(physics3d.NewStaticBody(box(50, 1, 50), physics3d.Vec3{Y: -1}))
		// 0.10 m bump under front-left wheel (x = -0.8, z = -1.3) only.
		w.AddBody(physics3d.NewStaticBody(box(0.4, 0.05, 0.4), physics3d.Vec3{X: -0.8, Y: 0.05, Z: -1.3}))
		cfg := vehicle3d.ReferenceConfig()
		if arbStiffness > 0 {
			cfg.AntiRollBars = []vehicle3d.AntiRollBarConfig{
				{LeftWheel: 0, RightWheel: 1, Stiffness: arbStiffness},
			}
		}
		car, err := vehicle3d.New(w, cfg, physics3d.Vec3{Y: 0.65}, physics3d.QuatIdentity())
		if err != nil {
			t.Fatal(err)
		}
		car.Step(w, dt)
		return car.Wheels[0].SuspensionForce, car.Wheels[1].SuspensionForce
	}
	l0, r0 := measureAsymStep(0)
	l1, r1 := measureAsymStep(15000)
	if l1 <= l0+1000 || r1 >= r0-1000 {
		t.Fatalf("anti-roll bar did not transfer load on asymmetric bump: noARB=(L=%v, R=%v), withARB=(L=%v, R=%v)", l0, r0, l1, r1)
	}

	// 2. Symmetric two-wheel bump: anti-roll bars must produce zero stiffening when left/right compress equally.
	runSymmetricBump := func(arbStiffness float32) (peakY, peakForce float32) {
		w := physics3d.NewWorld()
		w.AddBody(physics3d.NewStaticBody(box(200, 1, 200), physics3d.Vec3{Y: -1}))
		// Wide symmetric ramp-like bump spanning both tracks.
		w.AddBody(physics3d.NewStaticBody(box(20, 0.05, 1.5), physics3d.Vec3{Y: 0.05, Z: -10}))

		cfg := vehicle3d.ReferenceConfig()
		if arbStiffness > 0 {
			cfg.AntiRollBars = []vehicle3d.AntiRollBarConfig{
				{LeftWheel: 0, RightWheel: 1, Stiffness: arbStiffness},
				{LeftWheel: 2, RightWheel: 3, Stiffness: arbStiffness},
			}
		}
		car, err := vehicle3d.New(w, cfg, physics3d.Vec3{Y: 0.65}, physics3d.QuatIdentity())
		if err != nil {
			t.Fatal(err)
		}
		drive(w, car, vehicle3d.Input{}, rate)
		car.Body.Vel = physics3d.Vec3{Z: -10}
		for range 2 * rate {
			car.SetInput(vehicle3d.Input{})
			car.Step(w, dt)
			w.Step(dt)
			if car.Body.Pos.Y > peakY {
				peakY = car.Body.Pos.Y
			}
			for _, wh := range car.Wheels {
				if wh.SuspensionForce > peakForce {
					peakForce = wh.SuspensionForce
				}
			}
		}
		return peakY, peakForce
	}

	y0, f0 := runSymmetricBump(0)
	y1, f1 := runSymmetricBump(30000)
	if !approx(y0, y1, 1e-4) || !approx(f0, f1, 1e-2) {
		t.Fatalf("anti-roll bars altered symmetric bump response: noARB=(y=%v, f=%v), withARB=(y=%v, f=%v)", y0, f0, y1, f1)
	}

	// 3. One wheel airborne on an ARB axle: airborne wheel stays at SuspensionForce == 0
	// and grounded wheel stays >= 0 (never pulls downward).
	{
		w := physics3d.NewWorld()
		w.AddBody(physics3d.NewStaticBody(box(5, 1, 20), physics3d.Vec3{X: 5.1, Y: -1}))
		cfg := vehicle3d.ReferenceConfig()
		cfg.AntiRollBars = []vehicle3d.AntiRollBarConfig{
			{LeftWheel: 0, RightWheel: 1, Stiffness: 50000},
		}
		car, err := vehicle3d.New(w, cfg, physics3d.Vec3{Y: 0.65}, physics3d.QuatIdentity())
		if err != nil {
			t.Fatal(err)
		}
		car.Step(w, dt)
		if car.Wheels[0].Contact || car.Wheels[0].SuspensionForce != 0 {
			t.Fatalf("airborne left wheel on ARB axle got force %v (contact=%v)", car.Wheels[0].SuspensionForce, car.Wheels[0].Contact)
		}
		if !car.Wheels[1].Contact || car.Wheels[1].SuspensionForce <= 0 {
			t.Fatalf("grounded right wheel on ARB axle expected positive force, got %v (contact=%v)", car.Wheels[1].SuspensionForce, car.Wheels[1].Contact)
		}
	}
}

func TestSurfaceFrictionMetadataAndSlipTelemetry(t *testing.T) {
	// 1. Driving from asphalt onto low-friction ice body (via Body.Friction and PhysicsMaterial)
	// reduces grip and reports accurate SlipRatio, SlipAngle, and SkidIntensity.
	runBrakeTest := func(iceFriction float32, useMaterial bool) (stopDist, peakSkid, minSlipRatio float32) {
		w := physics3d.NewWorld()
		ground := w.AddBody(physics3d.NewStaticBody(box(200, 1, 200), physics3d.Vec3{Y: -1}))
		if useMaterial {
			ground.Material = &physics3d.PhysicsMaterial{Friction: iceFriction}
		} else {
			ground.Friction = iceFriction
		}
		car, err := vehicle3d.New(w, vehicle3d.ReferenceConfig(), physics3d.Vec3{Y: 0.65}, physics3d.QuatIdentity())
		if err != nil {
			t.Fatal(err)
		}
		car.SurfaceResolver = vehicle3d.DefaultSurfaceProperties
		drive(w, car, vehicle3d.Input{}, rate)
		car.Body.Vel = physics3d.Vec3{Z: -15}
		startZ := car.Body.Pos.Z
		for range 2 * rate {
			car.SetInput(vehicle3d.Input{Brake: 1, Steer: 0.3})
			car.Step(w, dt)
			w.Step(dt)
			for _, wh := range car.Wheels {
				if wh.SkidIntensity > peakSkid {
					peakSkid = wh.SkidIntensity
				}
				if wh.SlipRatio < minSlipRatio {
					minSlipRatio = wh.SlipRatio
				}
			}
		}
		return startZ - car.Body.Pos.Z, peakSkid, minSlipRatio
	}

	asphaltDist, _, _ := runBrakeTest(0.5, false)
	iceDist, iceSkid, iceSlip := runBrakeTest(0.05, false)
	matIceDist, _, _ := runBrakeTest(0.05, true)
	if iceDist <= asphaltDist*1.5 {
		t.Fatalf("ice body did not lengthen braking distance: asphalt=%v m, ice=%v m", asphaltDist, iceDist)
	}
	if !approx(iceDist, matIceDist, 1e-3) {
		t.Fatalf("PhysicsMaterial friction differed from Body.Friction: body=%v m, mat=%v m", iceDist, matIceDist)
	}
	if iceSkid <= 0.3 {
		t.Fatalf("expected high SkidIntensity on ice braking, got %v", iceSkid)
	}
	if iceSlip >= -0.2 {
		t.Fatalf("expected negative braking SlipRatio on ice, got %v", iceSlip)
	}

	// 2. SurfaceResolver transitions asphalt -> mud (high rolling resistance) -> ice (low grip + high slip angle).
	w := physics3d.NewWorld()
	asphalt := w.AddBody(physics3d.NewStaticBody(box(40, 1, 15), physics3d.Vec3{Y: -1, Z: 0}))
	asphalt.Tag = "asphalt"
	mud := w.AddBody(physics3d.NewStaticBody(box(40, 1, 15), physics3d.Vec3{Y: -1, Z: -30}))
	mud.Tag = "mud"
	ice := w.AddBody(physics3d.NewStaticBody(box(40, 1, 30), physics3d.Vec3{Y: -1, Z: -75}))
	ice.Tag = "ice"

	const (
		matAsphalt = 1
		matMud     = 2
		matIce     = 3
	)
	car, err := vehicle3d.New(w, vehicle3d.ReferenceConfig(), physics3d.Vec3{Y: 0.65, Z: 5}, physics3d.QuatIdentity())
	if err != nil {
		t.Fatal(err)
	}
	car.SurfaceResolver = func(hit vehicle3d.SurfaceHit) vehicle3d.SurfaceProperties {
		props := vehicle3d.DefaultSurfaceProperties(hit)
		if hit.Body == nil {
			return props
		}
		switch hit.Body.Tag {
		case "asphalt":
			props.MaterialIndex = matAsphalt
		case "mud":
			props.FrictionScale = 0.55
			props.RollingResistance = 0.25
			props.MaterialIndex = matMud
		case "ice":
			props.FrictionScale = 0.1
			props.MaterialIndex = matIce
		}
		return props
	}

	drive(w, car, vehicle3d.Input{}, rate/2)
	if car.Wheels[0].MaterialIndex != matAsphalt || car.Wheels[0].Ground != asphalt {
		t.Fatalf("on asphalt: mat=%d ground=%v", car.Wheels[0].MaterialIndex, car.Wheels[0].Ground)
	}
	if car.Wheels[0].SkidIntensity != 0 || car.Wheels[0].SlipAngle != 0 || car.Wheels[0].SlipRatio != 0 {
		t.Fatalf("resting on asphalt had non-zero slip telemetry: ratio=%v angle=%v skid=%v",
			car.Wheels[0].SlipRatio, car.Wheels[0].SlipAngle, car.Wheels[0].SkidIntensity)
	}

	// Coast across mud vs asphalt and verify mud rolling resistance slows the car significantly more.
	car.Reset(physics3d.Vec3{Y: 0.65, Z: -22}, physics3d.QuatIdentity())
	drive(w, car, vehicle3d.Input{}, rate/4)
	car.Body.Vel = physics3d.Vec3{Z: -12}
	drive(w, car, vehicle3d.Input{}, rate)
	mudSpeed := car.Speed()
	if car.Wheels[0].MaterialIndex != matMud || car.Wheels[0].Ground != mud {
		t.Fatalf("on mud: mat=%d ground=%v", car.Wheels[0].MaterialIndex, car.Wheels[0].Ground)
	}
	if mudSpeed >= 10.5 {
		t.Fatalf("mud high rolling resistance did not slow coasting car: speed=%v (started at 12)", mudSpeed)
	}

	// Turn on ice: verify SlipAngle, SkidIntensity, Sliding, and MaterialIndex.
	car.Reset(physics3d.Vec3{Y: 0.65, Z: -55}, physics3d.QuatIdentity())
	drive(w, car, vehicle3d.Input{}, rate/4)
	car.Body.Vel = physics3d.Vec3{Z: -16}
	var maxSlipAngle, maxSkid float32
	sawSliding := false
	for range rate {
		car.SetInput(vehicle3d.Input{Throttle: 0.6, Steer: 0.8})
		car.Step(w, dt)
		w.Step(dt)
		for _, wh := range car.Wheels {
			if a := float32(math.Abs(float64(wh.SlipAngle))); a > maxSlipAngle {
				maxSlipAngle = a
			}
			if wh.SkidIntensity > maxSkid {
				maxSkid = wh.SkidIntensity
			}
			if wh.Sliding {
				sawSliding = true
			}
		}
	}
	if car.Wheels[0].MaterialIndex != matIce || car.Wheels[0].Ground != ice {
		t.Fatalf("on ice: mat=%d ground=%v", car.Wheels[0].MaterialIndex, car.Wheels[0].Ground)
	}
	if !sawSliding || maxSlipAngle <= 0.25 || maxSkid <= 0.3 {
		t.Fatalf("ice cornering telemetry too weak: sliding=%v maxSlipAngle=%v rad maxSkid=%v", sawSliding, maxSlipAngle, maxSkid)
	}

	// 3. Static collider pointers: GroundTriMesh, GroundHeightfield, and GroundVoxel populated in ray and sphere modes.
	for _, mode := range []vehicle3d.WheelCastMode{vehicle3d.WheelCastRay, vehicle3d.WheelCastSphere, vehicle3d.WheelCastCylinder} {
		t.Run("static-colliders-"+string(mode), func(t *testing.T) {
			cfg := vehicle3d.ReferenceConfig()
			cfg.WheelCast = mode

			// TriMesh
			wTM := physics3d.NewWorld()
			tm := physics3d.NewTriMeshCollider([]physics3d.Vec3{
				{X: -10, Y: 0, Z: -10},
				{X: 10, Y: 0, Z: -10},
				{X: 10, Y: 0, Z: 10},
				{X: -10, Y: 0, Z: 10},
			}, []uint32{0, 2, 1, 0, 3, 2})
			tm.Friction = 0.08
			wTM.AddTriMesh(tm)
			cTM, err := vehicle3d.New(wTM, cfg, physics3d.Vec3{Y: 0.65}, physics3d.QuatIdentity())
			if err != nil {
				t.Fatal(err)
			}
			drive(wTM, cTM, vehicle3d.Input{}, rate/2)
			if cTM.Wheels[0].GroundTriMesh != tm || cTM.Wheels[0].Ground != nil {
				t.Fatalf("TriMesh ground mismatch: tm=%v body=%v", cTM.Wheels[0].GroundTriMesh, cTM.Wheels[0].Ground)
			}

			// Heightfield
			wHF := physics3d.NewWorld()
			hf := physics3d.NewHeightfieldCollider(5, 5, 4.0, physics3d.Vec3{X: -8, Y: 0, Z: -8}, make([]float32, 25))
			wHF.AddHeightfield(hf)
			cHF, err := vehicle3d.New(wHF, cfg, physics3d.Vec3{Y: 0.65}, physics3d.QuatIdentity())
			if err != nil {
				t.Fatal(err)
			}
			drive(wHF, cHF, vehicle3d.Input{}, rate/2)
			if cHF.Wheels[0].GroundHeightfield != hf || cHF.Wheels[0].Ground != nil {
				t.Fatalf("Heightfield ground mismatch: hf=%v body=%v", cHF.Wheels[0].GroundHeightfield, cHF.Wheels[0].Ground)
			}

			// VoxelCollider (top of y=-1 block is at y=0)
			wVox := physics3d.NewWorld()
			vc := physics3d.NewVoxelCollider(flatTestVoxelGrid{size: 1.0, minX: -10, maxX: 10, minZ: -10, maxZ: 10, maxY: -1})
			wVox.AddVoxelCollider(vc)
			cVox, err := vehicle3d.New(wVox, cfg, physics3d.Vec3{Y: 0.65}, physics3d.QuatIdentity())
			if err != nil {
				t.Fatal(err)
			}
			drive(wVox, cVox, vehicle3d.Input{}, rate/2)
			if cVox.Wheels[0].GroundVoxel != vc || cVox.Wheels[0].Ground != nil {
				t.Fatalf("Voxel ground mismatch: vc=%v body=%v", cVox.Wheels[0].GroundVoxel, cVox.Wheels[0].Ground)
			}
		})
	}

	// 4. SurfaceResolver sanitizes negative, NaN, and +Inf FrictionScale and RollingResistance.
	nan := float32(math.NaN())
	inf := float32(math.Inf(1))
	for name, props := range map[string]vehicle3d.SurfaceProperties{
		"neg": {FrictionScale: -2, RollingResistance: -1, MaterialIndex: 7},
		"nan": {FrictionScale: nan, RollingResistance: nan, MaterialIndex: 8},
		"inf": {FrictionScale: inf, RollingResistance: inf, MaterialIndex: 9},
	} {
		t.Run("resolver-sanitize-"+name, func(t *testing.T) {
			wSan := physics3d.NewWorld()
			wSan.AddBody(physics3d.NewStaticBody(box(50, 1, 50), physics3d.Vec3{Y: -1}))
			cSan, err := vehicle3d.New(wSan, vehicle3d.ReferenceConfig(), physics3d.Vec3{Y: 0.65}, physics3d.QuatIdentity())
			if err != nil {
				t.Fatal(err)
			}
			cSan.SurfaceResolver = func(vehicle3d.SurfaceHit) vehicle3d.SurfaceProperties { return props }
			drive(wSan, cSan, vehicle3d.Input{Throttle: 1, Steer: 0.5}, 10)
			if math.IsNaN(float64(cSan.Body.Vel.Z)) || math.IsInf(float64(cSan.Body.Vel.Z), 0) {
				t.Fatalf("non-finite velocity after %s surface properties: %+v", name, cSan.Body.Vel)
			}
			if math.Abs(float64(cSan.Speed())) > 0.05 {
				t.Fatalf("%s FrictionScale did not clamp to 0 grip: speed=%v", name, cSan.Speed())
			}
			wh := cSan.Wheels[0]
			if wh.MaterialIndex != props.MaterialIndex {
				t.Fatalf("MaterialIndex = %d, want %d", wh.MaterialIndex, props.MaterialIndex)
			}
			if math.IsNaN(float64(wh.SlipRatio)) || math.IsNaN(float64(wh.SlipAngle)) || math.IsNaN(float64(wh.SkidIntensity)) {
				t.Fatalf("non-finite telemetry after %s surface properties: %+v", name, wh)
			}
		})
	}

	// 5. Transitioning airborne clears static ground pointers, MaterialIndex, and all slip/skid telemetry.
	{
		wAir := physics3d.NewWorld()
		tm := physics3d.NewTriMeshCollider([]physics3d.Vec3{
			{X: -10, Y: 0, Z: -10},
			{X: 10, Y: 0, Z: -10},
			{X: 10, Y: 0, Z: 10},
			{X: -10, Y: 0, Z: 10},
		}, []uint32{0, 2, 1, 0, 3, 2})
		wAir.AddTriMesh(tm)
		cAir, err := vehicle3d.New(wAir, vehicle3d.ReferenceConfig(), physics3d.Vec3{Y: 0.65}, physics3d.QuatIdentity())
		if err != nil {
			t.Fatal(err)
		}
		cAir.SurfaceResolver = func(hit vehicle3d.SurfaceHit) vehicle3d.SurfaceProperties {
			return vehicle3d.SurfaceProperties{FrictionScale: 0.1, MaterialIndex: 5}
		}
		drive(wAir, cAir, vehicle3d.Input{Throttle: 1, Steer: 0.7}, rate/2)
		if cAir.Wheels[0].GroundTriMesh != tm || cAir.Wheels[0].MaterialIndex != 5 {
			t.Fatalf("expected grounded TriMesh and MaterialIndex=5 before lift: tm=%v mat=%d", cAir.Wheels[0].GroundTriMesh, cAir.Wheels[0].MaterialIndex)
		}
		cAir.Body.Pos.Y = 20
		cAir.Step(wAir, dt)
		for i, wh := range cAir.Wheels {
			if wh.Contact || wh.Ground != nil || wh.GroundTriMesh != nil || wh.GroundHeightfield != nil || wh.GroundVoxel != nil ||
				wh.MaterialIndex != 0 || wh.SlipRatio != 0 || wh.SlipAngle != 0 || wh.SkidIntensity != 0 || wh.DriveImpulse != 0 {
				t.Fatalf("airborne wheel %d retained stale state: %+v", i, wh)
			}
		}
	}
}

func TestGroundColliderFrictionRequiresSurfaceResolver(t *testing.T) {
	run := func(groundFriction float32, resolver vehicle3d.SurfaceResolver) (physics3d.Vec3, float32, float32) {
		w := physics3d.NewWorld()
		ground := w.AddBody(physics3d.NewStaticBody(box(500, 1, 500), physics3d.Vec3{Y: -1}))
		ground.Friction = groundFriction
		car, err := vehicle3d.New(w, vehicle3d.ReferenceConfig(), physics3d.Vec3{Y: 0.65}, physics3d.QuatIdentity())
		if err != nil {
			t.Fatal(err)
		}
		car.SurfaceResolver = resolver
		drive(w, car, vehicle3d.Input{}, rate/2)
		drive(w, car, vehicle3d.Input{Throttle: 1, Steer: 0.5}, 2*rate)
		return car.Body.Pos, car.Speed(), car.Body.AngVel.Y
	}

	// Without a SurfaceResolver, ground collider friction (tuned for chassis contacts, or 0 for a frictionless floor) must not change tire grip.
	basePos, baseSpeed, baseYaw := run(0.5, nil)
	for _, f := range []float32{0, 0.8} {
		pos, speed, yaw := run(f, nil)
		if pos != basePos || speed != baseSpeed || yaw != baseYaw {
			t.Fatalf("ground friction %v changed tire grip without SurfaceResolver: pos=%v speed=%v yaw=%v, want pos=%v speed=%v yaw=%v",
				f, pos, speed, yaw, basePos, baseSpeed, baseYaw)
		}
	}
	if baseSpeed < 5 {
		t.Fatalf("reference car barely moved after 2 s of throttle: speed=%v", baseSpeed)
	}

	// DefaultSurfaceProperties opts in to collider-friction scaling.
	if _, speed, _ := run(0, vehicle3d.DefaultSurfaceProperties); speed > 0.5 {
		t.Fatalf("DefaultSurfaceProperties on frictionless ground still drove the car: speed=%v", speed)
	}
	if _, _, yaw := run(0.8, vehicle3d.DefaultSurfaceProperties); yaw == baseYaw {
		t.Fatalf("DefaultSurfaceProperties on high-friction ground did not change handling: yaw=%v", yaw)
	}
}

func TestAckermannAndSpeedSensitiveSteering(t *testing.T) {
	// 1. Ackermann steering: inner wheel steers tighter than outer wheel in both left and right turns.
	w := physics3d.NewWorld()
	w.AddBody(physics3d.NewStaticBody(box(200, 1, 200), physics3d.Vec3{Y: -1}))
	cfg := vehicle3d.ReferenceConfig()
	cfg.Ackermann = 1.0
	car, err := vehicle3d.New(w, cfg, physics3d.Vec3{Y: 0.65}, physics3d.QuatIdentity())
	if err != nil {
		t.Fatal(err)
	}
	// Right turn (Steer = +1 -> negative SteerAngle): wheel 1 (front-right, x=+0.8) is inner, wheel 0 (front-left, x=-0.8) is outer.
	drive(w, car, vehicle3d.Input{Steer: 1}, rate)
	flR, frR := car.Wheels[0].SteerAngle, car.Wheels[1].SteerAngle
	if flR >= 0 || frR >= 0 {
		t.Fatalf("right turn should yield negative steer angles: fl=%v fr=%v", flR, frR)
	}
	if math.Abs(float64(frR)) <= math.Abs(float64(flR))+0.05 {
		t.Fatalf("Ackermann right turn: inner fr (%v) should steer tighter than outer fl (%v)", frR, flR)
	}
	// Verify exact geometric Ackermann formula (wheelbase L=2.6, half-track x=0.8, center angle 30 deg).
	wantR := 2.6 / math.Tan(30*math.Pi/180)
	wantInner := -float32(math.Atan2(2.6, wantR-0.8))
	wantOuter := -float32(math.Atan2(2.6, wantR+0.8))
	if !approx(frR, wantInner, 1e-4) || !approx(flR, wantOuter, 1e-4) {
		t.Fatalf("Ackermann angles got (fl=%v, fr=%v), want (outer=%v, inner=%v)", flR, frR, wantOuter, wantInner)
	}

	// Left turn (Steer = -1 -> positive SteerAngle): wheel 0 (front-left) is inner, wheel 1 (front-right) is outer.
	drive(w, car, vehicle3d.Input{Steer: -1}, 2*rate)
	flL, frL := car.Wheels[0].SteerAngle, car.Wheels[1].SteerAngle
	if flL <= 0 || frL <= 0 || flL <= frL+0.05 {
		t.Fatalf("Ackermann left turn: inner fl (%v) should steer tighter than outer fr (%v)", flL, frL)
	}

	// 2. Speed-sensitive steering via HighSpeedSteerFactor.
	cfgLin := vehicle3d.ReferenceConfig()
	cfgLin.SteerRate = 3600
	cfgLin.HighSpeedSteerFactor = 0.3
	wLin := physics3d.NewWorld()
	wLin.AddBody(physics3d.NewStaticBody(box(500, 1, 500), physics3d.Vec3{Y: -1}))
	carLin, err := vehicle3d.New(wLin, cfgLin, physics3d.Vec3{Y: 0.65}, physics3d.QuatIdentity())
	if err != nil {
		t.Fatal(err)
	}
	carLin.SetInput(vehicle3d.Input{Steer: -1})
	carLin.Step(wLin, dt)
	lowAngle := carLin.Wheels[0].SteerAngle

	carLin.Reset(physics3d.Vec3{Y: 0.65}, physics3d.QuatIdentity())
	carLin.Body.Vel = physics3d.Vec3{Z: -cfgLin.MaxSpeed}
	carLin.SetInput(vehicle3d.Input{Steer: -1})
	carLin.Step(wLin, dt)
	highAngle := carLin.Wheels[0].SteerAngle

	wantLow := float32(30 * math.Pi / 180)
	wantHigh := wantLow * 0.3
	if !approx(lowAngle, wantLow, 1e-3) || !approx(highAngle, wantHigh, 1e-3) {
		t.Fatalf("HighSpeedSteerFactor angles: low=%v (want %v), high=%v (want %v)", lowAngle, wantLow, highAngle, wantHigh)
	}

	// 3. SteerCurve overrides HighSpeedSteerFactor and linearly interpolates between points.
	cfgCurve := vehicle3d.ReferenceConfig()
	cfgCurve.SteerRate = 3600
	cfgCurve.HighSpeedSteerFactor = 0.9 // must be overridden by SteerCurve
	cfgCurve.SteerCurve = []vehicle3d.SteerCurvePoint{
		{Speed: 0, Scale: 1.0},
		{Speed: 10, Scale: 0.6},
		{Speed: 30, Scale: 0.2},
	}
	carCurve, err := vehicle3d.New(wLin, cfgCurve, physics3d.Vec3{X: 10, Y: 0.65}, physics3d.QuatIdentity())
	if err != nil {
		t.Fatal(err)
	}
	carCurve.Body.Vel = physics3d.Vec3{Z: -20} // midpoint between 10 (0.6) and 30 (0.2) => 0.4
	carCurve.SetInput(vehicle3d.Input{Steer: -1})
	carCurve.Step(wLin, dt)
	if got, want := carCurve.Wheels[0].SteerAngle, wantLow*0.4; !approx(got, want, 1e-3) {
		t.Fatalf("SteerCurve at 20 m/s: got %v rad, want %v rad", got, want)
	}

	// 4. Reverse speed uses |speed| for SteerCurve attenuation.
	carCurve.Reset(physics3d.Vec3{X: 10, Y: 0.65}, physics3d.QuatIdentity())
	carCurve.Body.Vel = physics3d.Vec3{Z: 20} // reversing at 20 m/s
	carCurve.SetInput(vehicle3d.Input{Steer: -1})
	carCurve.Step(wLin, dt)
	if got, want := carCurve.Wheels[0].SteerAngle, wantLow*0.4; !approx(got, want, 1e-3) {
		t.Fatalf("SteerCurve reversing at 20 m/s: got %v rad, want %v rad", got, want)
	}

	// 5. Ackermann edge cases: centerline wheel (x == 0) stays unskewed, and extreme MaxSteerAngle=80 stays finite and clamped <= 85 deg.
	cfgExtreme := vehicle3d.ReferenceConfig()
	cfgExtreme.Ackermann = 1.0
	cfgExtreme.MaxSteerAngle = 80
	cfgExtreme.SteerRate = 7200
	cfgExtreme.Wheels = append(cfgExtreme.Wheels, vehicle3d.WheelConfig{
		Name: "center-steer", Anchor: [3]float32{0, -0.1, -1.3},
		Radius: 0.35, RestLength: 0.3, Stiffness: 30000, Damping: 4000, Friction: 1.2, Steer: true,
	})
	carExt, err := vehicle3d.New(wLin, cfgExtreme, physics3d.Vec3{X: 30, Y: 0.65}, physics3d.QuatIdentity())
	if err != nil {
		t.Fatal(err)
	}
	carExt.SetInput(vehicle3d.Input{Steer: 1})
	carExt.Step(wLin, dt)
	centerAngle := carExt.Wheels[4].SteerAngle
	want80 := -float32(80 * math.Pi / 180)
	max85 := float32(85 * math.Pi / 180)
	if !approx(centerAngle, want80, 1e-4) {
		t.Fatalf("Ackermann center wheel (x==0) angle = %v, want %v", centerAngle, want80)
	}
	for i := range 2 {
		a := carExt.Wheels[i].SteerAngle
		if math.IsNaN(float64(a)) || math.Abs(float64(a)) > float64(max85)+1e-4 {
			t.Fatalf("Ackermann extreme angle wheel %d out of bounds: %v", i, a)
		}
	}
	if math.Abs(float64(carExt.Wheels[1].SteerAngle)) <= math.Abs(float64(carExt.Wheels[0].SteerAngle)) {
		t.Fatalf("Ackermann extreme right turn: inner %v should exceed outer %v", carExt.Wheels[1].SteerAngle, carExt.Wheels[0].SteerAngle)
	}
}

func TestTireCurveSlipGripFalloff(t *testing.T) {
	// 1. Longitudinal slip falloff: with a pronounced peak-vs-slide curve, ABS keeping
	// tires near optimal slip stops shorter than full-lock braking sliding at SlideGrip.
	runBrake := func(absEnabled bool) float32 {
		w := physics3d.NewWorld()
		w.AddBody(physics3d.NewStaticBody(box(500, 1, 500), physics3d.Vec3{Y: -1}))
		cfg := vehicle3d.ReferenceConfig()
		for i := range cfg.Wheels {
			cfg.Wheels[i].Friction = 0.5
		}
		cfg.BrakeForce = 24000
		cfg.TireCurve = &vehicle3d.TireCurveConfig{
			LongitudinalPeakSlip:  0.12,
			LongitudinalPeakGrip:  1.2,
			LongitudinalSlideSlip: 0.45,
			LongitudinalSlideGrip: 0.55,
		}
		if absEnabled {
			cfg.Assists = &vehicle3d.AssistsConfig{
				ABS: vehicle3d.ABSConfig{Enabled: true, SlipThreshold: 0.12, ReleaseFactor: 0.95},
			}
		}
		car, err := vehicle3d.New(w, cfg, physics3d.Vec3{Y: 0.65}, physics3d.QuatIdentity())
		if err != nil {
			t.Fatal(err)
		}
		drive(w, car, vehicle3d.Input{}, rate)
		car.Body.Vel = physics3d.Vec3{Z: -18}
		startZ := car.Body.Pos.Z
		drive(w, car, vehicle3d.Input{Brake: 1}, 2*rate)
		return startZ - car.Body.Pos.Z
	}

	lockedDist := runBrake(false)
	absDist := runBrake(true)
	if absDist >= lockedDist*0.85 {
		t.Fatalf("expected TireCurve peak-vs-slide falloff to let ABS outbrake locked wheels: abs=%v m, locked=%v m", absDist, lockedDist)
	}

	// 2. Lateral slip falloff: initiating a large slip angle loses lateral cornering grip
	// compared to a flat tire without falloff.
	runLateralDrift := func(curve *vehicle3d.TireCurveConfig) float32 {
		w := physics3d.NewWorld()
		w.AddBody(physics3d.NewStaticBody(box(500, 1, 500), physics3d.Vec3{Y: -1}))
		cfg := vehicle3d.ReferenceConfig()
		cfg.TireCurve = curve
		for i := range cfg.Wheels {
			cfg.Wheels[i].Friction = 0.65
		}
		car, err := vehicle3d.New(w, cfg, physics3d.Vec3{Y: 0.65}, physics3d.QuatIdentity())
		if err != nil {
			t.Fatal(err)
		}
		drive(w, car, vehicle3d.Input{}, rate)
		// Impart sideways velocity so all tires enter a high (~35 deg) slip angle immediately.
		car.Body.Vel = physics3d.Vec3{X: 10, Z: -14}
		drive(w, car, vehicle3d.Input{}, rate)
		return car.Body.Pos.X
	}

	flatDriftX := runLateralDrift(nil)
	falloffDriftX := runLateralDrift(&vehicle3d.TireCurveConfig{
		LateralPeakSlipAngle:  8,
		LateralPeakGrip:       1.0,
		LateralSlideSlipAngle: 22,
		LateralSlideGrip:      0.45,
	})
	if falloffDriftX <= flatDriftX+0.5 {
		t.Fatalf("expected TireCurve lateral slide falloff to slide farther sideways: flat=%v m, falloff=%v m", flatDriftX, falloffDriftX)
	}

	// 3. LongitudinalPeakGrip scaling consistency (< 1 and > 1) across wheelspin, TCS, braking lockup, and differentials.
	// 3a. LongitudinalPeakGrip = 0.5 lowers effective peak threshold so moderate drive torque triggers TCS.
	{
		w := physics3d.NewWorld()
		w.AddBody(physics3d.NewStaticBody(box(500, 1, 500), physics3d.Vec3{Y: -1}))
		cfg := vehicle3d.ReferenceConfig()
		cfg.EngineForce = 4400
		for i := range cfg.Wheels {
			cfg.Wheels[i].Friction = 1.0
		}
		cfg.TireCurve = &vehicle3d.TireCurveConfig{
			LongitudinalPeakSlip:  0.12,
			LongitudinalPeakGrip:  0.5,
			LongitudinalSlideSlip: 0.6,
			LongitudinalSlideGrip: 0.35,
		}
		cfg.Assists = &vehicle3d.AssistsConfig{TCS: vehicle3d.TCSConfig{Enabled: true, SlipThreshold: 0.12}}
		car, err := vehicle3d.New(w, cfg, physics3d.Vec3{Y: 0.65}, physics3d.QuatIdentity())
		if err != nil {
			t.Fatal(err)
		}
		drive(w, car, vehicle3d.Input{}, rate)
		car.SetInput(vehicle3d.Input{Throttle: 1})
		car.Step(w, dt)
		if !car.Assists().TCSActive {
			t.Fatal("TCS did not trigger when drive torque exceeded LongitudinalPeakGrip=0.5 scaled capacity")
		}
	}

	// 3b. LongitudinalPeakGrip = 1.5 raises effective peak threshold so drive/braking between 1.0x and 1.5x
	// does not prematurely spin or lock, and differentials use scaled capacity.
	{
		w := physics3d.NewWorld()
		w.AddBody(physics3d.NewStaticBody(box(500, 1, 500), physics3d.Vec3{Y: -1}))
		cfg := vehicle3d.ReferenceConfig()
		cfg.EngineForce = 4600
		for i := range cfg.Wheels {
			cfg.Wheels[i].Friction = 0.6
		}
		cfg.Differentials = []vehicle3d.DifferentialConfig{{LeftWheel: 2, RightWheel: 3, LimitedSlipRatio: 1}}
		cfg.TireCurve = &vehicle3d.TireCurveConfig{
			LongitudinalPeakSlip:  0.12,
			LongitudinalPeakGrip:  1.5,
			LongitudinalSlideSlip: 0.6,
			LongitudinalSlideGrip: 1.0,
		}
		car, err := vehicle3d.New(w, cfg, physics3d.Vec3{Y: 0.65}, physics3d.QuatIdentity())
		if err != nil {
			t.Fatal(err)
		}
		drive(w, car, vehicle3d.Input{}, rate)
		car.SetInput(vehicle3d.Input{Throttle: 1})
		car.Step(w, dt)
		if car.Wheels[2].SlipRatio != 0 || car.Wheels[2].Sliding {
			t.Fatalf("LongitudinalPeakGrip=1.5 prematurely spun/slid below scaled peak cap: slip=%v sliding=%v",
				car.Wheels[2].SlipRatio, car.Wheels[2].Sliding)
		}

		cfgBrake := cfg
		cfgBrake.BrakeForce = 9000
		wB := physics3d.NewWorld()
		wB.AddBody(physics3d.NewStaticBody(box(500, 1, 500), physics3d.Vec3{Y: -1}))
		carB, err := vehicle3d.New(wB, cfgBrake, physics3d.Vec3{Y: 0.65}, physics3d.QuatIdentity())
		if err != nil {
			t.Fatal(err)
		}
		drive(wB, carB, vehicle3d.Input{}, rate)
		carB.Body.Vel = physics3d.Vec3{Z: -15}
		carB.SetInput(vehicle3d.Input{Brake: 1})
		carB.Step(wB, dt)
		if carB.Wheels[0].SlipRatio != 0 {
			t.Fatalf("LongitudinalPeakGrip=1.5 prematurely locked brakes below scaled peak cap: slip=%v", carB.Wheels[0].SlipRatio)
		}
	}

	// 4. Zero-friction ground in extended mode sets SlipRatio = ±1 under throttle/braking, matching legacy path.
	{
		w := physics3d.NewWorld()
		ice := w.AddBody(physics3d.NewStaticBody(box(500, 1, 500), physics3d.Vec3{Y: -1}))
		ice.Friction = 0
		cfg := vehicle3d.ReferenceConfig()
		cfg.TireCurve = &vehicle3d.TireCurveConfig{}
		car, err := vehicle3d.New(w, cfg, physics3d.Vec3{Y: 0.65}, physics3d.QuatIdentity())
		if err != nil {
			t.Fatal(err)
		}
		car.SurfaceResolver = vehicle3d.DefaultSurfaceProperties
		drive(w, car, vehicle3d.Input{}, rate/2)

		car.SetInput(vehicle3d.Input{Throttle: 1})
		car.Step(w, dt)
		if car.Wheels[2].SlipRatio != 1 {
			t.Fatalf("zero-friction forward throttle SlipRatio = %v, want 1", car.Wheels[2].SlipRatio)
		}

		car.SetInput(vehicle3d.Input{Throttle: -1})
		car.Step(w, dt)
		if car.Wheels[2].SlipRatio != -1 {
			t.Fatalf("zero-friction reverse throttle SlipRatio = %v, want -1", car.Wheels[2].SlipRatio)
		}

		car.Body.Vel = physics3d.Vec3{Z: -10}
		car.SetInput(vehicle3d.Input{Brake: 1})
		car.Step(w, dt)
		if car.Wheels[0].SlipRatio != -1 {
			t.Fatalf("zero-friction braking SlipRatio = %v, want -1", car.Wheels[0].SlipRatio)
		}
	}
}

func TestAeroDownforceIncreasesHighSpeedLoadAndGrip(t *testing.T) {
	measureLoad := func(downforce float32) (totalSuspForce, rideY float32) {
		w := physics3d.NewWorld()
		w.AddBody(physics3d.NewStaticBody(box(2000, 1, 2000), physics3d.Vec3{Y: -1}))
		cfg := vehicle3d.ReferenceConfig()
		cfg.Downforce = downforce
		cfg.Drag = 0
		cfg.RollingResistance = 0
		car, err := vehicle3d.New(w, cfg, physics3d.Vec3{Y: 0.65}, physics3d.QuatIdentity())
		if err != nil {
			t.Fatal(err)
		}
		drive(w, car, vehicle3d.Input{}, rate)
		car.Body.Vel = physics3d.Vec3{Z: -30}
		for range rate {
			// Hold cruising speed steady so normal load settles cleanly at 30 m/s.
			car.Body.Vel.Z = -30
			car.SetInput(vehicle3d.Input{})
			car.Step(w, dt)
			w.Step(dt)
		}
		for _, wh := range car.Wheels {
			totalSuspForce += wh.SuspensionForce
		}
		return totalSuspForce, car.Body.Pos.Y
	}

	baseLoad, baseY := measureLoad(0)
	aeroLoad, aeroY := measureLoad(3.0)
	// Expected extra downforce at 30 m/s: 3.0 * 900 = 2700 N.
	deltaLoad := aeroLoad - baseLoad
	if deltaLoad < 2200 || deltaLoad > 3200 {
		t.Fatalf("downforce normal load increase = %v N (base=%v, aero=%v), want ~2700 N", deltaLoad, baseLoad, aeroLoad)
	}
	if aeroY >= baseY-0.015 {
		t.Fatalf("downforce did not compress suspension at speed: baseY=%v, aeroY=%v", baseY, aeroY)
	}

	// Airborne vertical free-fall (fwdSpeed == 0) must not add downward aero force.
	wAir := physics3d.NewWorld()
	cfgNoDF := vehicle3d.ReferenceConfig()
	cfgWithDF := vehicle3d.ReferenceConfig()
	cfgWithDF.Downforce = 10.0
	c0, err := vehicle3d.New(wAir, cfgNoDF, physics3d.Vec3{X: -5, Y: 50}, physics3d.QuatIdentity())
	if err != nil {
		t.Fatal(err)
	}
	c1, err := vehicle3d.New(wAir, cfgWithDF, physics3d.Vec3{X: 5, Y: 50}, physics3d.QuatIdentity())
	if err != nil {
		t.Fatal(err)
	}
	for range rate {
		c0.Step(wAir, dt)
		c1.Step(wAir, dt)
		wAir.Step(dt)
	}
	if !approx(c0.Body.Vel.Y, c1.Body.Vel.Y, 1e-4) {
		t.Fatalf("downforce accelerated vertical free-fall: noDF=%v, withDF=%v", c0.Body.Vel.Y, c1.Body.Vel.Y)
	}
}

func TestDynamicsSnapshotRestoreDeterminism(t *testing.T) {
	buildWorld := func() (*physics3d.World, *vehicle3d.Vehicle) {
		w := physics3d.NewWorld()
		w.AddBody(physics3d.NewStaticBody(box(200, 1, 200), physics3d.Vec3{Y: -1}))
		tm := physics3d.NewTriMeshCollider([]physics3d.Vec3{
			{X: -8, Y: 0.02, Z: -10},
			{X: 8, Y: 0.02, Z: -10},
			{X: 8, Y: 0.5, Z: -22},
			{X: -8, Y: 0.5, Z: -22},
		}, []uint32{0, 2, 1, 0, 3, 2})
		w.AddTriMesh(tm)
		hf := physics3d.NewHeightfieldCollider(5, 5, 4.0, physics3d.Vec3{X: 20, Y: 0, Z: -20}, make([]float32, 25))
		w.AddHeightfield(hf)
		vc := physics3d.NewVoxelCollider(flatTestVoxelGrid{size: 1.0, minX: -30, maxX: -20, minZ: -20, maxZ: -10, maxY: -1})
		w.AddVoxelCollider(vc)

		cfg := vehicle3d.ReferenceConfig()
		cfg.WheelCast = vehicle3d.WheelCastCylinder
		cfg.Ackermann = 1.0
		cfg.Downforce = 2.0
		cfg.SteerCurve = []vehicle3d.SteerCurvePoint{{Speed: 0, Scale: 1}, {Speed: 30, Scale: 0.35}}
		cfg.AntiRollBars = []vehicle3d.AntiRollBarConfig{
			{LeftWheel: 0, RightWheel: 1, Stiffness: 18000},
			{LeftWheel: 2, RightWheel: 3, Stiffness: 14000},
		}
		cfg.TireCurve = &vehicle3d.TireCurveConfig{}
		for i := range cfg.Wheels {
			cfg.Wheels[i].Width = 0.24
		}

		car, err := vehicle3d.New(w, cfg, physics3d.Vec3{Y: 0.7}, physics3d.QuatIdentity())
		if err != nil {
			t.Fatal(err)
		}
		car.SurfaceResolver = func(hit vehicle3d.SurfaceHit) vehicle3d.SurfaceProperties {
			props := vehicle3d.DefaultSurfaceProperties(hit)
			if hit.TriMesh != nil {
				props.FrictionScale = 0.6
				props.MaterialIndex = 4
			} else {
				props.MaterialIndex = 1
			}
			return props
		}
		return w, car
	}

	stepScript := func(w *physics3d.World, car *vehicle3d.Vehicle, s int) {
		var in vehicle3d.Input
		switch {
		case s < 80:
			in = vehicle3d.Input{Throttle: 0.9}
		case s < 140:
			in = vehicle3d.Input{Throttle: 0.7, Steer: -0.5}
		default:
			in = vehicle3d.Input{Brake: 0.6, Steer: 0.4}
		}
		car.SetInput(in)
		car.Step(w, dt)
		w.Step(dt)
	}

	w, car := buildWorld()
	for s := range 100 {
		stepScript(w, car, s)
	}
	wSnap := w.Save()
	cSnap := car.Save()
	midWHash := w.Checksum()
	midCHash := car.Checksum()

	rawW, err := json.Marshal(wSnap)
	if err != nil {
		t.Fatal(err)
	}
	rawC, err := json.Marshal(cSnap)
	if err != nil {
		t.Fatal(err)
	}
	var decW physics3d.WorldSnapshot
	var decC vehicle3d.Snapshot
	if err := json.Unmarshal(rawW, &decW); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(rawC, &decC); err != nil {
		t.Fatal(err)
	}

	for s := 100; s < 180; s++ {
		stepScript(w, car, s)
	}
	wantWHash := w.Checksum()
	wantCHash := car.Checksum()

	if err := w.Restore(decW); err != nil {
		t.Fatal(err)
	}
	if err := car.Restore(decC, w); err != nil {
		t.Fatal(err)
	}
	if w.Checksum() != midWHash || car.Checksum() != midCHash {
		t.Fatalf("mid checksum mismatch after restore: got (%#x, %#x), want (%#x, %#x)",
			w.Checksum(), car.Checksum(), midWHash, midCHash)
	}
	for s := 100; s < 180; s++ {
		stepScript(w, car, s)
	}
	if w.Checksum() != wantWHash || car.Checksum() != wantCHash {
		t.Fatalf("final checksum mismatch after restore: got (%#x, %#x), want (%#x, %#x)",
			w.Checksum(), car.Checksum(), wantWHash, wantCHash)
	}

	// Verify Restore relinks TriMesh, Heightfield, and Voxel pointers by ID.
	snapStatic := car.Save()
	snapStatic.Wheels[0].GroundID = 0
	snapStatic.Wheels[0].GroundTriMeshID = w.TriMeshes()[0].ID
	snapStatic.Wheels[1].GroundID = 0
	snapStatic.Wheels[1].GroundHeightfieldID = w.Heightfields()[0].ID
	snapStatic.Wheels[2].GroundID = 0
	snapStatic.Wheels[2].GroundVoxelID = w.VoxelColliders()[0].ID
	if err := car.Restore(snapStatic, w); err != nil {
		t.Fatalf("Restore static colliders: %v", err)
	}
	if car.Wheels[0].GroundTriMesh != w.TriMeshes()[0] {
		t.Fatal("Restore did not relink GroundTriMesh")
	}
	if car.Wheels[1].GroundHeightfield != w.Heightfields()[0] {
		t.Fatal("Restore did not relink GroundHeightfield")
	}
	if car.Wheels[2].GroundVoxel != w.VoxelColliders()[0] {
		t.Fatal("Restore did not relink GroundVoxel")
	}

	// Verify Restore validates new snapshot fields and rejects dangling static collider IDs without mutating v.
	nan := float32(math.NaN())
	badSnaps := map[string]func(*vehicle3d.Snapshot){
		"nan slipAngle":         func(s *vehicle3d.Snapshot) { s.Wheels[0].SlipAngle = nan },
		"neg skidIntensity":     func(s *vehicle3d.Snapshot) { s.Wheels[0].SkidIntensity = -0.1 },
		"skidIntensity > 1":     func(s *vehicle3d.Snapshot) { s.Wheels[0].SkidIntensity = 1.1 },
		"nan skidIntensity":     func(s *vehicle3d.Snapshot) { s.Wheels[0].SkidIntensity = nan },
		"neg triMeshID":         func(s *vehicle3d.Snapshot) { s.Wheels[0].GroundTriMeshID = -1 },
		"neg heightfieldID":     func(s *vehicle3d.Snapshot) { s.Wheels[0].GroundHeightfieldID = -1 },
		"neg voxelID":           func(s *vehicle3d.Snapshot) { s.Wheels[0].GroundVoxelID = -1 },
		"unknown triMeshID":     func(s *vehicle3d.Snapshot) { s.Wheels[0].GroundTriMeshID = 99999 },
		"unknown heightfieldID": func(s *vehicle3d.Snapshot) { s.Wheels[1].GroundHeightfieldID = 99999 },
		"unknown voxelID":       func(s *vehicle3d.Snapshot) { s.Wheels[2].GroundVoxelID = 99999 },
	}
	for name, mutate := range badSnaps {
		t.Run("reject-"+name, func(t *testing.T) {
			beforeHash := car.Checksum()
			beforeSnap := car.Save()
			s := car.Save()
			s.Steer = 0.42
			s.RayMask = physics3d.LayerBit(7)
			mutate(&s)
			if err := car.Restore(s, w); err == nil {
				t.Errorf("Restore accepted invalid snapshot: %s", name)
			}
			if car.Checksum() != beforeHash || !reflect.DeepEqual(car.Save(), beforeSnap) {
				t.Errorf("failed Restore (%s) partially mutated vehicle state", name)
			}
		})
	}
}

func TestDynamicsStepZeroAllocs(t *testing.T) {
	for _, mode := range []vehicle3d.WheelCastMode{
		vehicle3d.WheelCastRay,
		vehicle3d.WheelCastSphere,
		vehicle3d.WheelCastCylinder,
	} {
		t.Run(string(mode), func(t *testing.T) {
			w := physics3d.NewWorld()
			w.AddBody(physics3d.NewStaticBody(box(500, 1, 500), physics3d.Vec3{Y: -1}))
			cfg := vehicle3d.ReferenceConfig()
			cfg.WheelCast = mode
			cfg.Ackermann = 1.0
			cfg.Downforce = 2.0
			cfg.SteerCurve = []vehicle3d.SteerCurvePoint{{Speed: 0, Scale: 1}, {Speed: 30, Scale: 0.3}}
			cfg.AntiRollBars = []vehicle3d.AntiRollBarConfig{
				{LeftWheel: 0, RightWheel: 1, Stiffness: 18000},
				{LeftWheel: 2, RightWheel: 3, Stiffness: 14000},
			}
			cfg.TireCurve = &vehicle3d.TireCurveConfig{}
			for i := range cfg.Wheels {
				cfg.Wheels[i].Width = 0.24
			}
			car, err := vehicle3d.New(w, cfg, physics3d.Vec3{Y: 0.65}, physics3d.QuatIdentity())
			if err != nil {
				t.Fatal(err)
			}
			car.SurfaceResolver = func(hit vehicle3d.SurfaceHit) vehicle3d.SurfaceProperties {
				props := vehicle3d.DefaultSurfaceProperties(hit)
				props.MaterialIndex = 1
				return props
			}
			drive(w, car, vehicle3d.Input{Throttle: 0.8, Steer: 0.25}, rate/2)
			car.SetInput(vehicle3d.Input{Throttle: 0.8, Steer: 0.3})
			allocs := testing.AllocsPerRun(20, func() {
				car.Step(w, dt)
			})
			if allocs != 0 {
				t.Fatalf("Vehicle.Step(%s) allocated %v times per step, want 0", mode, allocs)
			}
		})
	}
}
