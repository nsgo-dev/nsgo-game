package sceneformat

import "math"

// PanoramaKind selects how a panoramic camera maps the image to directions (PanoramaDoc.Kind).
type PanoramaKind string

const (
	// PanoramaEquirectangular maps the image's width to longitude and its height to latitude.
	PanoramaEquirectangular PanoramaKind = "equirectangular"
	// PanoramaFisheyeEquidistant maps the distance from the middle of the image evenly to the angle from the view direction.
	PanoramaFisheyeEquidistant PanoramaKind = "fisheye-equidistant"
	// PanoramaFisheyeEquisolid keeps solid angle in proportion to image area, as most real fisheye lenses nearly do.
	PanoramaFisheyeEquisolid PanoramaKind = "fisheye-equisolid"
	// PanoramaFisheyePolynomial takes the angle from the view direction from a measured lens's polynomial.
	PanoramaFisheyePolynomial PanoramaKind = "fisheye-polynomial"
	// PanoramaMirrorBall shows the whole sphere as a mirrored ball reflects it.
	PanoramaMirrorBall PanoramaKind = "mirror-ball"
	// PanoramaCylindrical projects from the middle of an upright cylinder around the camera.
	PanoramaCylindrical PanoramaKind = "cylindrical"
)

// PanoramaDoc makes a perspective camera panoramic in path-traced renders (Camera3DDoc.Panorama), with the options of lightbake.CameraPanorama. The camera keeps its position, orientation and near distance, while fov, zoom, lens shift and far do not apply. Angles are in degrees from the view direction, right and up positive, and a field the kind does not use is refused.
type PanoramaDoc struct {
	// Kind selects the mapping.
	Kind PanoramaKind `yaml:"kind" schema:"required,enum=equirectangular|fisheye-equidistant|fisheye-equisolid|fisheye-polynomial|mirror-ball|cylindrical"`
	// LongitudeMin and LongitudeMax are the longitudes of the image's left and right edges, for equirectangular and cylindrical; they span at most 360, and both 0 use -180 and 180.
	LongitudeMin float32 `yaml:"longitudeMin,omitempty"`
	LongitudeMax float32 `yaml:"longitudeMax,omitempty"`
	// LatitudeMin and LatitudeMax are the latitudes of the image's bottom and top edges, for equirectangular; both 0 use -90 and 90.
	LatitudeMin float32 `yaml:"latitudeMin,omitempty" schema:"minimum=-90,maximum=90"`
	LatitudeMax float32 `yaml:"latitudeMax,omitempty" schema:"minimum=-90,maximum=90"`
	// HeightMin and HeightMax are the heights of the image's bottom and top edges on a cylinder of radius 1, for cylindrical, within 10000 of the horizon; both 0 use -1 and 1.
	HeightMin float32 `yaml:"heightMin,omitempty" schema:"minimum=-10000,maximum=10000"`
	HeightMax float32 `yaml:"heightMax,omitempty" schema:"minimum=-10000,maximum=10000"`
	// FieldOfView is the full angle of view across a fisheye's circle, at most 360; 0 uses 180.
	FieldOfView float32 `yaml:"fieldOfView,omitempty" schema:"minimum=0,maximum=360"`
	// FocalLength is the focal length of fisheye-equisolid in millimetres; 0 uses 10.5.
	FocalLength float32 `yaml:"focalLength,omitempty" schema:"minimum=0"`
	// SensorSize is how many millimetres of the sensor the larger side of the image covers, for fisheye-equisolid and fisheye-polynomial; 0 uses 36.
	SensorSize float32 `yaml:"sensorSize,omitempty" schema:"minimum=0"`
	// Polynomial holds the lens coefficients of fisheye-polynomial.
	Polynomial PanoramaPolynomialDoc `yaml:"polynomial,omitempty"`
}

// PanoramaPolynomialDoc gives the angle from the view direction, in radians, as k0 + k1*r + k2*r^2 + k3*r^3 + k4*r^4 at r millimetres from the middle of the sensor (PanoramaDoc.Polynomial). Blender's coefficients are these negated. At least one of k1 to k4 must be set, and depth of field needs k1.
type PanoramaPolynomialDoc struct {
	K0 float32 `yaml:"k0,omitempty"`
	K1 float32 `yaml:"k1,omitempty"`
	K2 float32 `yaml:"k2,omitempty"`
	K3 float32 `yaml:"k3,omitempty"`
	K4 float32 `yaml:"k4,omitempty"`
}

// ShutterPosition places the time the shutter is open around a frame (MotionBlurDoc.Position).
type ShutterPosition string

const (
	// ShutterStart opens the shutter at the frame.
	ShutterStart ShutterPosition = "start"
	// ShutterCenter opens the shutter half before and half after the frame.
	ShutterCenter ShutterPosition = "center"
	// ShutterEnd closes the shutter at the frame.
	ShutterEnd ShutterPosition = "end"
)

// maxMotionBlurSteps is lightbake.MaxShutterSteps, which importing would cycle.
const maxMotionBlurSteps = 129

// MotionBlurDoc configures a camera's motion blur (Camera3DDoc.MotionBlur).
type MotionBlurDoc struct {
	// Shutter is how long the shutter is open, in frames; 0.5 is a 180 degree shutter.
	Shutter float32 `yaml:"shutter" schema:"required,exclusiveMinimum=0"`
	// Position places the open shutter around the frame; empty defaults to center.
	Position ShutterPosition `yaml:"position,omitempty" schema:"enum=start|center|end"`
	// Steps is how many times the scene is posed while the shutter is open, 2 to 129; 0 uses 3. What turns fast or swings on a joint needs more.
	Steps int `yaml:"steps,omitempty" schema:"minimum=0,maximum=129"`
}

