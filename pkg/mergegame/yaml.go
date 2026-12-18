package mergegame

import (
	"bytes"
	"io"
	"strings"

	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"go.yaml.in/yaml/v3"
)

// decodeYAML decodes exactly one YAML document in data into v, refusing unknown fields, and returns its errors as *loaderr.Error values; what names the document in messages.
func decodeYAML(data []byte, v any, what, fix string) error {
	if len(bytes.TrimSpace(data)) == 0 {
		return loaderr.Errorf("", "write a versioned "+what+" document", "mergegame: empty %s document", what)
	}
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	if err := dec.Decode(v); err != nil {
		return loaderr.Locate(err, "", data, fix)
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		if err != nil {
			return loaderr.Locate(err, "", data, fix)
		}
		return loaderr.Errorf("", "keep one YAML document in the file; remove the trailing --- document", "mergegame: expected one %s YAML document", what)
	}
	return nil
}

// encodeYAML writes comment, when it is not empty, on the first line and then v as 2-space indented YAML.
func encodeYAML(comment string, v any) ([]byte, error) {
	var b bytes.Buffer
	if comment != "" {
		b.WriteString(comment)
		b.WriteByte('\n')
	}
	enc := yaml.NewEncoder(&b)
	enc.SetIndent(2)
	if err := enc.Encode(v); err != nil {
		_ = enc.Close()
		return nil, err
	}
	if err := enc.Close(); err != nil {
		return nil, err
	}
	return b.Bytes(), nil
}

// validID reports whether id is non-empty and has no surrounding spaces.
func validID(id string) bool { return id != "" && strings.TrimSpace(id) == id }
