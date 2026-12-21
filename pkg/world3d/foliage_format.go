package world3d

import (
	"bytes"
	"fmt"
	"io"
	"io/fs"
	"math"
	"strconv"

	"github.com/nsgo-dev/nsgo-game/internal/yamlzero"
	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"go.yaml.in/yaml/v3"
)

// FoliageFormatVersion is the current YAML foliage definition schema version.
const FoliageFormatVersion = 1

// FoliageSchemaURL is where the JSON Schema of version 1 foliage documents is published.
const FoliageSchemaURL = "https://nsgo.games/schemas/foliage.v1.json"

// FoliageSchemaComment is the first line [EncodeFoliage] writes so YAML language
// servers validate and complete foliage definition files automatically.
const FoliageSchemaComment = "# yaml-language-server: $schema=" + FoliageSchemaURL

const fixFoliageDoc = "correct the foliage document to match its version 1 schema in https://nsgo.games/docs/world3d/"

// FoliageDoc is the root of a versioned YAML foliage definition declaring one
// or more procedural foliage scatter layers over a terrain heightmap.
type FoliageDoc struct {
	// Version is the schema version; must be 1.
	Version int `yaml:"version" schema:"required"`
	// Name is an optional human-readable name for the foliage set.
	Name string `yaml:"name,omitempty"`
	// Terrain is an optional asset path to the terrain definition (*.terrain.yaml) these foliage layers scatter over.
	Terrain string `yaml:"terrain,omitempty"`
	// Layers lists 1 or more procedural foliage scatter layers in authoring order.
	Layers []FoliageLayerDoc `yaml:"layers" schema:"required,minItems=1"`
}

// FoliageLayerDoc describes one procedural foliage scatter layer in a [FoliageDoc].
type FoliageLayerDoc struct {
	// Name is the unique identifier for this foliage layer (such as "grass", "pine_tree", "boulder").
	Name string `yaml:"name" schema:"required,minLength=1"`
	// Mesh is the asset path to the foliage mesh (such as a .gltf or .glb model).
	Mesh string `yaml:"mesh" schema:"required,minLength=1"`
	// Material is an optional asset path to a material override for the foliage mesh.
	Material string `yaml:"material,omitempty"`
	// DensityMap is an optional asset path to a grayscale density mask image covering the terrain bounds.
	DensityMap string `yaml:"densityMap,omitempty"`
	// Density is the target candidate instances per square meter; set either density or spacing (not both).
	Density float32 `yaml:"density,omitempty" schema:"exclusiveMinimum=0"`
	// Spacing is the target average world-space spacing between instances in meters (equivalent to density = 1 / spacing^2); set either spacing or density (not both).
	Spacing float32 `yaml:"spacing,omitempty" schema:"exclusiveMinimum=0"`
	// MinScale is the minimum uniform instance scale; omitted defaults to 1 (or maxScale when only maxScale is set).
	MinScale float32 `yaml:"minScale,omitempty" schema:"exclusiveMinimum=0"`
	// MaxScale is the maximum uniform instance scale; omitted defaults to 1 (or minScale when only minScale is set).
	MaxScale float32 `yaml:"maxScale,omitempty" schema:"exclusiveMinimum=0"`
	// AlignToNormal blends instance up-axis alignment from upright (0) to terrain surface normal (1).
	AlignToNormal float32 `yaml:"alignToNormal,omitempty" schema:"minimum=0,maximum=1"`
	// MinSlopeDeg is the minimum terrain slope in degrees [0, 90] where instances may spawn; omitted means 0.
	MinSlopeDeg *float32 `yaml:"minSlopeDeg,omitempty" schema:"minimum=0,maximum=90"`
	// MaxSlopeDeg is the maximum terrain slope in degrees [0, 90] where instances may spawn; omitted means 90, and 0 keeps only flat ground.
	MaxSlopeDeg *float32 `yaml:"maxSlopeDeg,omitempty" schema:"minimum=0,maximum=90"`
	// MinHeight is the minimum world-space Y elevation where instances may spawn; omitted means no lower limit.
	MinHeight *float32 `yaml:"minHeight,omitempty"`
	// MaxHeight is the maximum world-space Y elevation where instances may spawn; omitted means no upper limit, and 0 keeps only ground at or below 0.
	MaxHeight *float32 `yaml:"maxHeight,omitempty"`
	// BaseMaxDistance is the default maximum draw distance in world units; 0 means uncapped unless limited by QualityProfile.
	BaseMaxDistance float32 `yaml:"baseMaxDistance,omitempty" schema:"minimum=0"`
	// BoundingRadius is the bounding sphere radius at scale 1 around the mesh pivot for frustum culling and distance fade; 0 defaults to 1 around the pivot.
	BoundingRadius float32 `yaml:"boundingRadius,omitempty" schema:"minimum=0"`
	// Seed is the deterministic PRNG seed for repeatable scattering.
	Seed uint64 `yaml:"seed,omitempty"`
	// Wind configures procedural GPU vertex wind sway and travelling gusts for this layer.
	Wind *FoliageWindDoc `yaml:"wind,omitempty"`
	// InteractiveBend configures interactive radial actor bending and trampling for this layer.
	InteractiveBend *FoliageBendDoc `yaml:"interactiveBend,omitempty"`
	// CastShadows controls whether instances in this layer cast shadows; omitted defaults to true.
	CastShadows *bool `yaml:"castShadows,omitempty"`
	// Instances lists hand-placed landmark instances in world X and Z, which seed, density and the density map do not move.
	Instances []FoliageInstanceDoc `yaml:"instances,omitempty"`
}

