package main

import (
	"encoding/binary"
	"errors"
	"fmt"
	"math"

	"github.com/nsgo-dev/nsgo-game/pkg/fighting"
	"github.com/nsgo-dev/nsgo-game/pkg/framedata"
	"github.com/nsgo-dev/nsgo-game/pkg/online/netplay"
)

// Phase is where a match is: a round's intro, the fight, the pause after a round ends, or the end of the match.
type Phase int32

const (
	PhaseIntro Phase = iota
	PhaseFight
	PhaseRoundOver
	PhaseMatchOver
)

// noWinner is RoundWinner and Winner while no one has won; draw is either when both have.
const (
	noWinner int32 = -1
	draw     int32 = 2
)

// FighterState is one fighter's part of the match state, in subpixels. Its fields are plain integers so every peer computes them identically.
type FighterState struct {
	X, Y, VX, VY int32
	Health, Wins int32
	Airborne     bool
	FacingLeft   bool
}

// Match is the whole deterministic state of a duel and implements netplay.SimState: Step advances it one tick from both players' inputs, Save and Load snapshot it for rollback, and Checksum hashes what Save writes. It holds no maps, pointers into its own state or clock reads, so two Matches fed the same inputs stay identical on every CPU and in the browser.
type Match struct {
	Tick        int32
	Phase       Phase
	PhaseTicks  int32
	Round       int32
	Timer       int32
	Hitstop     int32
	RoundWinner int32
	Winner      int32
	// OverTick is the tick the match ended on, once Phase is PhaseMatchOver.
	OverTick int32
	P        [2]FighterState

	r     *rules
	kits  [2]*fighterKit
	world framedata.World
	f     [2]*framedata.Fighter
	rec   [2]*fighting.Recognizer

	// Spark is where the last hit landed and SparkTick the tick it landed on, for drawing; neither is part of the state.
	Spark     [2]float32
	SparkTick int32

	ws     framedata.WorldState
	buf    []byte
	recBuf []byte
}

// NewMatch returns a match between the roster's two fighters, player 1 on the left.
func NewMatch(r *rules) *Match {
	m := &Match{r: r, SparkTick: -1}
	for i := range 2 {
		m.kits[i] = r.kits[i]
		m.f[i] = &framedata.Fighter{Moves: r.kits[i].frames, Neutral: moveIdle}
		rec, err := fighting.NewRecognizer(r.moves)
		if err != nil {
			panic(fmt.Errorf("versus2d: moves.yaml: %w", err))
		}
		m.rec[i] = rec
	}
	m.world.Fighters = m.f[:]
	m.Winner = noWinner
	m.startRound()
	return m
}

// startRound puts both fighters back at their marks with full health for the next round's intro.
func (m *Match) startRound() {
	mid := (m.r.left + m.r.right) / 2
	m.Round++
	m.Phase, m.PhaseTicks, m.Hitstop, m.RoundWinner = PhaseIntro, 0, 0, noWinner
	m.Timer = int32(m.r.cfg.RoundSeconds * m.r.cfg.TickRate)
	for i := range 2 {
		side := int32(2*i - 1)
		m.P[i] = FighterState{X: mid + side*m.r.startGap/2, Y: m.r.floor, Health: m.kits[i].health, Wins: m.P[i].Wins, FacingLeft: i == 1}
	}
	m.ws.Fighters = m.ws.Fighters[:0]
	for i := range 2 {
		m.ws.Fighters = append(m.ws.Fighters, framedata.FighterState{X: float32(m.P[i].X) / sub, Y: float32(m.P[i].Y) / sub, FacingLeft: m.P[i].FacingLeft, Move: moveIdle, Frame: 1, Fresh: true})
	}
	if err := m.world.Restore(&m.ws); err != nil {
		panic(err)
	}
}

