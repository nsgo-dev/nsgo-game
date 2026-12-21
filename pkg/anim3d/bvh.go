package anim3d

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math"
	pathpkg "path"
	"strconv"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
)

// ErrBVH is wrapped by every error LoadBVH and LoadBVHFS return for unreadable
// or malformed BVH motion-capture data.
var ErrBVH = errors.New("anim3d: bvh")

// Resource bounds protecting against malformed or adversarial BVH inputs.
const (
	maxBVHBytes         = 64 << 20 // 64 MiB
	maxBVHDepth         = 128
	maxBVHJoints        = 4096
	maxBVHFrames        = 1_000_000
	maxBVHInitKeyframes = 65536
)

const fixBVH = "provide a valid Biovision Hierarchy (.bvh) file with a HIERARCHY block (ROOT, OFFSET, CHANNELS) followed by a MOTION block (Frames, Frame Time, and frame rows)"

// BVHOptions configures BVH motion-capture loading. The zero value keeps the
// file's native units (Scale 1) and default clip name.
type BVHOptions struct {
	// Scale multiplies every joint OFFSET and position channel sample. Zero
	// defaults to 1 (native BVH units); negative or non-finite values are
	// rejected. For example, use 0.01 to convert centimeter-authored captures
	// into meters.
	Scale float32
	// ClipName sets the returned Clip's Name. When empty, LoadBVH leaves
	// Clip.Name empty and LoadBVHFS derives it from the file's base name
	// without its extension.
	ClipName string
}

// LoadBVH parses a Biovision Hierarchy (.bvh) motion-capture stream from r and
// returns its skeleton Rig and keyframed animation Clip.
//
// Each ROOT and JOINT becomes one Rig bone (in depth-first order) whose rest
// transform carries its OFFSET translation, identity rotation, and unit scale.
// End Site blocks are validated and omitted from Rig and Clip so no unnamed
// dummy joints or empty tracks are emitted. When a ROOT has OFFSET.Y == 0 and
// its rest descendants (including End Site tips) extend below Y = 0 — the
// standard CMU, Mixamo, and Blender BVH convention where MOTION carries
// floor-space hip height — its Rig rest height is grounded to Y = -minY so
// Retarget computes the true standing RootScale and keeps feet on Y = 0 while
// MOTION position channels still add to the file's raw OFFSET.
//
// Rotation channels are composed in the exact intrinsic Euler order listed by
// CHANNELS (in degrees) using right-handed math3d quaternions, with shortest-arc
// hemisphere continuity enforced across consecutive keyframes so Slerp
// interpolation never takes the long way around. Position channels add to the
// joint's raw OFFSET (matching Three.js BVHLoader and the BVH specification),
// so roots with zero OFFSET take their channel positions directly and 6-channel
// child joints keep their bone offset. Joints with CHANNELS 0 are omitted from
// Clip.Tracks while keeping their rest offsets during sampling and retargeting.
//
// Errors are *loaderr.Error values wrapping ErrBVH with 1-based line numbers.
func LoadBVH(r io.Reader) (*Rig, *Clip, error) {
	return LoadBVHWithOptions(r, BVHOptions{})
}

// LoadBVHWithOptions is LoadBVH configured by opts.
func LoadBVHWithOptions(r io.Reader, opts BVHOptions) (*Rig, *Clip, error) {
	if r == nil {
		return nil, nil, &loaderr.Error{
			Problem: "anim3d: nil BVH reader",
			Fix:     "pass a non-nil io.Reader containing BVH data",
			Err:     ErrBVH,
		}
	}
	scale, err := validateBVHScale(opts.Scale)
	if err != nil {
		return nil, nil, err
	}
	data, err := io.ReadAll(io.LimitReader(r, maxBVHBytes+1))
	if err != nil {
		return nil, nil, &loaderr.Error{
			Problem: fmt.Sprintf("anim3d: read BVH: %v", err),
			Fix:     "check that the BVH stream can be read completely",
			Err:     fmt.Errorf("%w: %w", ErrBVH, err),
		}
	}
	if len(data) > maxBVHBytes {
		return nil, nil, &loaderr.Error{
			Problem: fmt.Sprintf("anim3d: BVH input exceeds %d byte limit", maxBVHBytes),
			Fix:     "split or trim the BVH capture to stay within the size limit",
			Err:     ErrBVH,
		}
	}
	return parseBVH(data, scale, opts.ClipName)
}

// LoadBVHFS reads and parses a .bvh file at path from fsys. The returned Clip's
// Name defaults to path's base name without its extension. Errors are
// *loaderr.Error values naming path and wrapping ErrBVH.
func LoadBVHFS(fsys fs.FS, path string) (*Rig, *Clip, error) {
	return LoadBVHFSWithOptions(fsys, path, BVHOptions{})
}

