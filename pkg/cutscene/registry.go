package cutscene

import (
	"fmt"
	"maps"
	"math"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"go.yaml.in/yaml/v3"
)

// TrackEvaluator evaluates a single clip on a game-registered custom timeline track.
//
// TimelinePlayer calls Evaluate during Update and Seek whenever the clip is active, passing
// the clip-local elapsed time t in [0, clip.Duration] and a blend weight in [0, 1] shaped by
// the clip's easeIn, easeOut and easing.
type TrackEvaluator interface {
	Evaluate(t time.Duration, weight float64)
}

// TrackEvaluatorFunc adapts a function into a TrackEvaluator.
type TrackEvaluatorFunc func(t time.Duration, weight float64)

// Evaluate calls f(t, weight).
func (f TrackEvaluatorFunc) Evaluate(t time.Duration, weight float64) { f(t, weight) }

// TrackResetter may optionally be implemented by a TrackEvaluator to restore state when
// playback leaves the clip (unless the clip sets hold: true) or when TimelinePlayer.Reset runs.
type TrackResetter interface {
	Reset()
}

// TrackClipContext passes the enclosing track, the clip (with a defensive copy of Custom) and
// the optional TimelineTarget to a registered track kind's factory.
type TrackClipContext struct {
	// Track is the enclosing custom track definition.
	Track Track
	// Clip is the clip being validated or instantiated for playback.
	Clip Clip
	// Target is the live TimelineTarget when NewTimelinePlayer constructs an evaluator,
	// or nil when Parse or Validate validates the clip's custom fields at load time.
	Target *TimelineTarget
}

// TrackKindSpec describes a game- or plugin-registered custom timeline track kind.
type TrackKindSpec struct {
	// Kind is the namespaced track kind written in YAML, in "<namespace>.<name>" form such as "mygame.lights".
	Kind TrackKind
	// Label is an optional human-readable display name shown in tools such as the editor timeline.
	Label string
	// RequiresTarget, when true, requires tracks of this kind to name a non-empty Target scene object ID.
	RequiresTarget bool
	// AllowOverlap, when true, allows clips on tracks of this kind to overlap in time.
	AllowOverlap bool
	// New validates ctx.Clip.Custom and returns a non-nil TrackEvaluator for the clip.
	// It is called both during Parse/Validate (with ctx.Target == nil) and during NewTimelinePlayer
	// (with ctx.Target != nil). Returning a *loaderr.Error with Field set attaches the error under
	// tracks[i].clips[j].custom.<field>.
	New func(ctx TrackClipContext) (TrackEvaluator, error)
}

var (
	trackKindMu       sync.RWMutex
	trackKindRegistry = map[TrackKind]TrackKindSpec{}
)

var builtinTrackKinds = []TrackKind{
	TrackCamera,
	TrackActor,
	TrackDialogue,
	TrackSound,
	TrackMusic,
	TrackSignal,
	TrackActivation,
	TrackAnimation,
	TrackControl,
	TrackIK,
	TrackAim,
	TrackSplineIK,
	TrackRagdoll,
	TrackCopy,
	TrackDriver,
	TrackParent,
	TrackSpring,
	TrackSimulation,
	TrackStretch,
}

// IsBuiltinTrackKind reports whether kind is one of the built-in timeline track kinds.
func IsBuiltinTrackKind(kind TrackKind) bool {
	return slices.Contains(builtinTrackKinds, kind)
}

// ValidateTrackKindSpec checks that spec declares a valid namespaced custom track kind and factory without registering it.
func ValidateTrackKindSpec(spec TrackKindSpec) error {
	if IsBuiltinTrackKind(spec.Kind) {
		return fmt.Errorf("cutscene: track kind %q is built-in and cannot be overridden", spec.Kind)
	}
	prefix, local, ok := strings.Cut(string(spec.Kind), ".")
	if !ok {
		return fmt.Errorf("cutscene: track kind %q must be namespaced as <namespace>.<name>", spec.Kind)
	}
	if !isValidNamespacePrefix(prefix) {
		return fmt.Errorf("cutscene: track kind %q has invalid namespace %q (must be 1 to 64 lower-case letters, digits and '-', starting with a letter or digit)", spec.Kind, prefix)
	}
	if !isValidLocalName(local) {
		return fmt.Errorf("cutscene: track kind %q has invalid local name %q", spec.Kind, local)
	}
	if spec.New == nil {
		return fmt.Errorf("cutscene: track kind %q factory New must not be nil", spec.Kind)
	}
	return nil
}

