// This module keeps the nsgo-cycles importer and its path tracer out of the root module's dependency graph and out of go.work: nsgo-cycles is not yet published, so only those who import this module fetch it.
module github.com/nsgo-dev/game/pkg/tooling/cycles3d

go 1.27.5

tool github.com/nsgo-dev/nsgo/cmd/nsgo

require (
	github.com/nsgo-dev/game v0.5.5-0.20261214052311-29fe708369ca
	github.com/oneo-dev/nsgo-cycles v0.0.0-20261214053558-ca62137ec471
)

require (
	cloud.google.com/go/compute/metadata v0.10.0 // indirect
	github.com/andybalholm/brotli v1.3.0 // indirect
	github.com/clipperhouse/uax29/v2 v2.7.0 // indirect
	github.com/davecgh/go-spew v1.1.1 // indirect
	github.com/ebitengine/purego v0.11.3 // indirect
	github.com/go-text/typesetting v0.3.5 // indirect
	github.com/google/jsonschema-go v0.4.3 // indirect
	github.com/google/licenseclassifier/v2 v2.0.0 // indirect
	github.com/hschendel/stl v1.0.5 // indirect
	github.com/modelcontextprotocol/go-sdk v1.9.0 // indirect
	github.com/nsgo-dev/nsgo v0.6.0 // indirect
	github.com/segmentio/asm v1.2.1 // indirect
	github.com/segmentio/encoding v0.5.4 // indirect
	github.com/sergi/go-diff v1.4.5 // indirect
	github.com/udhos/gwob v1.1.0 // indirect
	github.com/yosida95/uritemplate/v3 v3.0.2 // indirect
	github.com/yuin/goldmark v1.8.7 // indirect
	go.yaml.in/yaml/v3 v3.0.6 // indirect
	golang.org/x/crypto v0.60.0 // indirect
	golang.org/x/image v0.48.0 // indirect
	golang.org/x/mod v0.43.0 // indirect
	golang.org/x/net v0.64.0 // indirect
	golang.org/x/oauth2 v0.38.0 // indirect
	golang.org/x/sync v0.25.0 // indirect
	golang.org/x/sys v0.50.0 // indirect
	golang.org/x/text v0.44.0 // indirect
	golang.org/x/time v0.16.0 // indirect
	rsc.io/qr v0.2.0 // indirect
)

replace github.com/nsgo-dev/game => ../../..