// LoadBVHFSWithOptions is LoadBVHFS configured by opts.
func LoadBVHFSWithOptions(fsys fs.FS, path string, opts BVHOptions) (*Rig, *Clip, error) {
	if fsys == nil {
		return nil, nil, &loaderr.Error{
			File:    path,
			Problem: "anim3d: nil fs.FS",
			Fix:     "pass a non-nil fs.FS containing the BVH file",
			Err:     ErrBVH,
		}
	}
	if path == "" {
		return nil, nil, &loaderr.Error{
			Problem: "anim3d: empty BVH path",
			Fix:     "pass a non-empty file path within the filesystem",
			Err:     ErrBVH,
		}
	}
	scale, err := validateBVHScale(opts.Scale)
	if err != nil {
		return nil, nil, loaderr.WithFile(err, path)
	}
	cleanPath := pathpkg.Clean(path)
	f, err := fsys.Open(cleanPath)
	if err != nil {
		return nil, nil, &loaderr.Error{
			File:    path,
			Problem: fmt.Sprintf("anim3d: open BVH: %v", err),
			Fix:     "check that the BVH file exists at this path and can be read",
			Err:     fmt.Errorf("%w: %w", ErrBVH, err),
		}
	}
	defer func() { _ = f.Close() }()

	data, err := io.ReadAll(io.LimitReader(f, maxBVHBytes+1))
	if err != nil {
		return nil, nil, &loaderr.Error{
			File:    path,
			Problem: fmt.Sprintf("anim3d: read BVH: %v", err),
			Fix:     "check that the BVH file can be read completely",
			Err:     fmt.Errorf("%w: %w", ErrBVH, err),
		}
	}
	if len(data) > maxBVHBytes {
		return nil, nil, &loaderr.Error{
			File:    path,
			Problem: fmt.Sprintf("anim3d: BVH file exceeds %d byte limit", maxBVHBytes),
			Fix:     "split or trim the BVH capture to stay within the size limit",
			Err:     ErrBVH,
		}
	}

	clipName := opts.ClipName
	if clipName == "" {
		base := pathpkg.Base(cleanPath)
		if base != "." && base != "/" {
			clipName = strings.TrimSuffix(base, pathpkg.Ext(base))
		}
	}
	rig, clip, err := parseBVH(data, scale, clipName)
	if err != nil {
		return nil, nil, loaderr.WithFile(err, path)
	}
	return rig, clip, nil
}

func validateBVHScale(s float32) (float64, error) {
	if s == 0 {
		return 1, nil
	}
	f := float64(s)
	if math.IsNaN(f) || math.IsInf(f, 0) || f < 0 {
		return 0, &loaderr.Error{
			Field:   "Scale",
			Problem: fmt.Sprintf("anim3d: invalid BVH scale %v", s),
			Fix:     "use 0 (default 1) or a positive finite scale factor",
			Err:     ErrBVH,
		}
	}
	return f, nil
}

type bvhChannel uint8

const (
	bvhChXPos bvhChannel = iota
	bvhChYPos
	bvhChZPos
	bvhChXRot
	bvhChYRot
	bvhChZRot
)

type bvhJoint struct {
	name         string
	parent       int
	offset       math3d.Vec3
	offset64     [3]float64
	restOffset   math3d.Vec3
	restOffset64 [3]float64
	channels     []bvhChannel
	hasPos       bool
	hasYPos      bool
	hasRot       bool
}

type bvhLine struct {
	text []byte
	num  int
}

type bvhScanner struct {
	data    []byte
	pos     int
	lineNum int
	hasPeek bool
	peeked  bvhLine
}

func newBVHScanner(data []byte) *bvhScanner {
	// Strip UTF-8 BOM if present.
	if bytes.HasPrefix(data, []byte{0xEF, 0xBB, 0xBF}) {
		data = data[3:]
	}
	return &bvhScanner{data: data}
}

// next returns the next non-blank, non-comment line trimmed of surrounding
// ASCII spaces and tabs.
func (s *bvhScanner) next() (bvhLine, bool) {
	if s.hasPeek {
		s.hasPeek = false
		return s.peeked, true
	}
	for s.pos < len(s.data) {
		s.lineNum++
		start := s.pos
		for s.pos < len(s.data) && s.data[s.pos] != '\n' && s.data[s.pos] != '\r' {
			s.pos++
		}
		end := s.pos
		if s.pos < len(s.data) {
			if s.data[s.pos] == '\r' {
				s.pos++
				if s.pos < len(s.data) && s.data[s.pos] == '\n' {
					s.pos++
				}
			} else {
				s.pos++
			}
		}
		trimmed := trimASCIISpace(s.data[start:end])
		if len(trimmed) == 0 || trimmed[0] == '#' {
			continue
		}
		return bvhLine{text: trimmed, num: s.lineNum}, true
	}
	return bvhLine{}, false
}

func (s *bvhScanner) peek() (bvhLine, bool) {
	if !s.hasPeek {
		l, ok := s.next()
		if !ok {
			return bvhLine{}, false
		}
		s.peeked = l
		s.hasPeek = true
	}
	return s.peeked, true
}

