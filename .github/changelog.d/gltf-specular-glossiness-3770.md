### Added

- `gltf`: files that list `KHR_materials_pbrSpecularGlossiness` in `extensionsRequired` load, and a material that has only specular-glossiness is converted to metallic-roughness at load time (diffuse becomes base colour, `1 - glossiness` becomes roughness, metallic is solved from diffuse and specular) instead of falling back to the default factors, with `Material.ConvertedFrom` naming the extension (#3770).
