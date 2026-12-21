package fluid3d

import (
	"runtime"

	"github.com/nsgo-dev/nsgo-game/internal/workpool"
)

const liquidDotTileSize = 256

type liquidFuncRunner struct {
	fn func(task int)
}

func (r *liquidFuncRunner) RunTask(task int) { r.fn(task) }

func liquidChunkRange(total, chunks, task int) (int, int) {
	base := total / chunks
	rem := total % chunks
	if task < rem {
		lo := task * (base + 1)
		return lo, lo + base + 1
	}
	lo := rem*(base+1) + (task-rem)*base
	return lo, lo + base
}

func (d *LiquidDomain) activeWorkers() int {
	if d.Workers <= 1 || runtime.GOARCH == "wasm" {
		return 1
	}
	return min(d.Workers, max(64, runtime.GOMAXPROCS(0)*2))
}

func (d *LiquidDomain) runParallelRange(total int, fn func(lo, hi int)) {
	if total <= 0 {
		return
	}
	workers := d.activeWorkers()
	if workers <= 1 || total < 2 {
		fn(0, total)
		return
	}
	chunks := min(workers, total)
	runner := liquidFuncRunner{
		fn: func(task int) {
			lo, hi := liquidChunkRange(total, chunks, task)
			if lo < hi {
				fn(lo, hi)
			}
		},
	}
	workpool.Run(workers, chunks, &runner)
}

func (d *LiquidDomain) runParallelTasks(numTasks int, fn func(task int)) {
	if numTasks <= 0 {
		return
	}
	workers := d.activeWorkers()
	if workers <= 1 || numTasks == 1 {
		for t := range numTasks {
			fn(t)
		}
		return
	}
	runner := liquidFuncRunner{fn: fn}
	workpool.Run(workers, numTasks, &runner)
}

// bucketParticlesZ partitions particle indices [0, len(pos)) into NZ Z-slice buckets
// while preserving strict ascending particle index order inside every Z-slice.
// Results are bit-identical for any value of d.Workers.
func (d *LiquidDomain) bucketParticlesZ() {
	nPos := len(d.pos)
	nz := d.nz
	if len(d.zBucketStart) != nz+1 {
		d.zBucketStart = make([]int32, nz+1)
	}
	if cap(d.zBucketItems) < nPos {
		d.zBucketItems = make([]int32, nPos)
	}
	d.zBucketItems = d.zBucketItems[:nPos]
	if nPos == 0 {
		clear(d.zBucketStart)
		return
	}
	if cap(d.pZ) < nPos {
		d.pZ = make([]int32, nPos)
	}
	d.pZ = d.pZ[:nPos]

	workers := d.activeWorkers()
	chunks := 1
	if workers > 1 && nPos >= 2 {
		chunks = min(workers, nPos)
	}
	needCounts := chunks * nz
	if cap(d.localZCounts) < needCounts {
		d.localZCounts = make([]int32, needCounts)
	}
	localCounts := d.localZCounts[:needCounts]
	clear(localCounts)

	// Pass 1: classify each particle's Z-slice and build per-chunk Z histograms.
	d.runParallelTasks(chunks, func(cid int) {
		lo, hi := liquidChunkRange(nPos, chunks, cid)
		counts := localCounts[cid*nz : (cid+1)*nz]
		for i := lo; i < hi; i++ {
			gz := float32((d.pos[i][2] + d.half[2]) * d.invH[2])
			k := clampInt(int(gz), 0, nz-1)
			d.pZ[i] = int32(k)
			counts[k]++
		}
	})

	// Prefix sum across Z-slices, preserving chunk order (0..chunks-1) within each Z-slice
	// so particles appear in strict ascending index order inside every Z-slice bucket.
	var total int32
	for k := range nz {
		d.zBucketStart[k] = total
		for cid := range chunks {
			idx := cid*nz + k
			c := localCounts[idx]
			localCounts[idx] = total
			total += c
		}
	}
	d.zBucketStart[nz] = total

	// Pass 2: scatter particle indices into their Z-slice buckets in parallel.
	d.runParallelTasks(chunks, func(cid int) {
		lo, hi := liquidChunkRange(nPos, chunks, cid)
		offsets := localCounts[cid*nz : (cid+1)*nz]
		for i := lo; i < hi; i++ {
			k := d.pZ[i]
			pos := offsets[k]
			d.zBucketItems[pos] = int32(i)
			offsets[k] = pos + 1
		}
	})
}

// runZColorPasses runs fn(k) over all Z-slices k in [0, nz) in 3 disjoint color passes
// (k % 3 == 0, 1, 2). Because a trilinear splat from Z-slice k touches only Z-slices
// {k-1, k, k+1}, slices within the same color write to strictly disjoint Z-planes,
// yielding zero races and exact bit-identical floating-point addition order for any Workers.
func (d *LiquidDomain) runZColorPasses(fn func(k int)) {
	nz := d.nz
	for color := range 3 {
		count := (nz - color + 2) / 3
		if count <= 0 {
			continue
		}
		d.runParallelTasks(count, func(t int) {
			fn(color + t*3)
		})
	}
}
