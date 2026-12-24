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

func sampleTransmission() *vehicle3d.TransmissionConfig {
	return &vehicle3d.TransmissionConfig{
		Mode:          vehicle3d.TransmissionAuto,
		GearRatios:    []float32{3.6, 2.3, 1.6, 1.2, 0.9},
		ReverseRatio:  3.4,
		FinalDrive:    3.7,
		MinRPM:        900,
		MaxRPM:        7000,
		ShiftUpRPM:    6200,
		ShiftDownRPM:  2600,
		ShiftTime:     0.12,
		ShiftCooldown: 0.35,
		Efficiency:    0.88,
		TorqueCurve: []vehicle3d.TorquePoint{
			{RPM: 900, Torque: 160},
			{RPM: 3000, Torque: 240},
			{RPM: 5000, Torque: 270},
			{RPM: 7000, Torque: 210},
		},
	}
}

func tankConfig() vehicle3d.Config {
	roadWheel := func(name string, x, z float32) vehicle3d.WheelConfig {
		return vehicle3d.WheelConfig{
			Name:       name,
			Anchor:     [3]float32{x, -0.2, z},
			Radius:     0.35,
			RestLength: 0.3,
			Stiffness:  90000,
			Damping:    12000,
			MaxForce:   60000,
			Friction:   1.1,
			Drive:      true,
			Brake:      true,
		}
	}
	return vehicle3d.Config{
		Version:            vehicle3d.ConfigVersion,
		Name:               "tank",
		Mass:               5000,
		ChassisHalfExtents: [3]float32{1.3, 0.45, 2.1},
		ChassisOffset:      [3]float32{0, 0.25, 0},
		EngineForce:        32000,
		ReverseForce:       24000,
		MaxSpeed:           18,
		MaxReverseSpeed:    8,
		BrakeForce:         45000,
		HandbrakeGrip:      0.8,
		MaxSteerAngle:      0,
		SteerRate:          90,
		Drag:               1.2,
		RollingResistance:  0.03,
		RollInfluence:      0.1,
		AngularDamping:     0.8,
		Wheels: []vehicle3d.WheelConfig{
			roadWheel("left-front", -1.15, -1.4),
			roadWheel("left-mid", -1.15, 0),
			roadWheel("left-rear", -1.15, 1.4),
			roadWheel("right-front", 1.15, -1.4),
			roadWheel("right-mid", 1.15, 0),
			roadWheel("right-rear", 1.15, 1.4),
		},
		Track: &vehicle3d.TrackConfig{
			LeftWheels:          []int{0, 1, 2},
			RightWheels:         []int{3, 4, 5},
			TurnTorqueScale:     1.0,
			PivotSpeedThreshold: 1.5,
			TrackInertia:        20,
			LateralGripScale:    0.5,
		},
	}
}

func motorcycleConfig() vehicle3d.Config {
	return vehicle3d.Config{
		Version:            vehicle3d.ConfigVersion,
		Name:               "sport-bike",
		Mass:               220,
		ChassisHalfExtents: [3]float32{0.22, 0.4, 0.9},
		ChassisOffset:      [3]float32{0, 0.1, 0},
		EngineForce:        2400,
		ReverseForce:       400,
		MaxSpeed:           55,
		MaxReverseSpeed:    4,
		BrakeForce:         3200,
		HandbrakeGrip:      0.5,
		MaxSteerAngle:      28,
		SteerRate:          160,
		Drag:               0.25,
		RollingResistance:  0.015,
		RollInfluence:      0.05,
		AngularDamping:     0.4,
		Wheels: []vehicle3d.WheelConfig{
			{
				Name:       "front",
				Anchor:     [3]float32{0, -0.15, -0.75},
				Radius:     0.32,
				RestLength: 0.28,
				Stiffness:  14000,
				Damping:    1600,
				MaxForce:   9000,
				Friction:   1.3,
				Steer:      true,
				Brake:      true,
			},
			{
				Name:       "rear",
				Anchor:     [3]float32{0, -0.15, 0.75},
				Radius:     0.32,
				RestLength: 0.28,
				Stiffness:  14000,
				Damping:    1600,
				MaxForce:   9000,
				Friction:   1.3,
				Drive:      true,
				Brake:      true,
				Handbrake:  true,
			},
		},
		Motorcycle: &vehicle3d.MotorcycleConfig{
			MaxLeanAngle:      42,
			LeanSmoothing:     0.12,
			CounterSteerSpeed: 5,
			CounterSteerGain:  0.25,
			MinSteerFactor:    0.25,
		},
	}
}

func flatGroundWorld() *physics3d.World {
	w := physics3d.NewWorld()
	w.AddBody(physics3d.NewStaticBody(box(2000, 1, 2000), physics3d.Vec3{Y: -1}))
	return w
}

func TestExtendedConfigRoundTripAndCopyIsolation(t *testing.T) {
	carCfg := vehicle3d.ReferenceConfig()
	carCfg.Differentials = []vehicle3d.DifferentialConfig{
		{LeftWheel: 0, RightWheel: 1, TorqueSplit: 0.4, LimitedSlipRatio: 2.5},
		{LeftWheel: 2, RightWheel: 3, TorqueSplit: 0.6, Locked: true},
	}
	carCfg.Transmission = sampleTransmission()
	carCfg.Assists = &vehicle3d.AssistsConfig{
		ABS: vehicle3d.ABSConfig{Enabled: true, SlipThreshold: 0.14, MinSpeed: 1.2, ReleaseFactor: 0.8},
		TCS: vehicle3d.TCSConfig{Enabled: true, SlipThreshold: 0.1, MaxCut: 0.9},
		ESC: vehicle3d.ESCConfig{Enabled: true, YawRateGain: 1.2, Deadzone: 0.12, MaxBrake: 0.75, MinSpeed: 2.5},
	}

	emptyMoto := motorcycleConfig()
	emptyMoto.Motorcycle = &vehicle3d.MotorcycleConfig{}
	emptyAssists := vehicle3d.ReferenceConfig()
	emptyAssists.Assists = &vehicle3d.AssistsConfig{}

	for name, cfg := range map[string]vehicle3d.Config{
		"car-full":      carCfg,
		"tank":          tankConfig(),
		"motorcycle":    motorcycleConfig(),
		"empty-moto":    emptyMoto,
		"empty-assists": emptyAssists,
	} {
		t.Run(name, func(t *testing.T) {
			a, err := vehicle3d.EncodeConfig(cfg)
			if err != nil {
				t.Fatalf("EncodeConfig: %v", err)
			}
			got, err := vehicle3d.ParseConfig(a)
			if err != nil {
				t.Fatalf("ParseConfig: %v\n%s", err, a)
			}
			if !reflect.DeepEqual(got, cfg) {
				t.Fatalf("round-trip mismatch:\n got %#v\nwant %#v", got, cfg)
			}
			b, err := vehicle3d.EncodeConfig(got)
			if err != nil {
				t.Fatalf("second EncodeConfig: %v", err)
			}
			if string(a) != string(b) {
				t.Fatalf("non-deterministic YAML:\n%s\nvs\n%s", a, b)
			}
		})
	}

	// Verify New and Config deep-copy slices and sub-config pointers.
	w := flatGroundWorld()
	car, err := vehicle3d.New(w, carCfg, physics3d.Vec3{Y: 0.65}, physics3d.QuatIdentity())
	if err != nil {
		t.Fatal(err)
	}
	carCfg.Differentials[0].TorqueSplit = 99
	carCfg.Transmission.GearRatios[0] = 99
	carCfg.Transmission.TorqueCurve[0].Torque = 9999
	carCfg.Assists.ABS.Enabled = false
	got := car.Config()
	if got.Differentials[0].TorqueSplit == 99 || got.Transmission.GearRatios[0] == 99 || got.Transmission.TorqueCurve[0].Torque == 9999 || !got.Assists.ABS.Enabled {
		t.Fatal("Vehicle shared mutable config state with caller")
	}
	got.Differentials[0].Locked = true
	got.Transmission.GearRatios[0] = 88
	if car.Config().Differentials[0].Locked || car.Config().Transmission.GearRatios[0] == 88 {
		t.Fatal("mutating Vehicle.Config() return value mutated internal config")
	}
}

