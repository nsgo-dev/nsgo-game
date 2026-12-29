package entities

import "reflect"

// DefaultParChunkSize is the number of driver-store dense entries processed per chunk when ParOptions.ChunkSize is zero or negative.
const DefaultParChunkSize = 64

const (
	// Cap pooled ParReduce buffers so an occasional huge-chunk-count or large-accumulator call
	// does not pin multi-megabyte backing arrays forever in the non-GC-evicted runner free-list.
	maxRetainedParReduceChunks = 4096
	maxRetainedParReduceBytes  = 256 << 10
)

// ParOptions configures parallel query iteration (ParEach1..ParEach4) and chunk-ordered reductions (ParReduce1..ParReduce4).
//
// The zero value uses a fixed worker pool sized from runtime.GOMAXPROCS(0) on desktop and mobile targets, and runs inline with no goroutines and no allocations on js/wasm.
type ParOptions struct {
	// Workers is the maximum number of goroutines that participate in the query (including the caller).
	// Values <= 0 use runtime.GOMAXPROCS(0). Values == 1 (or any value on js/wasm) run inline with no goroutines and no allocations.
	// Values above max(64, runtime.GOMAXPROCS(0)*2) are clamped.
	Workers int
	// ChunkSize is the number of driver-store dense entries per chunk.
	// Chunk boundaries depend only on dense order and ChunkSize, never on Workers or runtime.GOMAXPROCS(0), so chunk-ordered reductions produce identical results for every worker count.
	// Values <= 0 use DefaultParChunkSize.
	ChunkSize int
}

// resolveParChunking returns an overflow-safe chunk size and chunk count for n > 0.
func resolveParChunking(requested, n int) (chunkSize, numChunks int) {
	if requested <= 0 {
		chunkSize = DefaultParChunkSize
	} else {
		chunkSize = requested
	}
	if chunkSize >= n {
		return n, 1
	}
	return chunkSize, (n-1)/chunkSize + 1
}

// parChunkBounds returns the overflow-safe [start, end) dense range for chunkIdx.
func parChunkBounds(chunkIdx, chunkSize, n int) (start, end int) {
	start = chunkIdx * chunkSize
	end = n
	if chunkSize < n-start {
		end = start + chunkSize
	}
	return start, end
}

func ensureParReduceBufs[R any](partials *[]R, hasPartial *[]bool, numChunks int) {
	if cap(*partials) < numChunks {
		*partials = make([]R, numChunks)
	} else {
		*partials = (*partials)[:numChunks]
	}
	if cap(*hasPartial) < numChunks {
		*hasPartial = make([]bool, numChunks)
	} else {
		*hasPartial = (*hasPartial)[:numChunks]
	}
}

func releaseParReduceBufs[R any](partials *[]R, hasPartial *[]bool) {
	if cap(*partials) > maxRetainedParReduceChunks || uintptr(cap(*partials))*reflect.TypeFor[R]().Size() > maxRetainedParReduceBytes {
		*partials = nil
	} else {
		clear(*partials)
		*partials = (*partials)[:0]
	}
	if cap(*hasPartial) > maxRetainedParReduceChunks {
		*hasPartial = nil
	} else {
		clear(*hasPartial)
		*hasPartial = (*hasPartial)[:0]
	}
}

func parReduceCombine[R any](partials []R, hasPartial []bool, combine func(R, R) R) R {
	var result R
	hasResult := false
	for i, ok := range hasPartial {
		if !ok {
			continue
		}
		if !hasResult {
			result = partials[i]
			hasResult = true
		} else {
			result = combine(result, partials[i])
		}
	}
	return result
}

// ParEach1 calls fn for every live entity in w carrying component A, split into deterministic chunks of opt.ChunkSize across up to opt.Workers goroutines.
//
// fn may write only *A of the entity it is handed and may perform read-only lookups on other components; it must not spawn, destroy, add or remove components, or record on World.Commands.
// Structural mutations during the call panic in development builds and are refused under -tags release. On js/wasm or with Workers == 1 it runs inline with no goroutines and no allocations.
func ParEach1[A any](w *World, opt ParOptions, fn func(Entity, *A)) {
	if w == nil || fn == nil {
		return
	}
	sa := existingStore[A](w)
	if sa == nil || len(sa.dense) == 0 {
		return
	}
	sa.iterDepth.Add(1)
	w.queryDepth.Add(1)
	w.parDepth.Add(1)
	defer func() {
		w.parDepth.Add(-1)
		w.queryDepth.Add(-1)
		sa.iterDepth.Add(-1)
	}()

	n := len(sa.dense)
	chunkSize, numChunks := resolveParChunking(opt.ChunkSize, n)
	workers := resolveParWorkers(opt.Workers)
	if parWebSerialOnly || workers <= 1 || numChunks <= 1 {
		dense, values := sa.dense, sa.values
		for i := 0; i < n; i++ {
			fn(dense[i], &values[i])
		}
		return
	}

	fl, r := acquireParRunner[parEach1Runner[A]]()
	r.sa = sa
	r.fn = fn
	r.chunkSize = chunkSize
	defer func() {
		r.sa = nil
		r.fn = nil
		releaseParRunner(fl, r)
	}()
	parDispatch(workers, numChunks, r)
}