// Interval returns when the shutter opens and closes, in frames from the one being rendered.
func (d *MotionBlurDoc) Interval() (opens, closes float64) {
	if d == nil {
		return 0, 0
	}
	s := float64(d.Shutter)
	switch d.Position {
	case ShutterStart:
		return 0, s
	case ShutterEnd:
		return -s, 0
	}
	return -s / 2, s / 2
}

func validatePanorama(p []string, where string, c *Camera3DDoc) error {
	d := c.Panorama
	if d == nil {
		return nil
	}
	var longitude, latitude, height, fov, focal, sensor, polynomial bool
	switch d.Kind {
	case PanoramaEquirectangular:
		longitude, latitude = true, true
	case PanoramaFisheyeEquidistant:
		fov = true
	case PanoramaFisheyeEquisolid:
		fov, focal, sensor = true, true, true
	case PanoramaFisheyePolynomial:
		fov, sensor, polynomial = true, true, true
	case PanoramaMirrorBall:
	case PanoramaCylindrical:
		longitude, height = true, true
	default:
		return fieldErr(at(p, "kind"), "sceneformat: %s camera panorama kind %q is invalid (want equirectangular, fisheye-equidistant, fisheye-equisolid, fisheye-polynomial, mirror-ball or cylindrical)", where, d.Kind)
	}
	if c.EffectiveProjection() != ProjectionPerspective {
		return fieldErr(p, "sceneformat: %s camera panorama needs a perspective projection", where)
	}
	inf := float32(math.Inf(1))
	k := d.Polynomial
	for _, f := range []struct {
		path   []string
		used   bool
		value  float32
		lo, hi float32
	}{
		{at(p, "longitudeMin"), longitude, d.LongitudeMin, -inf, inf},
		{at(p, "longitudeMax"), longitude, d.LongitudeMax, -inf, inf},
		{at(p, "latitudeMin"), latitude, d.LatitudeMin, -90, 90},
		{at(p, "latitudeMax"), latitude, d.LatitudeMax, -90, 90},
		{at(p, "heightMin"), height, d.HeightMin, -10000, 10000},
		{at(p, "heightMax"), height, d.HeightMax, -10000, 10000},
		{at(p, "fieldOfView"), fov, d.FieldOfView, 0, 360},
		{at(p, "focalLength"), focal, d.FocalLength, 0, inf},
		{at(p, "sensorSize"), sensor, d.SensorSize, 0, inf},
		{at(p, "polynomial", "k0"), polynomial, k.K0, -inf, inf},
		{at(p, "polynomial", "k1"), polynomial, k.K1, -inf, inf},
		{at(p, "polynomial", "k2"), polynomial, k.K2, -inf, inf},
		{at(p, "polynomial", "k3"), polynomial, k.K3, -inf, inf},
		{at(p, "polynomial", "k4"), polynomial, k.K4, -inf, inf},
	} {
		name := f.path[len(f.path)-1]
		if f.value != 0 && !f.used {
			return fieldErr(f.path, "sceneformat: %s camera panorama kind %s does not use %s", where, d.Kind, name)
		}
		if !isFinite(f.value) || f.value < f.lo || f.value > f.hi {
			return fieldErr(f.path, "sceneformat: %s camera panorama %s %v must be finite and within %v..%v", where, name, f.value, f.lo, f.hi)
		}
	}
	for _, r := range []struct {
		name   string
		lo, hi float32
	}{{"longitudeMax", d.LongitudeMin, d.LongitudeMax}, {"latitudeMax", d.LatitudeMin, d.LatitudeMax}, {"heightMax", d.HeightMin, d.HeightMax}} {
		if (r.lo != 0 || r.hi != 0) && r.lo >= r.hi {
			return fieldErr(at(p, r.name), "sceneformat: %s camera panorama %s %v must be greater than the lower bound %v", where, r.name, r.hi, r.lo)
		}
	}
	if float64(d.LongitudeMax)-float64(d.LongitudeMin) > 360 {
		return fieldErr(at(p, "longitudeMax"), "sceneformat: %s camera panorama longitudes %v..%v must span at most 360 degrees", where, d.LongitudeMin, d.LongitudeMax)
	}
	if polynomial && k.K1 == 0 {
		if k.K2 == 0 && k.K3 == 0 && k.K4 == 0 {
			return fieldErr(at(p, "polynomial"), "sceneformat: %s camera panorama polynomial needs one of k1 to k4", where)
		}
		if c.DOF != nil {
			return fieldErr(at(p, "polynomial", "k1"), "sceneformat: %s camera depth of field needs a panorama polynomial with k1, which scales its blur", where)
		}
	}
	return nil
}

func validateMotionBlur(p []string, where string, d *MotionBlurDoc) error {
	if d == nil {
		return nil
	}
	if !isFinite(d.Shutter) || d.Shutter <= 0 {
		return fieldErr(at(p, "shutter"), "sceneformat: %s camera motionBlur shutter %v must be finite and positive", where, d.Shutter)
	}
	switch d.Position {
	case "", ShutterStart, ShutterCenter, ShutterEnd:
	default:
		return fieldErr(at(p, "position"), "sceneformat: %s camera motionBlur position %q is invalid (want start, center or end)", where, d.Position)
	}
	if d.Steps != 0 && (d.Steps < 2 || d.Steps > maxMotionBlurSteps) {
		return fieldErr(at(p, "steps"), "sceneformat: %s camera motionBlur steps %d must be 0 or within 2..%d", where, d.Steps, maxMotionBlurSteps)
	}
	return nil
}