func TestExtendedConfigValidateRejectsInvalid(t *testing.T) {
	nan := float32(math.NaN())
	inf := float32(math.Inf(1))

	cases := map[string]func(*vehicle3d.Config){
		"track and motorcycle": func(c *vehicle3d.Config) {
			c.Track = &vehicle3d.TrackConfig{LeftWheels: []int{0, 2}, RightWheels: []int{1, 3}}
			c.Motorcycle = &vehicle3d.MotorcycleConfig{}
		},
		"diff left oob": func(c *vehicle3d.Config) {
			c.Differentials = []vehicle3d.DifferentialConfig{{LeftWheel: -1, RightWheel: 1}}
		},
		"diff right oob": func(c *vehicle3d.Config) {
			c.Differentials = []vehicle3d.DifferentialConfig{{LeftWheel: 0, RightWheel: 4}}
		},
		"diff same wheel": func(c *vehicle3d.Config) {
			c.Differentials = []vehicle3d.DifferentialConfig{{LeftWheel: 2, RightWheel: 2}}
		},
		"diff duplicate wheel across diffs": func(c *vehicle3d.Config) {
			c.Differentials = []vehicle3d.DifferentialConfig{
				{LeftWheel: 0, RightWheel: 1},
				{LeftWheel: 1, RightWheel: 2},
			}
		},
		"diff nan split": func(c *vehicle3d.Config) {
			c.Differentials = []vehicle3d.DifferentialConfig{{LeftWheel: 2, RightWheel: 3, TorqueSplit: nan}}
		},
		"diff neg split": func(c *vehicle3d.Config) {
			c.Differentials = []vehicle3d.DifferentialConfig{{LeftWheel: 2, RightWheel: 3, TorqueSplit: -0.5}}
		},
		"diff inf lsd": func(c *vehicle3d.Config) {
			c.Differentials = []vehicle3d.DifferentialConfig{{LeftWheel: 2, RightWheel: 3, LimitedSlipRatio: inf}}
		},
		"diff neg lsd": func(c *vehicle3d.Config) {
			c.Differentials = []vehicle3d.DifferentialConfig{{LeftWheel: 2, RightWheel: 3, LimitedSlipRatio: -1}}
		},
		"trans bad mode": func(c *vehicle3d.Config) {
			c.Transmission = sampleTransmission()
			c.Transmission.Mode = "sequential"
		},
		"trans empty gears": func(c *vehicle3d.Config) {
			c.Transmission = sampleTransmission()
			c.Transmission.GearRatios = nil
		},
		"trans zero gear ratio": func(c *vehicle3d.Config) {
			c.Transmission = sampleTransmission()
			c.Transmission.GearRatios[1] = 0
		},
		"trans neg reverse": func(c *vehicle3d.Config) {
			c.Transmission = sampleTransmission()
			c.Transmission.ReverseRatio = -1
		},
		"trans zero finalDrive": func(c *vehicle3d.Config) {
			c.Transmission = sampleTransmission()
			c.Transmission.FinalDrive = 0
		},
		"trans maxRPM <= minRPM": func(c *vehicle3d.Config) {
			c.Transmission = sampleTransmission()
			c.Transmission.MaxRPM = c.Transmission.MinRPM
		},
		"trans shiftDown >= shiftUp": func(c *vehicle3d.Config) {
			c.Transmission = sampleTransmission()
			c.Transmission.ShiftDownRPM = 6300
		},
		"trans shiftUpSpeed bad len": func(c *vehicle3d.Config) {
			c.Transmission = sampleTransmission()
			c.Transmission.ShiftUpSpeed = []float32{10, 20}
		},
		"trans shiftUpSpeed non-ascending": func(c *vehicle3d.Config) {
			c.Transmission = sampleTransmission()
			c.Transmission.ShiftUpSpeed = []float32{10, 20, 18, 30}
		},
		"trans shiftDownSpeed >= shiftUpSpeed": func(c *vehicle3d.Config) {
			c.Transmission = sampleTransmission()
			c.Transmission.ShiftUpSpeed = []float32{10, 18, 26, 34}
			c.Transmission.ShiftDownSpeed = []float32{6, 18, 22, 30}
		},
		"trans efficiency > 1": func(c *vehicle3d.Config) {
			c.Transmission = sampleTransmission()
			c.Transmission.Efficiency = 1.2
		},
		"trans 1-point torqueCurve": func(c *vehicle3d.Config) {
			c.Transmission = sampleTransmission()
			c.Transmission.TorqueCurve = []vehicle3d.TorquePoint{{RPM: 1000, Torque: 200}}
		},
		"trans unsorted torqueCurve": func(c *vehicle3d.Config) {
			c.Transmission = sampleTransmission()
			c.Transmission.TorqueCurve = []vehicle3d.TorquePoint{{RPM: 3000, Torque: 200}, {RPM: 2000, Torque: 180}}
		},
		"abs bad slip": func(c *vehicle3d.Config) {
			c.Assists = &vehicle3d.AssistsConfig{ABS: vehicle3d.ABSConfig{Enabled: true, SlipThreshold: 1.5}}
		},
		"tcs bad maxCut": func(c *vehicle3d.Config) {
			c.Assists = &vehicle3d.AssistsConfig{TCS: vehicle3d.TCSConfig{Enabled: true, MaxCut: -0.1}}
		},
		"esc bad deadzone": func(c *vehicle3d.Config) {
			c.Assists = &vehicle3d.AssistsConfig{ESC: vehicle3d.ESCConfig{Enabled: true, Deadzone: nan}}
		},
		"track empty left": func(c *vehicle3d.Config) {
			c.Track = &vehicle3d.TrackConfig{RightWheels: []int{1, 3}}
		},
		"track overlap wheel": func(c *vehicle3d.Config) {
			c.Track = &vehicle3d.TrackConfig{LeftWheels: []int{0, 2}, RightWheels: []int{2, 3}}
		},
		"track oob wheel": func(c *vehicle3d.Config) {
			c.Track = &vehicle3d.TrackConfig{LeftWheels: []int{0, 9}, RightWheels: []int{1, 3}}
		},
		"track with differentials": func(c *vehicle3d.Config) {
			c.Track = &vehicle3d.TrackConfig{LeftWheels: []int{0, 2}, RightWheels: []int{1, 3}}
			c.Differentials = []vehicle3d.DifferentialConfig{{LeftWheel: 2, RightWheel: 3}}
		},
		"track with assists": func(c *vehicle3d.Config) {
			c.Track = &vehicle3d.TrackConfig{LeftWheels: []int{0, 2}, RightWheels: []int{1, 3}}
			c.Assists = &vehicle3d.AssistsConfig{ABS: vehicle3d.ABSConfig{Enabled: true}}
		},
		"moto 4 wheels": func(c *vehicle3d.Config) {
			c.Motorcycle = &vehicle3d.MotorcycleConfig{}
		},
		"moto 1 wheel": func(c *vehicle3d.Config) {
			c.Wheels = c.Wheels[:1]
			c.Motorcycle = &vehicle3d.MotorcycleConfig{}
		},
		"moto 3 wheels": func(c *vehicle3d.Config) {
			c.Wheels = c.Wheels[:3]
			c.Motorcycle = &vehicle3d.MotorcycleConfig{}
		},
	}

	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			cfg := vehicle3d.ReferenceConfig()
			mutate(&cfg)
			if err := cfg.Validate(); err == nil {
				t.Fatalf("%s: Validate accepted invalid config", name)
			}
			if _, err := vehicle3d.EncodeConfig(cfg); err == nil {
				t.Fatalf("%s: EncodeConfig accepted invalid config", name)
			}
		})
	}

	// Motorcycle field-level validation cases start from a valid 2-wheel motorcycle config.
	motoCases := map[string]func(*vehicle3d.Config){
		"moto maxLean > 65": func(c *vehicle3d.Config) {
			c.Motorcycle.MaxLeanAngle = 75
		},
		"moto neg spring": func(c *vehicle3d.Config) {
			c.Motorcycle.LeanSpring = -10
		},
		"moto bad minSteer": func(c *vehicle3d.Config) {
			c.Motorcycle.MinSteerFactor = 1.5
		},
	}
	for name, mutate := range motoCases {
		t.Run(name, func(t *testing.T) {
			cfg := motorcycleConfig()
			mutate(&cfg)
			if err := cfg.Validate(); err == nil {
				t.Fatalf("%s: Validate accepted invalid config", name)
			}
			if _, err := vehicle3d.EncodeConfig(cfg); err == nil {
				t.Fatalf("%s: EncodeConfig accepted invalid config", name)
			}
		})
	}
}

func TestParseConfigRejectsUnknownNestedFields(t *testing.T) {
	carCfg := vehicle3d.ReferenceConfig()
	carCfg.Differentials = []vehicle3d.DifferentialConfig{{LeftWheel: 2, RightWheel: 3, LimitedSlipRatio: 2}}
	carCfg.Transmission = sampleTransmission()
	carCfg.Assists = &vehicle3d.AssistsConfig{
		ABS: vehicle3d.ABSConfig{Enabled: true, SlipThreshold: 0.15},
		TCS: vehicle3d.TCSConfig{Enabled: true, SlipThreshold: 0.12},
		ESC: vehicle3d.ESCConfig{Enabled: true, Deadzone: 0.15},
	}
	carYAMLBytes, err := vehicle3d.EncodeConfig(carCfg)
	if err != nil {
		t.Fatal(err)
	}
	carYAML := string(carYAMLBytes)
	tankYAMLBytes, err := vehicle3d.EncodeConfig(tankConfig())
	if err != nil {
		t.Fatal(err)
	}
	tankYAML := string(tankYAMLBytes)
	motoYAMLBytes, err := vehicle3d.EncodeConfig(motorcycleConfig())
	if err != nil {
		t.Fatal(err)
	}
	motoYAML := string(motoYAMLBytes)

	cases := map[string]string{
		"differentials": strings.Replace(carYAML, "limitedSlipRatio: 2", "limitedSlipRatio: 2\n    bogusDiff: 1", 1),
		"transmission":  strings.Replace(carYAML, "finalDrive: 3.7", "finalDrive: 3.7\n  bogusTrans: 1", 1),
		"torqueCurve":   strings.Replace(carYAML, "torque: 160", "torque: 160\n      bogusPt: 1", 1),
		"assists":       strings.Replace(carYAML, "assists:", "assists:\n  bogusAssist: true", 1),
		"abs":           strings.Replace(carYAML, "slipThreshold: 0.15", "slipThreshold: 0.15\n    bogusABS: 1", 1),
		"tcs":           strings.Replace(carYAML, "slipThreshold: 0.12", "slipThreshold: 0.12\n    bogusTCS: 1", 1),
		"esc":           strings.Replace(carYAML, "deadzone: 0.15", "deadzone: 0.15\n    bogusESC: 1", 1),
		"track":         strings.Replace(tankYAML, "trackInertia: 20", "trackInertia: 20\n  bogusTrack: 1", 1),
		"motorcycle":    strings.Replace(motoYAML, "maxLeanAngle: 42", "maxLeanAngle: 42\n  bogusMoto: 1", 1),
	}
	for name, doc := range cases {
		t.Run(name, func(t *testing.T) {
			if doc == carYAML || doc == tankYAML || doc == motoYAML {
				t.Fatalf("test setup failed to inject unknown field into %s", name)
			}
			if _, err := vehicle3d.ParseConfig([]byte(doc)); err == nil {
				t.Fatalf("%s: ParseConfig accepted unknown nested field", name)
			}
		})
	}
}

