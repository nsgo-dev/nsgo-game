### Changed

- `resource`: `Schema` and `KindSchema` with nil `Docs` and `Types` describe fields from `schemadocs` and write durations as the published `resource.v1.json` does, so `Schema` with the published ID and title is that file byte for byte in a program built without the source tree (#3790).
