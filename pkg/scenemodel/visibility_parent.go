package scenemodel

import (
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
)

// visibilityObject is a scene object that takes part in an HLOD hand-off (sceneformat.VisibilityRangeDoc.Parent), as the parent or as an object the parent replaces: its drawables and fur measure their visibility range from the centre of the whole object's bounds, so every part switches at one distance (#4086).
type visibilityObject struct {
	// node is the object's node, whose world position stands in for the centre when no drawable has bounds.
	node *scene3d.Node
	// drawables are every drawable of the object.
	drawables []*Drawable
}

// center returns the centre of the union of the world bounds of o's drawables, or the world position of o's node when none has bounds.
func (o *visibilityObject) center() math3d.Vec3 {
	bounds := math3d.AABBEmpty()
	for _, d := range o.drawables {
		if d.Node != nil {
			if wb := d.Node.WorldBounds(); !wb.Empty() {
				bounds = bounds.Union(wb)
			}
		}
	}
	if !bounds.Empty() || o.node == nil {
		return bounds.Center()
	}
	return o.node.WorldTransform().Pos
}

// visibilityOrigins returns the points the parts of object own measure their visibility range from: the end band from the centre of the HLOD parent's bounds when parent is not nil, and everything else from the centre of own's. Both nil keep the zero value, which measures each part from its own bounds.
func visibilityOrigins(own, parent *visibilityObject) render3d.VisibilityOrigins {
	if own == nil {
		return render3d.VisibilityOrigins{}
	}
	o := render3d.VisibilityOrigins{Begin: own.center(), Set: true}
	o.End = o.Begin
	if parent != nil {
		o.End = parent.center()
	}
	return o
}

// recordVisibilityParent notes the visibility range of an object with fade "dependencies" and the HLOD parent it names, for linkVisibilityParents.
func (b *builder) recordVisibilityParent(o *sceneformat.ObjectDoc, vr render3d.VisibilityRange) {
	if o.VisibilityRange == nil || vr.Fade != render3d.VisibilityFadeDependencies {
		return
	}
	if b.visRanges == nil {
		b.visRanges = make(map[string]render3d.VisibilityRange)
	}
	b.visRanges[o.ID] = vr
	if o.VisibilityRange.Parent != "" {
		if b.visParents == nil {
			b.visParents = make(map[string]string)
		}
		b.visParents[o.ID] = o.VisibilityRange.Parent
	}
}

// linkVisibilityParents, once every object is built, links the drawables and fur of each object naming an HLOD parent, and of each parent, to their objects, and gives the linked objects' the end band render3d.VisibilityRange.LinkedTo derives from the parent's begin band.
func (b *builder) linkVisibilityParents() {
	if len(b.visParents) == 0 {
		return
	}
	objs := make(map[string]*visibilityObject, 2*len(b.visParents))
	add := func(id string) {
		if objs[id] == nil {
			objs[id] = &visibilityObject{node: b.built.Objects[id]}
		}
	}
	for child, parent := range b.visParents {
		add(child)
		add(parent)
	}
	for _, d := range b.built.Drawables {
		if o := objs[d.Object]; o != nil {
			o.drawables = append(o.drawables, d)
		}
	}
	link := func(object string, vr *render3d.VisibilityRange) (own, parent *visibilityObject) {
		own = objs[object]
		if own == nil {
			return nil, nil
		}
		if pid, ok := b.visParents[object]; ok {
			if linked, ok := vr.LinkedTo(b.visRanges[pid]); ok {
				*vr = linked
				parent = objs[pid]
			}
		}
		return own, parent
	}
	for _, d := range b.built.Drawables {
		d.visObject, d.visParent = link(d.Object, &d.VisibilityRange)
	}
	for _, f := range b.built.Furs {
		f.visObject, f.visParent = link(f.Object, &f.VisibilityRange)
	}
}
