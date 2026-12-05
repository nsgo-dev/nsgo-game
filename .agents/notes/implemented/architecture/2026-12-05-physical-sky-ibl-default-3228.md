# Physical sky IBL default

`EnvironmentDoc.EffectiveIBLIntensity` treats `SkyPhysical` like `SkyHDR` and returns 1 when `iblIntensity` is omitted. Physical sky baking produces a complete environment map, so leaving IBL disabled by default would make the baked sky visually inconsistent with its skybox. Explicit values still override the default.
