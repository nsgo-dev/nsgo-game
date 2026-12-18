package render3d

import (
	"math"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
)

// The Kelvin range BlackbodyColor accepts; inputs outside it are clamped to the nearer end. sceneformat validates a light's temperature against the same bounds.
const (
	blackbodyMinKelvin = 1000
	blackbodyMaxKelvin = 40000
)

// BlackbodyColor returns the color of a Planckian (blackbody) radiator at kelvin as a linear-sRGB tint (Rec. 709 primaries, D65 white), normalized so its largest channel is exactly 1.
//
// It integrates Planck's law against the CIE 1931 2-degree color matching functions (cie1931CMF), converts the XYZ result to linear sRGB and clamps negative channels to 0 (below about 2000 K the blackbody locus lies outside the sRGB gamut, so blue goes to 0). kelvin is clamped to [1000, 40000], and NaN gives 1000. The function is pure float64 arithmetic with math.Expm1, so a given kelvin always yields the same bits and headless renders stay reproducible. Multiply a light's linear color by the result to tint it; the largest channel being 1 keeps the light's intensity meaning the same.
func BlackbodyColor(kelvin float32) math3d.Vec3 {
	t := float64(kelvin)
	if !(t >= blackbodyMinKelvin) {
		t = blackbodyMinKelvin
	}
	if t > blackbodyMaxKelvin {
		t = blackbodyMaxKelvin
	}
	// Second radiation constant hc/k in metre-kelvins (CODATA 2018). The first constant cancels out in the normalization.
	const c2 = 1.438776877e-2
	var x, y, z float64
	for i, cmf := range cie1931CMF {
		lambda := float64(cie1931FirstNM+i*cie1931StepNM) * 1e-9
		l2 := lambda * lambda
		p := 1 / (l2 * l2 * lambda * math.Expm1(c2/(lambda*t)))
		x += p * cmf[0]
		y += p * cmf[1]
		z += p * cmf[2]
	}
	// XYZ to linear sRGB (IEC 61966-2-1 primaries, D65 white).
	r := max(0, 3.2404542*x-1.5371385*y-0.4985314*z)
	g := max(0, -0.9692660*x+1.8760108*y+0.0415560*z)
	b := max(0, 0.0556434*x-0.2040259*y+1.0572252*z)
	m := max(r, g, b)
	return math3d.Vec3{X: float32(r / m), Y: float32(g / m), Z: float32(b / m)}
}

// The wavelength of cie1931CMF's first row and the spacing between rows, in nanometres.
const (
	cie1931FirstNM = 360
	cie1931StepNM  = 5
)