type parEach1Runner[A any] struct {
	sa        *Store[A]
	fn        func(Entity, *A)
	chunkSize int
}

func (r *parEach1Runner[A]) runChunk(chunkIdx int) {
	dense := r.sa.dense
	values := r.sa.values
	start, end := parChunkBounds(chunkIdx, r.chunkSize, len(dense))
	fn := r.fn
	for i := start; i < end; i++ {
		fn(dense[i], &values[i])
	}
}

// ParEach2 calls fn for every live entity in w carrying both A and B, split into deterministic chunks of opt.ChunkSize across up to opt.Workers goroutines.
//
// Iteration drives from the smaller sparse set (breaking ties toward A), so chunk boundaries depend only on dense order and opt.ChunkSize, never on opt.Workers or runtime.GOMAXPROCS(0).
// fn may write only *A and *B of the entity it is handed; it must not spawn, destroy, add or remove components, or record on World.Commands.
// Structural mutations during the call panic in development builds and are refused under -tags release. On js/wasm or with Workers == 1 it runs inline with no goroutines and no allocations.
func ParEach2[A, B any](w *World, opt ParOptions, fn func(Entity, *A, *B)) {
	if w == nil || fn == nil {
		return
	}
	sa := existingStore[A](w)
	if sa == nil || len(sa.dense) == 0 {
		return
	}
	sb := existingStore[B](w)
	if sb == nil || len(sb.dense) == 0 {
		return
	}
	sa.iterDepth.Add(1)
	sb.iterDepth.Add(1)
	w.queryDepth.Add(1)
	w.parDepth.Add(1)
	defer func() {
		w.parDepth.Add(-1)
		w.queryDepth.Add(-1)
		sb.iterDepth.Add(-1)
		sa.iterDepth.Add(-1)
	}()

	driverA := len(sa.dense) <= len(sb.dense)
	n := len(sb.dense)
	if driverA {
		n = len(sa.dense)
	}
	chunkSize, numChunks := resolveParChunking(opt.ChunkSize, n)
	workers := resolveParWorkers(opt.Workers)
	if parWebSerialOnly || workers <= 1 || numChunks <= 1 {
		if driverA {
			for i := 0; i < n; i++ {
				e := sa.dense[i]
				if jb, ok := sb.denseIndex(e); ok {
					fn(e, &sa.values[i], &sb.values[jb])
				}
			}
			return
		}
		for i := 0; i < n; i++ {
			e := sb.dense[i]
			if ja, ok := sa.denseIndex(e); ok {
				fn(e, &sa.values[ja], &sb.values[i])
			}
		}
		return
	}

	fl, r := acquireParRunner[parEach2Runner[A, B]]()
	r.sa = sa
	r.sb = sb
	r.fn = fn
	r.chunkSize = chunkSize
	r.driverA = driverA
	defer func() {
		r.sa = nil
		r.sb = nil
		r.fn = nil
		releaseParRunner(fl, r)
	}()
	parDispatch(workers, numChunks, r)
}

type parEach2Runner[A, B any] struct {
	sa        *Store[A]
	sb        *Store[B]
	fn        func(Entity, *A, *B)
	chunkSize int
	driverA   bool
}

func (r *parEach2Runner[A, B]) runChunk(chunkIdx int) {
	sa, sb, fn := r.sa, r.sb, r.fn
	if r.driverA {
		start, end := parChunkBounds(chunkIdx, r.chunkSize, len(sa.dense))
		for i := start; i < end; i++ {
			e := sa.dense[i]
			if jb, ok := sb.denseIndex(e); ok {
				fn(e, &sa.values[i], &sb.values[jb])
			}
		}
		return
	}
	start, end := parChunkBounds(chunkIdx, r.chunkSize, len(sb.dense))
	for i := start; i < end; i++ {
		e := sb.dense[i]
		if ja, ok := sa.denseIndex(e); ok {
			fn(e, &sa.values[ja], &sb.values[i])
		}
	}
}