// FoliageWindDoc configures GPU vertex wind sway and travelling gust waves for a [FoliageLayerDoc].
type FoliageWindDoc struct {
	// Direction is the horizontal world-space wind direction [x, z]; omitted defaults to [1, 0].
	Direction *[2]float32 `yaml:"direction,omitempty"`
	// Speed is the angular oscillation rate of wind sway in radians per second.
	Speed float32 `yaml:"speed,omitempty" schema:"minimum=0"`
	// Strength is the peak horizontal sway displacement in world units at full blade height.
	Strength float32 `yaml:"strength,omitempty" schema:"minimum=0"`
	// GustFrequency is the temporal frequency of travelling gust waves in radians per second.
	GustFrequency float32 `yaml:"gustFrequency,omitempty" schema:"minimum=0"`
	// GustScale is the world-space spatial frequency of travelling gust waves in radians per world unit.
	GustScale float32 `yaml:"gustScale,omitempty" schema:"minimum=0"`
	// GustStrength is the additional horizontal sway amplitude contributed by travelling gust peaks in world units.
	GustStrength float32 `yaml:"gustStrength,omitempty" schema:"minimum=0"`
	// HeightExponent shapes the vertical bend curve pow(clamp(localY / maxHeight, 0, 1), heightExponent); omitted defaults to 2.
	HeightExponent float32 `yaml:"heightExponent,omitempty" schema:"exclusiveMinimum=0"`
	// MaxHeight is the reference mesh height in local +Y units at which wind bend reaches full amplitude; omitted derives the height from mesh bounds.
	MaxHeight float32 `yaml:"maxHeight,omitempty" schema:"exclusiveMinimum=0"`
}

// FoliageBendDoc configures interactive radial actor bending and trampling for a [FoliageLayerDoc].
type FoliageBendDoc struct {
	// Radius is the foliage canopy interaction radius in world units added to each runtime interactor's radius.
	Radius float32 `yaml:"radius,omitempty" schema:"minimum=0"`
	// Stiffness controls resistance to interactive bending in [0, 1]: 0 yields freely to interactors, 1 is completely rigid.
	Stiffness float32 `yaml:"stiffness,omitempty" schema:"minimum=0,maximum=1"`
	// Strength scales bend displacement in world units; omitted defaults to 1. Set stiffness to 1 to disable bending.
	Strength float32 `yaml:"strength,omitempty" schema:"exclusiveMinimum=0"`
}

// CastsShadows reports whether instances in l cast shadows (true when CastShadows is nil or *CastShadows is true).
func (l FoliageLayerDoc) CastsShadows() bool {
	return l.CastShadows == nil || *l.CastShadows
}

// FoliageInstanceDoc is one deterministic hand-placed foliage transform.
type FoliageInstanceDoc struct {
	// Position is the instance's world X and Z; its Y is the terrain height there.
	Position [2]float32 `yaml:"position" schema:"required"`
	// Yaw is the rotation about +Y in radians.
	Yaw float32 `yaml:"yaw,omitempty"`
	// Scale is the uniform instance scale; omitted means 1.
	Scale float32 `yaml:"scale,omitempty" schema:"exclusiveMinimum=0"`
}

// EffectiveDensity returns the candidate density in instances per square meter:
// l.Density when positive, or 1 / (l.Spacing * l.Spacing) when l.Spacing is positive.
func (l FoliageLayerDoc) EffectiveDensity() float32 {
	if l.Density > 0 {
		return l.Density
	}
	if l.Spacing > 0 {
		return 1 / (l.Spacing * l.Spacing)
	}
	return 0
}

