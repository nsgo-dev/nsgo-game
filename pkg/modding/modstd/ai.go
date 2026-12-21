package modstd

import (
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/nsgo-dev/nsgo-game/pkg/ai"
	"github.com/nsgo-dev/nsgo-game/pkg/entities"
	"github.com/nsgo-dev/nsgo-game/pkg/math2d"
	"github.com/nsgo-dev/nsgo-game/pkg/modding"
	"github.com/nsgo-dev/nsgo/core"
)

const (
	// ModuleAI is the TSX import specifier for the standard AI blackboard mod module.
	ModuleAI = "game/ai"
	// CapAIBlackboard grants reading and updating typed keys on bound AI blackboards.
	CapAIBlackboard = "ai.blackboard"
)

// AICapabilities returns the host capabilities declared by [ModuleAI].
func AICapabilities() []modding.HostCapability {
	return []modding.HostCapability{
		{Name: CapAIBlackboard, Doc: "Read and update typed values on bound AI blackboards."},
	}
}

// AIBindings configures the [ModuleAI] host module.
type AIBindings struct {
	// Blackboards maps agent or blackboard identifiers to bound blackboards.
	Blackboards map[string]*ai.Blackboard
	// Lookup optionally resolves a blackboard identifier dynamically (checked before Blackboards).
	Lookup func(id string) *ai.Blackboard
}

// AI returns a capability-gated [modding.ModModule] exposing typed
// [ai.Blackboard] reads and updates under [ModuleAI].
func AI(b AIBindings) modding.ModModule {
	resolveBoard := func(boardID string) (*ai.Blackboard, error) {
		if strings.TrimSpace(boardID) == "" {
			return nil, errors.New("modstd: ai boardID is required")
		}
		var bb *ai.Blackboard
		if b.Lookup != nil {
			bb = b.Lookup(boardID)
		}
		if bb == nil && b.Blackboards != nil {
			bb = b.Blackboards[boardID]
		}
		if bb == nil {
			return nil, fmt.Errorf("modstd: unknown ai blackboard %q", boardID)
		}
		return bb, nil
	}
	checkKey := func(key string) error {
		if strings.TrimSpace(key) == "" {
			return errors.New("modstd: ai blackboard key is required")
		}
		if len(key) > maxStringBytes {
			return fmt.Errorf("modstd: ai blackboard key exceeds maximum length (%d bytes)", maxStringBytes)
		}
		return nil
	}

	return modding.ModModule{
		Name:       ModuleAI,
		Capability: CapAIBlackboard,
		Doc:        "Typed reads and updates on bound AI blackboards.",
		Funcs: map[string]any{
			"has": func(cx *core.Scope, boardID, key string) (bool, error) {
				if _, err := requireCap(cx, CapAIBlackboard, ModuleAI, "has"); err != nil {
					return false, err
				}
				bb, err := resolveBoard(boardID)
				if err != nil {
					return false, err
				}
				if err := checkKey(key); err != nil {
					return false, err
				}
				return bb.Has(key), nil
			},
			"kind": func(cx *core.Scope, boardID, key string) (string, error) {
				if _, err := requireCap(cx, CapAIBlackboard, ModuleAI, "kind"); err != nil {
					return "", err
				}
				bb, err := resolveBoard(boardID)
				if err != nil {
					return "", err
				}
				if err := checkKey(key); err != nil {
					return "", err
				}
				return bb.Kind(key).String(), nil
			},
			"keys": func(cx *core.Scope, boardID string) ([]string, error) {
				if _, err := requireCap(cx, CapAIBlackboard, ModuleAI, "keys"); err != nil {
					return nil, err
				}
				bb, err := resolveBoard(boardID)
				if err != nil {
					return nil, err
				}
				keys := bb.Keys(nil)
				if keys == nil {
					return []string{}, nil
				}
				return keys, nil
			},
			"get": func(cx *core.Scope, boardID, key string) (any, error) {
				if _, err := requireCap(cx, CapAIBlackboard, ModuleAI, "get"); err != nil {
					return nil, err
				}
				bb, err := resolveBoard(boardID)
				if err != nil {
					return nil, err
				}
				if err := checkKey(key); err != nil {
					return nil, err
				}
				val, ok := bb.Get(key)
				if !ok {
					return nil, nil
				}
				return blackboardValueToJS(val), nil
			},
			"remove": func(cx *core.Scope, boardID, key string) error {
				if _, err := requireCap(cx, CapAIBlackboard, ModuleAI, "remove"); err != nil {
					return err
				}
				bb, err := resolveBoard(boardID)
				if err != nil {
					return err
				}
				if err := checkKey(key); err != nil {
					return err
				}
				bb.Delete(key)
				return nil
			},
			"setBool": func(cx *core.Scope, boardID, key string, value bool) error {
				if _, err := requireCap(cx, CapAIBlackboard, ModuleAI, "setBool"); err != nil {
					return err
				}
				bb, err := resolveBoard(boardID)
				if err != nil {
					return err
				}
				if err := checkKey(key); err != nil {
					return err
				}
				bb.SetBool(key, value)
				return nil
			},
			"setInt": func(cx *core.Scope, boardID, key string, value float64) error {
				if _, err := requireCap(cx, CapAIBlackboard, ModuleAI, "setInt"); err != nil {
					return err
				}
				bb, err := resolveBoard(boardID)
				if err != nil {
					return err
				}
				if err := checkKey(key); err != nil {
					return err
				}
				iv, err := parseSafeIntValue("value", value)
				if err != nil {
					return err
				}
				bb.SetInt(key, iv)
				return nil
			},
			"setFloat": func(cx *core.Scope, boardID, key string, value float64) error {
				if _, err := requireCap(cx, CapAIBlackboard, ModuleAI, "setFloat"); err != nil {
					return err
				}
				bb, err := resolveBoard(boardID)
				if err != nil {
					return err
				}
				if err := checkKey(key); err != nil {
					return err
				}
				if err := checkFinite64("value", value); err != nil {
					return err
				}
				bb.SetFloat(key, value)
				return nil
			},
			"setString": func(cx *core.Scope, boardID, key, value string) error {
				if _, err := requireCap(cx, CapAIBlackboard, ModuleAI, "setString"); err != nil {
					return err
				}
				bb, err := resolveBoard(boardID)
				if err != nil {
					return err
				}
				if err := checkKey(key); err != nil {
					return err
				}
				if len(value) > maxStringBytes {
					return fmt.Errorf("modstd: string exceeds maximum length (%d bytes)", maxStringBytes)
				}
				bb.SetString(key, value)
				return nil
			},
			"setVec2": func(cx *core.Scope, boardID, key string, value Vec2) error {
				if _, err := requireCap(cx, CapAIBlackboard, ModuleAI, "setVec2"); err != nil {
					return err
				}
				bb, err := resolveBoard(boardID)
				if err != nil {
					return err
				}
				if err := checkKey(key); err != nil {
					return err
				}
				v, err := toMathVec2("value", value)
				if err != nil {
					return err
				}
				bb.SetVec2(key, math2d.Vec2{X: v.X, Y: v.Y})
				return nil
			},
			"setVec3": func(cx *core.Scope, boardID, key string, value Vec3) error {
				if _, err := requireCap(cx, CapAIBlackboard, ModuleAI, "setVec3"); err != nil {
					return err
				}
				bb, err := resolveBoard(boardID)
				if err != nil {
					return err
				}
				if err := checkKey(key); err != nil {
					return err
				}
				v, err := toMathVec3("value", value)
				if err != nil {
					return err
				}
				bb.SetVec3(key, ai.Vec3{X: v.X, Y: v.Y, Z: v.Z})
				return nil
			},
			"setEntity": func(cx *core.Scope, boardID, key, entity string) error {
				if _, err := requireCap(cx, CapAIBlackboard, ModuleAI, "setEntity"); err != nil {
					return err
				}
				bb, err := resolveBoard(boardID)
				if err != nil {
					return err
				}
				if err := checkKey(key); err != nil {
					return err
				}
				id, err := parseBlackboardEntityID(entity)
				if err != nil {
					return err
				}
				bb.SetEntity(key, id)
				return nil
			},
		},
	}
}