// ParEach3 calls fn for every live entity in w carrying A, B and C, split into deterministic chunks of opt.ChunkSize across up to opt.Workers goroutines.
//
// Iteration drives from the smallest of the three sparse sets (breaking ties in parameter order).
// fn may write only *A, *B and *C of the entity it is handed; it must not spawn, destroy, add or remove components, or record on World.Commands.
// Structural mutations during the call panic in development builds and are refused under -tags release. On js/wasm or with Workers == 1 it runs inline with no goroutines and no allocations.
func ParEach3[A, B, C any](w *World, opt ParOptions, fn func(Entity, *A, *B, *C)) {
	if w == nil || fn == nil {
		return
	}
	sa := existingStore[A](w)
	if sa == nil || len(sa.dense) == 0 {
		return
	}
	sb := existingStore[B](w)
	if sb == nil || len(sb.dense) == 0 {
		return
	}
	sc := existingStore[C](w)
	if sc == nil || len(sc.dense) == 0 {
		return
	}
	sa.iterDepth.Add(1)
	sb.iterDepth.Add(1)
	sc.iterDepth.Add(1)
	w.queryDepth.Add(1)
	w.parDepth.Add(1)
	defer func() {
		w.parDepth.Add(-1)
		w.queryDepth.Add(-1)
		sc.iterDepth.Add(-1)
		sb.iterDepth.Add(-1)
		sa.iterDepth.Add(-1)
	}()

	driver, n := 0, len(sa.dense)
	if len(sb.dense) < n {
		driver, n = 1, len(sb.dense)
	}
	if len(sc.dense) < n {
		driver, n = 2, len(sc.dense)
	}
	chunkSize, numChunks := resolveParChunking(opt.ChunkSize, n)
	workers := resolveParWorkers(opt.Workers)
	if parWebSerialOnly || workers <= 1 || numChunks <= 1 {
		switch driver {
		case 0:
			for i := 0; i < n; i++ {
				e := sa.dense[i]
				if jb, ok := sb.denseIndex(e); ok {
					if jc, ok := sc.denseIndex(e); ok {
						fn(e, &sa.values[i], &sb.values[jb], &sc.values[jc])
					}
				}
			}
		case 1:
			for i := 0; i < n; i++ {
				e := sb.dense[i]
				if ja, ok := sa.denseIndex(e); ok {
					if jc, ok := sc.denseIndex(e); ok {
						fn(e, &sa.values[ja], &sb.values[i], &sc.values[jc])
					}
				}
			}
		default:
			for i := 0; i < n; i++ {
				e := sc.dense[i]
				if ja, ok := sa.denseIndex(e); ok {
					if jb, ok := sb.denseIndex(e); ok {
						fn(e, &sa.values[ja], &sb.values[jb], &sc.values[i])
					}
				}
			}
		}
		return
	}

	fl, r := acquireParRunner[parEach3Runner[A, B, C]]()
	r.sa = sa
	r.sb = sb
	r.sc = sc
	r.fn = fn
	r.chunkSize = chunkSize
	r.driver = driver
	defer func() {
		r.sa = nil
		r.sb = nil
		r.sc = nil
		r.fn = nil
		releaseParRunner(fl, r)
	}()
	parDispatch(workers, numChunks, r)
}

type parEach3Runner[A, B, C any] struct {
	sa        *Store[A]
	sb        *Store[B]
	sc        *Store[C]
	fn        func(Entity, *A, *B, *C)
	chunkSize int
	driver    int
}

func (r *parEach3Runner[A, B, C]) runChunk(chunkIdx int) {
	sa, sb, sc, fn := r.sa, r.sb, r.sc, r.fn
	switch r.driver {
	case 0:
		start, end := parChunkBounds(chunkIdx, r.chunkSize, len(sa.dense))
		for i := start; i < end; i++ {
			e := sa.dense[i]
			if jb, ok := sb.denseIndex(e); ok {
				if jc, ok := sc.denseIndex(e); ok {
					fn(e, &sa.values[i], &sb.values[jb], &sc.values[jc])
				}
			}
		}
	case 1:
		start, end := parChunkBounds(chunkIdx, r.chunkSize, len(sb.dense))
		for i := start; i < end; i++ {
			e := sb.dense[i]
			if ja, ok := sa.denseIndex(e); ok {
				if jc, ok := sc.denseIndex(e); ok {
					fn(e, &sa.values[ja], &sb.values[i], &sc.values[jc])
				}
			}
		}
	default:
		start, end := parChunkBounds(chunkIdx, r.chunkSize, len(sc.dense))
		for i := start; i < end; i++ {
			e := sc.dense[i]
			if ja, ok := sa.denseIndex(e); ok {
				if jb, ok := sb.denseIndex(e); ok {
					fn(e, &sa.values[ja], &sb.values[jb], &sc.values[i])
				}
			}
		}
	}
}

