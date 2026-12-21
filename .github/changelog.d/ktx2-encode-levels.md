### Added

- `ktx2`: `EncodeLevels` and `EncodeLevelsWriter` encode a caller-computed mip chain through the same writer as `Encode`, refusing levels of the wrong size or more levels than the base size has (#4094).
- `ktx2`: `FormatBC4`, `FormatBC5`, `FormatEACR11` and `FormatEACRG11` encode, decode, validate and transcode one- and two-channel linear textures (#4094).
