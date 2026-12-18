package statedump

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"go.yaml.in/yaml/v3"
)

// maxDepth bounds the nesting of component and value data in both directions, so a hostile file cannot exhaust the stack.
const maxDepth = 512

const (
	tagStr   = "!!str"
	tagInt   = "!!int"
	tagFloat = "!!float"
	tagBool  = "!!bool"
	tagNull  = "!!null"
	tagTime  = "!!timestamp"
)

// nodeArena slabs yaml.Node allocations during Encode so thousands of component
// fields do not trigger individual heap allocations.
type nodeArena struct {
	buf []yaml.Node
	pos int
}

func (a *nodeArena) alloc() *yaml.Node {
	if a == nil {
		return &yaml.Node{}
	}
	if a.pos >= len(a.buf) {
		a.buf = make([]yaml.Node, 256)
		a.pos = 0
	}
	n := &a.buf[a.pos]
	a.pos++
	return n
}

// jsonToNode turns one JSON value into a YAML node, keeping object key order and the exact text of every number.
func jsonToNode(data []byte) (*yaml.Node, error) {
	return jsonToNodeArena(data, nil)
}

func jsonToNodeArena(data []byte, arena *nodeArena) (*yaml.Node, error) {
	p := jsonParser{data: data, arena: arena}
	p.skipWS()
	if p.pos >= len(p.data) {
		return nil, errors.New("EOF")
	}
	n, err := p.parseValue(0)
	if err != nil {
		return nil, err
	}
	p.skipWS()
	if p.pos < len(p.data) {
		return nil, errors.New("trailing JSON after value")
	}
	return n, nil
}

type jsonParser struct {
	data  []byte
	pos   int
	arena *nodeArena
}

func (p *jsonParser) skipWS() {
	for p.pos < len(p.data) {
		switch p.data[p.pos] {
		case ' ', '\t', '\r', '\n':
			p.pos++
		default:
			return
		}
	}
}

func (p *jsonParser) parseValue(depth int) (*yaml.Node, error) {
	p.skipWS()
	if p.pos >= len(p.data) {
		return nil, errors.New("unexpected end of JSON input")
	}
	switch p.data[p.pos] {
	case '{':
		if depth >= maxDepth {
			return nil, fmt.Errorf("nesting deeper than %d", maxDepth)
		}
		return p.parseObject(depth + 1)
	case '[':
		if depth >= maxDepth {
			return nil, fmt.Errorf("nesting deeper than %d", maxDepth)
		}
		return p.parseArray(depth + 1)
	case '"':
		s, err := p.parseString()
		if err != nil {
			return nil, err
		}
		return strNodeArena(p.arena, s), nil
	case 't':
		if p.pos+4 <= len(p.data) && string(p.data[p.pos:p.pos+4]) == "true" {
			p.pos += 4
			n := p.arena.alloc()
			n.Kind = yaml.ScalarNode
			n.Tag = tagBool
			n.Value = "true"
			return n, nil
		}
		return nil, fmt.Errorf("invalid JSON literal at offset %d", p.pos)
	case 'f':
		if p.pos+5 <= len(p.data) && string(p.data[p.pos:p.pos+5]) == "false" {
			p.pos += 5
			n := p.arena.alloc()
			n.Kind = yaml.ScalarNode
			n.Tag = tagBool
			n.Value = "false"
			return n, nil
		}
		return nil, fmt.Errorf("invalid JSON literal at offset %d", p.pos)
	case 'n':
		if p.pos+4 <= len(p.data) && string(p.data[p.pos:p.pos+4]) == "null" {
			p.pos += 4
			n := p.arena.alloc()
			n.Kind = yaml.ScalarNode
			n.Tag = tagNull
			n.Value = "null"
			return n, nil
		}
		return nil, fmt.Errorf("invalid JSON literal at offset %d", p.pos)
	case '-', '0', '1', '2', '3', '4', '5', '6', '7', '8', '9':
		num, err := p.parseNumber()
		if err != nil {
			return nil, err
		}
		n := p.arena.alloc()
		n.Kind = yaml.ScalarNode
		n.Tag = numberTag(num)
		n.Value = num
		return n, nil
	default:
		return nil, fmt.Errorf("unexpected JSON byte %q at offset %d", p.data[p.pos], p.pos)
	}
}

