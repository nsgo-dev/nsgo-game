package scenemodel

import (
	"errors"
	"fmt"
	"slices"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo/gpu"
)

const (
	// maxTransmissionLayers bounds how often one frame records what transmissive parts show behind them. With more parts than that behind one another the farthest share a layer and show only the opaque scene, as the nearest hide most of them.
	maxTransmissionLayers = 4
	// transmissionContained is the share of a part's extent along an axis that lies in another part's when the one is taken to be in the other along it.
	transmissionContained = 0.9
	// transmissionReach is the share of its length that a part which sticks out of another one reaches into it at least. A bottle let a little into the top of a glass table is on it, not in it.
	transmissionReach = 0.25
)

// transmissionExtent is where a transmissive part lies in the world and on the screen.
type transmissionExtent struct {
	box                    math3d.AABB
	minX, minY, maxX, maxY float32
	// aside marks a part that no other can be behind, as it does not test depth.
	aside bool
}

func (a *transmissionExtent) overlaps(b *transmissionExtent) bool {
	return !a.aside && !b.aside && a.minX < b.maxX && b.minX < a.maxX && a.minY < b.maxY && b.minY < a.maxY
}

// inside reports whether a is in b: it lies in b along two axes at least, narrower than b along one of them, and along the third reaches transmissionReach of its length into b, as the water does that is being poured into a glass, or a straw.
func (a *transmissionExtent) inside(b *transmissionExtent) bool {
	within, narrower := 0, false
	for _, ax := range [3][4]float32{
		{a.box.Min.X, a.box.Max.X, b.box.Min.X, b.box.Max.X},
		{a.box.Min.Y, a.box.Max.Y, b.box.Min.Y, b.box.Max.Y},
		{a.box.Min.Z, a.box.Max.Z, b.box.Min.Z, b.box.Max.Z},
	} {
		long, in := ax[1]-ax[0], min(ax[1], ax[3])-max(ax[0], ax[2])
		switch {
		case in < 0 || in < transmissionReach*long:
			return false
		case in >= transmissionContained*long:
			within++
			narrower = narrower || long < ax[3]-ax[2]
		}
	}
	return within >= 2 && narrower
}

// screenExtent returns box with the rectangle of the screen it covers, the whole screen when it reaches behind the camera.
func screenExtent(box math3d.AABB, viewProj math3d.Mat4) transmissionExtent {
	e := transmissionExtent{box: box}
	for i := range 8 {
		p := math3d.Vec4{X: box.Min.X, Y: box.Min.Y, Z: box.Min.Z, W: 1}
		if i&1 != 0 {
			p.X = box.Max.X
		}
		if i&2 != 0 {
			p.Y = box.Max.Y
		}
		if i&4 != 0 {
			p.Z = box.Max.Z
		}
		c := viewProj.MulVec4(p)
		if !(c.W > 1e-6) {
			e.minX, e.minY, e.maxX, e.maxY = -1, -1, 1, 1
			return e
		}
		x, y := c.X/c.W, c.Y/c.W
		if i == 0 {
			e.minX, e.minY, e.maxX, e.maxY = x, y, x, y
			continue
		}
		e.minX, e.minY = min(e.minX, x), min(e.minY, y)
		e.maxX, e.maxY = max(e.maxX, x), max(e.maxY, y)
	}
	return e
}

// planTransmissionLayers orders r.transmissive, which is sorted back to front, so that a part in another one comes before it, and splits it into layers: a part that overlaps an earlier one on the screen goes in a later layer than that one and so can show it. r.transLayerEnds holds where each layer ends; parts that do not overlap share one layer and keep their order. Parts that do not test depth are in the last layer.
func (r *Renderer) planTransmissionLayers(viewProj math3d.Mat4) {
	r.transLayerEnds = append(r.transLayerEnds[:0], len(r.transmissive))
	if len(r.transmissive) < 2 || r.shading != ShadingLit || r.activeOverrideMaterial() != nil {
		return
	}
	ext := r.transExtents[:0]
	overlap := false
	for i, rd := range r.transmissive {
		e := transmissionExtent{aside: true}
		if pr := r.partRecordFor(rd.ID); pr != nil && !isOverlay(rd) {
			e = screenExtent(r.partBounds(pr).Transform(rd.Transform), viewProj)
		}
		at := i
		for j := range ext {
			if !e.overlaps(&ext[j]) {
				continue
			}
			overlap = true
			if e.inside(&ext[j]) {
				at = j
				break
			}
		}
		ext = slices.Insert(ext, at, e)
		if at < i {
			copy(r.transmissive[at+1:i+1], r.transmissive[at:i])
			r.transmissive[at] = rd
		}
	}
	r.transExtents = ext
	if !overlap {
		return
	}
	layer := r.transLayerOf[:0]
	last := 0
	for i := range ext {
		l := 0
		for j := range i {
			if layer[j] >= l && ext[i].overlaps(&ext[j]) {
				l = layer[j] + 1
			}
		}
		layer = append(layer, l)
		last = max(last, l)
	}
	merged := max(last+1-maxTransmissionLayers, 0)
	last -= merged
	for i := range layer {
		layer[i] = max(layer[i]-merged, 0)
		if isOverlay(r.transmissive[i]) {
			layer[i] = last
		}
	}
	r.transLayerOf = layer
	sorted := r.transSorted[:0]
	r.transLayerEnds = r.transLayerEnds[:0]
	for l := range last + 1 {
		for i, rd := range r.transmissive {
			if layer[i] == l {
				sorted = append(sorted, rd)
			}
		}
		r.transLayerEnds = append(r.transLayerEnds, len(sorted))
	}
	r.transmissive, r.transSorted = sorted, r.transmissive
}

