package gamewidget

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync"
)

// Bindings resolves named screen data paths without polling. Sources are read when a screen requests a value, and can be replaced atomically.
type Bindings struct {
	mu        sync.RWMutex
	values    map[string]any
	nextID    uint64
	listeners map[string]map[uint64]func(any)
}

// NewBindings creates an empty binding registry.
func NewBindings() *Bindings {
	return &Bindings{values: map[string]any{}, listeners: map[string]map[uint64]func(any){}}
}

// Set registers value at path and notifies subscribers after the value changes. When value is a function source registered through Func, subscribers receive the function's result rather than the function itself.
func (b *Bindings) Set(path string, value any) error {
	if err := checkBindingPath(path); err != nil {
		return err
	}
	b.mu.Lock()
	b.values[path] = value
	callbacks := make([]func(any), 0, len(b.listeners[path]))
	for _, callback := range b.listeners[path] {
		callbacks = append(callbacks, callback)
	}
	b.mu.Unlock()
	if len(callbacks) == 0 {
		return nil
	}
	if fn, ok := value.(func() any); ok {
		value = fn()
	}
	for _, callback := range callbacks {
		callback(value)
	}
	return nil
}

// Func registers a lazily evaluated function at path.
func (b *Bindings) Func(path string, fn func() any) error {
	if fn == nil {
		return errors.New("gameui: nil binding function")
	}
	return b.Set(path, fn)
}

// Get returns the value registered at path, evaluating function sources lazily.
func (b *Bindings) Get(path string) (any, bool) {
	b.mu.RLock()
	v, ok := b.values[path]
	b.mu.RUnlock()
	if !ok {
		return nil, false
	}
	if fn, ok := v.(func() any); ok {
		return fn(), true
	}
	return v, true
}

// Subscribe registers a callback for changes to path. The callback is invoked after each Set with the new value (a function source is evaluated first). The returned function removes the subscription and is safe to call more than once.
func (b *Bindings) Subscribe(path string, callback func(any)) (func(), error) {
	if err := checkBindingPath(path); err != nil {
		return nil, err
	}
	if callback == nil {
		return nil, errors.New("gameui: nil binding callback")
	}
	b.mu.Lock()
	b.nextID++
	id := b.nextID
	if b.listeners[path] == nil {
		b.listeners[path] = map[uint64]func(any){}
	}
	b.listeners[path][id] = callback
	b.mu.Unlock()
	var once sync.Once
	return func() {
		once.Do(func() {
			b.mu.Lock()
			delete(b.listeners[path], id)
			if len(b.listeners[path]) == 0 {
				delete(b.listeners, path)
			}
			b.mu.Unlock()
		})
	}, nil
}

// Has reports whether a source has been registered, including a function source whose value is computed lazily.
func (b *Bindings) Has(path string) bool {
	b.mu.RLock()
	_, ok := b.values[path]
	b.mu.RUnlock()
	return ok
}

func checkBindingPath(path string) error {
	if path == "" {
		return errors.New("gameui: empty binding path")
	}
	if !validBindingPath(path) {
		return fmt.Errorf("gameui: invalid binding path %q: use dot-separated non-empty segments without surrounding spaces", path)
	}
	return nil
}

func validBindingPath(path string) bool {
	if path == "" || strings.TrimSpace(path) != path {
		return false
	}
	for _, part := range strings.Split(path, ".") {
		if part == "" || strings.TrimSpace(part) != part {
			return false
		}
	}
	return true
}

// ValidateBindings checks every declarative screen binding against a registry. It reports the node and property so game check can point at the authored source of an invalid binding.
func ValidateBindings(doc *ScreenDoc, bindings *Bindings) error {
	if doc == nil {
		return errors.New("gameui: nil screen document")
	}
	if bindings == nil {
		return errors.New("gameui: nil bindings registry")
	}
	var visit func([]ScreenNodeDoc) error
	visit = func(nodes []ScreenNodeDoc) error {
		for _, node := range nodes {
			if err := validateNodeBindings(node, bindings); err != nil {
				return err
			}
			if err := visit(node.Children); err != nil {
				return err
			}
		}
		return nil
	}
	return visit(doc.Nodes)
}

func validateNodeBindings(node ScreenNodeDoc, bindings *Bindings) error {
	for _, property := range slices.Sorted(maps.Keys(node.Bind)) {
		source := node.Bind[property]
		if !bindingPropertySupported(node.Type, property) {
			return fmt.Errorf("gameui: node %q of type %q does not support binding %q", node.ID, node.Type, property)
		}
		if !bindings.Has(source) {
			return fmt.Errorf("gameui: node %q binding %q uses unregistered path %q", node.ID, property, source)
		}
	}
	return nil
}

func bindingPropertySupported(nodeType ScreenNodeType, property string) bool {
	switch property {
	case "visible":
		return true
	case "enabled":
		return nodeType == NodeButton || nodeType == NodeTouchButton || nodeType == NodeColorButton || nodeType == NodeSlider || nodeType == NodeSpinBox || nodeType == NodeSplitContainer || nodeType == NodeToggle || nodeType == NodeTextField || nodeType == NodeViewport3D
	case "text":
		return nodeType == NodeLabel || nodeType == NodeButton || nodeType == NodeTouchButton || nodeType == NodeColorButton
	case "count":
		return nodeType == NodeSpriteRow
	case "value":
		return nodeType == NodeImageProgress || nodeType == NodeProgressBar || nodeType == NodeSlider || nodeType == NodeSpinBox
	case "state":
		return nodeType == NodeToggle
	default:
		return false
	}
}

// String returns the string value registered at path.
func (b *Bindings) String(path string) (string, error) {
	v, ok := b.Get(path)
	if !ok {
		return "", fmt.Errorf("gameui: binding %q is not registered", path)
	}
	s, ok := v.(string)
	if !ok {
		return "", fmt.Errorf("gameui: binding %q is %T, want string", path, v)
	}
	return s, nil
}

// Int returns the integer value registered at path.
func (b *Bindings) Int(path string) (int, error) {
	v, ok := b.Get(path)
	if !ok {
		return 0, fmt.Errorf("gameui: binding %q is not registered", path)
	}
	switch n := v.(type) {
	case int:
		return n, nil
	case int64:
		return int(n), nil
	}
	return 0, fmt.Errorf("gameui: binding %q is %T, want int", path, v)
}

// Bool returns the boolean value registered at path.
func (b *Bindings) Bool(path string) (bool, error) {
	v, ok := b.Get(path)
	if !ok {
		return false, fmt.Errorf("gameui: binding %q is not registered", path)
	}
	x, ok := v.(bool)
	if !ok {
		return false, fmt.Errorf("gameui: binding %q is %T, want bool", path, v)
	}
	return x, nil
}
