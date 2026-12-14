package cycles3d

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"math"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/nsgo-dev/game/pkg/render3d"
	"github.com/nsgo-dev/game/pkg/scene3d"
	"github.com/nsgo-dev/game/pkg/sceneformat"
	"github.com/oneo-dev/nsgo-cycles/pkg/bake"
	"github.com/oneo-dev/nsgo-cycles/pkg/geom"
	"github.com/oneo-dev/nsgo-cycles/pkg/gltfio"
	"github.com/oneo-dev/nsgo-cycles/pkg/scene"
	"github.com/oneo-dev/nsgo-cycles/pkg/sceneyaml"
)

// Options configure [Convert].
type Options struct {
	// Name is the base name of the files Convert writes, such as "room" for room.glb, room.scene.yaml and room.lightmaps.yaml; empty means "scene".
	Name string
	// Dir is the slash-separated path from the project root of the directory the files go to, such as "assets/room"; empty means the project root. The scene file names its model and lightmaps by their paths from the project root.
	Dir string
	// Frame is the frame of the scene's animation whose values the conversion takes.
	Frame float64
	// Bake, when not nil, bakes a lightmap for every mesh object that has a UV map.
	Bake *BakeOptions
}

// Result is a converted scene.
type Result struct {
	// Files maps the slash-separated path of every file from the project root to its contents.
	Files map[string][]byte
	// ScenePath, ModelPath and SidecarPath are the keys of the scene file, the GLB model and, when baking, the lightmap sidecar in Files.
	ScenePath, ModelPath, SidecarPath string
	// Scene is the scene document written to ScenePath.
	Scene *sceneformat.SceneDoc
	// Sidecar is the lightmap sidecar written to SidecarPath, or nil without baking.
	Sidecar *render3d.LightmapSidecarDoc
	// Bakes holds the report of every lightmap baked, in object name order.
	Bakes []bake.Report
	// Warnings say what NSGo Game cannot show of the source scene and how it was approximated.
	Warnings []string
}

// ReadFile reads an nsgo-cycles scene file, resolving the images it names against the file's directory.
func ReadFile(name string) (*scene.Scene, error) {
	data, err := os.ReadFile(name)
	if err != nil {
		return nil, err
	}
	s, err := sceneyaml.Read(data)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", name, err)
	}
	if s.Dir, err = filepath.Abs(filepath.Dir(name)); err != nil {
		return nil, err
	}
	return s, nil
}