// FoliageBuildOptions supplies runtime mesh/material ID resolution and density
// map loading when converting a [FoliageDoc] into runtime [FoliageLayer] values.
type FoliageBuildOptions struct {
	// ResolveMesh maps a layer's Mesh asset path to a runtime MeshID. When nil, MeshID is 0.
	ResolveMesh func(path string) (uint32, error)
	// ResolveMaterial maps a layer's Material asset path (when non-empty) to a runtime MaterialID. When nil, MaterialID is 0.
	ResolveMaterial func(path string) (uint32, error)
	// LoadDensityMap loads a layer's DensityMap asset path (when non-empty) into a [*DensityMap].
	// When nil and FS is non-nil, the image is decoded from FS with [LoadDensityMapGray].
	LoadDensityMap func(path string) (*DensityMap, error)
	// FS is an optional filesystem used to decode DensityMap images when LoadDensityMap is nil.
	FS fs.FS
}

// ToLayer converts l into a runtime [FoliageLayer] using opts.
func (l FoliageLayerDoc) ToLayer(opts FoliageBuildOptions) (FoliageLayer, error) {
	var meshID uint32
	if opts.ResolveMesh != nil {
		id, err := opts.ResolveMesh(l.Mesh)
		if err != nil {
			return FoliageLayer{}, fmt.Errorf("world3d: foliage layer %q mesh %q: %w", l.Name, l.Mesh, err)
		}
		meshID = id
	}
	var matID uint32
	if l.Material != "" && opts.ResolveMaterial != nil {
		id, err := opts.ResolveMaterial(l.Material)
		if err != nil {
			return FoliageLayer{}, fmt.Errorf("world3d: foliage layer %q material %q: %w", l.Name, l.Material, err)
		}
		matID = id
	}
	var dm *DensityMap
	if l.DensityMap != "" {
		switch {
		case opts.LoadDensityMap != nil:
			loaded, err := opts.LoadDensityMap(l.DensityMap)
			if err != nil {
				return FoliageLayer{}, fmt.Errorf("world3d: foliage layer %q densityMap %q: %w", l.Name, l.DensityMap, err)
			}
			dm = loaded
		case opts.FS != nil:
			img, err := decodeFSImage(opts.FS, l.DensityMap)
			if err != nil {
				return FoliageLayer{}, fmt.Errorf("world3d: foliage layer %q densityMap %q: %w", l.Name, l.DensityMap, err)
			}
			dm = LoadDensityMapGray(img)
		}
	}

	var wind FoliageWind
	if l.Wind != nil {
		wind = FoliageWind{
			Speed:          l.Wind.Speed,
			Strength:       l.Wind.Strength,
			GustFrequency:  l.Wind.GustFrequency,
			GustScale:      l.Wind.GustScale,
			GustStrength:   l.Wind.GustStrength,
			HeightExponent: l.Wind.HeightExponent,
			MaxHeight:      l.Wind.MaxHeight,
		}
		if l.Wind.Direction != nil {
			wind.Direction = math3d.Vec2{X: l.Wind.Direction[0], Y: l.Wind.Direction[1]}
		}
	}
	var bend FoliageBend
	if l.InteractiveBend != nil {
		bend = FoliageBend{
			Radius:    l.InteractiveBend.Radius,
			Stiffness: l.InteractiveBend.Stiffness,
			Strength:  l.InteractiveBend.Strength,
		}
	}
	var castShadows *bool
	if l.CastShadows != nil {
		v := *l.CastShadows
		castShadows = &v
	}

	return FoliageLayer{
		Name:            l.Name,
		MeshID:          meshID,
		MaterialID:      matID,
		Density:         l.EffectiveDensity(),
		MinScale:        l.MinScale,
		MaxScale:        l.MaxScale,
		AlignToNormal:   l.AlignToNormal,
		MinSlopeDeg:     clonePtr(l.MinSlopeDeg),
		MaxSlopeDeg:     clonePtr(l.MaxSlopeDeg),
		MinHeight:       clonePtr(l.MinHeight),
		MaxHeight:       clonePtr(l.MaxHeight),
		DensityMap:      dm,
		BaseMaxDistance: l.BaseMaxDistance,
		Seed:            l.Seed,
		BoundingRadius:  l.BoundingRadius,
		Wind:            wind,
		InteractiveBend: bend,
		CastShadows:     castShadows,
		Instances:       append([]FoliageInstanceDoc(nil), l.Instances...),
	}, nil
}

