package main

import (
	"math"

	"github.com/nsgo-dev/nsgo-game/pkg/physics"
	"github.com/nsgo-dev/nsgo/core"
)

// The stage's colors.
var (
	colorBackground = core.RGB(0x0f1d2e)
	colorHills      = core.RGB(0x16304a)
	colorGround     = core.RGB(0x2f4a2a)
	colorGroundTop  = core.RGB(0x4f7a3a)
	colorSlingshot  = core.RGB(0x8b5a2b)
	colorBand       = core.RGB(0x3b1f0f)
	colorProjectile = core.RGB(0xe94f37)
	colorPreview    = core.RGBA(0xf8fafc, 0.55)
	colorJoint      = core.RGB(0xcbd5e1)
	colorTarget     = core.RGB(0x7bd389)
	colorTargetEye  = core.RGB(0x0b1a10)
	colorEdge       = core.RGBA(0x000000, 0.35)
)

// materialColors are the fill colors of the materials physics.yaml defines; another material draws in colorOther.
var materialColors = map[string]core.Color{
	"wood":  core.RGB(0xc8914f),
	"stone": core.RGB(0x8d99ae),
	"glass": core.RGBA(0x9be7ff, 0.6),
}

var colorOther = core.RGB(0xb08968)

// worldPoint is a point on the stage, in world units.
type worldPoint struct{ x, y float64 }

// stageLayout fits the stage into a view: the view position of the stage's origin and the points one world unit takes.
type stageLayout struct {
	x, y, scale float32
}

// layoutFor centers t's stage in a view of size, as large as fits.
func layoutFor(size core.Size, t *Tuning) stageLayout {
	w, h := float32(size.Width), float32(size.Height)
	sw, sh := float32(t.World.Width), float32(t.World.Height)
	scale := max(min(w/sw, h/sh), 0.01)
	return stageLayout{x: (w - sw*scale) / 2, y: (h - sh*scale) / 2, scale: scale}
}

// toWorld returns the stage position of p, a point of the view.
func (l stageLayout) toWorld(p core.Point) worldPoint {
	return worldPoint{x: float64((float32(p.X) - l.x) / l.scale), y: float64((float32(p.Y) - l.y) / l.scale)}
}

// toView returns the view position of p, a point of the stage.
func (l stageLayout) toView(p worldPoint) core.Point {
	return core.Point{X: core.Points(float32(p.x)*l.scale + l.x), Y: core.Points(float32(p.y)*l.scale + l.y)}
}

// draw paints the stage into a view of size: the sky and ground, the slingshot with the pouch where it is pulled to, the bodies, the joints, the projectile, the trajectory preview and the bursts of what broke.
func (g *toppleGame) draw(d *core.Drawing, size core.Size) {
	_ = g.frame.Get() // redraws on every frame the loop draws
	w, h := float32(size.Width), float32(size.Height)
	d.SetFillColor(colorBackground).FillRect(0, 0, w, h)
	if g.sim == nil {
		return
	}
	t := g.tuning
	l := layoutFor(size, t)
	d.Save().Translate(l.x, l.y).Scale(l.scale, l.scale)
	g.drawHills(d, t)
	d.Restore()
	ground := float32(t.World.GroundY)*l.scale + l.y
	d.SetFillColor(colorGround).FillRect(0, ground, w, h-ground)
	d.SetFillColor(colorGroundTop).FillRect(0, ground, w, max(4*l.scale, 1))

	d.Save().Translate(l.x, l.y).Scale(l.scale, l.scale)
	g.drawSlingshotBack(d, t)
	for _, p := range g.sim.pieces {
		if !p.gone {
			drawPiece(d, p)
		}
	}
	g.drawJoints(d)
	if b := g.sim.Projectile(); b != nil {
		drawBall(d, b.X, b.Y, b.Shape.Circle.R, colorProjectile)
	}
	if g.showsAim() {
		d.SetFillColor(colorPreview)
		for _, p := range g.sim.Preview(g.aim, previewDots) {
			d.BeginPath().Ellipse(float32(p.X), float32(p.Y), 4, 4).Fill()
		}
	}
	g.drawSlingshotFront(d, t)
	g.drawBursts(d)
	d.Restore()
}

// showsAim reports whether the pouch holds a projectile ready to aim: the stage is ready for a launch and the result is not up.
func (g *toppleGame) showsAim() bool {
	return !g.ended && g.sim.CanLaunch()
}

// drawHills paints the hills on the horizon behind the stage, whose lower halves the ground then covers.
func (g *toppleGame) drawHills(d *core.Drawing, t *Tuning) {
	gy := float32(t.World.GroundY)
	d.SetFillColor(colorHills)
	for _, hill := range [...][3]float32{{300, 260, 120}, {760, 380, 170}, {1300, 320, 140}} {
		d.BeginPath().Ellipse(hill[0], gy, hill[1], hill[2]).Fill()
	}
}

// pouch returns where the pouch is drawn: at rest, or pulled back along the aim while a launch is ready.
func (g *toppleGame) pouch(t *Tuning) (x, y float32) {
	sl := t.Slingshot
	x, y = float32(sl.X), float32(sl.Y)
	if !g.showsAim() {
		return x, y
	}
	rad := float64(g.aim.Angle) * math.Pi / 180
	pull := sl.MaxPull * float64(g.aim.Power) / 100
	return x - float32(pull*math.Cos(rad)), y + float32(pull*math.Sin(rad))
}

