package importsettings

import (
	"bytes"
	"fmt"
	"image"
	"io"
	"io/fs"
	"maps"
	"math"
	"path"
	"slices"
	"strings"

	"github.com/nsgo-dev/nsgo-game/internal/assetformat"
	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"go.yaml.in/yaml/v3"
)

// Suffix is appended to an asset's file name to name its sidecar, such as hero.png.import.yaml beside hero.png.
const Suffix = ".import.yaml"

// MinVersion is the oldest sidecar schema version this package reads and writes.
// Version 1 sidecars hold image, audio, font, model, and credit sections and encode unchanged.
const MinVersion = 1

// CurrentVersion is the newest sidecar schema version this package reads and writes.
// Version 2 adds the optional plugin section for editor plugin asset importers.
const CurrentVersion = 2

// SchemaURL is where the JSON Schema of version 1 sidecars is published. Encode names it in a yaml-language-server comment on a version 1 sidecar's first line, so editors that run the YAML language server validate and complete the file as it is written.
const SchemaURL = "https://nsgo.games/schemas/import.v1.json"

// SchemaComment is the first line Encode writes for version 1 sidecars: a YAML comment that points a YAML language server at SchemaURL. Parse ignores it like any other comment.
const SchemaComment = "# yaml-language-server: $schema=" + SchemaURL

// SchemaURLV2 is where the JSON Schema of version 2 sidecars (adding the plugin section) is published.
const SchemaURLV2 = "https://nsgo.games/schemas/import.v2.json"

// SchemaCommentV2 is the first line Encode writes for version 2 sidecars: a YAML comment that points a YAML language server at SchemaURLV2.
const SchemaCommentV2 = "# yaml-language-server: $schema=" + SchemaURLV2

// SchemaCommentFor returns the first line Encode writes for a sidecar of version: SchemaComment for version 1 and SchemaCommentV2 for version 2.
func SchemaCommentFor(version int) string {
	if version >= CurrentVersion {
		return SchemaCommentV2
	}
	return SchemaComment
}

// FilterKey is the key of a KTX2 texture's key/value data that game assets and game tex write Image.Filter under and render3d.LoadKTX2 reads.
const FilterKey = "game.filter"

// Filters are the sampling filters an image's sidecar may name: "linear" blends neighboring texels when the image is scaled, "nearest" keeps each texel sharp, as pixel art wants.
var Filters = []string{"linear", "nearest"}

// Path returns the slash-separated path of the sidecar of the asset at the slash-separated path asset.
func Path(asset string) string {
	return asset + Suffix
}

// IsSidecar reports whether the file name or path name is a sidecar, so a scan for assets can skip it.
func IsSidecar(name string) bool {
	return strings.HasSuffix(name, Suffix)
}

// File is one asset's import settings and credit. It holds at least one section: at most one of Image, Audio, Font, Model, and Plugin, for how the asset is imported, and Credit for who made it and under what license.
type File struct {
	// Version is the schema version, from MinVersion (1) to CurrentVersion (2). Version 1 sidecars encode byte-for-byte unchanged; version 2 adds Plugin.
	Version int `yaml:"version" schema:"required"`
	// Image holds the settings of an image (PNG or JPEG).
	Image *Image `yaml:"image,omitempty"`
	// Audio holds the settings of a sound (WAV).
	Audio *Audio `yaml:"audio,omitempty"`
	// Font holds the settings of a font (TrueType or OpenType) that a font target bakes into a bitmap font.
	Font *Font `yaml:"font,omitempty"`
	// Model holds the settings of a model (glTF or GLB) that a model target packs into one GLB file.
	Model *Model `yaml:"model,omitempty"`
	// Plugin holds the importer identifier and settings for an asset handled by an editor plugin (version 2).
	Plugin *Plugin `yaml:"plugin,omitempty"`
	// Credit records who made the asset and its license, which game release and game credits list in the credits file; any kind of asset may carry one.
	Credit *Credit `yaml:"credit,omitempty"`
}

// Credit records where an asset comes from, for the credits file a release ships with.
type Credit struct {
	// Author is who made the asset, a person, a group or a company, as its license asks it to be attributed.
	Author string `yaml:"author" schema:"required,minLength=1"`
	// License is the asset's license as an SPDX license expression, such as "CC0-1.0", "CC-BY-4.0" or "MIT OR Apache-2.0"; a license with no SPDX identifier is named "LicenseRef-" followed by a name of its own, with its terms in Notice.
	License string `yaml:"license" schema:"required,minLength=1"`
	// Source is where the asset was obtained, usually a URL; empty for an asset made for the game.
	Source string `yaml:"source,omitempty"`
	// Notice is text the license requires to be shipped with the asset, such as a copyright line or a license's terms; it may span several lines.
	Notice string `yaml:"notice,omitempty"`
}

// Image holds how an image is imported. A texture target (and a model target with textureFormat) reads Filter, Format, Mipmaps, SRGB, MaxSize and Targets[platform], and a texture target also reads Array; an atlas target reads Slice, NineSlice, Pivot, Collision, Points and CellPoints. Each field left out keeps the target's setting in game.yaml.
type Image struct {
	// Filter is the sampling filter written into the texture's KTX2 key/value data under FilterKey, which render3d.LoadKTX2 sets the sampler's filters from: "linear" or "nearest".
	Filter string `yaml:"filter,omitempty" schema:"enum=linear|nearest"`
	// Format is the KTX2 compression format, one of project.TextureFormats: "rgba8", "bc1", "bc3", "bc7", "etc2", "etc2-rgba", "astc4x4" or "uastc".
	Format string `yaml:"format,omitempty" schema:"enum=rgba8|bc1|bc3|bc7|etc2|etc2-rgba|astc4x4|uastc"`
	// Mipmaps writes the whole mipmap chain down to 1x1 when true and only the full-size image when false.
	Mipmaps *bool `yaml:"mipmaps,omitempty"`
	// SRGB marks the texture sRGB and filters its mipmaps in linear light when true.
	SRGB *bool `yaml:"srgb,omitempty"`
	// MaxSize is the longest side in pixels, from 1 to MaxImageSize, the image is to be downscaled to before encoding; 0 keeps its size.
	MaxSize int `yaml:"maxSize,omitempty" schema:"minimum=0,maximum=16384"`
	// Targets maps an export platform name of project.Platforms, such as ios or web, to the settings that replace these on that platform.
	Targets map[string]ImageOverride `yaml:"targets,omitempty"`
	// Array cuts the image into a grid of equal cells that a texture target writes as the layers of one KTX2 2D texture array, for a shader to sample by layer index, MaxSize then bounding each cell; nil writes the whole image as one 2D texture.
	Array *TextureArray `yaml:"array,omitempty"`
	// Slice cuts a sprite sheet into frames on a grid before an atlas packs them; nil packs the image as one frame.
	Slice *Slice `yaml:"slice,omitempty"`
	// NineSlice sets the unscaled pixel insets around the edges of a nine-slice image (or each sliced cell), written to packed atlas meta.slices entries so sprite.LoadAtlas loads them into Atlas.Slices.
	NineSlice *NineSlice `yaml:"nineSlice,omitempty"`
	// Pivot sets the normalized pivot point(s) written to TexturePacker JSON when an atlas packs the image, as a default for every frame and optional per-cell overrides for a sliced sheet.
	Pivot *Pivot `yaml:"pivot,omitempty"`
	// Collision configures per-frame 2D collision shapes baked into packed atlas metadata when an atlas packs the image, as a default for every frame and optional per-cell overrides for a sliced sheet.
	Collision *Collision `yaml:"collision,omitempty"`
	// Points maps named image points (such as "muzzle" or "feet") to [x, y] pixel coordinates in the untrimmed frame, applied to an unsliced image and as defaults for every cell of a sliced sheet.
	Points map[string]Point2D `yaml:"points,omitempty"`
	// CellPoints overrides or adds named image points for individual 0-based cells of a sliced sprite sheet, in ascending cell index order.
	CellPoints []CellPoints `yaml:"cellPoints,omitempty"`
}

// NineSlice holds the unscaled edge insets of a nine-slice image in source image pixels.
// Opposite sides must not overlap (left + right < image width and top + bottom < image height).
type NineSlice struct {
	// Left is the unscaled left edge inset in source image pixels.
	Left int `yaml:"left,omitempty" schema:"minimum=0"`
	// Top is the unscaled top edge inset in source image pixels.
	Top int `yaml:"top,omitempty" schema:"minimum=0"`
	// Right is the unscaled right edge inset in source image pixels.
	Right int `yaml:"right,omitempty" schema:"minimum=0"`
	// Bottom is the unscaled bottom edge inset in source image pixels.
	Bottom int `yaml:"bottom,omitempty" schema:"minimum=0"`
}

