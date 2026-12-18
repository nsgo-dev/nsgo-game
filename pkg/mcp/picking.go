//go:build !release

package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/nsgo-dev/nsgo-game/pkg/entities"
	"github.com/nsgo-dev/nsgo-game/pkg/physics"
	"github.com/nsgo-dev/nsgo-game/pkg/scene"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo/automation"
	"github.com/nsgo-dev/nsgo/core"
)

var schemaEntityAt = json.RawMessage(`{
	"type": "object",
	"additionalProperties": false,
	"required": ["x", "y"],
	"properties": {
		"x": {
			"type": "number",
			"description": "Horizontal coordinate in view/window space (default), virtual game space (space=\"game\"), or 2D world space (space=\"world\")."
		},
		"y": {
			"type": "number",
			"description": "Vertical coordinate in view/window space (default), virtual game space (space=\"game\"), or 2D world space (space=\"world\")."
		},
		"all": {
			"type": "boolean",
			"description": "When true, return every overlapping hit topmost first instead of only the topmost hit (default false)."
		},
		"space": {
			"type": "string",
			"enum": ["view", "game", "world"],
			"description": "Coordinate space of (x, y): \"view\" (default, window coordinates mapped through screen.Viewport), \"game\" (virtual canvas coordinates), or \"world\" (2D world coordinates)."
		}
	}
}`)

func (b *Bridge) pickingTools() []automation.Tool {
	return []automation.Tool{
		{
			Name:        ToolEntityAt,
			Description: "Map a window/viewport point through screen.Viewport and active cameras, hit-testing 2D scene layers top-down, 2D physics bodies and triggers, and 3D scenes via scene3d.Pick, returning entity refs, ObjectRefs, layers and distances topmost first.",
			InputSchema: schemaEntityAt,
			Handler:     b.handleEntityAt,
		},
	}
}

type entityAtArgs struct {
	X     *float64 `json:"x"`
	Y     *float64 `json:"y"`
	All   bool     `json:"all"`
	Space string   `json:"space"`
}

