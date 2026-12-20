// Package physics3dgltf is experimental: its API and documented formats may change in a minor release; see https://nsgo.games/docs/stability/.
//
// Package physics3dgltf builds github.com/nsgo-dev/nsgo-game/pkg/physics3d colliders from glTF documents loaded by github.com/nsgo-dev/nsgo-game/pkg/gltf: triangle meshes from primitives, meshes and nodes, static bodies from collider nodes (-col, -colonly, -boxcol, -spherecol, -capsulecol, -convcol and their -only forms, or extras.collider), and one body's shape gathered from several collider nodes. Keeping it separate lets headless simulations, dedicated servers and replay verifiers import pkg/physics3d without linking the glTF, Draco, meshopt, image, YAML, STL and OBJ loaders.
package physics3dgltf