func (p *jsonParser) parseObject(depth int) (*yaml.Node, error) {
	p.pos++ // '{'
	n := p.arena.alloc()
	n.Kind = yaml.MappingNode
	n.Tag = "!!map"
	p.skipWS()
	if p.pos < len(p.data) && p.data[p.pos] == '}' {
		p.pos++
		return n, nil
	}
	var seen map[string]struct{}
	for {
		p.skipWS()
		if p.pos >= len(p.data) || p.data[p.pos] != '"' {
			return nil, fmt.Errorf("expected object string key at offset %d", p.pos)
		}
		key, err := p.parseString()
		if err != nil {
			return nil, err
		}
		if seen != nil {
			if _, dup := seen[key]; dup {
				return nil, fmt.Errorf("duplicate object key %q", key)
			}
			seen[key] = struct{}{}
		} else {
			for i := 0; i < len(n.Content); i += 2 {
				if n.Content[i].Value == key {
					return nil, fmt.Errorf("duplicate object key %q", key)
				}
			}
			if len(n.Content) == 16 {
				seen = make(map[string]struct{}, 16)
				for i := 0; i < len(n.Content); i += 2 {
					seen[n.Content[i].Value] = struct{}{}
				}
				seen[key] = struct{}{}
			}
		}
		p.skipWS()
		if p.pos >= len(p.data) || p.data[p.pos] != ':' {
			return nil, fmt.Errorf("expected ':' after object key at offset %d", p.pos)
		}
		p.pos++
		val, err := p.parseValue(depth)
		if err != nil {
			return nil, err
		}
		n.Content = append(n.Content, strNodeArena(p.arena, key), val)
		p.skipWS()
		if p.pos >= len(p.data) {
			return nil, errors.New("unexpected end of JSON object")
		}
		switch p.data[p.pos] {
		case ',':
			p.pos++
		case '}':
			p.pos++
			return n, nil
		default:
			return nil, fmt.Errorf("expected ',' or '}' in JSON object at offset %d", p.pos)
		}
	}
}

func (p *jsonParser) parseArray(depth int) (*yaml.Node, error) {
	p.pos++ // '['
	n := p.arena.alloc()
	n.Kind = yaml.SequenceNode
	n.Tag = "!!seq"
	p.skipWS()
	if p.pos < len(p.data) && p.data[p.pos] == ']' {
		p.pos++
		return n, nil
	}
	for {
		val, err := p.parseValue(depth)
		if err != nil {
			return nil, err
		}
		n.Content = append(n.Content, val)
		p.skipWS()
		if p.pos >= len(p.data) {
			return nil, errors.New("unexpected end of JSON array")
		}
		switch p.data[p.pos] {
		case ',':
			p.pos++
		case ']':
			p.pos++
			return n, nil
		default:
			return nil, fmt.Errorf("expected ',' or ']' in JSON array at offset %d", p.pos)
		}
	}
}

func (p *jsonParser) parseStringBytes() ([]byte, string, bool, error) {
	start := p.pos
	p.pos++ // opening '"'
	hasEscape := false
	hasNonASCII := false
	for p.pos < len(p.data) {
		c := p.data[p.pos]
		if c == '"' {
			raw := p.data[start+1 : p.pos]
			p.pos++
			if !hasEscape && (!hasNonASCII || utf8.Valid(raw)) {
				return raw, "", false, nil
			}
			var s string
			if err := json.Unmarshal(p.data[start:p.pos], &s); err != nil {
				return nil, "", false, err
			}
			return nil, s, true, nil
		}
		if c == '\\' {
			hasEscape = true
			p.pos += 2
			continue
		}
		if c < 0x20 {
			return nil, "", false, fmt.Errorf("unescaped control character in JSON string at offset %d", p.pos)
		}
		if c >= 0x80 {
			hasNonASCII = true
		}
		p.pos++
	}
	return nil, "", false, errors.New("unterminated JSON string")
}

func (p *jsonParser) parseString() (string, error) {
	raw, s, isEsc, err := p.parseStringBytes()
	if err != nil {
		return "", err
	}
	if isEsc {
		return s, nil
	}
	return string(raw), nil
}

func (p *jsonParser) parseNumberBytes() ([]byte, error) {
	start := p.pos
	if p.pos < len(p.data) && p.data[p.pos] == '-' {
		p.pos++
	}
	if p.pos >= len(p.data) {
		return nil, errors.New("invalid JSON number")
	}
	if p.data[p.pos] == '0' {
		p.pos++
	} else if p.data[p.pos] >= '1' && p.data[p.pos] <= '9' {
		for p.pos < len(p.data) && p.data[p.pos] >= '0' && p.data[p.pos] <= '9' {
			p.pos++
		}
	} else {
		return nil, fmt.Errorf("invalid JSON number at offset %d", start)
	}
	if p.pos < len(p.data) && p.data[p.pos] == '.' {
		p.pos++
		fracStart := p.pos
		for p.pos < len(p.data) && p.data[p.pos] >= '0' && p.data[p.pos] <= '9' {
			p.pos++
		}
		if p.pos == fracStart {
			return nil, fmt.Errorf("invalid JSON number fraction at offset %d", start)
		}
	}
	if p.pos < len(p.data) && (p.data[p.pos] == 'e' || p.data[p.pos] == 'E') {
		p.pos++
		if p.pos < len(p.data) && (p.data[p.pos] == '+' || p.data[p.pos] == '-') {
			p.pos++
		}
		expStart := p.pos
		for p.pos < len(p.data) && p.data[p.pos] >= '0' && p.data[p.pos] <= '9' {
			p.pos++
		}
		if p.pos == expStart {
			return nil, fmt.Errorf("invalid JSON number exponent at offset %d", start)
		}
	}
	return p.data[start:p.pos], nil
}