func (s *bvhScanner) remainingBytes() int {
	rem := len(s.data) - s.pos
	if s.hasPeek {
		rem += len(s.peeked.text) + 1
	}
	if rem < 0 {
		return 0
	}
	return rem
}

func trimASCIISpace(b []byte) []byte {
	i := 0
	for i < len(b) && isASCIISpace(b[i]) {
		i++
	}
	j := len(b)
	for j > i && isASCIISpace(b[j-1]) {
		j--
	}
	return b[i:j]
}

func isASCIISpace(c byte) bool {
	return c == ' ' || c == '\t' || c == '\v' || c == '\f'
}

func bvhErr(line int, field, problem, expected, fix string) error {
	if fix == "" {
		fix = fixBVH
	}
	return &loaderr.Error{
		Line:     line,
		Field:    field,
		Problem:  "anim3d: " + problem,
		Expected: expected,
		Fix:      fix,
		Err:      ErrBVH,
	}
}

type bvhParser struct {
	sc            *bvhScanner
	scale         float64
	joints        []bvhJoint
	totalChannels int
}

func parseBVH(data []byte, scale float64, clipName string) (*Rig, *Clip, error) {
	p := &bvhParser{
		sc:    newBVHScanner(data),
		scale: scale,
	}

	// 1. HIERARCHY section.
	line, ok := p.sc.next()
	if !ok {
		return nil, nil, bvhErr(0, "", "empty BVH input", "HIERARCHY", "")
	}
	if !strings.EqualFold(string(line.text), "HIERARCHY") {
		return nil, nil, bvhErr(line.num, "HIERARCHY", fmt.Sprintf("unexpected token %q at start of BVH", string(line.text)), "HIERARCHY", "")
	}

	for {
		next, ok := p.sc.peek()
		if !ok {
			return nil, nil, bvhErr(line.num, "MOTION", "unexpected end of file before MOTION section", "ROOT or MOTION", "")
		}
		if strings.EqualFold(string(next.text), "MOTION") {
			break
		}
		kw, rest := splitFirstToken(string(next.text))
		if !strings.EqualFold(kw, "ROOT") {
			return nil, nil, bvhErr(next.num, "HIERARCHY", fmt.Sprintf("unexpected token %q in HIERARCHY", kw), "ROOT or MOTION", "")
		}
		_, _ = p.sc.next()
		name, hasBrace, err := parseBVHJointHeader(rest, next.num, "ROOT")
		if err != nil {
			return nil, nil, err
		}
		rootIdx := len(p.joints)
		rootMinY := math.Inf(1)
		if err := p.parseJointBlock(name, -1, 1, hasBrace, next.num, 0, &rootMinY); err != nil {
			return nil, nil, err
		}
		// Ground standard CMU/Mixamo/Blender roots (OFFSET.Y == 0 with legs
		// descending below Y = 0) so Rig's rest pose stands on Y = 0 while
		// MOTION position channels still add to the raw OFFSET.
		root := &p.joints[rootIdx]
		if math.Abs(root.offset64[1]) <= 1e-6 && rootMinY < -1e-6 {
			groundedY := -rootMinY
			if !math.IsInf(groundedY, 0) && !math.IsInf(float64(float32(groundedY)), 0) {
				root.restOffset64[1] = groundedY
				root.restOffset.Y = float32(groundedY)
			}
		}
		line = next
	}

	if len(p.joints) == 0 {
		return nil, nil, bvhErr(line.num, "HIERARCHY", "HIERARCHY defines no ROOT joint", "at least one ROOT joint", "")
	}

	// 2. MOTION section.
	motionLine, ok := p.sc.next()
	if !ok || !strings.EqualFold(string(motionLine.text), "MOTION") {
		return nil, nil, bvhErr(line.num, "MOTION", "missing MOTION section", "MOTION", "")
	}

	frames, framesLine, err := p.parseFramesHeader(motionLine.num)
	if err != nil {
		return nil, nil, err
	}
	frameTime, frameTimeLine, err := p.parseFrameTimeHeader(framesLine, frames)
	if err != nil {
		return nil, nil, err
	}

	// Build Rig from parsed hierarchy.
	bones := make([]BoneDesc, len(p.joints))
	for i := range p.joints {
		j := &p.joints[i]
		bones[i] = BoneDesc{
			Name:   j.name,
			Parent: j.parent,
			Rest: math3d.Transform{
				Pos:   j.restOffset,
				Rot:   math3d.QuatIdentity(),
				Scale: math3d.Vec3One(),
			},
		}
	}
	rig, err := NewRigFromBones(bones)
	if err != nil {
		return nil, nil, &loaderr.Error{
			Problem: err.Error(),
			Fix:     fixBVH,
			Err:     fmt.Errorf("%w: %w", ErrBVH, err),
		}
	}

	// 3. Parse frame samples and build Clip tracks.
	clip, err := p.parseMotionFrames(rig, frames, frameTime, frameTimeLine, clipName)
	if err != nil {
		return nil, nil, err
	}
	return rig, clip, nil
}

