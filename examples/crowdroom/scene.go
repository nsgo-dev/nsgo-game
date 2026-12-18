package main

import (
	"math"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/ai"
	"github.com/nsgo-dev/nsgo-game/pkg/pathfind"
	"github.com/nsgo-dev/nsgo/core"
)

const (
	VirtualWidth  = 960
	VirtualHeight = 460
	StepRate      = 60

	WorldWidth  = 64.0
	WorldHeight = 26.0
	AgentRadius = 0.5
)

type crowdUnit struct {
	agent *pathfind.NavAgent
	team  int // 0 = cyan (left->right), 1 = amber (right->left)
	home  core.Point
	away  core.Point
}

// Scene owns the two-room tiled navmesh, dynamic pillar obstacle, and 64-agent ai.NavCrowd.
type Scene struct {
	Mesh     *pathfind.TiledNavMesh
	Crowd    *ai.NavCrowd
	Units    []crowdUnit
	Swapped  bool
	Obstacle bool
	obsID    pathfind.NavObstacleID
}

// NewScene builds the two-room doorway navmesh and spawns 64 agents swapping sides.
func NewScene() *Scene {
	s := &Scene{}
	s.Reset()
	return s
}

// Reset rebuilds the tiled navmesh and respawns all 64 agents in their initial rooms.
func (s *Scene) Reset() {
	if s.Crowd != nil {
		s.Crowd.Close()
	}
	s.Mesh = pathfind.BuildTiledNavMesh([][]core.Point{
		{{X: 0, Y: 0}, {X: 30, Y: 0}, {X: 30, Y: 26}, {X: 0, Y: 26}},
		{{X: 30, Y: 10}, {X: 34, Y: 10}, {X: 34, Y: 16}, {X: 30, Y: 16}},
		{{X: 34, Y: 0}, {X: 64, Y: 0}, {X: 64, Y: 26}, {X: 34, Y: 26}},
	}, 16)

	s.Crowd = ai.NewNavCrowd(ai.NavCrowdConfig{
		Group: pathfind.NavAgentGroupConfig{MaxReplansPerStep: 64},
		ORCA: ai.ORCAConfig{
			TimeHorizon:     2.0,
			TimeHorizonObst: 0.75,
			MaxNeighbors:    16,
		},
	})
	s.Units = s.Units[:0]
	s.Swapped = false
	s.Obstacle = false
	s.obsID = 0

	cfg := pathfind.NavAgentConfig{
		MaxSpeed:         4.0,
		MaxAcceleration:  20.0,
		Radius:           AgentRadius,
		StoppingDistance: 0.6,
		ArrivalRadius:    1.5,
	}
	for row := range 8 {
		y := core.Points(3.0 + float32(row)*2.8)
		for col := range 4 {
			lx := core.Points(3.0 + float32(col)*3.0)
			rx := core.Points(61.0 - float32(col)*3.0)

			leftHome := core.Point{X: lx, Y: y}
			rightHome := core.Point{X: rx, Y: y}

			aL := s.Crowd.AddTiled(s.Mesh, leftHome, cfg)
			aL.SetTarget(rightHome)
			s.Units = append(s.Units, crowdUnit{agent: aL, team: 0, home: leftHome, away: rightHome})

			aR := s.Crowd.AddTiled(s.Mesh, rightHome, cfg)
			aR.SetTarget(leftHome)
			s.Units = append(s.Units, crowdUnit{agent: aR, team: 1, home: rightHome, away: leftHome})
		}
	}
}

// SwapTargets reverses every unit's destination between its home and away rooms.
func (s *Scene) SwapTargets() {
	s.Swapped = !s.Swapped
	for i := range s.Units {
		if s.Swapped {
			s.Units[i].agent.SetTarget(s.Units[i].home)
		} else {
			s.Units[i].agent.SetTarget(s.Units[i].away)
		}
	}
}

// ToggleObstacle carves or removes a dynamic obstacle pillar in the left room ahead of the doorway.
func (s *Scene) ToggleObstacle() {
	if s.Obstacle {
		s.Mesh.RemoveObstacle(s.obsID)
		s.obsID = 0
		s.Obstacle = false
		return
	}
	id, ok := s.Mesh.AddObstacle(pathfind.NavBoxObstacle(core.Point{X: 21, Y: 10.5}, core.Point{X: 25, Y: 15.5}))
	if ok {
		s.obsID = id
		s.Obstacle = true
	}
}

