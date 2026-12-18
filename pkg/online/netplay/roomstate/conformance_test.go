package roomstate_test

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"github.com/nsgo-dev/nsgo-game/internal/formattest"
	"github.com/nsgo-dev/nsgo-game/pkg/online/netplay/roomstate"
)

func TestFormatConformance(t *testing.T) {
	formattest.Run(t, formattest.Format[*roomstate.Schema]{
		Decode: roomstate.Parse,
		Encode: roomstate.Encode,
		Files:  []string{"testdata/*.roomstate.yaml"},
		Doc:    "online/netplay/roomstate",
	})
}

func TestGeneratedTestFixtureUpToDate(t *testing.T) {
	const name = "card_table.roomstate.yaml"
	s, err := roomstate.LoadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	want, err := roomstate.GenerateGo(s, roomstate.GenerateOptions{
		Package:    "roomstate_test",
		SourceName: name,
	})
	if err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile("card_table_roomstate_test.go")
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, want) {
		t.Fatalf("card_table_roomstate_test.go is out of date; regenerate with game roomstate")
	}
}
