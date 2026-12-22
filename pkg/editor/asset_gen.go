package editor

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	_ "image/gif"
	_ "image/jpeg"
	"image/png"
	"io"
	"io/fs"
	"maps"
	"math"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"

	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/nsgo-dev/nsgo-game/internal/csscolor"
	"github.com/nsgo-dev/nsgo-game/pkg/editor/theme"
	"github.com/nsgo-dev/nsgo-game/pkg/gltf"
	"github.com/nsgo-dev/nsgo-game/pkg/importsettings"
	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"github.com/nsgo-dev/nsgo-game/pkg/project"
	"github.com/nsgo-dev/nsgo-game/pkg/tooling/audioconv"
	"github.com/nsgo-dev/nsgo-game/pkg/tooling/credits"
	"github.com/nsgo-dev/nsgo-game/pkg/tooling/genjob"
	"github.com/nsgo-dev/nsgo-game/pkg/tooling/genparams"
	"github.com/nsgo-dev/nsgo-game/pkg/tooling/texseam"
	"github.com/nsgo-dev/nsgo/audio"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui"
)

const (
	maxGeneratedImageBytes        = 16 << 20 // 16 MiB
	maxGeneratedAudioBytes        = 32 << 20 // 32 MiB
	maxGeneratedImageDim          = 4096
	maxGeneratedCandidates        = 16
	maxGeneratedTotalDecodedBytes = 64 << 20 // 64 MiB total decoded pixels/audio per request
	maxGeneratedBriefBytes        = 1 << 20  // 1 MiB
	maxGeneratedSourceBytes       = 1 << 20  // 1 MiB
	defaultAssetGenConnectTimeout = 30 * time.Second
	defaultAssetGenCallTimeout    = 60 * time.Second
	defaultAssetGenRemoteTimeout  = 15 * time.Minute
	maxAssetGenRemotePolls        = 3600
	maxGeneratedElapsed           = 24 * time.Hour
)

var errAssetGenMergeConflict = errors.New("editor: resolve merge conflicts before using generated assets")

type assetGenRemotePendingError struct{ task string }

func (e *assetGenRemotePendingError) Error() string {
	return fmt.Sprintf("editor: generator task %q is running; configure a statusTool to poll it", e.task)
}

// AssetGeneratorKind classifies the media type an MCP generator server produces.
type AssetGeneratorKind string

const (
	// AssetGenImages produces image candidates (PNG/JPEG/GIF decoded strictly to pixels in memory).
	AssetGenImages AssetGeneratorKind = "images"
	// AssetGenSound produces audio candidates (WAV/OGG decoded strictly in memory).
	AssetGenSound AssetGeneratorKind = "sound"
	// AssetGenTextures produces PBR texture candidates (albedo PNG plus optional normal and roughness maps and a deterministic .material.yaml draft).
	AssetGenTextures AssetGeneratorKind = "textures"
	// AssetGenModels produces 3D model candidates (glTF 2.0 binary validated strictly in memory with pkg/gltf).
	AssetGenModels AssetGeneratorKind = "models"
	// AssetGenAnimation produces animation candidates (a sprite strip sliced into an atlas JSON or glTF animation clips validated with pkg/gltf).
	AssetGenAnimation AssetGeneratorKind = "animation"
	// AssetGenTiles produces tileset candidates (a tileset image plus a deterministic .tileset.yaml draft with terrain rules).
	AssetGenTiles AssetGeneratorKind = "tiles"
)

// Valid reports whether k is a recognized asset generator kind that a generator server may be configured with.
func (k AssetGeneratorKind) Valid() bool {
	return k == AssetGenImages || k == AssetGenSound || k == AssetGenTextures || k == AssetGenModels || k == AssetGenAnimation || k == AssetGenTiles
}

// Generatable reports whether candidates of kind k can be decoded and validated in memory, which GenerateAsset requires before any candidate is shown or picked.
func (k AssetGeneratorKind) Generatable() bool {
	return k.Valid()
}

// GeneratorServerConfig describes one MCP generator server configured under Settings > Tools.
type GeneratorServerConfig struct {
	// Name uniquely identifies the generator server (for example "pixel-gen" or "sfx-gen").
	Name string `yaml:"name" schema:"required,minLength=1"`
	// Kind declares what kind of assets the generator produces ("images", "sound", "textures", "models", "animation" or "tiles").
	Kind AssetGeneratorKind `yaml:"kind" schema:"required,enum=images|sound|textures|models|animation|tiles"`
	// Command is the executable launched over stdio MCP transport when connecting from Settings > Tools.
	Command string `yaml:"command,omitempty"`
	// Args are command-line arguments passed to Command.
	Args []string `yaml:"args,omitempty"`
	// Tool optionally names the specific MCP tool to invoke; empty selects the first matching generate tool advertised by the server.
	Tool string `yaml:"tool,omitempty"`
	// StatusTool optionally names the MCP tool used to poll a remote task returned by Tool.
	StatusTool string `yaml:"statusTool,omitempty"`
	// Params names the generator's wire keys the canonical vocabulary does not cover, as canonical key to wire key (for example aspectRatio to aspect_ratio); a dotted wire key targets a property nested one object deep. A wire key the tool's schema does not declare, and a canonical key outside the vocabulary, are refused when the server connects.
	Params map[string]string `yaml:"params,omitempty"`
}

// AssetGeneratorServer describes the live status of a configured or connected MCP generator server.
type AssetGeneratorServer struct {
	Config    GeneratorServerConfig
	Connected bool
	ToolName  string
	Error     string
}

// AssetPreviewBackground defines one selectable preview backdrop for image candidates (such as a level floor or checkerboard).
type AssetPreviewBackground struct {
	ID      string
	Label   string
	Color   core.Color
	Checker bool
}

// AssetStyleBrief holds the art and audio rules read from brief.yaml (or defaults) used to check generated candidates.
type AssetStyleBrief struct {
	// Summary is the short style description shown in the inspector's STYLE AGAINST THE BRIEF section.
	Summary string
	// PixelGrid is the base pixel art grid size in pixels (for example 16); 0 disables grid checks.
	PixelGrid int
	// MaxColors is the maximum shading color count allowed before outline colors (for example 4); 0 disables palette checks.
	MaxColors int
	// OutlineColors is the number of extra outline colors allowed alongside MaxColors (default 1).
	OutlineColors int
	// MinContrast is the minimum WCAG luminance contrast ratio against the preview background (default 3.0).
	MinContrast float64
	// TargetLoudDB is the target RMS loudness in dBFS for generated sound effects (default -14.0).
	TargetLoudDB float64
	// MaxPeakDB is the maximum allowed peak amplitude in dBFS for generated sounds (default -0.5).
	MaxPeakDB float64
	// LoudnessTolDB is the allowed loudness deviation from TargetLoudDB or reference sound in dB (default 3.0).
	LoudnessTolDB float64
	// MaxModelTriangles is the maximum triangle budget for generated 3D models (default 10000).
	MaxModelTriangles int
	// MaxModelTextures is the maximum number of embedded textures allowed in a generated 3D model (default 4).
	MaxModelTextures int
	// MaxModelTextureDim is the maximum width or height in pixels for an embedded texture in a generated 3D model (default 1024).
	MaxModelTextureDim int
	// MaxModelBounds is the maximum world-unit bounding extent along any axis for generated 3D models (default 10.0).
	MaxModelBounds float64
	// TileSize is the default tile width and height in pixels for generated tilesets (defaults to PixelGrid or 16).
	TileSize int
	// Backgrounds are the selectable preview backdrops shown in PREVIEW ON.
	Backgrounds []AssetPreviewBackground
}

// ComposeAssetPrompt combines the person's prompt with the brief's stable art
// direction and kind-specific framing constraints in a deterministic order.
func ComposeAssetPrompt(prompt string, brief AssetStyleBrief, kind AssetGeneratorKind) string {
	parts := []string{strings.TrimSpace(prompt), strings.TrimSpace(brief.Summary)}
	switch kind {
	case AssetGenImages:
		parts = append(parts, "transparent background, full subject with comfortable margin")
	case AssetGenSound:
		parts = append(parts, "match the brief's tone and audio direction")
	case AssetGenTextures:
		parts = append(parts, "seamless tiling surface texture matching the brief's material direction")
	case AssetGenModels:
		parts = append(parts, "clean glTF 2.0 3D model within the brief's bounds, triangle and texture budgets")
	case AssetGenAnimation:
		parts = append(parts, "consistent animation frames matching the brief's proportions and silhouette")
	case AssetGenTiles:
		parts = append(parts, "crisp grid-aligned tileset matching the brief's tile size and terrain style")
	}
	var out []string
	for _, p := range parts {
		if p != "" {
			out = append(out, p)
		}
	}
	return strings.Join(out, "\n\n")
}

// AssetReferenceHash returns the SHA-256 digest of reference bytes sent to a generator.
func AssetReferenceHash(data []byte) string {
	sum := sha256.Sum256(data)
	return fmt.Sprintf("%x", sum[:])
}

// DefaultAssetStyleBrief returns default art and audio brief checks matching a 16 px pixel-art game.
func DefaultAssetStyleBrief() AssetStyleBrief {
	return AssetStyleBrief{
		Summary:            "16 px pixel art, 4-colour shading, cold stone with warm torch light. 1 px dark outline on characters.",
		PixelGrid:          16,
		MaxColors:          4,
		OutlineColors:      1,
		MinContrast:        3.0,
		TargetLoudDB:       -14.0,
		MaxPeakDB:          -0.5,
		LoudnessTolDB:      3.0,
		MaxModelTriangles:  defaultBriefMaxModelTriangles,
		MaxModelTextures:   defaultBriefMaxModelTextures,
		MaxModelTextureDim: defaultBriefMaxModelTexDim,
		MaxModelBounds:     defaultBriefMaxModelBounds,
		TileSize:           defaultBriefTileSize,
		Backgrounds: []AssetPreviewBackground{
			{ID: "floor3", Label: "Floor 3", Color: theme.CompositeOver(ui.Alpha(theme.Dark().Accent.Fg, 0.12), theme.Dark().Raised)},
			{ID: "floor1", Label: "Floor 1", Color: theme.CompositeOver(ui.Alpha(theme.Dark().Changed.Fg, 0.08), theme.Dark().Raised)},
			{ID: "checker", Label: "Checker", Color: theme.Dark().Raised, Checker: true},
		},
	}
}

// AssetStyleCheck is one pass/fail style verification result shown on a candidate card and inspector.
type AssetStyleCheck struct {
	Pass    bool
	Title   string
	Summary string
	Detail  string
}

// AssetGenerationStatus classifies the lifecycle state of a generated asset entry in the GENERATED rail.
type AssetGenerationStatus string

const (
	AssetGenPending        AssetGenerationStatus = "pending"
	AssetGenPicked         AssetGenerationStatus = "picked"
	AssetGenInUse          AssetGenerationStatus = "in_use"
	AssetGenLicenseUnknown AssetGenerationStatus = "license_unknown"
)

// GeneratedCandidate holds one untrusted candidate decoded strictly in memory (never written to disk before Pick).
type GeneratedCandidate struct {
	ID                    string
	Seed                  *int64
	MimeType              string
	CleanBytes            []byte
	ExtraFiles            []GeneratedAssetFile
	Width                 int
	Height                int
	Pixels                *image.RGBA
	Image                 core.ImageSource
	ColorCount            int
	HasAntiAliasing       bool
	ContrastRatio         float64
	Duration              time.Duration
	SampleRate            int
	Channels              int
	LoudnessDBFS          float64
	PeakDBFS              float64
	AudioLoudnessMeasured bool
	Waveform              []float32
	AudioCheckPass        bool
	AudioCheckText        string
	ModelTriangles        int
	ModelVertices         int
	ModelTextures         int
	ModelMaxTextureDim    int
	ModelBoundsMin        [3]float32
	ModelBoundsMax        [3]float32
	ModelAnimations       []string
	ModelDoc              *gltf.Document
	AnimFrameCount        int
	AnimFrameWidth        int
	AnimFrameHeight       int
	AnimFPS               int
	AnimClipName          string
	TileWidth             int
	TileHeight            int
	TileColumns           int
	TileCount             int
	TerrainNames          []string
	Recommended           bool
	RecommendationReason  string
	Checks                []AssetStyleCheck
	License               string
	CommercialUse         bool
}

// AssetGenerationRequest holds one image or sound generation request and its in-memory candidates.
type AssetGenerationRequest struct {
	ID         string
	TargetPath string
	Kind       AssetGeneratorKind
	Generator  string
	// RemoteTask is the provider task checkpoint returned for asynchronous generators.
	RemoteTask string
	Model      string
	Prompt     string
	// ComposedPrompt is the text actually sent to the generator: Prompt followed by the brief's style summary and the kind's framing suffix (ComposeAssetPrompt).
	ComposedPrompt      string
	UserPrompt          string
	References          []string
	ReferenceAsset      string
	RefWidth            int
	RefHeight           int
	RefPixels           *image.RGBA
	RefImage            core.ImageSource
	RefLoudDB           *float64
	RefSoundName        string
	Count               int
	Elapsed             time.Duration
	License             string
	CommercialUse       bool
	Status              AssetGenerationStatus
	UsageCount          int
	PickedCandidateID   string
	SelectedCandidateID string
	Candidates          []GeneratedCandidate
	LastNote            string
	// ReferenceHashes maps each reference that named a readable project file to the lowercase hex SHA-256 of its bytes when the request was sent.
	ReferenceHashes map[string]string
	// Parameters holds the canonical generation arguments sent to the generator other than target, prompt and references, formatted as strings for the .source.yaml sidecar.
	Parameters map[string]string
	// DerivedFrom names the candidate a Vary this or Refine started from; nil for a fresh generation or a Regenerate.
	DerivedFrom *importsettings.AssetSourceParent
	fingerprint string
}

// GenerateAssetParams configures an MCP asset generation call.
type GenerateAssetParams struct {
	// TargetPath is the project-relative slash path where the asset will be written once picked (for example "art/characters/slime_frost.png").
	TargetPath string
	// Generator names the connected MCP generator server to invoke; empty picks the first connected server matching Kind.
	Generator string
	// Kind selects images or sound; empty is inferred from TargetPath's extension or Generator's kind.
	Kind AssetGeneratorKind
	// Model optionally requests a specific generator model.
	Model string
	// Prompt is the person's generation prompt; the editor sends ComposeAssetPrompt's composition of it to the MCP server and records Prompt itself in .source.yaml.
	Prompt string
	// UserPrompt is an optional human-facing summary quote shown in the request header (defaults to Prompt).
	UserPrompt string
	// References lists project-relative asset or brief references sent to the generator (for example "art/characters/slime.png", "brief.yaml#art").
	References []string
	// Count is the number of candidates to request (defaults to 4 for images and 3 for sounds).
	Count int
	// BaseSeed optionally suggests a starting seed.
	BaseSeed *int64
	// VaryFromSeed optionally requests variations anchored on an earlier candidate's seed.
	VaryFromSeed *int64
	// Refine optionally adds refinement words while keeping the same references.
	Refine string
	// DerivedFrom optionally names the asset bytes this request varies or refines; Pick records it in the .source.yaml sidecar.
	DerivedFrom *importsettings.AssetSourceParent
	// ExtraParams holds the schema-declared generation parameters the fixed fields above do not carry, keyed by canonical key (for example "aspectRatio", "background", "duration"); a key the connected tool's schema does not declare is refused before any call.
	ExtraParams map[string]any
}

type assetGenServerConn struct {
	config     GeneratorServerConfig
	session    *sdkmcp.ClientSession
	tool       string
	statusTool string
	errMsg     string
	// params is the tool's schema resolved onto canonical keys; nil when the
	// tool advertises no argument schema, which leaves the legacy private
	// argument set unvalidated.
	params *genparams.Map
}

type assetGenState struct {
	mu                sync.Mutex
	open              bool
	rev               uint64
	epoch             uint64
	inFlightCancel    context.CancelFunc
	inFlightSeq       uint64
	inFlightRequestID string
	busy              bool
	busyLabel         string
	servers           map[string]*assetGenServerConn
	serverOrder       []string
	configured        []GeneratorServerConfig
	requests          []*AssetGenerationRequest
	lastPickByReq     map[string]*pickGeneratedAssetCmd
	activeRequestID   string
	activeSoundReqID  string
	previewBGID       string
	brief             AssetStyleBrief
	briefLoaded       bool
	briefErr          string
	licenses          []credits.GeneratedAssetLicense
	licenseScanErr    string
	approvalAuthor    string
	playingReqID      string
	playingCandID     string
	refineDraft       string
	licenseDraft      string
	licenseEditPath   string
	licenseEditComm   bool
	// paramValues holds the generation parameter values chosen in the Generated Assets UI, per generator, as canonical key to value. They travel as ExtraParams on the request's vary, refine and regenerate calls.
	paramValues map[string]map[string]any
	nextSeq     int
}

func (e *Editor) ensureAssetGenLocked() {
	if e.assetGen.servers == nil {
		e.assetGen.servers = make(map[string]*assetGenServerConn)
	}
	if e.assetGen.lastPickByReq == nil {
		e.assetGen.lastPickByReq = make(map[string]*pickGeneratedAssetCmd)
	}
	if e.assetGen.paramValues == nil {
		e.assetGen.paramValues = make(map[string]map[string]any)
	}
	if !e.assetGen.briefLoaded {
		e.assetGen.brief = DefaultAssetStyleBrief()
	}
	if e.assetGen.previewBGID == "" && len(e.assetGen.brief.Backgrounds) > 0 {
		e.assetGen.previewBGID = e.assetGen.brief.Backgrounds[0].ID
	}
}

func (e *Editor) cancelAssetGenOps() {
	if e == nil {
		return
	}
	e.assetGen.mu.Lock()
	cancel := e.assetGen.inFlightCancel
	e.assetGen.inFlightCancel = nil
	e.assetGen.inFlightSeq++
	wasBusy := e.assetGen.busy
	e.assetGen.busy = false
	e.assetGen.busyLabel = ""
	if wasBusy {
		e.assetGen.rev++
	}
	e.assetGen.mu.Unlock()
	if cancel != nil {
		cancel()
	}
}

// resetAssetGenForProject cancels in-flight generation, disconnects project-scoped generator sessions,
// stops audio audition, and clears all generated-asset requests, brief rules, license scans, and drafts
// so switching projects or demos never leaks stale state or writes across projects.
func (e *Editor) resetAssetGenForProject() {
	if e == nil {
		return
	}
	e.assetGen.mu.Lock()
	cancel := e.assetGen.inFlightCancel
	e.assetGen.inFlightCancel = nil
	e.assetGen.inFlightSeq++
	e.assetGen.epoch++
	e.assetGen.busy = false
	e.assetGen.busyLabel = ""
	e.assetGen.open = false
	e.assetGen.requests = nil
	e.assetGen.lastPickByReq = nil
	e.assetGen.activeRequestID = ""
	e.assetGen.activeSoundReqID = ""
	e.assetGen.previewBGID = ""
	e.assetGen.brief = DefaultAssetStyleBrief()
	e.assetGen.briefLoaded = false
	e.assetGen.briefErr = ""
	e.assetGen.licenses = nil
	e.assetGen.licenseScanErr = ""
	e.assetGen.playingReqID = ""
	e.assetGen.playingCandID = ""
	e.assetGen.refineDraft = ""
	e.assetGen.licenseDraft = ""
	e.assetGen.licenseEditPath = ""
	e.assetGen.licenseEditComm = false
	var sessions []*sdkmcp.ClientSession
	for _, conn := range e.assetGen.servers {
		if conn != nil && conn.session != nil {
			sessions = append(sessions, conn.session)
			conn.session = nil
		}
	}
	e.assetGen.servers = nil
	e.assetGen.serverOrder = nil
	e.assetGen.rev++
	e.assetGen.mu.Unlock()

	if cancel != nil {
		cancel()
	}
	for _, s := range sessions {
		_ = s.Close()
	}
	e.stopAudioAudition()
}

func (e *Editor) assetGenRev() uint64 {
	if e == nil {
		return 0
	}
	e.assetGen.mu.Lock()
	defer e.assetGen.mu.Unlock()
	return e.assetGen.rev
}

