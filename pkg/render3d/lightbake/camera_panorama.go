package lightbake

import (
	"errors"
	"fmt"
	"math"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
)

const (
	// MaxFisheyeFieldOfView is the largest CameraPanorama.FieldOfView RenderCamera accepts, in radians: the whole sphere.
	MaxFisheyeFieldOfView = 2 * math.Pi
	// MaxCylinderHeight is the largest magnitude of CameraPanorama.HeightMin and HeightMax RenderCamera accepts.
	MaxCylinderHeight = 1e4
)

// PanoramaKind selects how [CameraPanorama] maps the image to directions around the camera.
type PanoramaKind uint8

const (
	// PanoramaNone keeps the camera's own projection.
	PanoramaNone PanoramaKind = iota
	// PanoramaEquirectangular maps the image's width to longitude and its height to latitude, both evenly. With the default ranges a 2:1 image covers the whole sphere, and one taken by an upright camera looking along +X is laid out as render3d.CubemapFromHDREquirectangular reads it.
	PanoramaEquirectangular
	// PanoramaFisheyeEquidistant maps the distance from the middle of the image evenly to the angle from the view direction. FieldOfView fills the largest circle that fits in the image.
	PanoramaFisheyeEquidistant
	// PanoramaFisheyeEquisolid keeps solid angle in proportion to image area, as most real fisheye lenses nearly do: the angle from the view direction is 2*asin(r / (2*FocalLength)) at r millimeters from the middle of the sensor.
	PanoramaFisheyeEquisolid
	// PanoramaFisheyePolynomial takes the angle from the view direction from Polynomial, to match a measured lens. Only FieldOfView bounds the image, so where a fit turns back beyond the radii it was measured for, a FieldOfView it should not reach can show a second ring outside the circle.
	PanoramaFisheyePolynomial
	// PanoramaMirrorBall shows the whole sphere squeezed into a disk as a mirrored ball reflects it to a distant viewer, the camera's view direction in the middle and the opposite one around the rim. The camera's right stays on the right, so the image is a photograph of such a ball flipped left to right. The ball fills the largest circle that fits in the image.
	PanoramaMirrorBall
	// PanoramaCylindrical projects from the middle of an upright cylinder of radius 1 around the camera: longitude is even over the image's width and height on the cylinder over its height, so vertical lines stay straight.
	PanoramaCylindrical
)

// String returns the kind's name.
func (k PanoramaKind) String() string {
	switch k {
	case PanoramaNone:
		return "none"
	case PanoramaEquirectangular:
		return "equirectangular"
	case PanoramaFisheyeEquidistant:
		return "fisheye-equidistant"
	case PanoramaFisheyeEquisolid:
		return "fisheye-equisolid"
	case PanoramaFisheyePolynomial:
		return "fisheye-polynomial"
	case PanoramaMirrorBall:
		return "mirror-ball"
	case PanoramaCylindrical:
		return "cylindrical"
	}
	return fmt.Sprintf("PanoramaKind(%d)", uint8(k))
}

// circular reports whether the kind draws a disk and leaves the image around it empty.
func (k PanoramaKind) circular() bool {
	return k == PanoramaMirrorBall || k.fisheye()
}

func (k PanoramaKind) fisheye() bool {
	return k == PanoramaFisheyeEquidistant || k == PanoramaFisheyeEquisolid || k == PanoramaFisheyePolynomial
}