// ParEach4 calls fn for every live entity in w carrying A, B, C and D, split into deterministic chunks of opt.ChunkSize across up to opt.Workers goroutines.
//
// Iteration drives from the smallest of the four sparse sets (breaking ties in parameter order).
// fn may write only *A, *B, *C and *D of the entity it is handed; it must not spawn, destroy, add or remove components, or record on World.Commands.
// Structural mutations during the call panic in development builds and are refused under -tags release. On js/wasm or with Workers == 1 it runs inline with no goroutines and no allocations.
func ParEach4[A, B, C, D any](w *World, opt ParOptions, fn func(Entity, *A, *B, *C, *D)) {
	if w == nil || fn == nil {
		return
	}
	sa := existingStore[A](w)
	if sa == nil || len(sa.dense) == 0 {
		return
	}
	sb := existingStore[B](w)
	if sb == nil || len(sb.dense) == 0 {
		return
	}
	sc := existingStore[C](w)
	if sc == nil || len(sc.dense) == 0 {
		return
	}
	sd := existingStore[D](w)
	if sd == nil || len(sd.dense) == 0 {
		return
	}
	sa.iterDepth.Add(1)
	sb.iterDepth.Add(1)
	sc.iterDepth.Add(1)
	sd.iterDepth.Add(1)
	w.queryDepth.Add(1)
	w.parDepth.Add(1)
	defer func() {
		w.parDepth.Add(-1)
		w.queryDepth.Add(-1)
		sd.iterDepth.Add(-1)
		sc.iterDepth.Add(-1)
		sb.iterDepth.Add(-1)
		sa.iterDepth.Add(-1)
	}()

	driver, n := 0, len(sa.dense)
	if len(sb.dense) < n {
		driver, n = 1, len(sb.dense)
	}
	if len(sc.dense) < n {
		driver, n = 2, len(sc.dense)
	}
	if len(sd.dense) < n {
		driver, n = 3, len(sd.dense)
	}
	chunkSize, numChunks := resolveParChunking(opt.ChunkSize, n)
	workers := resolveParWorkers(opt.Workers)
	if parWebSerialOnly || workers <= 1 || numChunks <= 1 {
		var dense []Entity
		switch driver {
		case 0:
			dense = sa.dense
		case 1:
			dense = sb.dense
		case 2:
			dense = sc.dense
		default:
			dense = sd.dense
		}
		for i := 0; i < n; i++ {
			e := dense[i]
			ja, okA := sa.denseIndex(e)
			jb, okB := sb.denseIndex(e)
			jc, okC := sc.denseIndex(e)
			jd, okD := sd.denseIndex(e)
			if okA && okB && okC && okD {
				fn(e, &sa.values[ja], &sb.values[jb], &sc.values[jc], &sd.values[jd])
			}
		}
		return
	}

	fl, r := acquireParRunner[parEach4Runner[A, B, C, D]]()
	r.sa = sa
	r.sb = sb
	r.sc = sc
	r.sd = sd
	r.fn = fn
	r.chunkSize = chunkSize
	r.driver = driver
	defer func() {
		r.sa = nil
		r.sb = nil
		r.sc = nil
		r.sd = nil
		r.fn = nil
		releaseParRunner(fl, r)
	}()
	parDispatch(workers, numChunks, r)
}

type parEach4Runner[A, B, C, D any] struct {
	sa        *Store[A]
	sb        *Store[B]
	sc        *Store[C]
	sd        *Store[D]
	fn        func(Entity, *A, *B, *C, *D)
	chunkSize int
	driver    int
}

func (r *parEach4Runner[A, B, C, D]) runChunk(chunkIdx int) {
	sa, sb, sc, sd, fn := r.sa, r.sb, r.sc, r.sd, r.fn
	var dense []Entity
	switch r.driver {
	case 0:
		dense = sa.dense
	case 1:
		dense = sb.dense
	case 2:
		dense = sc.dense
	default:
		dense = sd.dense
	}
	start, end := parChunkBounds(chunkIdx, r.chunkSize, len(dense))
	for i := start; i < end; i++ {
		e := dense[i]
		ja, okA := sa.denseIndex(e)
		jb, okB := sb.denseIndex(e)
		jc, okC := sc.denseIndex(e)
		jd, okD := sd.denseIndex(e)
		if okA && okB && okC && okD {
			fn(e, &sa.values[ja], &sb.values[jb], &sc.values[jc], &sd.values[jd])
		}
	}
}