// releaseTransmissionLayers closes what the layers keep between frames, which the next frame with layers makes again.
func (r *Renderer) releaseTransmissionLayers() error {
	var err error
	clear(r.transLayerBG[:])
	for l := range maxTransmissionLayers - 1 {
		if tex := r.transLayerTex[l]; tex != nil {
			err = errors.Join(err, tex.Close())
		}
		err = errors.Join(err, r.transLayerBind[l].Close())
		r.transLayerTex[l], r.transLayerBind[l] = nil, nil
	}
	return err
}

// resetTransmissionBackground forgets what the last frame recorded behind its transmissive parts.
func (r *Renderer) resetTransmissionBackground() {
	r.transFrameBG, r.transLayersDrawn = nil, 0
	clear(r.transLayerBG[:])
}

// snapshotTransmissionLayers draws every layer of transmissive parts but the last, which DrawTransmissive then draws, into the frame's own target, and calls snapshot, which copies that target, before each layer. draw begins a pass that keeps what the target holds and calls its argument in it. It reports false, having drawn nothing, when the target cannot be copied.
func (r *Renderer) snapshotTransmissionLayers(snapshot func() *gpu.Texture, draw func(func(*gpu.RenderPass))) bool {
	r.resetTransmissionBackground()
	if r.transFrameBG = snapshot(); r.transFrameBG == nil {
		return false
	}
	for l := range len(r.transLayerEnds) - 1 {
		draw(func(pass *gpu.RenderPass) { _ = r.drawTransmissionLayers(pass, r.transFrameBG, l, l+1, true) })
		r.transLayersDrawn = l + 1
		next := snapshot()
		if next == nil {
			break
		}
		r.transFrameBG = next
	}
	return true
}

// recordTransmissionLayers draws every layer of transmissive parts but the last into rt, which holds the opaque scene, and keeps what rt holds before each of them for DrawTransmissive to sample.
func (r *Renderer) recordTransmissionLayers(target render3d.ShadowPassTarget, rt *gpu.RenderTarget) error {
	src := rt.Color
	if rt.Resolve != nil {
		src = rt.Resolve
	}
	for l := range len(r.transLayerEnds) - 1 {
		bg, err := r.transmissionLayerTexture(l, src.Desc())
		if err != nil {
			return fmt.Errorf("scenemodel: transmission layer background: %w", err)
		}
		if !r.copyColor(target, src, bg) {
			return fmt.Errorf("scenemodel: failed to copy the background of transmission layer %d", l)
		}
		r.transLayerBG[l] = bg
		pass := target.BeginRenderPass(gpu.RenderPassDesc{
			Label:            "transmission.layer",
			ColorAttachments: []gpu.ColorAttachment{{Texture: rt.Color, ResolveTarget: rt.Resolve, LoadOp: gpu.LoadLoad, StoreOp: gpu.StoreStore}},
			DepthStencil:     &gpu.DepthStencilAttachment{Texture: rt.Depth, DepthLoadOp: gpu.LoadLoad, DepthStoreOp: gpu.StoreStore},
		})
		if pass == nil {
			return fmt.Errorf("scenemodel: failed to begin the pass of transmission layer %d", l)
		}
		err = r.drawTransmissionLayers(pass, bg, l, l+1, false)
		pass.End()
		if err != nil {
			return err
		}
	}
	return nil
}

// transmissionLayerTexture returns the texture that keeps the background of layer l, of the size and format of like.
func (r *Renderer) transmissionLayerTexture(l int, like gpu.TextureDesc) (*gpu.Texture, error) {
	if tex := r.transLayerTex[l]; tex != nil && tex.Valid() {
		if td := tex.Desc(); td.Width == like.Width && td.Height == like.Height && td.Format == like.Format {
			return tex, nil
		}
		_ = tex.Close()
		r.transLayerTex[l] = nil
	}
	tex, err := r.dev.CreateTexture(nil, gpu.TextureDesc{
		Label:     fmt.Sprintf("%s.transmission.layer.%d", r.label, l),
		Dimension: gpu.Dim2D,
		Width:     like.Width,
		Height:    like.Height,
		Format:    like.Format,
		Usage:     gpu.TextureRenderAttachment | gpu.TextureSampled | gpu.TextureCopyDst,
		Retained:  r.opts.Retained,
	})
	if err != nil {
		return nil, err
	}
	r.transLayerTex[l] = tex
	return tex, nil
}

// transmissionBackground returns the background binding that layer l samples bg through. A pass draws several layers, so each has its own.
func (r *Renderer) transmissionBackground(l int, bg *gpu.Texture) (*render3d.TransmissionBackground, error) {
	tb := r.transBG
	if l > 0 {
		if tb = r.transLayerBind[l-1]; tb == nil {
			next, err := render3d.NewTransmissionBackground(nil, r.dev, render3d.TransmissionBackgroundOptions{
				Label:    fmt.Sprintf("%s.transmission_bg.%d", r.label, l),
				Retained: r.opts.Retained,
				SRGB:     r.transmissionBGNeedsSRGBDecode(),
			})
			if err != nil {
				return nil, fmt.Errorf("scenemodel: transmission background: %w", err)
			}
			tb = next
			r.transLayerBind[l-1] = tb
		}
	}
	if err := tb.SetTexture(r.dev, bg, r.transmissionBGNeedsSRGBDecode()); err != nil {
		return nil, fmt.Errorf("scenemodel: transmission background: %w", err)
	}
	return tb, nil
}