// RegisterTrackKind registers a game- or plugin-provided timeline track kind.
//
// Built-in track kinds cannot be overridden, spec.Kind must be namespaced as "<namespace>.<name>"
// (such as "mygame.lights"), and registering the same kind twice fails.
func RegisterTrackKind(spec TrackKindSpec) error {
	if err := ValidateTrackKindSpec(spec); err != nil {
		return err
	}
	trackKindMu.Lock()
	defer trackKindMu.Unlock()
	if _, exists := trackKindRegistry[spec.Kind]; exists {
		return fmt.Errorf("cutscene: track kind %q is already registered", spec.Kind)
	}
	trackKindRegistry[spec.Kind] = spec
	return nil
}

// LookupTrackKind returns the registered TrackKindSpec for kind, if any.
func LookupTrackKind(kind TrackKind) (TrackKindSpec, bool) {
	trackKindMu.RLock()
	defer trackKindMu.RUnlock()
	spec, ok := trackKindRegistry[kind]
	return spec, ok
}

// TrackKinds returns every timeline track kind this package accepts: the built-in kinds in a
// fixed order followed by any game-registered kinds in sorted order.
func TrackKinds() []TrackKind {
	trackKindMu.RLock()
	extra := slices.Sorted(maps.Keys(trackKindRegistry))
	trackKindMu.RUnlock()
	out := make([]TrackKind, 0, len(builtinTrackKinds)+len(extra))
	out = append(out, builtinTrackKinds...)
	out = append(out, extra...)
	return out
}

func namespacePrefixOf(kind TrackKind) (string, bool) {
	prefix, local, ok := strings.Cut(string(kind), ".")
	if !ok || !isValidNamespacePrefix(prefix) || !isValidLocalName(local) {
		return "", false
	}
	return prefix, true
}

func isValidNamespacePrefix(prefix string) bool {
	if prefix == "" || len(prefix) > 64 || prefix[0] == '-' {
		return false
	}
	for i := range len(prefix) {
		c := prefix[i]
		if (c < 'a' || c > 'z') && (c < '0' || c > '9') && c != '-' {
			return false
		}
	}
	return true
}

func isValidLocalName(local string) bool {
	if local == "" || len(local) > 64 {
		return false
	}
	for seg := range strings.SplitSeq(local, ".") {
		if seg == "" {
			return false
		}
		first := seg[0]
		if (first < 'a' || first > 'z') && (first < 'A' || first > 'Z') && (first < '0' || first > '9') {
			return false
		}
		for i := 1; i < len(seg); i++ {
			c := seg[i]
			if (c < 'a' || c > 'z') && (c < 'A' || c > 'Z') && (c < '0' || c > '9') && c != '_' && c != '-' {
				return false
			}
		}
	}
	return true
}

func cloneAnyMap(m map[string]any) map[string]any {
	if m == nil {
		return nil
	}
	out := make(map[string]any, len(m))
	for k, v := range m {
		out[k] = cloneAnyValue(v)
	}
	return out
}

func cloneAnyValue(v any) any {
	switch val := v.(type) {
	case map[string]any:
		return cloneAnyMap(val)
	case []any:
		out := make([]any, len(val))
		for i, item := range val {
			out[i] = cloneAnyValue(item)
		}
		return out
	default:
		return v
	}
}