// CameraPanorama replaces the camera's projection with a panoramic one, as Cycles' panoramic camera does. The zero value keeps the projection.
//
// The camera must be perspective, and gives a panorama its position and orientation, the near distance rays start at, and its Region and Jitter; its field of view, aspect ratio, lens shift and far distance do not apply. Angles are in radians: longitude 0 is the view direction and grows to the right, and latitude grows upward from the camera's horizon. Fisheye and mirror-ball pixels are square, and pixels outside their circle are transparent black (see [CameraImage.Alpha]). A field Kind does not use must stay zero.
type CameraPanorama struct {
	// Kind selects the mapping.
	Kind PanoramaKind
	// LongitudeMin and LongitudeMax are the longitudes of the image's left and right edges, for PanoramaEquirectangular and PanoramaCylindrical. They span at most a full turn; both 0 uses -Pi..Pi.
	LongitudeMin, LongitudeMax float64
	// LatitudeMin and LatitudeMax are the latitudes of the image's bottom and top edges, for PanoramaEquirectangular, within -Pi/2..Pi/2; both 0 uses all of it.
	LatitudeMin, LatitudeMax float64
	// HeightMin and HeightMax are the heights of the image's bottom and top edges on the cylinder of radius 1, for PanoramaCylindrical, within MaxCylinderHeight of the horizon; both 0 uses -1..1, which sees 45 degrees up and down.
	HeightMin, HeightMax float64
	// FieldOfView is the full angle of view across a fisheye's circle, at most MaxFisheyeFieldOfView; 0 uses Pi. The equisolid and polynomial kinds take their scale from the lens, so there it only cuts the circle off.
	FieldOfView float64
	// FocalLength is the focal length of PanoramaFisheyeEquisolid in millimeters; 0 uses 10.5.
	FocalLength float64
	// SensorSize is how many millimeters of the sensor the larger side of the image covers, for PanoramaFisheyeEquisolid and PanoramaFisheyePolynomial, as scene3d.SensorFitAuto fits a sensor's width; 0 uses 36.
	SensorSize float64
	// Polynomial holds the coefficients k0 to k4 of PanoramaFisheyePolynomial, which give the angle from the view direction as k0 + k1*r + k2*r^2 + k3*r^3 + k4*r^4 at r millimeters from the middle of the sensor. Blender's coefficients are these negated.
	Polynomial [5]float64
}

// normalized validates p and fills in its defaults.
func (p CameraPanorama) normalized() (CameraPanorama, error) {
	k := p.Kind
	if k > PanoramaCylindrical {
		return p, fmt.Errorf("lightbake: unknown panorama kind %d", k)
	}
	for _, f := range [...]struct {
		name string
		used bool
		v    []float64
	}{
		{"LongitudeMin/LongitudeMax", k == PanoramaEquirectangular || k == PanoramaCylindrical, []float64{p.LongitudeMin, p.LongitudeMax}},
		{"LatitudeMin/LatitudeMax", k == PanoramaEquirectangular, []float64{p.LatitudeMin, p.LatitudeMax}},
		{"HeightMin/HeightMax", k == PanoramaCylindrical, []float64{p.HeightMin, p.HeightMax}},
		{"FieldOfView", k.fisheye(), []float64{p.FieldOfView}},
		{"FocalLength", k == PanoramaFisheyeEquisolid, []float64{p.FocalLength}},
		{"SensorSize", k == PanoramaFisheyeEquisolid || k == PanoramaFisheyePolynomial, []float64{p.SensorSize}},
		{"Polynomial", k == PanoramaFisheyePolynomial, p.Polynomial[:]},
	} {
		for _, v := range f.v {
			if math.IsNaN(v) || math.IsInf(v, 0) {
				return p, fmt.Errorf("lightbake: panorama %s %v must be finite", f.name, f.v)
			}
			if v != 0 && !f.used {
				return p, fmt.Errorf("lightbake: panorama kind %v does not use %s", k, f.name)
			}
		}
	}
	// slack lets bounds converted from degrees pass in spite of rounding.
	const slack = 1e-9
	fill := func(lo, hi *float64, defLo, defHi float64) {
		if *lo == 0 && *hi == 0 {
			*lo, *hi = defLo, defHi
		}
	}
	switch k {
	case PanoramaEquirectangular, PanoramaCylindrical:
		fill(&p.LongitudeMin, &p.LongitudeMax, -math.Pi, math.Pi)
		if span := p.LongitudeMax - p.LongitudeMin; !(span > 0 && span <= 2*math.Pi+slack) {
			return p, fmt.Errorf("lightbake: panorama longitudes %v..%v must increase by at most a full turn", p.LongitudeMin, p.LongitudeMax)
		}
		if k == PanoramaCylindrical {
			fill(&p.HeightMin, &p.HeightMax, -1, 1)
			if !(p.HeightMin < p.HeightMax && p.HeightMin >= -MaxCylinderHeight && p.HeightMax <= MaxCylinderHeight) {
				return p, fmt.Errorf("lightbake: panorama heights %v..%v must increase within %v..%v", p.HeightMin, p.HeightMax, -MaxCylinderHeight, MaxCylinderHeight)
			}
			break
		}
		fill(&p.LatitudeMin, &p.LatitudeMax, -math.Pi/2, math.Pi/2)
		if !(p.LatitudeMin < p.LatitudeMax && p.LatitudeMin >= -math.Pi/2-slack && p.LatitudeMax <= math.Pi/2+slack) {
			return p, fmt.Errorf("lightbake: panorama latitudes %v..%v must increase within -Pi/2..Pi/2", p.LatitudeMin, p.LatitudeMax)
		}
	case PanoramaFisheyeEquidistant, PanoramaFisheyeEquisolid, PanoramaFisheyePolynomial:
		if p.FieldOfView == 0 {
			p.FieldOfView = math.Pi
		}
		if !(p.FieldOfView > 0 && p.FieldOfView <= MaxFisheyeFieldOfView+slack) {
			return p, fmt.Errorf("lightbake: panorama field of view %v must be within 0..2*Pi", p.FieldOfView)
		}
		if k == PanoramaFisheyeEquidistant {
			break
		}
		if p.SensorSize == 0 {
			p.SensorSize = 36
		}
		if !(p.SensorSize > 0) {
			return p, fmt.Errorf("lightbake: panorama sensor size %v must be positive", p.SensorSize)
		}
		if k == PanoramaFisheyeEquisolid {
			if p.FocalLength == 0 {
				p.FocalLength = 10.5
			}
			if !(p.FocalLength > 0) {
				return p, fmt.Errorf("lightbake: panorama focal length %v must be positive", p.FocalLength)
			}
		} else if [4]float64(p.Polynomial[1:]) == [4]float64{} {
			return p, errors.New("lightbake: panorama polynomial needs a coefficient of r, r^2, r^3 or r^4")
		}
	}
	return p, nil
}