// ParReduce1 computes one partial result per chunk of opt.ChunkSize entities carrying A and combines non-empty chunk results in ascending chunk order.
//
// Chunk boundaries depend only on dense order and opt.ChunkSize, and combine runs in ascending chunk order on every worker count (including Workers == 1 and js/wasm), so the returned value is identical regardless of worker count.
// part may write only *A of the entity it is handed; structural mutations during the call panic in development builds and are refused under -tags release.
func ParReduce1[A, R any](w *World, opt ParOptions, part func(Entity, *A, R) R, combine func(R, R) R) R {
	var zero R
	if w == nil || part == nil || combine == nil {
		return zero
	}
	sa := existingStore[A](w)
	if sa == nil || len(sa.dense) == 0 {
		return zero
	}
	sa.iterDepth.Add(1)
	w.queryDepth.Add(1)
	w.parDepth.Add(1)
	defer func() {
		w.parDepth.Add(-1)
		w.queryDepth.Add(-1)
		sa.iterDepth.Add(-1)
	}()

	n := len(sa.dense)
	chunkSize, numChunks := resolveParChunking(opt.ChunkSize, n)
	workers := resolveParWorkers(opt.Workers)
	if parWebSerialOnly || workers <= 1 || numChunks <= 1 {
		var result R
		hasResult := false
		dense, values := sa.dense, sa.values
		for start := 0; start < n; {
			end := n
			if chunkSize < n-start {
				end = start + chunkSize
			}
			var acc R
			for i := start; i < end; i++ {
				acc = part(dense[i], &values[i], acc)
			}
			if !hasResult {
				result = acc
				hasResult = true
			} else {
				result = combine(result, acc)
			}
			start = end
		}
		return result
	}

	fl, r := acquireParRunner[parReduce1Runner[A, R]]()
	r.sa = sa
	r.part = part
	r.chunkSize = chunkSize
	ensureParReduceBufs(&r.partials, &r.hasPartial, numChunks)
	defer func() {
		releaseParReduceBufs(&r.partials, &r.hasPartial)
		r.sa = nil
		r.part = nil
		releaseParRunner(fl, r)
	}()
	parDispatch(workers, numChunks, r)
	return parReduceCombine(r.partials, r.hasPartial, combine)
}

type parReduce1Runner[A, R any] struct {
	sa         *Store[A]
	part       func(Entity, *A, R) R
	chunkSize  int
	partials   []R
	hasPartial []bool
}

func (r *parReduce1Runner[A, R]) runChunk(chunkIdx int) {
	dense := r.sa.dense
	values := r.sa.values
	start, end := parChunkBounds(chunkIdx, r.chunkSize, len(dense))
	if start >= end {
		return
	}
	var acc R
	part := r.part
	for i := start; i < end; i++ {
		acc = part(dense[i], &values[i], acc)
	}
	r.partials[chunkIdx] = acc
	r.hasPartial[chunkIdx] = true
}

// ParReduce2 computes one partial result per chunk of opt.ChunkSize entities carrying A and B and combines non-empty chunk results in ascending chunk order.
//
// Iteration drives from the smaller sparse set (breaking ties toward A), chunk boundaries depend only on dense order and opt.ChunkSize, and combine runs in ascending chunk order on every worker count (including Workers == 1 and js/wasm), so the returned value is identical regardless of worker count.
// part may write only *A and *B of the entity it is handed; structural mutations during the call panic in development builds and are refused under -tags release.
func ParReduce2[A, B, R any](w *World, opt ParOptions, part func(Entity, *A, *B, R) R, combine func(R, R) R) R {
	var zero R
	if w == nil || part == nil || combine == nil {
		return zero
	}
	sa := existingStore[A](w)
	if sa == nil || len(sa.dense) == 0 {
		return zero
	}
	sb := existingStore[B](w)
	if sb == nil || len(sb.dense) == 0 {
		return zero
	}
	sa.iterDepth.Add(1)
	sb.iterDepth.Add(1)
	w.queryDepth.Add(1)
	w.parDepth.Add(1)
	defer func() {
		w.parDepth.Add(-1)
		w.queryDepth.Add(-1)
		sb.iterDepth.Add(-1)
		sa.iterDepth.Add(-1)
	}()

	driverA := len(sa.dense) <= len(sb.dense)
	n := len(sb.dense)
	if driverA {
		n = len(sa.dense)
	}
	chunkSize, numChunks := resolveParChunking(opt.ChunkSize, n)
	workers := resolveParWorkers(opt.Workers)
	if parWebSerialOnly || workers <= 1 || numChunks <= 1 {
		var result R
		hasResult := false
		for start := 0; start < n; {
			end := n
			if chunkSize < n-start {
				end = start + chunkSize
			}
			var acc R
			hit := false
			if driverA {
				for i := start; i < end; i++ {
					e := sa.dense[i]
					if jb, ok := sb.denseIndex(e); ok {
						acc = part(e, &sa.values[i], &sb.values[jb], acc)
						hit = true
					}
				}
			} else {
				for i := start; i < end; i++ {
					e := sb.dense[i]
					if ja, ok := sa.denseIndex(e); ok {
						acc = part(e, &sa.values[ja], &sb.values[i], acc)
						hit = true
					}
				}
			}
			if hit {
				if !hasResult {
					result = acc
					hasResult = true
				} else {
					result = combine(result, acc)
				}
			}
			start = end
		}
		return result
	}

	fl, r := acquireParRunner[parReduce2Runner[A, B, R]]()
	r.sa = sa
	r.sb = sb
	r.part = part
	r.chunkSize = chunkSize
	r.driverA = driverA
	ensureParReduceBufs(&r.partials, &r.hasPartial, numChunks)
	defer func() {
		releaseParReduceBufs(&r.partials, &r.hasPartial)
		r.sa = nil
		r.sb = nil
		r.part = nil
		releaseParRunner(fl, r)
	}()
	parDispatch(workers, numChunks, r)
	return parReduceCombine(r.partials, r.hasPartial, combine)
}