func (n NineSlice) validate() error {
	for _, side := range []struct {
		name string
		val  int
	}{
		{"left", n.Left},
		{"top", n.Top},
		{"right", n.Right},
		{"bottom", n.Bottom},
	} {
		if side.val < 0 {
			return loaderr.Errorf(
				"image.nineSlice."+side.name,
				fmt.Sprintf("set image.nineSlice.%s to 0 or a positive integer", side.name),
				"importsettings: image: nineSlice: %s %d must not be negative", side.name, side.val,
			)
		}
	}
	if n.Left == 0 && n.Top == 0 && n.Right == 0 && n.Bottom == 0 {
		return loaderr.Errorf(
			"image.nineSlice",
			"set at least one of left, top, right, or bottom to a positive pixel count, or remove image.nineSlice",
			"importsettings: image: nineSlice: at least one inset must be positive",
		)
	}
	return nil
}

// ValidateBounds checks that n's insets are valid and do not overlap across bounds (left+right < width and top+bottom < height).
// Errors are *loaderr.Error values pointing at image.nineSlice so callers can locate them in the sidecar YAML with loaderr.Locate.
func (n NineSlice) ValidateBounds(bounds image.Rectangle) error {
	if err := n.validate(); err != nil {
		return err
	}
	w, h := bounds.Dx(), bounds.Dy()
	if w <= 0 || h <= 0 {
		return loaderr.Errorf(
			"image.nineSlice",
			"use a non-empty source image for image.nineSlice",
			"importsettings: image: nineSlice: image bounds %dx%d must be positive", w, h,
		)
	}
	if n.Left >= w || n.Right >= w-n.Left {
		return loaderr.Errorf(
			"image.nineSlice",
			fmt.Sprintf("reduce left (%d) and right (%d) so their sum is less than the image width %d", n.Left, n.Right, w),
			"importsettings: image: nineSlice: left (%d) + right (%d) = %d overlaps across %dpx width", n.Left, n.Right, uint64(n.Left)+uint64(n.Right), w,
		)
	}
	if n.Top >= h || n.Bottom >= h-n.Top {
		return loaderr.Errorf(
			"image.nineSlice",
			fmt.Sprintf("reduce top (%d) and bottom (%d) so their sum is less than the image height %d", n.Top, n.Bottom, h),
			"importsettings: image: nineSlice: top (%d) + bottom (%d) = %d overlaps across %dpx height", n.Top, n.Bottom, uint64(n.Top)+uint64(n.Bottom), h,
		)
	}
	return nil
}

// ImageOverride changes image import settings for one export platform. Each field left out keeps the image's setting.
type ImageOverride struct {
	// Filter replaces Image.Filter: "linear" or "nearest".
	Filter string `yaml:"filter,omitempty" schema:"enum=linear|nearest"`
	// Format replaces Image.Format, one of project.TextureFormats.
	Format string `yaml:"format,omitempty" schema:"enum=rgba8|bc1|bc3|bc7|etc2|etc2-rgba|astc4x4|uastc"`
	// MaxSize replaces Image.MaxSize.
	MaxSize int `yaml:"maxSize,omitempty" schema:"minimum=0,maximum=16384"`
	// Mipmaps replaces Image.Mipmaps.
	Mipmaps *bool `yaml:"mipmaps,omitempty"`
	// SRGB replaces Image.SRGB.
	SRGB *bool `yaml:"srgb,omitempty"`
}

// ForPlatform returns the effective texture import settings (Filter, Format, MaxSize, Mipmaps and SRGB) for platform, overlaying Targets[platform] on top of im's base fields. An empty or unmatched platform returns the base fields; a nil im returns the zero ImageOverride.
func (im *Image) ForPlatform(platform string) ImageOverride {
	if im == nil {
		return ImageOverride{}
	}
	out := ImageOverride{
		Filter:  im.Filter,
		Format:  im.Format,
		MaxSize: im.MaxSize,
		Mipmaps: im.Mipmaps,
		SRGB:    im.SRGB,
	}
	if platform != "" {
		if ov, ok := im.Targets[platform]; ok {
			if ov.Filter != "" {
				out.Filter = ov.Filter
			}
			if ov.Format != "" {
				out.Format = ov.Format
			}
			if ov.MaxSize != 0 {
				out.MaxSize = ov.MaxSize
			}
			if ov.Mipmaps != nil {
				out.Mipmaps = ov.Mipmaps
			}
			if ov.SRGB != nil {
				out.SRGB = ov.SRGB
			}
		}
	}
	return out
}

// MaxImageSize is the largest Image.MaxSize a sidecar may set.
const MaxImageSize = 16384

// TextureArray cuts an image into Columns x Rows cells of equal size, which become the layers of a texture array row by row from the top-left cell: the cell in column c of row r is layer r*Columns + c.
type TextureArray struct {
	// Columns is how many cells the image is cut into across; its width must divide by it.
	Columns int `yaml:"columns" schema:"required,minimum=1,maximum=2048"`
	// Rows is how many cells the image is cut into down; its height must divide by it.
	Rows int `yaml:"rows" schema:"required,minimum=1,maximum=2048"`
}

// MaxTextureArrayLayers is the most layers a TextureArray may cut an image into, the most a KTX2 texture array of package ktx2 holds.
const MaxTextureArrayLayers = 2048

func (a TextureArray) validate() error {
	if a.Columns <= 0 || a.Rows <= 0 {
		field := "image.array.columns"
		if a.Columns > 0 {
			field = "image.array.rows"
		}
		return loaderr.Errorf(field, "set both image.array.columns and image.array.rows to positive cell counts", "importsettings: image: array: columns %d and rows %d must be positive", a.Columns, a.Rows)
	}
	if a.Columns > MaxTextureArrayLayers || a.Rows > MaxTextureArrayLayers || a.Columns*a.Rows > MaxTextureArrayLayers {
		return loaderr.Errorf("image.array", fmt.Sprintf("cut the image into at most %d cells", MaxTextureArrayLayers), "importsettings: image: array: %d columns x %d rows is more than %d layers", a.Columns, a.Rows, MaxTextureArrayLayers)
	}
	return nil
}

// Layers cuts img into a's cells, layer 0 first. It returns an error pointing at image.array when a is invalid or img's width or height does not divide into a's columns or rows, and an error when img cannot be cut, as it can be when it has a SubImage method like every image the image package decodes.
func (a TextureArray) Layers(img image.Image) ([]image.Image, error) {
	if err := a.validate(); err != nil {
		return nil, err
	}
	b := img.Bounds()
	if b.Dx()%a.Columns != 0 || b.Dy()%a.Rows != 0 || b.Dx() < a.Columns || b.Dy() < a.Rows {
		return nil, loaderr.Errorf("image.array", fmt.Sprintf("use columns and rows that divide the %dx%d image evenly", b.Dx(), b.Dy()), "importsettings: image: array: a %dx%d image does not divide into %d columns and %d rows", b.Dx(), b.Dy(), a.Columns, a.Rows)
	}
	sub, ok := img.(interface {
		SubImage(image.Rectangle) image.Image
	})
	if !ok {
		return nil, fmt.Errorf("importsettings: image: array: cannot cut a %T image into layers", img)
	}
	cw, ch := b.Dx()/a.Columns, b.Dy()/a.Rows
	layers := make([]image.Image, 0, a.Columns*a.Rows)
	for r := range a.Rows {
		for c := range a.Columns {
			x, y := b.Min.X+c*cw, b.Min.Y+r*ch
			layers = append(layers, sub.SubImage(image.Rect(x, y, x+cw, y+ch)))
		}
	}
	return layers, nil
}

// PivotPoint is a normalized [x, y] pivot coordinate as fractions of the untrimmed frame's width and height: [0, 0] is the top-left corner, [0.5, 0.5] is the center, and [0.5, 1] is bottom-center.
type PivotPoint [2]float64

// UnmarshalYAML decodes a [x, y] sequence of two finite numbers into p.
func (p *PivotPoint) UnmarshalYAML(value *yaml.Node) error {
	if value.Kind != yaml.SequenceNode || len(value.Content) != 2 {
		return &loaderr.Error{
			Line:    value.Line,
			Column:  value.Column,
			Problem: "pivot must be a [x, y] sequence of 2 numbers",
			Fix:     "write pivot as a two-number flow list such as [0.5, 0.5]",
		}
	}
	for i, item := range value.Content {
		if item.Kind != yaml.ScalarNode || (item.ShortTag() != "!!int" && item.ShortTag() != "!!float") {
			return &loaderr.Error{
				Line:    item.Line,
				Column:  item.Column,
				Problem: fmt.Sprintf("pivot[%d] must be a number", i),
				Fix:     "set each pivot coordinate to a finite number such as 0.5",
			}
		}
		var v float64
		if err := item.Decode(&v); err != nil {
			return &loaderr.Error{
				Line:    item.Line,
				Column:  item.Column,
				Problem: fmt.Sprintf("pivot[%d]: %v", i, err),
				Fix:     "set each pivot coordinate to a finite number such as 0.5",
				Err:     err,
			}
		}
		if math.IsNaN(v) || math.IsInf(v, 0) {
			return &loaderr.Error{
				Line:    item.Line,
				Column:  item.Column,
				Problem: fmt.Sprintf("pivot[%d] must be a finite number", i),
				Fix:     "replace NaN or Inf with a finite number such as 0.5",
			}
		}
		if v == 0 {
			v = 0
		}
		p[i] = v
	}
	return nil
}