func (b *Bridge) handleEntityAt(_ context.Context, raw json.RawMessage) (any, error) {
	args, err := decodeArgs[entityAtArgs](raw)
	if err != nil {
		return nil, err
	}
	if args.X == nil || args.Y == nil {
		return nil, errors.New("mcp: x and y are required")
	}
	if err := validateCoord("x", *args.X); err != nil {
		return nil, err
	}
	if err := validateCoord("y", *args.Y); err != nil {
		return nil, err
	}

	space := args.Space
	if space == "" {
		space = "view"
	}
	switch space {
	case "view", "game", "world":
	default:
		return nil, fmt.Errorf("mcp: invalid space %q (want view, game, or world)", args.Space)
	}

	vp, hasVP := b.activeViewport()
	winSize := b.activeViewSize(vp, hasVP)
	cam2D := b.Camera()

	var (
		viewPt     core.Point
		gamePt     core.Point
		worldPt    core.Point
		hasWorld   bool
		inViewport bool
		pickX      float32
		pickY      float32
		pickW      float32
		pickH      float32
	)

	switch space {
	case "view":
		viewPt = core.Point{X: core.Points(*args.X), Y: core.Points(*args.Y)}
		if hasVP {
			pl := vp.Layout(winSize)
			if pl.ScaleX > 0 && pl.ScaleY > 0 {
				gamePt, inViewport = vp.ViewToGame(winSize, viewPt)
				pickX, pickY = float32(gamePt.X), float32(gamePt.Y)
				pickW, pickH = float32(pl.VirtualSize.Width), float32(pl.VirtualSize.Height)
			}
		} else {
			gamePt = viewPt
			inViewport = true
			pickX, pickY = float32(viewPt.X), float32(viewPt.Y)
			pickW, pickH = float32(winSize.Width), float32(winSize.Height)
		}
		if inViewport {
			if cam2D != nil {
				worldPt = cam2D.ViewToWorld(gamePt)
				hasWorld = true
			} else {
				worldPt = gamePt
				hasWorld = true
			}
		}
	case "game":
		gamePt = core.Point{X: core.Points(*args.X), Y: core.Points(*args.Y)}
		if hasVP {
			pl := vp.Layout(winSize)
			if pl.ScaleX > 0 && pl.ScaleY > 0 {
				viewPt = vp.GameToView(winSize, gamePt)
				_, inViewport = vp.ViewToGame(winSize, viewPt)
				pickX, pickY = float32(gamePt.X), float32(gamePt.Y)
				pickW, pickH = float32(pl.VirtualSize.Width), float32(pl.VirtualSize.Height)
			}
		} else {
			viewPt = gamePt
			inViewport = true
			pickX, pickY = float32(gamePt.X), float32(gamePt.Y)
			pickW, pickH = float32(winSize.Width), float32(winSize.Height)
		}
		if inViewport {
			if cam2D != nil {
				worldPt = cam2D.ViewToWorld(gamePt)
				hasWorld = true
			} else {
				worldPt = gamePt
				hasWorld = true
			}
		}
	case "world":
		worldPt = core.Point{X: core.Points(*args.X), Y: core.Points(*args.Y)}
		hasWorld = true
		if cam2D != nil {
			gamePt = cam2D.WorldToView(worldPt)
		} else {
			gamePt = worldPt
		}
		if hasVP {
			pl := vp.Layout(winSize)
			if pl.ScaleX > 0 && pl.ScaleY > 0 {
				viewPt = vp.GameToView(winSize, gamePt)
				_, inViewport = vp.ViewToGame(winSize, viewPt)
				pickX, pickY = float32(gamePt.X), float32(gamePt.Y)
				pickW, pickH = float32(pl.VirtualSize.Width), float32(pl.VirtualSize.Height)
			}
		} else {
			viewPt = gamePt
			inViewport = true
			pickX, pickY = float32(gamePt.X), float32(gamePt.Y)
			pickW, pickH = float32(winSize.Width), float32(winSize.Height)
		}
	}

	if (pickW <= 0 || pickH <= 0) && cam2D != nil && cam2D.Width > 0 && cam2D.Height > 0 {
		pickW, pickH = cam2D.Width, cam2D.Height
	}

	res := EntityAtResult{
		Space:      space,
		ViewX:      float32(viewPt.X),
		ViewY:      float32(viewPt.Y),
		GameX:      float32(gamePt.X),
		GameY:      float32(gamePt.Y),
		InViewport: inViewport,
		Hits:       []PickHit{},
	}
	if hasWorld {
		wx, wy := float32(worldPt.X), float32(worldPt.Y)
		res.WorldX = &wx
		res.WorldY = &wy
	}
	if !inViewport {
		return res, nil
	}

	w := b.activeWorld()
	seenRef := make(map[string]struct{})
	addHit := func(h PickHit) {
		if h.Ref != "" {
			if _, dup := seenRef[h.Ref]; dup {
				return
			}
			seenRef[h.Ref] = struct{}{}
		}
		res.Hits = append(res.Hits, h)
	}

	// 1. Hit-test active 2D scenes' layers top-down (respecting 2D camera override).
	_, scenes, _ := b.resolveScreenshotScenes("")
	if len(scenes) == 0 {
		if sc := b.currentActiveScene(); sc != nil {
			scenes = []*scene.Scene{sc}
		}
	}
	if len(scenes) > 0 {
		b.WithDrawCamera(func() {
			for si := len(scenes) - 1; si >= 0; si-- {
				sc := scenes[si]
				if sc == nil {
					continue
				}
				sceneHits := sc.HitTestAll(gamePt)
				for i := range sceneHits {
					hr := &sceneHits[i]
					h := b.pickHitFromScene(w, hr)
					addHit(h)
				}
			}
		})
	}

	// 2. Hit-test 2D physics bodies, triggers, and rigid bodies in world coordinates.
	if hasWorld {
		wx, wy := float32(worldPt.X), float32(worldPt.Y)
		if pw := b.activePhysics(); pw != nil {
			for _, body := range pw.QueryPoint(wx, wy) {
				if body == nil {
					continue
				}
				addHit(b.pickHitFromBody(w, body, wx, wy))
			}
			for _, tr := range pw.Triggers {
				if tr == nil || tr.Shape.Empty() || !tr.Shape.Contains(wx, wy) {
					continue
				}
				addHit(b.pickHitFromTrigger(w, tr, wx, wy))
			}
		}
		if rw := b.activeRigidPhysics(); rw != nil {
			for _, rb := range rw.QueryPoint(wx, wy, physics.QueryBodies|physics.QuerySensors, physics.LayerAll) {
				if rb == nil {
					continue
				}
				addHit(b.pickHitFromRigidBody(w, rb, wx, wy))
			}
		}
	}

	// 3. Raycast active 3D scene through scene3d.Pick / scene3d.PickAll using the effective 3D camera.
	if sc3d, cam3d := b.activeScene3D(), b.Camera3D(); sc3d != nil && cam3d != nil && pickW > 0 && pickH > 0 {
		if args.All {
			for _, rh := range scene3d.PickAll(sc3d, cam3d, pickX, pickY, pickW, pickH, scene3d.LayerAll) {
				addHit(b.pickHitFromNode3D(w, cam3d, rh))
			}
		} else if rh, ok := scene3d.Pick(sc3d, cam3d, pickX, pickY, pickW, pickH, scene3d.LayerAll); ok {
			addHit(b.pickHitFromNode3D(w, cam3d, rh))
		}
	}

	// 4. Optional custom picker hook.
	if b.cfg.PickPoint != nil {
		for _, h := range b.cfg.PickPoint(pickX, pickY, args.All) {
			addHit(h)
		}
	}

	if !args.All && len(res.Hits) > 1 {
		res.Hits = res.Hits[:1]
	}
	if len(res.Hits) > 0 {
		top := res.Hits[0]
		res.Hit = &top
	}
	return res, nil
}

