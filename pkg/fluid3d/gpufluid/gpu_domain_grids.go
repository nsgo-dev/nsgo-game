package gpufluid

import (
	"encoding/binary"
	"fmt"
	"math"
	"runtime"
	"slices"
	"sync"

	"github.com/nsgo-dev/nsgo/gpu"
)

// Grids holds a GPUDomain's simulation fields at cell centers. Every slice has NX*NY*NZ entries indexed i + NX*(j + NY*k), the layout of fluid3d.Domain's scalar grids.
type Grids struct {
	Density     []float32
	Temperature []float32
	// Fuel and Flame are nil unless the domain's Config.FireEnabled. Every slice ReadGridFields was not asked for is nil.
	Fuel  []float32
	Flame []float32
	// VelX, VelY and VelZ are cell-centered velocities in domain-local meters per second: both paths store velocity on staggered faces, as fluid3d.Domain does, and report the average of each cell's two faces.
	VelX []float32
	VelY []float32
	VelZ []float32
}

// GridField names one grid for GPUDomain.WriteGrid.
type GridField uint8

const (
	// GridDensity is the smoke density grid.
	GridDensity GridField = iota
	// GridTemperature is the temperature grid.
	GridTemperature
	// GridFuel is the fuel grid; it exists only when Config.FireEnabled.
	GridFuel
	// GridFlame is the burn intensity grid; it exists only when Config.FireEnabled, and every Step rewrites it.
	GridFlame
	// GridVelX is the X velocity grid.
	GridVelX
	// GridVelY is the Y velocity grid.
	GridVelY
	// GridVelZ is the Z velocity grid.
	GridVelZ

	gridFieldCount = int(GridVelZ) + 1
)

// String returns the field's name as error messages print it.
func (f GridField) String() string {
	switch f {
	case GridDensity:
		return "density"
	case GridTemperature:
		return "temperature"
	case GridFuel:
		return "fuel"
	case GridFlame:
		return "flame"
	case GridVelX:
		return "velX"
	case GridVelY:
		return "velY"
	case GridVelZ:
		return "velZ"
	}
	return "unknown"
}

func domainWriteLayoutDesc(label string) gpu.BindGroupLayoutDesc {
	return gpu.BindGroupLayoutDesc{
		Label: label + " write layout",
		Entries: []gpu.BindGroupLayoutEntry{
			{Binding: 0, Visibility: gpu.StageCompute, Type: gpu.BindingUniform},
			{Binding: 1, Visibility: gpu.StageCompute, Type: gpu.BindingUniform, HasDynamicOffset: true},
			{Binding: 2, Visibility: gpu.StageCompute, Type: gpu.BindingStorageRead},
			{Binding: 3, Visibility: gpu.StageCompute, Type: gpu.BindingStorage},
			{Binding: 4, Visibility: gpu.StageCompute, Type: gpu.BindingStorage},
		},
	}
}

// FaceVelocities holds a GPUDomain's velocities where the solver stores them, on the staggered faces normal to each axis, in domain-local meters per second and fluid3d.Domain's layout.
type FaceVelocities struct {
	// VelX has (NX+1)*NY*NZ entries indexed i + (NX+1)*(j + NY*k); face i lies between cells i-1 and i.
	VelX []float32
	// VelY has NX*(NY+1)*NZ entries indexed i + NX*(j + (NY+1)*k).
	VelY []float32
	// VelZ has NX*NY*(NZ+1) entries indexed i + NX*(j + NY*k).
	VelZ []float32
}

func domainReadLayoutDesc(label string) gpu.BindGroupLayoutDesc {
	return gpu.BindGroupLayoutDesc{
		Label: label + " read layout",
		Entries: []gpu.BindGroupLayoutEntry{
			{Binding: 0, Visibility: gpu.StageCompute, Type: gpu.BindingUniform},
			{Binding: 1, Visibility: gpu.StageCompute, Type: gpu.BindingUniform, HasDynamicOffset: true},
			{Binding: 2, Visibility: gpu.StageCompute, Type: gpu.BindingStorageRead},
			{Binding: 3, Visibility: gpu.StageCompute, Type: gpu.BindingStorage},
		},
	}
}

