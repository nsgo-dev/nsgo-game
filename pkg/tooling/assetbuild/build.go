package assetbuild

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/png"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/datatable"
	"github.com/nsgo-dev/nsgo-game/pkg/importsettings"
	"github.com/nsgo-dev/nsgo-game/pkg/ktx2"
	"github.com/nsgo-dev/nsgo-game/pkg/lfs"
	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"github.com/nsgo-dev/nsgo-game/pkg/project"
	"github.com/nsgo-dev/nsgo-game/pkg/tooling/atlaspack"
	"github.com/nsgo-dev/nsgo-game/pkg/tooling/audioconv"
	"github.com/nsgo-dev/nsgo-game/pkg/tooling/manifest"
)

// Kind is the sort of work a target does.
type Kind string

const (
	// KindAtlas packs a folder of PNG images into atlas pages.
	KindAtlas Kind = "atlas"
	// KindTexture encodes an image into a KTX2 container.
	KindTexture Kind = "texture"
	// KindAudio converts a WAV or Ogg Vorbis file.
	KindAudio Kind = "audio"
	// KindFont bakes a TrueType or OpenType font, or a folder of PNG glyph images, into a bitmap font.
	KindFont Kind = "font"
	// KindModel packs a glTF model into one GLB file.
	KindModel Kind = "model"
	// KindDataTable filters canonical YAML data tables to the columns read by a target side.
	KindDataTable Kind = "datatable"
	// KindManifest generates the Go asset manifest.
	KindManifest Kind = "manifest"
	// KindRemote copies loose assets to content-hashed files and writes remote.yaml.
	KindRemote Kind = "remote"
)

// Status is what a build did with a target.
type Status string

const (
	// Built means the target's outputs were written.
	Built Status = "built"
	// UpToDate means the target's inputs, settings and outputs matched the cache, so nothing was written.
	UpToDate Status = "up to date"
	// Stale means a check found the target out of date; nothing was written.
	Stale Status = "stale"
)

// Target is one target's outcome in a Report.
type Target struct {
	// ID names the target: its kind and its output, such as "atlas assets/atlases/ui" or "texture assets/albedo.ktx2".
	ID string
	// Kind is the sort of work the target does.
	Kind Kind
	// Status is what the build did with it.
	Status Status
	// Outputs are the slash-separated paths, relative to the project directory, of the files the target wrote or would write, sorted; when Status is Stale they are the outputs of the previous build, if any.
	Outputs []string
	// Warnings are non-fatal diagnostics produced while building or checking the target, such as characters requested for a font target that the source font file has no glyph for.
	Warnings []string
	// Loop is the loop of a sound whose output format carries no loop points, which the manifest records instead; nil for every other target.
	Loop *manifest.Loop
}

// PluginSource describes a source asset whose *.import.yaml sidecar delegates importing to an editor plugin.
// Builder does not link project plugins, so it leaves these sources untouched and lists them in Report.PluginSources.
type PluginSource struct {
	// Path is the slash-separated path of the source asset relative to Builder.Root.
	Path string
	// Sidecar is the slash-separated path of the asset's *.import.yaml sidecar relative to Builder.Root.
	Sidecar string
	// Importer is the plugin importer identifier named by the sidecar ("<plugin>.<id>").
	Importer string
}

// Report lists every target of a build in the order it ran: atlases, textures, audio, fonts and models in their game.yaml order, the manifest last, together with any plugin-owned source assets left untouched.
type Report struct {
	Targets       []Target
	PluginSources []PluginSource
}

// Count returns how many targets in r have status s.
func (r *Report) Count(s Status) int {
	n := 0
	for _, t := range r.Targets {
		if t.Status == s {
			n++
		}
	}
	return n
}

// Builder builds a project's asset targets against the files in its directory.
type Builder struct {
	// Root is the directory game.yaml's paths are relative to, normally the one holding game.yaml.
	Root string
	// Audio converts audio targets (a zero Encoder when nil).
	Audio *audioconv.Encoder
	// Version names the tools that build the targets, such as the game layer's module version; a target built by a different Version is rebuilt.
	Version string
	// Force rebuilds every target even when the cache says it is up to date.
	Force bool
	// Check reports which targets are out of date without writing anything under Root: their status is Stale instead of Built. A target whose cache entry does not match is built in a temporary folder and counts as up to date when Root already holds exactly the files it writes, so a check passes on a fresh checkout whose committed outputs are current even without the cache. AAC and MP3 targets are the exception: an external encoder writes them, and another encoder or encoder version writes different bytes for the same input, so with no cache entry for one, as in a fresh checkout, it counts as up to date when its output exists. An atlas also counts as stale when its output folder holds a page file of its name that it no longer writes.
	Check bool
	// ResourcesDir, when non-empty (such as "resources"), redirects every asset target's output path and the manifest's input directory into that directory (replacing a leading "assets" directory prefix when present) and turns off //go:embed on the manifest so outputs ship as app resources loaded by "asset:" URI rather than embedded in the binary.
	ResourcesDir string
	// DataTables binds YAML file patterns to Go row types for Assets.DataTables targets. Required when Assets.DataTables is non-empty.
	DataTables *datatable.Registry
	// Include lists optional slash-separated project-relative glob patterns (supporting ** and path.Match wildcards) restricting which asset targets and manifest entries are built.
	Include []string
	// Exclude lists optional slash-separated project-relative glob patterns (supporting ** and path.Match wildcards) omitted from asset targets and the generated manifest.
	Exclude []string
	// Platform names the optional export platform (one of project.Platforms, such as "ios", "web", or "windows") used to apply per-platform image.targets overrides during texture and model builds. Empty uses only the base image settings.
	Platform string
	// Jobs is the maximum number of independent asset targets (atlases, textures, audio, fonts, models, and data tables) built concurrently. Values of 0 or 1 run targets sequentially in declaration order.
	Jobs int

	// tools memoizes Audio's Tool for each format during a build (pointer so Builder stays safe to copy by value).
	tools *toolMemo
	// readers maps each input file of a build, slash-separated and relative to Root, to the kinds of target that read it.
	readers map[string]reader
	// pluginOwned maps each plugin-owned source asset (whose sidecar has a plugin section and whose exact-case source file exists) to its PluginSource entry.
	pluginOwned map[string]PluginSource
}

// toolMemo safely memoizes Audio's external tool description per format across parallel workers without making Builder non-copyable.
type toolMemo struct {
	mu       sync.Mutex
	byFormat map[audioconv.Format]string
}

// reader is a set of the kinds of target that read one input file.
type reader uint8

const (
	readByAtlas reader = 1 << iota
	readByTexture
	readByAudio
	readByFont
	readByModel
)

// cacheFormat is mixed into every target's key, so a change to what a key covers rebuilds every target.
const cacheFormat = "assetbuild/1"