func (b *Bridge) pickHitFromScene(w *entities.World, hr *scene.HitResult) PickHit {
	px, py := float32(hr.Point.X), float32(hr.Point.Y)
	h := PickHit{
		Space:  spaceName(hr.Space),
		PointX: &px,
		PointY: &py,
	}
	if hr.Layer != nil {
		h.Layer = hr.Layer.Name
	}
	var ent entities.Entity
	if hr.Sprite != nil {
		h.Kind = "sprite"
		if b.cfg.SpriteEntity != nil {
			ent = b.cfg.SpriteEntity(hr.Sprite)
		}
		if ent == entities.Zero && hr.Sprite.Frame.Name != "" {
			h.Name = hr.Sprite.Frame.Name
		}
	} else if hr.Drawable != nil {
		h.Kind = "drawable"
		if b.cfg.DrawableEntity != nil {
			ent = b.cfg.DrawableEntity(hr.Drawable)
		}
	}
	b.populatePickHitEntity(&h, w, ent, "", "")
	return h
}

func (b *Bridge) pickHitFromBody(w *entities.World, body *physics.Body, wx, wy float32) PickHit {
	h := PickHit{
		Kind:   "physics_body",
		Space:  "world",
		PointX: &wx,
		PointY: &wy,
	}
	var ent entities.Entity
	if b.cfg.BodyEntity != nil {
		ent = b.cfg.BodyEntity(body)
	}
	objID, objLayer := "", ""
	if ent == entities.Zero {
		ent, objID, objLayer = b.resolveUserDataEntity(w, body.UserData, body.Tag)
	}
	b.populatePickHitEntity(&h, w, ent, objID, objLayer)
	if h.Name == "" && body.Tag != "" {
		h.Name = body.Tag
	}
	if h.Layer == "" {
		h.Layer = "physics"
	}
	return h
}

func (b *Bridge) pickHitFromTrigger(w *entities.World, tr *physics.Trigger, wx, wy float32) PickHit {
	h := PickHit{
		Kind:   "physics_trigger",
		Space:  "world",
		PointX: &wx,
		PointY: &wy,
	}
	var ent entities.Entity
	if b.cfg.TriggerEntity != nil {
		ent = b.cfg.TriggerEntity(tr)
	}
	objID, objLayer := "", ""
	if ent == entities.Zero {
		ent, objID, objLayer = b.resolveUserDataEntity(w, tr.UserData, tr.Tag)
	}
	b.populatePickHitEntity(&h, w, ent, objID, objLayer)
	if h.Name == "" && tr.Tag != "" {
		h.Name = tr.Tag
	}
	if h.Layer == "" {
		h.Layer = "physics"
	}
	return h
}

func (b *Bridge) pickHitFromRigidBody(w *entities.World, rb *physics.RigidBody, wx, wy float32) PickHit {
	kind := "rigid_body"
	if rb.Sensor {
		kind = "rigid_sensor"
	}
	h := PickHit{
		Kind:   kind,
		Space:  "world",
		PointX: &wx,
		PointY: &wy,
	}
	var ent entities.Entity
	if b.cfg.RigidBodyEntity != nil {
		ent = b.cfg.RigidBodyEntity(rb)
	}
	objID, objLayer := "", ""
	if ent == entities.Zero {
		ent, objID, objLayer = b.resolveUserDataEntity(w, rb.UserData, rb.Tag)
	}
	b.populatePickHitEntity(&h, w, ent, objID, objLayer)
	if h.Name == "" && rb.Tag != "" {
		h.Name = rb.Tag
	}
	if h.Layer == "" {
		h.Layer = "physics"
	}
	return h
}

