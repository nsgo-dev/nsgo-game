### Added

- `game/text`: bitmap and SDF fonts draw Arabic letters joined, through the presentation forms and lam-alef ligatures the font has, in `Draw`, `Layout`, `Measure`, `LayoutRich` and the typewriter, and `text.ArabicPresentationForms` lists the forms a font needs for its characters (#1420).
- `game assets`: a font target whose characters include Arabic letters also bakes their presentation forms, from the font's cmap or, when it maps none, from its OpenType substitutions, and warns about forms it cannot draw (#1420).