// DecodeInput splits an input's bits into a numpad direction and the move set's held buttons.
func DecodeInput(bits uint64) (fighting.Direction, uint32) {
	d := fighting.Direction(bits & 0xf)
	if !d.Valid() {
		d = fighting.Neutral
	}
	return d, uint32(bits >> 4)
}

// EncodeInput packs a numpad direction and held buttons into an input's bits.
func EncodeInput(d fighting.Direction, held uint32) uint64 {
	if !d.Valid() {
		d = fighting.Neutral
	}
	return uint64(d) | uint64(held)<<4
}

// Step advances the match one tick. inputs are sorted by peer, the first for player 1; a missing one is neutral. Once the match is over its state no longer changes, so both players end on the same checksum however far past the end each simulated.
func (m *Match) Step(inputs []netplay.InputFrame) {
	if m.Phase == PhaseMatchOver {
		return
	}
	m.Tick++
	var res [2]fighting.Result
	var dirs [2]fighting.Direction
	for i := range 2 {
		var bits uint64
		if i < len(inputs) {
			bits = inputs[i].Bits
		}
		d, held := DecodeInput(bits)
		dirs[i] = d
		facing := fighting.FaceRight
		if m.P[i].FacingLeft {
			facing = fighting.FaceLeft
		}
		// The recognizers hear every tick, so a motion entered during hitstop or an intro still counts.
		res[i] = m.rec[i].Feed(d, held, facing)
	}
	m.PhaseTicks++
	switch m.Phase {
	case PhaseIntro:
		if m.PhaseTicks >= int32(m.r.cfg.IntroTicks) {
			m.Phase, m.PhaseTicks = PhaseFight, 0
		}
	case PhaseFight:
		if m.Hitstop > 0 {
			m.Hitstop--
			return
		}
		for i := range 2 {
			m.control(i, dirs[i], res[i])
		}
		m.move()
		m.place()
		m.strike()
		m.Timer--
		if m.P[0].Health <= 0 || m.P[1].Health <= 0 || m.Timer <= 0 {
			m.Phase, m.PhaseTicks = PhaseRoundOver, 0
			switch {
			case m.P[0].Health > m.P[1].Health:
				m.RoundWinner = 0
			case m.P[1].Health > m.P[0].Health:
				m.RoundWinner = 1
			default:
				m.RoundWinner = draw
			}
		}
	case PhaseRoundOver:
		m.move()
		m.place()
		if m.PhaseTicks >= int32(m.r.cfg.OutroTicks) {
			m.endRound()
		}
	}
}

// endRound scores the round and starts the next one, or ends the match once a fighter has won enough rounds.
func (m *Match) endRound() {
	for i := range 2 {
		if m.RoundWinner == int32(i) || m.RoundWinner == draw {
			m.P[i].Wins++
		}
	}
	need := int32(m.r.cfg.RoundsToWin)
	switch {
	case m.P[0].Wins >= need && m.P[1].Wins >= need:
		m.Winner = draw
	case m.P[0].Wins >= need:
		m.Winner = 0
	case m.P[1].Wins >= need:
		m.Winner = 1
	default:
		m.startRound()
		return
	}
	m.Phase, m.PhaseTicks, m.OverTick = PhaseMatchOver, 0, m.Tick
}