type parReduce2Runner[A, B, R any] struct {
	sa         *Store[A]
	sb         *Store[B]
	part       func(Entity, *A, *B, R) R
	chunkSize  int
	driverA    bool
	partials   []R
	hasPartial []bool
}

func (r *parReduce2Runner[A, B, R]) runChunk(chunkIdx int) {
	sa, sb, part := r.sa, r.sb, r.part
	var acc R
	hit := false
	if r.driverA {
		start, end := parChunkBounds(chunkIdx, r.chunkSize, len(sa.dense))
		for i := start; i < end; i++ {
			e := sa.dense[i]
			if jb, ok := sb.denseIndex(e); ok {
				acc = part(e, &sa.values[i], &sb.values[jb], acc)
				hit = true
			}
		}
	} else {
		start, end := parChunkBounds(chunkIdx, r.chunkSize, len(sb.dense))
		for i := start; i < end; i++ {
			e := sb.dense[i]
			if ja, ok := sa.denseIndex(e); ok {
				acc = part(e, &sa.values[ja], &sb.values[i], acc)
				hit = true
			}
		}
	}
	if hit {
		r.partials[chunkIdx] = acc
		r.hasPartial[chunkIdx] = true
	}
}

// ParReduce3 computes one partial result per chunk of opt.ChunkSize entities carrying A, B and C and combines non-empty chunk results in ascending chunk order.
//
// Iteration drives from the smallest of the three sparse sets (breaking ties in parameter order), chunk boundaries depend only on dense order and opt.ChunkSize, and combine runs in ascending chunk order on every worker count (including Workers == 1 and js/wasm), so the returned value is identical regardless of worker count.
// part may write only *A, *B and *C of the entity it is handed; structural mutations during the call panic in development builds and are refused under -tags release.
func ParReduce3[A, B, C, R any](w *World, opt ParOptions, part func(Entity, *A, *B, *C, R) R, combine func(R, R) R) R {
	var zero R
	if w == nil || part == nil || combine == nil {
		return zero
	}
	sa := existingStore[A](w)
	if sa == nil || len(sa.dense) == 0 {
		return zero
	}
	sb := existingStore[B](w)
	if sb == nil || len(sb.dense) == 0 {
		return zero
	}
	sc := existingStore[C](w)
	if sc == nil || len(sc.dense) == 0 {
		return zero
	}
	sa.iterDepth.Add(1)
	sb.iterDepth.Add(1)
	sc.iterDepth.Add(1)
	w.queryDepth.Add(1)
	w.parDepth.Add(1)
	defer func() {
		w.parDepth.Add(-1)
		w.queryDepth.Add(-1)
		sc.iterDepth.Add(-1)
		sb.iterDepth.Add(-1)
		sa.iterDepth.Add(-1)
	}()

	driver, n := 0, len(sa.dense)
	if len(sb.dense) < n {
		driver, n = 1, len(sb.dense)
	}
	if len(sc.dense) < n {
		driver, n = 2, len(sc.dense)
	}
	chunkSize, numChunks := resolveParChunking(opt.ChunkSize, n)
	workers := resolveParWorkers(opt.Workers)
	if parWebSerialOnly || workers <= 1 || numChunks <= 1 {
		var result R
		hasResult := false
		for start := 0; start < n; {
			end := n
			if chunkSize < n-start {
				end = start + chunkSize
			}
			var acc R
			hit := false
			switch driver {
			case 0:
				for i := start; i < end; i++ {
					e := sa.dense[i]
					if jb, ok := sb.denseIndex(e); ok {
						if jc, ok := sc.denseIndex(e); ok {
							acc = part(e, &sa.values[i], &sb.values[jb], &sc.values[jc], acc)
							hit = true
						}
					}
				}
			case 1:
				for i := start; i < end; i++ {
					e := sb.dense[i]
					if ja, ok := sa.denseIndex(e); ok {
						if jc, ok := sc.denseIndex(e); ok {
							acc = part(e, &sa.values[ja], &sb.values[i], &sc.values[jc], acc)
							hit = true
						}
					}
				}
			default:
				for i := start; i < end; i++ {
					e := sc.dense[i]
					if ja, ok := sa.denseIndex(e); ok {
						if jb, ok := sb.denseIndex(e); ok {
							acc = part(e, &sa.values[ja], &sb.values[jb], &sc.values[i], acc)
							hit = true
						}
					}
				}
			}
			if hit {
				if !hasResult {
					result = acc
					hasResult = true
				} else {
					result = combine(result, acc)
				}
			}
			start = end
		}
		return result
	}

	fl, r := acquireParRunner[parReduce3Runner[A, B, C, R]]()
	r.sa = sa
	r.sb = sb
	r.sc = sc
	r.part = part
	r.chunkSize = chunkSize
	r.driver = driver
	ensureParReduceBufs(&r.partials, &r.hasPartial, numChunks)
	defer func() {
		releaseParReduceBufs(&r.partials, &r.hasPartial)
		r.sa = nil
		r.sb = nil
		r.sc = nil
		r.part = nil
		releaseParRunner(fl, r)
	}()
	parDispatch(workers, numChunks, r)
	return parReduceCombine(r.partials, r.hasPartial, combine)
}

