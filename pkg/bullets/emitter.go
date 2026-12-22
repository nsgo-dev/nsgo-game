package bullets

import (
	"fmt"
	"math"
	"math/bits"
	"slices"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/random"
	"github.com/nsgo-dev/nsgo-game/pkg/sprite"
)

const degToRad = math.Pi / 180

// Emitter fires one pattern's shots into a field at the pattern's times. It draws the pattern's jitter, and the seeds of the sub-patterns its bullets split into, from its own random stream, so two emitters with the same pattern and seed, moved and stepped alike, spawn the same bullets, children included.
//
// An Emitter is not safe for concurrent use.
type Emitter struct {
	// X and Y are where its shots start, in the field's coordinates; move them with the thing that shoots.
	X, Y float32
	// TargetX and TargetY are what an Aimed pattern aims at, such as the player.
	TargetX, TargetY float32
	// Stopped, when true, pauses the emitter: Update neither fires nor runs its clock, and Done reports true. Once Stopped is false again, the emitter picks up its pattern where it paused, owing no shots for the time it was stopped.
	Stopped bool

	field   *Field
	plan    *plan
	rng     *random.Stream
	elapsed time.Duration
	shot    int
	// heading turns every shot, in degrees: a sub-pattern's emitter fires turned to the heading of the bullet that split into it.
	heading float64
}

// plan is a pattern resolved against a field: its copy of the pattern, the sprite its bullets draw, and the plan of the sub-pattern its bullets split into, if any.
type plan struct {
	pattern Pattern
	sprite  sprite.Sprite
	// then is the sub-pattern's plan, and splitAt the age at which a bullet splits into it.
	then    *plan
	splitAt time.Duration
}

// newPlan returns a plan of a copy of p, looking its frame up in f's atlas. It does not resolve p.Then.
func newPlan(f *Field, p *Pattern) (*plan, error) {
	pl := &plan{pattern: p.clone()}
	if p.Frame != "" {
		if f.Atlas == nil {
			return nil, fmt.Errorf("bullets: pattern %q: frame %q needs a field with an atlas", p.Name, p.Frame)
		}
		frame, ok := f.Atlas.Frames[p.Frame]
		if !ok {
			return nil, fmt.Errorf("bullets: pattern %q: the atlas has no frame %q", p.Name, p.Frame)
		}
		pl.sprite = bulletSprite(frame, p.Z)
	}
	return pl, nil
}

// clone returns a copy of p that shares no memory with it.
func (p *Pattern) clone() Pattern {
	c := *p
	c.SpeedCurve = slices.Clone(p.SpeedCurve)
	if p.Then != nil {
		t := *p.Then
		c.Then = &t
	}
	return c
}

// NewEmitter returns an emitter that fires a copy of p into f, drawing jitter from a stream seeded with seed. It returns an error when p is invalid, names a frame that f's atlas does not have, or has a Then, whose pattern only its file can name: make such an emitter with File.NewEmitter.
func NewEmitter(f *Field, p *Pattern, seed uint64) (*Emitter, error) {
	if f == nil {
		return nil, fmt.Errorf("bullets: nil field")
	}
	if p == nil {
		return nil, fmt.Errorf("bullets: nil pattern")
	}
	if err := p.Validate(); err != nil {
		return nil, fmt.Errorf("bullets: %w", err)
	}
	if p.Then != nil {
		return nil, fmt.Errorf("bullets: pattern %q splits into pattern %q: make its emitter with File.NewEmitter", p.Name, p.Then.Pattern)
	}
	pl, err := newPlan(f, p)
	if err != nil {
		return nil, err
	}
	return &Emitter{field: f, plan: pl, rng: random.New(seed)}, nil
}

