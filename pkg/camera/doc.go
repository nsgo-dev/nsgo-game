// Package camera is experimental: its API and documented behavior may change in a minor release; see https://nsgo.games/docs/stability/.
//
// Package camera arbitrates between virtual cameras for 2D ([tilemap.Camera]) and 3D ([scene3d.Camera]) scenes with priorities, soloing, curved and per-pair blends (including smooth interruption mid-blend), target-group framing, 2D rectangle/convex-polygon and 3D box/convex confiners, and additive noise-driven impulse shake scaled by reduced-motion accessibility preferences.
package camera
