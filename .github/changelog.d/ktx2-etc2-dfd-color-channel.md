### Added

- `game/pkg/ktx2`: `DFDChannelETC2Red`, `DFDChannelETC2Green` and `DFDChannelBC1AAlphaPresent` name the Khronos DFD channel ids for EAC R11/RG11 and BC1 punch-through alpha (#4096).

### Fixed

- `game/pkg/ktx2`: ETC2 RGB and RGBA files label their colour sample with channel 2 (`DFDChannelETC2Color`, previously 0, the EAC red channel) and BC1 files label theirs `BC1A_ALPHAPRESENT`, as KTX-Software writes them for the same vkFormat; files written before still load (#4096).
