package main

import (
	"fmt"
	"io/fs"
	"math"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/anim3d"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
)

// stepRate is how many fixed steps the game takes a second.
const stepRate = 60

// The scene's object IDs and layer names the game drives.
const (
	heroID       = "hero"
	walkerID     = "villager_walk"
	stallID      = "villager_stall"
	sunID        = "sun"
	bladesID     = "mill_blades"
	fireLightID  = "fire_light"
	lampSuffix   = "_light"
	solidLayer   = "solid"
	lampsLayer   = "lamps"
	fireBasketID = "fire_basket"
)

// The hero's movement and the third-person camera.
const (
	walkSpeed   = 1.9 // meters per second at a full push of the stick
	sprintSpeed = 4.2 // meters per second while sprinting
	heroRadius  = 0.28
	turnRate    = 10.0 // how fast the hero turns toward where it walks, per second
	// worldRadius keeps the hero inside the ring of hills.
	worldRadius = 27.0

	cameraFOV      = 0.82
	cameraNear     = 0.1
	cameraFar      = 220
	cameraLift     = 1.05
	cameraDistance = 6.2
	cameraMinPitch = 0.05
	cameraMaxPitch = 1.15
	cameraTurnRate = 2.4 // radians per second at a full push of the camera stick
)

// The walking villager's loop around the fountain.
const (
	walkerRadius = 3.25
	walkerSpeed  = 1.05
)

// footprint is the ground plan of a solid prop: the rectangle in X and Z the hero cannot enter.
type footprint struct {
	minX, minZ, maxX, maxZ float32
}

// actorAnim is a glTF character's animation player and the nodes it poses.
type actorAnim struct {
	player *anim3d.Player
	nodes  []*scene3d.Node
	clip   string
}

// play crossfades to clip unless it is already playing.
func (a *actorAnim) play(clip string, fade time.Duration) {
	if a == nil || a.clip == clip {
		return
	}
	if err := a.player.CrossfadeByName(clip, fade); err == nil {
		a.clip = clip
	}
}

func (a *actorAnim) step(dt time.Duration) {
	if a == nil {
		return
	}
	a.player.Step(dt)
	a.player.ApplyToNodes(a.nodes)
}

// controls is what the player asks for on one step.
type controls struct {
	// moveX and moveY are the movement stick, x to the right and y away from the camera.
	moveX, moveY float32
	// lookX and lookY turn the camera around the hero and tilt it.
	lookX, lookY float32
	sprint       bool
	// timeScale is how many hours of the day pass per second of play: 0 holds the time.
	timeScale float64
	// scripted leaves the hero and the camera to the attract mode, which places them itself.
	scripted bool
}

// town is the square and everything moving in it: the built scene, the hero and the villagers, the windmill, the lights and the time of day. It knows nothing of devices or the GPU, so tests step it and read its state.
type town struct {
	Doc   *sceneformat.SceneDoc
	World *scene3d.Scene
	Level *scenemodel.Built

	hero, walker, stall *actorAnim
	heroNode            *scene3d.Node
	walkerNode          *scene3d.Node
	blades              *scene3d.Node
	bladesRest          math3d.Quat
	sun                 *scenemodel.Light
	lamps               []*scenemodel.Light
	fire                *scenemodel.Light
	fireAt              math3d.Vec3
	solids              []footprint

	// lampIntensity and fireIntensity are the point lights' brightness at full night.
	lampIntensity, fireIntensity float32
	keyIntensity                 float32

	Hour    float64
	Light   daylight
	elapsed time.Duration

	heroPos, prevHeroPos math3d.Vec3
	heroYaw, prevHeroYaw float32
	heroSpeed            float32
	walkerAngle          float32

	camYaw, prevCamYaw     float32
	camPitch, prevCamPitch float32
}

// startHour is the time of day the square opens at: late afternoon, the light already warm.
const startHour = 16.4