// ReadGrids copies every grid back to the CPU and passes them to fn. Grids reflect all work submitted before the call, so submit the encoder of the last Step or WriteGrid first.
//
// On the GPU path the copy is asynchronous, as gpu.Device.ReadBuffer is: fn runs on the engine goroutine, or, on a standalone renderer, during its WaitIdle. Each call reads 4 bytes per cell and grid (28 with fire, 20 without; 7 MiB at 64^3 with fire) and waits for the GPU to finish the queued steps, so it stalls the pipeline; read every step only when the results are needed every step, and name the grids you need with ReadGridFields. On the CPU fallback fn runs before ReadGrids returns.
func (g *GPUDomain) ReadGrids(fn func(Grids, error)) {
	fields := []GridField{GridDensity, GridTemperature, GridVelX, GridVelY, GridVelZ}
	if g != nil && g.cfg.FireEnabled() {
		fields = append(fields, GridFuel, GridFlame)
	}
	g.ReadGridFields(fn, fields...)
}

// ReadGridFields is ReadGrids for the named fields only; the other slices of the Grids passed to fn are nil. The GPU path reads back 4 bytes per cell for each scalar grid and 4 per face for each velocity grid. A field the domain does not have, such as GridFuel without fire, is an error.
func (g *GPUDomain) ReadGridFields(fn func(Grids, error), fields ...GridField) {
	if fn == nil {
		return
	}
	if g == nil || g.closed {
		fn(Grids{}, gpu.Error{Code: gpu.ErrDeviceLost, Message: "gpufluid: GPUDomain is closed"})
		return
	}
	var want [gridFieldCount]bool
	for _, f := range fields {
		if err := g.checkField(f); err != nil {
			fn(Grids{}, err)
			return
		}
		want[f] = true
	}
	if !g.gpuActive {
		fn(g.cpuGrids(want), nil)
		return
	}
	n := g.nx * g.ny * g.nz
	interleaved := want[GridDensity] && want[GridTemperature] && want[GridFuel] && want[GridFlame]
	if !interleaved && (want[GridDensity] || want[GridTemperature] || want[GridFuel] || want[GridFlame]) {
		if err := g.unpackScalars(want); err != nil {
			fn(Grids{}, err)
			return
		}
	}
	reads := g.gridReads(want, interleaved)
	g.readBuffers(reads, func(data [][]byte, err error) {
		if err != nil {
			fn(Grids{}, err)
			return
		}
		var out Grids
		if interleaved {
			for f := GridDensity; f <= GridFlame; f++ {
				*out.field(f) = decodeF32(data[0], n, int(f)*4, 16)
			}
			data = data[1:]
		}
		for f := range GridField(gridFieldCount) {
			if !want[f] || interleaved && f <= GridFlame {
				continue
			}
			if f <= GridFlame {
				*out.field(f) = decodeF32(data[0], n, 0, 4)
			} else {
				*out.field(f) = cellVelocity(g.nx, g.ny, g.nz, f, decodeF32(data[0], len(data[0])/4, 0, 4))
			}
			data = data[1:]
		}
		fn(out, nil)
	})
}

// gridReads lists the ranges that hold the wanted grids: all four scalars from scalarA when interleaved, else each from readBuf, then the faces of each velocity.
func (g *GPUDomain) gridReads(want [gridFieldCount]bool, interleaved bool) []bufferRead {
	size := uint64(g.nx) * uint64(g.ny) * uint64(g.nz) * 4
	var reads []bufferRead
	if interleaved {
		reads = append(reads, bufferRead{g.scalarA, 0, size * 4})
	}
	for f := range GridField(gridFieldCount) {
		switch {
		case !want[f] || interleaved && f <= GridFlame:
		case f <= GridFlame:
			reads = append(reads, bufferRead{g.readBuf, uint64(f) * size, size})
		default:
			first, count := g.faceRange(f)
			reads = append(reads, bufferRead{g.velA, uint64(first) * 4, uint64(count) * 4})
		}
	}
	return reads
}