// AssetGeneratorOpen reports whether the full-window Generated Assets screen is open.
func (e *Editor) AssetGeneratorOpen() bool {
	if e == nil {
		return false
	}
	e.assetGen.mu.Lock()
	defer e.assetGen.mu.Unlock()
	return e.assetGen.open
}

// SetAssetGeneratorOpen opens or closes the full-window Generated Assets screen.
func (e *Editor) SetAssetGeneratorOpen(open bool) {
	if e == nil {
		return
	}
	if open && (e.playing || e.MergeConflictOpen()) {
		return
	}
	e.assetGen.mu.Lock()
	e.ensureAssetGenLocked()
	changed := e.assetGen.open != open
	e.assetGen.open = open
	if changed {
		e.assetGen.rev++
	}
	e.assetGen.mu.Unlock()
	if open {
		e.CloseAskInPlace()
		e.LoadAssetStyleBrief()
		e.RefreshGeneratedAssetLicenses()
	} else {
		e.StopGeneratedSoundCandidate()
	}
	if changed {
		e.notify()
	}
}

// CancelAssetGeneration explicitly cancels the active generation and records
// the cancellation. Closing the Generated Assets screen leaves it running.
func (e *Editor) CancelAssetGeneration() {
	if e == nil {
		return
	}
	e.assetGen.mu.Lock()
	cancel := e.assetGen.inFlightCancel
	requestID := e.assetGen.inFlightRequestID
	e.assetGen.inFlightCancel = nil
	e.assetGen.inFlightRequestID = ""
	e.assetGen.inFlightSeq++
	e.assetGen.busy = false
	e.assetGen.busyLabel = ""
	e.assetGen.rev++
	e.assetGen.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	if requestID != "" && e.ProjectPath != "" {
		root := filepath.Dir(e.ProjectPath)
		if job, err := os.ReadFile(filepath.Join(assetGenJobDir(root, requestID), "job.yaml")); err == nil {
			if parsed, parseErr := genjob.Parse(job); parseErr == nil {
				parsed.State, parsed.Phase, parsed.Error = genjob.StateCancelled, "cancelled", "cancelled by editor"
				if encoded, encodeErr := genjob.Encode(parsed); encodeErr == nil {
					_ = writeAssetGenFile(filepath.Join(assetGenJobDir(root, requestID), "job.yaml"), encoded)
				}
			}
		}
	}
	e.notify()
}

// CloseAssetGenerator closes the Generated Assets screen and returns to the scene editor.
func (e *Editor) CloseAssetGenerator() {
	e.SetAssetGeneratorOpen(false)
}

// AssetApprovalAuthor returns the author name recorded in approvedBy when picking a generated candidate.
func (e *Editor) AssetApprovalAuthor() string {
	if e == nil {
		return "editor"
	}
	e.assetGen.mu.Lock()
	defer e.assetGen.mu.Unlock()
	if strings.TrimSpace(e.assetGen.approvalAuthor) != "" {
		return strings.TrimSpace(e.assetGen.approvalAuthor)
	}
	if user := strings.TrimSpace(os.Getenv("USER")); user != "" {
		return user
	}
	return "editor"
}

// SetAssetApprovalAuthor sets the author name written to approvedBy in <file>.source.yaml when picking a candidate.
func (e *Editor) SetAssetApprovalAuthor(author string) {
	if e == nil {
		return
	}
	e.assetGen.mu.Lock()
	e.assetGen.approvalAuthor = strings.TrimSpace(author)
	e.assetGen.rev++
	e.assetGen.mu.Unlock()
	e.notify()
}

// SetAssetStyleBrief overrides the active style brief used to check generated candidates and re-evaluates all in-memory candidates.
func (e *Editor) SetAssetStyleBrief(brief AssetStyleBrief) {
	if e == nil {
		return
	}
	if len(brief.Backgrounds) == 0 {
		brief.Backgrounds = DefaultAssetStyleBrief().Backgrounds
	}
	if brief.MinContrast <= 0 {
		brief.MinContrast = 3.0
	}
	if brief.TargetLoudDB == 0 {
		brief.TargetLoudDB = -14.0
	}
	if brief.MaxPeakDB == 0 {
		brief.MaxPeakDB = -0.5
	}
	if brief.LoudnessTolDB <= 0 {
		brief.LoudnessTolDB = 3.0
	}
	if brief.MaxModelTriangles <= 0 {
		brief.MaxModelTriangles = defaultBriefMaxModelTriangles
	}
	if brief.MaxModelTextures <= 0 {
		brief.MaxModelTextures = defaultBriefMaxModelTextures
	}
	if brief.MaxModelTextureDim <= 0 {
		brief.MaxModelTextureDim = defaultBriefMaxModelTexDim
	}
	if brief.MaxModelBounds <= 0 {
		brief.MaxModelBounds = defaultBriefMaxModelBounds
	}
	if brief.TileSize <= 0 {
		if brief.PixelGrid > 0 {
			brief.TileSize = brief.PixelGrid
		} else {
			brief.TileSize = defaultBriefTileSize
		}
	}
	e.assetGen.mu.Lock()
	e.ensureAssetGenLocked()
	e.assetGen.brief = brief
	e.assetGen.briefLoaded = true
	if !hasPreviewBG(brief.Backgrounds, e.assetGen.previewBGID) {
		e.assetGen.previewBGID = brief.Backgrounds[0].ID
	}
	bg := currentPreviewBGLocked(&e.assetGen)
	for _, req := range e.assetGen.requests {
		recheckRequestLocked(req, e.assetGen.brief, bg)
	}
	e.assetGen.rev++
	e.assetGen.mu.Unlock()
	e.notify()
}

// AssetStyleBrief returns the currently active style brief.
func (e *Editor) AssetStyleBrief() AssetStyleBrief {
	if e == nil {
		return DefaultAssetStyleBrief()
	}
	e.assetGen.mu.Lock()
	e.ensureAssetGenLocked()
	b := e.assetGen.brief
	b.Backgrounds = slices.Clone(b.Backgrounds)
	e.assetGen.mu.Unlock()
	return b
}

// LoadAssetStyleBrief reads brief.yaml from the open project root through project.ParseBrief when present, falling back to DefaultAssetStyleBrief for omitted limits.
// A brief that does not parse leaves the defaults in place and is reported by AssetStyleBriefError and in the generator's style panel.
func (e *Editor) LoadAssetStyleBrief() AssetStyleBrief {
	if e == nil || e.ProjectPath == "" {
		return e.AssetStyleBrief()
	}
	root := filepath.Dir(e.ProjectPath)
	briefPath := filepath.Join(root, project.BriefFileName)
	var data []byte
	var err error
	if err = verifyAssetGenReadPath(root, briefPath, project.BriefFileName); err == nil {
		data, err = readBoundedAssetFile(briefPath, maxGeneratedBriefBytes)
	}
	if err != nil {
		e.assetGen.mu.Lock()
		e.ensureAssetGenLocked()
		if !e.assetGen.briefLoaded {
			e.assetGen.brief = DefaultAssetStyleBrief()
			e.assetGen.briefLoaded = true
		}
		out := e.assetGen.brief
		out.Backgrounds = slices.Clone(out.Backgrounds)
		e.assetGen.mu.Unlock()
		if errors.Is(err, fs.ErrNotExist) {
			e.setAssetStyleBriefError(nil)
		} else {
			e.setAssetStyleBriefError(err)
		}
		return out
	}
	b, err := project.ParseBrief(data)
	if err != nil {
		e.SetAssetStyleBrief(DefaultAssetStyleBrief())
		e.setAssetStyleBriefError(loaderr.WithFile(err, project.BriefFileName))
		return e.AssetStyleBrief()
	}
	parsed := assetStyleBriefFromProject(b)
	e.SetAssetStyleBrief(parsed)
	e.setAssetStyleBriefError(nil)
	return e.AssetStyleBrief()
}

// AssetStyleBriefError returns why brief.yaml could not be read for the asset generator, or "" when it loaded or does not exist.
func (e *Editor) AssetStyleBriefError() string {
	if e == nil {
		return ""
	}
	e.assetGen.mu.Lock()
	defer e.assetGen.mu.Unlock()
	return e.assetGen.briefErr
}

func (e *Editor) setAssetStyleBriefError(err error) {
	msg := ""
	if err != nil {
		msg = err.Error()
	}
	e.assetGen.mu.Lock()
	changed := e.assetGen.briefErr != msg
	e.assetGen.briefErr = msg
	if changed {
		e.assetGen.rev++
	}
	e.assetGen.mu.Unlock()
	if changed {
		e.notify()
	}
}

// assetStyleBriefFromProject maps a parsed brief onto DefaultAssetStyleBrief: the summary comes from art.direction, then artDirection, then pitch, and each limit under assets replaces its default when set.
func assetStyleBriefFromProject(b *project.Brief) AssetStyleBrief {
	out := DefaultAssetStyleBrief()
	if b == nil {
		return out
	}
	var artDirection string
	if b.Art != nil {
		artDirection = b.Art.Direction
	}
	for _, s := range []string{artDirection, b.ArtDirection, b.Pitch} {
		if s = strings.TrimSpace(s); s != "" {
			out.Summary = s
			break
		}
	}
	tileSize := 0
	if a := b.Assets; a != nil {
		if art := a.Art; art != nil {
			if art.PixelGrid > 0 {
				out.PixelGrid = art.PixelGrid
			}
			if art.MaxColors > 0 {
				out.MaxColors = art.MaxColors
			}
			if art.OutlineColors != nil {
				out.OutlineColors = *art.OutlineColors
			}
			if art.MinContrast > 0 {
				out.MinContrast = art.MinContrast
			}
			if len(art.Backgrounds) > 0 {
				bgs := make([]AssetPreviewBackground, 0, len(art.Backgrounds))
				for _, bg := range art.Backgrounds {
					c := theme.CompositeOver(ui.Alpha(theme.Dark().Accent.Fg, 0.12), theme.Dark().Raised)
					if bg.Color != "" {
						if parsed, err := csscolor.Parse(bg.Color); err == nil {
							c = parsed
						}
					}
					label := bg.Label
					if label == "" {
						label = bg.ID
					}
					bgs = append(bgs, AssetPreviewBackground{ID: bg.ID, Label: label, Color: c, Checker: bg.Checker})
				}
				out.Backgrounds = bgs
			}
		}
		if m := a.Models; m != nil {
			if m.MaxTriangles > 0 {
				out.MaxModelTriangles = m.MaxTriangles
			}
			if m.MaxTextures > 0 {
				out.MaxModelTextures = m.MaxTextures
			}
			if m.MaxTextureSize > 0 {
				out.MaxModelTextureDim = m.MaxTextureSize
			}
			if m.MaxBounds > 0 {
				out.MaxModelBounds = m.MaxBounds
			}
		}
		if a.Tiles != nil {
			tileSize = a.Tiles.TileSize
		}
		if au := a.Audio; au != nil {
			if au.TargetLoudnessDB < 0 {
				out.TargetLoudDB = au.TargetLoudnessDB
			}
			if au.MaxPeakDB < 0 {
				out.MaxPeakDB = au.MaxPeakDB
			}
			if au.ToleranceDB > 0 {
				out.LoudnessTolDB = au.ToleranceDB
			}
		}
	}
	if tileSize > 0 {
		out.TileSize = tileSize
	} else if out.PixelGrid > 0 {
		out.TileSize = out.PixelGrid
	}
	return out
}

func hasPreviewBG(bgs []AssetPreviewBackground, id string) bool {
	for _, b := range bgs {
		if b.ID == id {
			return true
		}
	}
	return false
}

func currentPreviewBGLocked(st *assetGenState) AssetPreviewBackground {
	for _, b := range st.brief.Backgrounds {
		if b.ID == st.previewBGID {
			return b
		}
	}
	if len(st.brief.Backgrounds) > 0 {
		return st.brief.Backgrounds[0]
	}
	return DefaultAssetStyleBrief().Backgrounds[0]
}

// AssetGenPreviewBackground returns the currently selected preview backdrop for generated image candidates.
func (e *Editor) AssetGenPreviewBackground() AssetPreviewBackground {
	if e == nil {
		return DefaultAssetStyleBrief().Backgrounds[0]
	}
	e.assetGen.mu.Lock()
	e.ensureAssetGenLocked()
	bg := currentPreviewBGLocked(&e.assetGen)
	e.assetGen.mu.Unlock()
	return bg
}

// SetAssetGenPreviewBackground switches the active preview backdrop (for example "floor3", "floor1", "checker") and updates contrast checks.
func (e *Editor) SetAssetGenPreviewBackground(bgID string) {
	if e == nil {
		return
	}
	e.assetGen.mu.Lock()
	e.ensureAssetGenLocked()
	if !hasPreviewBG(e.assetGen.brief.Backgrounds, bgID) || e.assetGen.previewBGID == bgID {
		e.assetGen.mu.Unlock()
		return
	}
	e.assetGen.previewBGID = bgID
	bg := currentPreviewBGLocked(&e.assetGen)
	for _, req := range e.assetGen.requests {
		recheckRequestLocked(req, e.assetGen.brief, bg)
	}
	e.assetGen.rev++
	e.assetGen.mu.Unlock()
	e.notify()
}

// ConnectAssetGenerator connects an MCP asset generator server over transport (for example an in-memory transport in tests or stdio CommandTransport on desktop) and discovers its generation tool.
func (e *Editor) ConnectAssetGenerator(ctx context.Context, cfg GeneratorServerConfig, transport sdkmcp.Transport) error {
	if e == nil {
		return errors.New("editor: nil editor")
	}
	cfg.Name = strings.TrimSpace(cfg.Name)
	if cfg.Name == "" {
		return errors.New("editor: generator server name is required")
	}
	if !cfg.Kind.Valid() {
		return fmt.Errorf("editor: invalid generator kind %q (want images, sound, textures, models, animation or tiles)", cfg.Kind)
	}
	if transport == nil {
		return errors.New("editor: nil MCP generator transport")
	}
	if ctx == nil {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(context.Background(), defaultAssetGenConnectTimeout)
		defer cancel()
	}

	client := sdkmcp.NewClient(&sdkmcp.Implementation{
		Name:    "nsgo-game-editor",
		Version: "1.0.0",
	}, nil)
	cs, err := client.Connect(ctx, transport, nil)
	if err != nil {
		e.assetGen.mu.Lock()
		e.ensureAssetGenLocked()
		e.upsertServerLocked(&assetGenServerConn{config: cfg, errMsg: err.Error()})
		e.assetGen.rev++
		e.assetGen.mu.Unlock()
		e.notify()
		return fmt.Errorf("editor: connect MCP generator %q: %w", cfg.Name, err)
	}

	var tools []*sdkmcp.Tool
	if cfg.Tool == "" || len(cfg.Params) > 0 {
		res, listErr := cs.ListTools(ctx, nil)
		if listErr != nil {
			_ = cs.Close()
			return fmt.Errorf("editor: list tools on MCP generator %q: %w", cfg.Name, listErr)
		}
		tools = res.Tools
	}
	toolName := strings.TrimSpace(cfg.Tool)
	if toolName == "" {
		toolName = pickGeneratorTool(tools, cfg.Kind)
		if toolName == "" {
			_ = cs.Close()
			return fmt.Errorf("editor: MCP generator %q advertises no tools", cfg.Name)
		}
	}
	// Resolve the tool's schema onto the canonical vocabulary, so requests
	// are validated before any paid call. A schema that is absent or empty
	// maps nothing, which keeps the legacy private argument set unvalidated.
	params, err := generatorSchemaMap(cs, ctx, toolName, cfg.Params, cfg.Name)
	if err != nil {
		_ = cs.Close()
		return err
	}

	e.assetGen.mu.Lock()
	e.ensureAssetGenLocked()
	var prev *sdkmcp.ClientSession
	if old, ok := e.assetGen.servers[cfg.Name]; ok && old != nil {
		prev = old.session
	}
	e.upsertServerLocked(&assetGenServerConn{
		config:     cfg,
		session:    cs,
		tool:       toolName,
		statusTool: cfg.StatusTool,
		params:     params,
	})
	e.assetGen.rev++
	e.assetGen.mu.Unlock()
	if prev != nil {
		_ = prev.Close()
	}
	e.Status = fmt.Sprintf("Connected MCP generator %s (%s)", cfg.Name, cfg.Kind)
	e.notify()
	return nil
}

// ConnectAssetGeneratorCommand connects a configured stdio MCP generator server process on desktop platforms.
func (e *Editor) ConnectAssetGeneratorCommand(ctx context.Context, cfg GeneratorServerConfig) error {
	if e == nil {
		return errors.New("editor: nil editor")
	}
	dir := ""
	if e.ProjectPath != "" {
		dir = filepath.Dir(e.ProjectPath)
	}
	transport, err := newAssetGeneratorCommandTransport(dir, cfg.Command, cfg.Args)
	if err != nil {
		return err
	}
	return e.ConnectAssetGenerator(ctx, cfg, transport)
}

// generatorSchemaMap lists the server's tools, picks the named tool's schema and resolves it onto the canonical vocabulary. A server that refuses ListTools, or a tool with no argument schema, maps nothing: the legacy private argument set goes unvalidated.
func generatorSchemaMap(cs *sdkmcp.ClientSession, ctx context.Context, toolName string, overrides map[string]string, serverName string) (*genparams.Map, error) {
	res, err := cs.ListTools(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("editor: list tools on MCP generator %q: %w", serverName, err)
	}
	var schema json.RawMessage
	for _, t := range res.Tools {
		if t != nil && strings.EqualFold(t.Name, toolName) {
			schema, err = json.Marshal(t.InputSchema)
			if err != nil {
				return nil, fmt.Errorf("editor: encode generator %q schema: %w", serverName, err)
			}
			break
		}
	}
	m, err := genparams.MapSchema(schema, overrides)
	if err != nil {
		return nil, fmt.Errorf("editor: resolve generator %q schema: %w", serverName, err)
	}
	return m, nil
}

func (e *Editor) upsertServerLocked(conn *assetGenServerConn) {
	name := conn.config.Name
	if _, exists := e.assetGen.servers[name]; !exists {
		e.assetGen.serverOrder = append(e.assetGen.serverOrder, name)
	}
	e.assetGen.servers[name] = conn
}

func pickGeneratorTool(tools []*sdkmcp.Tool, kind AssetGeneratorKind) string {
	preferred := []string{"generate_image", "generate_sprite", "generate_asset", "generate"}
	switch kind {
	case AssetGenSound:
		preferred = []string{"generate_sound", "generate_audio", "generate_sfx", "generate_asset", "generate"}
	case AssetGenTextures:
		preferred = []string{"generate_texture", "generate_material", "generate_asset", "generate"}
	case AssetGenModels:
		preferred = []string{"generate_model", "generate_mesh", "generate_3d", "generate_asset", "generate"}
	case AssetGenAnimation:
		preferred = []string{"generate_animation", "generate_anim", "generate_sprite_strip", "generate_asset", "generate"}
	case AssetGenTiles:
		preferred = []string{"generate_tiles", "generate_tileset", "generate_asset", "generate"}
	}
	for _, want := range preferred {
		for _, t := range tools {
			if t != nil && strings.EqualFold(t.Name, want) {
				return t.Name
			}
		}
	}
	for _, t := range tools {
		if t != nil && strings.Contains(strings.ToLower(t.Name), "generate") {
			return t.Name
		}
	}
	for _, t := range tools {
		if t != nil && t.Name != "" {
			return t.Name
		}
	}
	return ""
}

// DisconnectAssetGenerator closes and disconnects the named MCP generator server.
func (e *Editor) DisconnectAssetGenerator(name string) error {
	if e == nil {
		return nil
	}
	e.assetGen.mu.Lock()
	conn := e.assetGen.servers[name]
	var sess *sdkmcp.ClientSession
	if conn != nil {
		sess = conn.session
		conn.session = nil
		e.assetGen.rev++
	}
	e.assetGen.mu.Unlock()
	var err error
	if sess != nil {
		err = sess.Close()
	}
	e.notify()
	return err
}

// DisconnectAllAssetGenerators closes every connected MCP generator server session.
func (e *Editor) DisconnectAllAssetGenerators() {
	if e == nil {
		return
	}
	e.assetGen.mu.Lock()
	var sessions []*sdkmcp.ClientSession
	for _, conn := range e.assetGen.servers {
		if conn != nil && conn.session != nil {
			sessions = append(sessions, conn.session)
			conn.session = nil
		}
	}
	e.assetGen.mu.Unlock()
	for _, s := range sessions {
		_ = s.Close()
	}
}