// loadTown builds the square from levelScenePath in fsys.
func loadTown(fsys fs.FS) (*town, error) {
	data, err := fs.ReadFile(fsys, levelScenePath)
	if err != nil {
		return nil, err
	}
	doc, err := sceneformat.ParseWith(data, sceneformat.ParseOptions{File: levelScenePath})
	if err != nil {
		return nil, err
	}
	world := scene3d.NewScene()
	built, err := scenemodel.Build(doc, world.Root(), scenemodel.NewAssets(fsys))
	if err != nil {
		return nil, fmt.Errorf("build %s: %w", levelScenePath, err)
	}
	t := &town{Doc: doc, World: world, Level: built, lampIntensity: 9, fireIntensity: 7}
	if t.hero, err = t.anim(heroID, "idle"); err != nil {
		return nil, err
	}
	if t.walker, err = t.anim(walkerID, "walk"); err != nil {
		return nil, err
	}
	if t.stall, err = t.anim(stallID, "idle"); err != nil {
		return nil, err
	}
	t.heroNode, t.walkerNode = built.Node(heroID), built.Node(walkerID)
	if t.blades = built.Node(bladesID); t.blades == nil {
		return nil, fmt.Errorf("%s: no %q object", levelScenePath, bladesID)
	}
	t.bladesRest = t.blades.Local.Rot
	if n := built.Node(fireBasketID); n != nil {
		t.fireAt = n.WorldTransform().Pos.Add(math3d.Vec3{Y: 0.85})
	}

	lampIDs := map[string]bool{}
	for _, l := range doc.Layers {
		if l.Name != lampsLayer {
			continue
		}
		for _, o := range l.Objects {
			lampIDs[o.ID] = true
		}
	}
	for _, l := range built.Lights {
		switch {
		case l.Object == sunID:
			t.sun = l
			t.keyIntensity = l.Doc.EffectiveIntensity()
		case l.Object == fireLightID:
			t.fire = l
		case lampIDs[l.Object] && strings.HasSuffix(l.Object, lampSuffix):
			t.lamps = append(t.lamps, l)
		}
	}
	if t.sun == nil {
		return nil, fmt.Errorf("%s: no %q light", levelScenePath, sunID)
	}
	t.solids = solidFootprints(doc, built)
	t.reset()
	return t, nil
}

// anim starts clip on the character the object id loads.
func (t *town) anim(id, clip string) (*actorAnim, error) {
	m := t.Level.Models[id]
	if m == nil || m.Doc == nil {
		return nil, fmt.Errorf("%s: no model object %q", levelScenePath, id)
	}
	p, err := anim3d.NewPlayer(m.Doc)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", id, err)
	}
	p.SetLoop(true)
	if err := p.PlayByName(clip); err != nil {
		return nil, fmt.Errorf("%s: %w", id, err)
	}
	a := &actorAnim{player: p, nodes: m.Nodes, clip: clip}
	a.step(0)
	return a, nil
}

// reset puts the hero back where the scene places it, the camera behind them and the clock at startHour.
func (t *town) reset() {
	tr := t.heroNode.Local
	t.heroPos, t.prevHeroPos = tr.Pos, tr.Pos
	t.heroYaw, t.prevHeroYaw = math.Pi, math.Pi
	t.heroSpeed = 0
	t.camYaw, t.prevCamYaw = 0.35, 0.35
	t.camPitch, t.prevCamPitch = 0.32, 0.32
	t.walkerAngle = 0
	t.elapsed = 0
	t.setHour(startHour)
	t.placeHero()
}

// solidFootprints returns the ground plan of every drawable in the scene's solid layer: the rectangle around its vertices less than kneeHeight above the ground, so a tree blocks at its trunk and not under its canopy.
func solidFootprints(doc *sceneformat.SceneDoc, b *scenemodel.Built) []footprint {
	const kneeHeight = 0.6
	solid := map[string]bool{}
	for _, l := range doc.Layers {
		if l.Name == solidLayer {
			for _, o := range l.Objects {
				solid[o.ID] = true
			}
		}
	}
	var out []footprint
	for _, d := range b.Drawables {
		if !solid[d.Object] || d.Skin != nil {
			continue
		}
		m := d.Node.WorldMatrix()
		box := math3d.AABBEmpty()
		for _, p := range d.Parts {
			for _, v := range p.Mesh.Positions {
				w := m.TransformPoint(v)
				if w.Y < kneeHeight {
					box = box.ExpandPoint(w)
				}
			}
		}
		if box.Empty() || box.Max.X-box.Min.X > 20 || box.Max.Z-box.Min.Z > 20 {
			// The hills are scenery beyond the edge of the walkable world.
			continue
		}
		out = append(out, footprint{minX: box.Min.X, minZ: box.Min.Z, maxX: box.Max.X, maxZ: box.Max.Z})
	}
	return out
}