func (o *CameraRenderOptions) validatePanorama() error {
	p, err := o.Panorama.normalized()
	if err != nil {
		return err
	}
	o.Panorama = p
	if o.DepthOfField == nil {
		return nil
	}
	switch {
	case p.Kind == PanoramaEquirectangular || p.Kind == PanoramaMirrorBall:
		return fmt.Errorf("lightbake: panorama kind %v has no lens, so it cannot be combined with DepthOfField", p.Kind)
	case p.Kind == PanoramaFisheyePolynomial && p.Polynomial[1] == 0:
		return errors.New("lightbake: DepthOfField needs a panorama polynomial with a coefficient of r, which scales its blur")
	}
	return nil
}

// checkCamera refuses the cameras whose view has no single eye point to look around from, or clips by a matrix a panorama cannot follow.
func (p CameraPanorama) checkCamera(cam *scene3d.Camera) error {
	if p.Kind == PanoramaNone {
		return nil
	}
	if cam.Projection.Kind != scene3d.ProjectionPerspective {
		return errors.New("lightbake: a panorama needs a perspective camera")
	}
	if cam.Projection.HasCustomMatrix {
		return errors.New("lightbake: a panorama cannot be combined with a custom projection matrix")
	}
	return nil
}

// facing returns the camera a label or sprite at pos turns toward. Those that face the view plane would be seen edge-on beside a panoramic camera, whose image has no single plane, so each gets the plane across its own line of sight.
func (p CameraPanorama) facing(cam *scene3d.Camera, pos math3d.Vec3) *scene3d.Camera {
	to := pos.Sub(cam.Pos)
	if p.Kind == PanoramaNone || !(to.LenSq() > 1e-12) {
		return cam
	}
	turned := *cam
	turned.Rot = math3d.LookRotation(to, cam.Up())
	return &turned
}

// panoramaCamera makes the primary rays of a panorama.
type panoramaCamera struct {
	CameraPanorama
	eye, right, up, forward math3d.Vec3
	near                    float32
	// x0 and y0 are what turns a position in the image, in pixels from its top left, into one relative to the middle of the full frame, y down.
	x0, y0 float64
	// width and height are the full frame's size in pixels.
	width, height float64
	// scale is the size of a pixel of a circular kind: in radii of the circle, or in millimeters on the sensor.
	scale float64
	// radius is that of the circle of a circular kind but the polynomial, in the same units.
	radius float64
	// lens holds, in the X of dx and the Y of dy, the half width and half height of the lens opening in world units, and focus the distance from the eye that is sharp.
	lens  cameraLens
	alpha []float32
}