// AssetGenerators returns all connected and configured MCP generator servers in deterministic order.
func (e *Editor) AssetGenerators() []AssetGeneratorServer {
	if e == nil {
		return nil
	}
	e.assetGen.mu.Lock()
	e.ensureAssetGenLocked()
	cfgList := cloneGeneratorConfigs(e.assetGen.configured)
	seen := make(map[string]bool, len(e.assetGen.serverOrder)+len(cfgList))
	var out []AssetGeneratorServer
	for _, name := range e.assetGen.serverOrder {
		conn := e.assetGen.servers[name]
		if conn == nil {
			continue
		}
		seen[name] = true
		out = append(out, AssetGeneratorServer{
			Config:    conn.config,
			Connected: conn.session != nil,
			ToolName:  conn.tool,
			Error:     conn.errMsg,
		})
	}
	e.assetGen.mu.Unlock()
	for _, cfg := range cfgList {
		if seen[cfg.Name] {
			continue
		}
		out = append(out, AssetGeneratorServer{
			Config:    cfg,
			Connected: false,
		})
	}
	return out
}

// SetGeneratorServerConfigs updates the configured MCP generator servers shown under Settings > Tools and GENERATORS · MCP, persisting to editor.yaml when SettingsPath is set. Refused when invoked by an agent.
func (e *Editor) SetGeneratorServerConfigs(servers []GeneratorServerConfig) error {
	if e == nil {
		return nil
	}
	if e.AgentMutating() || e.AgentActorActive() {
		return ErrAgentSettingsYouOnly
	}
	seen := make(map[string]bool, len(servers))
	for i, g := range servers {
		if strings.TrimSpace(g.Name) == "" {
			return fmt.Errorf("editor: generator server %d is missing name", i)
		}
		if seen[g.Name] {
			return fmt.Errorf("editor: duplicate generator server name %q", g.Name)
		}
		seen[g.Name] = true
		if !g.Kind.Valid() {
			return fmt.Errorf("editor: generator server %q has invalid kind %q (want images, sound, textures, models, animation or tiles)", g.Name, g.Kind)
		}
		for canonical := range g.Params {
			if err := genparams.ValidateOverrideKey(canonical); err != nil {
				return fmt.Errorf("editor: generator server %q: %w", g.Name, err)
			}
		}
	}
	cloned := cloneGeneratorConfigs(servers)
	// Build the next settings on a copy and validate it exactly as the settings loader does, so a rejected list leaves neither the in-memory settings nor the generator view changed and cannot block later saves.
	e.settingsMu.Lock()
	prev := e.settings
	next := e.settings
	if next.Version == 0 {
		next.Version = SettingsVersion
	}
	if len(cloned) > 0 || next.Agent != nil {
		var agent AgentSettings
		if next.Agent != nil {
			agent = *next.Agent
		}
		agent.Generators = cloneGeneratorConfigs(cloned)
		next.Agent = &agent
		if len(cloned) > 0 && next.Version < SettingsCurrentVersion {
			next.Version = SettingsCurrentVersion
		}
	}
	if err := validateAgentSettings(next.Agent, next.Version); err != nil {
		e.settingsMu.Unlock()
		return err
	}
	e.settings = next
	e.settingsMu.Unlock()
	if err := e.persistEditorSettings(); err != nil {
		e.settingsMu.Lock()
		e.settings = prev
		e.settingsMu.Unlock()
		return err
	}
	e.assetGen.mu.Lock()
	e.assetGen.configured = cloned
	e.assetGen.rev++
	e.assetGen.mu.Unlock()
	e.notify()
	return nil
}

func cloneGeneratorConfigs(in []GeneratorServerConfig) []GeneratorServerConfig {
	if len(in) == 0 {
		return nil
	}
	out := make([]GeneratorServerConfig, len(in))
	for i, c := range in {
		c.Args = slices.Clone(c.Args)
		c.Params = cloneParamsOverride(c.Params)
		out[i] = c
	}
	return out
}

// AssetGenParameterSpecs lists the canonical parameters the named generator's tool schema declares, sorted by canonical key; nil when the server is unknown or its schema maps nothing. The Generated Assets screen renders one control per parameter, and no control for a parameter the schema does not declare.
func (e *Editor) AssetGenParameterSpecs(generator string) []*genparams.Param {
	if e == nil {
		return nil
	}
	e.assetGen.mu.Lock()
	defer e.assetGen.mu.Unlock()
	conn := e.assetGen.servers[generator]
	if conn == nil || conn.params == nil {
		return nil
	}
	keys := conn.params.CanonicalKeys()
	if len(keys) == 0 {
		return nil
	}
	specs := make([]*genparams.Param, 0, len(keys))
	for _, key := range keys {
		if p, ok := conn.params.Param(key); ok {
			specs = append(specs, p)
		}
	}
	return specs
}

// AssetGenParamValue returns the value chosen in the Generated Assets UI for the generator's canonical parameter, nil when nothing is chosen.
func (e *Editor) AssetGenParamValue(generator, key string) any {
	if e == nil {
		return nil
	}
	e.assetGen.mu.Lock()
	defer e.assetGen.mu.Unlock()
	return e.assetGen.paramValues[generator][key]
}

// SetAssetGenParamValue stores the value chosen in the Generated Assets UI for the generator's canonical parameter; nil clears it.
func (e *Editor) SetAssetGenParamValue(generator, key string, value any) {
	if e == nil || generator == "" || key == "" {
		return
	}
	e.assetGen.mu.Lock()
	if e.assetGen.paramValues == nil {
		e.assetGen.paramValues = make(map[string]map[string]any)
	}
	if value == nil {
		delete(e.assetGen.paramValues[generator], key)
	} else {
		if e.assetGen.paramValues[generator] == nil {
			e.assetGen.paramValues[generator] = make(map[string]any)
		}
		e.assetGen.paramValues[generator][key] = value
	}
	e.assetGen.rev++
	e.assetGen.mu.Unlock()
	e.notify()
}

