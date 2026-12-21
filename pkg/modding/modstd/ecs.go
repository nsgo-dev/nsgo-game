package modstd

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"

	"github.com/nsgo-dev/nsgo-game/pkg/entities"
	"github.com/nsgo-dev/nsgo-game/pkg/modding"
	"github.com/nsgo-dev/nsgo/core"
)

const (
	// ModuleECS is the TSX import specifier for the standard ECS mod module.
	ModuleECS = "game/ecs"
	// CapECSRead grants read-only ECS queries and codec-registered component reads.
	CapECSRead = "ecs.read"
	// CapECSWrite grants ECS component writes, patches, removals, and entity destruction.
	CapECSWrite = "ecs.write"
)

// ECSCapabilities returns the host capabilities declared by [ModuleECS].
func ECSCapabilities() []modding.HostCapability {
	return []modding.HostCapability{
		{Name: CapECSRead, Doc: "Query live entities and read codec-registered ECS components."},
		{Name: CapECSWrite, Doc: "Set, patch, or remove codec-registered ECS components and destroy entities."},
	}
}

// ECSBindings configures the [ModuleECS] host module.
type ECSBindings struct {
	// World is the ECS world exposed to mods.
	World *entities.World
}

// ECS returns a capability-gated [modding.ModModule] exposing codec-registered
// ECS queries and component operations under [ModuleECS].
func ECS(b ECSBindings) modding.ModModule {
	w := b.World
	checkWorld := func() (*entities.World, error) {
		if w == nil {
			return nil, errors.New("modstd: game/ecs world is not bound")
		}
		if w.Disposed() {
			return nil, entities.ErrWorldDisposed
		}
		return w, nil
	}
	checkCodec := func(world *entities.World, name string) error {
		if name == "" {
			return fmt.Errorf("modstd: empty component name: %w", entities.ErrUnknownCodec)
		}
		if !slices.Contains(world.CodecNames(), name) {
			return fmt.Errorf("modstd: component %q: %w", name, entities.ErrUnknownCodec)
		}
		return nil
	}

	return modding.ModModule{
		Name:         ModuleECS,
		Capabilities: []string{CapECSRead, CapECSWrite},
		Doc:          "Dynamic codec-registered ECS queries and component access. Read calls require ecs.read; mutations require ecs.write.",
		Funcs: map[string]any{
			"query": func(cx *core.Scope, with []string, without ...[]string) ([]string, error) {
				if _, err := requireCap(cx, CapECSRead, ModuleECS, "query"); err != nil {
					return nil, err
				}
				world, err := checkWorld()
				if err != nil {
					return nil, err
				}
				if len(without) > 1 {
					return nil, errors.New("modstd: ecs.query accepts at most 2 arguments (with, without)")
				}
				var excl []string
				if len(without) == 1 {
					excl = without[0]
				}
				if len(with) > maxQueryCodecs || len(excl) > maxQueryCodecs {
					return nil, fmt.Errorf("modstd: ecs.query accepts at most %d component names per list", maxQueryCodecs)
				}
				matched, err := world.QueryCodec(with, excl)
				if err != nil {
					return nil, err
				}
				out := make([]string, len(matched))
				for i, e := range matched {
					out[i] = FormatEntity(e)
				}
				return out, nil
			},
			"codecs": func(cx *core.Scope) ([]string, error) {
				if _, err := requireCap(cx, CapECSRead, ModuleECS, "codecs"); err != nil {
					return nil, err
				}
				world, err := checkWorld()
				if err != nil {
					return nil, err
				}
				names := world.CodecNames()
				if names == nil {
					return []string{}, nil
				}
				return names, nil
			},
			"alive": func(cx *core.Scope, entity string) (bool, error) {
				if _, err := requireCap(cx, CapECSRead, ModuleECS, "alive"); err != nil {
					return false, err
				}
				world, err := checkWorld()
				if err != nil {
					return false, err
				}
				e, err := ParseEntity(entity)
				if err != nil {
					return false, err
				}
				return world.Alive(e), nil
			},
			"has": func(cx *core.Scope, entity, component string) (bool, error) {
				if _, err := requireCap(cx, CapECSRead, ModuleECS, "has"); err != nil {
					return false, err
				}
				world, err := checkWorld()
				if err != nil {
					return false, err
				}
				e, err := ParseEntity(entity)
				if err != nil {
					return false, err
				}
				if err := checkCodec(world, component); err != nil {
					return false, err
				}
				return world.HasCodec(e, component), nil
			},
			"get": func(cx *core.Scope, entity, component string) (any, error) {
				if _, err := requireCap(cx, CapECSRead, ModuleECS, "get"); err != nil {
					return nil, err
				}
				world, err := checkWorld()
				if err != nil {
					return nil, err
				}
				e, err := ParseEntity(entity)
				if err != nil {
					return nil, err
				}
				if err := checkCodec(world, component); err != nil {
					return nil, err
				}
				raw, ok, err := world.EncodeComponent(e, component)
				if err != nil || !ok {
					return nil, err
				}
				var decoded any
				if err := json.Unmarshal(raw, &decoded); err != nil {
					return nil, fmt.Errorf("modstd: decode component %q JSON: %w", component, err)
				}
				return decoded, nil
			},
			"set": func(cx *core.Scope, entity, component string, value any) error {
				if _, err := requireCap(cx, CapECSWrite, ModuleECS, "set"); err != nil {
					return err
				}
				world, err := checkWorld()
				if err != nil {
					return err
				}
				e, err := ParseEntity(entity)
				if err != nil {
					return err
				}
				raw, err := encodeJSComponentValue(value)
				if err != nil {
					return err
				}
				return world.DecodeComponent(e, component, raw)
			},
			"patch": func(cx *core.Scope, entity, component string, patch any) error {
				if _, err := requireCap(cx, CapECSWrite, ModuleECS, "patch"); err != nil {
					return err
				}
				world, err := checkWorld()
				if err != nil {
					return err
				}
				e, err := ParseEntity(entity)
				if err != nil {
					return err
				}
				raw, err := encodeJSComponentValue(patch)
				if err != nil {
					return err
				}
				return world.PatchComponent(e, component, raw)
			},
			"remove": func(cx *core.Scope, entity, component string) (bool, error) {
				if _, err := requireCap(cx, CapECSWrite, ModuleECS, "remove"); err != nil {
					return false, err
				}
				world, err := checkWorld()
				if err != nil {
					return false, err
				}
				e, err := ParseEntity(entity)
				if err != nil {
					return false, err
				}
				return world.RemoveComponent(e, component)
			},
			"destroy": func(cx *core.Scope, entity string) (bool, error) {
				if _, err := requireCap(cx, CapECSWrite, ModuleECS, "destroy"); err != nil {
					return false, err
				}
				world, err := checkWorld()
				if err != nil {
					return false, err
				}
				e, err := ParseEntity(entity)
				if err != nil {
					return false, err
				}
				if !world.Alive(e) {
					return false, nil
				}
				world.Destroy(e)
				return true, nil
			},
		},
	}
}

func encodeJSComponentValue(v any) (json.RawMessage, error) {
	nodes := 0
	clean, err := sanitizeJSValue(v, 0, &nodes)
	if err != nil {
		return nil, err
	}
	raw, err := json.Marshal(clean)
	if err != nil {
		return nil, fmt.Errorf("modstd: marshal component value: %w", err)
	}
	if len(raw) > maxJSONBytes {
		return nil, fmt.Errorf("modstd: component payload exceeds maximum size (%d bytes)", maxJSONBytes)
	}
	return json.RawMessage(raw), nil
}
