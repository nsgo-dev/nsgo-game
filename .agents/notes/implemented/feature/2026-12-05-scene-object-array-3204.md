# Scene object array repetition

Scene format version 4 adds `ObjectDoc.Array` and `ObjectOverride.Array` as a text YAML object containing a bounded count and fixed offset, rotation, and pivot vectors. Merge treats the array as one deep-comparable field, while resolve clones it and applies instance overrides so source documents remain immutable. Validation requires a mesh or model and finite transforms; the bound prevents unbounded runtime expansion.