// BuildLayers validates d and converts every entry in d.Layers into a runtime [FoliageLayer].
func (d *FoliageDoc) BuildLayers(opts FoliageBuildOptions) ([]FoliageLayer, error) {
	if err := ValidateFoliage(d); err != nil {
		return nil, err
	}
	layers := make([]FoliageLayer, len(d.Layers))
	for i, ld := range d.Layers {
		layer, err := ld.ToLayer(opts)
		if err != nil {
			return nil, err
		}
		layers[i] = layer
	}
	return layers, nil
}

// ScatterAll builds every foliage layer in d and scatters it across hm within region
// (or the full heightmap bounds when region is empty/zero).
func (d *FoliageDoc) ScatterAll(hm *Heightmap, region math3d.AABB, opts FoliageBuildOptions) ([]*FoliageField, error) {
	layers, err := d.BuildLayers(opts)
	if err != nil {
		return nil, err
	}
	fields := make([]*FoliageField, len(layers))
	for i, layer := range layers {
		fields[i] = Scatter(hm, layer, region)
	}
	return fields, nil
}

// FoliageLayerToDoc converts a runtime [FoliageLayer] and its asset paths into
// a [FoliageLayerDoc] suitable for deterministic YAML encoding.
func FoliageLayerToDoc(layer FoliageLayer, meshPath, materialPath, densityMapPath string) FoliageLayerDoc {
	doc := FoliageLayerDoc{
		Name:            layer.Name,
		Mesh:            meshPath,
		Material:        materialPath,
		DensityMap:      densityMapPath,
		Density:         layer.Density,
		MinScale:        layer.MinScale,
		MaxScale:        layer.MaxScale,
		AlignToNormal:   layer.AlignToNormal,
		MinSlopeDeg:     clonePtr(layer.MinSlopeDeg),
		MaxSlopeDeg:     clonePtr(layer.MaxSlopeDeg),
		MinHeight:       clonePtr(layer.MinHeight),
		MaxHeight:       clonePtr(layer.MaxHeight),
		BaseMaxDistance: layer.BaseMaxDistance,
		BoundingRadius:  layer.BoundingRadius,
		Seed:            layer.Seed,
	}
	if layer.Wind != (FoliageWind{}) {
		wd := &FoliageWindDoc{
			Speed:          layer.Wind.Speed,
			Strength:       layer.Wind.Strength,
			GustFrequency:  layer.Wind.GustFrequency,
			GustScale:      layer.Wind.GustScale,
			GustStrength:   layer.Wind.GustStrength,
			HeightExponent: layer.Wind.HeightExponent,
			MaxHeight:      layer.Wind.MaxHeight,
		}
		if layer.Wind.Direction != (math3d.Vec2{}) {
			dir := [2]float32{layer.Wind.Direction.X, layer.Wind.Direction.Y}
			wd.Direction = &dir
		}
		doc.Wind = wd
	}
	if layer.InteractiveBend != (FoliageBend{}) {
		doc.InteractiveBend = &FoliageBendDoc{
			Radius:    layer.InteractiveBend.Radius,
			Stiffness: layer.InteractiveBend.Stiffness,
			Strength:  layer.InteractiveBend.Strength,
		}
	}
	if layer.CastShadows != nil {
		v := *layer.CastShadows
		doc.CastShadows = &v
	}
	return doc
}

// clonePtr returns a pointer to a copy of *p, or nil when p is nil, so a layer and the document it came from never share a limit.
func clonePtr[T any](p *T) *T {
	if p == nil {
		return nil
	}
	v := *p
	return &v
}

// ParseFoliage decodes and validates a YAML foliage definition document. Unknown
// fields and trailing YAML documents are rejected. Returned errors are
// [*loaderr.Error] values carrying line, column, field path, and a fix hint.
func ParseFoliage(data []byte) (*FoliageDoc, error) {
	return ParseFoliageWith(data, "")
}

// ParseFoliageWith is [ParseFoliage] with an optional source file name attached to errors.
func ParseFoliageWith(data []byte, file string) (*FoliageDoc, error) {
	doc, err := parseFoliageDoc(data)
	if err != nil {
		return nil, loaderr.Locate(err, file, data, fixFoliageDoc)
	}
	yamlzero.Normalize(doc)
	return doc, nil
}

func parseFoliageDoc(data []byte) (*FoliageDoc, error) {
	if len(bytes.TrimSpace(data)) == 0 {
		return nil, &loaderr.Error{
			Problem: "world3d: empty foliage document",
			Fix:     fixFoliageDoc,
		}
	}
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)

	var doc FoliageDoc
	if err := dec.Decode(&doc); err != nil {
		return nil, fmt.Errorf("world3d: decode foliage: %w", err)
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		if err == nil {
			return nil, &loaderr.Error{
				Line:    terrainTrailingDocumentLine(data),
				Problem: "world3d: unexpected trailing YAML document",
				Fix:     "keep one foliage definition per file; remove the --- and the document after it",
			}
		}
		return nil, fmt.Errorf("world3d: decode foliage: %w", err)
	}
	if err := ValidateFoliage(&doc); err != nil {
		return nil, err
	}
	return &doc, nil
}