func cloneClipForFactory(cl Clip) Clip {
	cp := cl
	if cl.Hold != nil {
		v := *cl.Hold
		cp.Hold = &v
	}
	cp.Custom = cloneAnyMap(cl.Custom)
	return cp
}

func unwrapYAMLDoc(n *yaml.Node) *yaml.Node {
	if n != nil && n.Kind == yaml.DocumentNode && len(n.Content) == 1 {
		return n.Content[0]
	}
	return n
}

func encodeSortedYAMLValue(v any) (*yaml.Node, error) {
	switch val := v.(type) {
	case map[string]any:
		m := &yaml.Node{Kind: yaml.MappingNode}
		for _, k := range slices.Sorted(maps.Keys(val)) {
			var kn yaml.Node
			if err := kn.Encode(k); err != nil {
				return nil, err
			}
			vn, err := encodeSortedYAMLValue(val[k])
			if err != nil {
				return nil, err
			}
			m.Content = append(m.Content, unwrapYAMLDoc(&kn), vn)
		}
		return m, nil
	case []any:
		s := &yaml.Node{Kind: yaml.SequenceNode}
		for _, item := range val {
			in, err := encodeSortedYAMLValue(item)
			if err != nil {
				return nil, err
			}
			s.Content = append(s.Content, in)
		}
		return s, nil
	default:
		var n yaml.Node
		if err := n.Encode(val); err != nil {
			return nil, err
		}
		return unwrapYAMLDoc(&n), nil
	}
}

func replaceMappingValue(m *yaml.Node, key string, val any) error {
	if m == nil || m.Kind != yaml.MappingNode {
		return nil
	}
	encoded, err := encodeSortedYAMLValue(val)
	if err != nil {
		return err
	}
	for i := 0; i+1 < len(m.Content); i += 2 {
		if m.Content[i].Value == key {
			m.Content[i+1] = encoded
			return nil
		}
	}
	return nil
}

func checkScalarMap(fieldPath, prefix string, m map[string]any) error {
	for _, k := range slices.Sorted(maps.Keys(m)) {
		v := m[k]
		kPath := loaderr.Join(fieldPath, k)
		switch x := v.(type) {
		case string, bool, int, int8, int16, int32, int64, uint, uint8, uint16, uint32, uint64:
		case float32:
			if math.IsNaN(float64(x)) || math.IsInf(float64(x), 0) {
				return loaderr.Errorf(kPath, "set the argument to a finite number", "%s: arg %q must be finite", prefix, k)
			}
		case float64:
			if math.IsNaN(x) || math.IsInf(x, 0) {
				return loaderr.Errorf(kPath, "set the argument to a finite number", "%s: arg %q must be finite", prefix, k)
			}
		default:
			return loaderr.Errorf(kPath, "set the argument to a string, finite number or boolean", "%s: arg %q must be a scalar, not %T", prefix, k, v)
		}
	}
	return nil
}

func checkCustomValueFinite(fieldPath, prefix string, v any, depth int) error {
	if depth > 64 {
		return loaderr.Errorf(fieldPath, "reduce nesting depth in custom fields", "%s: custom fields exceed maximum nesting depth", prefix)
	}
	switch x := v.(type) {
	case float32:
		if math.IsNaN(float64(x)) || math.IsInf(float64(x), 0) {
			return loaderr.Errorf(fieldPath, "set the custom field to a finite number", "%s: custom field must be finite", prefix)
		}
	case float64:
		if math.IsNaN(x) || math.IsInf(x, 0) {
			return loaderr.Errorf(fieldPath, "set the custom field to a finite number", "%s: custom field must be finite", prefix)
		}
	case map[string]any:
		for _, k := range slices.Sorted(maps.Keys(x)) {
			if err := checkCustomValueFinite(loaderr.Join(fieldPath, k), prefix, x[k], depth+1); err != nil {
				return err
			}
		}
	case []any:
		for i, item := range x {
			if err := checkCustomValueFinite(loaderr.Join(fieldPath, i), prefix, item, depth+1); err != nil {
				return err
			}
		}
	}
	return nil
}