// ReadFaceVelocities copies the staggered face velocities back to the CPU unaveraged and passes them to fn, with ReadGrids' timing. Writing them back with WriteFaceVelocity restores the velocity field bit for bit.
func (g *GPUDomain) ReadFaceVelocities(fn func(FaceVelocities, error)) {
	if fn == nil {
		return
	}
	if g == nil || g.closed {
		fn(FaceVelocities{}, gpu.Error{Code: gpu.ErrDeviceLost, Message: "gpufluid: GPUDomain is closed"})
		return
	}
	if !g.gpuActive {
		d := g.cpuDomain
		fn(FaceVelocities{VelX: slices.Clone(d.VelX()), VelY: slices.Clone(d.VelY()), VelZ: slices.Clone(d.VelZ())}, nil)
		return
	}
	g.readBuffers([]bufferRead{{g.velA, 0, uint64(g.faceCount()) * 4}}, func(data [][]byte, err error) {
		if err != nil {
			fn(FaceVelocities{}, err)
			return
		}
		grid := func(f GridField) []float32 {
			off, count := g.faceRange(f)
			return decodeF32(data[0][off*4:], count, 0, 4)
		}
		fn(FaceVelocities{VelX: grid(GridVelX), VelY: grid(GridVelY), VelZ: grid(GridVelZ)}, nil)
	})
}

// field returns the slice of g that holds f.
func (g *Grids) field(f GridField) *[]float32 {
	return [gridFieldCount]*[]float32{&g.Density, &g.Temperature, &g.Fuel, &g.Flame, &g.VelX, &g.VelY, &g.VelZ}[f]
}

// checkField reports a field that is unknown or that the domain does not have.
func (g *GPUDomain) checkField(field GridField) error {
	if int(field) >= gridFieldCount {
		return gpu.Error{Code: gpu.ErrInvalidDescriptor, Message: fmt.Sprintf("gpufluid: unknown grid field %d", field)}
	}
	if (field == GridFuel || field == GridFlame) && !g.cfg.FireEnabled() {
		return gpu.Error{Code: gpu.ErrInvalidDescriptor, Message: fmt.Sprintf("gpufluid: grid %s needs Config.ReactionSpeed > 0", field)}
	}
	return nil
}

// faceRange returns the first face and the face count of a velocity field in velA.
func (g *GPUDomain) faceRange(field GridField) (first, count int) {
	u, v, w := (g.nx+1)*g.ny*g.nz, g.nx*(g.ny+1)*g.nz, g.nx*g.ny*(g.nz+1)
	switch field {
	case GridVelX:
		return 0, u
	case GridVelY:
		return u, v
	}
	return u + v, w
}

// bufferRead is one range ReadBuffer copies back.
type bufferRead struct {
	buf          *gpu.Buffer
	offset, size uint64
}

// readBuffers reads every range and passes their bytes, in order, to fn once all have arrived, or the first error. The bytes are fn's own.
func (g *GPUDomain) readBuffers(reads []bufferRead, fn func([][]byte, error)) {
	if len(reads) == 0 {
		fn(nil, nil)
		return
	}
	out := make([][]byte, len(reads))
	var firstErr error
	pending := len(reads)
	for i, r := range reads {
		g.dev.ReadBuffer(r.buf, r.offset, r.size, func(data []byte, err error) {
			if err == nil && uint64(len(data)) != r.size {
				err = fmt.Errorf("gpufluid: ReadBuffer returned %d bytes, want %d", len(data), r.size)
			}
			if err != nil && firstErr == nil {
				firstErr = err
			}
			out[i] = slices.Clone(data)
			if pending--; pending > 0 {
				return
			}
			if firstErr != nil {
				fn(nil, firstErr)
				return
			}
			fn(out, nil)
		})
	}
}

// unpackScalars submits a pass that copies the wanted scalar grids out of scalarA into readBuf.
func (g *GPUDomain) unpackScalars(want [gridFieldCount]bool) error {
	if g.readGroup == nil {
		var err error
		if g.readBuf == nil {
			if g.readBuf, err = g.dev.CreateBuffer(g.cx, gpu.BufferDesc{
				Label: g.label + " grid read",
				Size:  uint64(g.nx) * uint64(g.ny) * uint64(g.nz) * 16,
				Usage: gpu.UsageStorage | gpu.UsageCopySrc,
			}); err != nil {
				return err
			}
		}
		if g.readGroup, err = g.dev.CreateBindGroupDesc(g.cx, gpu.BindGroupDesc{
			Label:  g.label + " readGroup",
			Layout: g.readLayout,
			Entries: []gpu.BindGroupEntry{
				{Binding: 0, Buffer: g.paramsBuf, Size: gpuFluidParamsSize},
				{Binding: 1, Buffer: g.writeFieldBuf, Size: 16},
				{Binding: 2, Buffer: g.scalarA},
				{Binding: 3, Buffer: g.readBuf},
			},
		}); err != nil {
			return err
		}
	}
	enc := g.dev.BeginEncoder()
	pass := enc.BeginComputePass()
	pass.SetPipeline(g.pipeRead)
	var err error
	for f := GridDensity; f <= GridFlame && err == nil; f++ {
		if want[f] {
			pass.SetBindGroup(0, g.readGroup, uint32(f)*g.uniformAlign)
			err = pass.Dispatch(uint32(g.nx+3)/4, uint32(g.ny+3)/4, uint32(g.nz+3)/4)
		}
	}
	pass.End()
	if err != nil {
		return err
	}
	g.dev.Submit(enc.Finish())
	return nil
}