// cie1931CMF holds the CIE 1931 2-degree standard observer color matching functions x̄, ȳ, z̄ from 360 to 830 nm in 5 nm steps, as published by the CIE and mirrored by the Colour & Vision Research Laboratory (cvrl.org, ciexyz31.csv).
var cie1931CMF = [...][3]float64{
	{0.0001299, 0.000003917, 0.0006061},  // 360 nm
	{0.0002321, 0.000006965, 0.001086},   // 365 nm
	{0.0004149, 0.00001239, 0.001946},    // 370 nm
	{0.0007416, 0.00002202, 0.003486},    // 375 nm
	{0.001368, 0.000039, 0.006450001},    // 380 nm
	{0.002236, 0.000064, 0.01054999},     // 385 nm
	{0.004243, 0.00012, 0.02005001},      // 390 nm
	{0.00765, 0.000217, 0.03621},         // 395 nm
	{0.01431, 0.000396, 0.06785001},      // 400 nm
	{0.02319, 0.00064, 0.1102},           // 405 nm
	{0.04351, 0.00121, 0.2074},           // 410 nm
	{0.07763, 0.00218, 0.3713},           // 415 nm
	{0.13438, 0.004, 0.6456},             // 420 nm
	{0.21477, 0.0073, 1.0390501},         // 425 nm
	{0.2839, 0.0116, 1.3856},             // 430 nm
	{0.3285, 0.01684, 1.62296},           // 435 nm
	{0.34828, 0.023, 1.74706},            // 440 nm
	{0.34806, 0.0298, 1.7826},            // 445 nm
	{0.3362, 0.038, 1.77211},             // 450 nm
	{0.3187, 0.048, 1.7441},              // 455 nm
	{0.2908, 0.06, 1.6692},               // 460 nm
	{0.2511, 0.0739, 1.5281},             // 465 nm
	{0.19536, 0.09098, 1.28764},          // 470 nm
	{0.1421, 0.1126, 1.0419},             // 475 nm
	{0.09564, 0.13902, 0.8129501},        // 480 nm
	{0.05795001, 0.1693, 0.6162},         // 485 nm
	{0.03201, 0.20802, 0.46518},          // 490 nm
	{0.0147, 0.2586, 0.3533},             // 495 nm
	{0.0049, 0.323, 0.272},               // 500 nm
	{0.0024, 0.4073, 0.2123},             // 505 nm
	{0.0093, 0.503, 0.1582},              // 510 nm
	{0.0291, 0.6082, 0.1117},             // 515 nm
	{0.06327, 0.71, 0.07824999},          // 520 nm
	{0.1096, 0.7932, 0.05725001},         // 525 nm
	{0.1655, 0.862, 0.04216},             // 530 nm
	{0.2257499, 0.9148501, 0.02984},      // 535 nm
	{0.2904, 0.954, 0.0203},              // 540 nm
	{0.3597, 0.9803, 0.0134},             // 545 nm
	{0.4334499, 0.9949501, 0.008749999},  // 550 nm
	{0.5120501, 1.0, 0.005749999},        // 555 nm
	{0.5945, 0.995, 0.0039},              // 560 nm
	{0.6784, 0.9786, 0.002749999},        // 565 nm
	{0.7621, 0.952, 0.0021},              // 570 nm
	{0.8425, 0.9154, 0.0018},             // 575 nm
	{0.9163, 0.87, 0.001650001},          // 580 nm
	{0.9786, 0.8163, 0.0014},             // 585 nm
	{1.0263, 0.757, 0.0011},              // 590 nm
	{1.0567, 0.6949, 0.001},              // 595 nm
	{1.0622, 0.631, 0.0008},              // 600 nm
	{1.0456, 0.5668, 0.0006},             // 605 nm
	{1.0026, 0.503, 0.00034},             // 610 nm
	{0.9384, 0.4412, 0.00024},            // 615 nm
	{0.8544499, 0.381, 0.00019},          // 620 nm
	{0.7514, 0.321, 0.0001},              // 625 nm
	{0.6424, 0.265, 0.00004999999},       // 630 nm
	{0.5419, 0.217, 0.00003},             // 635 nm
	{0.4479, 0.175, 0.00002},             // 640 nm
	{0.3608, 0.1382, 0.00001},            // 645 nm
	{0.2835, 0.107, 0.0},                 // 650 nm
	{0.2187, 0.0816, 0.0},                // 655 nm
	{0.1649, 0.061, 0.0},                 // 660 nm
	{0.1212, 0.04458, 0.0},               // 665 nm
	{0.0874, 0.032, 0.0},                 // 670 nm
	{0.0636, 0.0232, 0.0},                // 675 nm
	{0.04677, 0.017, 0.0},                // 680 nm
	{0.0329, 0.01192, 0.0},               // 685 nm
	{0.0227, 0.00821, 0.0},               // 690 nm
	{0.01584, 0.005723, 0.0},             // 695 nm
	{0.01135916, 0.004102, 0.0},          // 700 nm
	{0.008110916, 0.002929, 0.0},         // 705 nm
	{0.005790346, 0.002091, 0.0},         // 710 nm
	{0.004109457, 0.001484, 0.0},         // 715 nm
	{0.002899327, 0.001047, 0.0},         // 720 nm
	{0.00204919, 0.00074, 0.0},           // 725 nm
	{0.001439971, 0.00052, 0.0},          // 730 nm
	{0.0009999493, 0.0003611, 0.0},       // 735 nm
	{0.0006900786, 0.0002492, 0.0},       // 740 nm
	{0.0004760213, 0.0001719, 0.0},       // 745 nm
	{0.0003323011, 0.00012, 0.0},         // 750 nm
	{0.0002348261, 0.0000848, 0.0},       // 755 nm
	{0.0001661505, 0.00006, 0.0},         // 760 nm
	{0.000117413, 0.0000424, 0.0},        // 765 nm
	{0.00008307527, 0.00003, 0.0},        // 770 nm
	{0.00005870652, 0.0000212, 0.0},      // 775 nm
	{0.00004150994, 0.00001499, 0.0},     // 780 nm
	{0.00002935326, 0.0000106, 0.0},      // 785 nm
	{0.00002067383, 0.0000074657, 0.0},   // 790 nm
	{0.00001455977, 0.0000052578, 0.0},   // 795 nm
	{0.00001025398, 0.0000037029, 0.0},   // 800 nm
	{0.000007221456, 0.0000026078, 0.0},  // 805 nm
	{0.000005085868, 0.0000018366, 0.0},  // 810 nm
	{0.000003581652, 0.0000012934, 0.0},  // 815 nm
	{0.000002522525, 0.00000091093, 0.0}, // 820 nm
	{0.000001776509, 0.00000064153, 0.0}, // 825 nm
	{0.000001251141, 0.00000045181, 0.0}, // 830 nm
}
