# CSG shading contract

CSG scene records now carry explicit shading intent and crease angle. The values are validated at load time and included in the scenemodel subtree hash so changing authoring intent invalidates cached meshes. Mesh normal generation remains unchanged in this focused contract change; runtime shading behavior can build on the stable fields.