// Build builds the targets of a, game.yaml's assets section, in order, skipping each whose key (a hash of its settings, its inputs' paths and contents, those of the import settings sidecars beside them, and Version) and outputs match the cache, then saves the cache when it changed. A nil a declares no targets: Build then reads and writes nothing. A setting in a sidecar overrides the target's: a texture target takes an image sidecar's filter, format, mipmaps and sRGB, an atlas cuts each image whose sidecar has a slice into frames, an audio target takes every setting of a sound's sidecar, loop points included, a font target a font sidecar's size, characters and padding, and a model target a model sidecar's scale and whether to keep animations. A model's key also covers the buffers and images it names by relative path. An image that both an atlas and a texture target read may hold both kinds of settings in its sidecar, each target taking its own; otherwise a setting no target of the image reads is refused. Before building, Build refuses a sidecar in a folder a target reads from whose asset no target reads, such as one with a mistyped name, and one whose name differs from its asset's in case, unless it holds only a credit section and its asset is there. A sidecar's credit section changes no output and is left out of the key of the targets that read its asset, so editing a credit rebuilds nothing; the key takes the rest of the sidecar's settings, not its bytes, so a comment or layout change rebuilds nothing either. A second Build with nothing changed writes no file. When a target fails, Build saves what it built so far and returns the report up to that target with the error.
func (b *Builder) Build(ctx context.Context, a *project.Assets) (*Report, error) {
	if b.Force && b.Check {
		return nil, errors.New("assetbuild: Force and Check cannot both be set")
	}
	if b.Jobs < 0 {
		return nil, fmt.Errorf("assetbuild: Jobs %d must not be negative", b.Jobs)
	}
	if b.Platform != "" && !slices.Contains(project.Platforms, b.Platform) {
		return nil, fmt.Errorf("assetbuild: unknown platform %q (want one of %s)", b.Platform, strings.Join(project.Platforms, ", "))
	}
	if a == nil {
		return &Report{}, nil
	}
	if err := a.Validate(); err != nil {
		return nil, err
	}
	if b.ResourcesDir != "" {
		rewritten, err := redirectAssets(a, b.ResourcesDir)
		if err != nil {
			return nil, err
		}
		if err := rewritten.Validate(); err != nil {
			return nil, err
		}
		a = rewritten
	}
	all := a
	if len(b.Include) > 0 || len(b.Exclude) > 0 {
		for _, pat := range b.Include {
			if !project.ValidateAssetPattern(pat) {
				return nil, fmt.Errorf("assetbuild: invalid include pattern %q", pat)
			}
		}
		for _, pat := range b.Exclude {
			if !project.ValidateAssetPattern(pat) {
				return nil, fmt.Errorf("assetbuild: invalid exclude pattern %q", pat)
			}
		}
		a = filterAssets(a, b.Include, b.Exclude)
	}
	b.tools = &toolMemo{byFormat: map[audioconv.Format]string{}}
	pluginOwned, pluginList, err := b.scanPluginSources()
	if err != nil {
		return nil, err
	}
	b.pluginOwned = pluginOwned
	b.readers = b.inputs(a)
	if err := b.checkSidecars(a); err != nil {
		return nil, err
	}
	cachePath := b.abs(a.CachePath())
	prev := loadCache(cachePath)
	next := &cache{Version: cacheVersion}
	r := &Report{PluginSources: pluginList}

	var steps []buildStep
	for idx, at := range a.Atlases {
		scales := at.NormalizedScales()
		selfIdx := idx
		steps = append(steps, buildStep{
			id:      "atlas " + path.Join(at.Out, at.Name),
			kind:    KindAtlas,
			prepare: func() (prepared, error) { return b.atlas(at) },
			pages: &pageSet{
				dir:          at.Out,
				name:         at.Name,
				scales:       scales,
				ownedByOther: func(p string) bool { return isOwnedByOtherTarget(a, selfIdx, p) },
			},
		})
	}
	for _, t := range a.Textures {
		steps = append(steps, buildStep{id: "texture " + t.Out, kind: KindTexture, prepare: func() (prepared, error) { return b.texture(t) }})
	}
	for _, au := range a.Audio {
		steps = append(steps, buildStep{id: "audio " + au.Out, kind: KindAudio, prepare: func() (prepared, error) { return b.audio(ctx, au, a.Manifest) }})
	}
	for _, f := range a.Fonts {
		dir, name := f.FontPages()
		steps = append(steps, buildStep{id: "font " + f.Out, kind: KindFont, prepare: func() (prepared, error) { return b.font(f) }, pages: &pageSet{dir: dir, name: name, pngOnly: true}})
	}
	for _, m := range a.Models {
		steps = append(steps, buildStep{id: "model " + m.Out, kind: KindModel, prepare: func() (prepared, error) { return b.model(m) }})
	}
	for _, dt := range a.DataTables {
		steps = append(steps, buildStep{id: "datatable " + dt.Out, kind: KindDataTable, prepare: func() (prepared, error) { return b.dataTables(dt) }, dataTableOut: dt.Out})
	}

	// written maps each output path claimed in this run to the target that claimed it.
	written := map[string]string{}
	runErr := b.executeSteps(ctx, steps, prev, r, next, written)

	remoteID := ""
	if a.Remote != nil {
		remoteID = "remote " + a.Remote.Out
	}
	if runErr == nil && !b.Check {
		// A target renamed, moved or removed from game.yaml leaves its cache entry behind; its files go before the manifest scans for assets, so neither the output folders nor the manifest keep them.
		for _, e := range prev.Targets {
			if e.Target == remoteID || slices.ContainsFunc(steps, func(s buildStep) bool { return s.id == e.Target }) {
				continue
			}
			if err := b.remove(e.paths(), written); err != nil {
				runErr = fmt.Errorf("assetbuild: remove the outputs of %s, no longer in %s: %w", e.Target, project.FileName, err)
				break
			}
		}
	}

	if runErr == nil && a.Manifest != nil {
		t, err := b.manifest(all)
		if err != nil && b.Check && r.Count(Stale) > 0 {
			// The manifest's folder may not exist until the stale targets are built, so it is stale with them.
			t.Status, err = Stale, nil
		}
		if err != nil {
			runErr = fmt.Errorf("assetbuild: %s: %w", t.ID, err)
		} else {
			r.Targets = append(r.Targets, t)
		}
	}

	if runErr == nil && a.Remote != nil {
		builtOutputs := make([]string, 0, len(written))
		for o := range written {
			builtOutputs = append(builtOutputs, o)
		}
		slices.Sort(builtOutputs)
		t, err := b.runRemoteStep(a, builtOutputs, prev, next, written, r.Count(Stale) > 0)
		if err != nil {
			runErr = err
		} else {
			r.Targets = append(r.Targets, t)
		}
	}

	if b.Check {
		return r, runErr
	}
	// After a failure, the targets the run did not reach keep their entries, so the next run does not rebuild what was already current, and so do targets no longer in game.yaml, so the next run that succeeds still removes their files. After a success, their entries are dropped with their files.
	if runErr != nil {
		for _, e := range prev.Targets {
			if next.lookup(e.Target) == nil {
				next.Targets = append(next.Targets, e)
			}
		}
	}
	if err := saveCache(cachePath, next); err != nil && runErr == nil {
		runErr = err
	}
	return r, runErr
}

type buildStep struct {
	id   string
	kind Kind
	// prepare reads the target's inputs and import settings and returns what builds it.
	prepare func() (prepared, error)
	// pages names the pages a KindAtlas or KindFont step writes, whose folder may hold pages of an earlier build; nil for the other kinds.
	pages *pageSet
	// dataTableOut is the output folder of a KindDataTable step, whose stray YAML files are checked or removed.
	dataTableOut string
}

type stepOutcome struct {
	target Target
	entry  *cacheEntry
	old    *cacheEntry
	err    error
}

// runStep prepares and executes one independent build step without mutating shared report, cache, or written maps.
func (b *Builder) runStep(s buildStep, prev *cache) stepOutcome {
	old := prev.lookup(s.id)
	p, err := s.prepare()
	if err != nil {
		return stepOutcome{err: fmt.Errorf("assetbuild: %s: %w", s.id, err)}
	}
	t := Target{ID: s.id, Kind: s.kind, Loop: p.loop}
	if !b.Force && old != nil && old.Key == p.key && b.outputsIntact(old) {
		t.Status = UpToDate
		t.Outputs = old.paths()
		t.Warnings = slices.Clone(old.Warnings)
		e := *old
		return stepOutcome{target: t, entry: &e, old: old}
	}
	if b.Check {
		var current bool
		var outs []string
		var warns []string
		if p.encoded != "" && old == nil {
			// Another encoder, or another version of one, writes other bytes for the same input, so with no cache entry from this machine only the output's presence can be checked.
			_, err := os.Stat(b.abs(p.encoded))
			if err != nil && !errors.Is(err, fs.ErrNotExist) {
				return stepOutcome{err: fmt.Errorf("assetbuild: %s: %w", s.id, err)}
			}
			if err == nil {
				current, outs = true, []string{p.encoded}
			}
		} else {
			// Without a matching cache entry, as in a fresh checkout that does not commit the cache, the target is built in a temporary folder and is up to date when the files on disk are what it writes.
			current, outs, warns, err = b.matchesDisk(p.build)
			if err != nil {
				return stepOutcome{err: fmt.Errorf("assetbuild: %s: %w", s.id, err)}
			}
		}
		t.Warnings = warns
		switch {
		case current:
			t.Status = UpToDate
			t.Outputs = outs
		case old != nil:
			t.Status = Stale
			t.Outputs = old.paths()
		default:
			t.Status = Stale
		}
		return stepOutcome{target: t, old: old}
	}

	outs, warns, err := p.build(b.Root)
	if err != nil {
		return stepOutcome{err: fmt.Errorf("assetbuild: %s: %w", s.id, err)}
	}
	entry, err := record(b.Root, s.id, p.key, outs)
	if err != nil {
		return stepOutcome{err: fmt.Errorf("assetbuild: %s: %w", s.id, err)}
	}
	entry.Warnings = slices.Clone(warns)
	t.Status = Built
	t.Outputs = entry.paths()
	t.Warnings = warns
	return stepOutcome{target: t, entry: entry, old: old}
}

// commitStep finalizes one step outcome in deterministic declaration order: removing stale/extra outputs, verifying output uniqueness, and recording into r and next.
func (b *Builder) commitStep(s buildStep, out stepOutcome, r *Report, next *cache, written map[string]string) error {
	t := out.target
	if !b.Check && t.Status == Built && out.old != nil && out.entry != nil {
		if err := b.removeStale(out.old, out.entry, written); err != nil {
			return fmt.Errorf("assetbuild: %s: %w", s.id, err)
		}
	}
	if !b.Check && out.entry != nil {
		next.Targets = append(next.Targets, *out.entry)
	}
	if s.pages != nil && t.Status != Stale {
		// Pages of this atlas's or font's name that it does not write, such as ui-1.png left by a build that needed more pages and committed without the cache, would be listed by the manifest as current.
		extra, err := b.extraPages(*s.pages, t.Outputs)
		if err != nil {
			return fmt.Errorf("assetbuild: %s: %w", s.id, err)
		}
		if len(extra) > 0 && b.Check {
			t.Status = Stale
			t.Outputs = nil
			if out.old != nil {
				t.Outputs = out.old.paths()
			}
		}
		if len(extra) > 0 && !b.Check {
			if err := b.remove(extra, written); err != nil {
				return fmt.Errorf("assetbuild: %s: %w", s.id, err)
			}
		}
	}
	if s.dataTableOut != "" && t.Status != Stale {
		extra, err := b.extraDataTables(s.dataTableOut, t.Outputs)
		if err != nil {
			return fmt.Errorf("assetbuild: %s: %w", s.id, err)
		}
		if len(extra) > 0 && b.Check {
			t.Status = Stale
			t.Outputs = nil
			if out.old != nil {
				t.Outputs = out.old.paths()
			}
		}
		if len(extra) > 0 && !b.Check {
			if err := b.remove(extra, written); err != nil {
				return fmt.Errorf("assetbuild: %s: %w", s.id, err)
			}
		}
	}
	var dupErr error
	for _, o := range t.Outputs {
		if other, dup := written[o]; dup {
			dupErr = fmt.Errorf("assetbuild: %s and %s both write %s", other, s.id, o)
			break
		}
		written[o] = s.id
	}
	r.Targets = append(r.Targets, t)
	return dupErr
}