// collide pushes the circle at p of radius r out of every footprint and back inside worldRadius.
func (t *town) collide(p math3d.Vec3, r float32) math3d.Vec3 {
	for range 2 {
		for _, f := range t.solids {
			cx := min(max(p.X, f.minX), f.maxX)
			cz := min(max(p.Z, f.minZ), f.maxZ)
			dx, dz := p.X-cx, p.Z-cz
			d2 := dx*dx + dz*dz
			if d2 >= r*r {
				continue
			}
			if d2 > 1e-8 {
				d := float32(math.Sqrt(float64(d2)))
				p.X += dx / d * (r - d)
				p.Z += dz / d * (r - d)
				continue
			}
			// The center is inside the rectangle: leave by the nearest side.
			left, right, back, front := p.X-f.minX, f.maxX-p.X, p.Z-f.minZ, f.maxZ-p.Z
			switch min(left, right, back, front) {
			case left:
				p.X = f.minX - r
			case right:
				p.X = f.maxX + r
			case back:
				p.Z = f.minZ - r
			default:
				p.Z = f.maxZ + r
			}
		}
	}
	if d := float32(math.Hypot(float64(p.X), float64(p.Z))); d > worldRadius {
		p.X *= worldRadius / d
		p.Z *= worldRadius / d
	}
	return p
}

// step advances the square by one fixed step of dt under c.
func (t *town) step(c controls, dt time.Duration) {
	secs := float32(dt.Seconds())
	t.elapsed += dt
	t.prevCamYaw, t.prevCamPitch = t.camYaw, t.camPitch
	if !c.scripted {
		t.prevHeroPos, t.prevHeroYaw = t.heroPos, t.heroYaw
		t.stepHero(c, secs)
	}
	t.hero.step(dt)
	t.placeHero()

	// The villager walks counter-clockwise around the fountain.
	t.walkerAngle = wrapAngle(t.walkerAngle + walkerSpeed/walkerRadius*secs)
	a := float64(t.walkerAngle)
	t.walkerNode.SetPosition(math3d.Vec3{X: walkerRadius * float32(math.Cos(a)), Z: -walkerRadius * float32(math.Sin(a))})
	t.walkerNode.SetRotation(math3d.QuatFromAxisAngle(math3d.Vec3Up(), float32(a)+math.Pi))
	t.walker.step(dt)
	t.stall.step(dt)

	sail := float32(t.elapsed.Seconds()) * 0.9
	t.blades.SetRotation(t.bladesRest.Mul(math3d.QuatFromAxisAngle(math3d.Vec3Right(), sail)))

	if c.timeScale != 0 {
		t.setHour(t.Hour + c.timeScale*dt.Seconds())
	} else {
		t.applyFlicker()
	}
}

// stepHero turns the camera and moves and animates the hero under c for secs seconds.
func (t *town) stepHero(c controls, secs float32) {
	t.camYaw = wrapAngle(t.camYaw - c.lookX*cameraTurnRate*secs)
	t.camPitch = min(max(t.camPitch+c.lookY*cameraTurnRate*0.6*secs, cameraMinPitch), cameraMaxPitch)

	move := math3d.Vec3{X: c.moveX, Z: -c.moveY}
	push := min(move.Len(), 1)
	speed := float32(0)
	if push > 0.05 {
		// Turn the stick into the world: forward is away from the camera.
		sy, cy := float32(math.Sin(float64(t.camYaw))), float32(math.Cos(float64(t.camYaw)))
		dir := math3d.Vec3{X: move.X*cy + move.Z*sy, Z: -move.X*sy + move.Z*cy}.Norm()
		speed = walkSpeed * push
		if c.sprint {
			speed = sprintSpeed * push
		}
		t.heroPos = t.collide(t.heroPos.Add(dir.Scale(speed*secs)), heroRadius)
		want := float32(math.Atan2(float64(dir.X), float64(dir.Z)))
		t.heroYaw = wrapAngle(t.heroYaw + wrapAngle(want-t.heroYaw)*min(1, turnRate*secs))
	}
	t.heroSpeed = speed
	switch {
	case speed > walkSpeed*1.2:
		t.hero.play("sprint", 180*time.Millisecond)
		t.hero.player.SetSpeed(speed / sprintSpeed * 1.1)
	case speed > 0:
		t.hero.play("walk", 180*time.Millisecond)
		t.hero.player.SetSpeed(max(0.6, speed/walkSpeed))
	default:
		t.hero.play("idle", 250*time.Millisecond)
		t.hero.player.SetSpeed(1)
	}
}

