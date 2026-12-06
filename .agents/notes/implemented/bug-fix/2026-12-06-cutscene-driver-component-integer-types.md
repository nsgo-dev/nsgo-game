# Agent Note: Driver tracks preserve integer component field types

Status: implemented

## Problem

Driver-track validation accepted every numeric Go integer type through `numericComponentValue`, but runtime writes only handled `int` and `int64`. A scene document containing an `int32` or unsigned component field therefore passed validation and evaluated expressions while leaving the field unchanged.

## Decision

`applyAnimNumeric` handles each signed and unsigned integer width explicitly. It rounds the blended float64 value, then converts it back to the field's original type, preserving the component representation used by the scene document.

The regression test drives all supported integer widths and checks both their values and dynamic types after seeking into an active clip.

## Alternatives considered

Keeping validation limited to `int` and `int64` would avoid the runtime gap but contradicts the existing numeric component reader and would reject valid scene data. Converting every field to `float64` would simplify writes but change component types and break round trips.

## Consequences

Driver tracks now update signed and unsigned integer component fields consistently with floating-point and boolean fields. Integer conversion still follows the existing rounded blend behavior, including the caller's responsibility to keep expressions within the destination type's range.
