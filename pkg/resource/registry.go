package resource

import (
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strings"
	"sync"
)

// KindSpec describes a plugin-registered resource kind that [New], [Parse] and [Library] can load alongside the built-in kinds.
type KindSpec struct {
	// Kind is the namespaced resource type written in the header's type field, in "<plugin>.<name>" form such as "dialoguekit.graph".
	Kind Kind
	// New returns a non-nil pointer to a struct embedding [Header] with `yaml:",inline"`, initialized with h.
	New func(h Header) Resource
}

type registeredKind struct {
	spec KindSpec
	typ  reflect.Type
}

var (
	kindRegistryMu sync.RWMutex
	kindRegistry   = map[Kind]registeredKind{}
)

var builtinKinds = []Kind{
	KindMaterial,
	KindCurve,
	KindGradient,
	KindAnimation,
	KindTheme,
	KindBusLayout,
	KindPhysicsMaterial,
	KindAnimGraph,
	KindSound,
	KindMusic,
	KindLabelStyle,
	KindSoundBlend,
}

func isBuiltinKind(kind Kind) bool {
	return slices.Contains(builtinKinds, kind)
}

// ValidateKindSpec checks that spec declares a valid namespaced plugin resource kind and constructor without registering it.
func ValidateKindSpec(spec KindSpec) error {
	_, err := validateKindSpec(spec)
	return err
}

func validateKindSpec(spec KindSpec) (reflect.Type, error) {
	if isBuiltinKind(spec.Kind) {
		return nil, fmt.Errorf("resource: kind %q is built-in and cannot be overridden", spec.Kind)
	}
	prefix, local, ok := strings.Cut(string(spec.Kind), ".")
	if !ok {
		return nil, fmt.Errorf("resource: kind %q must be namespaced as <plugin>.<name>", spec.Kind)
	}
	if !isValidPluginPrefix(prefix) {
		return nil, fmt.Errorf("resource: kind %q has invalid plugin prefix %q (must be 1 to 64 lower-case letters, digits and '-', starting with a letter or digit)", spec.Kind, prefix)
	}
	if !isValidLocalName(local) {
		return nil, fmt.Errorf("resource: kind %q has invalid local name %q", spec.Kind, local)
	}
	if spec.New == nil {
		return nil, fmt.Errorf("resource: kind %q constructor must not be nil", spec.Kind)
	}
	sample := spec.New(NewHeader(spec.Kind))
	if sample == nil {
		return nil, fmt.Errorf("resource: kind %q constructor returned nil", spec.Kind)
	}
	rv := reflect.ValueOf(sample)
	if rv.Kind() != reflect.Pointer || rv.IsNil() || rv.Elem().Kind() != reflect.Struct {
		return nil, fmt.Errorf("resource: kind %q constructor must return a non-nil pointer to a struct, got %T", spec.Kind, sample)
	}
	if sample.header() == nil {
		return nil, fmt.Errorf("resource: kind %q constructor returned a resource with a nil Header", spec.Kind)
	}
	if got := sample.Kind(); got != spec.Kind {
		return nil, fmt.Errorf("resource: kind %q constructor returned resource with Kind() = %q", spec.Kind, got)
	}
	return rv.Type(), nil
}

// RegisterKind registers a plugin-provided resource kind for [New], [Parse], [ParseAs] and [Library].
// Built-in kinds cannot be overridden, spec.Kind must be namespaced as "<plugin>.<name>" (such as "dialoguekit.graph"), and registering the same kind twice fails.
func RegisterKind(spec KindSpec) error {
	typ, err := validateKindSpec(spec)
	if err != nil {
		return err
	}
	kindRegistryMu.Lock()
	defer kindRegistryMu.Unlock()
	if _, exists := kindRegistry[spec.Kind]; exists {
		return fmt.Errorf("resource: kind %q is already registered", spec.Kind)
	}
	kindRegistry[spec.Kind] = registeredKind{spec: spec, typ: typ}
	return nil
}

// LookupKind returns the registered [KindSpec] for kind, if any.
func LookupKind(kind Kind) (KindSpec, bool) {
	kindRegistryMu.RLock()
	defer kindRegistryMu.RUnlock()
	entry, ok := kindRegistry[kind]
	return entry.spec, ok
}

func registeredKindsSorted() []Kind {
	kindRegistryMu.RLock()
	defer kindRegistryMu.RUnlock()
	if len(kindRegistry) == 0 {
		return nil
	}
	return slices.Sorted(maps.Keys(kindRegistry))
}

func kindForType(t reflect.Type) Kind {
	if t == nil {
		return ""
	}
	kindRegistryMu.RLock()
	defer kindRegistryMu.RUnlock()
	var match Kind
	for k, entry := range kindRegistry {
		if entry.typ == t && (match == "" || k < match) {
			match = k
		}
	}
	return match
}

func pluginPrefixOf(kind Kind) (string, bool) {
	prefix, local, ok := strings.Cut(string(kind), ".")
	if !ok || !isValidPluginPrefix(prefix) || local == "" {
		return "", false
	}
	return prefix, true
}

func isValidPluginPrefix(prefix string) bool {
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
