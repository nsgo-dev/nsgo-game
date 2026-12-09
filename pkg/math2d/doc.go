// Package math2d provides small, zero-allocation 2D value types shared by game packages:
// vectors (Vec2), axis-aligned rectangles (Rect), circles (Circle), and 3×2 affine
// transforms (Affine).
//
// Coordinates use float32 to match NSGo's core geometry (core.Points, core.Point,
// core.Size, core.Bounds) and core.Drawing, with lossless conversions to and from core.
// Angles are in radians, turning from +X toward +Y (clockwise in NSGo's Y-down drawing
// coordinates).
//
// Every method rounds each product before adding it, so the arm64 compiler cannot fuse a multiply and an add into one instruction and the results are bit-for-bit the same on arm64 and amd64. Methods such as Add inline into the caller, so a product the caller passes in should be rounded with an explicit float32 conversion too: v.Add(V2(float32(x*s), float32(y*s))). Rotate and FromAngle use math.Sincos, which differs between architectures.
package math2d
