package project_test

import (
	"testing"

	"github.com/nsgo-dev/nsgo-game/internal/formattest"
	"github.com/nsgo-dev/nsgo-game/pkg/project"
)

func TestFormatConformance(t *testing.T) {
	formattest.Run(t, formattest.Format[*project.File]{
		Decode: project.Parse,
		Encode: project.Encode,
		Files:  []string{"testdata/*.yaml"},
		Doc:    "project",
	})
}

func TestBriefFormatConformance(t *testing.T) {
	formattest.Run(t, formattest.Format[*project.Brief]{
		Decode: project.ParseBrief,
		Encode: project.EncodeBrief,
		Files:  []string{"testdata/brief/*.yaml"},
		Doc:    "project#brief",
	})
}

func TestAssetsPlanFormatConformance(t *testing.T) {
	formattest.Run(t, formattest.Format[*project.AssetsPlan]{
		Decode: project.ParseAssetsPlan,
		Encode: project.EncodeAssetsPlan,
		Files:  []string{"testdata/assets-plan/*.yaml"},
		Doc:    "project#assets-plan",
	})
}