func TestDifferentialsOpenVsLSDVsLockedOnSplitMu(t *testing.T) {
	runSplitMu := func(diff vehicle3d.DifferentialConfig) (speed, leftImpulse, rightImpulse float32) {
		w := flatGroundWorld()
		cfg := vehicle3d.ReferenceConfig()
		// Put rear-left wheel on ice (friction 0.08) and rear-right on dry tarmac (friction 1.2).
		cfg.Wheels[2].Friction = 0.08
		cfg.Wheels[3].Friction = 1.2
		cfg.Differentials = []vehicle3d.DifferentialConfig{diff}
		car, err := vehicle3d.New(w, cfg, physics3d.Vec3{Y: 0.65}, physics3d.QuatIdentity())
		if err != nil {
			t.Fatal(err)
		}
		drive(w, car, vehicle3d.Input{}, rate/2)
		for range rate {
			car.SetInput(vehicle3d.Input{Throttle: 1})
			car.Step(w, dt)
			leftImpulse += car.Wheels[2].DriveImpulse
			rightImpulse += car.Wheels[3].DriveImpulse
			w.Step(dt)
		}
		return car.Speed(), leftImpulse, rightImpulse
	}

	openSpd, openL, openR := runSplitMu(vehicle3d.DifferentialConfig{LeftWheel: 2, RightWheel: 3, LimitedSlipRatio: 1})
	lsdSpd, lsdL, lsdR := runSplitMu(vehicle3d.DifferentialConfig{LeftWheel: 2, RightWheel: 3, LimitedSlipRatio: 3})
	lockSpd, lockL, lockR := runSplitMu(vehicle3d.DifferentialConfig{LeftWheel: 2, RightWheel: 3, Locked: true})

	// Open diff caps the high-grip wheel to the low-grip wheel (~1:1, total ~2x ice wheel).
	if !(openL > 0) || !approx(openR/openL, 1.0, 0.15) {
		t.Fatalf("open diff impulse ratio R/L = %v (L=%v R=%v), want ~1.0", openR/openL, openL, openR)
	}
	// LSD transfers up to LimitedSlipRatio (3x) times the ice wheel's capacity to the tarmac wheel.
	if ratio := lsdR / lsdL; !(ratio >= 2.2) || !(ratio <= 3.5) {
		t.Fatalf("LSD (3.0) impulse ratio R/L = %v (L=%v R=%v), want ~3.0", ratio, lsdL, lsdR)
	}
	// Locked diff drives the tarmac wheel strongly, well beyond LSD, while still delivering ice-wheel traction.
	if !(lockL > 0) || !(lockR > lsdR*1.8) {
		t.Fatalf("locked diff impulses L=%v R=%v, want L>0 and R >> LSD (%v)", lockL, lockR, lsdR)
	}
	// Strictly monotonic acceleration: open < LSD < locked.
	if !(openSpd < lsdSpd && lsdSpd < lockSpd) {
		t.Fatalf("split-mu speeds not monotonic: open=%v lsd=%v locked=%v", openSpd, lsdSpd, lockSpd)
	}
	if !(lockSpd > openSpd*2.5) {
		t.Fatalf("locked speed %v did not substantially beat open speed %v on split-mu", lockSpd, openSpd)
	}
}

func TestDifferentialsAWDTorqueSplit(t *testing.T) {
	w := flatGroundWorld()
	cfg := vehicle3d.ReferenceConfig()
	for i := range cfg.Wheels {
		cfg.Wheels[i].Drive = true
	}
	cfg.Differentials = []vehicle3d.DifferentialConfig{
		{LeftWheel: 0, RightWheel: 1, TorqueSplit: 0.3, Locked: true},
		{LeftWheel: 2, RightWheel: 3, TorqueSplit: 0.7, Locked: true},
	}
	car, err := vehicle3d.New(w, cfg, physics3d.Vec3{Y: 0.65}, physics3d.QuatIdentity())
	if err != nil {
		t.Fatal(err)
	}
	drive(w, car, vehicle3d.Input{}, rate/2)
	car.SetInput(vehicle3d.Input{Throttle: 1})
	car.Step(w, dt)
	frontJ := car.Wheels[0].DriveImpulse + car.Wheels[1].DriveImpulse
	rearJ := car.Wheels[2].DriveImpulse + car.Wheels[3].DriveImpulse
	total := frontJ + rearJ
	if !(total > 0) {
		t.Fatalf("zero total AWD drive impulse")
	}
	if !approx(frontJ/total, 0.3, 0.02) || !approx(rearJ/total, 0.7, 0.02) {
		t.Fatalf("AWD torque split front=%v rear=%v, want 0.3/0.7", frontJ/total, rearJ/total)
	}
}

func TestMultiGearTransmissionAutoAndManual(t *testing.T) {
	t.Run("auto shifts up, down, reverse with hysteresis", func(t *testing.T) {
		w := flatGroundWorld()
		cfg := vehicle3d.ReferenceConfig()
		cfg.Transmission = sampleTransmission()
		car, err := vehicle3d.New(w, cfg, physics3d.Vec3{Y: 0.65}, physics3d.QuatIdentity())
		if err != nil {
			t.Fatal(err)
		}
		if car.Gear() != 1 || car.EngineRPM() != cfg.Transmission.MinRPM {
			t.Fatalf("initial gear=%d rpm=%v, want 1 and %v", car.Gear(), car.EngineRPM(), cfg.Transmission.MinRPM)
		}
		drive(w, car, vehicle3d.Input{}, rate/2)

		maxGear := 1
		sawShifting := false
		sawClutchZero := false
		rpmDropOnUpshift := false
		prevGear := car.Gear()
		prevRPM := car.EngineRPM()
		for range 10 * rate {
			car.SetInput(vehicle3d.Input{Throttle: 1})
			car.Step(w, dt)
			w.Step(dt)
			if !(car.EngineRPM() >= cfg.Transmission.MinRPM-1) || !(car.EngineRPM() <= cfg.Transmission.MaxRPM+1) {
				t.Fatalf("RPM %v out of [%v, %v]", car.EngineRPM(), cfg.Transmission.MinRPM, cfg.Transmission.MaxRPM)
			}
			if car.Gear() > maxGear {
				maxGear = car.Gear()
			}
			if car.Shifting() {
				sawShifting = true
			}
			if car.Clutch() == 0 {
				sawClutchZero = true
			}
			if car.Gear() > prevGear && prevRPM > 5500 {
				// After shift completes, RPM should be lower than pre-shift peak.
				rpmDropOnUpshift = true
			}
			prevGear = car.Gear()
			prevRPM = car.EngineRPM()
		}
		if maxGear < 3 {
			t.Fatalf("auto transmission only reached gear %d under 10s full throttle, want >= 3", maxGear)
		}
		if !sawShifting || !sawClutchZero || !rpmDropOnUpshift {
			t.Fatalf("shift lifecycle flags: shifting=%v clutchZero=%v rpmDrop=%v", sawShifting, sawClutchZero, rpmDropOnUpshift)
		}

		// Hold steady partial throttle to confirm no rapid gear hunting.
		shifts := 0
		lastG := car.Gear()
		for range 3 * rate {
			car.SetInput(vehicle3d.Input{Throttle: 0.25})
			car.Step(w, dt)
			w.Step(dt)
			if car.Gear() != lastG {
				shifts++
				lastG = car.Gear()
			}
		}
		if shifts > 2 {
			t.Fatalf("gear hunting detected during steady cruise: %d shifts in 3s", shifts)
		}

		// Brake to a halt: should downshift back to 1st gear.
		drive(w, car, vehicle3d.Input{Brake: 1}, 5*rate)
		if car.Gear() != 1 {
			t.Fatalf("gear after braking to a stop = %d, want 1", car.Gear())
		}

		// Negative throttle from standstill shifts to reverse and drives backward.
		drive(w, car, vehicle3d.Input{Throttle: -1}, 2*rate)
		if car.Gear() != -1 {
			t.Fatalf("gear under reverse throttle = %d, want -1", car.Gear())
		}
		if !(car.Speed() < -1) {
			t.Fatalf("reverse speed = %v, want < -1", car.Speed())
		}
	})

	t.Run("manual control and speed thresholds", func(t *testing.T) {
		w := flatGroundWorld()
		cfg := vehicle3d.ReferenceConfig()
		tr := sampleTransmission()
		tr.Mode = vehicle3d.TransmissionManual
		cfg.Transmission = tr
		car, err := vehicle3d.New(w, cfg, physics3d.Vec3{Y: 0.65}, physics3d.QuatIdentity())
		if err != nil {
			t.Fatal(err)
		}
		drive(w, car, vehicle3d.Input{}, rate/2)
		drive(w, car, vehicle3d.Input{Throttle: 1}, 3*rate)
		if car.Gear() != 1 {
			t.Fatalf("manual mode auto-shifted to gear %d", car.Gear())
		}
		if !car.ShiftUp() || car.Gear() != 2 {
			t.Fatalf("ShiftUp failed: gear=%d", car.Gear())
		}
		if !car.ShiftDown() || car.Gear() != 1 {
			t.Fatalf("ShiftDown failed: gear=%d", car.Gear())
		}
		if car.SetGear(99) || car.SetGear(-2) {
			t.Fatal("SetGear accepted out-of-range gear")
		}
		// Neutral produces zero drive.
		if !car.SetGear(0) {
			t.Fatal("SetGear(0) failed")
		}
		car.Body.Vel = physics3d.Vec3{}
		drive(w, car, vehicle3d.Input{Throttle: 1}, rate)
		if !(abs32Test(car.Speed()) <= 0.1) {
			t.Fatalf("car accelerated in neutral: speed=%v", car.Speed())
		}

		// Speed-threshold auto shifting.
		w2 := flatGroundWorld()
		cfg2 := vehicle3d.ReferenceConfig()
		tr2 := sampleTransmission()
		tr2.ShiftUpSpeed = []float32{7, 14, 22, 30}
		tr2.ShiftDownSpeed = []float32{4, 10, 17, 25}
		cfg2.Transmission = tr2
		car2, err := vehicle3d.New(w2, cfg2, physics3d.Vec3{Y: 0.65}, physics3d.QuatIdentity())
		if err != nil {
			t.Fatal(err)
		}
		drive(w2, car2, vehicle3d.Input{}, rate/2)
		drive(w2, car2, vehicle3d.Input{Throttle: 1}, 5*rate)
		if car2.Gear() < 2 {
			t.Fatalf("speed-threshold auto mode stayed in gear %d at speed %v", car2.Gear(), car2.Speed())
		}
	})
}

