package inbox_test

import (
	"testing"

	"github.com/nsgo-dev/nsgo-game/internal/formattest"
	"github.com/nsgo-dev/nsgo-game/pkg/online/liveops/inbox"
)

func TestNewsFormatConformance(t *testing.T) {
	formattest.Run(t, formattest.Format[inbox.NewsConfig]{
		Decode: inbox.ParseNews,
		Encode: inbox.NewsConfig.Marshal,
		Files:  []string{"testdata/news.yaml"},
		Doc:    "online/liveops/inbox",
	})
}

func TestCodesFormatConformance(t *testing.T) {
	formattest.Run(t, formattest.Format[inbox.CodesConfig]{
		Decode: inbox.ParseCodes,
		Encode: inbox.CodesConfig.Marshal,
		Files:  []string{"testdata/codes.yaml"},
		Doc:    "online/liveops/inbox#codes",
	})
}
