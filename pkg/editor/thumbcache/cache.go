package thumbcache

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/draw"
	"image/png"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/nsgo-dev/nsgo-game/internal/atomicfile"
	"github.com/nsgo-dev/nsgo/gpu"
)

// Kind identifies how a thumbnail request should be decoded or rendered.
type Kind string

const (
	KindImage       Kind = "image"
	KindModel       Kind = "model"
	KindMesh        Kind = "mesh"
	KindMaterial    Kind = "material"
	KindParticles2D Kind = "particles2d"
	KindParticles3D Kind = "particles3d"
	KindPrefab      Kind = "prefab"
)

// KindForPath classifies a slash-separated project asset path into a renderable thumbnail Kind.
// Returns ("", false) for non-visual assets such as audio, fonts, or unknown extensions.
func KindForPath(rel string) (Kind, bool) {
	lower := strings.ToLower(strings.TrimSpace(rel))
	if lower == "" {
		return "", false
	}
	switch {
	case strings.HasSuffix(lower, ".material.yaml"), strings.HasSuffix(lower, ".material.yml"):
		return KindMaterial, true
	case strings.HasSuffix(lower, ".particles3d.yaml"), strings.HasSuffix(lower, ".particles3d.yml"):
		return KindParticles3D, true
	case strings.HasSuffix(lower, ".particles.yaml"), strings.HasSuffix(lower, ".particles.yml"),
		strings.HasSuffix(lower, ".emitter.yaml"), strings.HasSuffix(lower, ".emitter.yml"):
		return KindParticles2D, true
	case strings.HasSuffix(lower, ".prefab.yaml"), strings.HasSuffix(lower, ".prefab.yml"):
		return KindPrefab, true
	}
	switch strings.ToLower(path.Ext(lower)) {
	case ".glb", ".gltf", ".obj", ".stl":
		return KindModel, true
	case ".png", ".jpg", ".jpeg", ".gif", ".bmp", ".webp", ".ktx2", ".aseprite", ".ase":
		return KindImage, true
	default:
		return "", false
	}
}

// Request identifies one asset thumbnail to look up or render.
type Request struct {
	// Path is the project-relative slash-separated file path (empty for built-in Mesh primitives).
	Path string
	// Mesh names a built-in 3D primitive (e.g. "box", "sphere") when Kind is KindMesh.
	Mesh string
	// Kind selects the decoder or renderer.
	Kind Kind
}

// Key returns the stable cache lookup key for r.
func (r Request) Key() string {
	if r.Mesh != "" {
		return "mesh:" + r.Mesh
	}
	return r.Path
}

// Result holds the decoded or rendered thumbnail and its metadata.
type Result struct {
	Image        *image.RGBA
	SourceWidth  int
	SourceHeight int
	Hash         string
	Err          error
}

// Stats reports cumulative cache and rendering counters for diagnostics and tests.
type Stats struct {
	MemoryHits         int64
	DiskHits           int64
	Renders            int64
	SoftwareGPURenders int64
	Errors             int64
	Evictions          int64
}

// Config configures a [Service].
type Config struct {
	// ProjectRoot is the project root directory to which all asset reads are strictly confined.
	ProjectRoot string
	// CacheDir is the persistent disk cache directory (typically <ProjectRoot>/.nsgo/cache/thumbs).
	// When empty, the service caches thumbnails in memory only.
	CacheDir string
	// Size is the thumbnail edge length in pixels (defaults to DefaultSize = 128).
	Size int
	// Workers is the bounded worker goroutine count (defaults to min(4, max(1, GOMAXPROCS/2))).
	Workers int
	// MaxDiskBytes is the LRU byte budget for cached PNGs on disk (defaults to DefaultMaxDiskBytes).
	MaxDiskBytes int64
	// OnReady is called whenever a queued thumbnail finishes loading from disk cache or rendering. It runs on the worker goroutine before Wait can return, so it must not call Wait.
	OnReady func(key string)
}

const manifestFileName = "manifest.json"

type diskManifest struct {
	Version         int                 `json:"version"`
	RendererVersion string              `json:"rendererVersion"`
	Entries         []diskManifestEntry `json:"entries"`
}

