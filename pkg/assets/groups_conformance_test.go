package assets_test

import (
	"testing"

	"github.com/nsgo-dev/nsgo-game/internal/formattest"
	"github.com/nsgo-dev/nsgo-game/internal/loaderrtest"
	"github.com/nsgo-dev/nsgo-game/pkg/assets"
)

func TestGroupsFormatConformance(t *testing.T) {
	formattest.Run(t, formattest.Format[*assets.GroupsFile]{
		Decode: assets.ParseGroups,
		Encode: assets.EncodeGroups,
		Files:  []string{"testdata/groups.yaml"},
		Doc:    "assets#groups",
	})
}

func TestGroupsLoadErrors(t *testing.T) {
	data := []byte("version: 1\ngroups:\n  - name: ui\n    include: [ui/**]\n    labels: [menu, menu]\n")
	_, err := assets.ParseGroups(data)
	loaderrtest.ExpectField(t, err, "", data, "groups[0].labels[1]")
}
