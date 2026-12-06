# Agent Note: Clearcoat schema bounds

Status: implemented

## Problem

Material clearcoat factors are validated in Go as unit values, but the published resource JSON schema allowed arbitrary finite floats.

## Decision

Constrain `clearcoat` and `clearcoatRoughness` to `[0, 1]` in the generated schema so editor and external validators enforce the same contract as the loader.