func (p *jsonParser) parseNumber() (string, error) {
	b, err := p.parseNumberBytes()
	if err != nil {
		return "", err
	}
	return string(b), nil
}

// strNode returns a string scalar, quoted when a YAML 1.1 reader would take it for a boolean or a base-60 number; YAML 1.2 reads such text as strings, but agents and tools often parse with YAML 1.1 libraries. Strings YAML 1.2 itself reads as another type are quoted by the encoder.
func strNode(s string) *yaml.Node {
	return strNodeArena(nil, s)
}

func strNodeArena(arena *nodeArena, s string) *yaml.Node {
	n := arena.alloc()
	n.Kind = yaml.ScalarNode
	n.Tag = tagStr
	n.Value = s
	if isYAML11Bool(s) || isYAML11Base60(s) {
		n.Style = yaml.DoubleQuotedStyle
	}
	return n
}

// isYAML11Bool reports whether s is one of the plain words common YAML 1.1 libraries (PyYAML, js-yaml's 1.1 schema) resolve to booleans and YAML 1.2 does not. The single letters y and n, which the 1.1 spec also lists but those libraries do not, stay plain so coordinates read as x and y.
func isYAML11Bool(s string) bool {
	switch len(s) {
	case 2:
		return strings.EqualFold(s, "no") || strings.EqualFold(s, "on")
	case 3:
		return strings.EqualFold(s, "yes") || strings.EqualFold(s, "off")
	default:
		return false
	}
}

// isYAML11Base60 matches YAML 1.1's sexagesimal ints and floats, such as 1:20 (80) or 1:30.5, the same pattern yaml.v3 quotes for its own strings: ^[-+]?[0-9][0-9_]*(?::[0-5]?[0-9])+(?:\.[0-9_]*)?$.
func isYAML11Base60(s string) bool {
	if len(s) < 3 {
		return false
	}
	i := 0
	if s[0] == '-' || s[0] == '+' {
		i = 1
	}
	if i >= len(s) || s[i] < '0' || s[i] > '9' {
		return false
	}
	i++
	for i < len(s) && ((s[i] >= '0' && s[i] <= '9') || s[i] == '_') {
		i++
	}
	groups := 0
	for i < len(s) && s[i] == ':' {
		i++
		if i >= len(s) || s[i] < '0' || s[i] > '9' {
			return false
		}
		if s[i] <= '5' && i+1 < len(s) && s[i+1] >= '0' && s[i+1] <= '9' {
			i += 2
		} else {
			i++
		}
		groups++
	}
	if groups == 0 {
		return false
	}
	if i < len(s) && s[i] == '.' {
		i++
		for i < len(s) && ((s[i] >= '0' && s[i] <= '9') || s[i] == '_') {
			i++
		}
	}
	return i == len(s)
}