// control turns fighter i's input into a move, a jump, a walk or a block.
func (m *Match) control(i int, d fighting.Direction, res fighting.Result) {
	p, o, f, kit := &m.P[i], &m.P[1-i], m.f[i], m.kits[i]
	if !p.Airborne && f.Actionable() && p.X != o.X {
		p.FacingLeft = p.X > o.X
	}
	rel := d
	if p.FacingLeft {
		rel = d.Mirror()
	}
	name := moveName(f)
	f.Blocking = !p.Airborne && rel.X() < 0 && (name == moveIdle || name == moveWalk || f.Stun() > 0)
	if moveName(m.f[1-i]) == moveThrow {
		// Throws beat a block.
		f.Blocking = false
	}
	if f.Stun() > 0 {
		return
	}
	if len(res.Moves) > 0 {
		next := res.Moves[0].Name
		if !(p.Airborne && (next == moveThrow || next == moveSpecial)) && f.Start(next) {
			if !p.Airborne {
				p.VX = 0
			}
			return
		}
	}
	if p.Airborne || !f.Actionable() {
		return
	}
	switch {
	case rel.Y() > 0:
		p.VY, p.VX, p.Airborne = -kit.jump, int32(d.X())*kit.drift, true
		m.stance(i, moveJump)
	case rel.X() > 0:
		p.VX = int32(d.X()) * kit.walk
		m.stance(i, moveWalk)
	case rel.X() < 0:
		p.VX = int32(d.X()) * kit.back
		m.stance(i, moveWalk)
	default:
		p.VX = 0
		m.stance(i, moveIdle)
	}
}

// stance switches fighter i to a looping move unless it already plays it.
func (m *Match) stance(i int, name string) {
	if moveName(m.f[i]) != name {
		_ = m.f[i].Force(name)
	}
}

func moveName(f *framedata.Fighter) string {
	if mv := f.Move(); mv != nil {
		return mv.Name
	}
	return ""
}

// move applies the specials' motion, velocity, gravity, landing, the stage's walls and the push between the fighters.
func (m *Match) move() {
	for i := range 2 {
		p, f, kit := &m.P[i], m.f[i], m.kits[i]
		if moveName(f) == moveSpecial && f.Stun() == 0 {
			sp := kit.spec.Special
			if fr := f.Frame(); fr >= sp.Start && fr <= sp.End {
				dir := int32(1)
				if p.FacingLeft {
					dir = -1
				}
				p.VX = dir * kit.specialDX
				if fr == sp.Start && kit.specialDY != 0 {
					p.VY, p.Airborne = kit.specialDY, true
				}
			}
		}
		p.X += p.VX
		if p.Airborne {
			p.VY += m.r.gravity
			p.Y += p.VY
			if p.Y >= m.r.floor {
				p.Y, p.VY, p.VX, p.Airborne = m.r.floor, 0, 0, false
				if name := moveName(f); f.Stun() == 0 && (name == moveJump || f.Actionable()) {
					m.stance(i, moveIdle)
				}
			}
		} else if !f.Actionable() || m.Phase != PhaseFight {
			// Knockback slides to a stop.
			switch {
			case p.VX > m.r.friction:
				p.VX -= m.r.friction
			case p.VX < -m.r.friction:
				p.VX += m.r.friction
			default:
				p.VX = 0
			}
		}
		p.X = min(max(p.X, m.r.left), m.r.right)
	}
	a, b := &m.P[0], &m.P[1]
	gap := b.X - a.X
	if abs32(gap) >= m.r.push || abs32(a.Y-b.Y) >= 48*sub {
		return
	}
	dir := int32(1)
	if gap < 0 || gap == 0 && a.FacingLeft {
		dir = -1
	}
	over := m.r.push - abs32(gap)
	a.X -= dir * (over / 2)
	b.X += dir * (over - over/2)
	a.X = min(max(a.X, m.r.left), m.r.right)
	b.X = min(max(b.X, m.r.left), m.r.right)
	if abs32(b.X-a.X) < m.r.push {
		// One of them is against a wall, so the other gives way.
		if a.X == m.r.left || a.X == m.r.right {
			b.X = min(max(a.X+dir*m.r.push, m.r.left), m.r.right)
		} else {
			a.X = min(max(b.X-dir*m.r.push, m.r.left), m.r.right)
		}
	}
}

// place moves the frame data's fighters to where move left them, so their boxes follow the fighters in every phase, the knockout that ends a round included.
func (m *Match) place() {
	for i, f := range m.f {
		// Division by a power of two and conversion of an integer below 2^24 are exact, so the boxes land on the same floats everywhere.
		f.X, f.Y, f.FacingLeft = float32(m.P[i].X)/sub, float32(m.P[i].Y)/sub, m.P[i].FacingLeft
	}
}