func (b *Bridge) pickHitFromNode3D(w *entities.World, cam3d *scene3d.Camera, rh scene3d.RayHit) PickHit {
	px, py, pz := rh.Point.X, rh.Point.Y, rh.Point.Z
	dist := rh.T
	if cam3d != nil && cam3d.Projection.Kind != scene3d.ProjectionOrthographic {
		dist = rh.Point.Sub(cam3d.Pos).Len()
	}
	h := PickHit{
		Kind:     "node3d",
		Space:    "world3d",
		Distance: dist,
		PointX:   &px,
		PointY:   &py,
		PointZ:   &pz,
	}
	if rh.Node == nil {
		return h
	}
	var ent entities.Entity
	if b.cfg.Node3DEntity != nil {
		ent = b.cfg.Node3DEntity(rh.Node)
	}
	objID, objLayer := "", ""
	if ent == entities.Zero {
		ent, objID, objLayer = b.resolveUserDataEntity(w, rh.Node.UserData, rh.Node.Name)
	}
	b.populatePickHitEntity(&h, w, ent, objID, objLayer)
	if h.Name == "" && rh.Node.Name != "" {
		h.Name = rh.Node.Name
	}
	if h.ObjectRef == "" && rh.Node.Name != "" {
		h.ObjectRef = rh.Node.Name
	}
	if h.Layer == "" {
		h.Layer = fmt.Sprintf("layer:%d", rh.Node.Layer)
	}
	return h
}

func (b *Bridge) resolveUserDataEntity(w *entities.World, userData any, fallbackID string) (entities.Entity, string, string) {
	switch ud := userData.(type) {
	case entities.Entity:
		if ud != entities.Zero {
			return ud, "", ""
		}
	case sceneformat.ObjectRef:
		if w != nil && ud.ID != "" {
			if e := b.findEntityByObjectID(w, ud.ID); e != entities.Zero {
				return e, ud.ID, ud.Layer
			}
		}
		return entities.Zero, ud.ID, ud.Layer
	case *sceneformat.ObjectRef:
		if ud != nil {
			if w != nil && ud.ID != "" {
				if e := b.findEntityByObjectID(w, ud.ID); e != entities.Zero {
					return e, ud.ID, ud.Layer
				}
			}
			return entities.Zero, ud.ID, ud.Layer
		}
	case string:
		if ud != "" && w != nil {
			if e := b.findEntityByObjectID(w, ud); e != entities.Zero {
				return e, ud, ""
			}
		}
	}
	if fallbackID != "" && w != nil {
		if e := b.findEntityByObjectID(w, fallbackID); e != entities.Zero {
			return e, fallbackID, ""
		}
	}
	return entities.Zero, "", ""
}

func (b *Bridge) findEntityByObjectID(w *entities.World, id string) entities.Entity {
	if w == nil || id == "" {
		return entities.Zero
	}
	var found entities.Entity
	w.Each(func(e entities.Entity) bool {
		if ref, ok := entities.Get[sceneformat.ObjectRef](w, e); ok && ref.ID == id {
			found = e
			return false
		}
		if b.cfg.EntityName != nil && b.cfg.EntityName(e) == id {
			found = e
			return false
		}
		return true
	})
	return found
}

func (b *Bridge) populatePickHitEntity(h *PickHit, w *entities.World, ent entities.Entity, fallbackObjID, fallbackLayer string) {
	if ent != entities.Zero && (w == nil || w.Alive(ent)) {
		h.Ref = FormatEntityRef(ent)
		if w != nil {
			if ref, ok := entities.Get[sceneformat.ObjectRef](w, ent); ok {
				if ref.ID != "" {
					h.ObjectRef = ref.ID
				}
				if h.Layer == "" && ref.Layer != "" {
					h.Layer = ref.Layer
				}
			}
			if name := b.entityName(w, ent); name != "" {
				h.Name = name
			}
			if h.Layer == "" {
				h.Layer = b.entityLayer(w, ent)
			}
		}
	}
	if h.ObjectRef == "" && fallbackObjID != "" {
		h.ObjectRef = fallbackObjID
	}
	if h.Layer == "" && fallbackLayer != "" {
		h.Layer = fallbackLayer
	}
}