func (p *bvhParser) parseJointBlock(name string, parent, depth int, hasBrace bool, headerLine int, parentWorldY float64, rootMinY *float64) error {
	if depth > maxBVHDepth {
		return bvhErr(headerLine, name, fmt.Sprintf("joint nesting depth exceeds %d", maxBVHDepth), "", "reduce skeleton nesting depth")
	}
	if len(p.joints) >= maxBVHJoints {
		return bvhErr(headerLine, name, fmt.Sprintf("joint count exceeds %d", maxBVHJoints), "", "reduce the number of joints in the BVH file")
	}
	if !hasBrace {
		l, ok := p.sc.next()
		if !ok {
			return bvhErr(headerLine, name, fmt.Sprintf("unexpected end of file before '{' for joint %q", name), "{", "")
		}
		if string(l.text) != "{" {
			return bvhErr(l.num, name, fmt.Sprintf("unexpected token %q after joint %q", string(l.text), name), "{", "")
		}
	}

	idx := len(p.joints)
	p.joints = append(p.joints, bvhJoint{name: name, parent: parent})

	var (
		hasOffset   bool
		hasChannels bool
		hasChildren bool
		jointWorldY float64
	)

	for {
		l, ok := p.sc.next()
		if !ok {
			return bvhErr(headerLine, name, fmt.Sprintf("unclosed joint block %q (missing '}')", name), "}", "")
		}
		lineStr := string(l.text)
		if lineStr == "}" {
			if !hasOffset {
				return bvhErr(l.num, name, fmt.Sprintf("joint %q is missing OFFSET", name), "OFFSET x y z", "")
			}
			if !hasChannels {
				return bvhErr(l.num, name, fmt.Sprintf("joint %q is missing CHANNELS", name), "CHANNELS n ...", "")
			}
			return nil
		}

		kw, rest := splitFirstToken(lineStr)
		switch {
		case strings.EqualFold(kw, "OFFSET"):
			if hasOffset {
				return bvhErr(l.num, name, fmt.Sprintf("duplicate OFFSET in joint %q", name), "", "keep only one OFFSET per joint")
			}
			if hasChildren {
				return bvhErr(l.num, name, fmt.Sprintf("OFFSET in joint %q must appear before child joints", name), "", "move OFFSET before child JOINT or End Site blocks")
			}
			off, off64, err := parseBVHOffset(rest, l.num, name, p.scale)
			if err != nil {
				return err
			}
			p.joints[idx].offset = off
			p.joints[idx].offset64 = off64
			p.joints[idx].restOffset = off
			p.joints[idx].restOffset64 = off64
			jointWorldY = parentWorldY + off64[1]
			if jointWorldY < *rootMinY {
				*rootMinY = jointWorldY
			}
			hasOffset = true

		case strings.EqualFold(kw, "CHANNELS"):
			if hasChannels {
				return bvhErr(l.num, name, fmt.Sprintf("duplicate CHANNELS in joint %q", name), "", "keep only one CHANNELS line per joint")
			}
			if hasChildren {
				return bvhErr(l.num, name, fmt.Sprintf("CHANNELS in joint %q must appear before child joints", name), "", "move CHANNELS before child JOINT or End Site blocks")
			}
			chs, hasPos, hasYPos, hasRot, err := parseBVHChannels(rest, l.num, name)
			if err != nil {
				return err
			}
			p.joints[idx].channels = chs
			p.joints[idx].hasPos = hasPos
			p.joints[idx].hasYPos = hasYPos
			p.joints[idx].hasRot = hasRot
			p.totalChannels += len(chs)
			hasChannels = true

		case strings.EqualFold(kw, "JOINT"):
			if !hasOffset {
				return bvhErr(l.num, name, fmt.Sprintf("OFFSET in joint %q must appear before child joints", name), "", "move OFFSET before child JOINT or End Site blocks")
			}
			childName, childHasBrace, err := parseBVHJointHeader(rest, l.num, "JOINT")
			if err != nil {
				return err
			}
			hasChildren = true
			if err := p.parseJointBlock(childName, idx, depth+1, childHasBrace, l.num, jointWorldY, rootMinY); err != nil {
				return err
			}

		case strings.EqualFold(kw, "End"):
			if !hasOffset {
				return bvhErr(l.num, name, fmt.Sprintf("OFFSET in joint %q must appear before child joints", name), "", "move OFFSET before child JOINT or End Site blocks")
			}
			endHasBrace, err := parseBVHEndSiteHeader(rest, l.num, name)
			if err != nil {
				return err
			}
			hasChildren = true
			if err := p.parseEndSiteBlock(name, depth+1, endHasBrace, l.num, jointWorldY, rootMinY); err != nil {
				return err
			}

		default:
			return bvhErr(l.num, name, fmt.Sprintf("unexpected token %q inside joint %q", kw, name), "OFFSET, CHANNELS, JOINT, End Site, or }", "")
		}
	}
}