// decodeF32 decodes n little-endian floats from b, the first at off and each stride bytes after the last.
func decodeF32(b []byte, n, off, stride int) []float32 {
	out := make([]float32, n)
	parallelRange(n, 1<<15, func(lo, hi int) {
		for i := lo; i < hi; i++ {
			out[i] = math.Float32frombits(binary.LittleEndian.Uint32(b[off+i*stride:]))
		}
	})
	return out
}

// parallelRange splits [0, n) between the available CPUs and calls fn for each part, on the calling goroutine alone when a part would be smaller than grain.
func parallelRange(n, grain int, fn func(lo, hi int)) {
	workers := min(runtime.GOMAXPROCS(0), n/max(grain, 1))
	if workers <= 1 {
		fn(0, n)
		return
	}
	var wg sync.WaitGroup
	for w := range workers {
		wg.Go(func() { fn(w*n/workers, (w+1)*n/workers) })
	}
	wg.Wait()
}

func (g *GPUDomain) cpuGrids(want [gridFieldCount]bool) Grids {
	d := g.cpuDomain
	var out Grids
	for f, src := range [gridFieldCount][]float32{d.Density(), d.Temperature(), d.Fuel(), d.Flame(), d.VelX(), d.VelY(), d.VelZ()} {
		if !want[f] {
			continue
		}
		if field := GridField(f); field <= GridFlame {
			*out.field(field) = slices.Clone(src)
		} else {
			*out.field(field) = cellVelocity(g.nx, g.ny, g.nz, field, src)
		}
	}
	return out
}

// cellVelocity averages one axis of fluid3d.Domain-layout MAC faces onto cell centers.
func cellVelocity(nx, ny, nz int, axis GridField, faces []float32) []float32 {
	out := make([]float32, nx*ny*nz)
	parallelRange(nz, max(1, (1<<15)/(nx*ny)), func(k0, k1 int) {
		for k := k0; k < k1; k++ {
			for j := range ny {
				row := nx * (j + ny*k)
				// first is the row's first face and step the distance to the face on each cell's other side.
				first, step := row, nx*ny
				switch axis {
				case GridVelX:
					first, step = (nx+1)*(j+ny*k), 1
				case GridVelY:
					first, step = nx*(j+(ny+1)*k), nx
				}
				for i := range nx {
					out[row+i] = 0.5 * (faces[first+i] + faces[first+i+step])
				}
			}
		}
	})
	return out
}

// WriteGrid replaces one grid with data, which must hold NX*NY*NZ finite values indexed i + NX*(j + NY*k), so callers can inject a baked field or apply their own forces between steps. Texture() keeps showing the previous state until the next Step or Reset.
//
// Velocity is stored on staggered faces, so a velocity grid is written to each face as the mean of the two cells it separates, and a wall face takes its one cell's value; reading it back returns that field averaged back onto the cells, which is smoother than data; WriteFaceVelocity writes the faces themselves. Both paths convert the same way.
//
// On the GPU path WriteGrid uploads 4 bytes per cell and records one compute dispatch into enc; the upload happens when enc is submitted, so writing the same field twice before submitting keeps only the last data for both writes. On the CPU fallback enc may be nil and the write is immediate.
func (g *GPUDomain) WriteGrid(enc *gpu.Encoder, field GridField, data []float32) error {
	return g.writeGrid(enc, field, data, gridReplace)
}

// AddGrid adds data to a scalar grid cell by cell, so an emitter can stamp density or heat without reading the grid back. It takes the scalar fields only; add velocity through ReadFaceVelocities and WriteFaceVelocity. Data, timing and errors are otherwise WriteGrid's, including that one submission holds one upload per field: writing, adding and taking the maximum of the same field each need their own submission.
func (g *GPUDomain) AddGrid(enc *gpu.Encoder, field GridField, data []float32) error {
	return g.writeGrid(enc, field, data, gridAdd)
}

