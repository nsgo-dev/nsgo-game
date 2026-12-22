// Package docpkg is a fixture for PackageDocs.
package docpkg

// Point is a place.
//
// It has two paragraphs.
type Point struct {
	// X and Y are the coordinates,
	// written on two lines.
	X float32
	Y float32
	// Label names it.
	Label string
	Other string
}

// Limits pairs a cap with its fallback.
type Limits struct {
	// Fallback, when positive, replaces Cap on the fallback path.
	Fallback int
	Cap      int
	// R, G, and B are the channels; Alpha is the opacity, and Min/Max its range.
	R, G  int
	B     int
	Alpha int
	Min   int
	Max   int
	// U, V, W hold the axes.
	U, V int
	W    int
}

type (
	// Grouped is declared in a group.
	Grouped struct{}
)
