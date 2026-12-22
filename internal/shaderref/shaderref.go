// Package shaderref keeps the CPU references of the shader paints NSGo Game's packages make, so softraster.RenderOps draws an image shaded with one (core.Drawing.SetShader) as a GPU platform does instead of plain.
//
// A core.ShaderPaint does not expose its program or uniforms, so a package that makes a paint registers, next to it, a function that draws the same picture on the CPU. Registration costs a map write per paint, so it happens only once Enable has run, which softraster does when it is linked; a game that never links softraster records nothing.
package shaderref

import (
	"image"
	"sync"
	"sync/atomic"

	"github.com/nsgo-dev/nsgo/core"
)

// Func returns what a program draws over src under Drawing.SetShader, texel for texel in src's pixel coordinates: each texel the program's premultiplied color for it. Its bounds may reach beyond src's when the program draws outside the image (an outline); RenderOps samples it as it samples src, so a texel it does not cover is transparent. It must not keep or change src.
type Func func(src image.Image) *image.RGBA

// keep is how many paints each generation holds. Register starts a new generation when the current one is full and drops the one before it, so a paint survives at least keep later registrations, and Lookup carries a paint it finds into the current generation.
const keep = 2048

var (
	enabled atomic.Bool

	mu        sync.Mutex
	cur, prev map[core.ShaderPaint]Func
)

// Enable makes Register keep what it is given from now on.
func Enable() { enabled.Store(true) }

// Enabled reports whether Register keeps what it is given, so a caller can skip building a Func that would be dropped.
func Enabled() bool { return enabled.Load() }

// Register records fn as how paint draws on the CPU. It does nothing before Enable, for the zero paint or for a nil fn.
func Register(paint core.ShaderPaint, fn Func) {
	if !enabled.Load() || paint == (core.ShaderPaint{}) || fn == nil {
		return
	}
	mu.Lock()
	defer mu.Unlock()
	put(paint, fn)
}

// Lookup returns the Func registered for paint, if one is still kept.
func Lookup(paint core.ShaderPaint) (Func, bool) {
	if paint == (core.ShaderPaint{}) {
		return nil, false
	}
	mu.Lock()
	defer mu.Unlock()
	if fn, ok := cur[paint]; ok {
		return fn, true
	}
	fn, ok := prev[paint]
	if ok {
		delete(prev, paint)
		put(paint, fn)
	}
	return fn, ok
}

// put stores fn under paint in the current generation; mu is held.
func put(paint core.ShaderPaint, fn Func) {
	if _, ok := cur[paint]; !ok && len(cur) >= keep {
		prev, cur = cur, nil
	}
	if cur == nil {
		cur = make(map[core.ShaderPaint]Func)
	}
	cur[paint] = fn
}
