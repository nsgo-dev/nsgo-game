package modsurface

import (
	"fmt"
	"reflect"
	"strings"
)

const gameModule = "game"

// HostCapability defines a host-owned capability that mods can request in mod.yaml
// and that gates host-registered TSX modules or individual host module functions.
type HostCapability struct {
	// Name is the canonical capability name in "<namespace>.<name>" form,
	// using dot-separated lower camel case segments (such as "inventory.read").
	Name string `yaml:"name" json:"name" schema:"required,minLength=1"`
	// Doc describes what the capability permits, for display in player permission prompts.
	Doc string `yaml:"doc,omitempty" json:"doc,omitempty"`
}

// ModModule defines a host-registered TSX module importable by mods that hold its capability.
type ModModule struct {
	// Name is the JS/TS import specifier, such as "mygame/inventory".
	// It must not be "game" or use NSGo's reserved "nsgo" prefix.
	Name string
	// Funcs maps exported JS function names to Go functions, as tsx.RegisterFunctions takes them.
	// Functions receive the calling mod's *core.Scope as their first parameter (or after context.Context for async functions) and can look up the calling mod with modding.Caller.
	Funcs map[string]any
	// Capability is the declared host capability required to import this module, such as "inventory.read".
	// Either Capability or Capabilities must be set.
	Capability string
	// Capabilities is an optional list of declared host capabilities for modules whose exports span multiple permissions.
	// When set (with Capability empty), a mod may import the module when it holds at least one listed capability, and individual functions enforce their specific permission via ModAPI.RequireHost.
	Capabilities []string
	// Doc optionally describes this module for generated TypeScript declarations and host UIs.
	Doc string
}

// EventSpec describes one named event exposed by the host game.
type EventSpec struct {
	Name    string      `yaml:"name" json:"name" schema:"required,minLength=1"`
	Doc     string      `yaml:"doc,omitempty" json:"doc,omitempty"`
	Payload []FieldSpec `yaml:"payload,omitempty" json:"payload,omitempty"`
}

// FieldSpec describes one typed field on an event payload or prefab props object.
type FieldSpec struct {
	Name     string `yaml:"name" json:"name" schema:"required,minLength=1"`
	Type     string `yaml:"type" json:"type" schema:"required,minLength=1"`
	Optional bool   `yaml:"optional,omitempty" json:"optional,omitempty"`
	Doc      string `yaml:"doc,omitempty" json:"doc,omitempty"`
}

// PrefabSpec describes one entity prefab spawnable via game.spawn.
type PrefabSpec struct {
	Name  string      `yaml:"name" json:"name" schema:"required,minLength=1"`
	Doc   string      `yaml:"doc,omitempty" json:"doc,omitempty"`
	Props []FieldSpec `yaml:"props,omitempty" json:"props,omitempty"`
}

// StateKeySpec describes one key exposed through game.getState and optionally game.setState.
type StateKeySpec struct {
	Key      string `yaml:"key" json:"key" schema:"required,minLength=1"`
	Type     string `yaml:"type" json:"type" schema:"required,minLength=1"`
	Writable bool   `yaml:"writable,omitempty" json:"writable,omitempty"`
	Default  any    `yaml:"default,omitempty" json:"default,omitempty"`
	Doc      string `yaml:"doc,omitempty" json:"doc,omitempty"`
}

// Names holds the capability, module, event, prefab, and state key identifiers
// already declared on a modding surface.
type Names struct {
	HostCapabilities []string
	// Modules lists the modules that already have a live Go binding; a module the surface only summarizes declaratively is absent, so a contributed [ModModule] can supply its binding.
	Modules []string
	Events  []string
	Prefabs []string
	State   []string
}

// Contributions bundles declarative modding entries contributed to a host modding surface.
type Contributions struct {
	HostCapabilities []HostCapability
	HostModules      []ModModule
	Events           []EventSpec
	Prefabs          []PrefabSpec
	State            []StateKeySpec
}

// Empty reports whether c contains no modding contributions.
func (c Contributions) Empty() bool {
	return len(c.HostCapabilities) == 0 &&
		len(c.HostModules) == 0 &&
		len(c.Events) == 0 &&
		len(c.Prefabs) == 0 &&
		len(c.State) == 0
}

// ValidHostCapability reports whether name is a valid host-defined dotted capability name:
// at least two dot-separated segments, each starting with a lower-case ASCII letter followed
// by ASCII letters or digits (such as "inventory.read" or "editor.contextAction"), up to 128 bytes.
func ValidHostCapability(name string) bool {
	if len(name) == 0 || len(name) > 128 || !strings.Contains(name, ".") {
		return false
	}
	for seg := range strings.SplitSeq(name, ".") {
		if len(seg) == 0 {
			return false
		}
		if seg[0] < 'a' || seg[0] > 'z' {
			return false
		}
		for i := 1; i < len(seg); i++ {
			c := seg[i]
			isLower := c >= 'a' && c <= 'z'
			isUpper := c >= 'A' && c <= 'Z'
			isDigit := c >= '0' && c <= '9'
			if !isLower && !isUpper && !isDigit {
				return false
			}
		}
	}
	return true
}