// BuildPlatformOverrides rebuilds only the texture and model targets of a whose
// image sidecars declare per-platform image.targets overrides, applying b.Platform.
// It computes reader ownership from the full a so images shared with an atlas keep
// their atlas settings allowed and sibling targets' sidecars are never treated as
// orphans, and it never reads, writes, or prunes unrelated targets in a.Cache.
func (b *Builder) BuildPlatformOverrides(ctx context.Context, a *project.Assets) (*Report, error) {
	if b.Force && b.Check {
		return nil, errors.New("assetbuild: Force and Check cannot both be set")
	}
	if b.Jobs < 0 {
		return nil, fmt.Errorf("assetbuild: Jobs %d must not be negative", b.Jobs)
	}
	if b.Platform != "" && !slices.Contains(project.Platforms, b.Platform) {
		return nil, fmt.Errorf("assetbuild: unknown platform %q (want one of %s)", b.Platform, strings.Join(project.Platforms, ", "))
	}
	if a == nil {
		return &Report{}, nil
	}
	if err := a.Validate(); err != nil {
		return nil, err
	}
	if b.ResourcesDir != "" {
		rewritten, err := redirectAssets(a, b.ResourcesDir)
		if err != nil {
			return nil, err
		}
		if err := rewritten.Validate(); err != nil {
			return nil, err
		}
		a = rewritten
	}
	if len(b.Include) > 0 || len(b.Exclude) > 0 {
		for _, pat := range b.Include {
			if !project.ValidateAssetPattern(pat) {
				return nil, fmt.Errorf("assetbuild: invalid include pattern %q", pat)
			}
		}
		for _, pat := range b.Exclude {
			if !project.ValidateAssetPattern(pat) {
				return nil, fmt.Errorf("assetbuild: invalid exclude pattern %q", pat)
			}
		}
		a = filterAssets(a, b.Include, b.Exclude)
	}
	b.tools = &toolMemo{byFormat: map[audioconv.Format]string{}}
	pluginOwned, pluginList, err := b.scanPluginSources()
	if err != nil {
		return nil, err
	}
	b.pluginOwned = pluginOwned
	b.readers = b.inputs(a)

	var steps []buildStep
	for _, t := range a.Textures {
		if b.imageSidecarHasTargets(t.In) {
			steps = append(steps, buildStep{id: "texture " + t.Out, kind: KindTexture, prepare: func() (prepared, error) { return b.texture(t) }})
		}
	}
	for _, m := range a.Models {
		if b.modelHasImageTargets(m) {
			steps = append(steps, buildStep{id: "model " + m.Out, kind: KindModel, prepare: func() (prepared, error) { return b.model(m) }})
		}
	}
	r := &Report{PluginSources: pluginList}
	if len(steps) == 0 {
		return r, nil
	}

	prev := &cache{Version: cacheVersion}
	next := &cache{Version: cacheVersion}
	written := map[string]string{}
	runErr := b.executeSteps(ctx, steps, prev, r, next, written)
	return r, runErr
}

func (b *Builder) imageSidecarHasTargets(rel string) bool {
	f, _, err := b.sidecar(rel)
	return err == nil && f != nil && f.Image != nil && len(f.Image.Targets) > 0
}

func (b *Builder) modelHasImageTargets(m project.ModelTarget) bool {
	texFmt := m.TextureFormat
	if texFmt == "" {
		if f, _, err := b.sidecar(m.In); err == nil && f != nil && f.Model != nil {
			texFmt = f.Model.TextureFormat
		}
	}
	if texFmt == "" {
		return false
	}
	data, err := os.ReadFile(b.abs(m.In))
	if err != nil {
		return false
	}
	doc, _, err := decodeModel(data)
	if err != nil {
		return false
	}
	for _, uri := range externalImageURIs(doc) {
		rel, err := resolveModelURI(m.In, uri)
		if err != nil {
			continue
		}
		if b.imageSidecarHasTargets(rel) {
			return true
		}
	}
	return false
}

