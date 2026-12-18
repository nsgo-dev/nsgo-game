package liveops_test

import (
	"testing"

	"github.com/nsgo-dev/nsgo-game/internal/formattest"
	"github.com/nsgo-dev/nsgo-game/pkg/online/liveops"
)

func TestFormatConformance(t *testing.T) {
	formattest.Run(t, formattest.Format[*liveops.RemindersConfig]{
		Decode: liveops.ParseReminders,
		Encode: liveops.EncodeReminders,
		Files:  []string{"testdata/reminders.yaml"},
		Doc:    "online/liveops#reminders",
	})
}

func TestAdsFormatConformance(t *testing.T) {
	formattest.Run(t, formattest.Format[*liveops.AdsConfig]{
		Decode: liveops.ParseAds,
		Encode: liveops.EncodeAds,
		Files:  []string{"testdata/ads.yaml"},
		Doc:    "online/liveops#ads",
	})
}