type parReduce3Runner[A, B, C, R any] struct {
	sa         *Store[A]
	sb         *Store[B]
	sc         *Store[C]
	part       func(Entity, *A, *B, *C, R) R
	chunkSize  int
	driver     int
	partials   []R
	hasPartial []bool
}

func (r *parReduce3Runner[A, B, C, R]) runChunk(chunkIdx int) {
	sa, sb, sc, part := r.sa, r.sb, r.sc, r.part
	var acc R
	hit := false
	switch r.driver {
	case 0:
		start, end := parChunkBounds(chunkIdx, r.chunkSize, len(sa.dense))
		for i := start; i < end; i++ {
			e := sa.dense[i]
			if jb, ok := sb.denseIndex(e); ok {
				if jc, ok := sc.denseIndex(e); ok {
					acc = part(e, &sa.values[i], &sb.values[jb], &sc.values[jc], acc)
					hit = true
				}
			}
		}
	case 1:
		start, end := parChunkBounds(chunkIdx, r.chunkSize, len(sb.dense))
		for i := start; i < end; i++ {
			e := sb.dense[i]
			if ja, ok := sa.denseIndex(e); ok {
				if jc, ok := sc.denseIndex(e); ok {
					acc = part(e, &sa.values[ja], &sb.values[i], &sc.values[jc], acc)
					hit = true
				}
			}
		}
	default:
		start, end := parChunkBounds(chunkIdx, r.chunkSize, len(sc.dense))
		for i := start; i < end; i++ {
			e := sc.dense[i]
			if ja, ok := sa.denseIndex(e); ok {
				if jb, ok := sb.denseIndex(e); ok {
					acc = part(e, &sa.values[ja], &sb.values[jb], &sc.values[i], acc)
					hit = true
				}
			}
		}
	}
	if hit {
		r.partials[chunkIdx] = acc
		r.hasPartial[chunkIdx] = true
	}
}

