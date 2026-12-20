---
title: Farming rules
description: Crops that grow when watered.
group: UI & Gameplay
order: 89
---

`pkg/farming` contains deterministic crop rules for farming and life-sim projects. `CropKind` and `Crop` model staged growth. A crop advances only when `WateredDay` is called, so an unwatered day cannot silently mature it, and nothing reads `time.Now`, which keeps saves, replays and headless tests reproducible.

The day clock, seasons and calendar file come from [`gametime`](gametime.md): call `WateredDay` from a `gametime.Clock` day rollover, such as `Clock.Every(1, ...)`.