func (p *bvhParser) parseEndSiteBlock(parentName string, depth int, hasBrace bool, headerLine int, parentWorldY float64, rootMinY *float64) error {
	field := parentName + ".End Site"
	if depth > maxBVHDepth {
		return bvhErr(headerLine, field, fmt.Sprintf("joint nesting depth exceeds %d", maxBVHDepth), "", "reduce skeleton nesting depth")
	}
	if !hasBrace {
		l, ok := p.sc.next()
		if !ok {
			return bvhErr(headerLine, field, "unexpected end of file before '{' for End Site", "{", "")
		}
		if string(l.text) != "{" {
			return bvhErr(l.num, field, fmt.Sprintf("unexpected token %q after End Site", string(l.text)), "{", "")
		}
	}

	hasOffset := false
	for {
		l, ok := p.sc.next()
		if !ok {
			return bvhErr(headerLine, field, "unclosed End Site block (missing '}')", "}", "")
		}
		lineStr := string(l.text)
		if lineStr == "}" {
			if !hasOffset {
				return bvhErr(l.num, field, "End Site is missing OFFSET", "OFFSET x y z", "")
			}
			return nil
		}
		kw, rest := splitFirstToken(lineStr)
		if !strings.EqualFold(kw, "OFFSET") {
			return bvhErr(l.num, field, fmt.Sprintf("unexpected token %q inside End Site", kw), "OFFSET or }", "")
		}
		if hasOffset {
			return bvhErr(l.num, field, "duplicate OFFSET in End Site", "", "keep only one OFFSET per End Site")
		}
		_, off64, err := parseBVHOffset(rest, l.num, field, p.scale)
		if err != nil {
			return err
		}
		if tipY := parentWorldY + off64[1]; tipY < *rootMinY {
			*rootMinY = tipY
		}
		hasOffset = true
	}
}

func parseBVHJointHeader(rest string, line int, keyword string) (name string, hasBrace bool, err error) {
	if idx := strings.IndexByte(rest, '{'); idx >= 0 {
		if strings.TrimSpace(rest[idx+1:]) != "" {
			return "", false, bvhErr(line, keyword, fmt.Sprintf("unexpected trailing tokens after '{' on %s line", keyword), "", "put joint body statements on the following lines")
		}
		rest = rest[:idx]
		hasBrace = true
	}
	name = strings.TrimSpace(rest)
	if name == "" || strings.ContainsAny(name, "{}") {
		return "", false, bvhErr(line, keyword, fmt.Sprintf("missing or invalid joint name after %s", keyword), keyword+" <name>", "")
	}
	return name, hasBrace, nil
}

func parseBVHEndSiteHeader(rest string, line int, parentName string) (hasBrace bool, err error) {
	siteTok, after := splitFirstToken(rest)
	if strings.HasSuffix(siteTok, "{") {
		if after != "" {
			return false, bvhErr(line, parentName, "unexpected trailing tokens after End Site '{'", "", "")
		}
		siteTok = strings.TrimSuffix(siteTok, "{")
		hasBrace = true
	}
	if !strings.EqualFold(siteTok, "Site") {
		return false, bvhErr(line, parentName, fmt.Sprintf("expected \"End Site\", got \"End %s\"", siteTok), "End Site", "")
	}
	after = strings.TrimSpace(after)
	if after == "{" {
		hasBrace = true
	} else if after != "" {
		return false, bvhErr(line, parentName, fmt.Sprintf("unexpected token %q after End Site", after), "{", "")
	}
	return hasBrace, nil
}

func parseBVHOffset(rest string, line int, field string, scale float64) (math3d.Vec3, [3]float64, error) {
	fields := strings.Fields(rest)
	if len(fields) != 3 {
		return math3d.Vec3{}, [3]float64{}, bvhErr(line, field, fmt.Sprintf("OFFSET has %d values, expected 3", len(fields)), "OFFSET x y z", "")
	}
	var vals [3]float64
	for i, tok := range fields {
		v, err := parseFiniteFloat64(tok)
		if err != nil {
			return math3d.Vec3{}, [3]float64{}, bvhErr(line, field, fmt.Sprintf("invalid OFFSET component %q", tok), "finite number", "")
		}
		scaled := v * scale
		if math.IsNaN(scaled) || math.IsInf(scaled, 0) || math.IsInf(float64(float32(scaled)), 0) {
			return math3d.Vec3{}, [3]float64{}, bvhErr(line, field, fmt.Sprintf("OFFSET component %q overflows float32 after scaling", tok), "finite float32", "")
		}
		vals[i] = scaled
	}
	return math3d.Vec3{X: float32(vals[0]), Y: float32(vals[1]), Z: float32(vals[2])}, vals, nil
}