// MarshalYAML encodes p as a deterministic YAML flow sequence [x, y].
func (p PivotPoint) MarshalYAML() (any, error) {
	node := &yaml.Node{Kind: yaml.SequenceNode, Style: yaml.FlowStyle}
	for i, v := range p {
		if math.IsNaN(v) || math.IsInf(v, 0) {
			return nil, fmt.Errorf("pivot[%d] must be a finite number", i)
		}
		if v == 0 {
			v = 0
		}
		var elem yaml.Node
		if err := elem.Encode(v); err != nil {
			return nil, err
		}
		node.Content = append(node.Content, &elem)
	}
	return node, nil
}

// Pivot sets the normalized pivot points written into a packed atlas's TexturePacker frame metadata. Default applies to an unsliced image and to every cell of a sliced sheet without an entry in Cells.
type Pivot struct {
	// Default is the normalized [x, y] pivot applied to an unsliced image and to every cell of a sliced sheet not listed in Cells.
	Default *PivotPoint `yaml:"default,omitempty" schema:"minItems=2"`
	// Cells overrides the normalized [x, y] pivot for individual 0-based cells of a sliced sprite sheet, in ascending cell index order.
	Cells []CellPivot `yaml:"cells,omitempty"`
}

// CellPivot overrides the normalized pivot for one 0-based cell of a sliced sprite sheet.
type CellPivot struct {
	// Cell is the 0-based cell index (row by row from the top left), matching the frame suffix _<cell>.
	Cell int `yaml:"cell" schema:"required,minimum=0"`
	// Pivot is the normalized [x, y] pivot for this cell.
	Pivot PivotPoint `yaml:"pivot" schema:"required,minItems=2"`
}

// UnmarshalYAML decodes a CellPivot mapping, requiring both cell and pivot keys and refusing unknown or repeated keys.
func (c *CellPivot) UnmarshalYAML(value *yaml.Node) error {
	if value.Kind != yaml.MappingNode {
		return &loaderr.Error{
			Line:    value.Line,
			Column:  value.Column,
			Problem: "cell pivot must be a mapping with cell and pivot",
			Fix:     "write each cell pivot entry as a mapping with cell and pivot fields",
		}
	}
	var hasCell, hasPivot bool
	for i := 0; i+1 < len(value.Content); i += 2 {
		k, v := value.Content[i], value.Content[i+1]
		switch k.Value {
		case "cell":
			if hasCell {
				return &loaderr.Error{
					Line:    k.Line,
					Column:  k.Column,
					Field:   "cell",
					Problem: "duplicate field \"cell\" in cell pivot",
					Fix:     "remove the duplicate cell key",
				}
			}
			if v.Kind != yaml.ScalarNode || v.ShortTag() != "!!int" {
				return &loaderr.Error{
					Line:    v.Line,
					Column:  v.Column,
					Field:   "cell",
					Problem: "cell must be an integer",
					Fix:     "set cell to a non-negative integer index such as 0",
				}
			}
			if err := v.Decode(&c.Cell); err != nil {
				return &loaderr.Error{
					Line:    v.Line,
					Column:  v.Column,
					Field:   "cell",
					Problem: fmt.Sprintf("cell: %v", err),
					Fix:     "set cell to a non-negative integer index such as 0",
					Err:     err,
				}
			}
			hasCell = true
		case "pivot":
			if hasPivot {
				return &loaderr.Error{
					Line:    k.Line,
					Column:  k.Column,
					Field:   "pivot",
					Problem: "duplicate field \"pivot\" in cell pivot",
					Fix:     "remove the duplicate pivot key",
				}
			}
			if err := v.Decode(&c.Pivot); err != nil {
				if le, ok := loaderr.As(err); ok {
					return le
				}
				return &loaderr.Error{
					Line:    v.Line,
					Column:  v.Column,
					Field:   "pivot",
					Problem: fmt.Sprintf("pivot: %v", err),
					Fix:     "write pivot as a two-number sequence [x, y]",
					Err:     err,
				}
			}
			hasPivot = true
		default:
			return &loaderr.Error{
				Line:    k.Line,
				Column:  k.Column,
				Field:   k.Value,
				Problem: fmt.Sprintf("field %s not found in type importsettings.CellPivot", k.Value),
				Fix:     "remove the unknown key; cell pivot entries accept only cell and pivot",
			}
		}
	}
	if !hasCell {
		return &loaderr.Error{
			Line:    value.Line,
			Column:  value.Column,
			Field:   "cell",
			Problem: "cell is required in cell pivot",
			Fix:     "add cell: <index> to the cell pivot entry",
		}
	}
	if !hasPivot {
		return &loaderr.Error{
			Line:    value.Line,
			Column:  value.Column,
			Field:   "pivot",
			Problem: "pivot is required in cell pivot",
			Fix:     "add pivot: [x, y] to the cell pivot entry",
		}
	}
	return nil
}

// ForImage returns the pivot for an unsliced image, or false when no default pivot is set.
func (p *Pivot) ForImage() (PivotPoint, bool) {
	if p == nil || p.Default == nil {
		return PivotPoint{}, false
	}
	return *p.Default, true
}

// ForCell returns the effective pivot for the 0-based sliced cell, preferring an explicit override in Cells and falling back to Default, or false when neither is set.
func (p *Pivot) ForCell(cell int) (PivotPoint, bool) {
	if p == nil {
		return PivotPoint{}, false
	}
	for _, c := range p.Cells {
		if c.Cell == cell {
			return c.Pivot, true
		}
	}
	if p.Default != nil {
		return *p.Default, true
	}
	return PivotPoint{}, false
}

// Slice is the grid a sprite sheet is cut into, in pixels. Its cells are taken row by row from the top left, and frame i of the image name.png is packed as name_i.png.
type Slice struct {
	// Width and Height are each cell's size; both must be positive.
	Width  int `yaml:"width" schema:"required,minimum=1"`
	Height int `yaml:"height" schema:"required,minimum=1"`
	// Margin is the gap between the image's top and left edges and the first row and column of cells.
	Margin int `yaml:"margin,omitempty" schema:"minimum=0"`
	// Spacing is the gap between neighboring cells.
	Spacing int `yaml:"spacing,omitempty" schema:"minimum=0"`
	// Count is how many cells are frames, counted from the first; 0 takes every cell that fits.
	Count int `yaml:"count,omitempty" schema:"minimum=0"`
}

// MaxSliceCells is the maximum number of cell rectangles [Slice.Cells] will
// materialize for one sprite sheet to prevent excessive memory allocation.
const MaxSliceCells = 65536

// GridCounts validates s against bounds and returns the resulting cell count,
// column count, and row count without allocating cell rectangles. It fails when
// s is invalid, when no cell fits, when the grid cell count overflows int, or
// when Count exceeds the cells that fit.
func (s Slice) GridCounts(bounds image.Rectangle) (count, cols, rows int, err error) {
	if s.Width <= 0 || s.Height <= 0 {
		return 0, 0, 0, fmt.Errorf("slice: width %d and height %d must be positive", s.Width, s.Height)
	}
	if s.Margin < 0 || s.Spacing < 0 || s.Count < 0 {
		return 0, 0, 0, fmt.Errorf("slice: margin %d, spacing %d and count %d must not be negative", s.Margin, s.Spacing, s.Count)
	}
	cols = cellsAlong(bounds.Dx(), s.Width, s.Margin, s.Spacing)
	rows = cellsAlong(bounds.Dy(), s.Height, s.Margin, s.Spacing)
	if cols == 0 || rows == 0 {
		return 0, 0, 0, fmt.Errorf("no %dx%d cell fits the %dx%d image after a margin of %d", s.Width, s.Height, bounds.Dx(), bounds.Dy(), s.Margin)
	}
	if int64(cols) > int64(math.MaxInt)/int64(rows) {
		if s.Count > 0 {
			return s.Count, cols, rows, nil
		}
		return 0, cols, rows, fmt.Errorf("slice grid %dx%d exceeds supported cell count", cols, rows)
	}
	n := cols * rows
	if s.Count > n {
		return 0, cols, rows, fmt.Errorf("slice count %d is more than the %d cells that fit the %dx%d image", s.Count, n, bounds.Dx(), bounds.Dy())
	}
	if s.Count > 0 {
		n = s.Count
	}
	return n, cols, rows, nil
}