func parseBlackboardEntityID(raw string) (uint64, error) {
	if strings.HasPrefix(raw, entityRefPrefix) {
		e, err := ParseEntity(raw)
		if err != nil {
			return 0, err
		}
		return uint64(e), nil
	}
	if strings.TrimSpace(raw) == "" {
		return 0, errors.New("modstd: entity id is required")
	}
	id, err := strconv.ParseUint(raw, 10, 64)
	if err != nil {
		return 0, fmt.Errorf("modstd: invalid entity id %q: %w", raw, err)
	}
	return id, nil
}

func blackboardValueToJS(v ai.BlackboardValue) any {
	switch v.Kind {
	case ai.BlackboardBool:
		return v.Bool
	case ai.BlackboardInt:
		return v.Int
	case ai.BlackboardFloat:
		return v.Float
	case ai.BlackboardString:
		return v.String
	case ai.BlackboardVec2:
		return Vec2{X: float64(v.Vec2.X), Y: float64(v.Vec2.Y)}
	case ai.BlackboardVec3:
		return Vec3{X: float64(v.Vec3.X), Y: float64(v.Vec3.Y), Z: float64(v.Vec3.Z)}
	case ai.BlackboardEntity:
		e := entities.Entity(v.Entity)
		if e.Generation() > 0 {
			return FormatEntity(e)
		}
		return strconv.FormatUint(v.Entity, 10)
	default:
		return nil
	}
}