func TestAssistsABSTCSESC(t *testing.T) {
	t.Run("ABS prevents wheel lock and preserves steering under hard braking", func(t *testing.T) {
		runBrakeTurn := func(absEnabled bool) (minSpin, minSlip, turnX float32, sawABS bool) {
			w := flatGroundWorld()
			cfg := vehicle3d.ReferenceConfig()
			cfg.BrakeForce = 24000
			for i := range cfg.Wheels {
				cfg.Wheels[i].Friction = 0.35
			}
			cfg.Assists = &vehicle3d.AssistsConfig{
				ABS: vehicle3d.ABSConfig{Enabled: absEnabled},
			}
			car, err := vehicle3d.New(w, cfg, physics3d.Vec3{Y: 0.65}, physics3d.QuatIdentity())
			if err != nil {
				t.Fatal(err)
			}
			drive(w, car, vehicle3d.Input{}, rate/2)
			car.Body.Vel = physics3d.Vec3{Z: -18}
			minSpin = 1e9
			minSlip = 1
			for range rate / 2 {
				car.SetInput(vehicle3d.Input{Brake: 1, Steer: 0.7})
				car.Step(w, dt)
				if car.Assists().ABSActive {
					sawABS = true
				}
				minSpin = min(minSpin, car.Wheels[0].SpinSpeed)
				minSlip = min(minSlip, car.Wheels[0].SlipRatio)
				w.Step(dt)
			}
			return minSpin, minSlip, car.Forward().X, sawABS
		}

		offSpin, offSlip, offTurn, offABS := runBrakeTurn(false)
		onSpin, onSlip, onTurn, onABS := runBrakeTurn(true)
		if offABS || !onABS {
			t.Fatalf("ABSActive off=%v on=%v, want false/true", offABS, onABS)
		}
		if !(offSpin <= 1) {
			t.Fatalf("expected locked wheel without ABS, got minSpin=%v", offSpin)
		}
		if !(onSpin >= 10) {
			t.Fatalf("expected wheel to keep spinning with ABS, got minSpin=%v", onSpin)
		}
		if !(onSlip > offSlip+0.4) {
			t.Fatalf("ABS did not reduce braking slip: off=%v on=%v", offSlip, onSlip)
		}
		if !(onTurn > offTurn*1.3) {
			t.Fatalf("ABS did not preserve steering under hard braking: offTurn=%v onTurn=%v", offTurn, onTurn)
		}
	})

	t.Run("TCS cuts wheelspin on slippery surface", func(t *testing.T) {
		runSlipperyLaunch := func(tcsEnabled bool) (maxSlip, maxSpinExcess float32, sawTCS bool, peakCut float32) {
			w := flatGroundWorld()
			cfg := vehicle3d.ReferenceConfig()
			cfg.EngineForce = 8000
			for i := range cfg.Wheels {
				cfg.Wheels[i].Friction = 0.2
			}
			cfg.Assists = &vehicle3d.AssistsConfig{
				TCS: vehicle3d.TCSConfig{Enabled: tcsEnabled},
			}
			car, err := vehicle3d.New(w, cfg, physics3d.Vec3{Y: 0.65}, physics3d.QuatIdentity())
			if err != nil {
				t.Fatal(err)
			}
			drive(w, car, vehicle3d.Input{}, rate/2)
			for range rate {
				car.SetInput(vehicle3d.Input{Throttle: 1})
				car.Step(w, dt)
				st := car.Assists()
				if st.TCSActive {
					sawTCS = true
				}
				peakCut = max(peakCut, st.TCSCut)
				wh := car.Wheels[2]
				maxSlip = max(maxSlip, wh.SlipRatio)
				freeSpin := car.Speed() / wh.Config.Radius
				if ex := wh.SpinSpeed - freeSpin; ex > maxSpinExcess {
					maxSpinExcess = ex
				}
				w.Step(dt)
			}
			return maxSlip, maxSpinExcess, sawTCS, peakCut
		}

		offSlip, offEx, offTCS, _ := runSlipperyLaunch(false)
		onSlip, onEx, onTCS, peakCut := runSlipperyLaunch(true)
		if offTCS || !onTCS || !(peakCut > 0.2) {
			t.Fatalf("TCS telemetry: off=%v on=%v peakCut=%v", offTCS, onTCS, peakCut)
		}
		if !(onSlip < offSlip*0.4) {
			t.Fatalf("TCS did not reduce wheel slip ratio: off=%v on=%v", offSlip, onSlip)
		}
		if !(onEx < offEx*0.4) {
			t.Fatalf("TCS did not reduce wheelspin excess: off=%v on=%v", offEx, onEx)
		}
	})

	t.Run("ESC damps oversteer spin-out", func(t *testing.T) {
		runOversteer := func(escEnabled bool) (peakYaw, finalYawDev float32, sawESC bool) {
			w := flatGroundWorld()
			cfg := vehicle3d.ReferenceConfig()
			// Slick rear tires provoke oversteer when yaw-disturbed at speed.
			cfg.Wheels[2].Friction = 0.25
			cfg.Wheels[3].Friction = 0.25
			cfg.Assists = &vehicle3d.AssistsConfig{
				ESC: vehicle3d.ESCConfig{Enabled: escEnabled, YawRateGain: 1.5, Deadzone: 0.1},
			}
			car, err := vehicle3d.New(w, cfg, physics3d.Vec3{Y: 0.65}, physics3d.QuatIdentity())
			if err != nil {
				t.Fatal(err)
			}
			drive(w, car, vehicle3d.Input{}, rate/2)
			// Launch at 20 m/s with an oversteer yaw perturbation (spinning CCW / left).
			car.Body.Vel = physics3d.Vec3{Z: -20}
			car.Body.AngVel = physics3d.Vec3{Y: 2.2}
			for range rate {
				car.SetInput(vehicle3d.Input{Throttle: 0.6, Steer: 0})
				car.Step(w, dt)
				if car.Assists().ESCActive {
					sawESC = true
				}
				if ay := abs32Test(car.Body.AngVel.Y); ay > peakYaw {
					peakYaw = ay
				}
				w.Step(dt)
			}
			// Measure deviation from straight ahead (-Z).
			fwd := car.Forward()
			finalYawDev = float32(math.Abs(math.Atan2(float64(fwd.X), float64(-fwd.Z))))
			return peakYaw, finalYawDev, sawESC
		}

		_, offDev, offESC := runOversteer(false)
		_, onDev, onESC := runOversteer(true)
		if offESC || !onESC {
			t.Fatalf("ESCActive off=%v on=%v, want false/true", offESC, onESC)
		}
		if !(onDev < offDev*0.85) {
			t.Fatalf("ESC did not measurably reduce spin-out deviation: off=%v rad on=%v rad", offDev, onDev)
		}
	})
}