func parseBVHChannels(rest string, line int, field string) (channels []bvhChannel, hasPos, hasYPos, hasRot bool, err error) {
	fields := strings.Fields(rest)
	if len(fields) == 0 {
		return nil, false, false, false, bvhErr(line, field, "CHANNELS is missing channel count", "CHANNELS <count> <channels...>", "")
	}
	count, err := strconv.Atoi(fields[0])
	if err != nil || count < 0 || count > 6 {
		return nil, false, false, false, bvhErr(line, field, fmt.Sprintf("invalid CHANNELS count %q", fields[0]), "integer in 0..6", "")
	}
	if len(fields)-1 != count {
		return nil, false, false, false, bvhErr(line, field, fmt.Sprintf("CHANNELS declares %d channels but lists %d", count, len(fields)-1), fmt.Sprintf("%d channel names", count), "")
	}
	if count == 0 {
		return nil, false, false, false, nil
	}
	channels = make([]bvhChannel, count)
	var seen uint8
	for i, name := range fields[1:] {
		var ch bvhChannel
		switch name {
		case "Xposition":
			ch, hasPos = bvhChXPos, true
		case "Yposition":
			ch, hasPos, hasYPos = bvhChYPos, true, true
		case "Zposition":
			ch, hasPos = bvhChZPos, true
		case "Xrotation":
			ch, hasRot = bvhChXRot, true
		case "Yrotation":
			ch, hasRot = bvhChYRot, true
		case "Zrotation":
			ch, hasRot = bvhChZRot, true
		default:
			return nil, false, false, false, bvhErr(line, field, fmt.Sprintf("unknown BVH channel %q", name), "Xposition, Yposition, Zposition, Xrotation, Yrotation, or Zrotation", "")
		}
		bit := uint8(1 << ch)
		if seen&bit != 0 {
			return nil, false, false, false, bvhErr(line, field, fmt.Sprintf("duplicate BVH channel %q", name), "unique channel names per joint", "")
		}
		seen |= bit
		channels[i] = ch
	}
	return channels, hasPos, hasYPos, hasRot, nil
}

func (p *bvhParser) parseFramesHeader(afterLine int) (int, int, error) {
	l, ok := p.sc.next()
	if !ok {
		return 0, 0, bvhErr(afterLine, "MOTION.Frames", "missing Frames header in MOTION section", "Frames: <count>", "")
	}
	valStr, ok := splitColonHeader(string(l.text), "Frames")
	if !ok {
		return 0, 0, bvhErr(l.num, "MOTION.Frames", fmt.Sprintf("expected Frames header, got %q", string(l.text)), "Frames: <count>", "")
	}
	fields := strings.Fields(valStr)
	if len(fields) != 1 {
		return 0, 0, bvhErr(l.num, "MOTION.Frames", fmt.Sprintf("invalid Frames value %q", valStr), "non-negative integer", "")
	}
	n, err := strconv.Atoi(fields[0])
	if err != nil || n < 0 {
		return 0, 0, bvhErr(l.num, "MOTION.Frames", fmt.Sprintf("invalid Frames count %q", fields[0]), "non-negative integer", "")
	}
	if n > maxBVHFrames {
		return 0, 0, bvhErr(l.num, "MOTION.Frames", fmt.Sprintf("Frames count %d exceeds %d limit", n, maxBVHFrames), "", "reduce the frame count to stay within the loader limit")
	}
	return n, l.num, nil
}

func (p *bvhParser) parseFrameTimeHeader(afterLine, frames int) (float64, int, error) {
	l, ok := p.sc.next()
	if !ok {
		return 0, 0, bvhErr(afterLine, "MOTION.Frame Time", "missing Frame Time header in MOTION section", "Frame Time: <seconds>", "")
	}
	valStr, ok := splitColonHeader(string(l.text), "Frame", "Time")
	if !ok {
		return 0, 0, bvhErr(l.num, "MOTION.Frame Time", fmt.Sprintf("expected Frame Time header, got %q", string(l.text)), "Frame Time: <seconds>", "")
	}
	fields := strings.Fields(valStr)
	if len(fields) != 1 {
		return 0, 0, bvhErr(l.num, "MOTION.Frame Time", fmt.Sprintf("invalid Frame Time value %q", valStr), "positive finite number of seconds", "")
	}
	dt, err := parseFiniteFloat64(fields[0])
	if err != nil || dt <= 0 {
		return 0, 0, bvhErr(l.num, "MOTION.Frame Time", fmt.Sprintf("Frame Time %q must be positive and finite", fields[0]), "positive finite seconds", "")
	}
	spanFrames := max(frames-1, 1)
	maxSpan := float64(spanFrames) * dt * float64(time.Second)
	if math.IsNaN(maxSpan) || math.IsInf(maxSpan, 0) || maxSpan > float64(math.MaxInt64/2) {
		return 0, 0, bvhErr(l.num, "MOTION.Frame Time", fmt.Sprintf("Frame Time %q overflows clip duration for %d frames", fields[0], frames), "", "use a realistic positive Frame Time in seconds")
	}
	return dt, l.num, nil
}