// Step advances the navmesh crowd simulation by dt.
func (s *Scene) Step(dt time.Duration) {
	s.Crowd.Step(dt)
}

// ArrivedCount returns how many agents have reached their current destination.
func (s *Scene) ArrivedCount() int {
	n := 0
	for i := range s.Units {
		if s.Units[i].agent.State() == pathfind.NavAgentArrived {
			n++
		}
	}
	return n
}

// MaxOverlap returns the largest pairwise overlap across all agents in world units.
func (s *Scene) MaxOverlap() float64 {
	maxOv := 0.0
	for i := range s.Units {
		pi := s.Units[i].agent.Pos()
		for j := i + 1; j < len(s.Units); j++ {
			pj := s.Units[j].agent.Pos()
			d := math.Hypot(float64(pi.X-pj.X), float64(pi.Y-pj.Y))
			if ov := 2*AgentRadius - d; ov > maxOv {
				maxOv = ov
			}
		}
	}
	return maxOv
}

// Draw renders the two rooms, doorway, optional dynamic obstacle, and all 64 crowd agents.
func (s *Scene) Draw(d *core.Drawing, size core.Size) {
	padX := float32(36)
	padY := float32(60)
	availW := max(float32(size.Width)-padX*2, 100)
	availH := max(float32(size.Height)-padY*2, 100)
	scale := min(availW/WorldWidth, availH/WorldHeight)
	offX := (float32(size.Width) - WorldWidth*scale) * 0.5
	offY := (float32(size.Height)-WorldHeight*scale)*0.5 + 16

	sx := func(x float32) float32 { return offX + x*scale }
	sy := func(y float32) float32 { return offY + y*scale }

	// Walkable room floors and doorway.
	floor := core.RGB(0x111C2E)
	door := core.RGB(0x182942)
	d.SetFillColor(floor).
		FillRect(sx(0), sy(0), 30*scale, 26*scale).
		FillRect(sx(34), sy(0), 30*scale, 26*scale)
	d.SetFillColor(door).
		FillRect(sx(30), sy(10), 4*scale, 6*scale)

	// Wall outlines.
	wall := core.RGB(0x475569)
	d.SetStrokeColor(wall).SetLineWidth(2).
		StrokeRect(sx(0), sy(0), 30*scale, 26*scale).
		StrokeRect(sx(34), sy(0), 30*scale, 26*scale)
	d.SetFillColor(door).
		FillRect(sx(29.8), sy(10), 4.4*scale, 6*scale)
	d.SetStrokeColor(wall).SetLineWidth(2).
		BeginPath().
		MoveTo(sx(30), sy(10)).LineTo(sx(34), sy(10)).
		MoveTo(sx(30), sy(16)).LineTo(sx(34), sy(16)).
		Stroke()

	// Dynamic obstacle pillar if enabled.
	if s.Obstacle {
		d.SetFillColor(core.RGB(0x7F1D1D)).FillRect(sx(21), sy(10.5), 4*scale, 5*scale)
		d.SetStrokeColor(core.RGB(0xF87171)).SetLineWidth(2).StrokeRect(sx(21), sy(10.5), 4*scale, 5*scale)
	}

	// Agents and velocity headings.
	rPx := float32(AgentRadius) * scale
	for i := range s.Units {
		u := s.Units[i]
		p := u.agent.Pos()
		cx, cy := sx(float32(p.X)), sy(float32(p.Y))
		col := core.RGB(0x38BDF8)
		if u.team == 1 {
			col = core.RGB(0xF59E0B)
		}
		if u.agent.State() == pathfind.NavAgentArrived {
			col = core.RGB(0x34D399)
		}
		d.SetFillColor(col).BeginPath().Arc(cx, cy, rPx, 0, 2*math.Pi, false).Fill()
		v := u.agent.Vel()
		if v.X != 0 || v.Y != 0 {
			tx := sx(float32(p.X) + float32(v.X)*0.22)
			ty := sy(float32(p.Y) + float32(v.Y)*0.22)
			d.SetStrokeColor(core.RGB(0xF8FAFC)).SetLineWidth(1.5).
				BeginPath().MoveTo(cx, cy).LineTo(tx, ty).Stroke()
		}
	}
}