// WriteDir writes every file of r under the project root directory root, creating directories as needed.
func (r *Result) WriteDir(root string) error {
	for _, name := range slices.Sorted(maps.Keys(r.Files)) {
		p := filepath.Join(root, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(p, r.Files[name], 0o644); err != nil {
			return err
		}
	}
	return nil
}

// converter holds the state of one conversion.
type converter struct {
	s    *scene.Scene
	opts Options
	res  *Result
	// meshes lists the visible objects that show faces, lights and cameras the visible light and camera objects, each sorted by name and leaving out objects whose world transform is singular.
	meshes, lights, cameras []string
}

func (c *converter) warn(format string, args ...any) {
	c.res.Warnings = append(c.res.Warnings, fmt.Sprintf(format, args...))
}

// Convert converts the nsgo-cycles scene s into NSGo Game files, baking lightmaps when opts.Bake is set. When ctx ends during a bake, Convert returns ctx's error.
func Convert(ctx context.Context, s *scene.Scene, opts Options) (*Result, error) {
	if s == nil {
		return nil, errors.New("cycles3d: nil scene")
	}
	if err := s.Validate(); err != nil {
		return nil, fmt.Errorf("cycles3d: %w", err)
	}
	if opts.Name == "" {
		opts.Name = "scene"
	}
	if strings.ContainsAny(opts.Name, `/\`) {
		return nil, fmt.Errorf("cycles3d: name %q holds a path separator; put the directory in Dir", opts.Name)
	}
	dir := path.Clean(strings.TrimPrefix(filepath.ToSlash(opts.Dir), "./"))
	if dir == "." {
		dir = ""
	}
	if path.IsAbs(dir) || dir == ".." || strings.HasPrefix(dir, "../") {
		return nil, fmt.Errorf("cycles3d: dir %q must be a path inside the project root", opts.Dir)
	}
	opts.Dir = dir
	c := &converter{s: s.AtFrame(opts.Frame), opts: opts, res: &Result{Files: map[string][]byte{}}}
	c.res.ScenePath = c.file(opts.Name + ".scene.yaml")
	if err := c.collect(); err != nil {
		return nil, err
	}
	var glb []byte
	if len(c.meshes) > 0 {
		c.res.ModelPath = c.file(opts.Name + ".glb")
		var err error
		if glb, err = c.model(); err != nil {
			return nil, err
		}
	}
	doc := c.sceneDoc()
	if opts.Bake != nil && len(c.meshes) > 0 {
		if err := c.bake(ctx, doc, glb); err != nil {
			return nil, err
		}
	}
	if err := sceneformat.Validate(doc); err != nil {
		return nil, fmt.Errorf("cycles3d: the converted scene does not validate: %w", err)
	}
	data, err := sceneformat.Encode(doc)
	if err != nil {
		return nil, fmt.Errorf("cycles3d: encode the scene: %w", err)
	}
	c.res.Files[c.res.ScenePath] = data
	c.res.Scene = doc
	return c.res, nil
}

// file returns the project path of the named file in the output directory.
func (c *converter) file(name string) string {
	if c.opts.Dir == "" {
		return name
	}
	return c.opts.Dir + "/" + name
}

// visible reports whether neither the object, its collections nor any ancestor hides it in renders.
func visible(s *scene.Scene, name string) bool {
	for range len(s.Objects) {
		o := s.Objects[name]
		if o == nil {
			return true
		}
		if o.Hidden {
			return false
		}
		for _, col := range o.Collections {
			if s.Collections[col].Hidden {
				return false
			}
		}
		if name = o.Parent; name == "" {
			return true
		}
	}
	return true
}

// collect sorts the visible objects into meshes, lights and cameras.
func (c *converter) collect() error {
	hidden := 0
	for _, name := range slices.Sorted(maps.Keys(c.s.Objects)) {
		o := c.s.Objects[name]
		if !visible(c.s, name) {
			hidden++
			continue
		}
		if o.Mesh != "" || o.Curve != "" || o.Light != "" || o.Camera != "" {
			if _, ok := geom.Decompose(c.s.WorldMatrix(name)); !ok {
				c.warn("object %s: its world transform is singular; it is left out", name)
				continue
			}
		}
		switch {
		case o.Mesh != "" || o.Curve != "":
			sm, err := c.s.EvaluatedMesh(name, scene.RenderMode)
			if err != nil {
				return fmt.Errorf("cycles3d: object %q: %w", name, err)
			}
			if sm == nil {
				continue
			}
			g, err := sm.Geometry()
			if err != nil {
				return fmt.Errorf("cycles3d: object %q: %w", name, err)
			}
			if g.NumFaces() > 0 {
				c.meshes = append(c.meshes, name)
			}
		case o.Light != "":
			c.lights = append(c.lights, name)
		case o.Camera != "":
			c.cameras = append(c.cameras, name)
		}
		if o.Animation != nil {
			c.warn("object %s: animation is left out; the object stays where it is at frame %g", name, c.opts.Frame)
		}
	}
	if hidden > 0 {
		c.warn("left out %d hidden object(s)", hidden)
	}
	return nil
}

// model writes the GLB of the mesh objects. Each object becomes a root node at the origin named after it, holding its mesh as modifiers evaluate it for renders, so a scene object can draw it with modelNode and place it with its own transform. nsgo-cycles' glTF export writes a whole subtree under each node and evaluates modifiers where the object stands, so the export reads a scene of the already evaluated meshes instead.
func (c *converter) model() ([]byte, error) {
	flat := scene.New()
	flat.Dir = c.s.Dir
	flat.Materials = c.s.Materials
	flat.Images = c.s.Images
	names := map[*scene.Mesh]string{}
	for _, name := range c.meshes {
		o := c.s.Objects[name]
		sm, err := c.s.EvaluatedMesh(name, scene.RenderMode)
		if err != nil {
			return nil, fmt.Errorf("cycles3d: object %q: %w", name, err)
		}
		key, ok := names[sm]
		if !ok {
			key = name
			names[sm] = key
			flat.Meshes[key] = sm
		}
		obj := scene.DefaultObject()
		obj.Mesh, obj.Materials = key, slices.Clone(o.Materials)
		flat.Objects[name] = &obj
	}
	exp, err := gltfio.Encode(flat, gltfio.ExportOptions{Binary: true, Name: c.opts.Name})
	if err != nil {
		return nil, fmt.Errorf("cycles3d: export the model: %w", err)
	}
	for _, w := range exp.Warnings {
		c.warn("glTF: %s", w)
	}
	c.res.Files[c.res.ModelPath] = exp.Data
	return exp.Data, nil
}

// sceneDoc builds the scene file's document without lightmaps.
func (c *converter) sceneDoc() *sceneformat.SceneDoc {
	doc := &sceneformat.SceneDoc{
		Version:     sceneformat.CurrentVersion,
		Name:        c.opts.Name,
		Environment: c.environment(),
	}
	var objs []sceneformat.ObjectDoc
	for _, name := range c.meshes {
		o := sceneformat.ObjectDoc{ID: name, Model: c.res.ModelPath, ModelNode: name}
		w := meshWorld(c.s.WorldMatrix(name))
		if sheared(w) {
			c.warn("object %s: its world transform shears, which a scene object cannot hold; the shear is left out", name)
		}
		placeObject(&o, w)
		objs = append(objs, o)
	}
	for _, name := range c.lights {
		objs = append(objs, c.light(name))
	}
	current := c.s.Render.Camera
	if !slices.Contains(c.cameras, current) {
		current = ""
		if len(c.cameras) > 0 {
			current = c.cameras[0]
		}
	}
	for _, name := range c.cameras {
		objs = append(objs, c.camera(name, name == current))
	}
	slices.SortFunc(objs, func(a, b sceneformat.ObjectDoc) int { return strings.Compare(a.ID, b.ID) })
	doc.Layers = []sceneformat.LayerDoc{{Name: "scene", Objects: objs}}
	return doc
}

// environment carries the world over as a sky of its color and ambient light of the same radiance, and the render's view as the tone map and exposure.
func (c *converter) environment() *sceneformat.EnvironmentDoc {
	w := c.s.World
	env := &sceneformat.EnvironmentDoc{}
	if w.HDRI != "" {
		c.warn("world: the HDRI %q is not carried over; the sky and ambient light take the world color", w.HDRI)
	}
	hex, peak := srgbHex(w.Color)
	env.Sky = &sceneformat.SkyDoc{Kind: sceneformat.SkyColor, Color: hex}
	env.AmbientColor = hex
	env.AmbientIntensity = sceneformat.Float32(f32(peak * w.Strength))
	// A uniform background of radiance L lights a Lambertian surface of albedo a with radiance a·L, which is how the rasterizer adds ambient light: base color times ambient color times intensity.
	switch c.s.Render.ViewTransform {
	case scene.ViewAgX:
		env.Tonemapping = sceneformat.TonemapAgX
	case scene.ViewStandard:
		env.Tonemapping = sceneformat.TonemapNone
	}
	if e := c.s.Render.Exposure; e != 0 {
		env.Exposure = sceneformat.Float32(f32(math.Exp2(e)))
	}
	return env
}

// srgbHex returns the CSS color of the linear color col scaled so its brightest channel is at most 1, and the scale's inverse: col = linear(hex) × peak.
func srgbHex(col scene.Color) (string, float64) {
	rgb := [3]float64{max(col.R, 0), max(col.G, 0), max(col.B, 0)}
	peak := max(rgb[0], rgb[1], rgb[2])
	if peak <= 0 {
		return "#000000", 0
	}
	scale := 1.0
	if peak > 1 {
		scale = peak
	}
	var b strings.Builder
	b.WriteByte('#')
	for _, v := range rgb {
		fmt.Fprintf(&b, "%02x", uint8(math.Round(float64(render3d.LinearToSRGBChannel(float32(v/scale)))*255)))
	}
	return b.String(), scale
}

// Light units. nsgo-cycles takes light power in watts and sun strength in watts per square meter, as Blender's Cycles does; the rasterizer shades a surface with BRDF × intensity × N·L, divided by the squared distance for point, spot and area lights. A point or spot light of power P has radiant intensity P / 4π, a Lambertian area light of power P radiance P / (π × area), which the rasterizer's area intensity times 1 / area matches at P / π, and a sun's strength is the irradiance it gives.
func lightIntensity(l *scene.Light) float64 {
	switch l.Type {
	case scene.LightSun:
		return l.Power
	case scene.LightArea:
		return l.Power / math.Pi
	}
	return l.Power / (4 * math.Pi)
}

// light builds the scene object of a light.
func (c *converter) light(name string) sceneformat.ObjectDoc {
	src := c.s.Objects[name]
	l := c.s.Lights[src.Light]
	o := sceneformat.ObjectDoc{ID: name}
	placeObject(&o, viewWorld(c.s.WorldMatrix(name)))
	hex, peak := srgbHex(l.Color)
	ld := &sceneformat.LightDoc{Color: hex}
	ld.Intensity = sceneformat.Float32(f32(lightIntensity(l) * peak))
	switch l.Type {
	case scene.LightSun:
		ld.Kind = sceneformat.LightDirectional
		ld.Shadows = true
	case scene.LightPoint:
		ld.Kind = sceneformat.LightPoint
		ld.Shadows = true
	case scene.LightSpot:
		ld.Kind = sceneformat.LightSpot
		ld.Shadows = true
		// SpotSize is the full cone angle and SpotBlend the share of cosines between the edge and the axis over which the light fades in.
		outer := min(l.SpotSize/2, 90)
		co := math.Cos(outer * math.Pi / 180)
		inner := math.Acos(min(1, co+l.SpotBlend*(1-co))) * 180 / math.Pi
		ld.OuterCone = sceneformat.Float32(f32(outer))
		ld.InnerCone = f32(min(inner, outer*0.9999))
		if l.SpotSize > 180 {
			c.warn("light %s: spot cones are at most 180°; its %g° cone is narrowed to 180°", name, l.SpotSize)
		}
	case scene.LightArea:
		ld.Kind = sceneformat.LightArea
		w, h := l.Width, l.Height
		if l.Shape == scene.AreaDisk {
			// A square of the disk's area keeps its power and radiance.
			w = l.Radius * math.Sqrt(math.Pi)
			h = w
			c.warn("light %s: area lights are rectangles; its disk becomes a square of the same area", name)
		}
		ld.Size = [2]float32{f32(w), f32(h)}
	}
	if l.Animation != nil {
		c.warn("light %s: its keyframes are left out", name)
	}
	o.Light = ld
	return o
}

// camera builds the scene object of a camera.
func (c *converter) camera(name string, current bool) sceneformat.ObjectDoc {
	src := c.s.Objects[name]
	cam := c.s.Cameras[src.Camera]
	o := sceneformat.ObjectDoc{ID: name}
	placeObject(&o, viewWorld(c.s.WorldMatrix(name)))
	cd := &sceneformat.Camera3DDoc{Current: current}
	near, far := f32(cam.ClipStart), f32(cam.ClipEnd)
	cd.Near, cd.Far = &near, &far
	if cam.Type == scene.CameraOrthographic {
		cd.Projection = sceneformat.ProjectionOrthographic
		// OrthoScale is the view's width; the scene camera takes its height at the render's aspect.
		aspect := float64(c.s.Render.Width) / float64(c.s.Render.Height)
		cd.OrthoHeight = sceneformat.Float32(f32(cam.OrthoScale / aspect))
	} else {
		cd.Projection = sceneformat.ProjectionPerspective
		cd.FocalLength = sceneformat.Float32(f32(cam.FocalLength))
		cd.SensorWidth = sceneformat.Float32(f32(cam.SensorWidth))
		// nsgo-cycles fits the sensor width to the image's width whatever its aspect.
		cd.SensorFit = scene3d.SensorFitHorizontal
	}
	if cam.FStop > 0 {
		c.warn("camera %s: depth of field is left out", name)
	}
	if cam.Animation != nil {
		c.warn("camera %s: its keyframes are left out", name)
	}
	o.Camera = cd
	return o
}
