### Fixed

- `pkg/gltf`: concave faces of OBJ and PLY models are triangulated inside their outline instead of as a fan that webs over notches and joined holes, and the FBX, Collada and USD importers do the same for faces of many corners (#5277).
