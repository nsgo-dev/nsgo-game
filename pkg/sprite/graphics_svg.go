package sprite

import (
	"fmt"
	"math"
	"strconv"
)

const (
	// maxSVGPathBytes bounds the length of an SVG d-path string accepted by SVGPath.
	maxSVGPathBytes = 1 << 20
	// maxSVGPathCommands bounds the number of path commands parsed from a single SVG d-path.
	maxSVGPathCommands = 32768
)

// ValidateSVGPath parses d according to the SVG 1.1 / SVG 2 path data grammar
// (supporting M/m, L/l, H/h, V/v, C/c, S/s, Q/q, T/t, A/a, Z/z) and returns an
// error if d has invalid syntax, unknown commands, non-finite numbers, invalid
// arc flags, or exceeds safety limits. An empty or whitespace-only d is valid.
func ValidateSVGPath(d string) error {
	_, err := parseSVGPathData(d, false)
	return err
}

// SVGPath parses an SVG 1.1 / SVG 2 path data string d and appends its subpaths
// to c's current pending path.
//
// Supported commands (absolute uppercase and relative lowercase):
// M/m, L/l, H/h, V/v, C/c, S/s, Q/q, T/t, A/a, and Z/z, including implicit
// repeated commands, compact sign/decimal/scientific numbers, compact arc flags
// (e.g. "a5 5 0 0110 0"), smooth reflection control points, and endpoint-to-center
// elliptical arc conversion.
//
// Parsing is atomic: if d contains a syntax error, c is left unchanged and an
// error is returned.
func (c *GraphicsContext) SVGPath(d string) error {
	if c == nil {
		return fmt.Errorf("sprite: SVGPath called on nil GraphicsContext")
	}
	subs, err := parseSVGPathData(d, c.nextIsHole)
	if err != nil {
		return err
	}
	if len(subs) == 0 {
		return nil
	}
	need := 0
	for i := range subs {
		need += len(subs[i].ops)
	}
	effectivePending := 0
	if !c.pathCommitted {
		effectivePending = c.pendingOpCount()
	}
	if len(c.ops)+effectivePending+need > maxGraphicsOps {
		return fmt.Errorf("sprite: SVGPath exceeds maximum %d path operations", maxGraphicsOps)
	}
	c.beginShapeEdit()
	for i := range subs {
		subs[i].isHole = c.nextIsHole
		c.pending = append(c.pending, subs[i])
	}
	return nil
}

type svgPathLexer struct {
	s   string
	pos int
}

func isSVGWSP(b byte) bool {
	return b == ' ' || b == '\t' || b == '\n' || b == '\r' || b == '\f'
}

func (l *svgPathLexer) skipWS() {
	for l.pos < len(l.s) && isSVGWSP(l.s[l.pos]) {
		l.pos++
	}
}

// skipCommaWSP skips optional whitespace and at most one comma separator.
// Returns an error if two consecutive commas appear.
func (l *svgPathLexer) skipCommaWSP() error {
	l.skipWS()
	if l.pos < len(l.s) && l.s[l.pos] == ',' {
		l.pos++
		l.skipWS()
		if l.pos < len(l.s) && l.s[l.pos] == ',' {
			return fmt.Errorf("sprite: svg path: unexpected duplicate comma at byte %d", l.pos)
		}
	}
	return nil
}

func (l *svgPathLexer) eof() bool {
	l.skipWS()
	return l.pos >= len(l.s)
}

func isSVGCommand(b byte) bool {
	switch b {
	case 'M', 'm', 'L', 'l', 'H', 'h', 'V', 'v',
		'C', 'c', 'S', 's', 'Q', 'q', 'T', 't',
		'A', 'a', 'Z', 'z':
		return true
	default:
		return false
	}
}

func (l *svgPathLexer) peekCommand() (byte, bool) {
	l.skipWS()
	if l.pos >= len(l.s) {
		return 0, false
	}
	b := l.s[l.pos]
	if isSVGCommand(b) {
		return b, true
	}
	return 0, false
}