// placeHero moves the hero's node to its simulated position and heading.
func (t *town) placeHero() {
	t.heroNode.SetPosition(t.heroPos)
	t.heroNode.SetRotation(math3d.QuatFromAxisAngle(math3d.Vec3Up(), t.heroYaw))
}

// setHour moves the clock to hour and relights the square for it: the sun or moon, the ambient and image light and the lanterns. The renderer gives the fog the color of the sky it bakes for the hour.
func (t *town) setHour(hour float64) {
	t.Hour = math.Mod(hour, 24)
	if t.Hour < 0 {
		t.Hour += 24
	}
	d := daylightAt(t.Hour)
	t.Light = d

	up := math3d.Vec3Up()
	if math.Abs(float64(d.KeyDirection.Y)) > 0.98 {
		up = math3d.Vec3Right()
	}
	if n := t.sun.Node; n != nil {
		n.SetRotation(math3d.LookRotation(d.KeyDirection, up))
	}
	t.sun.Doc.Color = hexColor(d.KeyColor)
	t.sun.Doc.Temperature = nil
	key := d.KeyIntensity
	t.sun.Doc.Intensity = &key

	env := &t.Level.Environment
	env.Ambient = d.Ambient
	env.IBLIntensity = d.IBL
	t.applyFlicker()
}

// applyFlicker sets the lanterns and the fire basket for the hour, with a small flicker in the fire.
func (t *town) applyFlicker() {
	night := t.Light.Night
	for i, l := range t.lamps {
		v := t.lampIntensity * night * (0.96 + 0.04*float32(math.Sin(t.elapsed.Seconds()*3.1+float64(i)*1.7)))
		l.Doc.Intensity = &v
	}
	if t.fire != nil {
		s := t.elapsed.Seconds()
		f := 0.8 + 0.12*math.Sin(s*11.0) + 0.08*math.Sin(s*17.3+1.1)
		v := t.fireIntensity * float32(f) * (0.35 + 0.65*night)
		t.fire.Doc.Intensity = &v
	}
}

// camera is the third-person camera following the hero, interpolated by alpha, for a view of aspect width over height.
func (t *town) camera(alpha, aspect float32) scene3d.Camera {
	target := t.prevHeroPos.Lerp(t.heroPos, alpha).Add(math3d.Vec3{Y: cameraLift})
	yaw := t.prevCamYaw + wrapAngle(t.camYaw-t.prevCamYaw)*alpha
	pitch := t.prevCamPitch + (t.camPitch-t.prevCamPitch)*alpha
	cp := float32(math.Cos(float64(pitch)))
	offset := math3d.Vec3{
		X: float32(math.Sin(float64(yaw))) * cp,
		Y: float32(math.Sin(float64(pitch))),
		Z: float32(math.Cos(float64(yaw))) * cp,
	}.Scale(cameraDistance)
	return lookCamera(target.Add(offset), target, aspect)
}

// lookCamera is a perspective camera at eye looking at target.
func lookCamera(eye, target math3d.Vec3, aspect float32) scene3d.Camera {
	cam := scene3d.NewPerspectiveCamera(eye, cameraFOV, aspect, cameraNear, cameraFar)
	cam.LookAt(target, math3d.Vec3Up())
	return *cam
}

// wrapAngle wraps a to [-pi, pi).
func wrapAngle(a float32) float32 {
	return float32(math.Remainder(float64(a), 2*math.Pi))
}

// hexColor writes a linear color as the "#rrggbb" sRGB color a light definition takes.
func hexColor(c math3d.Vec3) string {
	s := render3d.LinearToSRGB(c)
	b := func(v float32) byte { return byte(min(max(v, 0), 1)*255 + 0.5) }
	const digits = "0123456789abcdef"
	out := []byte{'#', 0, 0, 0, 0, 0, 0}
	for i, v := range []byte{b(s.X), b(s.Y), b(s.Z)} {
		out[1+2*i], out[2+2*i] = digits[v>>4], digits[v&15]
	}
	return string(out)
}