// ParReduce4 computes one partial result per chunk of opt.ChunkSize entities carrying A, B, C and D and combines non-empty chunk results in ascending chunk order.
//
// Iteration drives from the smallest of the four sparse sets (breaking ties in parameter order), chunk boundaries depend only on dense order and opt.ChunkSize, and combine runs in ascending chunk order on every worker count (including Workers == 1 and js/wasm), so the returned value is identical regardless of worker count.
// part may write only *A, *B, *C and *D of the entity it is handed; structural mutations during the call panic in development builds and are refused under -tags release.
func ParReduce4[A, B, C, D, R any](w *World, opt ParOptions, part func(Entity, *A, *B, *C, *D, R) R, combine func(R, R) R) R {
	var zero R
	if w == nil || part == nil || combine == nil {
		return zero
	}
	sa := existingStore[A](w)
	if sa == nil || len(sa.dense) == 0 {
		return zero
	}
	sb := existingStore[B](w)
	if sb == nil || len(sb.dense) == 0 {
		return zero
	}
	sc := existingStore[C](w)
	if sc == nil || len(sc.dense) == 0 {
		return zero
	}
	sd := existingStore[D](w)
	if sd == nil || len(sd.dense) == 0 {
		return zero
	}
	sa.iterDepth.Add(1)
	sb.iterDepth.Add(1)
	sc.iterDepth.Add(1)
	sd.iterDepth.Add(1)
	w.queryDepth.Add(1)
	w.parDepth.Add(1)
	defer func() {
		w.parDepth.Add(-1)
		w.queryDepth.Add(-1)
		sd.iterDepth.Add(-1)
		sc.iterDepth.Add(-1)
		sb.iterDepth.Add(-1)
		sa.iterDepth.Add(-1)
	}()

	driver, n := 0, len(sa.dense)
	if len(sb.dense) < n {
		driver, n = 1, len(sb.dense)
	}
	if len(sc.dense) < n {
		driver, n = 2, len(sc.dense)
	}
	if len(sd.dense) < n {
		driver, n = 3, len(sd.dense)
	}
	chunkSize, numChunks := resolveParChunking(opt.ChunkSize, n)
	workers := resolveParWorkers(opt.Workers)
	if parWebSerialOnly || workers <= 1 || numChunks <= 1 {
		var dense []Entity
		switch driver {
		case 0:
			dense = sa.dense
		case 1:
			dense = sb.dense
		case 2:
			dense = sc.dense
		default:
			dense = sd.dense
		}
		var result R
		hasResult := false
		for start := 0; start < n; {
			end := n
			if chunkSize < n-start {
				end = start + chunkSize
			}
			var acc R
			hit := false
			for i := start; i < end; i++ {
				e := dense[i]
				ja, okA := sa.denseIndex(e)
				jb, okB := sb.denseIndex(e)
				jc, okC := sc.denseIndex(e)
				jd, okD := sd.denseIndex(e)
				if okA && okB && okC && okD {
					acc = part(e, &sa.values[ja], &sb.values[jb], &sc.values[jc], &sd.values[jd], acc)
					hit = true
				}
			}
			if hit {
				if !hasResult {
					result = acc
					hasResult = true
				} else {
					result = combine(result, acc)
				}
			}
			start = end
		}
		return result
	}

	fl, r := acquireParRunner[parReduce4Runner[A, B, C, D, R]]()
	r.sa = sa
	r.sb = sb
	r.sc = sc
	r.sd = sd
	r.part = part
	r.chunkSize = chunkSize
	r.driver = driver
	ensureParReduceBufs(&r.partials, &r.hasPartial, numChunks)
	defer func() {
		releaseParReduceBufs(&r.partials, &r.hasPartial)
		r.sa = nil
		r.sb = nil
		r.sc = nil
		r.sd = nil
		r.part = nil
		releaseParRunner(fl, r)
	}()
	parDispatch(workers, numChunks, r)
	return parReduceCombine(r.partials, r.hasPartial, combine)
}

type parReduce4Runner[A, B, C, D, R any] struct {
	sa         *Store[A]
	sb         *Store[B]
	sc         *Store[C]
	sd         *Store[D]
	part       func(Entity, *A, *B, *C, *D, R) R
	chunkSize  int
	driver     int
	partials   []R
	hasPartial []bool
}

func (r *parReduce4Runner[A, B, C, D, R]) runChunk(chunkIdx int) {
	sa, sb, sc, sd, part := r.sa, r.sb, r.sc, r.sd, r.part
	var dense []Entity
	switch r.driver {
	case 0:
		dense = sa.dense
	case 1:
		dense = sb.dense
	case 2:
		dense = sc.dense
	default:
		dense = sd.dense
	}
	start, end := parChunkBounds(chunkIdx, r.chunkSize, len(dense))
	var acc R
	hit := false
	for i := start; i < end; i++ {
		e := dense[i]
		ja, okA := sa.denseIndex(e)
		jb, okB := sb.denseIndex(e)
		jc, okC := sc.denseIndex(e)
		jd, okD := sd.denseIndex(e)
		if okA && okB && okC && okD {
			acc = part(e, &sa.values[ja], &sb.values[jb], &sc.values[jc], &sd.values[jd], acc)
			hit = true
		}
	}
	if hit {
		r.partials[chunkIdx] = acc
		r.hasPartial[chunkIdx] = true
	}
}