func (l *svgPathLexer) startsNumber() bool {
	if l.pos >= len(l.s) {
		return false
	}
	b := l.s[l.pos]
	return (b >= '0' && b <= '9') || b == '+' || b == '-' || b == '.'
}

func (l *svgPathLexer) readNumber(allowLeadingComma bool) (float64, error) {
	if allowLeadingComma {
		if err := l.skipCommaWSP(); err != nil {
			return 0, err
		}
	} else {
		l.skipWS()
		if l.pos < len(l.s) && l.s[l.pos] == ',' {
			return 0, fmt.Errorf("sprite: svg path: unexpected comma before first argument at byte %d", l.pos)
		}
	}
	start := l.pos
	if l.pos >= len(l.s) {
		return 0, fmt.Errorf("sprite: svg path: unexpected end of input expecting number at byte %d", l.pos)
	}
	if l.s[l.pos] == '+' || l.s[l.pos] == '-' {
		l.pos++
	}
	intDigits := 0
	for l.pos < len(l.s) && l.s[l.pos] >= '0' && l.s[l.pos] <= '9' {
		l.pos++
		intDigits++
	}
	fracDigits := 0
	if l.pos < len(l.s) && l.s[l.pos] == '.' {
		l.pos++
		for l.pos < len(l.s) && l.s[l.pos] >= '0' && l.s[l.pos] <= '9' {
			l.pos++
			fracDigits++
		}
	}
	if intDigits == 0 && fracDigits == 0 {
		return 0, fmt.Errorf("sprite: svg path: invalid number at byte %d", start)
	}
	if l.pos < len(l.s) && (l.s[l.pos] == 'e' || l.s[l.pos] == 'E') {
		expPos := l.pos
		l.pos++
		if l.pos < len(l.s) && (l.s[l.pos] == '+' || l.s[l.pos] == '-') {
			l.pos++
		}
		expDigits := 0
		for l.pos < len(l.s) && l.s[l.pos] >= '0' && l.s[l.pos] <= '9' {
			l.pos++
			expDigits++
		}
		if expDigits == 0 {
			return 0, fmt.Errorf("sprite: svg path: invalid exponent at byte %d", expPos)
		}
	}
	tok := l.s[start:l.pos]
	v, err := strconv.ParseFloat(tok, 64)
	if err != nil || math.IsNaN(v) || math.IsInf(v, 0) || !finite(float32(v)) {
		return 0, fmt.Errorf("sprite: svg path: invalid or out-of-range number %q at byte %d", tok, start)
	}
	return v, nil
}

// readFlag parses a single SVG elliptical arc flag ('0' or '1'), which may be
// immediately adjacent to the following flag or coordinate without whitespace
// (e.g. "a5 5 0 0110 0").
func (l *svgPathLexer) readFlag() (bool, error) {
	if err := l.skipCommaWSP(); err != nil {
		return false, err
	}
	if l.pos >= len(l.s) {
		return false, fmt.Errorf("sprite: svg path: unexpected end of input expecting arc flag at byte %d", l.pos)
	}
	switch l.s[l.pos] {
	case '0':
		l.pos++
		return false, nil
	case '1':
		l.pos++
		return true, nil
	default:
		return false, fmt.Errorf("sprite: svg path: invalid arc flag %q at byte %d (want '0' or '1')", l.s[l.pos], l.pos)
	}
}

func svgFloat32(v float64) (float32, error) {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return 0, fmt.Errorf("sprite: svg path: non-finite coordinate %v", v)
	}
	f := float32(v)
	if !finite(f) {
		return 0, fmt.Errorf("sprite: svg path: coordinate %v overflows float32", v)
	}
	return f, nil
}