// assetGenStoredParams clones the parameter values chosen in the UI for the generator, dropping nil entries.
func (e *Editor) assetGenStoredParams(generator string) map[string]any {
	if e == nil {
		return nil
	}
	e.assetGen.mu.Lock()
	defer e.assetGen.mu.Unlock()
	vals := e.assetGen.paramValues[generator]
	if len(vals) == 0 {
		return nil
	}
	out := make(map[string]any, len(vals))
	for key, value := range vals {
		if value != nil {
			out[key] = value
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// applyAssetGenStoredParams merges the UI's chosen parameter values into the request as ExtraParams; values the request itself sets win.
func applyAssetGenStoredParams(e *Editor, generator string, params *GenerateAssetParams) {
	stored := e.assetGenStoredParams(generator)
	if len(stored) == 0 {
		return
	}
	if params.ExtraParams == nil {
		params.ExtraParams = stored
		return
	}
	for key, value := range stored {
		if _, set := params.ExtraParams[key]; !set {
			params.ExtraParams[key] = value
		}
	}
}

func cloneParamsOverride(in map[string]string) map[string]string {
	if len(in) == 0 {
		return nil
	}
	out := make(map[string]string, len(in))
	for k, v := range in {
		out[k] = v
	}
	return out
}

func inferAssetGenKind(targetPath string, fallback AssetGeneratorKind) AssetGeneratorKind {
	if fallback.Valid() {
		return fallback
	}
	lower := strings.ToLower(targetPath)
	switch {
	case strings.HasSuffix(lower, ".material.yaml"), strings.HasSuffix(lower, ".material.yml"):
		return AssetGenTextures
	case strings.HasSuffix(lower, ".tileset.yaml"), strings.HasSuffix(lower, ".tileset.yml"):
		return AssetGenTiles
	}
	switch strings.ToLower(path.Ext(targetPath)) {
	case ".wav", ".ogg", ".mp3", ".flac", ".m4a", ".aac", ".opus":
		return AssetGenSound
	case ".glb", ".gltf":
		return AssetGenModels
	default:
		return AssetGenImages
	}
}

func cleanAssetTargetPath(rel string) (string, error) {
	rel = strings.TrimSpace(rel)
	if rel == "" {
		return "", errors.New("editor: target asset path is required")
	}
	if strings.Contains(rel, `\`) || filepath.IsAbs(rel) || strings.HasPrefix(rel, "/") || (len(rel) >= 2 && rel[1] == ':') {
		return "", fmt.Errorf("editor: invalid target asset path %q", rel)
	}
	clean := path.Clean(rel)
	if !fs.ValidPath(clean) || clean == "." || strings.HasPrefix(clean, "/") || (len(clean) >= 2 && clean[1] == ':') {
		return "", fmt.Errorf("editor: invalid target asset path %q", rel)
	}
	if importsettings.IsSidecar(clean) || importsettings.IsAssetSource(clean) {
		return "", fmt.Errorf("editor: target asset path %q must name the media file, not a sidecar", rel)
	}
	return clean, nil
}

func normalizeAssetTargetForKind(target string, kind AssetGeneratorKind) (string, error) {
	lower := strings.ToLower(target)
	switch kind {
	case AssetGenTextures:
		if strings.HasSuffix(lower, ".material.yaml") || strings.HasSuffix(lower, ".material.yml") {
			stem := assetTargetStem(target)
			if stem == "" || strings.HasSuffix(stem, "/") {
				return "", fmt.Errorf("editor: invalid texture target path %q", target)
			}
			return cleanAssetTargetPath(stem + ".png")
		}
	case AssetGenTiles:
		if strings.HasSuffix(lower, ".tileset.yaml") || strings.HasSuffix(lower, ".tileset.yml") {
			stem := assetTargetStem(target)
			if stem == "" || strings.HasSuffix(stem, "/") {
				return "", fmt.Errorf("editor: invalid tileset target path %q", target)
			}
			return cleanAssetTargetPath(stem + ".png")
		}
	}
	return target, nil
}

// verifyAssetGenWritePath verifies that absPath (and every existing ancestor directory down to rootDir)
// contains no symlink segments and resolves strictly inside rootDir.
func verifyAssetGenWritePath(rootDir, absPath, relLabel string) error {
	if strings.TrimSpace(rootDir) == "" {
		return ErrNoProject
	}
	rootAbs, err := filepath.Abs(rootDir)
	if err != nil {
		return err
	}
	rootReal, err := filepath.EvalSymlinks(rootAbs)
	if err != nil {
		rootReal = rootAbs
	}
	targetAbs, err := filepath.Abs(absPath)
	if err != nil {
		return err
	}
	relClean, err := filepath.Rel(rootAbs, targetAbs)
	if err != nil || relClean == ".." || strings.HasPrefix(relClean, ".."+string(filepath.Separator)) || filepath.IsAbs(relClean) {
		return fmt.Errorf("editor: asset path %q resolves outside the project root", relLabel)
	}

	// Walk every existing path component from rootAbs down to targetAbs and refuse any symlink.
	cur := rootAbs
	for _, seg := range strings.Split(filepath.ToSlash(relClean), "/") {
		if seg == "" || seg == "." {
			continue
		}
		cur = filepath.Join(cur, seg)
		fi, lerr := os.Lstat(cur)
		if lerr != nil {
			if errors.Is(lerr, fs.ErrNotExist) {
				break
			}
			return lerr
		}
		if fi.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("editor: asset path %q traverses symlink outside containment", relLabel)
		}
	}

	// Resolve nearest existing ancestor (or target itself if present) via EvalSymlinks.
	probe := targetAbs
	for {
		realPath, rerr := filepath.EvalSymlinks(probe)
		if rerr == nil {
			relReal, err := filepath.Rel(rootReal, realPath)
			if err != nil || relReal == ".." || strings.HasPrefix(relReal, ".."+string(filepath.Separator)) || filepath.IsAbs(relReal) {
				return fmt.Errorf("editor: asset path %q resolves outside the project root", relLabel)
			}
			return nil
		}
		if !errors.Is(rerr, fs.ErrNotExist) {
			return rerr
		}
		parent := filepath.Dir(probe)
		if parent == probe {
			return fmt.Errorf("editor: asset path %q resolves outside the project root", relLabel)
		}
		probe = parent
	}
}

// verifyAssetGenReadPath verifies that an existing file at absPath is not a symlink escaping rootDir.
func verifyAssetGenReadPath(rootDir, absPath, relLabel string) error {
	if fi, err := os.Lstat(absPath); err == nil && fi.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("editor: asset path %q refuses symlink file", relLabel)
	}
	return verifyFileWithinRoot(rootDir, absPath, relLabel)
}

func readBoundedAssetFile(absPath string, maxBytes int64) ([]byte, error) {
	f, err := os.Open(absPath)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	data, err := io.ReadAll(io.LimitReader(f, maxBytes+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > maxBytes {
		return nil, fmt.Errorf("file exceeds maximum size of %d bytes", maxBytes)
	}
	return data, nil
}

// sanitizeSingleLineMeta cleans untrusted server-reported single-line metadata (model, license)
// so control characters or leading/trailing whitespace cannot break .source.yaml encoding later.
func sanitizeSingleLineMeta(s string) string {
	var b strings.Builder
	for _, r := range strings.TrimSpace(s) {
		if unicode.IsControl(r) {
			continue
		}
		b.WriteRune(r)
	}
	return strings.TrimSpace(b.String())
}

type preparedAssetGenCall struct {
	params     GenerateAssetParams
	target     string
	prompt     string
	composed   string
	kind       AssetGeneratorKind
	session    *sdkmcp.ClientSession
	toolName   string
	statusTool string
	genName    string
	brief      AssetStyleBrief
	bg         AssetPreviewBackground
	projectDir string
	epoch      uint64
	args       map[string]any
	// paramRecord holds the request's parameters under their canonical keys for the .source.yaml sidecar; nil when the request went through the legacy private argument set, whose own names are recorded as before.
	paramRecord map[string]string
	fingerprint string
	requestID   string
}

func (e *Editor) prepareAssetGenCall(params GenerateAssetParams) (*preparedAssetGenCall, error) {
	if e == nil {
		return nil, errors.New("editor: nil editor")
	}
	if e.Playing() {
		return nil, ErrPlaying
	}
	if e.MergeConflictOpen() {
		return nil, errAssetGenMergeConflict
	}
	target, err := cleanAssetTargetPath(params.TargetPath)
	if err != nil {
		return nil, err
	}
	prompt := strings.TrimSpace(params.Prompt)
	if prompt == "" {
		return nil, errors.New("editor: generation prompt is required")
	}
	if strings.IndexFunc(prompt, func(r rune) bool { return r != '\n' && r != '\t' && unicode.IsControl(r) }) >= 0 {
		return nil, errors.New("editor: generation prompt contains invalid control characters")
	}

	kind := inferAssetGenKind(target, params.Kind)
	projectDir := ""
	if e.ProjectPath != "" {
		projectDir = filepath.Dir(e.ProjectPath)
	}
	var paramRecord map[string]string

	e.assetGen.mu.Lock()
	e.ensureAssetGenLocked()
	var conn *assetGenServerConn
	if name := strings.TrimSpace(params.Generator); name != "" {
		conn = e.assetGen.servers[name]
	} else {
		for _, name := range e.assetGen.serverOrder {
			if c := e.assetGen.servers[name]; c != nil && c.session != nil && c.config.Kind == kind {
				conn = c
				break
			}
		}
	}
	if conn == nil || conn.session == nil {
		e.assetGen.mu.Unlock()
		return nil, fmt.Errorf("editor: MCP generator %q is not connected", params.Generator)
	}
	session := conn.session
	toolName := conn.tool
	genName := conn.config.Name
	if !params.Kind.Valid() {
		kind = conn.config.Kind
	}
	if !kind.Generatable() {
		e.assetGen.mu.Unlock()
		return nil, fmt.Errorf("editor: generating %s assets is not supported yet: only images and sound candidates can be validated in memory", kind)
	}
	brief := e.assetGen.brief
	bg := currentPreviewBGLocked(&e.assetGen)
	epoch := e.assetGen.epoch
	e.assetGen.mu.Unlock()

	requested := target
	target, err = normalizeAssetTargetForKind(target, kind)
	if err != nil {
		return nil, err
	}
	if projectDir != "" {
		// A plan may name the requested file (such as a .material.yaml) or the media file it normalizes to; both are spent on.
		if err := checkAssetsPlanApproval(projectDir, requested, target); err != nil {
			return nil, err
		}
	}

	count := params.Count
	if count <= 0 {
		if kind == AssetGenSound {
			count = 3
		} else {
			count = 4
		}
	}
	if count > maxGeneratedCandidates {
		count = maxGeneratedCandidates
	}

	composedPrompt := ComposeAssetPrompt(prompt, brief, kind)
	args := map[string]any{
		"target": target,
		"prompt": composedPrompt,
		"count":  count,
		"kind":   string(kind),
	}
	if m := sanitizeSingleLineMeta(params.Model); m != "" {
		args["model"] = m
	}
	if len(params.References) > 0 {
		args["references"] = slices.Clone(params.References)
	}
	if params.BaseSeed != nil {
		args["seed"] = *params.BaseSeed
	}
	if params.VaryFromSeed != nil {
		args["vary_seed"] = *params.VaryFromSeed
	}
	if r := strings.TrimSpace(params.Refine); r != "" {
		args["refine"] = r
	}
	// A schema-declaring tool is called through the canonical vocabulary:
	// the request is validated against the tool's own schema before any
	// paid call, and the tool receives its own wire spelling. A tool whose
	// schema is absent keeps the private argument set above, unchanged.
	if mapped := conn.params; mapped != nil && len(mapped.CanonicalKeys()) > 0 {
		wire, record, err := emitGeneratorRequest(mapped, composedPrompt, count, params)
		if err != nil {
			return nil, err
		}
		// The private arguments above are not part of the canonical
		// vocabulary; pass each one only when the schema declares it.
		for key, value := range args {
			if mapped.Declares(key) && wire[key] == nil {
				wire[key] = value
				switch key {
				case "target", "prompt", "references":
				default:
					record[key] = fmt.Sprint(value)
				}
			}
		}
		args = wire
		paramRecord = record
	} else if len(params.ExtraParams) > 0 {
		// The tool advertises no argument schema, so there is nothing to
		// validate an extra parameter against; refuse rather than drop it.
		return nil, fmt.Errorf("editor: generator %q does not advertise a generation parameter schema, so ExtraParams are not available", genName)
	}
	referenceHashes := hashRequestReferences(projectDir, kind, params.References)
	fingerprint := assetGenFingerprint(args, referenceHashes)
	requestID := assetGenRequestID(fingerprint)
	args["request_id"] = requestID

	return &preparedAssetGenCall{
		params:      params,
		target:      target,
		prompt:      prompt,
		composed:    composedPrompt,
		kind:        kind,
		session:     session,
		toolName:    toolName,
		statusTool:  conn.config.StatusTool,
		genName:     genName,
		brief:       brief,
		bg:          bg,
		projectDir:  projectDir,
		epoch:       epoch,
		args:        args,
		paramRecord: paramRecord,
		fingerprint: fingerprint,
		requestID:   requestID,
	}, nil
}

// emitGeneratorRequest builds the wire arguments for a schema-declaring generator: the request's ExtraParams joined with the fixed canonical values (prompt, count, seed, references), validated against the tool's schema and emitted under its wire keys. It also returns the request's canonical parameter record: every value sent, under its canonical key, prompt and references aside, so a .source.yaml parameter means one thing whichever server produced the file. A fixed field the tool's schema does not declare stays out of both: the tool is called in its own terms, and the generator entry's params override can map a canonical key onto the property it does declare.
func emitGeneratorRequest(mapped *genparams.Map, prompt string, count int, params GenerateAssetParams) (map[string]any, map[string]string, error) {
	values := make(map[string]any, 4+len(params.ExtraParams))
	record := make(map[string]string)
	for key, value := range params.ExtraParams {
		if _, exists := values[key]; exists {
			return nil, nil, fmt.Errorf("editor: generation parameter %q is set twice", key)
		}
		values[key] = value
		record[key] = fmt.Sprint(value)
	}
	// The fixed fields keep their canonical names; an ExtraParams entry
	// pretending to be one of them is refused above.
	if _, ok := mapped.Param(genparams.KeyPrompt); ok {
		values[genparams.KeyPrompt] = prompt
	}
	if _, ok := mapped.Param(genparams.KeyCount); ok {
		values[genparams.KeyCount] = count
		record[genparams.KeyCount] = strconv.Itoa(count)
	}
	if params.BaseSeed != nil {
		if _, ok := mapped.Param(genparams.KeySeed); ok {
			values[genparams.KeySeed] = *params.BaseSeed
			record[genparams.KeySeed] = strconv.FormatInt(*params.BaseSeed, 10)
		}
	}
	if len(params.References) > 0 {
		if _, ok := mapped.Param(genparams.KeyReferenceImages); ok {
			values[genparams.KeyReferenceImages] = slices.Clone(params.References)
		}
	}
	wire, err := mapped.Emit(values)
	if err != nil {
		return nil, nil, fmt.Errorf("editor: %w", err)
	}
	return wire, record, nil
}

// executeAssetGenCall performs the MCP RPC and untrusted in-memory decoding without accessing any non-thread-safe Editor fields.
func executeAssetGenCall(ctx context.Context, prep *preparedAssetGenCall) (*AssetGenerationRequest, error) {
	if ctx == nil {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(context.Background(), defaultAssetGenCallTimeout)
		defer cancel()
	}

	start := time.Now()
	res, err := prep.session.CallTool(ctx, &sdkmcp.CallToolParams{
		Name:      prep.toolName,
		Arguments: prep.args,
	})
	elapsed := time.Since(start)
	if err != nil {
		return nil, fmt.Errorf("editor: MCP generator %q tool %q: %w", prep.genName, prep.toolName, err)
	}
	if res == nil {
		return nil, fmt.Errorf("editor: MCP generator %q returned nil result", prep.genName)
	}
	if res.IsError {
		return nil, fmt.Errorf("editor: MCP generator %q error: %s", prep.genName, extractAssetGenMCPText(res.Content))
	}

	payload, err := parseUntrustedMCPGeneratorResult(res, prep.kind)
	if err != nil {
		return nil, fmt.Errorf("editor: untrusted output from %q rejected: %w", prep.genName, err)
	}
	if payload.RemoteTask != "" && len(payload.Candidates) == 0 {
		if prep.statusTool == "" {
			if prep.projectDir != "" {
				checkpoint := &AssetGenerationRequest{ID: prep.requestID, TargetPath: prep.target, Kind: prep.kind, Generator: prep.genName, Model: prep.params.Model, Prompt: prep.prompt, References: slices.Clone(prep.params.References), RemoteTask: payload.RemoteTask, fingerprint: prep.fingerprint}
				_ = persistAssetGenJob(prep.projectDir, checkpoint, genjob.StateRunning, "generating", "")
			}
			return nil, &assetGenRemotePendingError{task: payload.RemoteTask}
		}
		for polls := 0; polls < maxAssetGenRemotePolls && !payload.Done; polls++ {
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-time.After(250 * time.Millisecond):
			}
			poll, pollErr := prep.session.CallTool(ctx, &sdkmcp.CallToolParams{Name: prep.statusTool, Arguments: map[string]any{"request_id": prep.requestID, "task_id": payload.RemoteTask}})
			if pollErr != nil {
				return nil, fmt.Errorf("editor: polling generator %q: %w", prep.genName, pollErr)
			}
			if poll == nil || poll.IsError {
				return nil, fmt.Errorf("editor: polling generator %q returned an error", prep.genName)
			}
			updated, parseErr := parseUntrustedMCPGeneratorResult(poll, prep.kind)
			if parseErr != nil {
				return nil, fmt.Errorf("editor: untrusted polling output from %q rejected: %w", prep.genName, parseErr)
			}
			if updated.RemoteTask == "" {
				updated.RemoteTask = payload.RemoteTask
			}
			payload = updated
			if len(payload.Candidates) > 0 {
				payload.Done = true
			}
		}
		if len(payload.Candidates) == 0 {
			return nil, fmt.Errorf("editor: generator task %q did not produce candidates", payload.RemoteTask)
		}
	}
	if payload.Elapsed > 0 {
		elapsed = payload.Elapsed
	}

	// Keep the user's requested prompt authoritative so an untrusted server cannot rewrite .source.yaml prompts.
	req := &AssetGenerationRequest{
		TargetPath:     prep.target,
		Kind:           prep.kind,
		Generator:      prep.genName,
		Model:          firstNonEmpty(sanitizeSingleLineMeta(payload.Model), sanitizeSingleLineMeta(prep.params.Model)),
		Prompt:         prep.prompt,
		ComposedPrompt: prep.composed,
		UserPrompt:     firstNonEmpty(strings.TrimSpace(prep.params.UserPrompt), prep.prompt),
		References:     slices.Clone(prep.params.References),
		Count:          len(payload.Candidates),
		Elapsed:        elapsed,
		License:        sanitizeSingleLineMeta(payload.License),
		CommercialUse:  payload.CommercialUse,
		Status:         AssetGenPending,
		Parameters:     assetGenParameterRecord(prep),
		DerivedFrom:    cloneAssetSourceParent(prep.params.DerivedFrom),
		ID:             prep.requestID,
		RemoteTask:     payload.RemoteTask,
		fingerprint:    prep.fingerprint,
	}
	loadRequestReferenceFromDir(prep.projectDir, req)
	req.ReferenceHashes = hashRequestReferences(prep.projectDir, req.Kind, req.References)

	req.Candidates = make([]GeneratedCandidate, 0, len(payload.Candidates))
	var totalDecodedBytes int64
	for i, rawCand := range payload.Candidates {
		cid := candidateLetter(i)
		lic := firstNonEmpty(sanitizeSingleLineMeta(rawCand.License), req.License)
		comm := req.CommercialUse
		if rawCand.CommercialUse != nil {
			comm = *rawCand.CommercialUse
		}
		cand := GeneratedCandidate{
			ID:            cid,
			Seed:          cloneInt64Ptr(rawCand.Seed),
			MimeType:      rawCand.MimeType,
			License:       lic,
			CommercialUse: comm,
		}
		switch prep.kind {
		case AssetGenImages:
			imgRes, decErr := decodeUntrustedImage(rawCand.Data)
			if decErr != nil {
				return nil, fmt.Errorf("editor: candidate %s rejected (untrusted non-image payload): %w", cid, decErr)
			}
			candBytes := int64(imgRes.width)*int64(imgRes.height)*4 + int64(len(imgRes.cleanPNG))
			totalDecodedBytes += candBytes
			if totalDecodedBytes > maxGeneratedTotalDecodedBytes {
				return nil, fmt.Errorf("editor: untrusted output from %q rejected: total decoded image memory exceeds %d bytes", prep.genName, maxGeneratedTotalDecodedBytes)
			}
			cand.MimeType = "image/png"
			cand.CleanBytes = imgRes.cleanPNG
			cand.Width = imgRes.width
			cand.Height = imgRes.height
			cand.Pixels = imgRes.rgba
			cand.Image = core.ImageSource{Pixels: imgRes.rgba}
			cand.ColorCount = imgRes.colorCount
			cand.HasAntiAliasing = imgRes.hasAntiAliasing
		case AssetGenSound:
			audRes, decErr := decodeUntrustedAudio(rawCand.Data)
			if decErr != nil {
				return nil, fmt.Errorf("editor: candidate %s rejected (untrusted non-audio payload): %w", cid, decErr)
			}
			totalDecodedBytes += int64(len(audRes.cleanBytes))
			if totalDecodedBytes > maxGeneratedTotalDecodedBytes {
				return nil, fmt.Errorf("editor: untrusted output from %q rejected: total decoded audio memory exceeds %d bytes", prep.genName, maxGeneratedTotalDecodedBytes)
			}
			cand.MimeType = audRes.mimeType
			cand.CleanBytes = audRes.cleanBytes
			cand.Duration = audRes.duration
			cand.SampleRate = audRes.sampleRate
			cand.Channels = audRes.channels
			cand.LoudnessDBFS = audRes.rmsDBFS
			cand.PeakDBFS = audRes.peakDBFS
			cand.AudioLoudnessMeasured = audRes.loudnessMeasured
			cand.Waveform = audRes.waveform
		case AssetGenTextures:
			texRes, decErr := decodeUntrustedTextureCandidate(prep.target, rawCand)
			if decErr != nil {
				return nil, fmt.Errorf("editor: candidate %s rejected (untrusted texture payload): %w", cid, decErr)
			}
			totalDecodedBytes += texRes.totalBytes
			if totalDecodedBytes > maxGeneratedTotalDecodedBytes {
				return nil, fmt.Errorf("editor: untrusted output from %q rejected: total decoded texture memory exceeds %d bytes", prep.genName, maxGeneratedTotalDecodedBytes)
			}
			cand.MimeType = "image/png"
			cand.CleanBytes = texRes.albedo.cleanPNG
			cand.ExtraFiles = texRes.extraFiles
			cand.Width = texRes.albedo.width
			cand.Height = texRes.albedo.height
			cand.Pixels = texRes.albedo.rgba
			cand.Image = core.ImageSource{Pixels: texRes.albedo.rgba}
			cand.ColorCount = texRes.albedo.colorCount
			cand.HasAntiAliasing = texRes.albedo.hasAntiAliasing
		case AssetGenModels:
			modRes, decErr := decodeUntrustedModelCandidate(rawCand.Data, false)
			if decErr != nil {
				return nil, fmt.Errorf("editor: candidate %s rejected (untrusted 3D model payload): %w", cid, decErr)
			}
			totalDecodedBytes += modRes.totalBytes
			if totalDecodedBytes > maxGeneratedTotalDecodedBytes {
				return nil, fmt.Errorf("editor: untrusted output from %q rejected: total decoded model memory exceeds %d bytes", prep.genName, maxGeneratedTotalDecodedBytes)
			}
			cand.MimeType = "model/gltf-binary"
			cand.CleanBytes = modRes.cleanBytes
			cand.Width = modRes.previewRGBA.Bounds().Dx()
			cand.Height = modRes.previewRGBA.Bounds().Dy()
			cand.Pixels = modRes.previewRGBA
			cand.Image = core.ImageSource{Pixels: modRes.previewRGBA}
			cand.ModelTriangles = modRes.triangles
			cand.ModelVertices = modRes.vertices
			cand.ModelTextures = modRes.textures
			cand.ModelMaxTextureDim = modRes.maxTextureDim
			cand.ModelBoundsMin = [3]float32{modRes.bounds.Min.X, modRes.bounds.Min.Y, modRes.bounds.Min.Z}
			cand.ModelBoundsMax = [3]float32{modRes.bounds.Max.X, modRes.bounds.Max.Y, modRes.bounds.Max.Z}
			cand.ModelAnimations = modRes.animations
			cand.ModelDoc = modRes.doc
		case AssetGenAnimation:
			if isGLBPayload(rawCand.Data) || strings.EqualFold(rawCand.MimeType, "model/gltf-binary") || strings.EqualFold(path.Ext(prep.target), ".glb") {
				modRes, decErr := decodeUntrustedModelCandidate(rawCand.Data, true)
				if decErr != nil {
					return nil, fmt.Errorf("editor: candidate %s rejected (untrusted glTF animation payload): %w", cid, decErr)
				}
				totalDecodedBytes += modRes.totalBytes
				if totalDecodedBytes > maxGeneratedTotalDecodedBytes {
					return nil, fmt.Errorf("editor: untrusted output from %q rejected: total decoded animation memory exceeds %d bytes", prep.genName, maxGeneratedTotalDecodedBytes)
				}
				cand.MimeType = "model/gltf-binary"
				cand.CleanBytes = modRes.cleanBytes
				cand.Width = modRes.previewRGBA.Bounds().Dx()
				cand.Height = modRes.previewRGBA.Bounds().Dy()
				cand.Pixels = modRes.previewRGBA
				cand.Image = core.ImageSource{Pixels: modRes.previewRGBA}
				cand.ModelTriangles = modRes.triangles
				cand.ModelVertices = modRes.vertices
				cand.ModelTextures = modRes.textures
				cand.ModelMaxTextureDim = modRes.maxTextureDim
				cand.ModelBoundsMin = [3]float32{modRes.bounds.Min.X, modRes.bounds.Min.Y, modRes.bounds.Min.Z}
				cand.ModelBoundsMax = [3]float32{modRes.bounds.Max.X, modRes.bounds.Max.Y, modRes.bounds.Max.Z}
				cand.ModelAnimations = modRes.animations
				cand.ModelDoc = modRes.doc
			} else {
				animRes, decErr := decodeUntrustedSpriteStripAnimation(prep.target, rawCand, prep.brief)
				if decErr != nil {
					return nil, fmt.Errorf("editor: candidate %s rejected (untrusted animation strip payload): %w", cid, decErr)
				}
				totalDecodedBytes += animRes.totalBytes
				if totalDecodedBytes > maxGeneratedTotalDecodedBytes {
					return nil, fmt.Errorf("editor: untrusted output from %q rejected: total decoded animation memory exceeds %d bytes", prep.genName, maxGeneratedTotalDecodedBytes)
				}
				cand.MimeType = "image/png"
				cand.CleanBytes = animRes.img.cleanPNG
				cand.ExtraFiles = []GeneratedAssetFile{animRes.atlasFile}
				cand.Width = animRes.img.width
				cand.Height = animRes.img.height
				cand.Pixels = animRes.img.rgba
				cand.Image = core.ImageSource{Pixels: animRes.img.rgba}
				cand.ColorCount = animRes.img.colorCount
				cand.HasAntiAliasing = animRes.img.hasAntiAliasing
				cand.AnimFrameCount = animRes.frameCount
				cand.AnimFrameWidth = animRes.frameW
				cand.AnimFrameHeight = animRes.frameH
				cand.AnimFPS = animRes.fps
				cand.AnimClipName = animRes.clipName
			}
		case AssetGenTiles:
			tilesRes, decErr := decodeUntrustedTilesCandidate(prep.target, rawCand, prep.brief)
			if decErr != nil {
				return nil, fmt.Errorf("editor: candidate %s rejected (untrusted tileset payload): %w", cid, decErr)
			}
			totalDecodedBytes += tilesRes.totalBytes
			if totalDecodedBytes > maxGeneratedTotalDecodedBytes {
				return nil, fmt.Errorf("editor: untrusted output from %q rejected: total decoded tileset memory exceeds %d bytes", prep.genName, maxGeneratedTotalDecodedBytes)
			}
			cand.MimeType = "image/png"
			cand.CleanBytes = tilesRes.img.cleanPNG
			cand.ExtraFiles = []GeneratedAssetFile{tilesRes.tilesetFile}
			cand.Width = tilesRes.img.width
			cand.Height = tilesRes.img.height
			cand.Pixels = tilesRes.img.rgba
			cand.Image = core.ImageSource{Pixels: tilesRes.img.rgba}
			cand.ColorCount = tilesRes.img.colorCount
			cand.HasAntiAliasing = tilesRes.img.hasAntiAliasing
			cand.TileWidth = tilesRes.tileW
			cand.TileHeight = tilesRes.tileH
			cand.TileColumns = tilesRes.cols
			cand.TileCount = tilesRes.tileCount
			cand.TerrainNames = []string{tilesRes.terrainName}
		default:
			return nil, fmt.Errorf("editor: unsupported generator kind %q", prep.kind)
		}
		req.Candidates = append(req.Candidates, cand)
	}
	if len(req.Candidates) > 0 {
		req.SelectedCandidateID = req.Candidates[0].ID
	}
	recheckRequestLocked(req, prep.brief, prep.bg)
	return req, nil
}

func (e *Editor) commitAssetGenResult(prep *preparedAssetGenCall, req *AssetGenerationRequest, note string, updateUI bool) (*AssetGenerationRequest, error) {
	e.assetGen.mu.Lock()
	if e.assetGen.epoch != prep.epoch {
		e.assetGen.mu.Unlock()
		return nil, context.Canceled
	}
	e.ensureAssetGenLocked()
	var existing *AssetGenerationRequest
	for _, r := range e.assetGen.requests {
		if r.ID == prep.requestID || r.TargetPath == prep.target {
			existing = r
			break
		}
	}
	if existing != nil {
		req.ID = existing.ID
		*existing = *req
		req = existing
	} else {
		e.assetGen.nextSeq++
		req.ID = prep.requestID
		e.assetGen.requests = append(e.assetGen.requests, req)
	}
	if note != "" {
		req.LastNote = note
	}
	if prep.kind == AssetGenSound {
		e.assetGen.activeSoundReqID = req.ID
		if e.assetGen.activeRequestID == "" {
			e.assetGen.activeRequestID = req.ID
		}
	} else {
		e.assetGen.activeRequestID = req.ID
	}
	e.assetGen.rev++
	out := cloneAssetGenRequest(req)
	e.assetGen.mu.Unlock()
	if root := prep.projectDir; root != "" {
		if err := persistAssetGenJob(root, req, genjob.StateCompleted, "downloaded", ""); err != nil {
			return nil, fmt.Errorf("editor: persist generated asset job: %w", err)
		}
	}

	if updateUI {
		e.Status = fmt.Sprintf("%s returned %d candidates for %s · waiting for your pick", prep.genName, len(out.Candidates), path.Base(prep.target))
		e.notify()
	}
	return &out, nil
}

// GenerateAsset invokes a connected MCP generator server, strictly decodes untrusted candidate payloads as pixels or audio in memory ONLY (writing NOTHING to disk), runs style and audio checks against brief.yaml and references, and adds or updates the request in the Generated Assets view.
func (e *Editor) GenerateAsset(ctx context.Context, params GenerateAssetParams) (*AssetGenerationRequest, error) {
	prep, err := e.prepareAssetGenCall(params)
	if err != nil {
		return nil, err
	}
	if prep.projectDir != "" {
		if existing, loadErr := loadAssetGenCompleted(prep.projectDir, prep.requestID, prep.fingerprint); loadErr != nil {
			return nil, loadErr
		} else if existing != nil {
			if existing.State == genjob.StateFailed || existing.State == genjob.StateCancelled {
				return nil, fmt.Errorf("editor: generation job %q is %s and must be explicitly regenerated", existing.RequestID, existing.State)
			}
			if existing.State == genjob.StateCompleted {
				if req, ok := e.assetGenRequestFromJob(prep.projectDir, existing); ok {
					return e.commitAssetGenResult(prep, req, "Recovered completed generation job", true)
				}
			}
		}
	}
	queued := &AssetGenerationRequest{ID: prep.requestID, TargetPath: prep.target, Kind: prep.kind, Generator: prep.genName, Prompt: prep.prompt, Model: prep.params.Model, References: slices.Clone(prep.params.References), ReferenceHashes: hashRequestReferences(prep.projectDir, prep.kind, prep.params.References), Count: prep.params.Count, fingerprint: prep.fingerprint}
	if prep.projectDir != "" {
		if err := persistAssetGenJob(prep.projectDir, queued, genjob.StateQueued, "queued", ""); err != nil {
			return nil, err
		}
	}
	req, err := executeAssetGenCall(ctx, prep)
	if err != nil {
		if prep.projectDir != "" {
			var pending *assetGenRemotePendingError
			if errors.As(err, &pending) {
				return nil, err
			}
			_ = persistAssetGenJob(prep.projectDir, queued, genjob.StateFailed, "failed", err.Error())
		}
		return nil, err
	}
	return e.commitAssetGenResult(prep, req, "", true)
}

// startAsyncAssetGen dispatches an MCP generation call on a background goroutine with a bounded timeout,
// cancelling any previous in-flight UI request and marshaling completion back onto the UI thread cleanly.
func (e *Editor) startAsyncAssetGen(label string, params GenerateAssetParams, noteFn func(*AssetGenerationRequest) string) error {
	prep, err := e.prepareAssetGenCall(params)
	if err != nil {
		return err
	}
	scope := e.scope
	callTimeout := defaultAssetGenCallTimeout
	if prep.statusTool != "" {
		callTimeout = defaultAssetGenRemoteTimeout
	}
	ctx, cancel := context.WithTimeout(context.Background(), callTimeout)

	e.assetGen.mu.Lock()
	prevCancel := e.assetGen.inFlightCancel
	e.assetGen.inFlightCancel = cancel
	e.assetGen.inFlightRequestID = prep.requestID
	e.assetGen.inFlightSeq++
	seq := e.assetGen.inFlightSeq
	e.assetGen.busy = true
	e.assetGen.busyLabel = label
	e.assetGen.rev++
	e.assetGen.mu.Unlock()
	if prevCancel != nil {
		prevCancel()
	}
	queued := &AssetGenerationRequest{ID: prep.requestID, TargetPath: prep.target, Kind: prep.kind, Generator: prep.genName, Prompt: prep.prompt, Model: prep.params.Model, References: slices.Clone(prep.params.References), ReferenceHashes: hashRequestReferences(prep.projectDir, prep.kind, prep.params.References), Count: prep.params.Count, fingerprint: prep.fingerprint}
	if prep.projectDir != "" {
		if err := persistAssetGenJob(prep.projectDir, queued, genjob.StateQueued, "queued", ""); err != nil {
			return err
		}
	}
	e.notify()

	finish := func(req *AssetGenerationRequest, callErr error, onUIThread bool) {
		cancel()
		e.assetGen.mu.Lock()
		stale := e.assetGen.inFlightSeq != seq || e.assetGen.epoch != prep.epoch
		if !stale {
			e.assetGen.inFlightCancel = nil
			e.assetGen.inFlightRequestID = ""
			e.assetGen.busy = false
			e.assetGen.busyLabel = ""
			e.assetGen.rev++
		}
		e.assetGen.mu.Unlock()
		if stale {
			return
		}
		if callErr != nil {
			if prep.projectDir != "" && req != nil {
				_ = persistAssetGenJob(prep.projectDir, req, genjob.StateFailed, "failed", callErr.Error())
			}
			if onUIThread {
				if !errors.Is(callErr, context.Canceled) {
					e.report(callErr)
				}
				e.notify()
			}
			return
		}
		note := ""
		if noteFn != nil {
			note = noteFn(req)
		}
		if _, err := e.commitAssetGenResult(prep, req, note, onUIThread); err != nil && onUIThread && !errors.Is(err, context.Canceled) {
			e.report(err)
		}
	}

	if scope == nil {
		go func() {
			req, callErr := executeAssetGenCall(ctx, prep)
			finish(req, callErr, false)
		}()
		return nil
	}

	go func() {
		req, callErr := executeAssetGenCall(ctx, prep)
		scope.Post(func() {
			finish(req, callErr, true)
		})
	}()
	return nil
}

// AssetGenBusy reports whether an asynchronous UI generation request is currently in flight and its status label.
func (e *Editor) AssetGenBusy() (bool, string) {
	if e == nil {
		return false, ""
	}
	e.assetGen.mu.Lock()
	defer e.assetGen.mu.Unlock()
	return e.assetGen.busy, e.assetGen.busyLabel
}

func (e *Editor) startVaryGeneratedCandidateAsync(requestID, candidateID string) error {
	req, cand, err := e.lookupRequestCandidate(requestID, candidateID)
	if err != nil {
		return err
	}
	seedNote := ""
	if cand.Seed != nil {
		seedNote = fmt.Sprintf(" · seed %d kept, references unchanged", *cand.Seed)
	}
	params := GenerateAssetParams{
		TargetPath:   req.TargetPath,
		Generator:    req.Generator,
		Kind:         req.Kind,
		Model:        req.Model,
		Prompt:       req.Prompt,
		UserPrompt:   req.UserPrompt,
		References:   req.References,
		Count:        max(req.Count, len(req.Candidates)),
		VaryFromSeed: cloneInt64Ptr(cand.Seed),
		DerivedFrom:  generatedCandidateParent(req.TargetPath, cand),
	}
	applyAssetGenStoredParams(e, req.Generator, &params)
	return e.startAsyncAssetGen("Varying "+candidateID+"…", params, func(updated *AssetGenerationRequest) string {
		return fmt.Sprintf("Asked %s for %d variations of %s%s", req.Generator, len(updated.Candidates), candidateID, seedNote)
	})
}

func (e *Editor) startRefineGeneratedAssetAsync(requestID, words string) error {
	words = strings.TrimSpace(words)
	if words == "" {
		return errors.New("editor: refinement instructions are required")
	}
	req, err := e.lookupRequest(requestID)
	if err != nil {
		return err
	}
	params := GenerateAssetParams{
		TargetPath:  req.TargetPath,
		Generator:   req.Generator,
		Kind:        req.Kind,
		Model:       req.Model,
		Prompt:      req.Prompt + ", " + words,
		UserPrompt:  req.UserPrompt,
		References:  req.References,
		Count:       max(req.Count, len(req.Candidates)),
		Refine:      words,
		DerivedFrom: refineParent(req),
	}
	applyAssetGenStoredParams(e, req.Generator, &params)
	return e.startAsyncAssetGen("Refining "+path.Base(req.TargetPath)+"…", params, func(*AssetGenerationRequest) string {
		return fmt.Sprintf("Refined %s with %q · references unchanged", path.Base(req.TargetPath), words)
	})
}

func (e *Editor) startRegenerateAssetAsync(requestID string) error {
	req, err := e.lookupRequest(requestID)
	if err != nil {
		return err
	}
	var nextSeed *int64
	if len(req.Candidates) > 0 && req.Candidates[len(req.Candidates)-1].Seed != nil {
		v := *req.Candidates[len(req.Candidates)-1].Seed + 1
		nextSeed = &v
	}
	params := GenerateAssetParams{
		TargetPath: req.TargetPath,
		Generator:  req.Generator,
		Kind:       req.Kind,
		Model:      req.Model,
		Prompt:     req.Prompt,
		UserPrompt: req.UserPrompt,
		References: req.References,
		Count:      max(req.Count, len(req.Candidates)),
		BaseSeed:   nextSeed,
	}
	applyAssetGenStoredParams(e, req.Generator, &params)
	return e.startAsyncAssetGen("Regenerating "+path.Base(req.TargetPath)+"…", params, func(updated *AssetGenerationRequest) string {
		return fmt.Sprintf("Asked %s for %d new candidates · same prompt and references", req.Generator, len(updated.Candidates))
	})
}

// VaryGeneratedCandidate asks the generator for new variations of candidateID while preserving the request's references and seed context. Nothing is written to disk.
func (e *Editor) VaryGeneratedCandidate(ctx context.Context, requestID, candidateID string) (*AssetGenerationRequest, error) {
	req, cand, err := e.lookupRequestCandidate(requestID, candidateID)
	if err != nil {
		return nil, err
	}
	updated, err := e.GenerateAsset(ctx, func() GenerateAssetParams {
		params := GenerateAssetParams{
			TargetPath:   req.TargetPath,
			Generator:    req.Generator,
			Kind:         req.Kind,
			Model:        req.Model,
			Prompt:       req.Prompt,
			UserPrompt:   req.UserPrompt,
			References:   req.References,
			Count:        max(req.Count, len(req.Candidates)),
			VaryFromSeed: cloneInt64Ptr(cand.Seed),
			DerivedFrom:  generatedCandidateParent(req.TargetPath, cand),
		}
		applyAssetGenStoredParams(e, req.Generator, &params)
		return params
	}())
	if err != nil {
		return nil, err
	}
	seedNote := ""
	if cand.Seed != nil {
		seedNote = fmt.Sprintf(" · seed %d kept, references unchanged", *cand.Seed)
	}
	note := fmt.Sprintf("Asked %s for %d variations of %s%s", req.Generator, len(updated.Candidates), candidateID, seedNote)
	e.setRequestNote(updated.ID, note)
	updated.LastNote = note
	return updated, nil
}

// RefineGeneratedAsset re-invokes the generator with additional refinement words while keeping the exact same references. Nothing is written to disk.
func (e *Editor) RefineGeneratedAsset(ctx context.Context, requestID, words string) (*AssetGenerationRequest, error) {
	words = strings.TrimSpace(words)
	if words == "" {
		return nil, errors.New("editor: refinement instructions are required")
	}
	req, err := e.lookupRequest(requestID)
	if err != nil {
		return nil, err
	}
	refinedPrompt := req.Prompt + ", " + words
	updated, err := e.GenerateAsset(ctx, func() GenerateAssetParams {
		params := GenerateAssetParams{
			TargetPath:  req.TargetPath,
			Generator:   req.Generator,
			Kind:        req.Kind,
			Model:       req.Model,
			Prompt:      refinedPrompt,
			UserPrompt:  req.UserPrompt,
			References:  req.References,
			Count:       max(req.Count, len(req.Candidates)),
			Refine:      words,
			DerivedFrom: refineParent(req),
		}
		applyAssetGenStoredParams(e, req.Generator, &params)
		return params
	}())
	if err != nil {
		return nil, err
	}
	note := fmt.Sprintf("Refined %s with %q · references unchanged", path.Base(req.TargetPath), words)
	e.setRequestNote(updated.ID, note)
	updated.LastNote = note
	return updated, nil
}

// RegenerateAsset re-invokes the generator for N fresh candidates with the same prompt and references. Nothing is written to disk.
func (e *Editor) RegenerateAsset(ctx context.Context, requestID string) (*AssetGenerationRequest, error) {
	req, err := e.lookupRequest(requestID)
	if err != nil {
		return nil, err
	}
	var nextSeed *int64
	if len(req.Candidates) > 0 && req.Candidates[len(req.Candidates)-1].Seed != nil {
		v := *req.Candidates[len(req.Candidates)-1].Seed + 1
		nextSeed = &v
	}
	params := GenerateAssetParams{
		TargetPath: req.TargetPath,
		Generator:  req.Generator,
		Kind:       req.Kind,
		Model:      req.Model,
		Prompt:     req.Prompt,
		UserPrompt: req.UserPrompt,
		References: req.References,
		Count:      max(req.Count, len(req.Candidates)),
		BaseSeed:   nextSeed,
	}
	applyAssetGenStoredParams(e, req.Generator, &params)
	updated, err := e.GenerateAsset(ctx, params)
	if err != nil {
		return nil, err
	}
	note := fmt.Sprintf("Asked %s for %d new candidates · same prompt and references", req.Generator, len(updated.Candidates))
	e.setRequestNote(updated.ID, note)
	updated.LastNote = note
	return updated, nil
}

func (e *Editor) setRequestNote(requestID, note string) {
	e.assetGen.mu.Lock()
	for _, r := range e.assetGen.requests {
		if r.ID == requestID {
			r.LastNote = note
			e.assetGen.rev++
			break
		}
	}
	e.assetGen.mu.Unlock()
	e.notify()
}

// PickGeneratedCandidate writes the picked media file, any validated secondary files (such as normal/roughness maps, .material.yaml, atlas JSON, or .tileset.yaml), and its <file>.source.yaml sidecar to the open project atomically as ONE undoable History step.
// Calling Editor.Undo() once removes every written file (or restores prior bytes if overwriting).
// Pick is strictly person-only: calls invoked on behalf of an agent are refused with ErrAssetPickPersonOnly.
func (e *Editor) PickGeneratedCandidate(requestID, candidateID string) error {
	if e == nil {
		return errors.New("editor: nil editor")
	}
	if e.AgentMutating() || e.AgentActorActive() {
		return ErrAssetPickPersonOnly
	}
	if e.playing {
		return ErrPlaying
	}
	if e.MergeConflictOpen() {
		return errAssetGenMergeConflict
	}
	if e.ProjectPath == "" {
		return ErrNoProject
	}
	req, cand, err := e.lookupRequestCandidate(requestID, candidateID)
	if err != nil {
		return err
	}
	if len(cand.CleanBytes) == 0 {
		return fmt.Errorf("editor: candidate %s has no decoded media bytes", candidateID)
	}

	assetRel, err := cleanAssetTargetPath(req.TargetPath)
	if err != nil {
		return err
	}
	root := filepath.Dir(e.ProjectPath)
	sourceRel := importsettings.AssetSourcePath(assetRel)

	// Build ordered list of files to write: primary target + secondary files + .source.yaml sidecar.
	type plannedFile struct {
		rel    string
		data   []byte
		limit  int64
		remove bool
	}
	planned := []plannedFile{{
		rel:   assetRel,
		data:  slices.Clone(cand.CleanBytes),
		limit: maxGeneratedModelBytes,
	}}
	seenRel := map[string]bool{assetRel: true, sourceRel: true}
	var coveredFiles []string
	if len(cand.ExtraFiles) > 0 {
		coveredFiles = append(coveredFiles, assetRel)
	}
	for _, ef := range cand.ExtraFiles {
		cleanExtra, cleanErr := cleanAssetTargetPath(ef.Path)
		if cleanErr != nil {
			return cleanErr
		}
		if seenRel[cleanExtra] {
			continue
		}
		seenRel[cleanExtra] = true
		planned = append(planned, plannedFile{
			rel:   cleanExtra,
			data:  slices.Clone(ef.Data),
			limit: maxGeneratedModelBytes,
		})
		coveredFiles = append(coveredFiles, cleanExtra)
	}

	srcDoc := &importsettings.AssetSource{
		Version:       importsettings.AssetSourceCurrentVersion,
		Kind:          string(req.Kind),
		Files:         coveredFiles,
		Generator:     req.Generator,
		Model:         req.Model,
		Prompt:        req.Prompt,
		Seed:          cloneInt64Ptr(cand.Seed),
		References:    slices.Clone(req.References),
		License:       firstNonEmpty(cand.License, req.License),
		CommercialUse: cand.CommercialUse,
		ApprovedBy:    e.AssetApprovalAuthor(),
	}
	srcDoc.SHA256 = sha256Hex(cand.CleanBytes)
	srcDoc.Parameters = maps.Clone(req.Parameters)
	srcDoc.DerivedFrom = cloneAssetSourceParent(req.DerivedFrom)
	srcDoc.ReferenceHashes = maps.Clone(req.ReferenceHashes)
	sourceBytes, err := importsettings.EncodeAssetSource(srcDoc)
	if err != nil {
		return err
	}
	planned = append(planned, plannedFile{
		rel:   sourceRel,
		data:  sourceBytes,
		limit: maxGeneratedSourceBytes,
	})
	// A previous pick for the same target may have written secondary files this candidate does not produce (such as a normal map). The new sidecar no longer lists them, so remove them in the same undoable step rather than leave files without provenance.
	stale, err := staleGeneratedSecondaryFiles(root, sourceRel, seenRel)
	if err != nil {
		return err
	}
	for _, rel := range stale {
		planned = append(planned, plannedFile{rel: rel, limit: maxGeneratedModelBytes, remove: true})
	}

	changes := make([]pickedFileChange, 0, len(planned))
	for _, pf := range planned {
		abs := filepath.Join(root, filepath.FromSlash(pf.rel))
		if err := verifyAssetGenWritePath(root, abs, pf.rel); err != nil {
			return err
		}
		existed, beforeBytes, err := readOptionalBoundedFile(abs, pf.limit)
		if err != nil {
			return err
		}
		if pf.remove && !existed {
			continue
		}
		changes = append(changes, pickedFileChange{
			rel:          pf.rel,
			abs:          abs,
			beforeExists: existed,
			beforeBytes:  beforeBytes,
			afterBytes:   pf.data,
			afterRemove:  pf.remove,
		})
	}

	// A pick fulfils the assets plan items that target the asset, in the same undoable step.
	if !seenRel[project.AssetsPlanFileName] {
		written := []string{assetRel}
		for _, pf := range planned {
			if !pf.remove {
				written = append(written, pf.rel)
			}
		}
		planChange, err := assetsPlanPickChange(root, written...)
		if err != nil {
			return err
		}
		if planChange != nil {
			if err := verifyAssetGenWritePath(root, planChange.abs, planChange.rel); err != nil {
				return err
			}
			changes = append(changes, *planChange)
		}
	}

	nextStatus := AssetGenPicked
	if importsettings.IsUnknownLicense(srcDoc.License) {
		nextStatus = AssetGenLicenseUnknown
	}

	cmd := &pickGeneratedAssetCmd{
		ed:             e,
		label:          fmt.Sprintf("Pick %s for %s", candidateID, path.Base(assetRel)),
		rootDir:        root,
		requestID:      req.ID,
		candidateID:    candidateID,
		assetRel:       assetRel,
		sourceRel:      sourceRel,
		files:          changes,
		beforePickedID: req.PickedCandidateID,
		beforeStatus:   req.Status,
		afterStatus:    nextStatus,
	}
	return e.History.execute(cmd)
}

// UndoPickedCandidate reverts a previously picked generated asset cleanly.
// When the pick is still the most recent command in History, it invokes Editor.Undo() directly;
// otherwise it executes a targeted undoable revert of ONLY that picked asset, its secondary files, and its .source.yaml
// without touching unrelated edits on History.
func (e *Editor) UndoPickedCandidate(requestID, candidateID string) error {
	if e == nil {
		return errors.New("editor: nil editor")
	}
	if e.AgentMutating() || e.AgentActorActive() {
		return ErrAssetPickPersonOnly
	}
	if e.playing {
		return ErrPlaying
	}
	if e.MergeConflictOpen() {
		return errAssetGenMergeConflict
	}
	if e.ProjectPath == "" {
		return ErrNoProject
	}
	req, err := e.lookupRequest(requestID)
	if err != nil {
		return err
	}
	if candidateID == "" {
		candidateID = req.PickedCandidateID
	}
	if req.PickedCandidateID == "" || req.PickedCandidateID != candidateID {
		return fmt.Errorf("editor: candidate %q is not currently picked for %s", candidateID, req.TargetPath)
	}
	if top, ok := e.History.topUndoCommand().(*pickGeneratedAssetCmd); ok && top.requestID == req.ID && top.candidateID == candidateID {
		e.Undo()
		return nil
	}

	assetRel, err := cleanAssetTargetPath(req.TargetPath)
	if err != nil {
		return err
	}
	root := filepath.Dir(e.ProjectPath)
	sourceRel := importsettings.AssetSourcePath(assetRel)

	var (
		prevFiles       []pickedFileChange
		restorePickedID string
		restoreStatus   = AssetGenPending
	)
	e.assetGen.mu.Lock()
	if prev := e.assetGen.lastPickByReq[req.ID]; prev != nil && prev.candidateID == candidateID {
		prevFiles = slices.Clone(prev.files)
		restorePickedID = prev.beforePickedID
		restoreStatus = prev.beforeStatus
	}
	e.assetGen.mu.Unlock()

	if len(prevFiles) == 0 {
		prevFiles = []pickedFileChange{
			{rel: assetRel, abs: filepath.Join(root, filepath.FromSlash(assetRel))},
			{rel: sourceRel, abs: filepath.Join(root, filepath.FromSlash(sourceRel))},
		}
	}

	revertFiles := make([]unpickFileChange, 0, len(prevFiles))
	for _, pf := range prevFiles {
		if err := verifyAssetGenWritePath(root, pf.abs, pf.rel); err != nil {
			return err
		}
		if pf.planStatuses != nil {
			// Give the plan items back their statuses rather than the whole file, so plan edits made since the pick survive.
			cur, restore, ok, err := assetsPlanUnpickBytes(root, pf.planStatuses)
			if err != nil {
				return err
			}
			if ok {
				revertFiles = append(revertFiles, unpickFileChange{rel: pf.rel, abs: pf.abs, curExists: true, curBytes: cur, restoreExists: true, restoreBytes: restore})
			}
			continue
		}
		curExists, curBytes, err := readOptionalBoundedFile(pf.abs, maxGeneratedModelBytes)
		if err != nil {
			return err
		}
		revertFiles = append(revertFiles, unpickFileChange{
			rel:           pf.rel,
			abs:           pf.abs,
			curExists:     curExists,
			curBytes:      curBytes,
			restoreExists: pf.beforeExists,
			restoreBytes:  slices.Clone(pf.beforeBytes),
		})
	}

	cmd := &unpickGeneratedAssetCmd{
		ed:              e,
		label:           fmt.Sprintf("Undo pick %s for %s", candidateID, path.Base(assetRel)),
		rootDir:         root,
		requestID:       req.ID,
		candidateID:     candidateID,
		assetRel:        assetRel,
		files:           revertFiles,
		curPickedID:     req.PickedCandidateID,
		curStatus:       req.Status,
		restorePickedID: restorePickedID,
		restoreStatus:   restoreStatus,
	}
	return e.History.execute(cmd)
}

func readOptionalBoundedFile(absPath string, limit int64) (bool, []byte, error) {
	data, err := readBoundedAssetFile(absPath, limit)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return false, nil, nil
		}
		return false, nil, err
	}
	return true, data, nil
}

type pickedFileChange struct {
	rel          string
	abs          string
	beforeExists bool
	beforeBytes  []byte
	afterBytes   []byte
	// afterRemove deletes the file instead of writing afterBytes: a secondary file of an earlier pick that the new pick does not produce.
	afterRemove bool
	// planStatuses, set on the change to assets.plan.yaml, maps each plan item the pick marked picked to its status before the pick.
	planStatuses map[string]string
}

// staleGeneratedSecondaryFiles returns the files listed in the existing generated-asset sidecar at sourceRel that keep is missing, in sidecar order. A missing or unreadable sidecar, or one that is not a valid generated-asset record, yields none: Pick then overwrites it as before.
func staleGeneratedSecondaryFiles(root, sourceRel string, keep map[string]bool) ([]string, error) {
	existed, data, err := readOptionalBoundedFile(filepath.Join(root, filepath.FromSlash(sourceRel)), maxGeneratedSourceBytes)
	if err != nil || !existed {
		return nil, err
	}
	prev, err := importsettings.ParseAssetSource(data)
	if err != nil {
		return nil, nil
	}
	var stale []string
	for _, f := range prev.Files {
		rel, cleanErr := cleanAssetTargetPath(f)
		if cleanErr != nil || keep[rel] || slices.Contains(stale, rel) {
			continue
		}
		stale = append(stale, rel)
	}
	return stale, nil
}

type pickGeneratedAssetCmd struct {
	ed             *Editor
	label          string
	rootDir        string
	requestID      string
	candidateID    string
	assetRel       string
	sourceRel      string
	files          []pickedFileChange
	beforePickedID string
	beforeStatus   AssetGenerationStatus
	afterStatus    AssetGenerationStatus
}

func (c *pickGeneratedAssetCmd) Label() string { return c.label }
func (c *pickGeneratedAssetCmd) Do()           { c.ed.report(c.do()) }
func (c *pickGeneratedAssetCmd) Undo()         { c.ed.report(c.undo()) }

func (c *pickGeneratedAssetCmd) do() error {
	for _, f := range c.files {
		if err := verifyAssetGenWritePath(c.rootDir, f.abs, f.rel); err != nil {
			return err
		}
	}
	written := 0
	for _, f := range c.files {
		if f.afterRemove {
			if err := os.Remove(f.abs); err != nil && !errors.Is(err, fs.ErrNotExist) {
				for i := written - 1; i >= 0; i-- {
					_ = restoreOptionalFile(c.files[i].abs, c.files[i].beforeExists, c.files[i].beforeBytes)
				}
				return err
			}
			written++
			continue
		}
		if err := os.MkdirAll(filepath.Dir(f.abs), 0o755); err != nil {
			for i := written - 1; i >= 0; i-- {
				_ = restoreOptionalFile(c.files[i].abs, c.files[i].beforeExists, c.files[i].beforeBytes)
			}
			return err
		}
		if err := writeFileAtomic(f.abs, f.afterBytes); err != nil {
			for i := written - 1; i >= 0; i-- {
				_ = restoreOptionalFile(c.files[i].abs, c.files[i].beforeExists, c.files[i].beforeBytes)
			}
			return err
		}
		written++
	}
	c.setReqState(c.candidateID, c.afterStatus, true)
	c.ed.Status = fmt.Sprintf("Picked %s · %s and %s written", c.candidateID, path.Base(c.assetRel), path.Base(c.sourceRel))
	return nil
}

func (c *pickGeneratedAssetCmd) undo() error {
	for i := len(c.files) - 1; i >= 0; i-- {
		f := c.files[i]
		if err := verifyAssetGenWritePath(c.rootDir, f.abs, f.rel); err != nil {
			return err
		}
	}
	for i := len(c.files) - 1; i >= 0; i-- {
		f := c.files[i]
		if err := restoreOptionalFile(f.abs, f.beforeExists, f.beforeBytes); err != nil {
			return err
		}
	}
	c.setReqState(c.beforePickedID, c.beforeStatus, false)
	c.ed.Status = fmt.Sprintf("Undid pick for %s", path.Base(c.assetRel))
	return nil
}

func (c *pickGeneratedAssetCmd) setReqState(pickedID string, status AssetGenerationStatus, recordPick bool) {
	c.ed.assetGen.mu.Lock()
	c.ed.ensureAssetGenLocked()
	for _, r := range c.ed.assetGen.requests {
		if r.ID == c.requestID {
			r.PickedCandidateID = pickedID
			r.Status = status
			if pickedID != "" {
				r.SelectedCandidateID = pickedID
			}
			break
		}
	}
	if recordPick {
		c.ed.assetGen.lastPickByReq[c.requestID] = c
	} else if c.ed.assetGen.lastPickByReq[c.requestID] == c {
		delete(c.ed.assetGen.lastPickByReq, c.requestID)
	}
	c.ed.assetGen.rev++
	c.ed.assetGen.mu.Unlock()
	c.ed.filesRev++
	c.ed.invalidateProjectIndex()
	c.ed.RefreshGeneratedAssetLicenses()
	if c.ed.ExportPanelOpen() {
		c.ed.CheckExportCredits()
	}
	c.ed.notify()
}

type unpickFileChange struct {
	rel           string
	abs           string
	curExists     bool
	curBytes      []byte
	restoreExists bool
	restoreBytes  []byte
}

type unpickGeneratedAssetCmd struct {
	ed              *Editor
	label           string
	rootDir         string
	requestID       string
	candidateID     string
	assetRel        string
	files           []unpickFileChange
	curPickedID     string
	curStatus       AssetGenerationStatus
	restorePickedID string
	restoreStatus   AssetGenerationStatus
}

func (c *unpickGeneratedAssetCmd) Label() string { return c.label }
func (c *unpickGeneratedAssetCmd) Do()           { c.ed.report(c.do()) }
func (c *unpickGeneratedAssetCmd) Undo()         { c.ed.report(c.undo()) }

func (c *unpickGeneratedAssetCmd) do() error {
	for i := len(c.files) - 1; i >= 0; i-- {
		f := c.files[i]
		if err := verifyAssetGenWritePath(c.rootDir, f.abs, f.rel); err != nil {
			return err
		}
	}
	for i := len(c.files) - 1; i >= 0; i-- {
		f := c.files[i]
		if err := restoreOptionalFile(f.abs, f.restoreExists, f.restoreBytes); err != nil {
			return err
		}
	}
	c.setReqState(c.restorePickedID, c.restoreStatus)
	c.ed.Status = fmt.Sprintf("Undid pick for %s", path.Base(c.assetRel))
	return nil
}

func (c *unpickGeneratedAssetCmd) undo() error {
	for _, f := range c.files {
		if err := verifyAssetGenWritePath(c.rootDir, f.abs, f.rel); err != nil {
			return err
		}
	}
	for _, f := range c.files {
		if err := restoreOptionalFile(f.abs, f.curExists, f.curBytes); err != nil {
			return err
		}
	}
	c.setReqState(c.curPickedID, c.curStatus)
	c.ed.Status = fmt.Sprintf("Restored pick %s for %s", c.candidateID, path.Base(c.assetRel))
	return nil
}

func (c *unpickGeneratedAssetCmd) setReqState(pickedID string, status AssetGenerationStatus) {
	c.ed.assetGen.mu.Lock()
	for _, r := range c.ed.assetGen.requests {
		if r.ID == c.requestID {
			r.PickedCandidateID = pickedID
			r.Status = status
			if pickedID != "" {
				r.SelectedCandidateID = pickedID
			}
			break
		}
	}
	c.ed.assetGen.rev++
	c.ed.assetGen.mu.Unlock()
	c.ed.filesRev++
	c.ed.invalidateProjectIndex()
	c.ed.RefreshGeneratedAssetLicenses()
	if c.ed.ExportPanelOpen() {
		c.ed.CheckExportCredits()
	}
	c.ed.notify()
}

func restoreOptionalFile(absPath string, existed bool, data []byte) error {
	if existed {
		if err := os.MkdirAll(filepath.Dir(absPath), 0o755); err != nil {
			return err
		}
		return writeFileAtomic(absPath, data)
	}
	if err := os.Remove(absPath); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}

// SetGeneratedAssetLicense updates license and commercialUse in <relPath>.source.yaml as one undoable History step.
func (e *Editor) SetGeneratedAssetLicense(relPath, license string, commercialUse bool) error {
	if e == nil {
		return errors.New("editor: nil editor")
	}
	if e.playing {
		return ErrPlaying
	}
	if e.MergeConflictOpen() {
		return errAssetGenMergeConflict
	}
	if e.ProjectPath == "" {
		return ErrNoProject
	}
	clean, err := cleanAssetTargetPath(relPath)
	if err != nil {
		return err
	}
	root := filepath.Dir(e.ProjectPath)
	sourceRel := importsettings.AssetSourcePath(clean)
	sourceAbs := filepath.Join(root, filepath.FromSlash(sourceRel))
	if err := verifyAssetGenWritePath(root, sourceAbs, sourceRel); err != nil {
		return err
	}
	beforeBytes, err := readBoundedAssetFile(sourceAbs, maxGeneratedSourceBytes)
	if err != nil {
		return fmt.Errorf("editor: read %s: %w", sourceRel, err)
	}
	src, err := importsettings.ParseAssetSource(beforeBytes)
	if err != nil {
		return err
	}
	src.License = sanitizeSingleLineMeta(license)
	src.CommercialUse = commercialUse
	afterBytes, err := importsettings.EncodeAssetSource(src)
	if err != nil {
		return err
	}
	cmd := &setSourceLicenseCmd{
		ed:          e,
		label:       fmt.Sprintf("Set license for %s", path.Base(clean)),
		rootDir:     root,
		assetRel:    clean,
		sourceRel:   sourceRel,
		sourceAbs:   sourceAbs,
		beforeBytes: beforeBytes,
		afterBytes:  afterBytes,
		afterLic:    src.License,
		afterComm:   src.CommercialUse,
	}
	return e.History.execute(cmd)
}

// BeginEditGeneratedLicense opens the inline license editor for assetPath without fabricating a license value.
func (e *Editor) BeginEditGeneratedLicense(assetPath string) {
	if e == nil {
		return
	}
	clean, err := cleanAssetTargetPath(assetPath)
	if err != nil {
		e.report(err)
		return
	}
	draft := ""
	comm := false
	e.assetGen.mu.Lock()
	for _, entry := range e.assetGen.licenses {
		if entry.Asset == clean {
			if !importsettings.IsUnknownLicense(entry.License) {
				draft = entry.License
			}
			comm = entry.CommercialUse
			break
		}
	}
	e.assetGen.licenseEditPath = clean
	e.assetGen.licenseDraft = draft
	e.assetGen.licenseEditComm = comm
	e.assetGen.rev++
	e.assetGen.mu.Unlock()
	e.notify()
}

// CancelEditGeneratedLicense closes the inline license editor without writing anything.
func (e *Editor) CancelEditGeneratedLicense() {
	if e == nil {
		return
	}
	e.assetGen.mu.Lock()
	changed := e.assetGen.licenseEditPath != "" || e.assetGen.licenseDraft != ""
	e.assetGen.licenseEditPath = ""
	e.assetGen.licenseDraft = ""
	e.assetGen.licenseEditComm = false
	if changed {
		e.assetGen.rev++
	}
	e.assetGen.mu.Unlock()
	if changed {
		e.notify()
	}
}

// SetGeneratedLicenseDraft updates the in-memory license text being typed in the inline editor
// without bumping assetGen.rev so the active text input never remounts or loses focus.
func (e *Editor) SetGeneratedLicenseDraft(val string) {
	if e == nil {
		return
	}
	e.assetGen.mu.Lock()
	e.assetGen.licenseDraft = val
	e.assetGen.mu.Unlock()
}

// SetGeneratedLicenseCommercial toggles the commercialUse flag in the inline license editor.
func (e *Editor) SetGeneratedLicenseCommercial(on bool) {
	if e == nil {
		return
	}
	e.assetGen.mu.Lock()
	e.assetGen.licenseEditComm = on
	e.assetGen.mu.Unlock()
}

// SaveEditedGeneratedLicense commits the user-entered license string and commercialUse flag to <asset>.source.yaml.
func (e *Editor) SaveEditedGeneratedLicense() error {
	if e == nil {
		return errors.New("editor: nil editor")
	}
	e.assetGen.mu.Lock()
	editPath := e.assetGen.licenseEditPath
	draft := strings.TrimSpace(e.assetGen.licenseDraft)
	comm := e.assetGen.licenseEditComm
	e.assetGen.mu.Unlock()
	if editPath == "" {
		return errors.New("editor: no generated asset selected for license edit")
	}
	if draft == "" {
		return errors.New("editor: enter a license identifier (for example CC0-1.0, CC-BY-4.0, or Commercial)")
	}
	return e.SetGeneratedAssetLicense(editPath, draft, comm)
}

func (e *Editor) assetGenLicenseEditState() (editPath, draft string, comm bool) {
	if e == nil {
		return "", "", false
	}
	e.assetGen.mu.Lock()
	defer e.assetGen.mu.Unlock()
	return e.assetGen.licenseEditPath, e.assetGen.licenseDraft, e.assetGen.licenseEditComm
}

type setSourceLicenseCmd struct {
	ed          *Editor
	label       string
	rootDir     string
	assetRel    string
	sourceRel   string
	sourceAbs   string
	beforeBytes []byte
	afterBytes  []byte
	afterLic    string
	afterComm   bool
}

func (c *setSourceLicenseCmd) Label() string { return c.label }
func (c *setSourceLicenseCmd) Do()           { c.ed.report(c.do()) }
func (c *setSourceLicenseCmd) Undo()         { c.ed.report(c.undo()) }

func (c *setSourceLicenseCmd) do() error {
	if err := verifyAssetGenWritePath(c.rootDir, c.sourceAbs, c.sourceRel); err != nil {
		return err
	}
	if err := writeFileAtomic(c.sourceAbs, c.afterBytes); err != nil {
		return err
	}
	c.sync(c.afterLic, c.afterComm)
	return nil
}

func (c *setSourceLicenseCmd) undo() error {
	if err := verifyAssetGenWritePath(c.rootDir, c.sourceAbs, c.sourceRel); err != nil {
		return err
	}
	if err := writeFileAtomic(c.sourceAbs, c.beforeBytes); err != nil {
		return err
	}
	src, _ := importsettings.ParseAssetSource(c.beforeBytes)
	lic, comm := "", false
	if src != nil {
		lic, comm = src.License, src.CommercialUse
	}
	c.sync(lic, comm)
	return nil
}

func (c *setSourceLicenseCmd) sync(lic string, comm bool) {
	c.ed.assetGen.mu.Lock()
	for _, r := range c.ed.assetGen.requests {
		if r.TargetPath == c.assetRel {
			r.License = lic
			r.CommercialUse = comm
			if importsettings.IsUnknownLicense(lic) {
				r.Status = AssetGenLicenseUnknown
			} else if r.PickedCandidateID != "" {
				r.Status = AssetGenPicked
			}
		}
	}
	c.ed.assetGen.licenseEditPath = ""
	c.ed.assetGen.licenseDraft = ""
	c.ed.assetGen.licenseEditComm = false
	c.ed.assetGen.rev++
	c.ed.assetGen.mu.Unlock()
	c.ed.RefreshGeneratedAssetLicenses()
	if c.ed.ExportPanelOpen() {
		c.ed.CheckExportCredits()
	}
	c.ed.notify()
}

// RefreshGeneratedAssetLicenses scans every *.source.yaml in the open project and updates the LICENSES · CHECKED AT EXPORT list.
func (e *Editor) RefreshGeneratedAssetLicenses() []credits.GeneratedAssetLicense {
	if e == nil || e.ProjectPath == "" {
		return nil
	}
	items, err := credits.ScanGeneratedLicenses(filepath.Dir(e.ProjectPath))
	e.assetGen.mu.Lock()
	e.ensureAssetGenLocked()
	if err != nil {
		e.assetGen.licenseScanErr = err.Error()
		e.assetGen.licenses = nil
		e.assetGen.rev++
		e.assetGen.mu.Unlock()
		return nil
	}
	e.assetGen.licenseScanErr = ""
	e.assetGen.licenses = items
	e.assetGen.rev++
	e.assetGen.mu.Unlock()
	return slices.Clone(items)
}

// GeneratedAssetLicenseError returns the last scan/parse error from RefreshGeneratedAssetLicenses, if any.
func (e *Editor) GeneratedAssetLicenseError() string {
	if e == nil {
		return ""
	}
	e.assetGen.mu.Lock()
	defer e.assetGen.mu.Unlock()
	return e.assetGen.licenseScanErr
}

// GeneratedAssetLicenses returns the last scanned *.source.yaml license entries for the open project.
func (e *Editor) GeneratedAssetLicenses() []credits.GeneratedAssetLicense {
	if e == nil {
		return nil
	}
	e.assetGen.mu.Lock()
	defer e.assetGen.mu.Unlock()
	return slices.Clone(e.assetGen.licenses)
}

// GeneratedAssetRequests returns a snapshot of all active generation requests in order.
func (e *Editor) GeneratedAssetRequests() []AssetGenerationRequest {
	if e == nil {
		return nil
	}
	e.assetGen.mu.Lock()
	defer e.assetGen.mu.Unlock()
	out := make([]AssetGenerationRequest, len(e.assetGen.requests))
	for i, r := range e.assetGen.requests {
		out[i] = cloneAssetGenRequest(r)
	}
	return out
}

// SelectGeneratedRequest activates requestID in the Generated Assets screen.
func (e *Editor) SelectGeneratedRequest(requestID string) {
	if e == nil {
		return
	}
	e.assetGen.mu.Lock()
	for _, r := range e.assetGen.requests {
		if r.ID == requestID {
			if r.Kind == AssetGenSound {
				e.assetGen.activeSoundReqID = r.ID
			} else {
				e.assetGen.activeRequestID = r.ID
			}
			e.assetGen.rev++
			break
		}
	}
	e.assetGen.mu.Unlock()
	e.notify()
}

// SelectGeneratedCandidate selects candidateID inside requestID for detailed style and source inspection.
func (e *Editor) SelectGeneratedCandidate(requestID, candidateID string) {
	if e == nil {
		return
	}
	e.assetGen.mu.Lock()
	for _, r := range e.assetGen.requests {
		if r.ID == requestID {
			for _, c := range r.Candidates {
				if c.ID == candidateID {
					r.SelectedCandidateID = candidateID
					e.assetGen.rev++
					break
				}
			}
			break
		}
	}
	e.assetGen.mu.Unlock()
	e.notify()
}

// PlayGeneratedSoundCandidate auditions an in-memory generated sound candidate without writing anything to disk.
func (e *Editor) PlayGeneratedSoundCandidate(requestID, candidateID string) error {
	if e == nil {
		return errors.New("editor: nil editor")
	}
	if e.playing {
		return ErrPlaying
	}
	if e.MergeConflictOpen() {
		return errAssetGenMergeConflict
	}
	req, cand, err := e.lookupRequestCandidate(requestID, candidateID)
	if err != nil {
		return err
	}
	if req.Kind != AssetGenSound || len(cand.CleanBytes) == 0 {
		return fmt.Errorf("editor: candidate %s is not a playable sound", candidateID)
	}
	e.assetGen.mu.Lock()
	same := e.assetGen.playingReqID == req.ID && e.assetGen.playingCandID == cand.ID
	if same {
		e.assetGen.playingReqID = ""
		e.assetGen.playingCandID = ""
		e.assetGen.rev++
		e.assetGen.mu.Unlock()
		e.stopAudioAudition()
		e.notify()
		return nil
	}
	e.assetGen.playingReqID = req.ID
	e.assetGen.playingCandID = cand.ID
	e.assetGen.rev++
	e.assetGen.mu.Unlock()

	// When a UI scope is attached, play directly from in-memory bytes via the editor's audio player.
	if e.scope != nil {
		if mixer := e.AuditionMixer(); mixer != nil {
			src := audio.Source{Data: cand.CleanBytes}
			if e.audioMixer.music != nil {
				e.audioMixer.music.Play(src, 0)
			}
		}
	}
	e.Status = fmt.Sprintf("Playing candidate %s of %s", cand.ID, path.Base(req.TargetPath))
	e.notify()
	return nil
}

// StopGeneratedSoundCandidate stops any currently auditioning generated sound candidate.
func (e *Editor) StopGeneratedSoundCandidate() {
	if e == nil {
		return
	}
	e.assetGen.mu.Lock()
	had := e.assetGen.playingReqID != "" || e.assetGen.playingCandID != ""
	e.assetGen.playingReqID = ""
	e.assetGen.playingCandID = ""
	if had {
		e.assetGen.rev++
	}
	e.assetGen.mu.Unlock()
	if had {
		e.stopAudioAudition()
		e.notify()
	}
}

// PlayingGeneratedSound returns the currently auditioning (requestID, candidateID), or ("", "") when idle.
func (e *Editor) PlayingGeneratedSound() (string, string) {
	if e == nil {
		return "", ""
	}
	e.assetGen.mu.Lock()
	defer e.assetGen.mu.Unlock()
	return e.assetGen.playingReqID, e.assetGen.playingCandID
}

func (e *Editor) lookupRequest(requestID string) (AssetGenerationRequest, error) {
	e.assetGen.mu.Lock()
	defer e.assetGen.mu.Unlock()
	for _, r := range e.assetGen.requests {
		if r.ID == requestID || r.TargetPath == requestID {
			return cloneAssetGenRequest(r), nil
		}
	}
	return AssetGenerationRequest{}, fmt.Errorf("editor: generated asset request %q not found", requestID)
}

func (e *Editor) lookupRequestCandidate(requestID, candidateID string) (AssetGenerationRequest, GeneratedCandidate, error) {
	req, err := e.lookupRequest(requestID)
	if err != nil {
		return AssetGenerationRequest{}, GeneratedCandidate{}, err
	}
	for _, c := range req.Candidates {
		if c.ID == candidateID {
			return req, c, nil
		}
	}
	return AssetGenerationRequest{}, GeneratedCandidate{}, fmt.Errorf("editor: candidate %q not found in request %q", candidateID, requestID)
}

func cloneAssetGenRequest(r *AssetGenerationRequest) AssetGenerationRequest {
	cp := *r
	cp.References = slices.Clone(r.References)
	cp.ReferenceHashes = maps.Clone(r.ReferenceHashes)
	cp.Parameters = maps.Clone(r.Parameters)
	cp.DerivedFrom = cloneAssetSourceParent(r.DerivedFrom)
	if r.RefLoudDB != nil {
		v := *r.RefLoudDB
		cp.RefLoudDB = &v
	}
	cp.Candidates = make([]GeneratedCandidate, len(r.Candidates))
	for i, c := range r.Candidates {
		c.Seed = cloneInt64Ptr(c.Seed)
		c.CleanBytes = slices.Clone(c.CleanBytes)
		c.ExtraFiles = cloneGeneratedAssetFiles(c.ExtraFiles)
		c.Waveform = slices.Clone(c.Waveform)
		c.ModelAnimations = slices.Clone(c.ModelAnimations)
		c.TerrainNames = slices.Clone(c.TerrainNames)
		c.Checks = slices.Clone(c.Checks)
		cp.Candidates[i] = c
	}
	return cp
}

func cloneAssetSourceParent(p *importsettings.AssetSourceParent) *importsettings.AssetSourceParent {
	if p == nil {
		return nil
	}
	v := *p
	return &v
}

// generatedCandidateParent names cand's bytes at the request's target path as the parent of a Vary this.
func generatedCandidateParent(asset string, cand GeneratedCandidate) *importsettings.AssetSourceParent {
	if asset == "" || len(cand.CleanBytes) == 0 {
		return nil
	}
	return &importsettings.AssetSourceParent{Asset: asset, SHA256: sha256Hex(cand.CleanBytes)}
}

// refineParent names the candidate a Refine starts from: the picked candidate, or else the selected one.
func refineParent(req AssetGenerationRequest) *importsettings.AssetSourceParent {
	for _, id := range []string{req.PickedCandidateID, req.SelectedCandidateID} {
		if id == "" {
			continue
		}
		for _, c := range req.Candidates {
			if c.ID == id {
				return generatedCandidateParent(req.TargetPath, c)
			}
		}
	}
	return nil
}

// assetGenParameterRecord formats the generation arguments the request sent, other than target, prompt and references (recorded in their own .source.yaml fields), as strings. A mapped-schema request records its canonical keys, so a .source.yaml parameter means one thing whichever server produced the file; the legacy private argument set records its own names as before.
func assetGenParameterRecord(prep *preparedAssetGenCall) map[string]string {
	if prep.paramRecord == nil {
		return assetGenParameters(prep.args)
	}
	if len(prep.paramRecord) == 0 {
		return nil
	}
	out := make(map[string]string, len(prep.paramRecord))
	for key, value := range prep.paramRecord {
		out[key] = sanitizeSingleLineMeta(value)
	}
	return out
}

// assetGenParameters formats the generator arguments other than target, prompt and references (recorded in their own .source.yaml fields) as strings.
func assetGenParameters(args map[string]any) map[string]string {
	out := make(map[string]string, len(args))
	for k, v := range args {
		switch k {
		case "target", "prompt", "references", "request_id", "requestId":
			continue
		}
		out[k] = sanitizeSingleLineMeta(fmt.Sprint(v))
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// hashRequestReferences hashes each reference that names a readable file inside root (ignoring any #fragment), skipping references that cannot be read, so Pick can pin the reference bytes the request was sent with.
func hashRequestReferences(root string, kind AssetGeneratorKind, refs []string) map[string]string {
	if root == "" || len(refs) == 0 {
		return nil
	}
	limit := int64(maxGeneratedImageBytes)
	if kind == AssetGenSound {
		limit = int64(maxGeneratedAudioBytes)
	}
	var out map[string]string
	for _, ref := range refs {
		refPath, _, _ := strings.Cut(ref, "#")
		cleanRef, err := cleanAssetTargetPath(strings.TrimSpace(filepath.ToSlash(refPath)))
		if err != nil {
			continue
		}
		abs := filepath.Join(root, filepath.FromSlash(cleanRef))
		if err := verifyAssetGenReadPath(root, abs, cleanRef); err != nil {
			continue
		}
		data, err := readBoundedAssetFile(abs, limit)
		if err != nil {
			continue
		}
		if out == nil {
			out = make(map[string]string, len(refs))
		}
		out[ref] = sha256Hex(data)
	}
	return out
}

func cloneInt64Ptr(p *int64) *int64 {
	if p == nil {
		return nil
	}
	v := *p
	return &v
}

func candidateLetter(idx int) string {
	if idx >= 0 && idx < 26 {
		return string(rune('A' + idx))
	}
	return strconv.Itoa(idx + 1)
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}

// --- Untrusted MCP payload decoding (strictly in memory, never touches disk) ---

type mcpGeneratorWireCandidate struct {
	Seed          *int64
	MimeType      string
	Data          []byte
	NormalMap     []byte
	RoughnessMap  []byte
	FrameWidth    int
	FrameHeight   int
	FrameCount    int
	FPS           int
	ClipName      string
	TileWidth     int
	TileHeight    int
	TerrainName   string
	TerrainMode   string
	License       string
	CommercialUse *bool
}

type mcpGeneratorWireResponse struct {
	Model         string
	Prompt        string
	License       string
	CommercialUse bool
	Elapsed       time.Duration
	RemoteTask    string
	Done          bool
	Candidates    []mcpGeneratorWireCandidate
}

func extractAssetGenMCPText(content []sdkmcp.Content) string {
	var parts []string
	for _, c := range content {
		if tc, ok := c.(*sdkmcp.TextContent); ok && strings.TrimSpace(tc.Text) != "" {
			parts = append(parts, strings.TrimSpace(tc.Text))
		}
	}
	return strings.Join(parts, "; ")
}

func parseUntrustedMCPGeneratorResult(res *sdkmcp.CallToolResult, kind AssetGeneratorKind) (*mcpGeneratorWireResponse, error) {
	type jsonCand struct {
		Seed             *int64 `json:"seed,omitempty"`
		MimeType         string `json:"mimeType,omitempty"`
		MimeTypeAlt      string `json:"mime_type,omitempty"`
		Data             string `json:"data,omitempty"`
		Base64           string `json:"base64,omitempty"`
		NormalMap        string `json:"normalMap,omitempty"`
		NormalAlt        string `json:"normal,omitempty"`
		RoughnessMap     string `json:"roughnessMap,omitempty"`
		RoughnessAlt     string `json:"roughness,omitempty"`
		FrameWidth       int    `json:"frameWidth,omitempty"`
		FrameWidthAlt    int    `json:"frame_width,omitempty"`
		FrameHeight      int    `json:"frameHeight,omitempty"`
		FrameHeightAlt   int    `json:"frame_height,omitempty"`
		FrameCount       int    `json:"frameCount,omitempty"`
		FrameCountAlt    int    `json:"frame_count,omitempty"`
		Frames           int    `json:"frames,omitempty"`
		FPS              int    `json:"fps,omitempty"`
		ClipName         string `json:"clipName,omitempty"`
		ClipNameAlt      string `json:"clip,omitempty"`
		TileWidth        int    `json:"tileWidth,omitempty"`
		TileWidthAlt     int    `json:"tile_width,omitempty"`
		TileHeight       int    `json:"tileHeight,omitempty"`
		TileHeightAlt    int    `json:"tile_height,omitempty"`
		TerrainName      string `json:"terrainName,omitempty"`
		TerrainAlt       string `json:"terrain,omitempty"`
		TerrainMode      string `json:"terrainMode,omitempty"`
		TerrainModeAlt   string `json:"terrain_mode,omitempty"`
		License          string `json:"license,omitempty"`
		CommercialUse    *bool  `json:"commercialUse,omitempty"`
		CommercialUseAlt *bool  `json:"commercial_use,omitempty"`
	}
	type jsonPayload struct {
		Model            string     `json:"model,omitempty"`
		Prompt           string     `json:"prompt,omitempty"`
		License          string     `json:"license,omitempty"`
		CommercialUse    *bool      `json:"commercialUse,omitempty"`
		CommercialUseAlt *bool      `json:"commercial_use,omitempty"`
		ElapsedMs        int64      `json:"elapsedMs,omitempty"`
		ElapsedSeconds   float64    `json:"elapsedSeconds,omitempty"`
		Candidates       []jsonCand `json:"candidates,omitempty"`
		RemoteTask       string     `json:"remoteTask,omitempty"`
		RemoteTaskAlt    string     `json:"remote_task,omitempty"`
		Done             bool       `json:"done,omitempty"`
		State            string     `json:"state,omitempty"`
		Seeds            []int64    `json:"seeds,omitempty"`
	}

	var meta jsonPayload
	haveMeta := false
	if res.StructuredContent != nil {
		if raw, err := json.Marshal(res.StructuredContent); err == nil {
			if err := json.Unmarshal(raw, &meta); err == nil {
				haveMeta = true
			}
		}
	}
	if !haveMeta {
		for _, c := range res.Content {
			tc, ok := c.(*sdkmcp.TextContent)
			if !ok {
				continue
			}
			txt := strings.TrimSpace(tc.Text)
			if strings.HasPrefix(txt, "{") {
				if err := json.Unmarshal([]byte(txt), &meta); err == nil {
					haveMeta = true
					break
				}
			}
		}
	}

	out := &mcpGeneratorWireResponse{
		Model:      sanitizeSingleLineMeta(meta.Model),
		Prompt:     meta.Prompt,
		License:    sanitizeSingleLineMeta(meta.License),
		RemoteTask: firstNonEmpty(meta.RemoteTask, meta.RemoteTaskAlt),
		Done:       meta.Done || meta.State == "completed" || meta.State == "failed" || meta.State == "cancelled",
	}
	if meta.CommercialUse != nil {
		out.CommercialUse = *meta.CommercialUse
	} else if meta.CommercialUseAlt != nil {
		out.CommercialUse = *meta.CommercialUseAlt
	}
	if meta.ElapsedMs > 0 {
		ms := meta.ElapsedMs
		if maxMs := maxGeneratedElapsed.Milliseconds(); ms > maxMs {
			ms = maxMs
		}
		out.Elapsed = time.Duration(ms) * time.Millisecond
	} else if meta.ElapsedSeconds > 0 && !math.IsNaN(meta.ElapsedSeconds) && !math.IsInf(meta.ElapsedSeconds, 0) {
		sec := meta.ElapsedSeconds
		if maxSec := maxGeneratedElapsed.Seconds(); sec > maxSec {
			sec = maxSec
		}
		out.Elapsed = time.Duration(sec * float64(time.Second))
	}

	maxRaw := maxGeneratedImageBytes
	switch kind {
	case AssetGenSound:
		maxRaw = maxGeneratedAudioBytes
	case AssetGenModels, AssetGenAnimation:
		maxRaw = maxGeneratedModelBytes
	}
	maxB64Len := base64.StdEncoding.EncodedLen(maxRaw)
	maxImgB64Len := base64.StdEncoding.EncodedLen(maxGeneratedImageBytes)

	decodeOptImageB64 := func(field, b64 string, candIdx int, total *int64) ([]byte, error) {
		b64 = strings.TrimSpace(b64)
		if b64 == "" {
			return nil, nil
		}
		if len(b64) > maxImgB64Len {
			return nil, fmt.Errorf("candidate %d %s base64 payload (%d chars) exceeds limit for %d raw bytes", candIdx+1, field, len(b64), maxGeneratedImageBytes)
		}
		dec, err := base64.StdEncoding.DecodeString(b64)
		if err != nil {
			return nil, fmt.Errorf("candidate %d %s invalid base64: %w", candIdx+1, field, err)
		}
		if len(dec) > maxGeneratedImageBytes {
			return nil, fmt.Errorf("candidate %d %s payload (%d bytes) exceeds limit %d", candIdx+1, field, len(dec), maxGeneratedImageBytes)
		}
		*total += int64(len(dec))
		if *total > maxGeneratedTotalDecodedBytes {
			return nil, fmt.Errorf("generator total payload (%d bytes) exceeds limit %d", *total, maxGeneratedTotalDecodedBytes)
		}
		return dec, nil
	}

	// 1. Decode inline JSON candidates when present.
	if len(meta.Candidates) > maxGeneratedCandidates {
		return nil, fmt.Errorf("generator returned %d candidates, exceeding limit %d", len(meta.Candidates), maxGeneratedCandidates)
	}
	var totalRaw int64
	for i, jc := range meta.Candidates {
		b64 := strings.TrimSpace(firstNonEmpty(jc.Data, jc.Base64))
		if b64 == "" {
			continue
		}
		if len(b64) > maxB64Len {
			return nil, fmt.Errorf("candidate %d base64 payload (%d chars) exceeds limit for %d raw bytes", i+1, len(b64), maxRaw)
		}
		raw, err := base64.StdEncoding.DecodeString(b64)
		if err != nil {
			return nil, fmt.Errorf("candidate %d invalid base64: %w", i+1, err)
		}
		if len(raw) > maxRaw {
			return nil, fmt.Errorf("candidate %d payload (%d bytes) exceeds limit %d", i+1, len(raw), maxRaw)
		}
		totalRaw += int64(len(raw))
		if totalRaw > maxGeneratedTotalDecodedBytes {
			return nil, fmt.Errorf("generator total payload (%d bytes) exceeds limit %d", totalRaw, maxGeneratedTotalDecodedBytes)
		}
		normRaw, err := decodeOptImageB64("normalMap", firstNonEmpty(jc.NormalMap, jc.NormalAlt), i, &totalRaw)
		if err != nil {
			return nil, err
		}
		roughRaw, err := decodeOptImageB64("roughnessMap", firstNonEmpty(jc.RoughnessMap, jc.RoughnessAlt), i, &totalRaw)
		if err != nil {
			return nil, err
		}
		comm := jc.CommercialUse
		if comm == nil {
			comm = jc.CommercialUseAlt
		}
		seed := cloneInt64Ptr(jc.Seed)
		if seed == nil && i < len(meta.Seeds) {
			s := meta.Seeds[i]
			seed = &s
		}
		firstInt := func(vals ...int) int {
			for _, v := range vals {
				if v > 0 {
					return v
				}
			}
			return 0
		}
		out.Candidates = append(out.Candidates, mcpGeneratorWireCandidate{
			Seed:          seed,
			MimeType:      firstNonEmpty(jc.MimeType, jc.MimeTypeAlt),
			Data:          raw,
			NormalMap:     normRaw,
			RoughnessMap:  roughRaw,
			FrameWidth:    firstInt(jc.FrameWidth, jc.FrameWidthAlt),
			FrameHeight:   firstInt(jc.FrameHeight, jc.FrameHeightAlt),
			FrameCount:    firstInt(jc.FrameCount, jc.FrameCountAlt, jc.Frames),
			FPS:           jc.FPS,
			ClipName:      firstNonEmpty(jc.ClipName, jc.ClipNameAlt),
			TileWidth:     firstInt(jc.TileWidth, jc.TileWidthAlt),
			TileHeight:    firstInt(jc.TileHeight, jc.TileHeightAlt),
			TerrainName:   firstNonEmpty(jc.TerrainName, jc.TerrainAlt),
			TerrainMode:   firstNonEmpty(jc.TerrainMode, jc.TerrainModeAlt),
			License:       sanitizeSingleLineMeta(jc.License),
			CommercialUse: comm,
		})
	}

	// 2. Also collect standard MCP ImageContent / AudioContent blocks.
	if len(out.Candidates) == 0 && out.RemoteTask == "" && !out.Done {
		mediaIdx := 0
		for _, c := range res.Content {
			switch block := c.(type) {
			case *sdkmcp.ImageContent:
				if kind != AssetGenImages && kind != AssetGenTextures && kind != AssetGenAnimation && kind != AssetGenTiles {
					continue
				}
				if len(out.Candidates) >= maxGeneratedCandidates {
					return nil, fmt.Errorf("generator returned more than %d image candidates", maxGeneratedCandidates)
				}
				if len(block.Data) > maxRaw {
					return nil, fmt.Errorf("candidate %d image payload (%d bytes) exceeds limit %d", mediaIdx+1, len(block.Data), maxRaw)
				}
				totalRaw += int64(len(block.Data))
				if totalRaw > maxGeneratedTotalDecodedBytes {
					return nil, fmt.Errorf("generator total payload (%d bytes) exceeds limit %d", totalRaw, maxGeneratedTotalDecodedBytes)
				}
				var seed *int64
				if mediaIdx < len(meta.Seeds) {
					s := meta.Seeds[mediaIdx]
					seed = &s
				}
				out.Candidates = append(out.Candidates, mcpGeneratorWireCandidate{
					Seed:     seed,
					MimeType: block.MIMEType,
					Data:     slices.Clone(block.Data),
				})
				mediaIdx++
			case *sdkmcp.AudioContent:
				if kind != AssetGenSound {
					continue
				}
				if len(out.Candidates) >= maxGeneratedCandidates {
					return nil, fmt.Errorf("generator returned more than %d sound candidates", maxGeneratedCandidates)
				}
				if len(block.Data) > maxRaw {
					return nil, fmt.Errorf("candidate %d audio payload (%d bytes) exceeds limit %d", mediaIdx+1, len(block.Data), maxRaw)
				}
				totalRaw += int64(len(block.Data))
				if totalRaw > maxGeneratedTotalDecodedBytes {
					return nil, fmt.Errorf("generator total payload (%d bytes) exceeds limit %d", totalRaw, maxGeneratedTotalDecodedBytes)
				}
				var seed *int64
				if mediaIdx < len(meta.Seeds) {
					s := meta.Seeds[mediaIdx]
					seed = &s
				}
				out.Candidates = append(out.Candidates, mcpGeneratorWireCandidate{
					Seed:     seed,
					MimeType: block.MIMEType,
					Data:     slices.Clone(block.Data),
				})
				mediaIdx++
			}
		}
	}

	if len(out.Candidates) == 0 {
		return nil, errors.New("generator returned no decodable candidates")
	}
	return out, nil
}

type decodedImageInfo struct {
	cleanPNG        []byte
	rgba            *image.RGBA
	width           int
	height          int
	colorCount      int
	hasAntiAliasing bool
}

// decodeUntrustedImage strictly decodes raw bytes as raster pixels in memory only and re-encodes a clean PNG.
// Non-image content (HTML, SVG, scripts, executables) or oversized images are refused immediately.
func decodeUntrustedImage(raw []byte) (*decodedImageInfo, error) {
	if len(raw) == 0 {
		return nil, errors.New("empty image payload")
	}
	if len(raw) > maxGeneratedImageBytes {
		return nil, fmt.Errorf("image payload %d bytes exceeds limit %d", len(raw), maxGeneratedImageBytes)
	}
	cfg, _, err := image.DecodeConfig(bytes.NewReader(raw))
	if err != nil {
		return nil, fmt.Errorf("not a valid raster image: %w", err)
	}
	if cfg.Width <= 0 || cfg.Height <= 0 || cfg.Width > maxGeneratedImageDim || cfg.Height > maxGeneratedImageDim {
		return nil, fmt.Errorf("image dimensions %dx%d out of safe bounds", cfg.Width, cfg.Height)
	}
	img, _, err := image.Decode(bytes.NewReader(raw))
	if err != nil {
		return nil, fmt.Errorf("decode raster image: %w", err)
	}
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	rgba := image.NewRGBA(image.Rect(0, 0, w, h))
	draw.Draw(rgba, rgba.Bounds(), img, b.Min, draw.Src)

	palette := make(map[color.RGBA]struct{})
	hasAA := false
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			c := rgba.RGBAAt(x, y)
			if c.A == 0 {
				continue
			}
			if c.A < 255 {
				hasAA = true
			}
			palette[c] = struct{}{}
		}
	}

	var cleanBuf bytes.Buffer
	if err := png.Encode(&cleanBuf, rgba); err != nil {
		return nil, fmt.Errorf("re-encode clean PNG: %w", err)
	}
	return &decodedImageInfo{
		cleanPNG:        cleanBuf.Bytes(),
		rgba:            rgba,
		width:           w,
		height:          h,
		colorCount:      len(palette),
		hasAntiAliasing: hasAA,
	}, nil
}

type decodedAudioInfo struct {
	mimeType         string
	cleanBytes       []byte
	duration         time.Duration
	sampleRate       int
	channels         int
	rmsDBFS          float64
	peakDBFS         float64
	loudnessMeasured bool
	waveform         []float32
}

// decodeUntrustedAudio strictly validates WAV or OGG audio bytes in memory only.
func decodeUntrustedAudio(raw []byte) (*decodedAudioInfo, error) {
	if len(raw) == 0 {
		return nil, errors.New("empty audio payload")
	}
	if len(raw) > maxGeneratedAudioBytes {
		return nil, fmt.Errorf("audio payload %d bytes exceeds limit %d", len(raw), maxGeneratedAudioBytes)
	}
	if len(raw) >= 12 && string(raw[0:4]) == "RIFF" && string(raw[8:12]) == "WAVE" {
		buf, err := audioconv.DecodeWAV(bytes.NewReader(raw))
		if err != nil {
			return nil, fmt.Errorf("decode WAV: %w", err)
		}
		if err := buf.Validate(); err != nil {
			return nil, fmt.Errorf("invalid WAV buffer: %w", err)
		}
		// audioconv reads up to MaxChannels channels, but the game plays only the first two channels of a WAV, so generated sound stays mono or stereo, as OGG does below.
		if buf.Channels > 2 {
			return nil, fmt.Errorf("WAV has %d channels (want 1 or 2)", buf.Channels)
		}
		var clean bytes.Buffer
		if err := audioconv.EncodeWAV(&clean, buf); err != nil {
			return nil, fmt.Errorf("re-encode clean WAV: %w", err)
		}
		return &decodedAudioInfo{
			mimeType:         "audio/wav",
			cleanBytes:       clean.Bytes(),
			duration:         buf.Duration(),
			sampleRate:       buf.SampleRate,
			channels:         buf.Channels,
			rmsDBFS:          buf.RMSDBFS(),
			peakDBFS:         buf.PeakDBFS(),
			loudnessMeasured: true,
			waveform:         computeAssetGenWaveformBars(buf, 64),
		}, nil
	}
	if len(raw) >= 28 && string(raw[0:4]) == "OggS" {
		dur, sr, ch, err := validateUntrustedOGG(raw)
		if err != nil {
			return nil, err
		}
		return &decodedAudioInfo{
			mimeType:         "audio/ogg",
			cleanBytes:       slices.Clone(raw),
			duration:         dur,
			sampleRate:       sr,
			channels:         ch,
			rmsDBFS:          math.NaN(),
			peakDBFS:         math.NaN(),
			loudnessMeasured: false,
			waveform:         nil,
		}, nil
	}
	return nil, errors.New("unsupported or non-audio payload (want WAV or OGG)")
}

func validateUntrustedOGG(raw []byte) (time.Duration, int, int, error) {
	if len(raw) < 28 || string(raw[0:4]) != "OggS" || raw[4] != 0 {
		return 0, 0, 0, errors.New("invalid OGG container header")
	}
	segCount := int(raw[26])
	if len(raw) < 27+segCount {
		return 0, 0, 0, errors.New("truncated OGG page segment table")
	}
	bodyOffset := 27 + segCount
	bodyLen := 0
	for i := 0; i < segCount; i++ {
		bodyLen += int(raw[27+i])
	}
	if len(raw) < bodyOffset+bodyLen {
		return 0, 0, 0, errors.New("truncated OGG identification page")
	}
	pkt := raw[bodyOffset : bodyOffset+bodyLen]
	sampleRate := 48000
	channels := 1
	switch {
	case len(pkt) >= 16 && pkt[0] == 1 && string(pkt[1:7]) == "vorbis":
		channels = int(pkt[11])
		sampleRate = int(binary.LittleEndian.Uint32(pkt[12:16]))
	case len(pkt) >= 16 && string(pkt[0:8]) == "OpusHead":
		channels = int(pkt[9])
		sampleRate = 48000
	default:
		return 0, 0, 0, errors.New("OGG stream is neither Vorbis nor Opus")
	}
	if sampleRate <= 0 || channels <= 0 || channels > 2 {
		return 0, 0, 0, errors.New("invalid OGG audio stream parameters")
	}
	// Find last OggS page granule position to estimate duration.
	var lastGranule uint64
	for pos := 0; pos+27 <= len(raw); {
		if string(raw[pos:pos+4]) != "OggS" {
			break
		}
		g := binary.LittleEndian.Uint64(raw[pos+6 : pos+14])
		if g != ^uint64(0) && g > lastGranule {
			lastGranule = g
		}
		sc := int(raw[pos+26])
		if pos+27+sc > len(raw) {
			break
		}
		bl := 0
		for i := 0; i < sc; i++ {
			bl += int(raw[pos+27+i])
		}
		pos += 27 + sc + bl
	}
	var dur time.Duration
	if lastGranule > 0 {
		dur = time.Duration(float64(lastGranule) / float64(sampleRate) * float64(time.Second))
	}
	return dur, sampleRate, channels, nil
}

func computeAssetGenWaveformBars(buf *audioconv.Buffer, bars int) []float32 {
	if buf == nil || buf.Frames() == 0 || bars <= 0 {
		return nil
	}
	frames := buf.Frames()
	ch := buf.Channels
	out := make([]float32, bars)
	for i := 0; i < bars; i++ {
		start := i * frames / bars
		end := (i + 1) * frames / bars
		if end <= start {
			end = min(frames, start+1)
		}
		var peak float64
		for f := start; f < end; f++ {
			for c := 0; c < ch; c++ {
				if a := math.Abs(buf.Samples[f*ch+c]); a > peak {
					peak = a
				}
			}
		}
		out[i] = float32(min(1.0, max(0.05, peak)))
	}
	return out
}

// --- Reference loading & style/audio checking ---

func loadRequestReferenceFromDir(root string, req *AssetGenerationRequest) {
	if root == "" || req == nil {
		return
	}
	for _, ref := range req.References {
		refPath, _, _ := strings.Cut(ref, "#")
		refPath = strings.TrimSpace(filepath.ToSlash(refPath))
		if refPath == "" || strings.HasSuffix(refPath, ".yaml") {
			continue
		}
		cleanRef, err := cleanAssetTargetPath(refPath)
		if err != nil {
			continue
		}
		abs := filepath.Join(root, filepath.FromSlash(cleanRef))
		if err := verifyAssetGenReadPath(root, abs, cleanRef); err != nil {
			continue
		}
		limit := int64(maxGeneratedImageBytes)
		if req.Kind == AssetGenSound {
			limit = int64(maxGeneratedAudioBytes)
		}
		data, err := readBoundedAssetFile(abs, limit)
		if err != nil {
			continue
		}
		switch req.Kind {
		case AssetGenImages:
			if info, decErr := decodeUntrustedImage(data); decErr == nil {
				req.ReferenceAsset = cleanRef
				req.RefWidth = info.width
				req.RefHeight = info.height
				req.RefPixels = info.rgba
				req.RefImage = core.ImageSource{Pixels: info.rgba}
				return
			}
		case AssetGenSound:
			if info, decErr := decodeUntrustedAudio(data); decErr == nil {
				req.ReferenceAsset = cleanRef
				req.RefSoundName = path.Base(cleanRef)
				if info.loudnessMeasured && !math.IsNaN(info.rmsDBFS) && !math.IsInf(info.rmsDBFS, 0) {
					v := info.rmsDBFS
					req.RefLoudDB = &v
				}
				return
			}
		}
	}
}

func recheckRequestLocked(req *AssetGenerationRequest, brief AssetStyleBrief, bg AssetPreviewBackground) {
	for i := range req.Candidates {
		switch req.Kind {
		case AssetGenImages, AssetGenTextures:
			evaluateImageCandidate(&req.Candidates[i], req, brief, bg)
		case AssetGenSound:
			evaluateSoundCandidate(&req.Candidates[i], req, brief)
		case AssetGenModels:
			evaluateModelCandidate(&req.Candidates[i], req, brief)
		case AssetGenAnimation:
			evaluateAnimationCandidate(&req.Candidates[i], req, brief, bg)
		case AssetGenTiles:
			evaluateTilesCandidate(&req.Candidates[i], req, brief, bg)
		}
	}
}

func evaluateImageCandidate(cand *GeneratedCandidate, req *AssetGenerationRequest, brief AssetStyleBrief, bg AssetPreviewBackground) {
	var checks []AssetStyleCheck

	// 1. Palette size check
	if brief.MaxColors > 0 {
		allowed := brief.MaxColors + brief.OutlineColors
		pass := cand.ColorCount <= allowed
		shadingCount := cand.ColorCount
		if brief.OutlineColors > 0 && shadingCount > brief.OutlineColors {
			shadingCount -= brief.OutlineColors
		}
		summary := fmt.Sprintf("%d colours + outline", shadingCount)
		detail := fmt.Sprintf("%d colours + %d px outline", shadingCount, max(1, brief.OutlineColors))
		if !pass {
			summary = fmt.Sprintf("%d colours, brief allows %d", shadingCount, brief.MaxColors)
			detail = fmt.Sprintf("%d colours; the brief allows %d-colour shading", shadingCount, brief.MaxColors)
		}
		checks = append(checks, AssetStyleCheck{
			Pass:    pass,
			Title:   "Palette",
			Summary: summary,
			Detail:  detail,
		})
	}

	// 2. Pixel grid alignment check
	if brief.PixelGrid > 0 {
		gridPass := !cand.HasAntiAliasing
		scaleNote := ""
		if req.RefWidth > 0 && req.RefHeight > 0 && (cand.Width != req.RefWidth || cand.Height != req.RefHeight) {
			rx := float64(cand.Width) / float64(req.RefWidth)
			ry := float64(cand.Height) / float64(req.RefHeight)
			if math.Abs(rx-math.Round(rx)) > 0.01 || math.Abs(ry-math.Round(ry)) > 0.01 {
				gridPass = false
				scaleNote = fmt.Sprintf("%.1f×", rx)
			}
		}
		summary := fmt.Sprintf("On the %d px grid", brief.PixelGrid)
		detail := "every pixel on the grid, no anti-aliasing"
		if !gridPass {
			if scaleNote != "" {
				summary = fmt.Sprintf("Drawn at %s, off the grid", scaleNote)
				detail = fmt.Sprintf("scaled %s; pixels straddle the %d px grid", scaleNote, brief.PixelGrid)
			} else {
				summary = "Anti-aliased edges off grid"
				detail = fmt.Sprintf("semi-transparent fringe pixels straddle the %d px grid", brief.PixelGrid)
			}
		}
		checks = append(checks, AssetStyleCheck{
			Pass:    gridPass,
			Title:   "Pixel grid",
			Summary: summary,
			Detail:  detail,
		})
	}

	// 3. Size against reference asset check
	{
		sizePass := true
		refLabel := path.Base(req.ReferenceAsset)
		if req.RefWidth > 0 && req.RefHeight > 0 {
			sizePass = cand.Width == req.RefWidth && cand.Height == req.RefHeight
			summary := fmt.Sprintf("%d × %d, like %s", cand.Width, cand.Height, refLabel)
			detail := fmt.Sprintf("%d × %d, same as %s", cand.Width, cand.Height, refLabel)
			if !sizePass {
				summary = fmt.Sprintf("%d × %d, others are %d × %d", cand.Width, cand.Height, req.RefWidth, req.RefHeight)
				detail = fmt.Sprintf("%d × %d; reference %s is %d × %d", cand.Width, cand.Height, refLabel, req.RefWidth, req.RefHeight)
			}
			checks = append(checks, AssetStyleCheck{
				Pass:    sizePass,
				Title:   "Size",
				Summary: summary,
				Detail:  detail,
			})
		} else {
			checks = append(checks, AssetStyleCheck{
				Pass:    cand.Width > 0 && cand.Height > 0,
				Title:   "Size",
				Summary: fmt.Sprintf("%d × %d px", cand.Width, cand.Height),
				Detail:  fmt.Sprintf("%d × %d px (no reference image)", cand.Width, cand.Height),
			})
		}
	}

	// 4. Contrast against level background check
	ratio := computeImageContrast(cand.Pixels, bg.Color)
	cand.ContrastRatio = ratio
	minC := brief.MinContrast
	if minC <= 0 {
		minC = 3.0
	}
	contrastPass := ratio >= minC
	detail := fmt.Sprintf("%.1f : 1 against the wall", ratio)
	if !contrastPass {
		detail = fmt.Sprintf("%.1f : 1 against the wall (brief requires %.1f : 1)", ratio, minC)
	}
	checks = append(checks, AssetStyleCheck{
		Pass:    contrastPass,
		Title:   "Contrast on " + strings.ToLower(bg.Label),
		Summary: fmt.Sprintf("%.1f : 1 contrast", ratio),
		Detail:  detail,
	})

	// 5. Tiling check for texture generators: a floor, wall or terrain tile repeats, so its wrap edges must not differ from interior neighbors by more than texseam's limit.
	if req.Kind == AssetGenTextures && cand.Pixels != nil {
		report := texseam.Check(cand.Pixels)
		summary := fmt.Sprintf("Edges %.2f× interior", math.Max(report.WrapXRatio, report.WrapYRatio))
		detail := fmt.Sprintf("left/right %.2f×, top/bottom %.2f× interior neighbor difference; the limit is %.2f×", report.WrapXRatio, report.WrapYRatio, report.Threshold)
		if !report.Pass {
			var edges []string
			if report.WrapXRatio > report.Threshold {
				edges = append(edges, "left/right")
			}
			if report.WrapYRatio > report.Threshold {
				edges = append(edges, "top/bottom")
			}
			summary = strings.Join(edges, " and ") + " seam visible"
		}
		checks = append(checks, AssetStyleCheck{
			Pass:    report.Pass,
			Title:   "Tiles seamlessly",
			Summary: summary,
			Detail:  detail,
		})
		if len(cand.ExtraFiles) > 0 {
			maps := []string{"albedo"}
			for _, ef := range cand.ExtraFiles {
				switch {
				case strings.HasSuffix(ef.Path, "_normal.png"):
					maps = append(maps, "normal")
				case strings.HasSuffix(ef.Path, "_roughness.png"):
					maps = append(maps, "roughness")
				}
			}
			checks = append(checks, AssetStyleCheck{
				Pass:    true,
				Title:   "Material draft",
				Summary: strings.Join(maps, " + ") + " · .material.yaml",
				Detail:  fmt.Sprintf("%d file(s) ready to write with .material.yaml draft", len(cand.ExtraFiles)+1),
			})
		}
	}

	cand.Checks = checks
}

func evaluateSoundCandidate(cand *GeneratedCandidate, req *AssetGenerationRequest, brief AssetStyleBrief) {
	if !cand.AudioLoudnessMeasured || math.IsNaN(cand.LoudnessDBFS) || math.IsNaN(cand.PeakDBFS) {
		cand.AudioCheckPass = true
		cand.AudioCheckText = "OGG loudness unmeasured"
		cand.Checks = []AssetStyleCheck{
			{
				Pass:    true,
				Title:   "Loudness",
				Summary: cand.AudioCheckText,
				Detail:  "OGG header verified · loudness check requires WAV",
			},
		}
		return
	}
	targetDB := brief.TargetLoudDB
	refLabel := "target"
	if req.RefLoudDB != nil && !math.IsInf(*req.RefLoudDB, 0) && !math.IsNaN(*req.RefLoudDB) {
		targetDB = *req.RefLoudDB
		refLabel = firstNonEmpty(req.RefSoundName, path.Base(req.ReferenceAsset), "reference")
	}
	tol := brief.LoudnessTolDB
	if tol <= 0 {
		tol = 3.0
	}
	maxPeak := brief.MaxPeakDB
	if maxPeak == 0 {
		maxPeak = -0.5
	}

	pass := true
	text := fmt.Sprintf("Peak %.1f dB", cand.PeakDBFS)
	if math.IsInf(cand.LoudnessDBFS, -1) {
		pass = false
		text = "Silent audio"
	} else if cand.PeakDBFS > maxPeak {
		pass = false
		text = fmt.Sprintf("Peak %.1f dB clips above %.1f dB", cand.PeakDBFS, maxPeak)
	} else if diff := cand.LoudnessDBFS - targetDB; diff > tol {
		pass = false
		text = fmt.Sprintf("%.0f dB louder than %s", math.Round(diff), refLabel)
	} else if diff := targetDB - cand.LoudnessDBFS; diff > tol {
		pass = false
		text = fmt.Sprintf("%.0f dB quieter than %s", math.Round(diff), refLabel)
	}

	cand.AudioCheckPass = pass
	cand.AudioCheckText = text
	cand.Checks = []AssetStyleCheck{
		{
			Pass:    pass,
			Title:   "Loudness",
			Summary: text,
			Detail:  fmt.Sprintf("%.1f dBFS RMS · %s", cand.LoudnessDBFS, text),
		},
	}
}

func computeImageContrast(rgba *image.RGBA, bg core.Color) float64 {
	if rgba == nil {
		return 1.0
	}
	b := rgba.Bounds()
	var sumR, sumG, sumB float64
	count := 0
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			c := rgba.RGBAAt(x, y)
			if c.A < 128 {
				continue
			}
			// Exclude very dark 1px outline pixels from body luminance average so outline doesn't skew foreground readability.
			if c.R < 36 && c.G < 36 && c.B < 44 {
				continue
			}
			sumR += float64(c.R) / 255.0
			sumG += float64(c.G) / 255.0
			sumB += float64(c.B) / 255.0
			count++
		}
	}
	if count == 0 {
		// Fall back to all opaque pixels if the sprite is entirely dark.
		for y := b.Min.Y; y < b.Max.Y; y++ {
			for x := b.Min.X; x < b.Max.X; x++ {
				c := rgba.RGBAAt(x, y)
				if c.A < 128 {
					continue
				}
				sumR += float64(c.R) / 255.0
				sumG += float64(c.G) / 255.0
				sumB += float64(c.B) / 255.0
				count++
			}
		}
	}
	if count == 0 {
		return 1.0
	}
	fgLum := relativeLuminance(sumR/float64(count), sumG/float64(count), sumB/float64(count))
	bgLum := relativeLuminance(
		float64((bg>>24)&0xFF)/255.0,
		float64((bg>>16)&0xFF)/255.0,
		float64((bg>>8)&0xFF)/255.0,
	)
	hi := max(fgLum, bgLum)
	lo := min(fgLum, bgLum)
	return (hi + 0.05) / (lo + 0.05)
}

func relativeLuminance(r, g, b float64) float64 {
	lin := func(c float64) float64 {
		if c <= 0.03928 {
			return c / 12.92
		}
		return math.Pow((c+0.055)/1.055, 2.4)
	}
	return 0.2126*lin(r) + 0.7152*lin(g) + 0.0722*lin(b)
}