func TestTrackedVehiclePivotAndDrive(t *testing.T) {
	w := flatGroundWorld()
	car, err := vehicle3d.New(w, tankConfig(), physics3d.Vec3{Y: 0.8}, physics3d.QuatIdentity())
	if err != nil {
		t.Fatal(err)
	}
	// Let the tank settle and sleep.
	drive(w, car, vehicle3d.Input{}, 4*rate)
	if !car.Body.Sleeping {
		t.Fatal("settled tank did not sleep")
	}

	// Neutral-steer pivot right from sleep (Steer alone wakes a tracked vehicle).
	startPos := car.Body.Pos
	drive(w, car, vehicle3d.Input{Steer: 1}, 2*rate)
	if car.Body.Sleeping {
		t.Fatal("steer input did not wake sleeping tank")
	}
	leftSpd, rightSpd := car.TrackSpeeds()
	if !(leftSpd > 0) || !(rightSpd < 0) {
		t.Fatalf("pivot right track speeds = (%v, %v), want (+, -)", leftSpd, rightSpd)
	}
	// All road wheels on each belt share the exact same angular speed.
	for _, idx := range []int{0, 1, 2} {
		if car.Wheels[idx].SpinSpeed != leftSpd {
			t.Fatalf("left wheel %d spin %v != belt speed %v", idx, car.Wheels[idx].SpinSpeed, leftSpd)
		}
	}
	for _, idx := range []int{3, 4, 5} {
		if car.Wheels[idx].SpinSpeed != rightSpd {
			t.Fatalf("right wheel %d spin %v != belt speed %v", idx, car.Wheels[idx].SpinSpeed, rightSpd)
		}
	}
	// Heading rotated substantially right (clockwise from above, +X component) while staying near origin.
	fwd := car.Forward()
	yawAngle := math.Atan2(float64(fwd.X), float64(-fwd.Z))
	if !(yawAngle >= 0.7) {
		t.Fatalf("neutral-steer pivot right rotated only %v rad (fwd=%+v), want >= 0.7 rad", yawAngle, fwd)
	}
	dx := car.Body.Pos.X - startPos.X
	dz := car.Body.Pos.Z - startPos.Z
	if disp := float32(math.Hypot(float64(dx), float64(dz))); !(disp <= 0.5) {
		t.Fatalf("neutral-steer pivot drifted %v m from start, want <= 0.5 m", disp)
	}

	// Drive straight forward after reset.
	car.Reset(physics3d.Vec3{Y: 0.8}, physics3d.QuatIdentity())
	drive(w, car, vehicle3d.Input{}, rate/2)
	drive(w, car, vehicle3d.Input{Throttle: 1}, 2*rate)
	if !(car.Speed() >= 5) {
		t.Fatalf("tank forward speed = %v, want >= 5 m/s", car.Speed())
	}
	if !approx(car.Body.Pos.X, 0, 0.02) {
		t.Fatalf("tank drifted sideways driving straight: x=%v", car.Body.Pos.X)
	}
	// Steering left while pivoting rotates counter-clockwise.
	car.Reset(physics3d.Vec3{Y: 0.8}, physics3d.QuatIdentity())
	drive(w, car, vehicle3d.Input{}, rate/2)
	drive(w, car, vehicle3d.Input{Steer: -1}, rate)
	if !(car.Body.AngVel.Y > 0.2) {
		t.Fatalf("pivot left yaw rate = %v, want > 0.2", car.Body.AngVel.Y)
	}
}

func TestMotorcycleLeanStabilityAndCounterSteer(t *testing.T) {
	w := flatGroundWorld()
	bike, err := vehicle3d.New(w, motorcycleConfig(), physics3d.Vec3{Y: 0.7}, physics3d.QuatIdentity())
	if err != nil {
		t.Fatal(err)
	}

	// 1. Settles upright at rest without falling over.
	drive(w, bike, vehicle3d.Input{}, 2*rate)
	if up := bike.Up(); !(up.Y >= 0.99) {
		t.Fatalf("motorcycle tipped at rest: up=%+v lean=%v", up, bike.LeanAngle())
	}

	// 2. Accelerate straight ahead to cruising speed (~15 m/s) staying upright.
	drive(w, bike, vehicle3d.Input{Throttle: 0.8}, 2*rate)
	if !(bike.Speed() >= 10) {
		t.Fatalf("motorcycle speed = %v, want >= 10 m/s", bike.Speed())
	}
	if up := bike.Up(); !(up.Y >= 0.99) {
		t.Fatalf("motorcycle tilted driving straight: up=%+v", up)
	}

	// 3. Initiate a high-speed right corner: check counter-steer transient and stable right lean.
	bike.SetInput(vehicle3d.Input{Throttle: 0.4, Steer: 1})
	bike.Step(w, dt)
	earlySteer := bike.Wheels[0].SteerAngle
	w.Step(dt)

	maxLean := float32(0)
	for step := 1; step < 2*rate; step++ {
		bike.SetInput(vehicle3d.Input{Throttle: 0.4, Steer: 1})
		bike.Step(w, dt)
		w.Step(dt)
		if up := bike.Up(); !(up.Y >= 0.6) {
			t.Fatalf("motorcycle fell over in right corner at step %d: up=%+v lean=%v", step, up, bike.LeanAngle())
		}
		maxLean = max(maxLean, bike.LeanAngle())
	}
	steadySteer := bike.Wheels[0].SteerAngle
	// During initiation, counter-steer biases SteerAngle more positive (less right) than steady state.
	if !(earlySteer > steadySteer) {
		t.Fatalf("expected counter-steer transient on lean initiation: early=%v steady=%v", earlySteer, steadySteer)
	}
	if !(maxLean >= 0.15) {
		t.Fatalf("motorcycle did not lean into right turn: maxLean=%v rad", maxLean)
	}
	if !(bike.Forward().X > 0.3) {
		t.Fatalf("motorcycle did not turn right: forward=%+v", bike.Forward())
	}

	// 4. Straighten out and confirm it recovers upright cleanly.
	drive(w, bike, vehicle3d.Input{Throttle: 0.3, Steer: 0}, 2*rate)
	if !(abs32Test(bike.LeanAngle()) <= 0.08) || !(bike.Up().Y >= 0.98) {
		t.Fatalf("motorcycle failed to recover upright: lean=%v up=%+v", bike.LeanAngle(), bike.Up())
	}

	// 5. Corner left and verify negative lean without falling over.
	for step := range 2 * rate {
		bike.SetInput(vehicle3d.Input{Throttle: 0.4, Steer: -1})
		bike.Step(w, dt)
		w.Step(dt)
		if up := bike.Up(); !(up.Y >= 0.6) {
			t.Fatalf("motorcycle fell over in left corner at step %d: up=%+v", step, up)
		}
	}
	if !(bike.LeanAngle() <= -0.15) {
		t.Fatalf("motorcycle did not lean left: lean=%v rad", bike.LeanAngle())
	}
}

