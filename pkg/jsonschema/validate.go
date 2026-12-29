package jsonschema

import (
	"bytes"
	"cmp"
	"errors"
	"fmt"
	"io"
	"math"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"go.yaml.in/yaml/v3"
)

// Issue is one place where a value breaks its schema.
type Issue struct {
	// Path is the JSON Pointer (RFC 6901) of the value within the document, "" for the document itself.
	Path string
	// Message says what is wrong with the value.
	Message string
}

// String returns the issue as "<path>: <message>", with "/" standing for the document itself.
func (i Issue) String() string {
	path := i.Path
	if path == "" {
		path = "/"
	}
	return path + ": " + i.Message
}

// ValidationError lists every place a value breaks its schema, in document order.
type ValidationError struct {
	// Issues holds one entry per broken keyword, never empty.
	Issues []Issue
}

// Error returns the issues one per line.
func (e *ValidationError) Error() string {
	lines := make([]string, len(e.Issues))
	for i, issue := range e.Issues {
		lines[i] = issue.String()
	}
	return "jsonschema: " + strings.Join(lines, "\n")
}

// maxYAMLNodes caps how many values ValidateYAML expands aliases into, so a small document of nested aliases cannot make it build an exponentially large value.
const maxYAMLNodes = 1 << 20

// maxDepth caps how deeply Validate follows nested values and $refs, so neither a deeply nested value nor a schema whose $ref points at itself overflows the stack.
const maxDepth = 512

// Validate checks v against s and returns a *ValidationError listing every issue, or nil when v conforms.
//
// v is a value as encoding/json or ValidateYAML decodes one into an interface: nil, bool, string, a number of any Go numeric kind, []any, and map[string]any. $refs resolve against s, so call Validate on the root schema.
func (s *Schema) Validate(v any) error {
	val := validator{
		root: s,
	}
	val.check(s, v, 0)
	if len(val.issues) == 0 {
		return nil
	}
	return &ValidationError{Issues: val.issues}
}

// ValidateYAML decodes the single YAML document in data as a YAML language server reads it (mapping keys as strings, timestamps and binary as strings, merge keys merged, a key repeated within one mapping refused) and validates it with Validate. A document that is not YAML, or that holds more than one document, is an error that is not a *ValidationError.
func (s *Schema) ValidateYAML(data []byte) error {
	v, err := DecodeYAML(data)
	if err != nil {
		return err
	}
	return s.Validate(v)
}

// DecodeYAML decodes the single YAML document in data into the plain values Validate takes; empty input decodes to nil.
func DecodeYAML(data []byte) (any, error) {
	dec := yaml.NewDecoder(bytes.NewReader(data))
	var doc yaml.Node
	if err := dec.Decode(&doc); err != nil {
		if errors.Is(err, io.EOF) {
			return nil, nil
		}
		return nil, fmt.Errorf("jsonschema: decode YAML: %w", err)
	}
	var extra yaml.Node
	if err := dec.Decode(&extra); !errors.Is(err, io.EOF) {
		if err == nil {
			return nil, errors.New("jsonschema: decode YAML: more than one document")
		}
		return nil, fmt.Errorf("jsonschema: decode YAML: %w", err)
	}
	c := yamlConverter{}
	return c.convert(&doc, 0)
}

type yamlConverter struct {
	nodes int
}