// CellRect computes the pixel rectangle for 0-based cell in a grid with cols
// columns across bounds without allocating a full slice of rectangles.
func (s Slice) CellRect(bounds image.Rectangle, cols, cell int) (image.Rectangle, bool) {
	if cols <= 0 || cell < 0 || s.Width <= 0 || s.Height <= 0 || s.Margin < 0 || s.Spacing < 0 {
		return image.Rectangle{}, false
	}
	col := cell % cols
	row := cell / cols
	var dx, dy int
	if col > 0 {
		if s.Spacing > math.MaxInt-s.Width {
			return image.Rectangle{}, false
		}
		strideX := s.Width + s.Spacing
		if int64(col) > int64(math.MaxInt)/int64(strideX) {
			return image.Rectangle{}, false
		}
		dx = col * strideX
	}
	if row > 0 {
		if s.Spacing > math.MaxInt-s.Height {
			return image.Rectangle{}, false
		}
		strideY := s.Height + s.Spacing
		if int64(row) > int64(math.MaxInt)/int64(strideY) {
			return image.Rectangle{}, false
		}
		dy = row * strideY
	}
	x := bounds.Min.X + s.Margin + dx
	y := bounds.Min.Y + s.Margin + dy
	return image.Rect(x, y, x+s.Width, y+s.Height), true
}

// Cells returns the pixel rectangles of every cell s cuts from an image with bounds, row by row from the top left, along with the grid's column and row counts. It fails when s is invalid, when no cell fits, when Count exceeds the cells that fit, or when the resulting cell count exceeds [MaxSliceCells].
func (s Slice) Cells(bounds image.Rectangle) (rects []image.Rectangle, cols, rows int, err error) {
	n, cols, rows, err := s.GridCounts(bounds)
	if err != nil {
		return nil, cols, rows, err
	}
	if n > MaxSliceCells {
		return nil, cols, rows, fmt.Errorf("slice produces %d cells, exceeding maximum %d", n, MaxSliceCells)
	}
	rects = make([]image.Rectangle, n)
	for i := range n {
		r, ok := s.CellRect(bounds, cols, i)
		if !ok {
			return nil, cols, rows, fmt.Errorf("slice cell %d coordinates overflow", i)
		}
		rects[i] = r
	}
	return rects, cols, rows, nil
}

// cellsAlong returns how many cells of size cell, spaced spacing apart, fit along size after margin, as Tiled counts a tileset image's columns.
func cellsAlong(size, cell, margin, spacing int) int {
	if size <= 0 || cell <= 0 || margin < 0 || spacing < 0 || margin >= size {
		return 0
	}
	rem := size - margin
	if rem < cell {
		return 0
	}
	if spacing > math.MaxInt-cell {
		return 1
	}
	return (rem-cell)/(cell+spacing) + 1
}

// Audio holds how a sound is converted by an audio target. Each field left out keeps the target's setting in game.yaml.
type Audio struct {
	// Format is the output format: "wav", "aac" or "mp3".
	Format string `yaml:"format,omitempty" schema:"enum=wav|aac|mp3"`
	// Rate is the output sample rate in Hz.
	Rate int `yaml:"rate,omitempty" schema:"minimum=0"`
	// Channels is 1 for mono or 2 for stereo.
	Channels int `yaml:"channels,omitempty" schema:"minimum=0,maximum=2"`
	// PeakDB normalizes the peak to this level in dBFS; it may not be set with RMSDB. Setting either replaces the target's normalization.
	PeakDB *float64 `yaml:"peakDB,omitempty"`
	// RMSDB normalizes the loudness to this level in dBFS with soft clipping; it may not be set with PeakDB.
	RMSDB *float64 `yaml:"rmsDB,omitempty"`
	// Bitrate is the AAC or MP3 bitrate in kbps.
	Bitrate int `yaml:"bitrate,omitempty" schema:"minimum=0"`
	// Loop is the region a player repeats, written into a WAV output's smpl chunk; AAC and MP3 carry no loop points, so a sound with a loop must be converted to WAV.
	Loop *Loop `yaml:"loop,omitempty"`
}

// Loop is a region of a sound in sample frames of the source file, from Start up to, but not including, End. A target that resamples the sound scales it to the new rate.
type Loop struct {
	// Start is the first frame of the loop.
	Start int `yaml:"start" schema:"minimum=0"`
	// End is the frame after the loop's last one; 0 is the end of the sound.
	End int `yaml:"end,omitempty" schema:"minimum=0"`
}

// Font holds how a font target bakes a TrueType or OpenType font into an AngelCode BMFont. Each field left out keeps the target's setting in game.yaml.
type Font struct {
	// Size is the font size in pixels the glyphs are drawn at; 0 keeps the target's.
	Size int `yaml:"size,omitempty" schema:"minimum=0,maximum=2048"`
	// Chars are the characters baked into the font, each once, in any order, such as " 0123456789"; empty keeps the target's.
	Chars string `yaml:"chars,omitempty"`
	// CharsFrom lists slash-separated project-relative source files whose text characters are collected and merged into the baked set; empty keeps the target's.
	CharsFrom []string `yaml:"charsFrom,omitempty"`
	// CharsFile is a slash-separated project-relative UTF-8 plain-text file whose characters are merged into the baked set; empty keeps the target's.
	CharsFile string `yaml:"charsFile,omitempty"`
	// Padding is the transparent gap around each glyph on the font's pages, in pixels.
	Padding *int `yaml:"padding,omitempty" schema:"minimum=0"`
}

// ModelLOD describes one level of detail of a glTF model (Model.LODs), ordered from finest (LOD 0) to coarsest.
type ModelLOD struct {
	// Model optionally names a separate glTF or GLB model file (slash-separated path from the project root) providing this level's geometry; empty uses this model file. Cannot be combined with Ratio.
	Model string `yaml:"model,omitempty"`
	// Node optionally names a node inside the model (this file, or Model when set) providing this level's geometry; cannot be combined with Mesh or Ratio.
	Node string `yaml:"node,omitempty"`
	// Mesh optionally names a mesh inside the model (this file, or Model when set) providing this level's geometry; cannot be combined with Node or Ratio.
	Mesh string `yaml:"mesh,omitempty"`
	// Ratio optionally generates this level's geometry by simplifying LOD 0 to this target triangle fraction in (0, 1); it cannot be set on LOD 0 or combined with Model, Node or Mesh, and must strictly decrease across generated levels.
	Ratio *float32 `yaml:"ratio,omitempty" schema:"exclusiveMinimum=0,exclusiveMaximum=1"`
	// MaxError optionally bounds the object-space geometric error of mesh simplification when Ratio is set; 0 means no limit.
	MaxError float32 `yaml:"maxError,omitempty" schema:"minimum=0"`
	// MinScreenRatio is the minimum projected viewport-height fraction in [0, 1] at which this level is drawn (render3d.LODLevel.MinScreenRatio). Levels must strictly decrease in MinScreenRatio; 0 marks an unbounded coarsest fallback.
	MinScreenRatio float32 `yaml:"minScreenRatio,omitempty" schema:"minimum=0,maximum=1"`
	// MaxDistance is an optional maximum camera distance in world units at which this level is drawn (render3d.LODLevel.MaxDistance); 0 disables distance-based switching for this level.
	MaxDistance float32 `yaml:"maxDistance,omitempty" schema:"minimum=0"`
}

// Model holds how a model target packs a glTF model into one GLB file and how scenemodel builds its levels of detail. Each field left out keeps the target's setting in game.yaml.
type Model struct {
	// Scale multiplies the size of every scene of the model, such as 0.01 for a model exported in centimeters; 0 keeps the target's.
	Scale float64 `yaml:"scale,omitempty" schema:"minimum=0"`
	// Animations keeps the model's animations when true and leaves them out of the GLB when false.
	Animations *bool `yaml:"animations,omitempty"`
	// TextureFormat, when set (one of project.ModelTextureFormats, such as "uastc"), converts the model's PNG and JPEG textures into KTX2 containers using KHR_texture_basisu while packing the GLB; empty keeps the target's setting.
	TextureFormat string `yaml:"textureFormat,omitempty" schema:"enum=uastc"`
	// LODs declares the model's levels of detail from finest (index 0) to coarsest, with screen-ratio (and optional distance) thresholds. When omitted, scenemodel.Build pairs glTF nodes following the _LOD1, _LOD2 naming convention with default screen-ratio thresholds.
	LODs []ModelLOD `yaml:"lods,omitempty"`
	// LODHysteresis is the optional relative deadband in [0, 0.5] used by render3d.Queue to prevent LOD popping near thresholds.
	LODHysteresis float32 `yaml:"lodHysteresis,omitempty" schema:"minimum=0,maximum=0.5"`
	// FPS is the frame rate that ModelSlice.Start and End count frames at and that game assets resamples animation keyframes at when positive; 0 leaves it unset.
	FPS float32 `yaml:"fps,omitempty" schema:"minimum=0"`
	// Clips renames, sets the loop mode of, or slices the model's animations, each naming its source animation once.
	Clips []ModelClip `yaml:"clips,omitempty"`
	// Materials maps a glTF material name to the slash-separated path, relative to the project root, of the material file that replaces it: scenemodel draws every primitive using a material of that name with the file's material, unless the scene object's own material replaces them all, and fails the build when no material of the model has the name.
	Materials map[string]string `yaml:"materials,omitempty"`
	// SkipNodes names the glTF nodes to leave out, each once.
	SkipNodes []string `yaml:"skipNodes,omitempty"`
}