// NewEmitter returns an emitter that fires a copy of the file's pattern named name into f, drawing jitter from a stream seeded with seed. Unlike the function NewEmitter, it takes patterns with a Then, resolving the sub-patterns their bullets split into from the file. It returns an error when the file is invalid, has no pattern named name, or the pattern or one of its sub-patterns names a frame that f's atlas does not have.
func (file *File) NewEmitter(f *Field, name string, seed uint64) (*Emitter, error) {
	if f == nil {
		return nil, fmt.Errorf("bullets: nil field")
	}
	if err := file.Validate(); err != nil {
		return nil, fmt.Errorf("bullets: %w", err)
	}
	if _, ok := file.Pattern(name); !ok {
		return nil, fmt.Errorf("bullets: the file has no pattern %q", name)
	}
	plans := make(map[string]*plan)
	var resolve func(name string) (*plan, error)
	resolve = func(name string) (*plan, error) {
		if pl, ok := plans[name]; ok {
			return pl, nil
		}
		p, _ := file.Pattern(name)
		pl, err := newPlan(f, p)
		if err != nil {
			return nil, err
		}
		// Validate has ruled out cycles, so the recursion ends within len(file.Patterns) calls.
		if p.Then != nil {
			if pl.then, err = resolve(p.Then.Pattern); err != nil {
				return nil, err
			}
			pl.splitAt = p.Then.After
			if pl.splitAt == 0 {
				pl.splitAt = p.Lifetime
			}
		}
		plans[name] = pl
		return pl, nil
	}
	pl, err := resolve(name)
	if err != nil {
		return nil, err
	}
	return &Emitter{field: f, plan: pl, rng: random.New(seed)}, nil
}

// bulletSprite returns a sprite of frame turning about the frame's pivot, or about its center when it has none, so a bullet's position is the middle of its picture.
func bulletSprite(frame sprite.Frame, z int) sprite.Sprite {
	s := sprite.NewSprite(frame)
	if frame.PivotX == 0 && frame.PivotY == 0 {
		w, h := frame.Width, frame.Height
		if w == 0 && h == 0 {
			w, h = frame.W, frame.H
		}
		s.OriginX, s.OriginY = w/2, h/2
	}
	s.Z = z
	return s
}

// Pattern returns a copy of the emitter's pattern.
func (e *Emitter) Pattern() Pattern { return e.plan.pattern.clone() }

// Seed returns the seed of the emitter's random stream.
func (e *Emitter) Seed() uint64 { return e.rng.Seed() }

// Shots returns how many shots the emitter has fired since it was made or reset.
func (e *Emitter) Shots() int { return e.shot }

// Elapsed returns how long the emitter has run since it was made or reset, not counting the time it was stopped.
func (e *Emitter) Elapsed() time.Duration { return e.elapsed }

// Done reports whether the emitter fires no more shots: it is stopped, or has fired all of a pattern's Shots.
func (e *Emitter) Done() bool {
	return e.Stopped || (e.plan.pattern.Shots > 0 && e.shot >= e.plan.pattern.Shots)
}

// Reset starts the emitter over from its first shot, with its random stream rewound to its seed, and lets it fire again if it was stopped. It leaves bullets already fired in the field.
func (e *Emitter) Reset() {
	e.rng.Reset()
	e.elapsed = 0
	e.shot = 0
	e.Stopped = false
}

// Update runs the emitter's clock on by dt and fires each shot due in that time into its field, returning the number of bullets it spawned. A shot due partway through dt spawns its bullets where they are at its end, so update the field before its emitters.
//
// A shot past the field's Limit spawns only as many bullets as fit; it still counts as fired and draws the same random numbers, so the bullets that do spawn are the same as with no limit.
//
// One call fires at most MaxCount bullets' worth of shots, and at least one shot. When more shots are due, as after a long dt from a hitch, it fires the latest of them and skips the earlier ones: they count as fired but spawn nothing and draw no random numbers. This bounds the work of a step whatever the pattern's Interval and dt.
func (e *Emitter) Update(dt time.Duration) int {
	if dt <= 0 || e.Stopped {
		return 0
	}
	end := e.elapsed + dt
	return e.fireDue(end, e.due(end))
}

// fireDue fires the shots from the current one up to due, each moved on to end, and runs the clock to end. It fires at most MaxCount bullets' worth of shots, and at least one, as Update describes.
func (e *Emitter) fireDue(end time.Duration, due int) int {
	p := &e.plan.pattern
	if budget := max(1, MaxCount/p.Count); due-e.shot > budget {
		e.shot = due - budget
	}
	spawned := 0
	for ; e.shot < due; e.shot++ {
		at := p.Delay + time.Duration(e.shot)*p.Interval
		spawned += e.fire(end - at)
	}
	e.elapsed = end
	return spawned
}