func (b *Builder) executeSteps(ctx context.Context, steps []buildStep, prev *cache, r *Report, next *cache, written map[string]string) error {
	if b.Jobs <= 1 || len(steps) <= 1 {
		for _, s := range steps {
			if err := ctx.Err(); err != nil {
				return err
			}
			out := b.runStep(s, prev)
			if out.err != nil {
				return out.err
			}
			if err := b.commitStep(s, out, r, next, written); err != nil {
				return err
			}
		}
		return nil
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	outcomes := make([]stepOutcome, len(steps))
	jobsCh := make(chan int, len(steps))
	for i := range steps {
		jobsCh <- i
	}
	close(jobsCh)
	workers := min(b.Jobs, len(steps))
	var wg sync.WaitGroup
	wg.Add(workers)
	for range workers {
		go func() {
			defer wg.Done()
			for i := range jobsCh {
				if err := ctx.Err(); err != nil {
					outcomes[i] = stepOutcome{err: err}
					continue
				}
				outcomes[i] = b.runStep(steps[i], prev)
			}
		}()
	}
	wg.Wait()

	var errs []error
	allCtxErr := true
	for i, s := range steps {
		out := outcomes[i]
		if out.err != nil {
			if !errors.Is(out.err, ctx.Err()) || ctx.Err() == nil {
				allCtxErr = false
			}
			errs = append(errs, out.err)
			continue
		}
		if err := b.commitStep(s, out, r, next, written); err != nil {
			allCtxErr = false
			errs = append(errs, err)
		}
	}
	if len(errs) == 0 {
		return nil
	}
	if allCtxErr && ctx.Err() != nil {
		return ctx.Err()
	}
	if len(errs) == 1 {
		return errs[0]
	}
	return errors.Join(errs...)
}

// abs returns the filesystem path of rel, a slash-separated path relative to b.Root.
func (b *Builder) abs(rel string) string {
	return under(b.Root, rel)
}

// builder writes a target's outputs under root, the directory its slash-separated output paths are relative to, and returns the files it wrote and any non-fatal warnings.
type builder func(root string) (outputs []string, warnings []string, err error)

// prepared is a target whose inputs and import settings were read: its key and what builds it.
type prepared struct {
	key   string
	build builder
	// encoded is the output of an AAC or MP3 target, which an external encoder writes, so its bytes depend on the machine.
	encoded string
	// loop is the loop of an AAC or MP3 target's sound, for the manifest to record.
	loop *manifest.Loop
}

// under returns the filesystem path of rel, a slash-separated path relative to root.
func under(root, rel string) string {
	return filepath.Join(root, filepath.FromSlash(rel))
}

// matchesDisk builds a target in a new temporary folder and reports whether every file it writes is already in b.Root with the same content, with the slash-separated paths of those files and any warnings. It writes nothing under b.Root.
func (b *Builder) matchesDisk(build builder) (current bool, outputs, warnings []string, err error) {
	tmp, err := os.MkdirTemp("", "game-assets-check-")
	if err != nil {
		return false, nil, nil, err
	}
	defer func() { _ = os.RemoveAll(tmp) }()
	outs, warns, err := build(tmp)
	if err != nil {
		return false, nil, nil, err
	}
	e, err := record(tmp, "", "", outs)
	if err != nil {
		return false, nil, nil, err
	}
	return b.outputsIntact(e), e.paths(), warns, nil
}

// keyer accumulates what a target's key covers.
type keyer struct{ buf bytes.Buffer }

func newKeyer(b *Builder, kind Kind, settings any) (*keyer, error) {
	k := &keyer{}
	js, err := json.Marshal(settings)
	if err != nil {
		return nil, err
	}
	fmt.Fprintf(&k.buf, "%s\nversion %q\nkind %s\nsettings %s\n", cacheFormat, b.Version, kind, js)
	return k, nil
}

// input adds one input file's path and content.
func (k *keyer) input(rel string, data []byte) {
	fmt.Fprintf(&k.buf, "input %q %s\n", rel, sum(data))
}

func (k *keyer) key() string { return sum(k.buf.Bytes()) }

func sum(data []byte) string {
	h := sha256.Sum256(data)
	return hex.EncodeToString(h[:])
}

func (b *Builder) atlas(a project.AtlasTarget) (prepared, error) {
	opts := atlaspack.DefaultOptions()
	opts.Name = a.Name
	if a.Padding != nil {
		opts.Padding = *a.Padding
	}
	opts.Extrude = a.Extrude
	if a.MaxWidth != 0 {
		opts.MaxWidth = a.MaxWidth
	}
	if a.MaxHeight != 0 {
		opts.MaxHeight = a.MaxHeight
	}
	if a.Scale != 0 {
		opts.Scale = a.Scale
	}
	if a.Trim != nil {
		opts.Trim = *a.Trim
	}
	scales := a.NormalizedScales()
	var keySettings any = opts
	if len(scales) > 0 {
		keySettings = struct {
			atlaspack.Options
			Scales []float64
		}{Options: opts, Scales: scales}
	}
	k, err := newKeyer(b, KindAtlas, keySettings)
	if err != nil {
		return prepared{}, err
	}
	inDir := b.abs(a.In)
	rawNames, err := atlaspack.ScanDir(inDir)
	if err != nil {
		return prepared{}, err
	}
	names := make([]string, 0, len(rawNames))
	for _, name := range rawNames {
		if _, owned := b.pluginOwned[path.Join(a.In, name)]; owned {
			continue
		}
		names = append(names, name)
	}
	files := make([][]byte, len(names))
	images := make([]*importsettings.Image, len(names))
	for i, name := range names {
		data, err := os.ReadFile(filepath.Join(inDir, filepath.FromSlash(name)))
		if err != nil {
			return prepared{}, err
		}
		files[i] = data
		k.input(name, data)
		rel := path.Join(a.In, name)
		im, sc, err := b.imageSettings(rel)
		if err != nil {
			return prepared{}, err
		}
		if im != nil {
			if set := textureSettings(im); len(set) > 0 && b.readers[rel]&(readByTexture|readByModel) == 0 {
				return prepared{}, fmt.Errorf("%s: %s %s for a texture target, and none reads %s; an atlas packs it into its pages, so only slice, nineSlice, pivot, collision and points apply", importsettings.Path(rel), strings.Join(set, ", "), are(len(set)), rel)
			}
			images[i] = im
		}
		if sc != nil {
			k.input(importsettings.Path(name), sc)
		}
	}
	return prepared{key: k.key(), build: func(root string) ([]string, []string, error) {
		inputs := make([]atlaspack.Input, 0, len(names))
		for i, name := range names {
			if err := lfs.ContentError(files[i]); err != nil {
				return nil, nil, fmt.Errorf("%s: %w", path.Join(a.In, name), err)
			}
			img, err := png.Decode(bytes.NewReader(files[i]))
			if err != nil {
				return nil, nil, fmt.Errorf("decode %s: %w", path.Join(a.In, name), err)
			}
			im := images[i]
			if im == nil || im.Slice == nil {
				var pv *atlaspack.Pivot
				var ns *atlaspack.NineSlice
				var shapes []atlaspack.Polygon
				var pts map[string]atlaspack.Point
				if im != nil {
					if pt, ok := im.Pivot.ForImage(); ok {
						pv = &atlaspack.Pivot{X: pt[0], Y: pt[1]}
					}
					if im.NineSlice != nil {
						if err := im.NineSlice.ValidateBounds(img.Bounds()); err != nil {
							scRel := importsettings.Path(path.Join(a.In, name))
							raw, _ := os.ReadFile(b.abs(scRel))
							return nil, nil, loaderr.Locate(err, scRel, raw, "")
						}
						ns = packNineSlice(im.NineSlice)
					}
					if spec, ok := im.Collision.ForImage(); ok {
						shapes, err = atlaspack.TraceCollision(img, packCollisionOptions(spec))
						if err != nil {
							return nil, nil, fmt.Errorf("%s: %w", importsettings.Path(path.Join(a.In, name)), err)
						}
					}
					pts = packPointsMap(im.PointsForImage())
				}
				inputs = append(inputs, atlaspack.Input{Name: name, Image: img, Pivot: pv, NineSlice: ns, Shapes: shapes, Points: pts})
				continue
			}
			frames, err := sliceFrames(name, img, im)
			if err != nil {
				return nil, nil, fmt.Errorf("%s: %w", importsettings.Path(path.Join(a.In, name)), err)
			}
			inputs = append(inputs, frames...)
		}
		// A frame cut from a sheet may take the name of an image beside it, such as run_0.png beside run.png sliced; packing both would leave one of them out of the atlas's JSON.
		seen := make(map[string]bool, len(inputs))
		for _, in := range inputs {
			if seen[in.Name] {
				return nil, nil, fmt.Errorf("two frames of %s are named %s; rename the image or the sheet sliced into that frame", a.In, in.Name)
			}
			seen[in.Name] = true
		}
		if len(scales) == 0 {
			res, err := atlaspack.PackImages(inputs, opts)
			if err != nil {
				return nil, nil, err
			}
			outs, err := res.Write(under(root, a.Out))
			return outs, nil, err
		}
		outDir := under(root, a.Out)
		var outs []string
		for _, s := range scales {
			scaleOpts := opts
			scaleOpts.Scale = 0
			scaleOpts.ScaleFactor = s
			res, err := atlaspack.PackImages(inputs, scaleOpts)
			if err != nil {
				return nil, nil, err
			}
			w, err := res.Write(outDir)
			if err != nil {
				return nil, nil, err
			}
			outs = append(outs, w...)
		}
		return outs, nil, nil
	}}, nil
}

type textureKeySettings struct {
	Options  ktx2.Options
	MaxSize  int    `json:"MaxSize,omitempty"`
	Platform string `json:"Platform,omitempty"`
}

func (b *Builder) texture(t project.TextureTarget) (prepared, error) {
	im, sc, err := b.imageSettings(t.In)
	if err != nil {
		return prepared{}, err
	}
	var filter string
	var maxSize int
	var array *importsettings.TextureArray
	if im != nil {
		if b.readers[path.Clean(t.In)]&readByAtlas == 0 {
			if err := rejectAtlasImageSettings(t.In, im, "a texture target encodes the whole image"); err != nil {
				return prepared{}, err
			}
		}
		eff := im.ForPlatform(b.Platform)
		if eff.Format != "" {
			t.Format = eff.Format
		}
		if eff.Mipmaps != nil {
			t.Mipmaps = *eff.Mipmaps
		}
		if eff.SRGB != nil {
			t.SRGB = *eff.SRGB
		}
		filter = eff.Filter
		maxSize = eff.MaxSize
		array = im.Array
	}
	format, err := ktx2.ParseFormat(t.Format)
	if err != nil {
		return prepared{}, err
	}
	opts := ktx2.Options{Format: format, Mipmaps: t.Mipmaps, SRGB: t.SRGB}
	if filter != "" {
		opts.KVD = map[string]string{importsettings.FilterKey: filter}
	}
	k, err := newKeyer(b, KindTexture, textureKeySettings{
		Options:  opts,
		MaxSize:  maxSize,
		Platform: b.Platform,
	})
	if err != nil {
		return prepared{}, err
	}
	data, err := os.ReadFile(b.abs(t.In))
	if err != nil {
		return prepared{}, err
	}
	k.input(t.In, data)
	if sc != nil {
		k.input(importsettings.Path(t.In), sc)
	}
	return prepared{key: k.key(), build: func(root string) ([]string, []string, error) {
		if err := lfs.ContentError(data); err != nil {
			return nil, nil, fmt.Errorf("%s: %w", t.In, err)
		}
		img, _, err := image.Decode(bytes.NewReader(data))
		if err != nil {
			return nil, nil, fmt.Errorf("decode %s: %w", t.In, err)
		}
		var out []byte
		if array != nil {
			// The sidecar is an input of the key, so the grid it sets rebuilds the target when it changes.
			layers, err := array.Layers(img)
			if err != nil {
				// Locate the error in the sidecar file as written, not in its re-encoded form.
				scRel := importsettings.Path(t.In)
				raw, _ := os.ReadFile(b.abs(scRel))
				return nil, nil, loaderr.Locate(err, scRel, raw, "")
			}
			// maxSize bounds each layer, which is what the texture array's width and height are, and scaling the cut cells keeps neighbouring cells from bleeding into each other.
			if maxSize > 0 {
				for i, l := range layers {
					layers[i] = downscaleMaxSize(l, maxSize, opts.SRGB)
				}
			}
			out, err = ktx2.EncodeArray(layers, opts)
			if err != nil {
				return nil, nil, err
			}
		} else {
			if maxSize > 0 {
				img = downscaleMaxSize(img, maxSize, opts.SRGB)
			}
			if out, err = ktx2.Encode(img, opts); err != nil {
				return nil, nil, err
			}
		}
		dest := under(root, t.Out)
		if err := writeFile(dest, out); err != nil {
			return nil, nil, err
		}
		return []string{dest}, nil, nil
	}}, nil
}

// audioSettings is what an audio target's key covers.
type audioSettings struct {
	Format  audioconv.Format
	Options audioconv.Options
	// Encoder is the external encoder an AAC or MP3 target is converted with, as audioconv.Encoder.Tool describes it, or "none" when there is none; it is empty for WAV.
	Encoder string
}

// encoderTool returns Audio's Tool for format, memoized for one Build so each format runs ffmpeg -version at most once per build. A missing encoder is "none": a target keyed with it is rebuilt, and fails, until an encoder is installed.
func (b *Builder) encoderTool(ctx context.Context, enc *audioconv.Encoder, format audioconv.Format) (string, error) {
	memo := b.tools
	if memo == nil {
		tool, err := enc.Tool(ctx, format)
		if errors.Is(err, audioconv.ErrEncoderNotFound) {
			return "none", nil
		}
		return tool, err
	}
	memo.mu.Lock()
	defer memo.mu.Unlock()
	if tool, ok := memo.byFormat[format]; ok {
		return tool, nil
	}
	tool, err := enc.Tool(ctx, format)
	if errors.Is(err, audioconv.ErrEncoderNotFound) {
		tool, err = "none", nil
	}
	if err != nil {
		return "", err
	}
	if memo.byFormat == nil {
		memo.byFormat = map[audioconv.Format]string{}
	}
	memo.byFormat[format] = tool
	return tool, nil
}

// audioTarget is an audio target with its sound's sidecar settings applied.
type audioTarget struct {
	project.AudioTarget
	format audioconv.Format
	// loop is the sidecar's loop, or nil.
	loop *importsettings.Loop
	// sidecar is what the sidecar adds to the target's key, as Builder.sidecar returns it.
	sidecar []byte
}

func (b *Builder) audioTarget(au project.AudioTarget) (audioTarget, error) {
	settings, sc, err := b.sidecar(au.In)
	if err != nil {
		return audioTarget{}, err
	}
	if err := onlySection(settings, "audio", au.In, "an audio target converts it as a sound"); err != nil {
		return audioTarget{}, err
	}
	t := audioTarget{format: audioconv.FormatWAV, sidecar: sc}
	if settings != nil && settings.Audio != nil {
		s := settings.Audio
		if s.Format != "" {
			au.Format = s.Format
		}
		if s.Rate != 0 {
			au.Rate = s.Rate
		}
		if s.Channels != 0 {
			au.Channels = s.Channels
		}
		if s.Bitrate != 0 {
			au.Bitrate = s.Bitrate
		}
		if s.PeakDB != nil || s.RMSDB != nil {
			au.PeakDB, au.RMSDB = s.PeakDB, s.RMSDB
		}
		t.loop = s.Loop
	}
	if au.Format != "" {
		if t.format, err = audioconv.ParseFormat(au.Format); err != nil {
			return audioTarget{}, err
		}
	}
	t.AudioTarget = au
	return t, nil
}

// decode returns the target's source, whose file holds data, with the loop it plays: the sidecar's, or else its own.
func (t audioTarget) decode(data []byte) (*audioconv.Buffer, error) {
	if err := lfs.ContentError(data); err != nil {
		return nil, fmt.Errorf("%s: %w", t.In, err)
	}
	buf, err := audioconv.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, fmt.Errorf("decode %s: %w", t.In, err)
	}
	if t.loop != nil {
		end := t.loop.End
		if end == 0 {
			end = buf.Frames()
		}
		if t.loop.Start >= end || end > buf.Frames() {
			return nil, fmt.Errorf("%s: loop from frame %d to %d is not inside %s's %d frames", importsettings.Path(t.In), t.loop.Start, end, t.In, buf.Frames())
		}
		buf.Loop = &audioconv.Loop{Start: t.loop.Start, End: end}
	}
	return buf, nil
}