func (p *bvhParser) parseMotionFrames(rig *Rig, frames int, frameTime float64, frameTimeLine int, clipName string) (*Clip, error) {
	var dur time.Duration
	if frames > 1 {
		dur = frameTimestamp(frames-1, frameTime)
	}

	if frames == 0 || p.totalChannels == 0 {
		if extra, ok := p.sc.next(); ok {
			return nil, bvhErr(extra.num, "MOTION", fmt.Sprintf("unexpected motion data %q when %d frames and %d channels are declared", string(extra.text), frames, p.totalChannels), "", "match Frames count and joint CHANNELS to the motion rows")
		}
		return &Clip{
			Name:       clipName,
			Duration:   dur,
			JointCount: rig.JointCount(),
			rest:       rig.restLocal,
		}, nil
	}

	// Map each joint with channels to its track index.
	trackIdx := make([]int, len(p.joints))
	trackCount := 0
	for i := range p.joints {
		if len(p.joints[i].channels) > 0 {
			trackIdx[i] = trackCount
			trackCount++
		} else {
			trackIdx[i] = -1
		}
	}

	// Bound initial keyframe preallocation by remaining input bytes and a
	// modest global element cap so malformed large files that fail on frame 0
	// never preallocate hundreds of megabytes upfront.
	maxPossible := (p.sc.remainingBytes() + 1) / (2 * p.totalChannels)
	perTrackCap := max(maxBVHInitKeyframes/max(trackCount, 1), 1)
	initCap := min(frames, maxPossible, perTrackCap)

	tracks := make([]JointTrack, trackCount)
	for i := range p.joints {
		ti := trackIdx[i]
		if ti < 0 {
			continue
		}
		j := &p.joints[i]
		tr := JointTrack{
			JointIndex: i,
			Scales:     []Vec3Keyframe{{Time: 0, Value: math3d.Vec3One()}},
		}
		if j.hasPos {
			tr.Translations = make([]Vec3Keyframe, 0, initCap)
		} else {
			tr.Translations = []Vec3Keyframe{{Time: 0, Value: j.restOffset}}
		}
		if j.hasRot {
			tr.Rotations = make([]QuatKeyframe, 0, initCap)
		} else {
			tr.Rotations = []QuatKeyframe{{Time: 0, Value: math3d.QuatIdentity()}}
		}
		tracks[ti] = tr
	}

	lastLine := frameTimeLine
	for f := range frames {
		l, ok := p.sc.next()
		if !ok {
			return nil, bvhErr(lastLine, "MOTION", fmt.Sprintf("truncated motion data: read %d of %d frames", f, frames), fmt.Sprintf("%d frame lines", frames), "")
		}
		lastLine = l.num
		ts := frameTimestamp(f, frameTime)
		cursor := 0
		col := 0

		for ji := range p.joints {
			ti := trackIdx[ji]
			if ti < 0 {
				continue
			}
			j := &p.joints[ji]
			px, py, pz := j.offset64[0], j.offset64[1], j.offset64[2]
			if !j.hasYPos {
				py = j.restOffset64[1]
			}
			q := quat64{w: 1}

			for _, ch := range j.channels {
				tok, ok := nextFieldToken(l.text, &cursor)
				if !ok {
					return nil, bvhErr(l.num, fmt.Sprintf("MOTION[%d]", f), fmt.Sprintf("frame %d has %d values, expected %d", f, col, p.totalChannels), fmt.Sprintf("%d numeric channel values", p.totalChannels), "")
				}
				col++
				v, err := parseFiniteFloat64(string(tok))
				if err != nil {
					return nil, bvhErr(l.num, fmt.Sprintf("MOTION[%d][%d]", f, col-1), fmt.Sprintf("invalid channel value %q", string(tok)), "finite number", "")
				}
				switch ch {
				case bvhChXPos:
					px += v * p.scale
				case bvhChYPos:
					py += v * p.scale
				case bvhChZPos:
					pz += v * p.scale
				case bvhChXRot:
					q = q.mul(quat64AxisX(degToRadReduced(v)))
				case bvhChYRot:
					q = q.mul(quat64AxisY(degToRadReduced(v)))
				case bvhChZRot:
					q = q.mul(quat64AxisZ(degToRadReduced(v)))
				}
			}

			tr := &tracks[ti]
			if j.hasPos {
				if math.IsInf(float64(float32(px)), 0) || math.IsInf(float64(float32(py)), 0) || math.IsInf(float64(float32(pz)), 0) {
					return nil, bvhErr(l.num, fmt.Sprintf("MOTION[%d]", f), fmt.Sprintf("position for joint %q overflows float32", j.name), "finite float32", "")
				}
				tr.Translations = append(tr.Translations, Vec3Keyframe{
					Time:  ts,
					Value: math3d.Vec3{X: float32(px), Y: float32(py), Z: float32(pz)},
				})
			}
			if j.hasRot {
				qf := q.toMath3dQuat()
				if n := len(tr.Rotations); n > 0 && tr.Rotations[n-1].Value.Dot(qf) < 0 {
					qf = math3d.Quat{X: -qf.X, Y: -qf.Y, Z: -qf.Z, W: -qf.W}
				}
				tr.Rotations = append(tr.Rotations, QuatKeyframe{Time: ts, Value: qf})
			}
		}

		if extra, hasExtra := nextFieldToken(l.text, &cursor); hasExtra {
			return nil, bvhErr(l.num, fmt.Sprintf("MOTION[%d]", f), fmt.Sprintf("frame %d has extra value %q beyond expected %d channels", f, string(extra), p.totalChannels), fmt.Sprintf("exactly %d channel values", p.totalChannels), "")
		}
	}

	if extra, ok := p.sc.next(); ok {
		return nil, bvhErr(extra.num, "MOTION", fmt.Sprintf("unexpected trailing data %q after %d motion frames", string(extra.text), frames), "", "update Frames or remove trailing rows")
	}

	return &Clip{
		Name:       clipName,
		Duration:   dur,
		JointCount: rig.JointCount(),
		Tracks:     tracks,
		rest:       rig.restLocal,
	}, nil
}