func parseSVGPathData(d string, isHole bool) ([]graphicsSubpath, error) {
	if len(d) > maxSVGPathBytes {
		return nil, fmt.Errorf("sprite: svg path exceeds maximum length of %d bytes", maxSVGPathBytes)
	}
	lex := svgPathLexer{s: d}
	if lex.eof() {
		return nil, nil
	}

	var subs []graphicsSubpath
	var curSub *graphicsSubpath
	var curX, curY float64
	var subX, subY float64
	var lastCtrlX, lastCtrlY float64
	var prevCmd byte
	var activeCmd byte
	firstCmd := true
	cmdCount := 0
	totalOps := 0

	ensureOpBudget := func(n int) error {
		totalOps += n
		if totalOps > maxGraphicsOps {
			return fmt.Errorf("sprite: svg path exceeds maximum %d path operations", maxGraphicsOps)
		}
		return nil
	}

	startSub := func(x, y float64) error {
		fx, err := svgFloat32(x)
		if err != nil {
			return err
		}
		fy, err := svgFloat32(y)
		if err != nil {
			return err
		}
		if err := ensureOpBudget(1); err != nil {
			return err
		}
		subs = append(subs, graphicsSubpath{
			ops:    []graphicsPathOp{{kind: gOpMoveTo, x: fx, y: fy}},
			isHole: isHole,
			hasPen: true,
			penX:   fx,
			penY:   fy,
			subX:   fx,
			subY:   fy,
		})
		curSub = &subs[len(subs)-1]
		curX, curY = x, y
		subX, subY = x, y
		return nil
	}

	appendLine := func(x, y float64) error {
		fx, err := svgFloat32(x)
		if err != nil {
			return err
		}
		fy, err := svgFloat32(y)
		if err != nil {
			return err
		}
		if err := ensureOpBudget(1); err != nil {
			return err
		}
		curSub.ops = append(curSub.ops, graphicsPathOp{kind: gOpLineTo, x: fx, y: fy})
		curSub.penX, curSub.penY = fx, fy
		curX, curY = x, y
		return nil
	}

	for !lex.eof() {
		var allowComma bool
		if cmd, ok := lex.peekCommand(); ok {
			lex.pos++
			if firstCmd && cmd != 'M' && cmd != 'm' {
				return nil, fmt.Errorf("sprite: svg path: must start with M or m, got %q at byte %d", cmd, lex.pos-1)
			}
			activeCmd = cmd
			allowComma = false
		} else {
			// Check for comma before implicit repeated arguments.
			savedPos := lex.pos
			if err := lex.skipCommaWSP(); err != nil {
				return nil, err
			}
			if !lex.startsNumber() {
				if lex.pos < len(lex.s) {
					return nil, fmt.Errorf("sprite: svg path: unexpected character %q at byte %d", lex.s[lex.pos], lex.pos)
				}
				return nil, fmt.Errorf("sprite: svg path: trailing comma at byte %d", savedPos)
			}
			if firstCmd {
				return nil, fmt.Errorf("sprite: svg path: must start with M or m at byte %d", savedPos)
			}
			if activeCmd == 'Z' || activeCmd == 'z' {
				return nil, fmt.Errorf("sprite: svg path: unexpected argument after %c at byte %d", activeCmd, lex.pos)
			}
			allowComma = false // comma already consumed above if present
		}

		cmdCount++
		if cmdCount > maxSVGPathCommands {
			return nil, fmt.Errorf("sprite: svg path exceeds maximum %d commands", maxSVGPathCommands)
		}

		// Per SVG 2, a drawing command immediately following Z/z starts a new subpath at (subX, subY).
		if (prevCmd == 'Z' || prevCmd == 'z') && activeCmd != 'M' && activeCmd != 'm' && activeCmd != 'Z' && activeCmd != 'z' {
			if err := startSub(curX, curY); err != nil {
				return nil, err
			}
		}

		switch activeCmd {
		case 'M', 'm':
			x, err := lex.readNumber(allowComma)
			if err != nil {
				return nil, err
			}
			y, err := lex.readNumber(true)
			if err != nil {
				return nil, err
			}
			// Per SVG 2, an initial 'm' treats its first pair as absolute from (0, 0).
			if activeCmd == 'm' && !firstCmd {
				x += curX
				y += curY
			}
			if err := startSub(x, y); err != nil {
				return nil, err
			}
			prevCmd = activeCmd
			firstCmd = false
			// Subsequent coordinate pairs after M/m are implicit L/l.
			if activeCmd == 'M' {
				activeCmd = 'L'
			} else {
				activeCmd = 'l'
			}

		case 'L', 'l':
			x, err := lex.readNumber(allowComma)
			if err != nil {
				return nil, err
			}
			y, err := lex.readNumber(true)
			if err != nil {
				return nil, err
			}
			if activeCmd == 'l' {
				x += curX
				y += curY
			}
			if err := appendLine(x, y); err != nil {
				return nil, err
			}
			prevCmd = activeCmd

		case 'H', 'h':
			x, err := lex.readNumber(allowComma)
			if err != nil {
				return nil, err
			}
			if activeCmd == 'h' {
				x += curX
			}
			if err := appendLine(x, curY); err != nil {
				return nil, err
			}
			prevCmd = activeCmd

		case 'V', 'v':
			y, err := lex.readNumber(allowComma)
			if err != nil {
				return nil, err
			}
			if activeCmd == 'v' {
				y += curY
			}
			if err := appendLine(curX, y); err != nil {
				return nil, err
			}
			prevCmd = activeCmd

		case 'C', 'c':
			x1, err := lex.readNumber(allowComma)
			if err != nil {
				return nil, err
			}
			y1, err := lex.readNumber(true)
			if err != nil {
				return nil, err
			}
			x2, err := lex.readNumber(true)
			if err != nil {
				return nil, err
			}
			y2, err := lex.readNumber(true)
			if err != nil {
				return nil, err
			}
			x, err := lex.readNumber(true)
			if err != nil {
				return nil, err
			}
			y, err := lex.readNumber(true)
			if err != nil {
				return nil, err
			}
			if activeCmd == 'c' {
				x1 += curX
				y1 += curY
				x2 += curX
				y2 += curY
				x += curX
				y += curY
			}
			fx1, err := svgFloat32(x1)
			if err != nil {
				return nil, err
			}
			fy1, err := svgFloat32(y1)
			if err != nil {
				return nil, err
			}
			fx2, err := svgFloat32(x2)
			if err != nil {
				return nil, err
			}
			fy2, err := svgFloat32(y2)
			if err != nil {
				return nil, err
			}
			fx, err := svgFloat32(x)
			if err != nil {
				return nil, err
			}
			fy, err := svgFloat32(y)
			if err != nil {
				return nil, err
			}
			if err := ensureOpBudget(1); err != nil {
				return nil, err
			}
			curSub.ops = append(curSub.ops, graphicsPathOp{
				kind: gOpCubicTo,
				x1:   fx1, y1: fy1,
				x2: fx2, y2: fy2,
				x: fx, y: fy,
			})
			curSub.penX, curSub.penY = fx, fy
			lastCtrlX, lastCtrlY = x2, y2
			curX, curY = x, y
			prevCmd = activeCmd

		case 'S', 's':
			x2, err := lex.readNumber(allowComma)
			if err != nil {
				return nil, err
			}
			y2, err := lex.readNumber(true)
			if err != nil {
				return nil, err
			}
			x, err := lex.readNumber(true)
			if err != nil {
				return nil, err
			}
			y, err := lex.readNumber(true)
			if err != nil {
				return nil, err
			}
			if activeCmd == 's' {
				x2 += curX
				y2 += curY
				x += curX
				y += curY
			}
			x1, y1 := curX, curY
			if prevCmd == 'C' || prevCmd == 'c' || prevCmd == 'S' || prevCmd == 's' {
				x1 = 2*curX - lastCtrlX
				y1 = 2*curY - lastCtrlY
			}
			fx1, err := svgFloat32(x1)
			if err != nil {
				return nil, err
			}
			fy1, err := svgFloat32(y1)
			if err != nil {
				return nil, err
			}
			fx2, err := svgFloat32(x2)
			if err != nil {
				return nil, err
			}
			fy2, err := svgFloat32(y2)
			if err != nil {
				return nil, err
			}
			fx, err := svgFloat32(x)
			if err != nil {
				return nil, err
			}
			fy, err := svgFloat32(y)
			if err != nil {
				return nil, err
			}
			if err := ensureOpBudget(1); err != nil {
				return nil, err
			}
			curSub.ops = append(curSub.ops, graphicsPathOp{
				kind: gOpCubicTo,
				x1:   fx1, y1: fy1,
				x2: fx2, y2: fy2,
				x: fx, y: fy,
			})
			curSub.penX, curSub.penY = fx, fy
			lastCtrlX, lastCtrlY = x2, y2
			curX, curY = x, y
			prevCmd = activeCmd

		case 'Q', 'q':
			cx, err := lex.readNumber(allowComma)
			if err != nil {
				return nil, err
			}
			cy, err := lex.readNumber(true)
			if err != nil {
				return nil, err
			}
			x, err := lex.readNumber(true)
			if err != nil {
				return nil, err
			}
			y, err := lex.readNumber(true)
			if err != nil {
				return nil, err
			}
			if activeCmd == 'q' {
				cx += curX
				cy += curY
				x += curX
				y += curY
			}
			fcx, err := svgFloat32(cx)
			if err != nil {
				return nil, err
			}
			fcy, err := svgFloat32(cy)
			if err != nil {
				return nil, err
			}
			fx, err := svgFloat32(x)
			if err != nil {
				return nil, err
			}
			fy, err := svgFloat32(y)
			if err != nil {
				return nil, err
			}
			if err := ensureOpBudget(1); err != nil {
				return nil, err
			}
			curSub.ops = append(curSub.ops, graphicsPathOp{
				kind: gOpQuadTo,
				x1:   fcx, y1: fcy,
				x: fx, y: fy,
			})
			curSub.penX, curSub.penY = fx, fy
			lastCtrlX, lastCtrlY = cx, cy
			curX, curY = x, y
			prevCmd = activeCmd

		case 'T', 't':
			x, err := lex.readNumber(allowComma)
			if err != nil {
				return nil, err
			}
			y, err := lex.readNumber(true)
			if err != nil {
				return nil, err
			}
			if activeCmd == 't' {
				x += curX
				y += curY
			}
			cx, cy := curX, curY
			if prevCmd == 'Q' || prevCmd == 'q' || prevCmd == 'T' || prevCmd == 't' {
				cx = 2*curX - lastCtrlX
				cy = 2*curY - lastCtrlY
			}
			fcx, err := svgFloat32(cx)
			if err != nil {
				return nil, err
			}
			fcy, err := svgFloat32(cy)
			if err != nil {
				return nil, err
			}
			fx, err := svgFloat32(x)
			if err != nil {
				return nil, err
			}
			fy, err := svgFloat32(y)
			if err != nil {
				return nil, err
			}
			if err := ensureOpBudget(1); err != nil {
				return nil, err
			}
			curSub.ops = append(curSub.ops, graphicsPathOp{
				kind: gOpQuadTo,
				x1:   fcx, y1: fcy,
				x: fx, y: fy,
			})
			curSub.penX, curSub.penY = fx, fy
			lastCtrlX, lastCtrlY = cx, cy
			curX, curY = x, y
			prevCmd = activeCmd

		case 'A', 'a':
			rx, err := lex.readNumber(allowComma)
			if err != nil {
				return nil, err
			}
			ry, err := lex.readNumber(true)
			if err != nil {
				return nil, err
			}
			xRotDeg, err := lex.readNumber(true)
			if err != nil {
				return nil, err
			}
			largeArc, err := lex.readFlag()
			if err != nil {
				return nil, err
			}
			sweep, err := lex.readFlag()
			if err != nil {
				return nil, err
			}
			x, err := lex.readNumber(true)
			if err != nil {
				return nil, err
			}
			y, err := lex.readNumber(true)
			if err != nil {
				return nil, err
			}
			if activeCmd == 'a' {
				x += curX
				y += curY
			}
			fx, err := svgFloat32(x)
			if err != nil {
				return nil, err
			}
			fy, err := svgFloat32(y)
			if err != nil {
				return nil, err
			}
			arcOps, err := svgArcToCubics(curX, curY, rx, ry, xRotDeg, largeArc, sweep, x, y)
			if err != nil {
				return nil, err
			}
			if len(arcOps) > 0 {
				if err := ensureOpBudget(len(arcOps)); err != nil {
					return nil, err
				}
				curSub.ops = append(curSub.ops, arcOps...)
			}
			curSub.penX, curSub.penY = fx, fy
			curX, curY = x, y
			prevCmd = activeCmd

		case 'Z', 'z':
			if curSub != nil {
				if err := ensureOpBudget(1); err != nil {
					return nil, err
				}
				curSub.ops = append(curSub.ops, graphicsPathOp{kind: gOpClose})
				curSub.penX, curSub.penY = curSub.subX, curSub.subY
				curX, curY = subX, subY
			}
			prevCmd = activeCmd
		}
	}

	return subs, nil
}