func (c *yamlConverter) convert(n *yaml.Node, depth int) (any, error) {
	c.nodes++
	if c.nodes > maxYAMLNodes {
		return nil, fmt.Errorf("jsonschema: decode YAML: more than %d values once aliases are expanded", maxYAMLNodes)
	}
	if depth > maxDepth {
		return nil, fmt.Errorf("jsonschema: decode YAML: nested more than %d deep", maxDepth)
	}
	switch n.Kind {
	case yaml.DocumentNode:
		if len(n.Content) == 0 {
			return nil, nil
		}
		return c.convert(n.Content[0], depth+1)
	case yaml.AliasNode:
		return c.convert(n.Alias, depth+1)
	case yaml.SequenceNode:
		out := make([]any, 0, len(n.Content))
		for _, item := range n.Content {
			v, err := c.convert(item, depth+1)
			if err != nil {
				return nil, err
			}
			out = append(out, v)
		}
		return out, nil
	case yaml.MappingNode:
		out := make(map[string]any, len(n.Content)/2)
		var merged []map[string]any
		for i := 0; i+1 < len(n.Content); i += 2 {
			key, value := n.Content[i], n.Content[i+1]
			if key.Kind == yaml.ScalarNode && key.Tag == "!!merge" {
				m, err := c.mergeSources(value, depth+1)
				if err != nil {
					return nil, err
				}
				merged = append(merged, m...)
				continue
			}
			var name string
			if key.Kind == yaml.ScalarNode && key.Tag == "!!str" {
				c.nodes++
				if c.nodes > maxYAMLNodes {
					return nil, fmt.Errorf("jsonschema: decode YAML: more than %d values once aliases are expanded", maxYAMLNodes)
				}
				if depth+1 > maxDepth {
					return nil, fmt.Errorf("jsonschema: decode YAML: nested more than %d deep", maxDepth)
				}
				name = key.Value
			} else {
				k, err := c.convert(key, depth+1)
				if err != nil {
					return nil, err
				}
				name = keyString(k)
			}
			if _, dup := out[name]; dup {
				// yaml.v3 refuses a repeated key when it decodes into a struct or map, as Parse does, and so does a language server.
				return nil, fmt.Errorf("jsonschema: decode YAML: line %d: mapping key %q already defined", key.Line, name)
			}
			v, err := c.convert(value, depth+1)
			if err != nil {
				return nil, err
			}
			out[name] = v
		}
		// Keys written in the mapping win over merged ones, and earlier merge sources over later ones, as YAML's merge key specifies.
		for _, m := range merged {
			for k, v := range m {
				if _, ok := out[k]; !ok {
					out[k] = v
				}
			}
		}
		return out, nil
	case yaml.ScalarNode:
		return scalar(n)
	default:
		return nil, fmt.Errorf("jsonschema: decode YAML: line %d: unexpected node kind %d", n.Line, n.Kind)
	}
}

// mergeSources returns the mappings a merge key's value names: one mapping, or a sequence of them, earliest first.
func (c *yamlConverter) mergeSources(n *yaml.Node, depth int) ([]map[string]any, error) {
	v, err := c.convert(n, depth)
	if err != nil {
		return nil, err
	}
	switch v := v.(type) {
	case map[string]any:
		return []map[string]any{v}, nil
	case []any:
		out := make([]map[string]any, 0, len(v))
		for _, item := range v {
			m, ok := item.(map[string]any)
			if !ok {
				return nil, fmt.Errorf("jsonschema: decode YAML: line %d: a merge key's sequence holds something other than mappings", n.Line)
			}
			out = append(out, m)
		}
		return out, nil
	default:
		return nil, fmt.Errorf("jsonschema: decode YAML: line %d: a merge key's value is not a mapping", n.Line)
	}
}

func keyString(k any) string {
	switch k := k.(type) {
	case nil:
		return "null"
	case string:
		return k
	case float64:
		return strconv.FormatFloat(k, 'g', -1, 64)
	default:
		return fmt.Sprint(k)
	}
}