// strike steps the hit detection on the fighters move placed and applies the hits: damage, a block's chip damage, knockback and hitstop.
func (m *Match) strike() {
	for _, h := range m.world.Step() {
		v := 0
		if h.Victim == m.f[1] {
			v = 1
		}
		p := &m.P[v]
		damage := int32(h.Damage)
		if h.Blocked {
			damage /= int32(m.r.cfg.ChipDivisor)
		}
		p.Health = max(p.Health-damage, 0)
		p.VX = int32(h.KnockbackX * sub)
		if h.Blocked {
			p.VX /= 2
		} else if h.KnockbackY != 0 || p.Airborne {
			p.VY = min(int32(h.KnockbackY*sub), -3*sub)
			p.Airborne = true
		}
		m.Hitstop = int32(m.r.cfg.Hitstop)
		m.Spark, m.SparkTick = [2]float32{h.X, h.Y}, m.Tick
	}
}

func abs32(v int32) int32 {
	if v < 0 {
		return -v
	}
	return v
}

// Over reports whether the match has ended.
func (m *Match) Over() bool { return m.Phase == PhaseMatchOver }

// MoveName returns the move fighter i plays.
func (m *Match) MoveName(i int) string { return moveName(m.f[i]) }

// Fighter returns fighter i's frame data state, for drawing its boxes.
func (m *Match) Fighter(i int) *framedata.Fighter { return m.f[i] }

// stateVersion is the first byte of Save's output.
const stateVersion = 1

// Save writes the complete state into one byte slice: the match's integers, the frame data world and both recognizers. The slice is reused by the next Save; RollbackSession copies it.
func (m *Match) Save() []byte {
	b := append(m.buf[:0], stateVersion)
	for _, v := range []int32{m.Tick, int32(m.Phase), m.PhaseTicks, m.Round, m.Timer, m.Hitstop, m.RoundWinner, m.Winner, m.OverTick} {
		b = binary.AppendVarint(b, int64(v))
	}
	for _, p := range m.P {
		for _, v := range []int32{p.X, p.Y, p.VX, p.VY, p.Health, p.Wins} {
			b = binary.AppendVarint(b, int64(v))
		}
		b = append(b, flags(p.Airborne, p.FacingLeft))
	}
	m.world.Save(&m.ws)
	for i, s := range m.ws.Fighters {
		b = binary.BigEndian.AppendUint32(b, math.Float32bits(s.X))
		b = binary.BigEndian.AppendUint32(b, math.Float32bits(s.Y))
		b = append(b, flags(s.FacingLeft, s.Blocking, s.Fresh, s.Hit, s.Blocked))
		b = binary.AppendUvarint(b, uint64(moveIndex(m.kits[i].frames, s.Move)))
		b = binary.AppendUvarint(b, uint64(s.Frame))
		b = binary.AppendUvarint(b, uint64(s.Stun))
		b = binary.AppendUvarint(b, uint64(len(s.Landed)))
		for _, l := range s.Landed {
			b = binary.AppendUvarint(b, uint64(l.Victim))
			b = binary.AppendUvarint(b, l.Groups)
		}
	}
	for _, r := range m.rec {
		m.recBuf = r.AppendState(m.recBuf[:0])
		b = binary.AppendUvarint(b, uint64(len(m.recBuf)))
		b = append(b, m.recBuf...)
	}
	m.buf = b
	return b
}

func flags(bits ...bool) byte {
	var f byte
	for i, set := range bits {
		if set {
			f |= 1 << i
		}
	}
	return f
}

// moveIndex returns name's position in doc plus one, or zero for no move.
func moveIndex(doc *framedata.Doc, name string) int {
	for i := range doc.Moves {
		if doc.Moves[i].Name == name {
			return i + 1
		}
	}
	return 0
}

