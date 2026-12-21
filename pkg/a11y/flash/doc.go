// Package flash is experimental: its API and documented formats may change in a minor release; see https://nsgo.games/docs/stability/.
//
// Package flash finds photosensitive hazards in a sequence of rendered frames: the general flashes and red flashes of WCAG 2.2 success criterion 2.3.1, and regular stripe patterns after ITU-R BT.1702 and XAG 118. It imports no test code, so release tools (asset checkers, cutscene renderers, CI reporters) use the same analyzer as gametest.Photosensitivity and `game check flashes`.
//
// The definitions it follows:
//   - WCAG 2.2 glossary, general flash and red flash thresholds: https://www.w3.org/TR/WCAG22/#dfn-general-flash-and-red-flash-thresholds
//   - Understanding SC 2.3.1, Three Flashes or Below Threshold: https://www.w3.org/WAI/WCAG22/Understanding/three-flashes-or-below-threshold.html
//   - ITU-R BT.1702, the broadcast guidance for flashes and regular patterns: https://www.itu.int/rec/R-REC-BT.1702
//   - XAG 118, photosensitivity: https://learn.microsoft.com/en-us/gaming/accessibility/xbox-accessibility-guidelines/118
//
// Every frame is box-averaged in linear light onto a grid of at most Options.Grid cells along its longer side. A general flash is a pair of opposing changes in a cell's relative luminance of GeneralDelta or more where the darker state is below DarkerLimit; a cell's luminance over time is segmented into alternating extremes, so a fade counts as one change. A red flash is a pair of opposing transitions involving a saturated red (R/(R+G+B) of RedRatio or more): under RedWCAG22, the default, each transition moves the cell's CIE 1976 u'v' chromaticity by more than RedChromaDelta; under RedWCAG20 it changes the red excess max(0, R-G-B) by more than RedExcessDelta. A one-second window fails when the cells flashing more than MaxFlashes times in it cover more than the area limit: of the whole frame under ViewingTV, or of the fullest 10 degree field under ViewingDesktop.
//
// The pattern test, unless Options.SkipPatterns, fails frames whose regular stripes (more than five light-dark pairs at a flash's contrast, each period within a factor of 1.5 of the one before) cover more than the area limit. Where BT.1702 and XAG 118 disagree it takes the stricter rule and holds stationary and changing stripes alike to the area limit; stripes that drift smoothly in one direction are exempt, as BT.1702 exempts them.
package flash