func frameTimestamp(frame int, frameTime float64) time.Duration {
	if frame <= 0 {
		return 0
	}
	return time.Duration(math.Round(float64(frame) * frameTime * float64(time.Second)))
}

func splitFirstToken(s string) (first, rest string) {
	i := 0
	for i < len(s) && !isASCIISpace(s[i]) {
		i++
	}
	first = s[:i]
	for i < len(s) && isASCIISpace(s[i]) {
		i++
	}
	return first, s[i:]
}

func nextFieldToken(line []byte, cursor *int) ([]byte, bool) {
	i := *cursor
	n := len(line)
	for i < n && isASCIISpace(line[i]) {
		i++
	}
	if i >= n {
		*cursor = i
		return nil, false
	}
	start := i
	for i < n && !isASCIISpace(line[i]) {
		i++
	}
	*cursor = i
	return line[start:i], true
}

// splitColonHeader matches a sequence of case-insensitive keyword tokens
// followed by an optional space and ':', returning the text after ':'.
func splitColonHeader(line string, words ...string) (string, bool) {
	colon := strings.IndexByte(line, ':')
	if colon < 0 {
		return "", false
	}
	lhs := strings.Fields(line[:colon])
	if len(lhs) != len(words) {
		return "", false
	}
	for i, w := range words {
		if !strings.EqualFold(lhs[i], w) {
			return "", false
		}
	}
	return strings.TrimSpace(line[colon+1:]), true
}

func parseFiniteFloat64(s string) (float64, error) {
	v, err := strconv.ParseFloat(s, 64)
	if err != nil || math.IsNaN(v) || math.IsInf(v, 0) {
		return 0, errors.New("not a finite float")
	}
	return v, nil
}

func degToRadReduced(deg float64) float64 {
	// Reduce in degrees modulo 720 (the full 4π period of quaternion half-angles)
	// before converting to radians so huge degree inputs preserve exact multiples
	// of 360°.
	return math.Mod(deg, 720.0) * (math.Pi / 180.0)
}

type quat64 struct {
	x, y, z, w float64
}

func quat64AxisX(rad float64) quat64 {
	s, c := math.Sincos(rad * 0.5)
	return quat64{x: s, w: c}
}

func quat64AxisY(rad float64) quat64 {
	s, c := math.Sincos(rad * 0.5)
	return quat64{y: s, w: c}
}

func quat64AxisZ(rad float64) quat64 {
	s, c := math.Sincos(rad * 0.5)
	return quat64{z: s, w: c}
}

func (a quat64) mul(b quat64) quat64 {
	return quat64{
		x: a.w*b.x + a.x*b.w + a.y*b.z - a.z*b.y,
		y: a.w*b.y - a.x*b.z + a.y*b.w + a.z*b.x,
		z: a.w*b.z + a.x*b.y - a.y*b.x + a.z*b.w,
		w: a.w*b.w - a.x*b.x - a.y*b.y - a.z*b.z,
	}
}

func (a quat64) toMath3dQuat() math3d.Quat {
	n := math.Sqrt(a.x*a.x + a.y*a.y + a.z*a.z + a.w*a.w)
	if n == 0 {
		return math3d.QuatIdentity()
	}
	inv := 1.0 / n
	return math3d.Quat{
		X: float32(a.x * inv),
		Y: float32(a.y * inv),
		Z: float32(a.z * inv),
		W: float32(a.w * inv),
	}
}