func TestExtendedSnapshotRestoreDeterminism(t *testing.T) {
	carCfg := vehicle3d.ReferenceConfig()
	carCfg.Differentials = []vehicle3d.DifferentialConfig{{LeftWheel: 2, RightWheel: 3, LimitedSlipRatio: 3.0}}
	carCfg.Transmission = sampleTransmission()
	carCfg.Assists = &vehicle3d.AssistsConfig{
		ABS: vehicle3d.ABSConfig{Enabled: true},
		TCS: vehicle3d.TCSConfig{Enabled: true},
		ESC: vehicle3d.ESCConfig{Enabled: true},
	}

	tankCfg := tankConfig()
	tankCfg.Transmission = sampleTransmission()

	motoCfg := motorcycleConfig()
	motoCfg.Transmission = sampleTransmission()
	motoCfg.Assists = &vehicle3d.AssistsConfig{ABS: vehicle3d.ABSConfig{Enabled: true}}

	archetypes := []struct {
		name string
		cfg  vehicle3d.Config
		y    float32
	}{
		{"lsd-trans-assists-car", carCfg, 0.65},
		{"tracked-tank", tankCfg, 0.8},
		{"motorcycle", motoCfg, 0.7},
	}

	for _, tc := range archetypes {
		t.Run(tc.name, func(t *testing.T) {
			w := flatGroundWorld()
			v, err := vehicle3d.New(w, tc.cfg, physics3d.Vec3{Y: tc.y}, physics3d.QuatIdentity())
			if err != nil {
				t.Fatal(err)
			}
			stepInput := func(step int) vehicle3d.Input {
				switch {
				case step < 80:
					return vehicle3d.Input{Throttle: 1}
				case step < 140:
					return vehicle3d.Input{Throttle: 0.7, Steer: 0.8}
				case step < 180:
					return vehicle3d.Input{Brake: 0.9, Steer: -0.5}
				default:
					return vehicle3d.Input{Throttle: 0.5, Steer: -0.6}
				}
			}

			for step := 0; step < 110; step++ {
				v.SetInput(stepInput(step))
				v.Step(w, dt)
				w.Step(dt)
			}

			wSnap := w.Save()
			vSnap := v.Save()
			midWHash := w.Checksum()
			midVHash := v.Checksum()

			rawW, err := json.Marshal(wSnap)
			if err != nil {
				t.Fatal(err)
			}
			rawV, err := json.Marshal(vSnap)
			if err != nil {
				t.Fatal(err)
			}
			var decW physics3d.WorldSnapshot
			var decV vehicle3d.Snapshot
			if err := json.Unmarshal(rawW, &decW); err != nil {
				t.Fatal(err)
			}
			if err := json.Unmarshal(rawV, &decV); err != nil {
				t.Fatal(err)
			}

			for step := 110; step < 220; step++ {
				v.SetInput(stepInput(step))
				v.Step(w, dt)
				w.Step(dt)
			}
			wantWHash := w.Checksum()
			wantVHash := v.Checksum()

			if err := w.Restore(decW); err != nil {
				t.Fatal(err)
			}
			if err := v.Restore(decV, w); err != nil {
				t.Fatal(err)
			}
			if w.Checksum() != midWHash || v.Checksum() != midVHash {
				t.Fatalf("mid checksum mismatch after restore: got (%#x, %#x), want (%#x, %#x)",
					w.Checksum(), v.Checksum(), midWHash, midVHash)
			}

			for step := 110; step < 220; step++ {
				v.SetInput(stepInput(step))
				v.Step(w, dt)
				w.Step(dt)
			}
			if w.Checksum() != wantWHash || v.Checksum() != wantVHash {
				t.Fatalf("end checksum mismatch after restore: got (%#x, %#x), want (%#x, %#x)",
					w.Checksum(), v.Checksum(), wantWHash, wantVHash)
			}

			// Verify Reset clears extended dynamic state.
			v.Reset(physics3d.Vec3{Y: tc.y}, physics3d.QuatIdentity())
			if v.Assists() != (vehicle3d.AssistState{}) || v.LeanAngle() != 0 || v.TargetLeanAngle() != 0 {
				t.Fatalf("Reset did not clear extended state: assists=%+v lean=%v targetLean=%v", v.Assists(), v.LeanAngle(), v.TargetLeanAngle())
			}
			ls, rs := v.TrackSpeeds()
			if ls != 0 || rs != 0 {
				t.Fatalf("Reset did not clear track speeds: (%v, %v)", ls, rs)
			}
			if tc.cfg.Transmission != nil && (v.Gear() != 1 || v.EngineRPM() != tc.cfg.Transmission.MinRPM || v.Clutch() != 1) {
				t.Fatalf("Reset did not reset transmission: gear=%d rpm=%v clutch=%v", v.Gear(), v.EngineRPM(), v.Clutch())
			}
		})
	}
}

func TestExtendedStepZeroAllocs(t *testing.T) {
	carCfg := vehicle3d.ReferenceConfig()
	carCfg.Differentials = []vehicle3d.DifferentialConfig{{LeftWheel: 2, RightWheel: 3, LimitedSlipRatio: 3}}
	carCfg.Transmission = sampleTransmission()
	carCfg.Assists = &vehicle3d.AssistsConfig{
		ABS: vehicle3d.ABSConfig{Enabled: true},
		TCS: vehicle3d.TCSConfig{Enabled: true},
		ESC: vehicle3d.ESCConfig{Enabled: true},
	}

	for name, cfg := range map[string]vehicle3d.Config{
		"car":        carCfg,
		"tank":       tankConfig(),
		"motorcycle": motorcycleConfig(),
	} {
		t.Run(name, func(t *testing.T) {
			w := flatGroundWorld()
			v, err := vehicle3d.New(w, cfg, physics3d.Vec3{Y: 0.75}, physics3d.QuatIdentity())
			if err != nil {
				t.Fatal(err)
			}
			v.SetInput(vehicle3d.Input{Throttle: 0.8, Steer: 0.3})
			// Warm up one step.
			v.Step(w, dt)
			w.Step(dt)
			allocs := testing.AllocsPerRun(20, func() {
				v.Step(w, dt)
			})
			if allocs != 0 {
				t.Fatalf("Vehicle.Step allocated %v times per step, want 0", allocs)
			}
		})
	}
}

func abs32Test(x float32) float32 {
	if x < 0 {
		return -x
	}
	return x
}

func TestDifferentialsAirborneWheelAndReverse(t *testing.T) {
	t.Run("airborne rear-left wheel", func(t *testing.T) {
		runAirborne := func(diff vehicle3d.DifferentialConfig) (speed, rightImpulse float32) {
			w := physics3d.NewWorld()
			// Ground covers x >= 0 so rear-right (x = +0.8) is grounded while rear-left (x = -0.8) hangs airborne.
			// Keep front wheels supported on a strip so chassis stays level, leaving only rear-left over a pit.
			w.AddBody(physics3d.NewStaticBody(box(100, 1, 100), physics3d.Vec3{X: 100, Y: -1}))
			w.AddBody(physics3d.NewStaticBody(box(100, 1, 100), physics3d.Vec3{X: -100, Y: -1, Z: -100.2}))
			cfg := vehicle3d.ReferenceConfig()
			cfg.Differentials = []vehicle3d.DifferentialConfig{diff}
			car, err := vehicle3d.New(w, cfg, physics3d.Vec3{Y: 0.65}, physics3d.QuatIdentity())
			if err != nil {
				t.Fatal(err)
			}
			// Verify wheel 2 (rear-left, anchor x=-0.8, z=+1.3) is airborne while wheel 3 (rear-right) is grounded.
			drive(w, car, vehicle3d.Input{}, 10)
			if car.Wheels[2].Contact || !car.Wheels[3].Contact {
				t.Fatalf("unexpected contacts: rear-left=%v rear-right=%v", car.Wheels[2].Contact, car.Wheels[3].Contact)
			}
			for range 20 {
				car.SetInput(vehicle3d.Input{Throttle: 1})
				car.Step(w, dt)
				rightImpulse += car.Wheels[3].DriveImpulse
				w.Step(dt)
			}
			return car.Speed(), rightImpulse
		}

		openSpd, openR := runAirborne(vehicle3d.DifferentialConfig{LeftWheel: 2, RightWheel: 3, LimitedSlipRatio: 1})
		lockSpd, lockR := runAirborne(vehicle3d.DifferentialConfig{LeftWheel: 2, RightWheel: 3, Locked: true})
		if openR != 0 || !(openSpd <= 0.05) {
			t.Fatalf("open diff drove with airborne wheel: speed=%v rightImpulse=%v", openSpd, openR)
		}
		if !(lockR > 50) || !(lockSpd >= 1.0) {
			t.Fatalf("locked diff failed to drive grounded wheel with opposite wheel airborne: speed=%v rightImpulse=%v", lockSpd, lockR)
		}
	})

	t.Run("split-mu in reverse", func(t *testing.T) {
		runRev := func(diff vehicle3d.DifferentialConfig) float32 {
			w := flatGroundWorld()
			cfg := vehicle3d.ReferenceConfig()
			cfg.Wheels[2].Friction = 0.06
			cfg.Wheels[3].Friction = 1.2
			cfg.Differentials = []vehicle3d.DifferentialConfig{diff}
			car, err := vehicle3d.New(w, cfg, physics3d.Vec3{Y: 0.65}, physics3d.QuatIdentity())
			if err != nil {
				t.Fatal(err)
			}
			drive(w, car, vehicle3d.Input{}, rate/2)
			drive(w, car, vehicle3d.Input{Throttle: -1}, rate)
			return -car.Speed()
		}
		openRev := runRev(vehicle3d.DifferentialConfig{LeftWheel: 2, RightWheel: 3, LimitedSlipRatio: 1})
		lsdRev := runRev(vehicle3d.DifferentialConfig{LeftWheel: 2, RightWheel: 3, LimitedSlipRatio: 3})
		lockRev := runRev(vehicle3d.DifferentialConfig{LeftWheel: 2, RightWheel: 3, Locked: true})
		if !(openRev < lsdRev && lsdRev < lockRev) {
			t.Fatalf("reverse split-mu speeds not monotonic: open=%v lsd=%v locked=%v", openRev, lsdRev, lockRev)
		}
	})
}