// ModelClip describes a named source animation and optional frame slices.
type ModelClip struct {
	// From names the source animation in the glTF file.
	From string `yaml:"from"`
	// Name renames the animation; empty keeps From. A clip with Slices produces the slices' clips instead and may not set Name or Loop.
	Name string `yaml:"name,omitempty"`
	// Loop sets whether the clip loops; nil keeps the player's default.
	Loop *bool `yaml:"loop,omitempty"`
	// Slices cuts the source animation into clips by frame range, in ascending, non-overlapping order.
	Slices []ModelSlice `yaml:"slices,omitempty"`
}

// ModelSlice cuts a named clip from the frames Start to End (both included) of a source animation, looping when Loop is true.
type ModelSlice struct {
	// Name names the clip the slice produces.
	Name string `yaml:"name"`
	// Start is the first frame of the slice, 0 or more.
	Start int `yaml:"start"`
	// End is the last frame of the slice, after Start.
	End int `yaml:"end"`
	// Loop sets whether the slice loops; nil keeps the player's default.
	Loop *bool `yaml:"loop,omitempty"`
}

// Sections returns the names of the import sections f holds, of "image", "audio", "font", "model", and "plugin" in that order; Validate allows at most one.
func (f *File) Sections() []string {
	var names []string
	for _, s := range []struct {
		name string
		set  bool
	}{
		{"image", f.Image != nil},
		{"audio", f.Audio != nil},
		{"font", f.Font != nil},
		{"model", f.Model != nil},
		{"plugin", f.Plugin != nil},
	} {
		if s.set {
			names = append(names, s.name)
		}
	}
	return names
}

// Parse decodes a sidecar and validates it.
func Parse(data []byte) (*File, error) {
	if len(bytes.TrimSpace(data)) == 0 {
		return nil, loaderr.Locate(loaderr.Errorf("", fmt.Sprintf("add an import sidecar starting with version: %d (or %d for plugin importers) and at least one section", MinVersion, CurrentVersion), "importsettings: empty sidecar"), "", data, "")
	}
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	var f File
	if err := dec.Decode(&f); err != nil {
		return nil, loaderr.Locate(fmt.Errorf("importsettings: decode: %w", err), "", data, "check the YAML syntax and field names in the import sidecar")
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		if err == nil {
			return nil, loaderr.Locate(loaderr.Errorf("", "keep a single YAML document in the import sidecar and remove any --- separator", "importsettings: unexpected trailing YAML document"), "", data, "")
		}
		return nil, loaderr.Locate(fmt.Errorf("importsettings: decode: %w", err), "", data, "remove trailing YAML content after the import sidecar")
	}
	if err := f.Validate(); err != nil {
		return nil, loaderr.Locate(err, "", data, "")
	}
	if f.Image != nil {
		f.Image.normalize()
	}
	if f.Audio != nil {
		f.Audio.normalize()
	}
	if f.Font != nil {
		f.Font.normalize()
	}
	if f.Model != nil {
		f.Model.normalize()
	}
	if f.Plugin != nil {
		f.Plugin.normalize()
	}
	return &f, nil
}

// Encode validates f and writes it as deterministic 2-space YAML, starting with SchemaCommentFor(f.Version), that Parse reads back unchanged.
func Encode(f *File) ([]byte, error) {
	if err := f.Validate(); err != nil {
		return nil, err
	}
	if f.Image != nil && (f.Image.Pivot != nil || f.Image.Collision != nil || len(f.Image.Points) > 0 || len(f.Image.CellPoints) > 0) {
		c, im := *f, *f.Image
		if f.Image.Pivot != nil {
			pv := *f.Image.Pivot
			if pv.Default != nil {
				d := *pv.Default
				pv.Default = &d
			}
			if len(pv.Cells) > 0 {
				pv.Cells = slices.Clone(pv.Cells)
			}
			im.Pivot = &pv
		}
		if f.Image.Collision != nil {
			im.Collision = cloneCollision(f.Image.Collision)
		}
		if len(f.Image.Points) > 0 {
			im.Points = maps.Clone(f.Image.Points)
		}
		if len(f.Image.CellPoints) > 0 {
			im.CellPoints = cloneCellPoints(f.Image.CellPoints)
		}
		im.normalize()
		c.Image = &im
		f = &c
	}
	if f.Audio != nil {
		c, au := *f, *f.Audio
		au.normalize()
		c.Audio = &au
		f = &c
	}
	if f.Font != nil {
		c, fo := *f, *f.Font
		fo.CharsFrom = slices.Clone(fo.CharsFrom)
		fo.normalize()
		c.Font = &fo
		f = &c
	}
	if f.Model != nil {
		c, m := *f, *f.Model
		m.LODs = slices.Clone(m.LODs)
		m.normalize()
		c.Model = &m
		f = &c
	}
	if f.Plugin != nil {
		c, p := *f, *f.Plugin
		p.Settings = encodePluginSettings(p.Settings)
		c.Plugin = &p
		f = &c
	}
	var buf bytes.Buffer
	buf.WriteString(SchemaCommentFor(f.Version) + "\n")
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(f); err != nil {
		_ = enc.Close()
		return nil, fmt.Errorf("importsettings: encode: %w", err)
	}
	if err := enc.Close(); err != nil {
		return nil, fmt.Errorf("importsettings: encode: %w", err)
	}
	return buf.Bytes(), nil
}

// Validate checks f: the version, at least one section and at most one of image, audio, font, model, and plugin, known formats and filters, values in range, and a credit with an author and a valid SPDX license expression.
func (f *File) Validate() error {
	if f == nil {
		return loaderr.Errorf("", "pass a non-nil *importsettings.File to Validate", "importsettings: nil sidecar")
	}
	if f.Version < MinVersion || f.Version > CurrentVersion {
		return loaderr.Errorf("version", fmt.Sprintf("set version: %d (or %d for plugin importers) at the top of the import sidecar", MinVersion, CurrentVersion), "importsettings: version %d is not supported; want %d or %d", f.Version, MinVersion, CurrentVersion)
	}
	if f.Plugin != nil && f.Version < CurrentVersion {
		return loaderr.Errorf("plugin", fmt.Sprintf("set version: %d at the top of the import sidecar to use the plugin section", CurrentVersion), "importsettings: plugin section requires version %d (got %d)", CurrentVersion, f.Version)
	}
	if f.Credit != nil {
		if err := f.Credit.validate(); err != nil {
			return err
		}
	}
	switch sections := f.Sections(); {
	case len(sections) == 0:
		if f.Credit == nil {
			return loaderr.Errorf("", "add an image, audio, font, model, plugin, or credit section to the sidecar", "importsettings: a sidecar needs an image, an audio, a font, a model, a plugin or a credit section")
		}
	case len(sections) > 1:
		return loaderr.Errorf(sections[1], fmt.Sprintf("keep only one import section (image, audio, font, model, or plugin) per sidecar and remove %s", sections[1]), "importsettings: a sidecar holds one of the image, audio, font, model and plugin sections, not %s", strings.Join(sections, " and "))
	case f.Image != nil:
		if err := f.Image.validate(); err != nil {
			return err
		}
	case f.Audio != nil:
		if err := f.Audio.validate(); err != nil {
			return err
		}
	case f.Font != nil:
		if err := f.Font.validate(); err != nil {
			return err
		}
	case f.Model != nil:
		if err := f.Model.validate(); err != nil {
			return err
		}
	default:
		if err := f.Plugin.validate(); err != nil {
			return err
		}
	}
	return nil
}