// manifestLoop returns the loop of the target's output for the manifest to record, as times in the output, or nil when the output is a WAV, which carries its own, or does not loop. data is the source file's bytes.
func (t audioTarget) manifestLoop(data []byte) (*manifest.Loop, error) {
	// Only a WAV with a smpl chunk brings a loop of its own, so any other sound is not decoded.
	if t.format == audioconv.FormatWAV || t.loop == nil && !bytes.Contains(data, []byte("smpl")) {
		return nil, nil
	}
	buf, err := t.decode(data)
	if err != nil || buf.Loop == nil {
		return nil, err
	}
	rate := buf.SampleRate
	if t.Rate > 0 {
		rate = t.Rate
	}
	l := buf.LoopAt(t.Rate)
	return &manifest.Loop{Start: frameTime(l.Start, rate), End: frameTime(l.End, rate)}, nil
}

// loopContainerError returns an error when the target's output, which has a loop for the manifest to record, is a raw AAC stream. ffmpeg writes a .aac output as ADTS, which cannot record the encoder's priming samples, so players decode them as audio and every loop time would land early by that much; an .m4a or .mp4 output records them in its edit list, and an MP3 in its LAME header, which players trim.
func (t audioTarget) loopContainerError() error {
	if ext := strings.ToLower(path.Ext(t.Out)); t.format != audioconv.FormatAAC || ext == ".m4a" || ext == ".mp4" {
		return nil
	}
	return fmt.Errorf("%s: a looping sound converted to aac needs an .m4a output, but %s is a raw AAC stream, which does not record the encoder's priming samples, so the loop would play shifted by them; name the output .m4a, or set format: wav in %s", t.In, t.Out, importsettings.Path(t.In))
}

// frameTime returns when frame starts in audio at rate frames a second, rounded up to the nanosecond as sound.WAVLoop rounds it.
func frameTime(frame, rate int) time.Duration {
	n, r := int64(frame)*int64(time.Second), int64(rate)
	return time.Duration((n + r - 1) / r)
}

// manifestPath returns the path m lists the file at out under, relative to its folder, or false when m is nil or does not cover it.
func manifestPath(m *project.ManifestTarget, out string) (string, bool) {
	if m == nil {
		return "", false
	}
	in, out := path.Clean(m.In), path.Clean(out)
	if in == "." {
		return out, true
	}
	return strings.CutPrefix(out, in+"/")
}

// ManifestLoops returns the loops a's manifest records, by the path it lists each sound under: those of the audio targets that convert a looping sound to AAC or MP3, whose files carry no loop points. It covers the outputs that exist under b.Root and whose path keep accepts, every one when keep is nil. A caller that generates a's manifest itself passes them in manifest.Options.
func (b *Builder) ManifestLoops(a *project.Assets, keep func(relPath string) bool) (map[string]manifest.Loop, error) {
	if a == nil {
		return nil, nil
	}
	var loops map[string]manifest.Loop
	for _, au := range a.Audio {
		rel, ok := manifestPath(a.Manifest, au.Out)
		if !ok || keep != nil && !keep(rel) {
			continue
		}
		t, err := b.audioTarget(au)
		if err != nil {
			return nil, err
		}
		if t.format == audioconv.FormatWAV {
			continue
		}
		if _, err := os.Stat(b.abs(au.Out)); errors.Is(err, fs.ErrNotExist) {
			continue
		}
		data, err := os.ReadFile(b.abs(au.In))
		if err != nil {
			return nil, err
		}
		l, err := t.manifestLoop(data)
		if err != nil {
			return nil, err
		}
		if l != nil {
			if err := t.loopContainerError(); err != nil {
				return nil, err
			}
			if loops == nil {
				loops = map[string]manifest.Loop{}
			}
			loops[rel] = *l
		}
	}
	return loops, nil
}

// audio prepares an audio target. m is the manifest that records the loop of a sound converted to a format without loop points; nil when the project has none.
func (b *Builder) audio(ctx context.Context, target project.AudioTarget, m *project.ManifestTarget) (prepared, error) {
	au, err := b.audioTarget(target)
	if err != nil {
		return prepared{}, err
	}
	format := au.format
	opts := audioconv.Options{SampleRate: au.Rate, Channels: au.Channels, PeakDBFS: au.PeakDB, RMSDBFS: au.RMSDB, Bitrate: au.Bitrate}
	if opts.Bitrate == 0 {
		opts.Bitrate = 128
	}
	enc := b.Audio
	if enc == nil {
		enc = &audioconv.Encoder{}
	}
	tool, err := b.encoderTool(ctx, enc, format)
	if err != nil {
		return prepared{}, err
	}
	k, err := newKeyer(b, KindAudio, audioSettings{format, opts, tool})
	if err != nil {
		return prepared{}, err
	}
	data, err := os.ReadFile(b.abs(au.In))
	if err != nil {
		return prepared{}, err
	}
	k.input(au.In, data)
	if au.sidecar != nil {
		k.input(importsettings.Path(au.In), au.sidecar)
	}
	loop, err := au.manifestLoop(data)
	if err != nil {
		return prepared{}, err
	}
	if loop != nil {
		if _, ok := manifestPath(m, au.Out); !ok || !project.MatchAssetFilter(b.Include, b.Exclude, au.Out) {
			// Converting would drop the loop without a word.
			from := importsettings.Path(au.In) + ": loop points need"
			if au.loop == nil {
				from = au.In + ": its smpl loop needs"
			}
			return prepared{}, fmt.Errorf("%s wav output or a manifest that lists %s, but %s converts it to %s, which carries none; set format: wav in %s, or cover the output with assets.manifest in %s", from, au.Out, au.Out, format, importsettings.Path(au.In), project.FileName)
		}
		if err := au.loopContainerError(); err != nil {
			return prepared{}, err
		}
	}
	p := prepared{key: k.key(), loop: loop, build: func(root string) ([]string, []string, error) {
		buf, err := au.decode(data)
		if err != nil {
			return nil, nil, err
		}
		// The game plays only the first two channels of a WAV, so a file of more than two converts only to the mono or stereo mix it asks for.
		if buf.Channels > 2 && opts.Channels == 0 {
			return nil, nil, fmt.Errorf("%s has %d channels, but the game plays only mono or stereo: set channels to 1 or 2 in %s's audio target or in %s to downmix it", au.In, buf.Channels, project.FileName, importsettings.Path(au.In))
		}
		if format != audioconv.FormatWAV {
			// The manifest records the loop; the encoder reads a WAV without one.
			buf.Loop = nil
		}
		dest := under(root, au.Out)
		if err := enc.ConvertBuffer(ctx, buf, dest, format, opts); err != nil {
			return nil, nil, err
		}
		return []string{dest}, nil, nil
	}}
	if format != audioconv.FormatWAV {
		p.encoded = au.Out
	}
	return p, nil
}