// WriteGridMax raises each cell of a scalar grid to data where data is larger, as EmitReplace sources do. It is otherwise AddGrid.
func (g *GPUDomain) WriteGridMax(enc *gpu.Encoder, field GridField, data []float32) error {
	return g.writeGrid(enc, field, data, gridMax)
}

// gridWriteOp is how a grid write combines with the grid; write_grid reads the same numbers.
type gridWriteOp uint8

const (
	gridReplace gridWriteOp = iota
	gridAdd
	gridMax

	gridWriteOps = int(gridMax) + 1
)

func (g *GPUDomain) writeGrid(enc *gpu.Encoder, field GridField, data []float32, op gridWriteOp) error {
	if g == nil || g.closed {
		return gpu.Error{Code: gpu.ErrDeviceLost, Message: "gpufluid: GPUDomain is closed"}
	}
	if err := g.checkField(field); err != nil {
		return err
	}
	if op != gridReplace && field > GridFlame {
		return gpu.Error{Code: gpu.ErrInvalidDescriptor, Message: fmt.Sprintf("gpufluid: grid %s can only be replaced; add to it through ReadFaceVelocities and WriteFaceVelocity", field)}
	}
	n := g.nx * g.ny * g.nz
	if err := checkGridData(field, data, n); err != nil {
		return err
	}
	if !g.gpuActive {
		g.writeCPUGrid(field, data, op)
		return nil
	}
	if enc == nil {
		return gpu.Error{Code: gpu.ErrInvalidDescriptor, Message: "gpufluid: nil encoder on GPU grid write"}
	}
	if err := g.ensureWriteResources(); err != nil {
		return err
	}
	g.dev.WriteBuffer(g.stageBuf, uint64(field)*uint64(n)*4, encodeF32(data))
	wx, wy, wz := g.faceDispatchDims()
	pass := enc.BeginComputePass()
	pass.SetPipeline(g.pipeWrite)
	pass.SetBindGroup(0, g.writeGroup, uint32(int(op)*gridFieldCount+int(field))*g.uniformAlign)
	err := pass.Dispatch(wx, wy, wz)
	pass.End()
	return err
}

// WriteFaceVelocity replaces the velocities on the faces normal to one axis, GridVelX, GridVelY or GridVelZ, with data, laid out as that axis of FaceVelocities. The values are stored as they are, without WriteGrid's averaging. Timing and errors are otherwise WriteGrid's.
func (g *GPUDomain) WriteFaceVelocity(enc *gpu.Encoder, axis GridField, data []float32) error {
	if g == nil || g.closed {
		return gpu.Error{Code: gpu.ErrDeviceLost, Message: "gpufluid: GPUDomain is closed"}
	}
	if axis < GridVelX || axis > GridVelZ {
		return gpu.Error{Code: gpu.ErrInvalidDescriptor, Message: fmt.Sprintf("gpufluid: grid %s has no face velocities", axis)}
	}
	first, count := g.faceRange(axis)
	if err := checkGridData(axis, data, count); err != nil {
		return err
	}
	if !g.gpuActive {
		d := g.cpuDomain
		copy([][]float32{d.VelX(), d.VelY(), d.VelZ()}[axis-GridVelX], data)
		return nil
	}
	if enc == nil {
		return gpu.Error{Code: gpu.ErrInvalidDescriptor, Message: "gpufluid: nil encoder on GPU grid write"}
	}
	if g.faceStageBuf == nil {
		var err error
		if g.faceStageBuf, err = g.dev.CreateBuffer(g.cx, gpu.BufferDesc{
			Label: g.label + " face stage",
			Size:  uint64(g.faceCount()) * 4,
			Usage: gpu.UsageCopySrc | gpu.UsageCopyDst,
		}); err != nil {
			return err
		}
	}
	off, size := uint64(first)*4, uint64(count)*4
	g.dev.WriteBuffer(g.faceStageBuf, off, encodeF32(data))
	enc.CopyBufferToBuffer(g.faceStageBuf, off, g.velA, off, size)
	return nil
}