type diskManifestEntry struct {
	Path             string `json:"path"`
	Kind             Kind   `json:"kind"`
	Hash             string `json:"hash"`
	File             string `json:"file"`
	SizeBytes        int64  `json:"sizeBytes"`
	SourceWidth      int    `json:"sourceWidth,omitempty"`
	SourceHeight     int    `json:"sourceHeight,omitempty"`
	LastUsedUnixNano int64  `json:"lastUsedUnixNano"`
}

type memEntry struct {
	res   Result
	stale bool
}

// Service manages off-UI-thread thumbnail decoding, software-GPU rendering, in-memory caching,
// and content-hashed disk persistence.
type Service struct {
	projectRoot  string
	cacheDir     string
	size         int
	workers      int
	maxDiskBytes int64
	onReady      func(key string)

	ctx    context.Context
	cancel context.CancelFunc

	mu        sync.Mutex
	cond      *sync.Cond
	closed    bool
	gen       uint64
	mem       map[string]*memEntry
	queuedGen map[string]uint64
	queue     []queuedJob
	inFlight  int
	idleCond  *sync.Cond

	diskMu        sync.Mutex
	diskEntries   map[string]diskManifestEntry // keyed by entry.Path
	manifestDirty bool
	closeFlush    sync.Once
	closeFlushErr error

	wg sync.WaitGroup

	memHits            atomic.Int64
	diskHits           atomic.Int64
	renders            atomic.Int64
	softwareGPURenders atomic.Int64
	errCount           atomic.Int64
	evictions          atomic.Int64
}

type queuedJob struct {
	req Request
	key string
	gen uint64
}

// New creates and starts a thumbnail Service with a bounded worker pool.
// Call Close to shut down workers cleanly and flush the disk manifest.
func New(cfg Config) *Service {
	size := cfg.Size
	if size <= 0 {
		size = DefaultSize
	}
	workers := cfg.Workers
	if workers <= 0 {
		workers = min(4, max(1, runtime.GOMAXPROCS(0)/2))
	}
	maxDisk := cfg.MaxDiskBytes
	if maxDisk <= 0 {
		maxDisk = DefaultMaxDiskBytes
	}

	ctx, cancel := context.WithCancel(context.Background())
	s := &Service{
		projectRoot:  cfg.ProjectRoot,
		cacheDir:     cfg.CacheDir,
		size:         size,
		workers:      workers,
		maxDiskBytes: maxDisk,
		onReady:      cfg.OnReady,
		ctx:          ctx,
		cancel:       cancel,
		gen:          1,
		mem:          make(map[string]*memEntry),
		queuedGen:    make(map[string]uint64),
		diskEntries:  make(map[string]diskManifestEntry),
	}
	s.cond = sync.NewCond(&s.mu)
	s.idleCond = sync.NewCond(&s.mu)

	if s.cacheDir != "" {
		s.loadDiskManifest()
	}

	s.wg.Add(workers)
	for range workers {
		go s.workerLoop()
	}
	return s
}

// Size returns the pixel dimension of thumbnails produced by s.
func (s *Service) Size() int {
	if s == nil {
		return DefaultSize
	}
	return s.size
}

// Stats returns a snapshot of cache hit, render, error, and eviction counters.
func (s *Service) Stats() Stats {
	if s == nil {
		return Stats{}
	}
	return Stats{
		MemoryHits:         s.memHits.Load(),
		DiskHits:           s.diskHits.Load(),
		Renders:            s.renders.Load(),
		SoftwareGPURenders: s.softwareGPURenders.Load(),
		Errors:             s.errCount.Load(),
		Evictions:          s.evictions.Load(),
	}
}