// sidecar reads the import settings beside the asset at rel, slash-separated and relative to b.Root: the parsed file and the bytes its targets' keys take, or nil and nil when the asset has none. The key bytes are the file re-encoded without its credit section, which changes no output, with a font's characters sorted and once each, so editing a credit, a comment or the layout, or reordering a font's characters, rebuilds nothing; they are nil when the sidecar holds only a credit, which then builds as no sidecar does.
func (b *Builder) sidecar(rel string) (*importsettings.File, []byte, error) {
	name := importsettings.Path(rel)
	data, err := os.ReadFile(b.abs(name))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil, nil
	}
	if err != nil {
		return nil, nil, err
	}
	f, err := importsettings.Parse(data)
	if err != nil {
		return nil, nil, loaderr.WithFile(err, name)
	}
	if len(f.Sections()) == 0 {
		return f, nil, nil
	}
	settings := *f
	settings.Credit = nil
	if f.Font != nil {
		// A font bakes its characters sorted and once each, so listing them in another order changes no output.
		fo := *f.Font
		fo.Chars = sortedChars(fo.Chars)
		settings.Font = &fo
	}
	key, err := importsettings.Encode(&settings)
	if err != nil {
		return nil, nil, fmt.Errorf("%s: %w", name, err)
	}
	return f, key, nil
}

// inputs maps each file a's targets read to the kinds of target that read it. An atlas whose folder cannot be scanned adds nothing; its own step reports the error.
func (b *Builder) inputs(a *project.Assets) map[string]reader {
	m := map[string]reader{}
	for _, at := range a.Atlases {
		names, err := atlaspack.ScanDir(b.abs(at.In))
		if err != nil {
			continue
		}
		for _, name := range names {
			rel := path.Join(at.In, name)
			if _, owned := b.pluginOwned[rel]; owned {
				continue
			}
			m[rel] |= readByAtlas
		}
	}
	for _, t := range a.Textures {
		m[path.Clean(t.In)] |= readByTexture
	}
	for _, au := range a.Audio {
		m[path.Clean(au.In)] |= readByAudio
	}
	for _, f := range a.Fonts {
		m[path.Clean(f.In)] |= readByFont
	}
	for _, mo := range a.Models {
		m[path.Clean(mo.In)] |= readByModel
		texFmt := mo.TextureFormat
		if texFmt == "" {
			if settings, _, err := b.sidecar(mo.In); err == nil && settings != nil && settings.Model != nil {
				texFmt = settings.Model.TextureFormat
			}
		}
		if texFmt != "" {
			if data, err := os.ReadFile(b.abs(mo.In)); err == nil {
				if doc, _, err := decodeModel(data); err == nil {
					for _, uri := range externalImageURIs(doc) {
						if rel, err := resolveModelURI(mo.In, uri); err == nil {
							m[path.Clean(rel)] |= readByModel
						}
					}
				}
			}
		}
	}
	return m
}

// checkSidecars refuses each sidecar in a folder a's targets read from (an atlas's folder and the folders below it, and the folder of each texture, audio, font and model input) whose asset no target reads, since its settings would apply to nothing; a sidecar holding only a credit section is allowed beside any file there of exactly its asset's name. On a case-insensitive file system a sidecar named Hero.PNG.import.yaml is read for hero.png, but not on a case-sensitive one, so it is refused everywhere. Hidden files and folders are skipped, as an atlas skips them.
func (b *Builder) checkSidecars(a *project.Assets) error {
	type folder struct {
		dir     string
		recurse bool
	}
	var folders []folder
	for _, at := range a.Atlases {
		folders = append(folders, folder{path.Clean(at.In), true})
	}
	for _, t := range a.Textures {
		folders = append(folders, folder{path.Dir(path.Clean(t.In)), false})
	}
	for _, au := range a.Audio {
		folders = append(folders, folder{path.Dir(path.Clean(au.In)), false})
	}
	for _, f := range a.Fonts {
		folders = append(folders, folder{path.Dir(path.Clean(f.In)), false})
		if f.GlyphFolder() {
			// A sidecar inside a glyph folder, beside an image the font bakes, is refused when no target reads its asset, as one in an atlas's folder is.
			folders = append(folders, folder{path.Clean(f.In), true})
		}
	}
	for _, m := range a.Models {
		folders = append(folders, folder{path.Dir(path.Clean(m.In)), false})
	}
	seen := map[string]bool{}
	for _, f := range folders {
		root := b.abs(f.dir)
		err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				if p == root && errors.Is(err, fs.ErrNotExist) {
					return fs.SkipAll
				}
				return err
			}
			if d.IsDir() {
				if p == root {
					return nil
				}
				if !f.recurse || strings.HasPrefix(d.Name(), ".") {
					return filepath.SkipDir
				}
				return nil
			}
			if strings.HasPrefix(d.Name(), ".") || !importsettings.IsSidecar(d.Name()) {
				return nil
			}
			rel, err := filepath.Rel(b.Root, p)
			if err != nil {
				return err
			}
			rel = filepath.ToSlash(rel)
			if seen[rel] {
				return nil
			}
			seen[rel] = true
			asset := strings.TrimSuffix(rel, importsettings.Suffix)
			if b.readers[asset] == 0 {
				if _, owned := b.pluginOwned[asset]; owned {
					return nil
				}
				// A sidecar holding only a credit says nothing about how the asset is built, so it may sit beside any file, such as an image a model embeds, as long as that file is there under exactly its name.
				creditOnly, err := b.creditOnly(rel)
				if err != nil {
					return err
				}
				if creditOnly {
					return nil
				}
				return fmt.Errorf("assetbuild: %s: no target in %s reads %s, so these import settings apply to nothing; name a sidecar exactly after its asset, case included, or remove it", rel, project.FileName, asset)
			}
			return nil
		})
		if err != nil {
			return err
		}
	}
	return nil
}

// creditOnly reports whether the sidecar at rel, slash-separated and relative to b.Root, holds only a credit section and sits beside a file named exactly as its asset, case included.
func (b *Builder) creditOnly(rel string) (bool, error) {
	data, err := os.ReadFile(b.abs(rel))
	if err != nil {
		return false, err
	}
	f, err := importsettings.Parse(data)
	if err != nil {
		return false, loaderr.WithFile(err, rel)
	}
	if len(f.Sections()) > 0 {
		return false, nil
	}
	entries, err := os.ReadDir(filepath.Dir(b.abs(rel)))
	if err != nil {
		return false, err
	}
	name := path.Base(strings.TrimSuffix(rel, importsettings.Suffix))
	for _, e := range entries {
		if e.Name() == name && !e.IsDir() {
			return true, nil
		}
	}
	return false, nil
}

// scanPluginSources walks b.Root (skipping hidden, vendor, and node_modules directories) and finds every valid *.import.yaml sidecar carrying a plugin section whose exact-case source file exists beside it.
// Builder does not link project plugins, so it leaves those source assets untouched and reports them in Report.PluginSources.
func (b *Builder) scanPluginSources() (map[string]PluginSource, []PluginSource, error) {
	if b.Root == "" {
		return nil, nil, nil
	}
	byAsset := map[string]PluginSource{}
	var list []PluginSource
	err := filepath.WalkDir(b.Root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			if p == b.Root && errors.Is(err, fs.ErrNotExist) {
				return fs.SkipAll
			}
			return nil
		}
		if d.IsDir() {
			if p == b.Root {
				return nil
			}
			name := d.Name()
			if strings.HasPrefix(name, ".") || name == "vendor" || name == "node_modules" {
				return filepath.SkipDir
			}
			return nil
		}
		if strings.HasPrefix(d.Name(), ".") || !importsettings.IsSidecar(d.Name()) {
			return nil
		}
		data, err := os.ReadFile(p)
		if err != nil {
			return nil
		}
		f, err := importsettings.Parse(data)
		if err != nil || f.Plugin == nil {
			return nil
		}
		rel, err := filepath.Rel(b.Root, p)
		if err != nil {
			return nil
		}
		rel = filepath.ToSlash(rel)
		asset := strings.TrimSuffix(rel, importsettings.Suffix)
		entries, err := os.ReadDir(filepath.Dir(p))
		if err != nil {
			return nil
		}
		wantBase := path.Base(asset)
		found := false
		for _, e := range entries {
			if e.Name() == wantBase && !e.IsDir() {
				found = true
				break
			}
		}
		if !found {
			return nil
		}
		ps := PluginSource{
			Path:     asset,
			Sidecar:  rel,
			Importer: f.Plugin.Importer,
		}
		byAsset[asset] = ps
		list = append(list, ps)
		return nil
	})
	if err != nil {
		return nil, nil, err
	}
	slices.SortFunc(list, func(a, b PluginSource) int {
		return strings.Compare(a.Path, b.Path)
	})
	return byAsset, list, nil
}

// imageSettings reads the import settings beside the image at rel, as sidecar does, and returns its image section, nil when it holds only a credit, and the bytes its targets' keys take, or nil and nil when the image has no sidecar.
func (b *Builder) imageSettings(rel string) (*importsettings.Image, []byte, error) {
	f, data, err := b.sidecar(rel)
	if err != nil || f == nil {
		return nil, nil, err
	}
	if err := onlySection(f, "image", rel, rel+" is read as an image"); err != nil {
		return nil, nil, err
	}
	return f.Image, data, nil
}