func checkGridData(field GridField, data []float32, want int) error {
	if len(data) != want {
		return gpu.Error{Code: gpu.ErrInvalidDescriptor, Message: fmt.Sprintf("gpufluid: grid %s has %d values, want %d", field, len(data), want)}
	}
	for i, v := range data {
		if !isFinite32(v) {
			return gpu.Error{Code: gpu.ErrInvalidDescriptor, Message: fmt.Sprintf("gpufluid: grid %s value %d is not finite", field, i)}
		}
	}
	return nil
}

func encodeF32(data []float32) []byte {
	raw := make([]byte, len(data)*4)
	for i, v := range data {
		putF32LE(raw[i*4:], v)
	}
	return raw
}

func (g *GPUDomain) writeCPUGrid(field GridField, data []float32, op gridWriteOp) {
	d := g.cpuDomain
	if op != gridReplace {
		dst := [][]float32{d.Density(), d.Temperature(), d.Fuel(), d.Flame()}[field]
		for i, v := range data {
			if op == gridAdd {
				dst[i] += v
			} else {
				dst[i] = max(dst[i], v)
			}
		}
		return
	}
	nx, ny, nz := g.nx, g.ny, g.nz
	switch field {
	case GridDensity:
		copy(d.Density(), data)
	case GridTemperature:
		copy(d.Temperature(), data)
	case GridFuel:
		copy(d.Fuel(), data)
	case GridFlame:
		copy(d.Flame(), data)
	case GridVelX:
		u := d.VelX()
		for k := range nz {
			for j := range ny {
				row := nx * (j + ny*k)
				uRow := (nx + 1) * (j + ny*k)
				u[uRow] = data[row]
				for i := 1; i < nx; i++ {
					u[uRow+i] = 0.5 * (data[row+i-1] + data[row+i])
				}
				u[uRow+nx] = data[row+nx-1]
			}
		}
	case GridVelY:
		v := d.VelY()
		for k := range nz {
			for i := range nx {
				vCol := i + nx*(ny+1)*k
				cCol := i + nx*ny*k
				v[vCol] = data[cCol]
				for j := 1; j < ny; j++ {
					v[vCol+j*nx] = 0.5 * (data[cCol+(j-1)*nx] + data[cCol+j*nx])
				}
				v[vCol+ny*nx] = data[cCol+(ny-1)*nx]
			}
		}
	case GridVelZ:
		w := d.VelZ()
		plane := nx * ny
		copy(w[:plane], data[:plane])
		for k := 1; k < nz; k++ {
			for c := range plane {
				w[k*plane+c] = 0.5 * (data[(k-1)*plane+c] + data[k*plane+c])
			}
		}
		copy(w[nz*plane:], data[(nz-1)*plane:])
	}
}

// ensureWriteResources allocates WriteGrid's staging buffer (4 bytes per cell per field) on first use.
func (g *GPUDomain) ensureWriteResources() error {
	if g.writeGroup != nil {
		return nil
	}
	n := uint64(g.nx) * uint64(g.ny) * uint64(g.nz)
	var err error
	if g.stageBuf, err = g.dev.CreateBuffer(g.cx, gpu.BufferDesc{
		Label: g.label + " grid stage",
		Size:  uint64(gridFieldCount) * n * 4,
		Usage: gpu.UsageStorage | gpu.UsageCopyDst,
	}); err != nil {
		return err
	}
	g.writeGroup, err = g.dev.CreateBindGroupDesc(g.cx, gpu.BindGroupDesc{
		Label:  g.label + " writeGroup",
		Layout: g.writeLayout,
		Entries: []gpu.BindGroupEntry{
			{Binding: 0, Buffer: g.paramsBuf, Size: gpuFluidParamsSize},
			{Binding: 1, Buffer: g.writeFieldBuf, Size: 16},
			{Binding: 2, Buffer: g.stageBuf},
			{Binding: 3, Buffer: g.scalarA},
			{Binding: 4, Buffer: g.velA},
		},
	})
	return err
}

// encodeWriteFields returns one dynamic-offset uniform slot per write operation and GridField, holding the field's index and the operation; the first gridFieldCount slots replace.
func encodeWriteFields(align uint32) []byte {
	b := make([]byte, gridWriteOps*gridFieldCount*int(align))
	for slot := range gridWriteOps * gridFieldCount {
		binary.LittleEndian.PutUint32(b[slot*int(align):], uint32(slot%gridFieldCount))
		binary.LittleEndian.PutUint32(b[slot*int(align)+4:], uint32(slot/gridFieldCount))
	}
	return b
}