// svgArcToCubics converts an SVG elliptical arc from (x1, y1) to (x2, y2) into
// exact rotated cubic Bezier segments per SVG 1.1 Implementation Notes F.6.5-F.6.6.
func svgArcToCubics(x1, y1, rx, ry, xRotDeg float64, largeArc, sweep bool, x2, y2 float64) ([]graphicsPathOp, error) {
	// F.6.2: coincident endpoints omit the arc.
	if x1 == x2 && y1 == y2 {
		return nil, nil
	}
	fx2, err := svgFloat32(x2)
	if err != nil {
		return nil, err
	}
	fy2, err := svgFloat32(y2)
	if err != nil {
		return nil, err
	}
	rx = math.Abs(rx)
	ry = math.Abs(ry)
	// F.6.2: zero radius degrades to a straight line segment.
	if rx == 0 || ry == 0 {
		return []graphicsPathOp{{kind: gOpLineTo, x: fx2, y: fy2}}, nil
	}

	phi := xRotDeg * math.Pi / 180.0
	sinPhi, cosPhi := math.Sincos(phi)

	// Step 1 (F.6.5.1): transform midpoint into aligned ellipse frame.
	dx2 := 0.5 * (x1 - x2)
	dy2 := 0.5 * (y1 - y2)
	x1p := cosPhi*dx2 + sinPhi*dy2
	y1p := -sinPhi*dx2 + cosPhi*dy2

	// Step 2 (F.6.6.2-3): scale radii up if too small to reach between endpoints.
	rx2 := rx * rx
	ry2 := ry * ry
	x1p2 := x1p * x1p
	y1p2 := y1p * y1p
	lambda := x1p2/rx2 + y1p2/ry2
	if math.IsNaN(lambda) || math.IsInf(lambda, 0) {
		return nil, fmt.Errorf("sprite: svg path: arc radii overflow")
	}
	if lambda > 1 {
		s := math.Sqrt(lambda)
		rx *= s
		ry *= s
		rx2 = rx * rx
		ry2 = ry * ry
	}

	// Step 3 (F.6.5.2): compute center in aligned frame.
	num := rx2*ry2 - rx2*y1p2 - ry2*x1p2
	den := rx2*y1p2 + ry2*x1p2
	if math.IsNaN(num) || math.IsInf(num, 0) || math.IsNaN(den) || math.IsInf(den, 0) {
		return nil, fmt.Errorf("sprite: svg path: arc geometry overflow")
	}
	if den <= 0 {
		return []graphicsPathOp{{kind: gOpLineTo, x: fx2, y: fy2}}, nil
	}
	radicand := num / den
	if radicand < 0 {
		radicand = 0
	}
	coef := math.Sqrt(radicand)
	if largeArc == sweep {
		coef = -coef
	}
	cxp := coef * (rx * y1p / ry)
	cyp := coef * (-ry * x1p / rx)

	// Step 4 (F.6.5.3): transform center back to original coordinate frame.
	cx := cosPhi*cxp - sinPhi*cyp + 0.5*(x1+x2)
	cy := sinPhi*cxp + cosPhi*cyp + 0.5*(y1+y2)
	if math.IsNaN(cx) || math.IsInf(cx, 0) || math.IsNaN(cy) || math.IsInf(cy, 0) {
		return nil, fmt.Errorf("sprite: svg path: arc center overflow")
	}

	// Step 5 (F.6.5.5-6): compute start angle theta1 and sweep dtheta.
	ux := (x1p - cxp) / rx
	uy := (y1p - cyp) / ry
	vx := (-x1p - cxp) / rx
	vy := (-y1p - cyp) / ry

	theta1 := svgVectorAngle(1, 0, ux, uy)
	dtheta := svgVectorAngle(ux, uy, vx, vy)
	if !sweep && dtheta > 0 {
		dtheta -= 2 * math.Pi
	} else if sweep && dtheta < 0 {
		dtheta += 2 * math.Pi
	}

	// Subdivide into segments of at most 90 degrees and convert each to a cubic Bezier.
	segs := max(1, int(math.Ceil(math.Abs(dtheta)/(math.Pi*0.5))))
	delta := dtheta / float64(segs)
	alpha := (4.0 / 3.0) * math.Tan(delta*0.25)

	mapPt := func(px, py float64) (float32, float32, error) {
		sx, sy := px*rx, py*ry
		mx, err := svgFloat32(cosPhi*sx - sinPhi*sy + cx)
		if err != nil {
			return 0, 0, err
		}
		my, err := svgFloat32(sinPhi*sx + cosPhi*sy + cy)
		if err != nil {
			return 0, 0, err
		}
		return mx, my, nil
	}

	ops := make([]graphicsPathOp, 0, segs)
	for i := 0; i < segs; i++ {
		t1 := theta1 + float64(i)*delta
		t2 := t1 + delta
		sin1, cos1 := math.Sincos(t1)
		sin2, cos2 := math.Sincos(t2)

		// Unit-circle points and tangents.
		e1x, e1y := cos1, sin1
		e2x, e2y := cos2, sin2
		c1ux, c1uy := e1x-alpha*sin1, e1y+alpha*cos1
		c2ux, c2uy := e2x+alpha*sin2, e2y-alpha*cos2

		c1x, c1y, err := mapPt(c1ux, c1uy)
		if err != nil {
			return nil, err
		}
		c2x, c2y, err := mapPt(c2ux, c2uy)
		if err != nil {
			return nil, err
		}
		var ex, ey float32
		if i == segs-1 {
			ex, ey = fx2, fy2
		} else {
			ex, ey, err = mapPt(e2x, e2y)
			if err != nil {
				return nil, err
			}
		}
		ops = append(ops, graphicsPathOp{
			kind: gOpCubicTo,
			x1:   c1x, y1: c1y,
			x2: c2x, y2: c2y,
			x: ex, y: ey,
		})
	}
	return ops, nil
}

func svgVectorAngle(ux, uy, vx, vy float64) float64 {
	lenU := math.Hypot(ux, uy)
	lenV := math.Hypot(vx, vy)
	if lenU == 0 || lenV == 0 {
		return 0
	}
	nux, nuy := ux/lenU, uy/lenU
	nvx, nvy := vx/lenV, vy/lenV
	return math.Atan2(nux*nvy-nuy*nvx, nux*nvx+nuy*nvy)
}