// drawSlingshotBack paints the slingshot's post, its back fork and the band behind the projectile.
func (g *toppleGame) drawSlingshotBack(d *core.Drawing, t *Tuning) {
	sl := t.Slingshot
	x, y := float32(sl.X), float32(sl.Y)
	gy := float32(t.World.GroundY)
	d.SetFillColor(colorSlingshot).BeginPath().RoundRect(x-9, y+30, 18, gy-y-30, 6).Fill()
	d.SetStrokeColor(colorSlingshot).SetLineWidth(14).SetLineCap(core.CapRound).
		BeginPath().MoveTo(x, y+40).LineTo(x-26, y-14).Stroke()
	px, py := g.pouch(t)
	d.SetStrokeColor(colorBand).SetLineWidth(7).BeginPath().MoveTo(x-26, y-14).LineTo(px, py).Stroke()
	if g.showsAim() {
		drawBall(d, px, py, float32(t.Projectile.Radius), colorProjectile)
	}
}

// drawSlingshotFront paints the band and fork in front of the projectile.
func (g *toppleGame) drawSlingshotFront(d *core.Drawing, t *Tuning) {
	sl := t.Slingshot
	x, y := float32(sl.X), float32(sl.Y)
	px, py := g.pouch(t)
	d.SetStrokeColor(colorBand).SetLineWidth(7).BeginPath().MoveTo(px, py).LineTo(x+26, y-14).Stroke()
	d.SetStrokeColor(colorSlingshot).SetLineWidth(14).SetLineCap(core.CapRound).
		BeginPath().MoveTo(x, y+40).LineTo(x+26, y-14).Stroke()
}

// drawBall paints a ball of radius r centered on x, y.
func drawBall(d *core.Drawing, x, y, r float32, c core.Color) {
	d.SetFillColor(c).BeginPath().Ellipse(x, y, r, r).Fill()
	d.SetStrokeColor(colorEdge).SetLineWidth(2).BeginPath().Ellipse(x, y, r, r).Stroke()
}

// drawPiece paints a block or target where its body is.
func drawPiece(d *core.Drawing, p *piece) {
	b := p.body
	if p.def.Target {
		r := b.Shape.Circle.R
		drawBall(d, b.X, b.Y, r, colorTarget)
		// Two eyes that turn with the body.
		s, c := math.Sincos(float64(b.Angle))
		for _, side := range [2]float32{-1, 1} {
			ex, ey := side*r*0.35, -r*0.15
			x := b.X + ex*float32(c) - ey*float32(s)
			y := b.Y + ex*float32(s) + ey*float32(c)
			d.SetFillColor(colorTargetEye).BeginPath().Ellipse(x, y, r*0.14, r*0.18).Fill()
		}
		return
	}
	fill, ok := materialColors[p.material.Name]
	if !ok {
		fill = colorOther
	}
	switch b.Shape.Kind {
	case physics.ShapeCircle:
		drawBall(d, b.X, b.Y, b.Shape.Circle.R, fill)
	case physics.ShapePolygon:
		poly := b.Shape.Polygon
		d.BeginPath()
		for i := range poly.Count {
			v := poly.Vertices[i]
			if i == 0 {
				d.MoveTo(float32(v.X), float32(v.Y))
			} else {
				d.LineTo(float32(v.X), float32(v.Y))
			}
		}
		d.ClosePath().SetFillColor(fill).Fill().SetStrokeColor(colorEdge).SetLineWidth(2).Stroke()
	default:
		w, h := float32(p.def.Size[0]), float32(p.def.Size[1])
		d.Save().Translate(b.X, b.Y).Rotate(b.Angle)
		d.SetFillColor(fill).BeginPath().RoundRect(-w/2, -h/2, w, h, 3).Fill()
		d.SetStrokeColor(colorEdge).SetLineWidth(2).BeginPath().RoundRect(-w/2, -h/2, w, h, 3).Stroke()
		if p.material.Name == "wood" && w > 2*h {
			d.BeginPath().MoveTo(-w/2+6, 0).LineTo(w/2-6, 0).Stroke()
		}
		d.Restore()
	}
}

// drawJoints paints each joint still holding: a rope between a distance joint's anchors, a pin at a revolute joint's pivot.
func (g *toppleGame) drawJoints(d *core.Drawing) {
	d.SetStrokeColor(colorJoint).SetLineWidth(3)
	for _, j := range g.sim.joints {
		switch j := j.(type) {
		case *physics.DistanceJoint:
			a, b := j.A.LocalToWorld(j.AnchorA), j.B.LocalToWorld(j.AnchorB)
			d.BeginPath().MoveTo(float32(a.X), float32(a.Y)).LineTo(float32(b.X), float32(b.Y)).Stroke()
		case *physics.RevoluteJoint:
			p := j.A.LocalToWorld(j.AnchorA)
			d.SetFillColor(colorJoint).BeginPath().Ellipse(float32(p.X), float32(p.Y), 6, 6).Fill()
		}
	}
}

// drawBursts paints a ring and shards spreading from each piece that broke, fading as they age.
func (g *toppleGame) drawBursts(d *core.Drawing) {
	for _, b := range g.bursts {
		k := float32(b.age) / float32(burstTime)
		c := colorJoint
		if b.Target {
			c = colorTarget
		} else if b.Material != nil {
			if mc, ok := materialColors[b.Material.Name]; ok {
				c = mc
			}
		}
		d.SetAlpha(1 - k)
		d.SetStrokeColor(c).SetLineWidth(4).BeginPath().Ellipse(b.X, b.Y, 10+50*k, 10+50*k).Stroke()
		d.SetFillColor(c)
		for i := range 6 {
			s, co := math.Sincos(float64(i) * math.Pi / 3)
			r := 8 + 60*k
			d.FillRect(b.X+r*float32(co)-4, b.Y+r*float32(s)-4, 8, 8)
		}
		d.SetAlpha(1)
	}
}
