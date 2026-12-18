package dlc_test

import (
	"testing"

	"github.com/nsgo-dev/nsgo-game/internal/loaderrtest"
	"github.com/nsgo-dev/nsgo-game/pkg/tooling/dlc"
)

func TestParseDefinitionLoadErrors(t *testing.T) {
	data := []byte("version: 1\nid: demo\npackVersion: 1\nminBuild: 4\nmaxBuild: 2\n")
	_, err := dlc.ParseDefinition(data)
	loaderrtest.ExpectField(t, err, "", data, "minBuild")
}