func TestESCReverseAndPastNinetySpinOut(t *testing.T) {
	t.Run("ESC damps yaw error in reverse without positive feedback", func(t *testing.T) {
		runRevYaw := func(escEnabled bool) (finalYawAbs float32, sawESC bool) {
			w := flatGroundWorld()
			cfg := vehicle3d.ReferenceConfig()
			cfg.Wheels[2].Friction = 0.25
			cfg.Wheels[3].Friction = 0.25
			cfg.Assists = &vehicle3d.AssistsConfig{
				ESC: vehicle3d.ESCConfig{Enabled: escEnabled, YawRateGain: 1.5, Deadzone: 0.1},
			}
			car, err := vehicle3d.New(w, cfg, physics3d.Vec3{Y: 0.65}, physics3d.QuatIdentity())
			if err != nil {
				t.Fatal(err)
			}
			drive(w, car, vehicle3d.Input{}, rate/2)
			// Reversing along +Z (speed = -12 m/s) with an unwanted CCW yaw spin while steering straight.
			car.Body.Vel = physics3d.Vec3{Z: 12}
			car.Body.AngVel = physics3d.Vec3{Y: 1.8}
			for range rate / 2 {
				car.SetInput(vehicle3d.Input{Steer: 0})
				car.Step(w, dt)
				if car.Assists().ESCActive {
					sawESC = true
				}
				w.Step(dt)
			}
			return abs32Test(car.Body.AngVel.Y), sawESC
		}
		offYaw, offESC := runRevYaw(false)
		onYaw, onESC := runRevYaw(true)
		if offESC || !onESC {
			t.Fatalf("reverse ESCActive off=%v on=%v, want false/true", offESC, onESC)
		}
		if !(onYaw < offYaw) {
			t.Fatalf("ESC amplified or failed to damp reverse yaw rate: off=%v on=%v", offYaw, onYaw)
		}
	})

	t.Run("ESC damps >90 degree spin-out when sliding backward", func(t *testing.T) {
		runBackwardSpin := func(escEnabled bool) (finalYawAbs float32, sawESC bool) {
			w := flatGroundWorld()
			cfg := vehicle3d.ReferenceConfig()
			cfg.Wheels[2].Friction = 0.3
			cfg.Wheels[3].Friction = 0.3
			cfg.Assists = &vehicle3d.AssistsConfig{
				ESC: vehicle3d.ESCConfig{Enabled: escEnabled, YawRateGain: 1.5, Deadzone: 0.1},
			}
			// Chassis rotated 135 degrees relative to travel direction (-Z) so wheelVf < 0.
			rot := physics3d.QuatFromAxisAngle(physics3d.Vec3{Y: 1}, float32(3*math.Pi/4))
			car, err := vehicle3d.New(w, cfg, physics3d.Vec3{Y: 0.65}, rot)
			if err != nil {
				t.Fatal(err)
			}
			drive(w, car, vehicle3d.Input{}, rate/2)
			car.Body.Vel = physics3d.Vec3{Z: -16}
			car.Body.AngVel = physics3d.Vec3{Y: 2.0}
			for range rate / 2 {
				car.SetInput(vehicle3d.Input{})
				car.Step(w, dt)
				if car.Assists().ESCActive {
					sawESC = true
				}
				w.Step(dt)
			}
			return abs32Test(car.Body.AngVel.Y), sawESC
		}
		offYaw, _ := runBackwardSpin(false)
		onYaw, onESC := runBackwardSpin(true)
		if !onESC {
			t.Fatal("ESC did not activate during >90 deg spin-out")
		}
		if !(onYaw < offYaw) {
			t.Fatalf("ESC amplified >90 deg spin-out instead of damping: off=%v on=%v", offYaw, onYaw)
		}
	})
}

func TestABSMinSpeedStopAndSlipThreshold(t *testing.T) {
	// 1. ABS disengages below MinSpeed so the vehicle stops cleanly to ~0 m/s.
	w := flatGroundWorld()
	cfg := vehicle3d.ReferenceConfig()
	cfg.BrakeForce = 20000
	cfg.Assists = &vehicle3d.AssistsConfig{
		ABS: vehicle3d.ABSConfig{Enabled: true, MinSpeed: 2.0},
	}
	car, err := vehicle3d.New(w, cfg, physics3d.Vec3{Y: 0.65}, physics3d.QuatIdentity())
	if err != nil {
		t.Fatal(err)
	}
	drive(w, car, vehicle3d.Input{}, rate/2)
	car.Body.Vel = physics3d.Vec3{Z: -10}
	drive(w, car, vehicle3d.Input{Brake: 1}, 3*rate)
	if !(abs32Test(car.Speed()) <= 0.05) {
		t.Fatalf("ABS prevented full stop below MinSpeed: speed=%v", car.Speed())
	}
	if car.Assists().ABSActive {
		t.Fatal("ABS stayed active at standstill")
	}

	// 2. ABSConfig.SlipThreshold measurably gates when ABS intervenes.
	checkABS := func(slipThresh float32) bool {
		w2 := flatGroundWorld()
		c2 := vehicle3d.ReferenceConfig()
		// Choose brake force slightly above tire grip (~1.25x) so estBrakeSlip ~0.20:
		// triggers at SlipThreshold=0.10, does not trigger at SlipThreshold=0.50.
		c2.BrakeForce = 10000
		for i := range c2.Wheels {
			c2.Wheels[i].Friction = 0.65
		}
		c2.Assists = &vehicle3d.AssistsConfig{
			ABS: vehicle3d.ABSConfig{Enabled: true, SlipThreshold: slipThresh, MinSpeed: 1.0},
		}
		v2, err := vehicle3d.New(w2, c2, physics3d.Vec3{Y: 0.65}, physics3d.QuatIdentity())
		if err != nil {
			t.Fatal(err)
		}
		drive(w2, v2, vehicle3d.Input{}, rate/2)
		v2.Body.Vel = physics3d.Vec3{Z: -12}
		v2.SetInput(vehicle3d.Input{Brake: 1})
		v2.Step(w2, dt)
		return v2.Assists().ABSActive
	}
	lowActive := checkABS(0.10)
	highActive := checkABS(0.50)
	if !lowActive || highActive {
		t.Fatalf("ABS SlipThreshold did not gate activation: low(0.10)=%v high(0.50)=%v, want true/false", lowActive, highActive)
	}
}

func TestTCSReverseAndDriveImpulseWithBrake(t *testing.T) {
	// TCS cuts reverse wheelspin on slippery ground.
	w := flatGroundWorld()
	cfg := vehicle3d.ReferenceConfig()
	cfg.ReverseForce = 6000
	for i := range cfg.Wheels {
		cfg.Wheels[i].Friction = 0.15
	}
	cfg.Assists = &vehicle3d.AssistsConfig{
		TCS: vehicle3d.TCSConfig{Enabled: true},
	}
	car, err := vehicle3d.New(w, cfg, physics3d.Vec3{Y: 0.65}, physics3d.QuatIdentity())
	if err != nil {
		t.Fatal(err)
	}
	drive(w, car, vehicle3d.Input{}, rate/2)
	sawTCS := false
	for range 20 {
		car.SetInput(vehicle3d.Input{Throttle: -1})
		car.Step(w, dt)
		if car.Assists().TCSActive {
			sawTCS = true
		}
		w.Step(dt)
	}
	if !sawTCS {
		t.Fatal("TCS did not intervene during slippery reverse launch")
	}

	// Simultaneous full throttle + heavy brake must never report DriveImpulse > maxJ or positive when brakes dominate.
	w2 := flatGroundWorld()
	cfg2 := vehicle3d.ReferenceConfig()
	cfg2.Assists = &vehicle3d.AssistsConfig{}
	car2, err := vehicle3d.New(w2, cfg2, physics3d.Vec3{Y: 0.65}, physics3d.QuatIdentity())
	if err != nil {
		t.Fatal(err)
	}
	drive(w2, car2, vehicle3d.Input{}, rate/2)
	car2.Body.Vel = physics3d.Vec3{Z: -10}
	car2.SetInput(vehicle3d.Input{Throttle: 1, Brake: 1})
	car2.Step(w2, dt)
	for _, idx := range []int{2, 3} {
		wh := car2.Wheels[idx]
		maxJ := wh.Config.Friction * wh.SuspensionForce * float32(dt.Seconds())
		if !(abs32Test(wh.DriveImpulse) <= maxJ+1e-4) {
			t.Fatalf("wheel %d DriveImpulse %v exceeded maxJ %v under throttle+brake", idx, wh.DriveImpulse, maxJ)
		}
		if !(wh.DriveImpulse <= 0) {
			t.Fatalf("wheel %d reported positive DriveImpulse %v while heavy brakes dominated", idx, wh.DriveImpulse)
		}
	}
}

func TestTransmissionEdgeCasesSetGearCooldownAndImmediateShift(t *testing.T) {
	// Manual SetGear on an auto transmission with ShiftTime == 0 holds the gear for ShiftCooldown.
	w := flatGroundWorld()
	cfg := vehicle3d.ReferenceConfig()
	tr := sampleTransmission()
	tr.ShiftTime = 0
	tr.ShiftCooldown = 0.5
	cfg.Transmission = tr
	car, err := vehicle3d.New(w, cfg, physics3d.Vec3{Y: 0.65}, physics3d.QuatIdentity())
	if err != nil {
		t.Fatal(err)
	}
	drive(w, car, vehicle3d.Input{}, rate/2)
	if !car.SetGear(3) || car.Gear() != 3 {
		t.Fatalf("SetGear(3) failed: gear=%d", car.Gear())
	}
	// Step 10 ticks (~0.17s < 0.5s cooldown) at standstill: auto mode must NOT immediately downshift back to 1.
	drive(w, car, vehicle3d.Input{Throttle: 0.2}, 10)
	if car.Gear() != 3 {
		t.Fatalf("auto transmission ignored ShiftCooldown after SetGear: gear=%d, want 3", car.Gear())
	}

	// Auto-brake still engages during shift cooldown when reverse throttle is applied at forward speed.
	car.Body.Vel = physics3d.Vec3{Z: -15}
	car.SetGear(2) // triggers cooldown
	beforeSpeed := car.Speed()
	drive(w, car, vehicle3d.Input{Throttle: -1}, 10)
	if !(car.Speed() < beforeSpeed-0.5) {
		t.Fatalf("auto-brake did not slow car during shiftCooldown: before=%v after=%v", beforeSpeed, car.Speed())
	}
}

