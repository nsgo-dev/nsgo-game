### Added

- `game/pkg/ktx2`: `DFDChannelETC2Red`, `DFDChannelETC2Green`, `DFDChannelBC1AAlphaPresent` and `DFDQualifierLinear` name the Khronos DFD channel ids for EAC R11/RG11 and BC1 punch-through alpha and the linear sample qualifier (#4096).

### Fixed

- `game/pkg/ktx2`: ETC2, BC1 and sRGB BC3, ETC2 RGBA and RGBA8 files now pass `ktx validate`: ETC2 colour samples use channel 2 (`DFDChannelETC2Color`, previously 0, the EAC red channel), BC1 samples use `BC1A_ALPHAPRESENT`, and sRGB alpha samples carry the linear qualifier, as KTX-Software writes them for the same vkFormat; files written before still load (#4096).