// newPanoramaCamera returns the camera of opts.Panorama, which must be normalized and have passed checkCamera.
func newPanoramaCamera(cam *scene3d.Camera, opts CameraRenderOptions) *panoramaCamera {
	p := &panoramaCamera{
		CameraPanorama: opts.Panorama,
		eye:            cam.Pos, right: cam.Right(), up: cam.Up(), forward: cam.Forward(),
		near:  cam.Projection.Near,
		width: float64(opts.Width), height: float64(opts.Height),
	}
	if !(p.near > 0) || !isFinite32(p.near) {
		// The default scene3d.Projection.Matrix applies.
		p.near = 0.1
	}
	r := cam.Projection.Region
	if r.IsFull() || r.Validate() != nil {
		r = scene3d.FullRegion()
	}
	p.width /= float64(r.MaxX) - float64(r.MinX)
	p.height /= float64(r.MaxY) - float64(r.MinY)
	p.x0 = (float64(r.MinX) - 0.5) * p.width
	p.y0 = (float64(r.MinY) - 0.5) * p.height
	if j := cam.Projection.Jitter; isFinite32(j.X) {
		p.x0 -= float64(j.X) / 2 * p.width
	}
	if j := cam.Projection.Jitter; isFinite32(j.Y) {
		p.y0 += float64(j.Y) / 2 * p.height
	}
	switch p.Kind {
	case PanoramaFisheyeEquidistant:
		p.scale, p.radius = 2/min(p.width, p.height), 1
	case PanoramaFisheyeEquisolid:
		p.scale = p.SensorSize / max(p.width, p.height)
		p.radius = 2 * p.FocalLength * math.Sin(p.FieldOfView/4)
	case PanoramaFisheyePolynomial:
		p.scale = p.SensorSize / max(p.width, p.height)
	case PanoramaMirrorBall:
		p.scale, p.radius = 2/min(p.width, p.height), 1
	}
	d := opts.DepthOfField
	if d == nil || (d.MaxBlurRadius == 0 && d.LensBlur == 0) || d.FocusDistance <= p.near {
		return p
	}
	// As newCameraLens: LensBlur is the blur radius at infinity as a fraction of the frame's height, and MaxBlurRadius the one in pixels a focus range behind the focus. A lens of radius a blurs by a*(1/focus - 1/distance) radians.
	focus := float64(d.FocusDistance)
	size := float64(d.MaxBlurRadius) * focus * (focus + float64(d.FocusRange)) / float64(d.FocusRange)
	if d.LensBlur > 0 {
		size = float64(d.LensBlur) * p.height * focus
	}
	stepX, stepY := p.axisSteps()
	p.lens = cameraLens{enabled: true, focus: d.FocusDistance, dx: math3d.Vec3{X: float32(size * stepX)}, dy: math3d.Vec3{Y: float32(size * stepY)}}
	opts.Aperture.apply(&p.lens)
	return p
}

// axisSteps returns the angles a pixel spans across and up the image, on the axis of a fisheye or the horizon of a cylinder; both are 0 for a kind without a lens.
func (p *panoramaCamera) axisSteps() (x, y float64) {
	switch p.Kind {
	case PanoramaFisheyeEquidistant:
		x = p.scale * p.FieldOfView / 2
	case PanoramaFisheyeEquisolid:
		x = p.scale / p.FocalLength
	case PanoramaFisheyePolynomial:
		x = p.scale * math.Abs(p.Polynomial[1])
	case PanoramaCylindrical:
		return (p.LongitudeMax - p.LongitudeMin) / p.width, (p.HeightMax - p.HeightMin) / p.height
	}
	return x, x
}

// direction returns the direction seen at (x, y) pixels from the middle of the full frame, y down, as unit components along the camera's right, up and forward. It reports false outside the circle of a circular kind.
func (p *panoramaCamera) direction(x, y float64) (r, u, f float64, ok bool) {
	switch p.Kind {
	case PanoramaEquirectangular, PanoramaCylindrical:
		tx, ty := x/p.width+0.5, y/p.height+0.5
		s, c := math.Sincos(p.LongitudeMin + (p.LongitudeMax-p.LongitudeMin)*tx)
		if p.Kind == PanoramaCylindrical {
			h := p.HeightMax - (p.HeightMax-p.HeightMin)*ty
			k := 1 / math.Hypot(1, h)
			return s * k, h * k, c * k, true
		}
		// A sample a wide pixel filter takes beyond a pole comes down on the other side of it.
		sinLat, cosLat := math.Sincos(p.LatitudeMax - (p.LatitudeMax-p.LatitudeMin)*ty)
		return s * cosLat, sinLat, c * cosLat, true
	}
	x, y = x*p.scale, -y*p.scale
	d := math.Hypot(x, y)
	// k is the sine of the angle from the view direction over d.
	var k, cos float64
	switch p.Kind {
	case PanoramaFisheyePolynomial:
		c := &p.Polynomial
		angle := c[0] + d*(c[1]+d*(c[2]+d*(c[3]+d*c[4])))
		if !(math.Abs(angle) <= p.FieldOfView/2) {
			return 0, 0, 0, false
		}
		if d == 0 {
			return 0, 0, 1, true
		}
		k, cos = math.Sincos(angle)
		k /= d
	case PanoramaFisheyeEquidistant:
		if d > p.radius {
			return 0, 0, 0, false
		}
		if d == 0 {
			return 0, 0, 1, true
		}
		k, cos = math.Sincos(d * p.FieldOfView / 2)
		k /= d
	default:
		if d > p.radius {
			return 0, 0, 0, false
		}
		// The reflection in a mirrored ball is the equisolid mapping that shows the whole sphere, that is of focal length 1/2 in radii.
		diameter := 1.0
		if p.Kind == PanoramaFisheyeEquisolid {
			diameter = 2 * p.FocalLength
		}
		half := min(d/diameter, 1)
		k, cos = 2*math.Sqrt(1-half*half)/diameter, 1-2*half*half
	}
	return x * k, y * k, cos, true
}