func (im *Image) validate() error {
	if im.Filter != "" && !slices.Contains(Filters, im.Filter) {
		return loaderr.Errorf("image.filter", fmt.Sprintf("set image.filter to %s", strings.Join(Filters, " or ")), "importsettings: image: filter %q must be %s", im.Filter, strings.Join(Filters, " or "))
	}
	if im.Format != "" && !slices.Contains(assetformat.TextureFormats, im.Format) {
		return loaderr.Errorf("image.format", fmt.Sprintf("set image.format to one of %s", strings.Join(assetformat.TextureFormats, ", ")), "importsettings: image: format %q must be %s", im.Format, strings.Join(assetformat.TextureFormats, ", "))
	}
	if err := validateMaxSize("image.maxSize", im.MaxSize); err != nil {
		return err
	}
	for _, platform := range slices.Sorted(maps.Keys(im.Targets)) {
		o, field := im.Targets[platform], "image.targets."+platform
		if !slices.Contains(assetformat.Platforms, platform) {
			return loaderr.Errorf(field, "key image.targets by an export platform: "+strings.Join(assetformat.Platforms, ", "), "importsettings: image: targets: platform %q is not one of %s", platform, strings.Join(assetformat.Platforms, ", "))
		}
		if o.Filter != "" && !slices.Contains(Filters, o.Filter) {
			return loaderr.Errorf(field+".filter", fmt.Sprintf("set filter to %s", strings.Join(Filters, " or ")), "importsettings: image: targets: %s: filter %q must be %s", platform, o.Filter, strings.Join(Filters, " or "))
		}
		if o.Format != "" && !slices.Contains(assetformat.TextureFormats, o.Format) {
			return loaderr.Errorf(field+".format", fmt.Sprintf("set format to one of %s", strings.Join(assetformat.TextureFormats, ", ")), "importsettings: image: targets: %s: format %q must be %s", platform, o.Format, strings.Join(assetformat.TextureFormats, ", "))
		}
		if err := validateMaxSize(field+".maxSize", o.MaxSize); err != nil {
			return err
		}
	}
	if a := im.Array; a != nil {
		if err := a.validate(); err != nil {
			return err
		}
	}
	if s := im.Slice; s != nil {
		if s.Width <= 0 || s.Height <= 0 {
			field := "image.slice.width"
			if s.Width > 0 {
				field = "image.slice.height"
			}
			return loaderr.Errorf(field, "set both image.slice.width and image.slice.height to positive pixel counts", "importsettings: image: slice: width %d and height %d must be positive", s.Width, s.Height)
		}
		for _, v := range []struct {
			name string
			n    int
		}{{"margin", s.Margin}, {"spacing", s.Spacing}, {"count", s.Count}} {
			if v.n < 0 {
				return loaderr.Errorf("image.slice."+v.name, fmt.Sprintf("set image.slice.%s to 0 or a positive integer", v.name), "importsettings: image: slice: %s %d must not be negative", v.name, v.n)
			}
		}
	}
	if ns := im.NineSlice; ns != nil {
		if err := ns.validate(); err != nil {
			return err
		}
		if im.Slice != nil {
			if err := ns.ValidateBounds(image.Rect(0, 0, im.Slice.Width, im.Slice.Height)); err != nil {
				return err
			}
		}
	}
	if p := im.Pivot; p != nil {
		if p.Default == nil && len(p.Cells) == 0 {
			return loaderr.Errorf("image.pivot", "set image.pivot.default or at least one entry in image.pivot.cells", "importsettings: image: pivot: must set default or at least one cell")
		}
		if p.Default != nil {
			if err := validatePivotPoint("image.pivot.default", "default", *p.Default); err != nil {
				return err
			}
		}
		if len(p.Cells) > 0 && im.Slice == nil {
			return loaderr.Errorf("image.pivot.cells", "add an image.slice grid or remove image.pivot.cells", "importsettings: image: pivot: cells require image.slice")
		}
		for i, c := range p.Cells {
			cPath := fmt.Sprintf("image.pivot.cells[%d]", i)
			if c.Cell < 0 {
				return loaderr.Errorf(cPath+".cell", "set cell to a non-negative integer index", "importsettings: image: pivot: cell %d must not be negative", c.Cell)
			}
			if i > 0 {
				prev := p.Cells[i-1].Cell
				if c.Cell == prev {
					return loaderr.Errorf(cPath+".cell", "remove the duplicate cell pivot entry", "importsettings: image: pivot: duplicate cell %d", c.Cell)
				}
				if c.Cell < prev {
					return loaderr.Errorf(cPath+".cell", "sort image.pivot.cells in ascending cell index order", "importsettings: image: pivot: cells must be in ascending cell order (%d before %d)", prev, c.Cell)
				}
			}
			if im.Slice != nil && im.Slice.Count > 0 && c.Cell >= im.Slice.Count {
				return loaderr.Errorf(cPath+".cell", fmt.Sprintf("set cell to an index less than image.slice.count (%d)", im.Slice.Count), "importsettings: image: pivot: cell %d is out of range for slice count %d", c.Cell, im.Slice.Count)
			}
			if err := validatePivotPoint(cPath+".pivot", fmt.Sprintf("cell %d", c.Cell), c.Pivot); err != nil {
				return err
			}
		}
	}
	if col := im.Collision; col != nil {
		if col.Mode == "" && len(col.Cells) == 0 {
			return loaderr.Errorf("image.collision", "set image.collision.mode or add at least one image.collision.cells entry", "importsettings: image: collision: must set mode or at least one cell")
		}
		if col.Mode == "" {
			if col.Tolerance != 0 || col.MaxVertices != 0 || len(col.Points) > 0 {
				return loaderr.Errorf("image.collision.mode", "set image.collision.mode when specifying tolerance, maxVertices, or points", "importsettings: image: collision: tolerance, maxVertices and points require mode")
			}
		} else {
			if err := validateCollisionSpec("default", col.Mode, col.Tolerance, col.MaxVertices, col.Points); err != nil {
				return err
			}
		}
		if len(col.Cells) > 0 && im.Slice == nil {
			return loaderr.Errorf("image.collision.cells", "add an image.slice grid or remove image.collision.cells", "importsettings: image: collision: cells require image.slice")
		}
		for i, c := range col.Cells {
			cPath := fmt.Sprintf("image.collision.cells[%d]", i)
			if c.Cell < 0 {
				return loaderr.Errorf(cPath+".cell", "set cell to a non-negative integer index", "importsettings: image: collision: cell %d must not be negative", c.Cell)
			}
			if i > 0 {
				prev := col.Cells[i-1].Cell
				if c.Cell == prev {
					return loaderr.Errorf(cPath+".cell", "remove the duplicate cell collision entry", "importsettings: image: collision: duplicate cell %d", c.Cell)
				}
				if c.Cell < prev {
					return loaderr.Errorf(cPath+".cell", "sort image.collision.cells in ascending cell index order", "importsettings: image: collision: cells must be in ascending cell order (%d before %d)", prev, c.Cell)
				}
			}
			if im.Slice != nil && im.Slice.Count > 0 && c.Cell >= im.Slice.Count {
				return loaderr.Errorf(cPath+".cell", fmt.Sprintf("set cell to an index less than image.slice.count (%d)", im.Slice.Count), "importsettings: image: collision: cell %d is out of range for slice count %d", c.Cell, im.Slice.Count)
			}
			if err := validateCollisionSpec(fmt.Sprintf("cell %d", c.Cell), c.Mode, c.Tolerance, c.MaxVertices, c.Points); err != nil {
				return err
			}
		}
	}
	if len(im.Points) > 0 {
		if err := validatePointMap("points", im.Points); err != nil {
			return err
		}
	}
	if len(im.CellPoints) > 0 {
		if im.Slice == nil {
			return loaderr.Errorf("image.cellPoints", "add an image.slice grid or remove image.cellPoints", "importsettings: image: cellPoints: require image.slice")
		}
		for i, cp := range im.CellPoints {
			cpPath := fmt.Sprintf("image.cellPoints[%d]", i)
			if cp.Cell < 0 {
				return loaderr.Errorf(cpPath+".cell", "set cell to a non-negative integer index", "importsettings: image: cellPoints: cell %d must not be negative", cp.Cell)
			}
			if i > 0 {
				prev := im.CellPoints[i-1].Cell
				if cp.Cell == prev {
					return loaderr.Errorf(cpPath+".cell", "remove the duplicate cellPoints entry", "importsettings: image: cellPoints: duplicate cell %d", cp.Cell)
				}
				if cp.Cell < prev {
					return loaderr.Errorf(cpPath+".cell", "sort image.cellPoints in ascending cell index order", "importsettings: image: cellPoints: cells must be in ascending cell order (%d before %d)", prev, cp.Cell)
				}
			}
			if im.Slice != nil && im.Slice.Count > 0 && cp.Cell >= im.Slice.Count {
				return loaderr.Errorf(cpPath+".cell", fmt.Sprintf("set cell to an index less than image.slice.count (%d)", im.Slice.Count), "importsettings: image: cellPoints: cell %d is out of range for slice count %d", cp.Cell, im.Slice.Count)
			}
			if len(cp.Points) == 0 {
				return loaderr.Errorf(cpPath+".points", "add at least one named point or remove the empty cellPoints entry", "importsettings: image: cellPoints: cell %d must define at least one point", cp.Cell)
			}
			if err := validatePointMap(fmt.Sprintf("cellPoints[%d]", cp.Cell), cp.Points); err != nil {
				return err
			}
		}
	}
	return nil
}

func validateMaxSize(field string, n int) error {
	if n < 0 || n > MaxImageSize {
		return loaderr.Errorf(field, fmt.Sprintf("set maxSize to 0 (keep the size) or a pixel count from 1 to %d", MaxImageSize), "importsettings: image: %s %d is out of range [0, %d]", field, n, MaxImageSize)
	}
	return nil
}