// launch starts e over as the emitter of sub-pattern pl, split from a bullet at (x, y) heading heading radians late ago, seeded with seed, and fires the shots due by now, including one due at the split itself.
func (e *Emitter) launch(pl *plan, x, y, heading float32, late time.Duration, seed uint64) int {
	e.plan = pl
	e.rng.SetSeed(seed)
	e.X, e.Y = x, y
	e.TargetX, e.TargetY = x, y
	e.Stopped = false
	e.heading = float64(heading) / degToRad
	e.elapsed = 0
	e.shot = 0
	// Durations are whole nanoseconds, so the shots due at or before late are those due before late+1.
	return e.fireDue(late, e.due(late+1))
}

// due returns how many of the pattern's shots are due before end: those whose time, Delay plus Interval for each shot before them, is earlier than end, up to the pattern's Shots.
func (e *Emitter) due(end time.Duration) int {
	p := &e.plan.pattern
	if end <= p.Delay {
		return 0
	}
	n := 1
	if p.Interval > 0 {
		n = int((end-p.Delay-1)/p.Interval) + 1
	}
	if p.Shots > 0 {
		n = min(n, p.Shots)
	}
	return n
}

// fire spawns the current shot's bullets, each moved on by late, the time since the shot was due.
func (e *Emitter) fire(late time.Duration) int {
	pl := e.plan
	p := &pl.pattern
	base := float64(p.Angle) + float64(e.shot)*float64(p.Spin) + e.heading
	if p.Sweep != 0 {
		base += float64(p.Sweep) * sweepWave(e.shot, p.Interval, p.SweepPeriod)
	}
	step := 360 / float64(p.Count)
	if p.Kind == Aimed {
		dx, dy := float64(e.TargetX-e.X), float64(e.TargetY-e.Y)
		if dx != 0 || dy != 0 {
			base += math.Atan2(dy, dx) / degToRad
		}
		if p.Count > 1 {
			if p.Spread < 360 {
				step = float64(p.Spread) / float64(p.Count-1)
			}
			base -= step * float64(p.Count-1) / 2
		}
	}
	spawned := 0
	for i := range p.Count {
		angle := base + float64(i)*step
		if p.AngleJitter > 0 {
			angle += float64(e.rng.Range32(-p.AngleJitter, p.AngleJitter))
		}
		speed := p.Speed
		if n := len(p.SpeedCurve); n > 0 {
			speed *= p.SpeedCurve[i%n]
		}
		if p.SpeedJitter > 0 {
			speed = max(0, speed+e.rng.Range32(-p.SpeedJitter, p.SpeedJitter))
		}
		var seed uint64
		if pl.then != nil {
			seed = e.rng.Uint64()
		}
		b := e.field.spawn()
		if b == nil {
			continue
		}
		*b = Bullet{
			X:        e.X,
			Y:        e.Y,
			Speed:    speed,
			Radius:   p.Radius,
			Lifetime: p.Lifetime,
			Pattern:  p.Name,
			Shot:     e.shot,
			Sprite:   pl.sprite,
			accel:    p.Accel,
			turn:     float32(float64(p.Turn) * degToRad),
			face:     p.FaceHeading,
			then:     pl.then,
			splitAt:  pl.splitAt,
			seed:     seed,
		}
		b.setHeading(float32(math.Remainder(angle, 360) * degToRad))
		b.Sprite.X, b.Sprite.Y = b.X, b.Y
		switch {
		case pl.then != nil && late > pl.splitAt:
			// A bullet fired after its split time, as in a long step, stops where it splits and keeps its age, so the field's next Update splits it there with the time since.
			b.advance(pl.splitAt)
			b.Age = late
		case late > 0:
			b.advance(late)
		}
		spawned++
	}
	return spawned
}

// sweepWave returns sin(2π t / period) for t, the time of shot after the first, shot times interval. It reduces t modulo period in whole nanoseconds first, so the wave stays exact however long the pattern has fired.
func sweepWave(shot int, interval, period time.Duration) float64 {
	hi, lo := bits.Mul64(uint64(shot), uint64(interval))
	t := bits.Rem64(hi, lo, uint64(period))
	return math.Sin(2 * math.Pi * float64(t) / float64(period))
}