// sample returns the ray through (sx, sy), in pixels from the top left of the image. It reports false outside the circle, where it draws no lens numbers.
func (p *panoramaCamera) sample(sx, sy float32, rng *texelRNG) (Ray, bool) {
	r, u, f, ok := p.direction(p.x0+float64(sx), p.y0+float64(sy))
	if !ok {
		return Ray{}, false
	}
	dir := p.world(r, u, f).Norm()
	if !p.lens.enabled {
		return Ray{Origin: p.eye.Add(dir.Scale(p.near)), Dir: dir}, true
	}
	rng.open(setLens, 2)
	radius := math.Sqrt(float64(rng.float32()))
	s, c := p.lens.polygon.rim(float64(rng.float32()))
	ar, au, af, br, bu, bf := p.lensAxes(r, u, f)
	a, b := radius*c*float64(p.lens.dx.X), radius*s*float64(p.lens.dy.Y)
	offset := p.world(a*ar+b*br, a*au+b*bu, a*af+b*bf)
	// Every ray through the lens meets the central one at the focus distance.
	dir = dir.Scale(p.lens.focus).Sub(offset).Norm()
	return Ray{Origin: p.eye.Add(offset).Add(dir.Scale(p.near)), Dir: dir}, true
}

// lensAxes returns the axes of a lens that faces the direction (r, u, f), its right and then its up, so the bokeh keeps its shape all over the image. A cylinder's lens turns about the vertical and then tilts; a fisheye's tilts straight away from the view direction, which keeps the image's own right and up.
func (p *panoramaCamera) lensAxes(r, u, f float64) (ar, au, af, br, bu, bf float64) {
	if p.Kind == PanoramaCylindrical {
		// A cylinder never looks straight up or down.
		k := 1 / math.Hypot(r, f)
		return f * k, 0, -r * k, -u * r * k, 1 / k, -u * f * k
	}
	if f < -1+1e-9 {
		return -1, 0, 0, 0, 1, 0
	}
	k := 1 / (1 + f)
	return 1 - r*r*k, -r * u * k, -r, -r * u * k, 1 - u*u*k, -u
}

func (p *panoramaCamera) world(r, u, f float64) math3d.Vec3 {
	return p.right.Scale(float32(r)).Add(p.up.Scale(float32(u))).Add(p.forward.Scale(float32(f)))
}

// panoramaCoverage counts the samples of a pixel that fell inside the image circle. It does nothing for a camera without one.
type panoramaCoverage struct {
	alpha    []float32
	covered  int
	variance cameraVariance
}

func newPanoramaCoverage(p *panoramaCamera) panoramaCoverage {
	if p == nil {
		return panoramaCoverage{}
	}
	return panoramaCoverage{alpha: p.alpha}
}

// add records sample n, counted from 1, and reports whether the coverage is known within target, as cameraVariance judges the color; a target of 0 never asks.
func (c *panoramaCoverage) add(seen bool, n int, target float64) bool {
	if c.alpha == nil {
		return true
	}
	var a float32
	if seen {
		c.covered++
		a = 1
	}
	return target > 0 && c.variance.converged(math3d.Vec3{X: a, Y: a, Z: a}, n, target)
}

func (c *panoramaCoverage) write(pixel, samples int) {
	if c.alpha != nil {
		c.alpha[pixel] = float32(c.covered) / float32(samples)
	}
}