func validatePivotPoint(field, label string, pt PivotPoint) error {
	for i, v := range pt {
		if math.IsNaN(v) || math.IsInf(v, 0) {
			return loaderr.Errorf(fmt.Sprintf("%s[%d]", field, i), "replace NaN or Inf with a finite pivot coordinate such as 0.5", "importsettings: image: pivot: %s[%d] must be a finite number", label, i)
		}
	}
	return nil
}

// normalize replaces negative zero coordinates with zero so Encode writes the same bytes Parse reads back.
func (im *Image) normalize() {
	if im.Pivot != nil {
		if im.Pivot.Default != nil {
			d := *im.Pivot.Default
			if d[0] == 0 {
				d[0] = 0
			}
			if d[1] == 0 {
				d[1] = 0
			}
			im.Pivot.Default = &d
		}
		for i := range im.Pivot.Cells {
			if im.Pivot.Cells[i].Pivot[0] == 0 {
				im.Pivot.Cells[i].Pivot[0] = 0
			}
			if im.Pivot.Cells[i].Pivot[1] == 0 {
				im.Pivot.Cells[i].Pivot[1] = 0
			}
		}
	}
	if im.Collision != nil {
		for i := range im.Collision.Points {
			normalizePoint2D(&im.Collision.Points[i])
		}
		for i := range im.Collision.Cells {
			for j := range im.Collision.Cells[i].Points {
				normalizePoint2D(&im.Collision.Cells[i].Points[j])
			}
		}
	}
	for k, pt := range im.Points {
		normalizePoint2D(&pt)
		im.Points[k] = pt
	}
	for i := range im.CellPoints {
		for k, pt := range im.CellPoints[i].Points {
			normalizePoint2D(&pt)
			im.CellPoints[i].Points[k] = pt
		}
	}
}

func (fo *Font) normalize() {
	if len(fo.CharsFrom) == 0 {
		fo.CharsFrom = nil
	}
}

func (fo *Font) validate() error {
	if err := assetformat.ValidateFontSize(fo.Size); err != nil {
		return loaderr.Errorf("font.size", "set font.size to 0 (inherit target) or an integer in [1, 2048]", "importsettings: font: %w", err)
	}
	if fo.Padding != nil && *fo.Padding < 0 {
		return loaderr.Errorf("font.padding", "set font.padding to 0 or a positive integer", "importsettings: font: padding %d must not be negative", *fo.Padding)
	}
	if err := assetformat.ValidateFontChars(fo.Chars); err != nil {
		return loaderr.Errorf("font.chars", "remove duplicate or invalid characters from font.chars", "importsettings: font: %w", err)
	}
	if err := assetformat.ValidateFontCharsFrom(fo.CharsFrom); err != nil {
		return loaderr.Errorf("font.charsFrom", "set each font.charsFrom entry to a unique slash-separated relative file path inside the project", "importsettings: font: %w", err)
	}
	if err := assetformat.ValidateFontCharsFile(fo.CharsFile); err != nil {
		return loaderr.Errorf("font.charsFile", "set font.charsFile to a slash-separated relative file path inside the project", "importsettings: font: %w", err)
	}
	return nil
}

func (m *Model) validate() error {
	if err := assetformat.ValidateModelScale(m.Scale); err != nil {
		return loaderr.Errorf("model.scale", "set model.scale to 0 (inherit target) or a finite positive number", "importsettings: model: %w", err)
	}
	if err := assetformat.ValidateModelTextureFormat(m.TextureFormat); err != nil {
		return loaderr.Errorf("model.textureFormat", "set model.textureFormat to "+strings.Join(assetformat.ModelTextureFormats, " or "), "importsettings: model: %w", err)
	}
	if math.IsNaN(float64(m.LODHysteresis)) || math.IsInf(float64(m.LODHysteresis), 0) || m.LODHysteresis < 0 || m.LODHysteresis > 0.5 {
		return loaderr.Errorf("model.lodHysteresis", "set model.lodHysteresis to a finite number in [0, 0.5]", "importsettings: model: lodHysteresis %v must be finite and in [0, 0.5]", m.LODHysteresis)
	}
	// lastGenerated is the index of the previous level with ratio set, or -1; generated levels are all simplified from LOD 0, so their ratios must decrease even across authored levels in between.
	lastGenerated := -1
	for i, lv := range m.LODs {
		lPath := fmt.Sprintf("model.lods[%d]", i)
		if lv.Model != "" {
			if !fs.ValidPath(lv.Model) || lv.Model == "." {
				return loaderr.Errorf(lPath+".model", "set model to a slash-separated path relative to the project root", "importsettings: model: lods[%d]: model %q must be a slash-separated path relative to the project root", i, lv.Model)
			}
			ext := strings.ToLower(path.Ext(lv.Model))
			if ext != ".gltf" && ext != ".glb" {
				return loaderr.Errorf(lPath+".model", "point model to a .gltf or .glb file", "importsettings: model: lods[%d]: model %q must be a glTF file ending in .gltf or .glb", i, lv.Model)
			}
		}
		if lv.Node != "" && lv.Mesh != "" {
			return loaderr.Errorf(lPath, "set either node or mesh on the LOD entry, not both", "importsettings: model: lods[%d]: node %q and mesh %q may not both be set", i, lv.Node, lv.Mesh)
		}
		if lv.Ratio != nil {
			r := *lv.Ratio
			if math.IsNaN(float64(r)) || math.IsInf(float64(r), 0) || r <= 0 || r >= 1 {
				return loaderr.Errorf(lPath+".ratio", "set ratio to a finite number strictly between 0 and 1", "importsettings: model: lods[%d]: ratio %v must be finite and in (0, 1)", i, r)
			}
			if i == 0 {
				return loaderr.Errorf(lPath+".ratio", "remove ratio from lods[0]; LOD 0 is the authored geometry that coarser levels are generated from", "importsettings: model: lods[0]: ratio may not be set on the finest level")
			}
			if lv.Model != "" || lv.Node != "" || lv.Mesh != "" {
				return loaderr.Errorf(lPath+".ratio", "remove ratio or remove model, node and mesh on the LOD entry", "importsettings: model: lods[%d]: ratio may not be combined with model, node or mesh", i)
			}
			if lastGenerated >= 0 && r >= *m.LODs[lastGenerated].Ratio {
				prev := *m.LODs[lastGenerated].Ratio
				return loaderr.Errorf(lPath+".ratio", fmt.Sprintf("order generated LOD levels from finest to coarsest so ratio is less than %v", prev), "importsettings: model: lods[%d]: ratio %v must be less than lods[%d] (%v)", i, r, lastGenerated, prev)
			}
			lastGenerated = i
		}
		if math.IsNaN(float64(lv.MaxError)) || math.IsInf(float64(lv.MaxError), 0) || lv.MaxError < 0 {
			return loaderr.Errorf(lPath+".maxError", "set maxError to 0 (no limit) or a finite positive object-space error", "importsettings: model: lods[%d]: maxError %v must be finite and non-negative", i, lv.MaxError)
		}
		if lv.MaxError > 0 && lv.Ratio == nil {
			return loaderr.Errorf(lPath+".maxError", "set ratio on the LOD entry when setting maxError, or remove maxError", "importsettings: model: lods[%d]: maxError %v requires ratio to be set", i, lv.MaxError)
		}
		if math.IsNaN(float64(lv.MinScreenRatio)) || math.IsInf(float64(lv.MinScreenRatio), 0) || lv.MinScreenRatio < 0 || lv.MinScreenRatio > 1 {
			return loaderr.Errorf(lPath+".minScreenRatio", "set minScreenRatio to a finite number in [0, 1]", "importsettings: model: lods[%d]: minScreenRatio %v must be finite and in [0, 1]", i, lv.MinScreenRatio)
		}
		if math.IsNaN(float64(lv.MaxDistance)) || math.IsInf(float64(lv.MaxDistance), 0) || lv.MaxDistance < 0 {
			return loaderr.Errorf(lPath+".maxDistance", "set maxDistance to 0 or a finite positive distance", "importsettings: model: lods[%d]: maxDistance %v must be finite and non-negative", i, lv.MaxDistance)
		}
		if i < len(m.LODs)-1 && lv.MinScreenRatio == 0 && lv.MaxDistance == 0 {
			return loaderr.Errorf(lPath, "set a positive minScreenRatio or maxDistance on every LOD level before the last", "importsettings: model: lods[%d]: only the coarsest (last) LOD level may leave both minScreenRatio and maxDistance zero", i)
		}
		if i > 0 {
			prev := m.LODs[i-1]
			if prev.MinScreenRatio > 0 && lv.MinScreenRatio > 0 && lv.MinScreenRatio >= prev.MinScreenRatio {
				return loaderr.Errorf(lPath+".minScreenRatio", fmt.Sprintf("order LOD levels from finest to coarsest so minScreenRatio is less than %v", prev.MinScreenRatio), "importsettings: model: lods[%d]: minScreenRatio %v must be less than lods[%d] (%v)", i, lv.MinScreenRatio, i-1, prev.MinScreenRatio)
			}
			if prev.MinScreenRatio == 0 && lv.MinScreenRatio > 0 {
				return loaderr.Errorf(lPath+".minScreenRatio", "set minScreenRatio on earlier LOD levels or set this level's minScreenRatio to 0", "importsettings: model: lods[%d]: minScreenRatio %v cannot follow lods[%d] with minScreenRatio 0", i, lv.MinScreenRatio, i-1)
			}
			if prev.MaxDistance > 0 && lv.MaxDistance > 0 && lv.MaxDistance <= prev.MaxDistance {
				return loaderr.Errorf(lPath+".maxDistance", fmt.Sprintf("order LOD levels from nearest to farthest so maxDistance is greater than %v", prev.MaxDistance), "importsettings: model: lods[%d]: maxDistance %v must be greater than lods[%d] (%v)", i, lv.MaxDistance, i-1, prev.MaxDistance)
			}
		}
	}
	return m.validateClips()
}