// Lookup checks the in-memory cache for req without performing any blocking I/O or decoding.
// On a fresh hit it returns (Result, true). On a miss (or a stale entry needing revalidation)
// it enqueues an asynchronous worker job and returns the last known Result (if any) with ready=false
// on a complete miss or ready=true while revalidating a previously rendered thumbnail.
func (s *Service) Lookup(req Request) (Result, bool) {
	if s == nil {
		return Result{Err: errors.New("thumbcache: nil service")}, true
	}
	key := req.Key()
	if key == "" {
		return Result{Err: errors.New("thumbcache: empty request key")}, true
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return Result{}, false
	}
	if ent, ok := s.mem[key]; ok {
		if !ent.stale {
			s.memHits.Add(1)
			return ent.res, true
		}
		// Revalidate in background at the current generation; keep showing the previous image until ready.
		if s.queuedGen[key] < s.gen {
			s.queuedGen[key] = s.gen
			s.queue = append(s.queue, queuedJob{req: req, key: key, gen: s.gen})
			s.cond.Signal()
		}
		return ent.res, ent.res.Image != nil || ent.res.Err != nil
	}
	if s.queuedGen[key] < s.gen {
		s.queuedGen[key] = s.gen
		s.queue = append(s.queue, queuedJob{req: req, key: key, gen: s.gen})
		s.cond.Signal()
	}
	return Result{}, false
}

// MarkAllStale marks every in-memory entry for background content-hash revalidation on the
// next Lookup without discarding the disk cache. Unchanged files hit the disk cache with
// zero software-GPU re-renders. Bumping generation ensures in-flight renders from an earlier
// generation cannot overwrite invalidated entries.
func (s *Service) MarkAllStale() {
	if s == nil {
		return
	}
	s.mu.Lock()
	s.gen++
	for _, ent := range s.mem {
		ent.stale = true
	}
	s.mu.Unlock()
}

// EvictPaths removes the specified keys from the in-memory cache (for example when files are deleted).
func (s *Service) EvictPaths(keys []string) {
	if s == nil || len(keys) == 0 {
		return
	}
	s.mu.Lock()
	s.gen++
	for _, k := range keys {
		delete(s.mem, k)
		delete(s.queuedGen, k)
	}
	s.mu.Unlock()
}

// RetainPaths removes in-memory entries whose keys are not in keep (keeping built-in mesh:* keys).
func (s *Service) RetainPaths(keep map[string]bool) {
	if s == nil {
		return
	}
	s.mu.Lock()
	evicted := false
	for k := range s.mem {
		if strings.HasPrefix(k, "mesh:") {
			continue
		}
		if !keep[k] {
			delete(s.mem, k)
			delete(s.queuedGen, k)
			evicted = true
		}
	}
	if evicted {
		s.gen++
	}
	s.mu.Unlock()
}

// Wait blocks until all currently queued and in-flight jobs finish and their OnReady callbacks return (or the service closes).
func (s *Service) Wait() {
	if s == nil {
		return
	}
	s.mu.Lock()
	for !s.closed && (len(s.queue) > 0 || s.inFlight > 0) {
		s.idleCond.Wait()
	}
	s.mu.Unlock()
	if s.cacheDir != "" {
		s.flushDiskManifest()
	}
}

// Close cancels pending work, waits for all workers to release their software GPU renderers
// and exit, and flushes the persistent disk manifest. Safe to call multiple times or concurrently:
// every caller waits until all workers have exited.
func (s *Service) Close() error {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	if !s.closed {
		s.closed = true
		s.queue = nil
		s.queuedGen = make(map[string]uint64)
		s.cancel()
		s.cond.Broadcast()
		s.idleCond.Broadcast()
	}
	s.mu.Unlock()

	s.wg.Wait()
	if s.cacheDir != "" {
		s.closeFlush.Do(func() {
			s.closeFlushErr = s.flushDiskManifest()
		})
		return s.closeFlushErr
	}
	return nil
}

func (s *Service) workerLoop() {
	defer s.wg.Done()
	var sr *gpu.SoftwareRenderer
	defer func() {
		if sr != nil {
			sr.Close()
		}
	}()

	ensureSR := func() *gpu.SoftwareRenderer {
		if sr == nil {
			sr = gpu.NewSoftwareRenderer(s.size, s.size, thumbDepthFormat)
		}
		return sr
	}

	for {
		s.mu.Lock()
		for !s.closed && len(s.queue) == 0 {
			s.cond.Wait()
		}
		if s.closed {
			s.mu.Unlock()
			return
		}
		job := s.queue[0]
		s.queue = s.queue[1:]
		s.inFlight++
		s.mu.Unlock()

		res, changed := s.processJob(job, ensureSR)

		var notifyKey string
		s.mu.Lock()
		if s.queuedGen[job.key] == job.gen {
			delete(s.queuedGen, job.key)
		}
		if !s.closed && job.gen == s.gen {
			prev := s.mem[job.key]
			s.mem[job.key] = &memEntry{res: res, stale: false}
			if changed || prev == nil || prev.res.Hash != res.Hash || (prev.res.Err == nil) != (res.Err == nil) {
				notifyKey = job.key
			}
		}
		s.mu.Unlock()

		if notifyKey != "" && s.onReady != nil && s.ctx.Err() == nil {
			s.onReady(notifyKey)
		}

		// The job stays in flight until onReady has run, so Wait returns only once every finished thumbnail has been reported.
		s.mu.Lock()
		s.inFlight--
		if len(s.queue) == 0 && s.inFlight == 0 {
			s.idleCond.Broadcast()
		}
		s.mu.Unlock()
	}
}

