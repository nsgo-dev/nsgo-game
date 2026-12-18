package l10n_test

import (
	"testing"

	"github.com/nsgo-dev/nsgo-game/internal/fuzztest"
	"github.com/nsgo-dev/nsgo-game/pkg/l10n"
)

func FuzzCatalogLoadJSON(f *testing.F) {
	f.Add([]byte(`{"title":"Quest","hud.score":"Score: {score}"}`))
	f.Add([]byte(`{"menu":{"play":"Play","quit":"Quit"},"coins":{"zero":"No coins","one":"{count} coin","other":"{count} coins"}}`))
	f.Add([]byte(`{}`))
	f.Add([]byte(`null`))
	f.Add([]byte(`[]`))
	f.Add([]byte(``))

	f.Fuzz(func(t *testing.T, data []byte) {
		cat := l10n.NewCatalog("en")
		var err error
		fuzztest.CheckAlloc(t, "Catalog.LoadJSON", len(data), fuzztest.DefaultAllocMult, fuzztest.DefaultAllocFloor, func() {
			err = cat.LoadJSON("en", data)
		})
		if err != nil {
			return
		}
		_ = cat.T("en", "title")
	})
}
