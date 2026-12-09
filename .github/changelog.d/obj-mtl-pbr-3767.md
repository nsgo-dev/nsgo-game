### Added

- `game/gltf`: OBJ import reads the MTL PBR extension's `Pr` and `Pm` as roughness and metallic factors, `map_Bump`, `bump` and `norm` (with `-bm`) as the normal map, and `map_Pr` and `map_Pm` as a packed metallic-roughness texture, so Blender's OBJ exports keep their metal and surface detail (#3767).