// rejectAtlasImageSettings refuses atlas-only settings in im when no atlas reads rel.
func rejectAtlasImageSettings(rel string, im *importsettings.Image, reason string) error {
	if im.Slice != nil {
		return fmt.Errorf("%s: slice cuts a sprite sheet into an atlas's frames, and no atlas reads %s; %s", importsettings.Path(rel), rel, reason)
	}
	if im.NineSlice != nil {
		return fmt.Errorf("%s: nineSlice sets an atlas frame's nine-slice insets, and no atlas reads %s; %s", importsettings.Path(rel), rel, reason)
	}
	if im.Pivot != nil {
		return fmt.Errorf("%s: pivot sets an atlas frame's pivot, and no atlas reads %s; %s", importsettings.Path(rel), rel, reason)
	}
	if im.Collision != nil {
		return fmt.Errorf("%s: collision sets an atlas frame's collision shapes, and no atlas reads %s; %s", importsettings.Path(rel), rel, reason)
	}
	if len(im.Points) > 0 || len(im.CellPoints) > 0 {
		return fmt.Errorf("%s: points set an atlas frame's named points, and no atlas reads %s; %s", importsettings.Path(rel), rel, reason)
	}
	return nil
}

// textureSettings returns the keys of the settings im sets that only a texture target reads.
func textureSettings(im *importsettings.Image) []string {
	var set []string
	if im.Filter != "" {
		set = append(set, "filter")
	}
	if im.Format != "" {
		set = append(set, "format")
	}
	if im.Mipmaps != nil {
		set = append(set, "mipmaps")
	}
	if im.SRGB != nil {
		set = append(set, "srgb")
	}
	if im.MaxSize != 0 {
		set = append(set, "maxSize")
	}
	if len(im.Targets) > 0 {
		set = append(set, "targets")
	}
	if im.Array != nil {
		set = append(set, "array")
	}
	return set
}

// are returns the verb that agrees with n settings.
func are(n int) string {
	if n == 1 {
		return "is"
	}
	return "are"
}

// sliceFrames cuts img into the frames im.Slice describes, row by row from the top left, naming frame i of name.png name_i.png and attaching any default or per-cell pivot, collision shapes, and named image points from im.
func sliceFrames(name string, img image.Image, im *importsettings.Image) ([]atlaspack.Input, error) {
	sub, ok := img.(interface {
		SubImage(image.Rectangle) image.Image
	})
	if !ok {
		return nil, fmt.Errorf("cannot cut a %T image into frames", img)
	}
	bounds := img.Bounds()
	rects, _, _, err := im.Slice.Cells(bounds)
	if err != nil {
		return nil, err
	}
	if im.Pivot != nil {
		for _, c := range im.Pivot.Cells {
			if c.Cell >= len(rects) {
				return nil, fmt.Errorf("pivot: cell %d is out of range for the %d cells that fit the %dx%d image", c.Cell, len(rects), bounds.Dx(), bounds.Dy())
			}
		}
	}
	if im.Collision != nil {
		for _, c := range im.Collision.Cells {
			if c.Cell >= len(rects) {
				return nil, fmt.Errorf("collision: cell %d is out of range for the %d cells that fit the %dx%d image", c.Cell, len(rects), bounds.Dx(), bounds.Dy())
			}
		}
	}
	for _, cp := range im.CellPoints {
		if cp.Cell >= len(rects) {
			return nil, fmt.Errorf("cellPoints: cell %d is out of range for the %d cells that fit the %dx%d image", cp.Cell, len(rects), bounds.Dx(), bounds.Dy())
		}
	}
	ext := path.Ext(name)
	stem := strings.TrimSuffix(name, ext)
	frames := make([]atlaspack.Input, len(rects))
	for i, r := range rects {
		cellImg := sub.SubImage(r)
		var pv *atlaspack.Pivot
		if pt, ok := im.Pivot.ForCell(i); ok {
			pv = &atlaspack.Pivot{X: pt[0], Y: pt[1]}
		}
		var shapes []atlaspack.Polygon
		if spec, ok := im.Collision.ForCell(i); ok {
			shapes, err = atlaspack.TraceCollision(cellImg, packCollisionOptions(spec))
			if err != nil {
				return nil, fmt.Errorf("cell %d: %w", i, err)
			}
		}
		pts := packPointsMap(im.PointsForCell(i))
		frames[i] = atlaspack.Input{Name: fmt.Sprintf("%s_%d%s", stem, i, ext), Image: cellImg, Pivot: pv, NineSlice: packNineSlice(im.NineSlice), Shapes: shapes, Points: pts}
	}
	return frames, nil
}

func packNineSlice(ns *importsettings.NineSlice) *atlaspack.NineSlice {
	if ns == nil {
		return nil
	}
	return &atlaspack.NineSlice{
		Left:   ns.Left,
		Top:    ns.Top,
		Right:  ns.Right,
		Bottom: ns.Bottom,
	}
}

func packCollisionOptions(spec importsettings.CollisionSpec) atlaspack.CollisionOptions {
	opts := atlaspack.CollisionOptions{
		Mode:        atlaspack.CollisionMode(spec.Mode),
		Tolerance:   spec.Tolerance,
		MaxVertices: spec.MaxVertices,
	}
	if len(spec.Points) > 0 {
		opts.Points = make([]atlaspack.Point, len(spec.Points))
		for i, p := range spec.Points {
			opts.Points[i] = atlaspack.Point{X: p[0], Y: p[1]}
		}
	}
	return opts
}

func packPointsMap(pts map[string]importsettings.Point2D) map[string]atlaspack.Point {
	if len(pts) == 0 {
		return nil
	}
	out := make(map[string]atlaspack.Point, len(pts))
	for name, p := range pts {
		out[name] = atlaspack.Point{X: p[0], Y: p[1]}
	}
	return out
}

// manifest generates the manifest and writes it only when it differs from the file there; it has no cache entry, because generating it reads only the sources of AAC and MP3 sounds, for their loops, and costs less than hashing every asset. a holds every target, also those Include and Exclude leave out, so a sound built earlier keeps its loop.
func (b *Builder) manifest(a *project.Assets) (Target, error) {
	m := *a.Manifest
	t := Target{ID: "manifest " + m.Out, Kind: KindManifest, Outputs: []string{m.Out}}
	opts := manifest.DefaultOptions()
	if m.Package != "" {
		opts.Package = m.Package
	}
	if m.Prefix != "" {
		opts.Prefix = m.Prefix
	}
	opts.Embed = m.Embed
	opts.EmbedDir = m.EmbedDir
	var keep func(string) bool
	if len(b.Include) > 0 || len(b.Exclude) > 0 {
		inDir := path.Clean(m.In)
		keep = func(rel string) bool {
			projRel := rel
			if inDir != "" && inDir != "." {
				projRel = path.Join(inDir, rel)
			}
			return project.MatchAssetFilter(b.Include, b.Exclude, projRel)
		}
	}
	var err error
	if opts.Loops, err = b.ManifestLoops(a, keep); err != nil {
		return t, err
	}
	src, err := manifest.GenerateFilter(b.abs(m.In), opts, keep)
	if err != nil {
		return t, err
	}
	dest := b.abs(m.Out)
	cur, err := os.ReadFile(dest)
	switch {
	case err == nil && !b.Force && bytes.Equal(cur, src):
		t.Status = UpToDate
		return t, nil
	case err != nil && !errors.Is(err, fs.ErrNotExist):
		return t, err
	case b.Check:
		t.Status = Stale
		return t, nil
	}
	if err := writeFile(dest, src); err != nil {
		return t, err
	}
	t.Status = Built
	return t, nil
}

// record hashes the files a target wrote under root into its cache entry.
func record(root, id, key string, outs []string) (*cacheEntry, error) {
	e := &cacheEntry{Target: id, Key: key}
	for _, o := range outs {
		data, err := os.ReadFile(o)
		if err != nil {
			return nil, err
		}
		rel, err := filepath.Rel(root, o)
		if err != nil {
			return nil, err
		}
		rel = filepath.ToSlash(rel)
		e.Outputs = append(e.Outputs, cacheOutput{Path: rel, SHA256: sum(data)})
	}
	slices.SortFunc(e.Outputs, func(x, y cacheOutput) int { return strings.Compare(x.Path, y.Path) })
	return e, nil
}

// outputsIntact reports whether every output e records is on disk with the content it was written with.
func (b *Builder) outputsIntact(e *cacheEntry) bool {
	if len(e.Outputs) == 0 {
		return false
	}
	for _, o := range e.Outputs {
		if !fs.ValidPath(o.Path) {
			return false
		}
		data, err := os.ReadFile(b.abs(o.Path))
		if err != nil || sum(data) != o.SHA256 {
			return false
		}
	}
	return true
}

// removeStale deletes the files old recorded that next no longer writes, such as the pages of an atlas that now fits on fewer, so an output folder holds only current files. It removes only files the cache recorded as this target's, and none another target wrote in this run.
func (b *Builder) removeStale(old, next *cacheEntry, written map[string]string) error {
	var gone []string
	for _, o := range old.Outputs {
		if !slices.ContainsFunc(next.Outputs, func(n cacheOutput) bool { return n.Path == o.Path }) {
			gone = append(gone, o.Path)
		}
	}
	return b.remove(gone, written)
}

// remove deletes the files at paths, slash-separated and relative to b.Root, skipping any path that is not a valid relative path, that another target wrote in this run, or that names game.yaml. A file already gone is not an error.
func (b *Builder) remove(paths []string, written map[string]string) error {
	for _, p := range paths {
		if !fs.ValidPath(p) || p == "." || p == project.FileName {
			continue
		}
		if _, ok := written[p]; ok {
			continue
		}
		if err := os.Remove(b.abs(p)); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
	}
	return nil
}

