// Package cycles3d is experimental: its API and documented formats may change in a minor release; see https://nsgo.games/docs/stability/.
//
// Package cycles3d converts nsgo-cycles scenes (github.com/oneo-dev/nsgo-cycles) into NSGo Game assets at build time, and bakes their lightmaps with the nsgo-cycles path tracer.
//
// [Convert] reads a scene document and writes three kinds of files that games load with the packages they already use, so a game links nothing from nsgo-cycles:
//
//   - A GLB model holding every visible mesh and curve object as a root node named after the object, evaluated with its modifiers at render settings, converted from nsgo-cycles' Z-up frame to Y up, with Principled BSDF materials mapped to glTF metallic-roughness and textures embedded.
//   - A version 4 scene file (package sceneformat) with one object per mesh object drawing its node of the model (model and modelNode), one per light, one per camera with the render camera current, and the world color as sky and ambient light. Light power in watts, and sun irradiance, become the rasterizer's intensity.
//   - With [Options].Bake, one lightmap per mesh object that has a UV map, baked as diffuse light divided by diffuse color, the factor a lightmap multiplies base color by, as an RGBM PNG or Radiance HDR file, and a *.lightmaps.yaml sidecar (render3d.LightmapSidecarDoc) that binds every part of the object to it. Baked objects carry lightmap.static and lights bake: static, so scenemodel.Renderer does not light baked surfaces a second time.
//
// The scene file then builds and draws like any other:
//
//	res, err := cycles3d.Convert(ctx, src, cycles3d.Options{Name: "room", Dir: "assets/room", Bake: &cycles3d.BakeOptions{}})
//	...
//	err = res.WriteDir(projectRoot)
//	...
//	doc, _ := sceneformat.Parse(res.Files[res.ScenePath])
//	built, err := scenemodel.Build(doc, scene3d.NewScene().Root(), scenemodel.NewAssets(os.DirFS(projectRoot)))
//
// The cyclesimport command in this module runs the conversion from the command line.
//
// This package lives in a module of its own, outside the repository's go.work, so the root module github.com/nsgo-dev/game never requires nsgo-cycles, and release builds never link the path tracer.
package cycles3d