// LoadFoliageFS reads and validates the YAML foliage definition at name in fsys.
func LoadFoliageFS(fsys fs.FS, name string) (*FoliageDoc, error) {
	if fsys == nil {
		return nil, fmt.Errorf("world3d: nil filesystem")
	}
	data, err := fs.ReadFile(fsys, name)
	if err != nil {
		return nil, fmt.Errorf("world3d: read foliage %q: %w", name, err)
	}
	return ParseFoliageWith(data, name)
}

// ValidateFoliage checks that doc conforms to the version 1 foliage schema.
func ValidateFoliage(doc *FoliageDoc) error {
	if doc == nil {
		return &loaderr.Error{Problem: "world3d: nil foliage document", Fix: fixFoliageDoc}
	}
	if doc.Version != FoliageFormatVersion {
		return &loaderr.Error{
			Field:    "version",
			Problem:  fmt.Sprintf("world3d: unsupported foliage version %d", doc.Version),
			Expected: strconv.Itoa(FoliageFormatVersion),
			Fix:      fmt.Sprintf("set version to %d", FoliageFormatVersion),
		}
	}
	if len(doc.Layers) == 0 {
		return &loaderr.Error{
			Field:    "layers",
			Problem:  "world3d: foliage document must declare at least one layer",
			Expected: "at least 1 foliage layer",
			Fix:      "add one or more foliage layers under layers",
		}
	}
	return validateFoliageLayers(doc.Layers, "layers")
}