// validateClips checks FPS, Clips, Materials and SkipNodes: one entry per source animation, unique non-empty clip names, non-empty slices in ascending order that do not overlap, material paths inside the project, and node names listed once.
func (m *Model) validateClips() error {
	if math.IsNaN(float64(m.FPS)) || math.IsInf(float64(m.FPS), 0) || m.FPS < 0 {
		return loaderr.Errorf("model.fps", "set model.fps to 0 or a finite positive frame rate", "importsettings: model: fps %v must be finite and non-negative", m.FPS)
	}
	sources := map[string]int{}
	names := map[string]string{}
	claim := func(field, name string) error {
		if strings.TrimSpace(name) == "" {
			return loaderr.Errorf(field, "give the clip a non-empty name", "importsettings: model: %s: clip name is empty", field)
		}
		if prior, dup := names[name]; dup {
			return loaderr.Errorf(field, "give each clip a different name", "importsettings: model: %s: clip %q is also produced by %s", field, name, prior)
		}
		names[name] = field
		return nil
	}
	for i, c := range m.Clips {
		cPath := fmt.Sprintf("model.clips[%d]", i)
		if strings.TrimSpace(c.From) == "" {
			return loaderr.Errorf(cPath+".from", "set from to the name of an animation in the model", "importsettings: model: clips[%d]: from is empty", i)
		}
		if prior, dup := sources[c.From]; dup {
			return loaderr.Errorf(cPath+".from", "list each source animation once and put its slices together", "importsettings: model: clips[%d]: animation %q is also listed by clips[%d]", i, c.From, prior)
		}
		sources[c.From] = i
		if len(c.Slices) == 0 {
			name := c.Name
			if name == "" {
				name = c.From
			}
			if err := claim(cPath, name); err != nil {
				return err
			}
			continue
		}
		if c.Name != "" || c.Loop != nil {
			return loaderr.Errorf(cPath, "set name and loop on each slice instead of on a clip with slices", "importsettings: model: clips[%d]: a clip with slices may not set name or loop", i)
		}
		for j, sl := range c.Slices {
			sPath := fmt.Sprintf("%s.slices[%d]", cPath, j)
			if err := claim(sPath+".name", sl.Name); err != nil {
				return err
			}
			if sl.Start < 0 || sl.End <= sl.Start {
				return loaderr.Errorf(sPath, "set start to 0 or more and end after start", "importsettings: model: %s: frames %d to %d are empty or negative", sPath, sl.Start, sl.End)
			}
			if j > 0 && sl.Start <= c.Slices[j-1].End {
				return loaderr.Errorf(sPath+".start", fmt.Sprintf("start the slice after frame %d, where the previous slice ends", c.Slices[j-1].End), "importsettings: model: %s: frames %d to %d overlap or precede the previous slice", sPath, sl.Start, sl.End)
			}
		}
	}
	for _, name := range slices.Sorted(maps.Keys(m.Materials)) {
		field, p := "model.materials."+name, m.Materials[name]
		if strings.TrimSpace(name) == "" {
			return loaderr.Errorf("model.materials", "key model.materials by a glTF material name", "importsettings: model: materials: empty material name")
		}
		if !fs.ValidPath(p) || p == "." {
			return loaderr.Errorf(field, "set the material to a slash-separated path relative to the project root", "importsettings: model: materials: %q: path %q must be a slash-separated path inside the project", name, p)
		}
	}
	seen := make(map[string]struct{}, len(m.SkipNodes))
	for i, n := range m.SkipNodes {
		field := fmt.Sprintf("model.skipNodes[%d]", i)
		if strings.TrimSpace(n) == "" {
			return loaderr.Errorf(field, "name a glTF node or remove the entry", "importsettings: model: skipNodes[%d] is empty", i)
		}
		if _, dup := seen[n]; dup {
			return loaderr.Errorf(field, "list each node once", "importsettings: model: skipNodes lists %q twice", n)
		}
		seen[n] = struct{}{}
	}
	return nil
}

// normalize replaces negative zero float32 fields with positive zero so Encode and Parse round-trip identically.
func (m *Model) normalize() {
	if m.LODHysteresis == 0 {
		m.LODHysteresis = 0
	}
	if m.FPS == 0 {
		m.FPS = 0
	}
	for i := range m.LODs {
		if m.LODs[i].MaxError == 0 {
			m.LODs[i].MaxError = 0
		}
		if m.LODs[i].MinScreenRatio == 0 {
			m.LODs[i].MinScreenRatio = 0
		}
		if m.LODs[i].MaxDistance == 0 {
			m.LODs[i].MaxDistance = 0
		}
	}
}

// normalize replaces a level of negative zero with zero, which YAML writes as -0 but reads back as 0, so Encode writes the same bytes for a File as for the one Parse reads from them.
func (a *Audio) normalize() {
	for _, p := range []**float64{&a.PeakDB, &a.RMSDB} {
		if *p != nil && **p == 0 {
			zero := 0.0
			*p = &zero
		}
	}
}

func (a *Audio) validate() error {
	if a.Format != "" && !slices.Contains(assetformat.AudioFormats, a.Format) {
		return loaderr.Errorf("audio.format", fmt.Sprintf("set audio.format to one of %s", strings.Join(assetformat.AudioFormats, ", ")), "importsettings: audio: format %q must be %s", a.Format, strings.Join(assetformat.AudioFormats, ", "))
	}
	if a.Rate < 0 {
		return loaderr.Errorf("audio.rate", "set audio.rate to 0 (inherit target) or a positive sample rate in Hz", "importsettings: audio: rate %d must not be negative", a.Rate)
	}
	if a.Channels < 0 || a.Channels > 2 {
		return loaderr.Errorf("audio.channels", "set audio.channels to 1 (mono), 2 (stereo), or 0 (inherit target)", "importsettings: audio: channels %d must be 1, 2, or 0 to keep the target's", a.Channels)
	}
	if a.Bitrate < 0 {
		return loaderr.Errorf("audio.bitrate", "set audio.bitrate to 0 (inherit target) or a positive kbps value", "importsettings: audio: bitrate %d must not be negative", a.Bitrate)
	}
	if a.PeakDB != nil && a.RMSDB != nil {
		return loaderr.Errorf("audio", "set either audio.peakDB or audio.rmsDB, not both", "importsettings: audio: peakDB and rmsDB may not both be set")
	}
	for _, v := range []struct {
		name string
		v    *float64
	}{{"peakDB", a.PeakDB}, {"rmsDB", a.RMSDB}} {
		if v.v != nil && (math.IsNaN(*v.v) || math.IsInf(*v.v, 0)) {
			return loaderr.Errorf("audio."+v.name, fmt.Sprintf("set audio.%s to a finite decibel value", v.name), "importsettings: audio: %s must be a finite number", v.name)
		}
	}
	if l := a.Loop; l != nil {
		if l.Start < 0 || l.End < 0 {
			field := "audio.loop.start"
			if l.Start >= 0 {
				field = "audio.loop.end"
			}
			return loaderr.Errorf(field, "set audio.loop.start and audio.loop.end to non-negative sample frame indices", "importsettings: audio: loop: start %d and end %d must not be negative", l.Start, l.End)
		}
		if l.End != 0 && l.End <= l.Start {
			return loaderr.Errorf("audio.loop.end", "set audio.loop.end greater than audio.loop.start, or 0 for the end of the sound", "importsettings: audio: loop: end %d must be after start %d, or 0 for the end of the sound", l.End, l.Start)
		}
		if a.Format != "" && a.Format != "wav" {
			return loaderr.Errorf("audio.format", "set audio.format to wav (or omit it) when using audio.loop", "importsettings: audio: loop: %s carries no loop points; convert a looping sound to wav", a.Format)
		}
	}
	return nil
}