// ValidateModuleName checks that name is a valid host TSX module import specifier.
func ValidateModuleName(name string) error {
	if name == "" || strings.TrimSpace(name) != name {
		return fmt.Errorf("modding: invalid host module name %q", name)
	}
	if name == gameModule {
		return fmt.Errorf("modding: host module name %q collides with built-in %q module", name, gameModule)
	}
	if name == "nsgo" || strings.HasPrefix(name, "nsgo/") || strings.HasPrefix(name, "nsgo:") {
		return fmt.Errorf("modding: host module name %q uses reserved nsgo prefix", name)
	}
	if strings.Contains(name, "\\") || strings.HasPrefix(name, "/") || strings.HasSuffix(name, "/") {
		return fmt.Errorf("modding: invalid host module name %q", name)
	}
	for _, r := range name {
		if r <= 0x20 || r == 0x7f {
			return fmt.Errorf("modding: invalid host module name %q", name)
		}
	}
	for seg := range strings.SplitSeq(name, "/") {
		if seg == "" || seg == "." || seg == ".." {
			return fmt.Errorf("modding: invalid host module name %q", name)
		}
	}
	return nil
}

// ValidateFields checks that every field has a non-empty unique name and a non-empty single-line TypeScript type.
func ValidateFields(fields []FieldSpec) error {
	seen := make(map[string]struct{}, len(fields))
	for _, f := range fields {
		if strings.TrimSpace(f.Name) == "" {
			return fmt.Errorf("modding: field name is required")
		}
		if _, dup := seen[f.Name]; dup {
			return fmt.Errorf("modding: duplicate field %q", f.Name)
		}
		seen[f.Name] = struct{}{}
		if strings.TrimSpace(f.Type) == "" {
			return fmt.Errorf("modding: field %q type is required", f.Name)
		}
		if strings.ContainsAny(f.Type, "\r\n") {
			return fmt.Errorf("modding: field %q type cannot contain newlines", f.Name)
		}
	}
	return nil
}

// ValidateModModule checks the structural validity of mod (module name, exported Go functions,
// and capability syntax) without checking whether its capabilities are declared on a specific surface.
func ValidateModModule(mod ModModule) error {
	if err := ValidateModuleName(mod.Name); err != nil {
		return err
	}
	if len(mod.Funcs) == 0 {
		return fmt.Errorf("modding: host module %q must define at least one function", mod.Name)
	}
	for fnName, fn := range mod.Funcs {
		if fnName == "" || strings.TrimSpace(fnName) != fnName {
			return fmt.Errorf("modding: host module %q has invalid export name %q", mod.Name, fnName)
		}
		ft := reflect.TypeOf(fn)
		if ft == nil || ft.Kind() != reflect.Func {
			return fmt.Errorf("modding: host module %q export %q is not a function", mod.Name, fnName)
		}
		if reflect.ValueOf(fn).IsNil() {
			return fmt.Errorf("modding: host module %q export %q is a nil function", mod.Name, fnName)
		}
	}
	switch {
	case mod.Capability != "" && len(mod.Capabilities) > 0:
		return fmt.Errorf("modding: host module %q must set either Capability or Capabilities, not both", mod.Name)
	case mod.Capability != "":
		if !ValidHostCapability(mod.Capability) {
			return fmt.Errorf("modding: host module %q has invalid capability %q", mod.Name, mod.Capability)
		}
	case len(mod.Capabilities) > 0:
		seen := make(map[string]struct{}, len(mod.Capabilities))
		for _, c := range mod.Capabilities {
			if !ValidHostCapability(c) {
				return fmt.Errorf("modding: host module %q has invalid capability %q", mod.Name, c)
			}
			if _, dup := seen[c]; dup {
				return fmt.Errorf("modding: host module %q lists capability %q twice", mod.Name, c)
			}
			seen[c] = struct{}{}
		}
	default:
		return fmt.Errorf("modding: host module %q must declare a required capability", mod.Name)
	}
	return nil
}

// ValidateEventSpec checks that ev has a non-empty name and valid payload fields.
func ValidateEventSpec(ev EventSpec) error {
	if strings.TrimSpace(ev.Name) == "" {
		return fmt.Errorf("modding: event name is required")
	}
	if err := ValidateFields(ev.Payload); err != nil {
		return fmt.Errorf("event %q payload: %w", ev.Name, err)
	}
	return nil
}

// ValidatePrefabSpec checks that pf has a non-empty name and valid prop fields.
func ValidatePrefabSpec(pf PrefabSpec) error {
	if strings.TrimSpace(pf.Name) == "" {
		return fmt.Errorf("modding: prefab name is required")
	}
	if err := ValidateFields(pf.Props); err != nil {
		return fmt.Errorf("prefab %q props: %w", pf.Name, err)
	}
	return nil
}

// ValidateStateKeySpec checks that st has a non-empty key and a non-empty single-line TypeScript type.
func ValidateStateKeySpec(st StateKeySpec) error {
	if strings.TrimSpace(st.Key) == "" {
		return fmt.Errorf("modding: state key is required")
	}
	if strings.TrimSpace(st.Type) == "" {
		return fmt.Errorf("modding: state key %q type is required", st.Key)
	}
	if strings.ContainsAny(st.Type, "\r\n") {
		return fmt.Errorf("modding: state key %q type cannot contain newlines", st.Key)
	}
	return nil
}