// isSafePlainYAMLScalar reports whether s can be emitted verbatim as an unquoted
// YAML 1.1 & 1.2 plain scalar (both as a mapping key and as a value) with
// output guaranteed identical to go.yaml.in/yaml/v3.
func isSafePlainYAMLScalar(s string) bool {
	if len(s) == 0 || len(s) > 72 {
		return false
	}
	c0 := s[0]
	if !((c0 >= 'A' && c0 <= 'Z') || (c0 >= 'a' && c0 <= 'z') || c0 == '_') {
		return false
	}
	for i := 1; i < len(s); i++ {
		c := s[i]
		if !((c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '_' || c == '.' || c == '/' || c == '-') {
			return false
		}
	}
	// Reject YAML 1.1 and 1.2 booleans and nulls (case-insensitive).
	switch len(s) {
	case 2:
		if strings.EqualFold(s, "no") || strings.EqualFold(s, "on") {
			return false
		}
	case 3:
		if strings.EqualFold(s, "yes") || strings.EqualFold(s, "off") {
			return false
		}
	case 4:
		if strings.EqualFold(s, "true") || strings.EqualFold(s, "null") {
			return false
		}
	case 5:
		if strings.EqualFold(s, "false") {
			return false
		}
	}
	return true
}

func isSafePlainYAMLScalarBytes(b []byte) bool {
	if len(b) == 0 || len(b) > 72 {
		return false
	}
	c0 := b[0]
	if !((c0 >= 'A' && c0 <= 'Z') || (c0 >= 'a' && c0 <= 'z') || c0 == '_') {
		return false
	}
	for i := 1; i < len(b); i++ {
		c := b[i]
		if !((c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '_' || c == '.' || c == '/' || c == '-') {
			return false
		}
	}
	switch len(b) {
	case 2:
		if equalFoldASCIIBytes(b, "no") || equalFoldASCIIBytes(b, "on") {
			return false
		}
	case 3:
		if equalFoldASCIIBytes(b, "yes") || equalFoldASCIIBytes(b, "off") {
			return false
		}
	case 4:
		if equalFoldASCIIBytes(b, "true") || equalFoldASCIIBytes(b, "null") {
			return false
		}
	case 5:
		if equalFoldASCIIBytes(b, "false") {
			return false
		}
	}
	return true
}

func equalFoldASCIIBytes(b []byte, lower string) bool {
	if len(b) != len(lower) {
		return false
	}
	for i := range b {
		c := b[i]
		if c >= 'A' && c <= 'Z' {
			c += 'a' - 'A'
		}
		if c != lower[i] {
			return false
		}
	}
	return true
}

func writeIndent(buf *bytes.Buffer, n int) {
	const spaces = "                                                                "
	for n > len(spaces) {
		buf.WriteString(spaces)
		n -= len(spaces)
	}
	if n > 0 {
		buf.WriteString(spaces[:n])
	}
}

// writeYAMLScalarString writes s as a YAML scalar value after ": " or "- ",
// using indent for continuation lines of block scalars, matching yaml.v3 output.
func writeYAMLScalarString(buf *bytes.Buffer, s string, indent int) error {
	if isSafePlainYAMLScalar(s) {
		buf.WriteString(s)
		buf.WriteByte('\n')
		return nil
	}
	var tmp bytes.Buffer
	enc := yaml.NewEncoder(&tmp)
	enc.SetIndent(2)
	if err := enc.Encode(strNode(s)); err != nil {
		_ = enc.Close()
		return err
	}
	if err := enc.Close(); err != nil {
		return err
	}
	b := tmp.Bytes()
	// Single-line scalar (no internal newline).
	firstNL := bytes.IndexByte(b, '\n')
	if firstNL == len(b)-1 {
		buf.Write(b)
		return nil
	}
	// Multi-line scalar (block scalar | / |- or wrapped quoted string):
	// first line goes right after ": " or "- "; subsequent non-empty lines get indent.
	buf.Write(b[:firstNL+1])
	rest := b[firstNL+1:]
	for len(rest) > 0 {
		nl := bytes.IndexByte(rest, '\n')
		var line []byte
		if nl < 0 {
			line = rest
			rest = nil
		} else {
			line = rest[:nl+1]
			rest = rest[nl+1:]
		}
		if len(line) > 1 { // non-empty line (more than just '\n')
			// yaml.v3 already indents block scalar continuation lines by 2 spaces.
			writeIndent(buf, max(0, indent-2))
		}
		buf.Write(line)
	}
	return nil
}

// writeYAMLKey writes a mapping key (without trailing ':') matching yaml.v3.
// Returns ok=false if the key is complex (multiline or very long) and should
// fall back to yaml.v3 for the enclosing value.
func writeYAMLKey(buf *bytes.Buffer, s string) (bool, error) {
	if isSafePlainYAMLScalar(s) {
		buf.WriteString(s)
		return true, nil
	}
	if strings.ContainsAny(s, "\r\n") || len(s) > 72 {
		return false, nil
	}
	var tmp bytes.Buffer
	enc := yaml.NewEncoder(&tmp)
	enc.SetIndent(2)
	if err := enc.Encode(strNode(s)); err != nil {
		_ = enc.Close()
		return false, err
	}
	if err := enc.Close(); err != nil {
		return false, err
	}
	b := bytes.TrimSuffix(tmp.Bytes(), []byte{'\n'})
	if bytes.IndexByte(b, '\n') >= 0 {
		return false, nil
	}
	buf.Write(b)
	return true, nil
}

// writeJSONAsYAML emits one JSON value directly into buf as 2-space YAML
// immediately after a mapping key's ":" (e.g. "data:" or "key:").
// indent is the column of children if the value is a block mapping or sequence.
// Output matches go.yaml.in/yaml/v3 byte-for-byte without allocating yaml.Node trees.
func writeJSONAsYAML(buf *bytes.Buffer, data []byte, indent int) error {
	startLen := buf.Len()
	p := jsonParser{data: data}
	p.skipWS()
	if p.pos >= len(p.data) {
		return errors.New("EOF")
	}
	ok, err := p.emitValueAfterColon(buf, indent, 0)
	if err != nil {
		return err
	}
	if !ok {
		buf.Truncate(startLen)
		return writeJSONAsYAMLFallback(buf, data, indent)
	}
	p.skipWS()
	if p.pos < len(p.data) {
		return errors.New("trailing JSON after value")
	}
	return nil
}

func writeJSONAsYAMLFallback(buf *bytes.Buffer, data []byte, indent int) error {
	n, err := jsonToNode(data)
	if err != nil {
		return err
	}
	var tmp bytes.Buffer
	enc := yaml.NewEncoder(&tmp)
	enc.SetIndent(2)
	if err := enc.Encode(n); err != nil {
		_ = enc.Close()
		return err
	}
	if err := enc.Close(); err != nil {
		return err
	}
	b := tmp.Bytes()
	if n.Kind == yaml.ScalarNode || (n.Kind == yaml.MappingNode && len(n.Content) == 0) || (n.Kind == yaml.SequenceNode && len(n.Content) == 0) {
		buf.WriteByte(' ')
		firstNL := bytes.IndexByte(b, '\n')
		if firstNL < 0 || firstNL == len(b)-1 {
			buf.Write(b)
			return nil
		}
		buf.Write(b[:firstNL+1])
		rest := b[firstNL+1:]
		for len(rest) > 0 {
			nl := bytes.IndexByte(rest, '\n')
			var line []byte
			if nl < 0 {
				line = rest
				rest = nil
			} else {
				line = rest[:nl+1]
				rest = rest[nl+1:]
			}
			if len(line) > 1 {
				writeIndent(buf, max(0, indent-2))
			}
			buf.Write(line)
		}
		return nil
	}
	buf.WriteByte('\n')
	rest := b
	for len(rest) > 0 {
		nl := bytes.IndexByte(rest, '\n')
		var line []byte
		if nl < 0 {
			line = rest
			rest = nil
		} else {
			line = rest[:nl+1]
			rest = rest[nl+1:]
		}
		if len(line) > 1 {
			writeIndent(buf, indent)
		}
		buf.Write(line)
	}
	return nil
}

func (p *jsonParser) emitValueAfterColon(buf *bytes.Buffer, indent, depth int) (bool, error) {
	p.skipWS()
	if p.pos >= len(p.data) {
		return false, errors.New("unexpected end of JSON input")
	}
	switch p.data[p.pos] {
	case '{':
		if depth >= maxDepth {
			return false, fmt.Errorf("nesting deeper than %d", maxDepth)
		}
		p.pos++
		p.skipWS()
		if p.pos < len(p.data) && p.data[p.pos] == '}' {
			p.pos++
			buf.WriteString(" {}\n")
			return true, nil
		}
		buf.WriteByte('\n')
		return p.emitObjectBody(buf, indent, false, depth+1)
	case '[':
		if depth >= maxDepth {
			return false, fmt.Errorf("nesting deeper than %d", maxDepth)
		}
		p.pos++
		p.skipWS()
		if p.pos < len(p.data) && p.data[p.pos] == ']' {
			p.pos++
			buf.WriteString(" []\n")
			return true, nil
		}
		buf.WriteByte('\n')
		return p.emitArrayBody(buf, indent, depth+1)
	case '"':
		raw, s, isEsc, err := p.parseStringBytes()
		if err != nil {
			return false, err
		}
		buf.WriteByte(' ')
		if !isEsc && isSafePlainYAMLScalarBytes(raw) {
			buf.Write(raw)
			buf.WriteByte('\n')
			return true, nil
		}
		if !isEsc {
			s = string(raw)
		}
		if err := writeYAMLScalarString(buf, s, indent); err != nil {
			return false, err
		}
		return true, nil
	case 't':
		if p.pos+4 <= len(p.data) && string(p.data[p.pos:p.pos+4]) == "true" {
			p.pos += 4
			buf.WriteString(" true\n")
			return true, nil
		}
		return false, fmt.Errorf("invalid JSON literal at offset %d", p.pos)
	case 'f':
		if p.pos+5 <= len(p.data) && string(p.data[p.pos:p.pos+5]) == "false" {
			p.pos += 5
			buf.WriteString(" false\n")
			return true, nil
		}
		return false, fmt.Errorf("invalid JSON literal at offset %d", p.pos)
	case 'n':
		if p.pos+4 <= len(p.data) && string(p.data[p.pos:p.pos+4]) == "null" {
			p.pos += 4
			buf.WriteString(" null\n")
			return true, nil
		}
		return false, fmt.Errorf("invalid JSON literal at offset %d", p.pos)
	case '-', '0', '1', '2', '3', '4', '5', '6', '7', '8', '9':
		num, err := p.parseNumberBytes()
		if err != nil {
			return false, err
		}
		buf.WriteByte(' ')
		buf.Write(num)
		buf.WriteByte('\n')
		return true, nil
	default:
		return false, fmt.Errorf("unexpected JSON byte %q at offset %d", p.data[p.pos], p.pos)
	}
}

func (p *jsonParser) emitObjectBody(buf *bytes.Buffer, indent int, firstInline bool, depth int) (bool, error) {
	var smallKeys [8][]byte
	keyCount := 0
	var seen map[string]struct{}
	for idx := 0; ; idx++ {
		p.skipWS()
		if p.pos >= len(p.data) || p.data[p.pos] != '"' {
			return false, fmt.Errorf("expected object string key at offset %d", p.pos)
		}
		rawKey, escKey, isEsc, err := p.parseStringBytes()
		if err != nil {
			return false, err
		}
		if seen != nil {
			k := escKey
			if !isEsc {
				k = string(rawKey)
			}
			if _, dup := seen[k]; dup {
				return false, fmt.Errorf("duplicate object key %q", k)
			}
			seen[k] = struct{}{}
		} else {
			keyBytes := rawKey
			if isEsc {
				keyBytes = []byte(escKey)
			}
			for i := range keyCount {
				if bytes.Equal(smallKeys[i], keyBytes) {
					return false, fmt.Errorf("duplicate object key %q", string(keyBytes))
				}
			}
			if keyCount < len(smallKeys) {
				smallKeys[keyCount] = keyBytes
				keyCount++
			} else {
				seen = make(map[string]struct{}, 16)
				for i := range keyCount {
					seen[string(smallKeys[i])] = struct{}{}
				}
				seen[string(keyBytes)] = struct{}{}
			}
		}
		p.skipWS()
		if p.pos >= len(p.data) || p.data[p.pos] != ':' {
			return false, fmt.Errorf("expected ':' after object key at offset %d", p.pos)
		}
		p.pos++
		if idx > 0 || !firstInline {
			writeIndent(buf, indent)
		}
		if !isEsc && isSafePlainYAMLScalarBytes(rawKey) {
			buf.Write(rawKey)
		} else {
			k := escKey
			if !isEsc {
				k = string(rawKey)
			}
			ok, err := writeYAMLKey(buf, k)
			if err != nil {
				return false, err
			}
			if !ok {
				return false, nil
			}
		}
		buf.WriteByte(':')
		ok, err := p.emitValueAfterColon(buf, indent+2, depth)
		if err != nil || !ok {
			return ok, err
		}
		p.skipWS()
		if p.pos >= len(p.data) {
			return false, errors.New("unexpected end of JSON object")
		}
		switch p.data[p.pos] {
		case ',':
			p.pos++
		case '}':
			p.pos++
			return true, nil
		default:
			return false, fmt.Errorf("expected ',' or '}' in JSON object at offset %d", p.pos)
		}
	}
}

func (p *jsonParser) emitArrayBody(buf *bytes.Buffer, indent, depth int) (bool, error) {
	for {
		p.skipWS()
		if p.pos >= len(p.data) {
			return false, errors.New("unexpected end of JSON array")
		}
		writeIndent(buf, indent)
		switch p.data[p.pos] {
		case '{':
			if depth >= maxDepth {
				return false, fmt.Errorf("nesting deeper than %d", maxDepth)
			}
			p.pos++
			p.skipWS()
			if p.pos < len(p.data) && p.data[p.pos] == '}' {
				p.pos++
				buf.WriteString("- {}\n")
			} else {
				buf.WriteString("- ")
				ok, err := p.emitObjectBody(buf, indent+2, true, depth+1)
				if err != nil || !ok {
					return ok, err
				}
			}
		case '[':
			// Nested sequence inside sequence: delegate to yaml.v3 for exact formatting.
			return false, nil
		case '"':
			raw, s, isEsc, err := p.parseStringBytes()
			if err != nil {
				return false, err
			}
			buf.WriteString("- ")
			if !isEsc && isSafePlainYAMLScalarBytes(raw) {
				buf.Write(raw)
				buf.WriteByte('\n')
			} else {
				if !isEsc {
					s = string(raw)
				}
				if err := writeYAMLScalarString(buf, s, indent+2); err != nil {
					return false, err
				}
			}
		case 't':
			if p.pos+4 <= len(p.data) && string(p.data[p.pos:p.pos+4]) == "true" {
				p.pos += 4
				buf.WriteString("- true\n")
			} else {
				return false, fmt.Errorf("invalid JSON literal at offset %d", p.pos)
			}
		case 'f':
			if p.pos+5 <= len(p.data) && string(p.data[p.pos:p.pos+5]) == "false" {
				p.pos += 5
				buf.WriteString("- false\n")
			} else {
				return false, fmt.Errorf("invalid JSON literal at offset %d", p.pos)
			}
		case 'n':
			if p.pos+4 <= len(p.data) && string(p.data[p.pos:p.pos+4]) == "null" {
				p.pos += 4
				buf.WriteString("- null\n")
			} else {
				return false, fmt.Errorf("invalid JSON literal at offset %d", p.pos)
			}
		case '-', '0', '1', '2', '3', '4', '5', '6', '7', '8', '9':
			num, err := p.parseNumberBytes()
			if err != nil {
				return false, err
			}
			buf.WriteString("- ")
			buf.Write(num)
			buf.WriteByte('\n')
		default:
			return false, fmt.Errorf("unexpected JSON byte %q at offset %d", p.data[p.pos], p.pos)
		}
		p.skipWS()
		if p.pos >= len(p.data) {
			return false, errors.New("unexpected end of JSON array")
		}
		switch p.data[p.pos] {
		case ',':
			p.pos++
		case ']':
			p.pos++
			return true, nil
		default:
			return false, fmt.Errorf("expected ',' or ']' in JSON array at offset %d", p.pos)
		}
	}
}

// numberTag returns the tag YAML resolves a JSON number's plain text to, so the encoder writes it without an explicit tag.
func numberTag(s string) string {
	if strings.ContainsAny(s, ".eE") {
		return tagFloat
	}
	if _, err := strconv.ParseInt(s, 10, 64); err == nil {
		return tagInt
	}
	if _, err := strconv.ParseUint(s, 10, 64); err == nil {
		return tagInt
	}
	return tagFloat
}

// nodeToJSON turns a YAML node back into compact JSON, refusing what JSON cannot hold.
func nodeToJSON(n *yaml.Node) ([]byte, error) {
	var buf bytes.Buffer
	if err := nodeToJSONInto(&buf, n); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func nodeToJSONInto(buf *bytes.Buffer, n *yaml.Node) error {
	if err := writeJSON(buf, n, 0); err != nil {
		if le, ok := loaderr.As(err); ok {
			if le.Line == 0 {
				le.Line = n.Line
				le.Column = n.Column
			}
			return le
		}
		return &loaderr.Error{
			Line:    n.Line,
			Column:  n.Column,
			Problem: fmt.Sprintf("statedump: line %d: %v", n.Line, err),
			Fix:     "replace the value with JSON-compatible YAML (strings, finite numbers, booleans, null, arrays, or string-keyed maps)",
			Err:     err,
		}
	}
	return nil
}

func writeJSON(buf *bytes.Buffer, n *yaml.Node, depth int) error {
	if depth > maxDepth {
		return &loaderr.Error{
			Line:    n.Line,
			Column:  n.Column,
			Problem: fmt.Sprintf("statedump: nesting deeper than %d", maxDepth),
			Fix:     fmt.Sprintf("reduce YAML nesting depth to at most %d levels", maxDepth),
		}
	}
	// yaml.v3 hands an unmarshaler the anchored node in place of an alias, so refusing anchors refuses aliases too.
	if n.Anchor != "" {
		return &loaderr.Error{
			Line:    n.Line,
			Column:  n.Column,
			Problem: fmt.Sprintf("statedump: line %d: anchors and aliases are not allowed in data", n.Line),
			Fix:     "expand YAML anchors and aliases inline instead of using & or *",
		}
	}
	switch n.Kind {
	case yaml.DocumentNode:
		if len(n.Content) != 1 {
			return &loaderr.Error{
				Line:    n.Line,
				Column:  n.Column,
				Problem: "statedump: empty document",
				Fix:     "provide a non-empty YAML value",
			}
		}
		return writeJSON(buf, n.Content[0], depth)
	case yaml.MappingNode:
		buf.WriteByte('{')
		var seen map[string]struct{}
		if len(n.Content) > 16 {
			seen = make(map[string]struct{}, len(n.Content)/2)
		}
		for i := 0; i+1 < len(n.Content); i += 2 {
			k := n.Content[i]
			if k.Kind != yaml.ScalarNode || k.Tag != tagStr {
				return &loaderr.Error{
					Line:    k.Line,
					Column:  k.Column,
					Problem: fmt.Sprintf("statedump: line %d: mapping key must be a string (quote it)", k.Line),
					Fix:     "quote the mapping key so YAML parses it as a string",
				}
			}
			if seen != nil {
				if _, dup := seen[k.Value]; dup {
					return &loaderr.Error{
						Line:    k.Line,
						Column:  k.Column,
						Problem: fmt.Sprintf("statedump: line %d: duplicate mapping key %q", k.Line, k.Value),
						Fix:     "remove or rename the duplicate mapping key",
					}
				}
				seen[k.Value] = struct{}{}
			} else {
				for j := 0; j < i; j += 2 {
					if n.Content[j].Value == k.Value {
						return &loaderr.Error{
							Line:    k.Line,
							Column:  k.Column,
							Problem: fmt.Sprintf("statedump: line %d: duplicate mapping key %q", k.Line, k.Value),
							Fix:     "remove or rename the duplicate mapping key",
						}
					}
				}
			}
			if i > 0 {
				buf.WriteByte(',')
			}
			writeString(buf, k.Value)
			buf.WriteByte(':')
			if err := writeJSON(buf, n.Content[i+1], depth+1); err != nil {
				return err
			}
		}
		buf.WriteByte('}')
		return nil
	case yaml.SequenceNode:
		buf.WriteByte('[')
		for i, c := range n.Content {
			if i > 0 {
				buf.WriteByte(',')
			}
			if err := writeJSON(buf, c, depth+1); err != nil {
				return err
			}
		}
		buf.WriteByte(']')
		return nil
	case yaml.ScalarNode:
		return writeScalar(buf, n)
	case yaml.AliasNode:
		return &loaderr.Error{
			Line:    n.Line,
			Column:  n.Column,
			Problem: fmt.Sprintf("statedump: line %d: aliases are not allowed in data", n.Line),
			Fix:     "expand YAML aliases inline instead of using *",
		}
	}
	return &loaderr.Error{
		Line:    n.Line,
		Column:  n.Column,
		Problem: fmt.Sprintf("statedump: line %d: unexpected YAML node kind %d", n.Line, n.Kind),
		Fix:     "use standard JSON-compatible YAML values",
	}
}

func writeScalar(buf *bytes.Buffer, n *yaml.Node) error {
	switch n.Tag {
	case tagStr, tagTime:
		writeString(buf, n.Value)
		return nil
	case tagNull:
		buf.WriteString("null")
		return nil
	case tagBool:
		if n.Value == "true" || n.Value == "false" {
			buf.WriteString(n.Value)
			return nil
		}
		var b bool
		if err := n.Decode(&b); err != nil {
			return &loaderr.Error{
				Line:    n.Line,
				Column:  n.Column,
				Problem: fmt.Sprintf("statedump: line %d: %v", n.Line, err),
				Fix:     "use true or false for boolean values",
				Err:     err,
			}
		}
		buf.WriteString(strconv.FormatBool(b))
		return nil
	case tagInt, tagFloat:
		if isJSONNumber(n.Value) {
			buf.WriteString(n.Value)
			return nil
		}
		var v any
		if err := n.Decode(&v); err != nil {
			return &loaderr.Error{
				Line:    n.Line,
				Column:  n.Column,
				Problem: fmt.Sprintf("statedump: line %d: %v", n.Line, err),
				Fix:     "write a valid finite decimal number",
				Err:     err,
			}
		}
		if f, ok := v.(float64); ok && (math.IsNaN(f) || math.IsInf(f, 0)) {
			return &loaderr.Error{
				Line:    n.Line,
				Column:  n.Column,
				Problem: fmt.Sprintf("statedump: line %d: %s is not a JSON number", n.Line, n.Value),
				Fix:     "replace NaN or Inf with a finite JSON number",
			}
		}
		data, err := json.Marshal(v)
		if err != nil {
			return &loaderr.Error{
				Line:    n.Line,
				Column:  n.Column,
				Problem: fmt.Sprintf("statedump: line %d: %v", n.Line, err),
				Fix:     "write a valid finite JSON number",
				Err:     err,
			}
		}
		buf.Write(data)
		return nil
	}
	return &loaderr.Error{
		Line:    n.Line,
		Column:  n.Column,
		Problem: fmt.Sprintf("statedump: line %d: tag %s is not allowed in data", n.Line, n.Tag),
		Fix:     "remove the YAML tag and use a JSON-compatible value",
	}
}

const hexDigits = "0123456789abcdef"

// writeString appends s as a JSON string literal matching encoding/json.Marshal's
// escaping rules directly into buf with zero allocations.
func writeString(buf *bytes.Buffer, s string) {
	buf.WriteByte('"')
	start := 0
	for i := 0; i < len(s); {
		if b := s[i]; b < utf8.RuneSelf {
			if b >= 0x20 && b != '\\' && b != '"' && b != '<' && b != '>' && b != '&' {
				i++
				continue
			}
			if start < i {
				buf.WriteString(s[start:i])
			}
			switch b {
			case '\\', '"':
				buf.WriteByte('\\')
				buf.WriteByte(b)
			case '\n':
				buf.WriteString(`\n`)
			case '\r':
				buf.WriteString(`\r`)
			case '\t':
				buf.WriteString(`\t`)
			default:
				buf.WriteString(`\u00`)
				buf.WriteByte(hexDigits[b>>4])
				buf.WriteByte(hexDigits[b&0xF])
			}
			i++
			start = i
			continue
		}
		c, size := utf8.DecodeRuneInString(s[i:])
		if c == utf8.RuneError && size == 1 {
			if start < i {
				buf.WriteString(s[start:i])
			}
			buf.WriteString(`\ufffd`)
			i += size
			start = i
			continue
		}
		if c == '\u2028' || c == '\u2029' {
			if start < i {
				buf.WriteString(s[start:i])
			}
			buf.WriteString(`\u202`)
			buf.WriteByte(hexDigits[c&0xF])
			i += size
			start = i
			continue
		}
		i += size
	}
	if start < len(s) {
		buf.WriteString(s[start:])
	}
	buf.WriteByte('"')
}

// isJSONNumber reports whether s is a number literal in JSON's grammar.
func isJSONNumber(s string) bool {
	i := 0
	if i < len(s) && s[i] == '-' {
		i++
	}
	switch {
	case i < len(s) && s[i] == '0':
		i++
	case i < len(s) && s[i] >= '1' && s[i] <= '9':
		for i < len(s) && s[i] >= '0' && s[i] <= '9' {
			i++
		}
	default:
		return false
	}
	if i < len(s) && s[i] == '.' {
		i++
		start := i
		for i < len(s) && s[i] >= '0' && s[i] <= '9' {
			i++
		}
		if i == start {
			return false
		}
	}
	if i < len(s) && (s[i] == 'e' || s[i] == 'E') {
		i++
		if i < len(s) && (s[i] == '+' || s[i] == '-') {
			i++
		}
		start := i
		for i < len(s) && s[i] >= '0' && s[i] <= '9' {
			i++
		}
		if i == start {
			return false
		}
	}
	return i == len(s)
}