func isSimpleDecimalInt(s string) bool {
	if len(s) == 0 {
		return false
	}
	if s == "0" {
		return true
	}
	i := 0
	if s[0] == '-' || s[0] == '+' {
		i = 1
		if i == len(s) {
			return false
		}
		if len(s) == 2 && s[1] == '0' {
			return true
		}
	}
	// Avoid leading zeros (YAML treats 010 as octal).
	if s[i] < '1' || s[i] > '9' {
		return false
	}
	for i++; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

func isSimpleDecimalFloat(s string) bool {
	if len(s) == 0 {
		return false
	}
	for i := range len(s) {
		c := s[i]
		if (c >= '0' && c <= '9') || c == '.' || c == '-' || c == '+' || c == 'e' || c == 'E' {
			continue
		}
		return false
	}
	return true
}

func scalar(n *yaml.Node) (any, error) {
	switch n.ShortTag() {
	case "!!null":
		return nil, nil
	case "!!bool":
		switch n.Value {
		case "true", "True", "TRUE":
			return true, nil
		case "false", "False", "FALSE":
			return false, nil
		}
		var b bool
		if err := n.Decode(&b); err != nil {
			return nil, fmt.Errorf("jsonschema: decode YAML: line %d: %w", n.Line, err)
		}
		return b, nil
	case "!!int":
		if isSimpleDecimalInt(n.Value) {
			if i, err := strconv.ParseInt(n.Value, 10, 64); err == nil {
				return i, nil
			}
			if u, err := strconv.ParseUint(n.Value, 10, 64); err == nil {
				return u, nil
			}
		}
		var i int64
		if err := n.Decode(&i); err == nil {
			return i, nil
		}
		var u uint64
		if err := n.Decode(&u); err == nil {
			return u, nil
		}
		var f float64
		if err := n.Decode(&f); err != nil {
			return nil, fmt.Errorf("jsonschema: decode YAML: line %d: %w", n.Line, err)
		}
		return f, nil
	case "!!float":
		if isSimpleDecimalFloat(n.Value) {
			if f, err := strconv.ParseFloat(n.Value, 64); err == nil {
				return f, nil
			}
		}
		var f float64
		if err := n.Decode(&f); err != nil {
			return nil, fmt.Errorf("jsonschema: decode YAML: line %d: %w", n.Line, err)
		}
		return f, nil
	default:
		// Strings, and the timestamps and binary a language server also sees as strings.
		return n.Value, nil
	}
}

type pathSeg struct {
	key   string
	index int
	isIdx bool
}

type valPropCache struct {
	s *Schema
	m map[string]*Schema
}

type valPatCache struct {
	pat string
	re  *regexp.Regexp
	err error
}

type validator struct {
	root      *Schema
	issues    []Issue
	pathBuf   [16]pathSeg
	pathLen   int
	pathExtra []pathSeg
	probeOnly bool
	failed    bool
	propCache [8]valPropCache
	propN     int
	patCache  [8]valPatCache
	patN      int
}

func (val *validator) pushPath(seg pathSeg) {
	if val.pathLen < len(val.pathBuf) {
		val.pathBuf[val.pathLen] = seg
	} else {
		val.pathExtra = append(val.pathExtra, seg)
	}
	val.pathLen++
}

func (val *validator) popPath() {
	val.pathLen--
	if val.pathLen >= len(val.pathBuf) {
		val.pathExtra = val.pathExtra[:len(val.pathExtra)-1]
	}
}

func (val *validator) propertyMap(s *Schema) map[string]*Schema {
	for i := range val.propN {
		if val.propCache[i].s == s {
			return val.propCache[i].m
		}
	}
	m := s.propertyMap()
	if val.propN < len(val.propCache) {
		val.propCache[val.propN] = valPropCache{s: s, m: m}
		val.propN++
	}
	return m
}

func (val *validator) compilePattern(pat string) (*regexp.Regexp, error) {
	for i := range val.patN {
		if val.patCache[i].pat == pat {
			return val.patCache[i].re, val.patCache[i].err
		}
	}
	re, err := compilePatternCached(pat)
	if val.patN < len(val.patCache) {
		val.patCache[val.patN] = valPatCache{pat: pat, re: re, err: err}
		val.patN++
	}
	return re, err
}

func (val *validator) formatPath() string {
	if val.pathLen == 0 {
		return ""
	}
	var sb strings.Builder
	writeSeg := func(seg pathSeg) {
		sb.WriteByte('/')
		if seg.isIdx {
			var numBuf [20]byte
			sb.Write(strconv.AppendInt(numBuf[:0], int64(seg.index), 10))
		} else {
			writeEscapedPointer(&sb, seg.key)
		}
	}
	inlineN := min(val.pathLen, len(val.pathBuf))
	for i := range inlineN {
		writeSeg(val.pathBuf[i])
	}
	for _, seg := range val.pathExtra {
		writeSeg(seg)
	}
	return sb.String()
}

func writeEscapedPointer(sb *strings.Builder, key string) {
	if !strings.ContainsAny(key, "~/") {
		sb.WriteString(key)
		return
	}
	for i := range len(key) {
		switch key[i] {
		case '~':
			sb.WriteString("~0")
		case '/':
			sb.WriteString("~1")
		default:
			sb.WriteByte(key[i])
		}
	}
}

func (val *validator) fail(format string, args ...any) {
	if val.probeOnly {
		val.failed = true
		return
	}
	val.issues = append(val.issues, Issue{Path: val.formatPath(), Message: fmt.Sprintf(format, args...)})
}

func (val *validator) resolve(ref string) (*Schema, bool) {
	if ref == "#" {
		return val.root, true
	}
	name, ok := strings.CutPrefix(ref, "#/definitions/")
	if !ok {
		return nil, false
	}
	def, ok := val.root.Definitions[name]
	return def, ok
}

func (val *validator) check(s *Schema, v any, depth int) {
	if s == nil || (val.probeOnly && val.failed) {
		return
	}
	if depth > maxDepth {
		val.fail("nested more than %d deep", maxDepth)
		return
	}
	if b, ok := s.Boolean(); ok {
		if !b {
			val.fail("no value is allowed here")
		}
		return
	}
	if s.Ref != "" {
		target, ok := val.resolve(s.Ref)
		if !ok {
			val.fail("schema $ref %q does not resolve", s.Ref)
			return
		}
		val.check(target, v, depth+1)
		return
	}
	for _, sub := range s.AllOf {
		val.check(sub, v, depth+1)
		if val.probeOnly && val.failed {
			return
		}
	}
	if len(s.OneOf) > 0 {
		matches := 0
		prevProbe, prevFailed := val.probeOnly, val.failed
		val.probeOnly = true
		for _, sub := range s.OneOf {
			val.failed = false
			val.check(sub, v, depth+1)
			if !val.failed {
				matches++
			}
		}
		val.probeOnly, val.failed = prevProbe, prevFailed
		if matches != 1 {
			val.fail("matches %d of the oneOf schemas, want exactly 1", matches)
			if val.probeOnly {
				return
			}
		}
	}
	if num, isNum := number(v); isNum {
		if len(s.Types) > 0 {
			matched := false
			for _, t := range s.Types {
				if hasNumberType(num, t) {
					matched = true
					break
				}
			}
			if !matched {
				if val.probeOnly {
					val.failed = true
				} else {
					val.fail("want %s, got %s", joinTypes(s.Types), typeOfNumber(num))
				}
				return
			}
		}
		if s.Const != nil && !equalNumber(num, s.Const) {
			if val.probeOnly {
				val.failed = true
				return
			}
			val.fail("%s is not the allowed value %s", formatNumber(num), describe(s.Const))
		}
		if len(s.Enum) > 0 {
			matched := false
			for _, e := range s.Enum {
				if equalNumber(num, e) {
					matched = true
					break
				}
			}
			if !matched {
				if val.probeOnly {
					val.failed = true
					return
				}
				allowed := make([]string, len(s.Enum))
				for i, e := range s.Enum {
					allowed[i] = describe(e)
				}
				val.fail("%s is not one of %s", formatNumber(num), strings.Join(allowed, ", "))
			}
		}
		val.checkNumber(s, num)
		return
	}
	v = normalizeNonNumber(v)
	if len(s.Types) > 0 {
		matched := false
		for _, t := range s.Types {
			if hasType(v, t) {
				matched = true
				break
			}
		}
		if !matched {
			if val.probeOnly {
				val.failed = true
			} else {
				val.fail("want %s, got %s", joinTypes(s.Types), typeOf(v))
			}
			return
		}
	}
	if s.Const != nil && !equal(v, s.Const) {
		if val.probeOnly {
			val.failed = true
			return
		}
		val.fail("%s is not the allowed value %s", describe(v), describe(s.Const))
	}
	if len(s.Enum) > 0 {
		matched := false
		for _, e := range s.Enum {
			if equal(v, e) {
				matched = true
				break
			}
		}
		if !matched {
			if val.probeOnly {
				val.failed = true
				return
			}
			allowed := make([]string, len(s.Enum))
			for i, e := range s.Enum {
				allowed[i] = describe(e)
			}
			val.fail("%s is not one of %s", describe(v), strings.Join(allowed, ", "))
		}
	}
	switch v := v.(type) {
	case string:
		if s.MinLength != nil {
			minLen := *s.MinLength
			tooShort := false
			if minLen == 1 {
				tooShort = len(v) == 0
			} else if minLen > 1 {
				tooShort = len(v) < minLen || utf8.RuneCountInString(v) < minLen
			}
			if tooShort {
				val.fail("string is shorter than %d characters", minLen)
				if val.probeOnly {
					return
				}
			}
		}
		if s.Pattern != "" {
			re, err := val.compilePattern(s.Pattern)
			if err != nil {
				val.fail("invalid schema pattern %q: %v", s.Pattern, err)
			} else if !re.MatchString(v) {
				val.fail("string %q does not match pattern %q", v, s.Pattern)
			}
		}
	case []any:
		if s.MinItems != nil && len(v) < *s.MinItems {
			val.fail("array has %d items, want at least %d", len(v), *s.MinItems)
			if val.probeOnly {
				return
			}
		}
		if s.MaxItems != nil && len(v) > *s.MaxItems {
			val.fail("array has %d items, want at most %d", len(v), *s.MaxItems)
			if val.probeOnly {
				return
			}
		}
		if s.Items != nil {
			if val.probeOnly {
				for _, item := range v {
					val.check(s.Items, item, depth+1)
					if val.failed {
						return
					}
				}
			} else {
				for i, item := range v {
					val.pushPath(pathSeg{index: i, isIdx: true})
					val.check(s.Items, item, depth+1)
					val.popPath()
				}
			}
		}
	case map[string]any:
		val.checkObject(s, v, depth)
	}
}

func (val *validator) checkNumber(s *Schema, n float64) {
	if s.Minimum != nil && n < *s.Minimum {
		if val.probeOnly {
			val.failed = true
			return
		}
		val.fail("%s is less than the minimum %s", formatNumber(n), formatNumber(*s.Minimum))
	}
	if s.ExclusiveMinimum != nil && n <= *s.ExclusiveMinimum {
		if val.probeOnly {
			val.failed = true
			return
		}
		val.fail("%s is not greater than %s", formatNumber(n), formatNumber(*s.ExclusiveMinimum))
	}
	if s.Maximum != nil && n > *s.Maximum {
		if val.probeOnly {
			val.failed = true
			return
		}
		val.fail("%s is greater than the maximum %s", formatNumber(n), formatNumber(*s.Maximum))
	}
	if s.ExclusiveMaximum != nil && n >= *s.ExclusiveMaximum {
		if val.probeOnly {
			val.failed = true
			return
		}
		val.fail("%s is not less than %s", formatNumber(n), formatNumber(*s.ExclusiveMaximum))
	}
}

func (val *validator) checkObject(s *Schema, m map[string]any, depth int) {
	for _, name := range s.Required {
		if _, ok := m[name]; !ok {
			val.fail("missing required key %q", name)
			if val.probeOnly {
				return
			}
		}
	}
	if len(m) == 0 {
		return
	}
	var propMap map[string]*Schema
	if len(s.Properties) > 4 {
		propMap = val.propertyMap(s)
	}
	if val.probeOnly {
		for k, mv := range m {
			val.checkObjectKey(s, propMap, k, mv, depth)
			if val.failed {
				return
			}
		}
		return
	}
	startIssues := len(val.issues)
	var firstKey string
	var firstStart, firstEnd int
	type keySpan struct {
		key   string
		start int
		end   int
	}
	var multi []keySpan
	for k, mv := range m {
		before := len(val.issues)
		val.pushPath(pathSeg{key: k})
		val.checkObjectKey(s, propMap, k, mv, depth)
		val.popPath()
		after := len(val.issues)
		if after > before {
			if firstEnd == 0 {
				firstKey, firstStart, firstEnd = k, before, after
			} else {
				if multi == nil {
					multi = []keySpan{{key: firstKey, start: firstStart, end: firstEnd}}
				}
				multi = append(multi, keySpan{key: k, start: before, end: after})
			}
		}
	}
	if len(multi) > 1 {
		slices.SortFunc(multi, func(a, b keySpan) int {
			return cmp.Compare(a.key, b.key)
		})
		reordered := make([]Issue, 0, len(val.issues)-startIssues)
		for _, sp := range multi {
			reordered = append(reordered, val.issues[sp.start:sp.end]...)
		}
		copy(val.issues[startIssues:], reordered)
	}
}

func (val *validator) checkObjectKey(s *Schema, propMap map[string]*Schema, k string, mv any, depth int) {
	var ps *Schema
	if propMap != nil {
		ps = propMap[k]
	} else {
		for _, p := range s.Properties {
			if p.Name == k {
				ps = p.Schema
				break
			}
		}
	}
	if ps != nil {
		val.check(ps, mv, depth+1)
		return
	}
	if s.AdditionalProperties == nil {
		return
	}
	if b, ok := s.AdditionalProperties.Boolean(); ok && !b {
		if val.probeOnly {
			val.failed = true
			return
		}
		if len(s.Properties) == 0 {
			val.fail("unknown key %q: this object takes no keys", k)
		} else {
			names := make([]string, len(s.Properties))
			for i, p := range s.Properties {
				names[i] = p.Name
			}
			val.fail("unknown key %q (known keys: %s)", k, strings.Join(names, ", "))
		}
		return
	}
	val.check(s.AdditionalProperties, mv, depth+1)
}

// normalizeNonNumber normalizes a non-numeric value into nil, bool, string, []any, or map[string]any.
func normalizeNonNumber(v any) any {
	switch v.(type) {
	case nil, bool, string, []any, map[string]any:
		return v
	}
	rv := reflect.ValueOf(v)
	switch rv.Kind() {
	case reflect.Slice, reflect.Array:
		out := make([]any, rv.Len())
		for i := range out {
			out[i] = rv.Index(i).Interface()
		}
		return out
	case reflect.Map:
		if rv.Type().Key().Kind() != reflect.String && rv.Type().Key().Kind() != reflect.Interface {
			return v
		}
		out := make(map[string]any, rv.Len())
		iter := rv.MapRange()
		for iter.Next() {
			out[keyString(iter.Key().Interface())] = iter.Value().Interface()
		}
		return out
	case reflect.String:
		return rv.String()
	case reflect.Bool:
		return rv.Bool()
	}
	return v
}

func hasNumberType(f float64, t Type) bool {
	switch t {
	case TypeNumber:
		return !math.IsNaN(f) && !math.IsInf(f, 0)
	case TypeInteger:
		return !math.IsInf(f, 0) && f == math.Trunc(f)
	}
	return false
}

func typeOfNumber(v float64) string {
	switch {
	case math.IsNaN(v) || math.IsInf(v, 0):
		return formatNumber(v) + ", which is not a finite number"
	case v == math.Trunc(v):
		return "the integer " + formatNumber(v)
	default:
		return "the number " + formatNumber(v)
	}
}

func equalNumber(n float64, want any) bool {
	w, ok := number(want)
	return ok && n == w
}

// normalize turns every Go number into float64 (the keywords Validate checks need no more precision than that) and other maps, slices, strings and booleans into the map[string]any, []any, string and bool forms.
func normalize(v any) any {
	if f, ok := number(v); ok {
		return f
	}
	return normalizeNonNumber(v)
}

// number reports v as a float64 when it is any Go number.
func number(v any) (float64, bool) {
	switch v := v.(type) {
	case float64:
		return v, true
	case int:
		return float64(v), true
	case int64:
		return float64(v), true
	case int32:
		return float64(v), true
	case int16:
		return float64(v), true
	case int8:
		return float64(v), true
	case uint:
		return float64(v), true
	case uint64:
		return float64(v), true
	case uint32:
		return float64(v), true
	case uint16:
		return float64(v), true
	case uint8:
		return float64(v), true
	case uintptr:
		return float64(v), true
	case float32:
		return float64(v), true
	case nil, bool, string, []any, map[string]any:
		return 0, false
	}
	rv := reflect.ValueOf(v)
	switch rv.Kind() {
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return float64(rv.Int()), true
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
		return float64(rv.Uint()), true
	case reflect.Float32, reflect.Float64:
		return rv.Float(), true
	}
	return 0, false
}

func hasType(v any, t Type) bool {
	switch t {
	case TypeNull:
		return v == nil
	case TypeBoolean:
		_, ok := v.(bool)
		return ok
	case TypeString:
		_, ok := v.(string)
		return ok
	case TypeNumber:
		f, ok := v.(float64)
		return ok && !math.IsNaN(f) && !math.IsInf(f, 0)
	case TypeInteger:
		f, ok := v.(float64)
		return ok && !math.IsInf(f, 0) && f == math.Trunc(f)
	case TypeArray:
		_, ok := v.([]any)
		return ok
	case TypeObject:
		_, ok := v.(map[string]any)
		return ok
	}
	return false
}

// typeOf names a normalized value's JSON type, with the value itself for a scalar.
func typeOf(v any) string {
	switch v := v.(type) {
	case nil:
		return "null"
	case bool:
		return "the boolean " + strconv.FormatBool(v)
	case string:
		return "the string " + strconv.Quote(v)
	case float64:
		switch {
		case math.IsNaN(v) || math.IsInf(v, 0):
			return formatNumber(v) + ", which is not a finite number"
		case v == math.Trunc(v):
			return "the integer " + formatNumber(v)
		default:
			return "the number " + formatNumber(v)
		}
	case []any:
		return "an array"
	case map[string]any:
		return "an object"
	}
	return fmt.Sprintf("a %T", v)
}

func joinTypes(types []Type) string {
	parts := make([]string, len(types))
	for i, t := range types {
		parts[i] = string(t)
	}
	return strings.Join(parts, " or ")
}

func describe(v any) string {
	if f, ok := number(v); ok {
		return formatNumber(f)
	}
	switch v := v.(type) {
	case nil:
		return "null"
	case string:
		return strconv.Quote(v)
	case bool:
		return strconv.FormatBool(v)
	case []any:
		return "the array"
	case map[string]any:
		return "the object"
	}
	return "the value"
}

// formatNumber writes an integral number below 1e21 in full, as encoding/json does, so a bound such as 4294967295 reads as written rather than as 4.294967295e+09.
func formatNumber(f float64) string {
	if f == math.Trunc(f) && math.Abs(f) < 1e21 {
		return strconv.FormatFloat(f, 'f', -1, 64)
	}
	return strconv.FormatFloat(f, 'g', -1, 64)
}

// equal compares a value with a const or enum entry, treating numbers of different Go types as equal when their values are.
func equal(v, want any) bool {
	v, want = normalize(v), normalize(want)
	switch w := want.(type) {
	case []any:
		got, ok := v.([]any)
		if !ok || len(got) != len(w) {
			return false
		}
		for i := range w {
			if !equal(got[i], w[i]) {
				return false
			}
		}
		return true
	case map[string]any:
		got, ok := v.(map[string]any)
		if !ok || len(got) != len(w) {
			return false
		}
		for k, wv := range w {
			gv, ok := got[k]
			if !ok || !equal(gv, wv) {
				return false
			}
		}
		return true
	}
	return v == want
}