func (s *Service) processJob(job queuedJob, ensureSR func() *gpu.SoftwareRenderer) (res Result, changed bool) {
	defer func() {
		if r := recover(); r != nil {
			s.errCount.Add(1)
			res = Result{Err: fmt.Errorf("thumbcache: panic rendering %q: %v", job.key, r)}
			changed = true
		}
	}()

	if s.ctx.Err() != nil {
		return Result{Err: s.ctx.Err()}, false
	}

	hashHex, primary, _, err := computeContentHash(s.projectRoot, job.req, s.size)
	if err != nil {
		s.errCount.Add(1)
		return Result{Err: err}, true
	}

	// Fast path: if we already have the exact same content hash in memory, no disk read or render needed.
	s.mu.Lock()
	if prev, ok := s.mem[job.key]; ok && prev.res.Hash == hashHex && prev.res.Image != nil && prev.res.Err == nil {
		s.mu.Unlock()
		s.memHits.Add(1)
		return prev.res, false
	}
	s.mu.Unlock()

	// Check content-hashed persistent disk cache before touching any decoder or software GPU.
	if s.cacheDir != "" {
		if cached, ok := s.readDiskCache(job.key, hashHex); ok {
			s.diskHits.Add(1)
			return cached, true
		}
	}

	if s.ctx.Err() != nil {
		return Result{Err: s.ctx.Err()}, false
	}

	// Cache miss: decode or render off-thread.
	var (
		img    *image.RGBA
		srcW   int
		srcH   int
		used3D bool
	)
	switch job.req.Kind {
	case KindImage:
		img, srcW, srcH, err = decodeImageThumbnail(job.req.Path, primary, s.size)
	case KindMesh:
		used3D = true
		img, err = renderModelThumbnail(ensureSR(), s.size, s.projectRoot, "", job.req.Mesh, defaultOrbitYaw, defaultOrbitPitch)
		if err == nil && img != nil {
			srcW, srcH = img.Bounds().Dx(), img.Bounds().Dy()
		}
	case KindModel:
		used3D = true
		cleanRel, nerr := NormalizePath(job.req.Path)
		if nerr != nil {
			err = nerr
		} else {
			img, err = renderModelThumbnail(ensureSR(), s.size, s.projectRoot, cleanRel, "", defaultOrbitYaw, defaultOrbitPitch)
			if err == nil && img != nil {
				srcW, srcH = img.Bounds().Dx(), img.Bounds().Dy()
			}
		}
	case KindMaterial:
		used3D = true
		img, err = renderMaterialThumbnail(ensureSR(), s.size, s.projectRoot, primary, defaultMaterialOrbitYaw, defaultMaterialPitch)
		if err == nil && img != nil {
			srcW, srcH = img.Bounds().Dx(), img.Bounds().Dy()
		}
	case KindParticles2D:
		img, err = renderParticles2DThumbnail(primary, s.size)
		if err == nil && img != nil {
			srcW, srcH = img.Bounds().Dx(), img.Bounds().Dy()
		}
	case KindParticles3D:
		img, err = renderParticles3DThumbnail(s.projectRoot, primary, s.size)
		if err == nil && img != nil {
			srcW, srcH = img.Bounds().Dx(), img.Bounds().Dy()
		}
	case KindPrefab:
		img, used3D, err = renderPrefabThumbnail(ensureSR(), s.size, s.projectRoot, job.req.Path, primary)
		if err == nil && img != nil {
			srcW, srcH = img.Bounds().Dx(), img.Bounds().Dy()
		}
	default:
		err = fmt.Errorf("thumbcache: unsupported thumbnail kind %q", job.req.Kind)
	}

	if err != nil {
		s.errCount.Add(1)
		return Result{Hash: hashHex, Err: err}, true
	}
	s.renders.Add(1)
	if used3D {
		s.softwareGPURenders.Add(1)
	}
	res = Result{
		Image:        img,
		SourceWidth:  srcW,
		SourceHeight: srcH,
		Hash:         hashHex,
	}
	if s.cacheDir != "" && img != nil {
		s.writeDiskCache(job.key, job.req.Kind, res)
	}
	return res, true
}

