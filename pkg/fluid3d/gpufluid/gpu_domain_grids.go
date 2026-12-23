package gpufluid

import (
	"encoding/binary"
	"fmt"
	"math"
	"slices"

	"github.com/nsgo-dev/nsgo/gpu"
)

// Grids holds a GPUDomain's simulation fields at cell centers. Every slice has NX*NY*NZ entries indexed i + NX*(j + NY*k), the layout of fluid3d.Domain's scalar grids.
type Grids struct {
	Density     []float32
	Temperature []float32
	// Fuel and Flame are nil unless the domain's Config.FireEnabled.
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

// ReadGrids copies every grid back to the CPU and passes them to fn. Grids reflect all work submitted before the call, so submit the encoder of the last Step or WriteGrid first.
//
// On the GPU path the copy is asynchronous, as gpu.Device.ReadBuffer is: fn runs on the engine goroutine, or, on a standalone renderer, during its WaitIdle. Each call reads about 28 bytes per cell (16 for the scalars, 4 per velocity face; 7 MiB at 64^3) and waits for the GPU to finish the queued steps, so it stalls the pipeline; read every step only when the results are needed every step. On the CPU fallback fn runs before ReadGrids returns.
func (g *GPUDomain) ReadGrids(fn func(Grids, error)) {
	if fn == nil {
		return
	}
	if g == nil || g.closed {
		fn(Grids{}, gpu.Error{Code: gpu.ErrDeviceLost, Message: "gpufluid: GPUDomain is closed"})
		return
	}
	if !g.gpuActive {
		fn(g.cpuGrids(), nil)
		return
	}
	var scalars, vel []byte
	var firstErr error
	pending := 2
	done := func() {
		pending--
		if pending > 0 {
			return
		}
		if firstErr != nil {
			fn(Grids{}, firstErr)
			return
		}
		fn(g.decodeGrids(scalars, vel), nil)
	}
	read := func(buf *gpu.Buffer, size uint64, dst *[]byte) {
		g.dev.ReadBuffer(buf, 0, size, func(data []byte, err error) {
			if err == nil && uint64(len(data)) != size {
				err = fmt.Errorf("gpufluid: ReadBuffer returned %d bytes, want %d", len(data), size)
			}
			if err != nil && firstErr == nil {
				firstErr = err
			}
			*dst = slices.Clone(data)
			done()
		})
	}
	read(g.scalarA, uint64(g.nx*g.ny*g.nz)*16, &scalars)
	read(g.velA, uint64(g.faceCount())*4, &vel)
}

func (g *GPUDomain) decodeGrids(scalars, vel []byte) Grids {
	n := g.nx * g.ny * g.nz
	out := Grids{
		Density:     make([]float32, n),
		Temperature: make([]float32, n),
	}
	fire := g.cfg.FireEnabled()
	if fire {
		out.Fuel = make([]float32, n)
		out.Flame = make([]float32, n)
	}
	f32 := func(b []byte, off int) float32 {
		return math.Float32frombits(binary.LittleEndian.Uint32(b[off:]))
	}
	for i := range n {
		off := i * 16
		out.Density[i] = f32(scalars, off)
		out.Temperature[i] = f32(scalars, off+4)
		if fire {
			out.Fuel[i] = f32(scalars, off+8)
			out.Flame[i] = f32(scalars, off+12)
		}
	}
	faces := make([]float32, g.faceCount())
	for i := range faces {
		faces[i] = f32(vel, i*4)
	}
	uLen := (g.nx + 1) * g.ny * g.nz
	vLen := g.nx * (g.ny + 1) * g.nz
	out.VelX, out.VelY, out.VelZ = cellVelocities(g.nx, g.ny, g.nz, faces[:uLen], faces[uLen:uLen+vLen], faces[uLen+vLen:])
	return out
}

func (g *GPUDomain) cpuGrids() Grids {
	d := g.cpuDomain
	out := Grids{
		Density:     slices.Clone(d.Density()),
		Temperature: slices.Clone(d.Temperature()),
		Fuel:        slices.Clone(d.Fuel()),
		Flame:       slices.Clone(d.Flame()),
	}
	out.VelX, out.VelY, out.VelZ = cellVelocities(g.nx, g.ny, g.nz, d.VelX(), d.VelY(), d.VelZ())
	return out
}

// cellVelocities averages fluid3d.Domain-layout MAC faces onto cell centers.
func cellVelocities(nx, ny, nz int, u, v, w []float32) (vx, vy, vz []float32) {
	n := nx * ny * nz
	vx, vy, vz = make([]float32, n), make([]float32, n), make([]float32, n)
	for k := range nz {
		for j := range ny {
			for i := range nx {
				c := i + nx*(j+ny*k)
				ui := i + (nx+1)*(j+ny*k)
				vi := i + nx*(j+(ny+1)*k)
				vx[c] = 0.5 * (u[ui] + u[ui+1])
				vy[c] = 0.5 * (v[vi] + v[vi+nx])
				vz[c] = 0.5 * (w[c] + w[c+nx*ny])
			}
		}
	}
	return vx, vy, vz
}

// WriteGrid replaces one grid with data, which must hold NX*NY*NZ finite values indexed i + NX*(j + NY*k), so callers can inject a baked field or apply their own forces between steps. Texture() keeps showing the previous state until the next Step or Reset.
//
// Velocity is stored on staggered faces, so a velocity grid is written to each face as the mean of the two cells it separates, and a wall face takes its one cell's value; reading it back returns that field averaged back onto the cells, which is smoother than data. Both paths convert the same way.
//
// On the GPU path WriteGrid uploads 4 bytes per cell and records one compute dispatch into enc; the upload happens when enc is submitted, so writing the same field twice before submitting keeps only the last data for both writes. On the CPU fallback enc may be nil and the write is immediate.
func (g *GPUDomain) WriteGrid(enc *gpu.Encoder, field GridField, data []float32) error {
	if g == nil || g.closed {
		return gpu.Error{Code: gpu.ErrDeviceLost, Message: "gpufluid: GPUDomain is closed"}
	}
	n := g.nx * g.ny * g.nz
	if int(field) >= gridFieldCount {
		return gpu.Error{Code: gpu.ErrInvalidDescriptor, Message: fmt.Sprintf("gpufluid: unknown grid field %d", field)}
	}
	if (field == GridFuel || field == GridFlame) && !g.cfg.FireEnabled() {
		return gpu.Error{Code: gpu.ErrInvalidDescriptor, Message: fmt.Sprintf("gpufluid: grid %s needs Config.ReactionSpeed > 0", field)}
	}
	if len(data) != n {
		return gpu.Error{Code: gpu.ErrInvalidDescriptor, Message: fmt.Sprintf("gpufluid: grid %s has %d values, want %d", field, len(data), n)}
	}
	for i, v := range data {
		if !isFinite32(v) {
			return gpu.Error{Code: gpu.ErrInvalidDescriptor, Message: fmt.Sprintf("gpufluid: grid %s value %d is not finite", field, i)}
		}
	}
	if !g.gpuActive {
		g.writeCPUGrid(field, data)
		return nil
	}
	if enc == nil {
		return gpu.Error{Code: gpu.ErrInvalidDescriptor, Message: "gpufluid: nil encoder on GPU grid write"}
	}
	if err := g.ensureWriteResources(); err != nil {
		return err
	}
	raw := make([]byte, n*4)
	for i, v := range data {
		putF32LE(raw[i*4:], v)
	}
	g.dev.WriteBuffer(g.stageBuf, uint64(field)*uint64(n)*4, raw)
	wx, wy, wz := g.faceDispatchDims()
	pass := enc.BeginComputePass()
	pass.SetPipeline(g.pipeWrite)
	pass.SetBindGroup(0, g.writeGroup, uint32(field)*g.uniformAlign)
	err := pass.Dispatch(wx, wy, wz)
	pass.End()
	return err
}

func (g *GPUDomain) writeCPUGrid(field GridField, data []float32) {
	d := g.cpuDomain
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

// encodeWriteFields returns one dynamic-offset uniform slot per GridField holding the field's index.
func encodeWriteFields(align uint32) []byte {
	b := make([]byte, gridFieldCount*int(align))
	for f := range gridFieldCount {
		binary.LittleEndian.PutUint32(b[f*int(align):], uint32(f))
	}
	return b
}