var errBadState = errors.New("versus2d: malformed match state")

// stateReader reads Save's encoding, remembering the first error.
type stateReader struct {
	b   []byte
	err error
}

func (r *stateReader) varint() int32 {
	v, n := binary.Varint(r.b)
	if n <= 0 || v < math.MinInt32 || v > math.MaxInt32 {
		r.err, r.b = errBadState, nil
		return 0
	}
	r.b = r.b[n:]
	return int32(v)
}

func (r *stateReader) uvarint() uint64 {
	v, n := binary.Uvarint(r.b)
	if n <= 0 {
		r.err, r.b = errBadState, nil
		return 0
	}
	r.b = r.b[n:]
	return v
}

func (r *stateReader) bytes(n int) []byte {
	if n < 0 || n > len(r.b) {
		r.err, r.b = errBadState, nil
		return make([]byte, max(n, 0))
	}
	out := r.b[:n]
	r.b = r.b[n:]
	return out
}

// Load restores a state Save wrote. A malformed state returns an error and may leave the match partly restored, so a caller drops the match rather than stepping it.
func (m *Match) Load(snapshot []byte) error {
	if len(snapshot) == 0 || snapshot[0] != stateVersion {
		return errBadState
	}
	r := &stateReader{b: snapshot[1:]}
	var head [9]int32
	for i := range head {
		head[i] = r.varint()
	}
	var ps [2]FighterState
	for i := range ps {
		p := &ps[i]
		p.X, p.Y, p.VX, p.VY, p.Health, p.Wins = r.varint(), r.varint(), r.varint(), r.varint(), r.varint(), r.varint()
		f := r.bytes(1)[0]
		p.Airborne, p.FacingLeft = f&1 != 0, f&2 != 0
	}
	ws := framedata.WorldState{Fighters: make([]framedata.FighterState, 2)}
	for i := range ws.Fighters {
		s := &ws.Fighters[i]
		raw := r.bytes(9)
		s.X, s.Y = math.Float32frombits(binary.BigEndian.Uint32(raw)), math.Float32frombits(binary.BigEndian.Uint32(raw[4:]))
		f := raw[8]
		s.FacingLeft, s.Blocking, s.Fresh, s.Hit, s.Blocked = f&1 != 0, f&2 != 0, f&4 != 0, f&8 != 0, f&16 != 0
		if mv := int(r.uvarint()); mv > 0 && mv <= len(m.kits[i].frames.Moves) {
			s.Move = m.kits[i].frames.Moves[mv-1].Name
		} else if mv != 0 {
			return errBadState
		}
		s.Frame, s.Stun = int(r.uvarint()), int(r.uvarint())
		n := r.uvarint()
		if n > 2 {
			return errBadState
		}
		for range n {
			s.Landed = append(s.Landed, framedata.Landed{Victim: int(r.uvarint()), Groups: r.uvarint()})
		}
	}
	var recs [2][]byte
	for i := range recs {
		recs[i] = r.bytes(int(min(r.uvarint(), uint64(len(snapshot)))))
	}
	if r.err != nil || len(r.b) != 0 {
		return errBadState
	}
	if err := m.world.Restore(&ws); err != nil {
		return err
	}
	for i := range recs {
		if err := m.rec[i].LoadState(recs[i]); err != nil {
			return err
		}
	}
	m.Tick, m.Phase, m.PhaseTicks, m.Round, m.Timer, m.Hitstop, m.RoundWinner, m.Winner, m.OverTick = head[0], Phase(head[1]), head[2], head[3], head[4], head[5], head[6], head[7], head[8]
	m.P = ps
	return nil
}

// Checksum hashes the state Save writes.
func (m *Match) Checksum() uint64 { return netplay.ChecksumBytes(m.Save()) }