func (s *Service) loadDiskManifest() {
	s.diskMu.Lock()
	defer s.diskMu.Unlock()
	manifestPath := filepath.Join(s.cacheDir, manifestFileName)
	raw, err := readFileBounded(manifestPath, maxDiskManifestBytes)
	if err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			s.purgeOrphanedDiskCacheLocked()
		}
		return
	}
	var m diskManifest
	if err := json.Unmarshal(raw, &m); err != nil {
		s.purgeOrphanedDiskCacheLocked()
		return
	}
	if m.Version != 1 || m.RendererVersion != RendererVersion {
		s.purgeOrphanedDiskCacheLocked()
		return
	}
	for _, e := range m.Entries {
		if e.Path != "" && e.Hash != "" && e.File != "" && filepath.Base(e.File) == e.File && !strings.ContainsAny(e.File, "/\\") {
			s.diskEntries[e.Path] = e
		}
	}
}

func (s *Service) purgeOrphanedDiskCacheLocked() {
	entries, err := os.ReadDir(s.cacheDir)
	if err != nil {
		return
	}
	for _, de := range entries {
		if de.IsDir() {
			continue
		}
		name := de.Name()
		if strings.HasSuffix(strings.ToLower(name), ".png") || name == manifestFileName {
			_ = os.Remove(filepath.Join(s.cacheDir, name))
		}
	}
}

func (s *Service) readDiskCache(key, hashHex string) (Result, bool) {
	s.diskMu.Lock()
	ent, ok := s.diskEntries[key]
	s.diskMu.Unlock()
	if !ok || ent.Hash != hashHex || ent.File == "" {
		return Result{}, false
	}
	// Ensure cache filename is a plain basename inside cacheDir.
	if filepath.Base(ent.File) != ent.File || strings.ContainsAny(ent.File, "/\\") {
		return Result{}, false
	}
	pngPath := filepath.Join(s.cacheDir, ent.File)
	raw, err := readFileBounded(pngPath, maxDiskPNGBytes)
	if err != nil {
		return Result{}, false
	}
	cfg, err := png.DecodeConfig(bytes.NewReader(raw))
	if err != nil || cfg.Width <= 0 || cfg.Height <= 0 ||
		cfg.Width > maxDiskPNGDim || cfg.Height > maxDiskPNGDim ||
		int64(cfg.Width)*int64(cfg.Height) > maxImagePixels {
		return Result{}, false
	}
	decoded, err := png.Decode(bytes.NewReader(raw))
	if err != nil {
		return Result{}, false
	}
	b := decoded.Bounds()
	if b.Dx() <= 0 || b.Dy() <= 0 || b.Dx() > maxDiskPNGDim || b.Dy() > maxDiskPNGDim {
		return Result{}, false
	}
	rgba, ok := decoded.(*image.RGBA)
	if !ok {
		rgba = image.NewRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
		draw.Draw(rgba, rgba.Bounds(), decoded, b.Min, draw.Src)
	}
	srcW, srcH := ent.SourceWidth, ent.SourceHeight
	if srcW <= 0 {
		srcW = b.Dx()
	}
	if srcH <= 0 {
		srcH = b.Dy()
	}

	s.diskMu.Lock()
	if cur, exists := s.diskEntries[key]; exists && cur.Hash == hashHex {
		cur.LastUsedUnixNano = time.Now().UnixNano()
		s.diskEntries[key] = cur
		s.manifestDirty = true
	}
	s.diskMu.Unlock()

	return Result{
		Image:        rgba,
		SourceWidth:  srcW,
		SourceHeight: srcH,
		Hash:         hashHex,
	}, true
}