func TestTrackedAsymmetricAirborneNeutralAndIdlerWheel(t *testing.T) {
	// 1. Tracked vehicle with Transmission respects neutral (gear 0) during pivot and supports coasting differential turns.
	w := flatGroundWorld()
	cfg := tankConfig()
	cfg.Transmission = sampleTransmission()
	// Add an unlisted idler wheel to verify sideFlag == 0 updates its SpinSpeed.
	cfg.Wheels = append(cfg.Wheels, vehicle3d.WheelConfig{
		Name:       "center-idler",
		Anchor:     [3]float32{0, -0.2, 0},
		Radius:     0.35,
		RestLength: 0.3,
		Stiffness:  20000,
		Damping:    3000,
		Friction:   0.5,
	})
	tank, err := vehicle3d.New(w, cfg, physics3d.Vec3{Y: 0.8}, physics3d.QuatIdentity())
	if err != nil {
		t.Fatal(err)
	}
	drive(w, tank, vehicle3d.Input{}, rate/2)

	// Shift to neutral in manual mode: steering alone must not pivot.
	cfgManual := tankConfig()
	trM := sampleTransmission()
	trM.Mode = vehicle3d.TransmissionManual
	cfgManual.Transmission = trM
	wM := flatGroundWorld()
	tankM, err := vehicle3d.New(wM, cfgManual, physics3d.Vec3{Y: 0.8}, physics3d.QuatIdentity())
	if err != nil {
		t.Fatal(err)
	}
	drive(wM, tankM, vehicle3d.Input{}, rate/2)
	if !tankM.SetGear(0) {
		t.Fatal("SetGear(0) failed")
	}
	drive(wM, tankM, vehicle3d.Input{Steer: 1}, rate/2)
	if !(abs32Test(tankM.Body.AngVel.Y) <= 0.05) {
		t.Fatalf("tracked vehicle pivoted in neutral gear: angVel.Y=%v", tankM.Body.AngVel.Y)
	}

	// Coasting turn above PivotSpeedThreshold with Transmission in gear 1 still turns via differential belts.
	drive(w, tank, vehicle3d.Input{Throttle: 1}, rate)
	if !(tank.Wheels[6].SpinSpeed > 1) {
		t.Fatalf("unlisted idler wheel did not spin while driving: spin=%v", tank.Wheels[6].SpinSpeed)
	}
	drive(w, tank, vehicle3d.Input{Throttle: 0, Steer: 1}, rate/2)
	if !(tank.Body.AngVel.Y < -0.1) {
		t.Fatalf("coasting differential turn with transmission failed to turn right: angVel.Y=%v", tank.Body.AngVel.Y)
	}

	// 2. Asymmetric airborne road wheels on a belt keep identical coupled SpinSpeed.
	wAir := physics3d.NewWorld()
	// Ground ends at z = -0.5 so front road wheels (z = -1.4) hang over the edge while mid/rear stay grounded.
	wAir.AddBody(physics3d.NewStaticBody(box(50, 1, 50), physics3d.Vec3{Y: -1, Z: 49.5}))
	tankAir, err := vehicle3d.New(wAir, tankConfig(), physics3d.Vec3{Y: 0.8, Z: 0}, physics3d.QuatIdentity())
	if err != nil {
		t.Fatal(err)
	}
	drive(wAir, tankAir, vehicle3d.Input{Throttle: 0.6}, 15)
	if tankAir.Wheels[0].Contact || !tankAir.Wheels[1].Contact {
		t.Fatalf("expected front-left airborne and mid-left grounded, got front=%v mid=%v", tankAir.Wheels[0].Contact, tankAir.Wheels[1].Contact)
	}
	leftSpd, _ := tankAir.TrackSpeeds()
	if tankAir.Wheels[0].SpinSpeed != leftSpd || tankAir.Wheels[1].SpinSpeed != leftSpd {
		t.Fatalf("airborne road wheel decoupled from belt: front=%v mid=%v belt=%v", tankAir.Wheels[0].SpinSpeed, tankAir.Wheels[1].SpinSpeed, leftSpd)
	}
}

func TestRestoreValidationAndLegacyV1Compatibility(t *testing.T) {
	nan := float32(math.NaN())
	inf := float32(math.Inf(1))

	// 1. Extended car rejects out-of-range gear and invalid extended floats without mutating vehicle state.
	w := flatGroundWorld()
	cfg := vehicle3d.ReferenceConfig()
	cfg.Transmission = sampleTransmission()
	car, err := vehicle3d.New(w, cfg, physics3d.Vec3{Y: 0.65}, physics3d.QuatIdentity())
	if err != nil {
		t.Fatal(err)
	}
	drive(w, car, vehicle3d.Input{Throttle: 1}, 30)
	baseSnap := car.Save()
	beforeHash := car.Checksum()

	invalidSnaps := map[string]func(*vehicle3d.Snapshot){
		"gear too high":  func(s *vehicle3d.Snapshot) { s.Gear = 99 },
		"gear too low":   func(s *vehicle3d.Snapshot) { s.Gear = -2 },
		"neg rpm":        func(s *vehicle3d.Snapshot) { s.EngineRPM = -100 },
		"nan rpm":        func(s *vehicle3d.Snapshot) { s.EngineRPM = nan },
		"clutch > 1":     func(s *vehicle3d.Snapshot) { s.Clutch = 1.5 },
		"clutch < 0":     func(s *vehicle3d.Snapshot) { s.Clutch = -0.1 },
		"neg shiftTimer": func(s *vehicle3d.Snapshot) { s.ShiftTimer = -0.1 },
		"neg cooldown":   func(s *vehicle3d.Snapshot) { s.ShiftCooldown = -0.1 },
		"inf trackSpeed": func(s *vehicle3d.Snapshot) { s.LeftTrackSpeed = inf },
		"nan lean":       func(s *vehicle3d.Snapshot) { s.LeanAngle = nan },
		"bad tcsCut":     func(s *vehicle3d.Snapshot) { s.Assists.TCSCut = 2 },
		"nan wheelSlip":  func(s *vehicle3d.Snapshot) { s.Wheels[0].SlipRatio = nan },
	}
	for name, mutate := range invalidSnaps {
		t.Run(name, func(t *testing.T) {
			s := baseSnap
			s.Wheels = append([]vehicle3d.WheelSnapshot(nil), baseSnap.Wheels...)
			mutate(&s)
			if err := car.Restore(s, w); err == nil {
				t.Fatalf("%s: Restore accepted invalid snapshot", name)
			}
			if car.Checksum() != beforeHash {
				t.Fatalf("%s: failed Restore mutated Vehicle state", name)
			}
		})
	}

	// Non-transmission car rejects non-zero Gear.
	wPlain, plainCar := flatWorld(t)
	plainSnap := plainCar.Save()
	plainSnap.Gear = 1
	if err := plainCar.Restore(plainSnap, wPlain); err == nil {
		t.Fatal("Restore accepted non-zero gear on car without transmission")
	}

	// 2. Legacy v1 JSON snapshot (without extended fields) restores cleanly into an extended-config vehicle.
	legacyJSON := `{"version":1,"bodyID":0,"rayMask":0,"input":{"Throttle":0.5,"Brake":0,"Steer":0,"Handbrake":false},"steer":0,"wheels":[{"contact":true,"contactPoint":{"X":0,"Y":0,"Z":0},"contactNormal":{"X":0,"Y":1,"Z":0},"suspensionLength":0.2,"suspensionForce":2943,"steerAngle":0,"spinSpeed":0,"spinAngle":0},{"contact":true,"contactPoint":{"X":0,"Y":0,"Z":0},"contactNormal":{"X":0,"Y":1,"Z":0},"suspensionLength":0.2,"suspensionForce":2943,"steerAngle":0,"spinSpeed":0,"spinAngle":0},{"contact":true,"contactPoint":{"X":0,"Y":0,"Z":0},"contactNormal":{"X":0,"Y":1,"Z":0},"suspensionLength":0.2,"suspensionForce":2943,"steerAngle":0,"spinSpeed":0,"spinAngle":0},{"contact":true,"contactPoint":{"X":0,"Y":0,"Z":0},"contactNormal":{"X":0,"Y":1,"Z":0},"suspensionLength":0.2,"suspensionForce":2943,"steerAngle":0,"spinSpeed":0,"spinAngle":0}]}`
	var legacySnap vehicle3d.Snapshot
	if err := json.Unmarshal([]byte(legacyJSON), &legacySnap); err != nil {
		t.Fatal(err)
	}
	if err := car.Restore(legacySnap, w); err != nil {
		t.Fatalf("legacy v1 snapshot failed to restore into extended car: %v", err)
	}
	if car.EngineRPM() != cfg.Transmission.MinRPM || car.Clutch() != 1 {
		t.Fatalf("legacy restore did not initialize RPM/clutch: rpm=%v clutch=%v", car.EngineRPM(), car.Clutch())
	}
	// Stepping after legacy restore succeeds cleanly and shifts into 1st gear under throttle.
	drive(w, car, vehicle3d.Input{Throttle: 1}, 20)
	if car.Gear() != 1 || !(car.Speed() > 0) {
		t.Fatalf("post-legacy-restore stepping failed: gear=%d speed=%v", car.Gear(), car.Speed())
	}
}