// pageSet names the pages an atlas or font target writes: name.png, or name-N.png when it needs several, in dir, with a .json file beside each atlas page, and optional @<s>x scale variants when scales is set.
type pageSet struct {
	dir, name    string
	scales       []float64
	ownedByOther func(string) bool
	// pngOnly is set for a font, whose pages are PNG images only.
	pngOnly bool
}

// extraPages returns the slash-separated paths of the page files of ps's name in its folder, as game pack names them, that outputs does not list, sorted. A missing folder has none.
func (b *Builder) extraPages(ps pageSet, outputs []string) ([]string, error) {
	dir := path.Clean(ps.dir)
	if !fs.ValidPath(dir) {
		return nil, fmt.Errorf("invalid page directory %q", ps.dir)
	}
	root, err := os.OpenRoot(b.Root)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}
	defer func() { _ = root.Close() }()
	entries, err := fs.ReadDir(root.FS(), dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var extra []string
	for _, e := range entries {
		p := path.Join(dir, e.Name())
		if ps.pngOnly && path.Ext(p) != ".png" {
			continue
		}
		if e.Type().IsRegular() && isPageForSet(ps, p, e.Name()) && !slices.Contains(outputs, p) {
			extra = append(extra, p)
		}
	}
	return extra, nil
}

func isPageForSet(ps pageSet, p, base string) bool {
	if ps.pngOnly {
		return isPage(ps.name, "", base)
	}
	for _, s := range ps.scales {
		if isPage(ps.name, project.AtlasScaleSuffix(s), base) {
			return true
		}
	}
	if isPage(ps.name, "", base) || isAnyReducedScalePage(ps.name, base) {
		return ps.ownedByOther == nil || !ps.ownedByOther(p)
	}
	return false
}

func isOwnedByOtherTarget(a *project.Assets, selfAtlas int, p string) bool {
	if a == nil {
		return false
	}
	p = path.Clean(p)
	dir, base := path.Dir(p), path.Base(p)
	if p == path.Clean(a.CachePath()) {
		return true
	}
	for i, at := range a.Atlases {
		if i == selfAtlas || dir != path.Clean(at.Out) {
			continue
		}
		if len(at.Scales) > 0 {
			for _, s := range at.Scales {
				if isPage(at.Name, project.AtlasScaleSuffix(s), base) {
					return true
				}
			}
			continue
		}
		if isPage(at.Name, "", base) {
			return true
		}
	}
	for _, f := range a.Fonts {
		fdir, fname := f.FontPages()
		if p == path.Clean(f.Out) || (dir == fdir && path.Ext(p) == ".png" && isPage(fname, "", base)) {
			return true
		}
	}
	for _, t := range a.Textures {
		if p == path.Clean(t.Out) {
			return true
		}
	}
	for _, au := range a.Audio {
		if p == path.Clean(au.Out) {
			return true
		}
	}
	for _, m := range a.Models {
		if p == path.Clean(m.Out) {
			return true
		}
	}
	if a.Manifest != nil && p == path.Clean(a.Manifest.Out) {
		return true
	}
	if a.Remote != nil && p == path.Join(path.Clean(a.Remote.Out), "remote.yaml") {
		return true
	}
	return false
}

func isAnyReducedScalePage(name, base string) bool {
	ext := path.Ext(base)
	if ext != ".png" && ext != ".json" {
		return false
	}
	stem := strings.TrimSuffix(base, ext)
	at := strings.LastIndexByte(stem, '@')
	if at <= 0 || !strings.HasSuffix(stem, "x") {
		return false
	}
	s, err := strconv.ParseFloat(stem[at+1:len(stem)-1], 64)
	if err != nil || !(s > 0 && s < 1) {
		return false
	}
	return isPageStem(name, stem[:at])
}

// isPage reports whether base is the name of a page file game pack writes for the atlas name and optional scale suffix: name<suffix>.png and name<suffix>.json, or name-N<suffix>.png and name-N<suffix>.json when the atlas needs several pages. It matches the rule package project's Validate uses to keep other targets' files out of those names.
func isPage(name, suffix, base string) bool {
	ext := path.Ext(base)
	if ext != ".png" && ext != ".json" {
		return false
	}
	stem := strings.TrimSuffix(base, ext)
	if suffix != "" {
		var ok bool
		stem, ok = strings.CutSuffix(stem, suffix)
		if !ok {
			return false
		}
	}
	return isPageStem(name, stem)
}

func isPageStem(name, stem string) bool {
	if stem == name {
		return true
	}
	n, ok := strings.CutPrefix(stem, name+"-")
	if !ok || n == "" {
		return false
	}
	for _, c := range n {
		if c < '0' || c > '9' {
			return false
		}
	}
	return true
}

// writeFile writes data to name, creating its directory.
func writeFile(name string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(name), 0o755); err != nil {
		return err
	}
	return os.WriteFile(name, data, 0o644)
}

// redirectAssets returns a copy of a with every asset target's output path and
// the manifest's input directory rooted under dir, and with manifest embedding
// disabled so the generated manifest references app resources via "asset:" URIs.
func redirectAssets(a *project.Assets, dir string) (*project.Assets, error) {
	if strings.Contains(dir, `\`) {
		return nil, fmt.Errorf("assetbuild: resources dir %q must use forward slashes", dir)
	}
	dir = path.Clean(dir)
	if !fs.ValidPath(dir) || dir == "." {
		return nil, fmt.Errorf("assetbuild: resources dir %q must be a relative directory inside the project", dir)
	}
	out := &project.Assets{
		Cache:      a.Cache,
		Atlases:    slices.Clone(a.Atlases),
		Textures:   slices.Clone(a.Textures),
		Audio:      slices.Clone(a.Audio),
		Fonts:      slices.Clone(a.Fonts),
		Models:     slices.Clone(a.Models),
		DataTables: slices.Clone(a.DataTables),
	}
	for i := range out.Atlases {
		out.Atlases[i].Out = redirectOutputPath(out.Atlases[i].Out, dir)
		out.Atlases[i].Scales = slices.Clone(out.Atlases[i].Scales)
	}
	for i := range out.Textures {
		out.Textures[i].Out = redirectOutputPath(out.Textures[i].Out, dir)
	}
	for i := range out.Audio {
		out.Audio[i].Out = redirectOutputPath(out.Audio[i].Out, dir)
	}
	for i := range out.Fonts {
		out.Fonts[i].Out = redirectOutputPath(out.Fonts[i].Out, dir)
	}
	for i := range out.Models {
		out.Models[i].Out = redirectOutputPath(out.Models[i].Out, dir)
	}
	for i := range out.DataTables {
		out.DataTables[i].Out = redirectOutputPath(out.DataTables[i].Out, dir)
	}
	if a.Manifest != nil {
		m := *a.Manifest
		m.In = redirectOutputPath(m.In, dir)
		m.Embed = false
		m.EmbedDir = ""
		out.Manifest = &m
	}
	if a.Remote != nil {
		r := *a.Remote
		r.Include = slices.Clone(a.Remote.Include)
		if r.In != "" {
			r.In = redirectOutputPath(r.In, dir)
		}
		out.Remote = &r
	}
	return out, nil
}

func redirectOutputPath(p, dir string) string {
	p = path.Clean(p)
	if p == dir || strings.HasPrefix(p, dir+"/") {
		return p
	}
	if p == "assets" {
		return dir
	}
	if rest, ok := strings.CutPrefix(p, "assets/"); ok {
		return path.Join(dir, rest)
	}
	return path.Join(dir, p)
}

func filterAssets(a *project.Assets, include, exclude []string) *project.Assets {
	if a == nil || (len(include) == 0 && len(exclude) == 0) {
		return a
	}
	out := &project.Assets{
		Cache:    a.Cache,
		Manifest: a.Manifest,
		Remote:   a.Remote,
	}
	for _, at := range a.Atlases {
		if assetTargetIncluded(include, exclude, at.In, path.Join(at.Out, at.Name)) {
			out.Atlases = append(out.Atlases, at)
		}
	}
	for _, t := range a.Textures {
		if assetTargetIncluded(include, exclude, t.In, t.Out) {
			out.Textures = append(out.Textures, t)
		}
	}
	for _, au := range a.Audio {
		if assetTargetIncluded(include, exclude, au.In, au.Out) {
			out.Audio = append(out.Audio, au)
		}
	}
	for _, f := range a.Fonts {
		if assetTargetIncluded(include, exclude, f.In, f.Out) {
			out.Fonts = append(out.Fonts, f)
		}
	}
	for _, m := range a.Models {
		if assetTargetIncluded(include, exclude, m.In, m.Out) {
			out.Models = append(out.Models, m)
		}
	}
	for _, dt := range a.DataTables {
		if assetTargetIncluded(include, exclude, dt.In, dt.Out) {
			out.DataTables = append(out.DataTables, dt)
		}
	}
	return out
}

func assetTargetIncluded(include, exclude []string, inPath, outPath string) bool {
	if len(exclude) > 0 {
		if !project.MatchAssetFilter(nil, exclude, outPath) || !project.MatchAssetFilter(nil, exclude, inPath) {
			return false
		}
	}
	if len(include) > 0 {
		return project.MatchAssetFilter(include, nil, outPath) || project.MatchAssetFilter(include, nil, inPath)
	}
	return true
}