func (s *Service) writeDiskCache(key string, kind Kind, res Result) {
	var buf bytes.Buffer
	if err := png.Encode(&buf, res.Image); err != nil {
		return
	}
	fileName := res.Hash + ".png"

	// Serialize all disk cache PNG writes, manifest writes, and LRU removals under diskMu
	// so concurrent workers never overwrite a newer manifest or remove a freshly written PNG.
	s.diskMu.Lock()
	defer s.diskMu.Unlock()

	if err := os.MkdirAll(s.cacheDir, 0o755); err != nil {
		return
	}
	pngPath := filepath.Join(s.cacheDir, fileName)
	if err := atomicfile.Write(pngPath, buf.Bytes(), 0o644); err != nil {
		return
	}

	oldFile := ""
	if prev, ok := s.diskEntries[key]; ok && prev.File != fileName {
		oldFile = prev.File
	}
	s.diskEntries[key] = diskManifestEntry{
		Path:             key,
		Kind:             kind,
		Hash:             res.Hash,
		File:             fileName,
		SizeBytes:        int64(buf.Len()),
		SourceWidth:      res.SourceWidth,
		SourceHeight:     res.SourceHeight,
		LastUsedUnixNano: time.Now().UnixNano(),
	}
	s.manifestDirty = true
	toDelete := s.evictLRULocked()
	if oldFile != "" && !s.isFileReferencedLocked(oldFile) {
		toDelete = append(toDelete, oldFile)
	}
	for _, f := range toDelete {
		if filepath.Base(f) == f && !strings.ContainsAny(f, "/\\") {
			_ = os.Remove(filepath.Join(s.cacheDir, f))
		}
	}
	if manifestBytes, merr := s.marshalManifestLocked(); merr == nil {
		if werr := atomicfile.Write(filepath.Join(s.cacheDir, manifestFileName), manifestBytes, 0o644); werr == nil {
			s.manifestDirty = false
		}
	}
}

func (s *Service) isFileReferencedLocked(fileName string) bool {
	for _, e := range s.diskEntries {
		if e.File == fileName {
			return true
		}
	}
	return false
}

func (s *Service) evictLRULocked() []string {
	var total int64
	entries := make([]diskManifestEntry, 0, len(s.diskEntries))
	for _, e := range s.diskEntries {
		total += e.SizeBytes
		entries = append(entries, e)
	}
	if total <= s.maxDiskBytes || len(entries) <= 1 {
		return nil
	}
	slices.SortFunc(entries, func(a, b diskManifestEntry) int {
		return cmp.Or(
			cmp.Compare(a.LastUsedUnixNano, b.LastUsedUnixNano),
			cmp.Compare(a.Path, b.Path),
		)
	})
	var removedFiles []string
	for _, e := range entries {
		if total <= s.maxDiskBytes || len(s.diskEntries) <= 1 {
			break
		}
		delete(s.diskEntries, e.Path)
		total -= e.SizeBytes
		s.evictions.Add(1)
		s.manifestDirty = true
		if e.File != "" && !s.isFileReferencedLocked(e.File) {
			removedFiles = append(removedFiles, e.File)
		}
	}
	return removedFiles
}

func (s *Service) marshalManifestLocked() ([]byte, error) {
	entries := make([]diskManifestEntry, 0, len(s.diskEntries))
	for _, e := range s.diskEntries {
		entries = append(entries, e)
	}
	slices.SortFunc(entries, func(a, b diskManifestEntry) int {
		return cmp.Compare(a.Path, b.Path)
	})
	m := diskManifest{
		Version:         1,
		RendererVersion: RendererVersion,
		Entries:         entries,
	}
	data, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return nil, err
	}
	return append(data, '\n'), nil
}

func (s *Service) flushDiskManifest() error {
	s.diskMu.Lock()
	defer s.diskMu.Unlock()
	if !s.manifestDirty {
		return nil
	}
	data, err := s.marshalManifestLocked()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(s.cacheDir, 0o755); err != nil {
		return err
	}
	if err := atomicfile.Write(filepath.Join(s.cacheDir, manifestFileName), data, 0o644); err != nil {
		return err
	}
	s.manifestDirty = false
	return nil
}
