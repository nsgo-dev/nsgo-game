package scenemodel

import "fmt"

// ExportOptions controls deterministic scene export. Encoders may extend this
// contract while preserving these defaults.
type ExportOptions struct {
	// Generator is written to the glTF asset metadata. It must be stable.
	Generator string
	// Flatten requests baking world transforms into a single-level node list.
	Flatten bool
	// IncludeInvisible controls whether disabled or hidden nodes are exported.
	IncludeInvisible bool
}

// ValidateExportOptions rejects unstable metadata before an encoder writes any
// bytes. Empty Generator is allowed and means the encoder's stable default.
func (o ExportOptions) Validate() error {
	if o.Generator != "" {
		for _, r := range o.Generator {
			if r == '\n' || r == '\r' || r == '\x00' {
				return fmt.Errorf("generator: contains control character")
			}
		}
	}
	return nil
}