func validateFoliageLayers(layers []FoliageLayerDoc, fieldPrefix string) error {
	seenName := make(map[string]int, len(layers))
	for i, l := range layers {
		if l.Name == "" {
			return &loaderr.Error{
				Field:    loaderr.Path(fieldPrefix, i, "name"),
				Problem:  "world3d: foliage layer name must not be empty",
				Expected: "non-empty unique string",
				Fix:      "give each foliage layer a unique name such as \"grass\" or \"pine_tree\"",
			}
		}
		if prev, dup := seenName[l.Name]; dup {
			return &loaderr.Error{
				Field:   loaderr.Path(fieldPrefix, i, "name"),
				Problem: fmt.Sprintf("world3d: duplicate foliage layer name %q (first defined at %s[%d])", l.Name, fieldPrefix, prev),
				Fix:     "give every foliage layer a distinct name",
			}
		}
		seenName[l.Name] = i
		if l.Mesh == "" {
			return &loaderr.Error{
				Field:    loaderr.Path(fieldPrefix, i, "mesh"),
				Problem:  fmt.Sprintf("world3d: foliage layer %q mesh path must not be empty", l.Name),
				Expected: "non-empty asset path",
				Fix:      "set mesh to the asset path of a 3D mesh such as a .gltf or .glb file",
			}
		}
		if !terrainFinite(l.Density) || l.Density < 0 {
			return &loaderr.Error{
				Field:    loaderr.Path(fieldPrefix, i, "density"),
				Problem:  fmt.Sprintf("world3d: foliage layer %q invalid density %v", l.Name, l.Density),
				Expected: "a finite positive number",
				Fix:      "set density to a positive number of instances per square meter",
			}
		}
		if !terrainFinite(l.Spacing) || l.Spacing < 0 {
			return &loaderr.Error{
				Field:    loaderr.Path(fieldPrefix, i, "spacing"),
				Problem:  fmt.Sprintf("world3d: foliage layer %q invalid spacing %v", l.Name, l.Spacing),
				Expected: "a finite positive number",
				Fix:      "set spacing to a positive world-space distance between instances",
			}
		}
		if l.Density > 0 && l.Spacing > 0 {
			return &loaderr.Error{
				Field:   loaderr.Path(fieldPrefix, i, "spacing"),
				Problem: fmt.Sprintf("world3d: foliage layer %q sets both density (%v) and spacing (%v)", l.Name, l.Density, l.Spacing),
				Fix:     "set either density or spacing, not both",
			}
		}
		if l.Density == 0 && l.Spacing == 0 {
			return &loaderr.Error{
				Field:    loaderr.Path(fieldPrefix, i),
				Problem:  fmt.Sprintf("world3d: foliage layer %q must set either density or spacing", l.Name),
				Expected: "positive density or positive spacing",
				Fix:      "set density (instances per square meter) or spacing (average distance in meters)",
			}
		}
		if l.MinScale != 0 && (!terrainFinite(l.MinScale) || l.MinScale <= 0) {
			return &loaderr.Error{
				Field:    loaderr.Path(fieldPrefix, i, "minScale"),
				Problem:  fmt.Sprintf("world3d: foliage layer %q invalid minScale %v", l.Name, l.MinScale),
				Expected: "a finite positive number",
				Fix:      "set minScale to a positive number or omit it to use 1",
			}
		}
		if l.MaxScale != 0 && (!terrainFinite(l.MaxScale) || l.MaxScale <= 0) {
			return &loaderr.Error{
				Field:    loaderr.Path(fieldPrefix, i, "maxScale"),
				Problem:  fmt.Sprintf("world3d: foliage layer %q invalid maxScale %v", l.Name, l.MaxScale),
				Expected: "a finite positive number",
				Fix:      "set maxScale to a positive number or omit it to use 1",
			}
		}
		if l.MinScale > 0 && l.MaxScale > 0 && l.MinScale > l.MaxScale {
			return &loaderr.Error{
				Field:    loaderr.Path(fieldPrefix, i, "maxScale"),
				Problem:  fmt.Sprintf("world3d: foliage layer %q maxScale (%v) < minScale (%v)", l.Name, l.MaxScale, l.MinScale),
				Expected: fmt.Sprintf("number >= %v", l.MinScale),
				Fix:      "set maxScale >= minScale",
			}
		}
		if !terrainFinite(l.AlignToNormal) || l.AlignToNormal < 0 || l.AlignToNormal > 1 {
			return &loaderr.Error{
				Field:    loaderr.Path(fieldPrefix, i, "alignToNormal"),
				Problem:  fmt.Sprintf("world3d: foliage layer %q alignToNormal %v out of range", l.Name, l.AlignToNormal),
				Expected: "a finite number in [0, 1]",
				Fix:      "set alignToNormal between 0 (upright) and 1 (terrain normal)",
			}
		}
		if l.MinSlopeDeg != nil && (!terrainFinite(*l.MinSlopeDeg) || *l.MinSlopeDeg < 0 || *l.MinSlopeDeg > 90) {
			return &loaderr.Error{
				Field:    loaderr.Path(fieldPrefix, i, "minSlopeDeg"),
				Problem:  fmt.Sprintf("world3d: foliage layer %q minSlopeDeg %v out of range", l.Name, *l.MinSlopeDeg),
				Expected: "a finite number in [0, 90]",
				Fix:      "set minSlopeDeg between 0 and 90 degrees",
			}
		}
		if l.MaxSlopeDeg != nil && (!terrainFinite(*l.MaxSlopeDeg) || *l.MaxSlopeDeg < 0 || *l.MaxSlopeDeg > 90) {
			return &loaderr.Error{
				Field:    loaderr.Path(fieldPrefix, i, "maxSlopeDeg"),
				Problem:  fmt.Sprintf("world3d: foliage layer %q maxSlopeDeg %v out of range", l.Name, *l.MaxSlopeDeg),
				Expected: "a finite number in [0, 90]",
				Fix:      "set maxSlopeDeg between 0 and 90 degrees, or omit it to allow every slope",
			}
		}
		if l.MinSlopeDeg != nil && l.MaxSlopeDeg != nil && *l.MinSlopeDeg > *l.MaxSlopeDeg {
			return &loaderr.Error{
				Field:    loaderr.Path(fieldPrefix, i, "maxSlopeDeg"),
				Problem:  fmt.Sprintf("world3d: foliage layer %q maxSlopeDeg (%v) < minSlopeDeg (%v)", l.Name, *l.MaxSlopeDeg, *l.MinSlopeDeg),
				Expected: fmt.Sprintf("number >= %v", *l.MinSlopeDeg),
				Fix:      "set maxSlopeDeg >= minSlopeDeg, or omit maxSlopeDeg to allow every slope above minSlopeDeg",
			}
		}
		if l.MinHeight != nil && !terrainFinite(*l.MinHeight) {
			return &loaderr.Error{
				Field:    loaderr.Path(fieldPrefix, i, "minHeight"),
				Problem:  fmt.Sprintf("world3d: foliage layer %q non-finite minHeight %v", l.Name, *l.MinHeight),
				Expected: "a finite number",
				Fix:      "set minHeight to a finite world Y elevation",
			}
		}
		if l.MaxHeight != nil && !terrainFinite(*l.MaxHeight) {
			return &loaderr.Error{
				Field:    loaderr.Path(fieldPrefix, i, "maxHeight"),
				Problem:  fmt.Sprintf("world3d: foliage layer %q non-finite maxHeight %v", l.Name, *l.MaxHeight),
				Expected: "a finite number",
				Fix:      "set maxHeight to a finite world Y elevation",
			}
		}
		if l.MinHeight != nil && l.MaxHeight != nil && *l.MinHeight > *l.MaxHeight {
			return &loaderr.Error{
				Field:    loaderr.Path(fieldPrefix, i, "maxHeight"),
				Problem:  fmt.Sprintf("world3d: foliage layer %q maxHeight (%v) < minHeight (%v)", l.Name, *l.MaxHeight, *l.MinHeight),
				Expected: fmt.Sprintf("number >= %v", *l.MinHeight),
				Fix:      "set maxHeight >= minHeight",
			}
		}
		if !terrainFinite(l.BaseMaxDistance) || l.BaseMaxDistance < 0 {
			return &loaderr.Error{
				Field:    loaderr.Path(fieldPrefix, i, "baseMaxDistance"),
				Problem:  fmt.Sprintf("world3d: foliage layer %q invalid baseMaxDistance %v", l.Name, l.BaseMaxDistance),
				Expected: "a finite non-negative number",
				Fix:      "set baseMaxDistance >= 0",
			}
		}
		if !terrainFinite(l.BoundingRadius) || l.BoundingRadius < 0 {
			return &loaderr.Error{
				Field:    loaderr.Path(fieldPrefix, i, "boundingRadius"),
				Problem:  fmt.Sprintf("world3d: foliage layer %q invalid boundingRadius %v", l.Name, l.BoundingRadius),
				Expected: "a finite non-negative number",
				Fix:      "set boundingRadius >= 0",
			}
		}
		if l.Wind != nil {
			w := l.Wind
			if w.Direction != nil {
				dx, dz := w.Direction[0], w.Direction[1]
				mag := math.Hypot(float64(dx), float64(dz))
				if !terrainFinite(dx) || !terrainFinite(dz) || math.IsNaN(mag) || math.IsInf(mag, 0) || mag <= 1e-6 {
					return &loaderr.Error{
						Field:    loaderr.Path(fieldPrefix, i, "wind", "direction"),
						Problem:  fmt.Sprintf("world3d: foliage layer %q invalid wind direction %v", l.Name, *w.Direction),
						Expected: "two finite numbers [x, z] with non-zero length",
						Fix:      "set wind.direction to a non-zero horizontal vector such as [1, 0]",
					}
				}
			}
			if !terrainFinite(w.Speed) || w.Speed < 0 {
				return &loaderr.Error{
					Field:    loaderr.Path(fieldPrefix, i, "wind", "speed"),
					Problem:  fmt.Sprintf("world3d: foliage layer %q invalid wind speed %v", l.Name, w.Speed),
					Expected: "a finite non-negative number",
					Fix:      "set wind.speed >= 0",
				}
			}
			if !terrainFinite(w.Strength) || w.Strength < 0 {
				return &loaderr.Error{
					Field:    loaderr.Path(fieldPrefix, i, "wind", "strength"),
					Problem:  fmt.Sprintf("world3d: foliage layer %q invalid wind strength %v", l.Name, w.Strength),
					Expected: "a finite non-negative number",
					Fix:      "set wind.strength >= 0",
				}
			}
			if !terrainFinite(w.GustFrequency) || w.GustFrequency < 0 {
				return &loaderr.Error{
					Field:    loaderr.Path(fieldPrefix, i, "wind", "gustFrequency"),
					Problem:  fmt.Sprintf("world3d: foliage layer %q invalid wind gustFrequency %v", l.Name, w.GustFrequency),
					Expected: "a finite non-negative number",
					Fix:      "set wind.gustFrequency >= 0",
				}
			}
			if !terrainFinite(w.GustScale) || w.GustScale < 0 {
				return &loaderr.Error{
					Field:    loaderr.Path(fieldPrefix, i, "wind", "gustScale"),
					Problem:  fmt.Sprintf("world3d: foliage layer %q invalid wind gustScale %v", l.Name, w.GustScale),
					Expected: "a finite non-negative number",
					Fix:      "set wind.gustScale >= 0",
				}
			}
			if !terrainFinite(w.GustStrength) || w.GustStrength < 0 {
				return &loaderr.Error{
					Field:    loaderr.Path(fieldPrefix, i, "wind", "gustStrength"),
					Problem:  fmt.Sprintf("world3d: foliage layer %q invalid wind gustStrength %v", l.Name, w.GustStrength),
					Expected: "a finite non-negative number",
					Fix:      "set wind.gustStrength >= 0",
				}
			}
			if !terrainFinite(w.HeightExponent) || w.HeightExponent < 0 {
				return &loaderr.Error{
					Field:    loaderr.Path(fieldPrefix, i, "wind", "heightExponent"),
					Problem:  fmt.Sprintf("world3d: foliage layer %q invalid wind heightExponent %v", l.Name, w.HeightExponent),
					Expected: "a finite positive number",
					Fix:      "set wind.heightExponent > 0 or omit it to use 2",
				}
			}
			if !terrainFinite(w.MaxHeight) || w.MaxHeight < 0 {
				return &loaderr.Error{
					Field:    loaderr.Path(fieldPrefix, i, "wind", "maxHeight"),
					Problem:  fmt.Sprintf("world3d: foliage layer %q invalid wind maxHeight %v", l.Name, w.MaxHeight),
					Expected: "a finite positive number",
					Fix:      "set wind.maxHeight > 0 or omit it to derive from mesh bounds",
				}
			}
		}
		if l.InteractiveBend != nil {
			b := l.InteractiveBend
			if !terrainFinite(b.Radius) || b.Radius < 0 {
				return &loaderr.Error{
					Field:    loaderr.Path(fieldPrefix, i, "interactiveBend", "radius"),
					Problem:  fmt.Sprintf("world3d: foliage layer %q invalid interactiveBend radius %v", l.Name, b.Radius),
					Expected: "a finite non-negative number",
					Fix:      "set interactiveBend.radius >= 0",
				}
			}
			if !terrainFinite(b.Stiffness) || b.Stiffness < 0 || b.Stiffness > 1 {
				return &loaderr.Error{
					Field:    loaderr.Path(fieldPrefix, i, "interactiveBend", "stiffness"),
					Problem:  fmt.Sprintf("world3d: foliage layer %q interactiveBend stiffness %v out of range", l.Name, b.Stiffness),
					Expected: "a finite number in [0, 1]",
					Fix:      "set interactiveBend.stiffness between 0 (flexible) and 1 (rigid)",
				}
			}
			if !terrainFinite(b.Strength) || b.Strength < 0 {
				return &loaderr.Error{
					Field:    loaderr.Path(fieldPrefix, i, "interactiveBend", "strength"),
					Problem:  fmt.Sprintf("world3d: foliage layer %q invalid interactiveBend strength %v", l.Name, b.Strength),
					Expected: "a finite positive number",
					Fix:      "set interactiveBend.strength > 0 or omit it to use 1 (use stiffness: 1 to disable bending)",
				}
			}
		}
		for j, inst := range l.Instances {
			if !terrainFinite(inst.Position[0]) || !terrainFinite(inst.Position[1]) {
				return &loaderr.Error{
					Field:    loaderr.Path(fieldPrefix, i, "instances", j, "position"),
					Problem:  fmt.Sprintf("world3d: foliage layer %q instance %d has a non-finite position %v", l.Name, j, inst.Position),
					Expected: "two finite numbers [x, z]",
					Fix:      "set position to the instance's world X and Z",
				}
			}
			if !terrainFinite(inst.Yaw) {
				return &loaderr.Error{
					Field:    loaderr.Path(fieldPrefix, i, "instances", j, "yaw"),
					Problem:  fmt.Sprintf("world3d: foliage layer %q instance %d has a non-finite yaw %v", l.Name, j, inst.Yaw),
					Expected: "a finite angle in radians",
					Fix:      "set yaw to a finite rotation about +Y in radians",
				}
			}
			if !terrainFinite(inst.Scale) || inst.Scale < 0 {
				return &loaderr.Error{
					Field:    loaderr.Path(fieldPrefix, i, "instances", j, "scale"),
					Problem:  fmt.Sprintf("world3d: foliage layer %q instance %d has an invalid scale %v", l.Name, j, inst.Scale),
					Expected: "a finite positive number",
					Fix:      "set scale to a positive number or omit it to use 1",
				}
			}
		}
	}
	return nil
}

// EncodeFoliage validates doc and serializes it as deterministic 2-space YAML
// prefixed with [FoliageSchemaComment].
func EncodeFoliage(doc *FoliageDoc) ([]byte, error) {
	if err := ValidateFoliage(doc); err != nil {
		return nil, err
	}
	var buf bytes.Buffer
	buf.WriteString(FoliageSchemaComment + "\n")
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(yamlzero.Clean(doc)); err != nil {
		_ = enc.Close()
		return nil, fmt.Errorf("world3d: encode foliage: %w", err)
	}
	if err := enc.Close(); err != nil {
		return nil, fmt.Errorf("world3d: encode foliage: %w", err)
	}
	return buf.Bytes(), nil
}
