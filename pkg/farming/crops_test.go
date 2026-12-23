package farming_test

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/nsgo-dev/nsgo-game/pkg/farming"
	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
)

const twoCrops = `version: 1
crops:
  - id: turnip
    stages: 3
    daysPerStage: 2
    frames: [turnip_seed, turnip_sprout, turnip_ripe]
    witheredFrame: turnip_withered
    seasons: [spring]
    yield: 1
  - id: tomato
    stages: 4
    daysPerStage: 3
    seasons: [summer, autumn]
    regrows: 4
    yield: 3
`

func TestParseCropsReadsKindsThatValidate(t *testing.T) {
	book, err := farming.ParseCrops([]byte(twoCrops))
	if err != nil {
		t.Fatalf("ParseCrops: %v", err)
	}
	if len(book.Crops) != 2 {
		t.Fatalf("crops = %d, want 2", len(book.Crops))
	}
	for _, k := range book.Crops {
		if err := k.Validate(); err != nil {
			t.Fatalf("Validate(%s): %v", k.ID, err)
		}
	}
	turnip, ok := book.Kind("turnip")
	if !ok {
		t.Fatal(`Kind("turnip") not found`)
	}
	want := farming.CropKind{ID: "turnip", Stages: 3, DaysPerStage: 2, Frames: []string{"turnip_seed", "turnip_sprout", "turnip_ripe"}, WitheredFrame: "turnip_withered", Seasons: []string{"spring"}, Yield: 1}
	if turnip.ID != want.ID || turnip.Stages != want.Stages || turnip.DaysPerStage != want.DaysPerStage || strings.Join(turnip.Frames, ",") != strings.Join(want.Frames, ",") || turnip.WitheredFrame != want.WitheredFrame || strings.Join(turnip.Seasons, ",") != "spring" || turnip.Yield != 1 || turnip.Regrows != 0 {
		t.Fatalf("turnip = %+v, want %+v", turnip, want)
	}
	tomato, _ := book.Kind("tomato")
	if tomato.Regrows != 4 || tomato.Yield != 3 || tomato.Frames != nil {
		t.Fatalf("tomato = %+v", tomato)
	}
	if _, ok := book.Kind("melon"); ok {
		t.Fatal(`Kind("melon") found an undeclared crop`)
	}
}

func TestParseCropsReportsFrameCountAtItsLine(t *testing.T) {
	bad := "version: 1\ncrops:\n  - id: turnip\n    stages: 3\n    daysPerStage: 2\n    frames: [seed, ripe]\n"
	_, err := farming.ParseCrops([]byte(bad))
	if !errors.Is(err, farming.ErrInvalidCrop) {
		t.Fatalf("err = %v, want ErrInvalidCrop", err)
	}
	le, ok := loaderr.As(err)
	if !ok {
		t.Fatalf("err %T is not a *loaderr.Error", err)
	}
	if le.Field != "crops[0].frames" || le.Line != 6 {
		t.Fatalf("field %q line %d, want crops[0].frames line 6: %v", le.Field, le.Line, err)
	}
	if !strings.Contains(le.Problem, "2 frames for 3 stages") {
		t.Fatalf("problem = %q", le.Problem)
	}
}

func TestParseCropsRefusesInvalidDocuments(t *testing.T) {
	for _, tc := range []struct {
		name, doc, field string
	}{
		{"empty", "", ""},
		{"no crops", "version: 1\ncrops: []\n", "crops"},
		{"wrong version", "version: 2\ncrops:\n  - {id: a, stages: 1, daysPerStage: 1}\n", "version"},
		{"unknown field", "version: 1\ncrops:\n  - {id: a, stages: 1, daysPerStage: 1, color: red}\n", "crops[0]"},
		{"trailing document", "version: 1\ncrops:\n  - {id: a, stages: 1, daysPerStage: 1}\n---\nversion: 1\n", ""},
		{"untrimmed id", "version: 1\ncrops:\n  - {id: ' a', stages: 1, daysPerStage: 1}\n", "crops[0].id"},
		{"duplicate id", "version: 1\ncrops:\n  - {id: a, stages: 1, daysPerStage: 1}\n  - {id: a, stages: 2, daysPerStage: 1}\n", "crops[1].id"},
		{"zero stages", "version: 1\ncrops:\n  - {id: a, stages: 0, daysPerStage: 1}\n", "crops[0].stages"},
		{"zero days", "version: 1\ncrops:\n  - {id: a, stages: 1, daysPerStage: 0}\n", "crops[0].daysPerStage"},
		{"too many frames", "version: 1\ncrops:\n  - {id: a, stages: 1, daysPerStage: 1, frames: [x, y]}\n", "crops[0].frames"},
		{"blank frame", "version: 1\ncrops:\n  - {id: a, stages: 2, daysPerStage: 1, frames: [x, '']}\n", "crops[0].frames[1]"},
		{"untrimmed withered frame", "version: 1\ncrops:\n  - {id: a, stages: 1, daysPerStage: 1, witheredFrame: ' w'}\n", "crops[0].witheredFrame"},
		{"repeated season", "version: 1\ncrops:\n  - {id: a, stages: 1, daysPerStage: 1, seasons: [spring, spring]}\n", "crops[0].seasons[1]"},
		{"negative regrows", "version: 1\ncrops:\n  - {id: a, stages: 1, daysPerStage: 1, regrows: -1}\n", "crops[0].regrows"},
		{"negative yield", "version: 1\ncrops:\n  - {id: a, stages: 1, daysPerStage: 1, yield: -2}\n", "crops[0].yield"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := farming.ParseCrops([]byte(tc.doc))
			if err == nil {
				t.Fatal("ParseCrops accepted an invalid document")
			}
			le, ok := loaderr.As(err)
			if !ok {
				t.Fatalf("err %T is not a *loaderr.Error: %v", err, err)
			}
			if tc.field != "" && !strings.HasPrefix(le.Field, tc.field) {
				t.Fatalf("field = %q, want %q: %v", le.Field, tc.field, err)
			}
		})
	}
}

func TestParseCropsReportsDocumentWithoutContentAsEmpty(t *testing.T) {
	for _, doc := range []string{"", "\n  \n", farming.CropsSchemaComment + "\n", "# Crops of the valley.\n\n# More to come.\n"} {
		_, err := farming.ParseCrops([]byte(doc))
		if !errors.Is(err, farming.ErrInvalidCrop) {
			t.Fatalf("ParseCrops(%q) = %v, want ErrInvalidCrop", doc, err)
		}
		le, ok := loaderr.As(err)
		if !ok || le.Line != 1 || !strings.Contains(le.Problem, "empty crops document") {
			t.Fatalf("ParseCrops(%q) = %v, want an empty-document error at line 1", doc, err)
		}
	}
}

func TestEncodeCropsRoundTripsAndRefusesInvalidBooks(t *testing.T) {
	book, err := farming.ParseCrops([]byte(twoCrops))
	if err != nil {
		t.Fatal(err)
	}
	out, err := farming.EncodeCrops(book)
	if err != nil {
		t.Fatal(err)
	}
	if want := farming.CropsSchemaComment + "\n" + twoCrops; string(out) != want {
		t.Fatalf("EncodeCrops =\n%s\nwant\n%s", out, want)
	}
	again, err := farming.ParseCrops(out)
	if err != nil {
		t.Fatalf("ParseCrops(EncodeCrops): %v", err)
	}
	if out2, _ := farming.EncodeCrops(again); string(out2) != string(out) {
		t.Fatalf("second save differs:\n%s", out2)
	}
	if _, err := farming.EncodeCrops(nil); err == nil {
		t.Fatal("EncodeCrops(nil) succeeded")
	}
	bad := &farming.CropBook{Version: 1, Crops: []farming.CropKind{{ID: "a", Stages: 2, DaysPerStage: 1, Frames: []string{"x"}}}}
	if _, err := farming.EncodeCrops(bad); !errors.Is(err, farming.ErrInvalidCrop) {
		t.Fatalf("EncodeCrops(frame count mismatch) = %v, want ErrInvalidCrop", err)
	}
}

func TestLoadCropsFSNamesTheFile(t *testing.T) {
	fsys := fstest.MapFS{
		"data/crops.yaml": {Data: []byte(twoCrops)},
		"data/bad.yaml":   {Data: []byte("version: 1\ncrops:\n  - {id: a, stages: 2, daysPerStage: 1, frames: [x]}\n")},
	}
	book, err := farming.LoadCropsFS(fsys, "data/crops.yaml")
	if err != nil || len(book.Crops) != 2 {
		t.Fatalf("LoadCropsFS = %v, %v", book, err)
	}
	for _, name := range []string{"data/bad.yaml", "data/missing.yaml"} {
		_, err := farming.LoadCropsFS(fsys, name)
		le, ok := loaderr.As(err)
		if !ok || le.File != name {
			t.Fatalf("LoadCropsFS(%s) = %v, want a *loaderr.Error naming the file", name, err)
		}
	}
}

func TestCropFrameFollowsTheStage(t *testing.T) {
	book, err := farming.ParseCrops([]byte(twoCrops))
	if err != nil {
		t.Fatal(err)
	}
	turnip, _ := book.Kind("turnip")
	c := farming.Crop{Kind: "turnip"}
	var got []string
	for {
		f, ok := c.Frame(turnip)
		if !ok {
			t.Fatalf("Frame at stage %d reported false", c.Stage)
		}
		got = append(got, f)
		ripe, err := c.WateredDay(turnip)
		if err != nil {
			t.Fatal(err)
		}
		if ripe {
			f, _ := c.Frame(turnip)
			got = append(got, f)
			break
		}
	}
	if want := "turnip_seed,turnip_seed,turnip_sprout,turnip_sprout,turnip_ripe"; strings.Join(got, ",") != want {
		t.Fatalf("frames = %s, want %s", strings.Join(got, ","), want)
	}

	tomato, _ := book.Kind("tomato")
	for _, tc := range []struct {
		name string
		crop *farming.Crop
		kind farming.CropKind
	}{
		{"nil crop", nil, turnip},
		{"other kind", &farming.Crop{Kind: "tomato"}, turnip},
		{"no frames", &farming.Crop{Kind: "tomato"}, tomato},
		{"negative stage", &farming.Crop{Kind: "turnip", Stage: -1}, turnip},
		{"stage past ripe", &farming.Crop{Kind: "turnip", Stage: 3}, turnip},
		{"frames not one per stage", &farming.Crop{Kind: "turnip", Stage: 2}, farming.CropKind{ID: "turnip", Stages: 4, DaysPerStage: 1, Frames: turnip.Frames}},
	} {
		if f, ok := tc.crop.Frame(tc.kind); ok {
			t.Errorf("%s: Frame = %q, true; want false", tc.name, f)
		}
	}
}

func TestCropKindDecodesFromJSON(t *testing.T) {
	// Asset tools such as kiln cropset write crop kinds as JSON; the json tags match the YAML keys, and encoding/json also matches Go field names case-insensitively, so files written before the tags existed still decode.
	for _, data := range []string{
		`{"id":"wheat","stages":3,"daysPerStage":1,"frames":["wheat_seed","wheat_growing1","wheat_ripe"],"witheredFrame":"wheat_withered"}`,
		`{"ID":"wheat","Stages":3,"DaysPerStage":1,"frames":["wheat_seed","wheat_growing1","wheat_ripe"],"witheredFrame":"wheat_withered"}`,
	} {
		var k farming.CropKind
		if err := json.Unmarshal([]byte(data), &k); err != nil {
			t.Fatal(err)
		}
		if err := k.Validate(); err != nil {
			t.Fatalf("Validate(%s): %v", data, err)
		}
		if k.ID != "wheat" || k.Stages != 3 || len(k.Frames) != 3 || k.WitheredFrame != "wheat_withered" {
			t.Fatalf("decoded %+v from %s", k, data)
		}
	}
	out, err := json.Marshal(farming.CropKind{ID: "wheat", Stages: 2, DaysPerStage: 1})
	if err != nil {
		t.Fatal(err)
	}
	if want := `{"id":"wheat","stages":2,"daysPerStage":1}`; string(out) != want {
		t.Fatalf("json = %s, want %s", out, want)
	}
}

func TestCropKindGrowsIn(t *testing.T) {
	everySeason := farming.CropKind{ID: "grass", Stages: 1, DaysPerStage: 1}
	if !everySeason.GrowsIn("winter") {
		t.Fatal("a crop with no seasons should grow in every season")
	}
	summer := farming.CropKind{ID: "melon", Stages: 2, DaysPerStage: 1, Seasons: []string{"summer"}}
	if !summer.GrowsIn("summer") || summer.GrowsIn("spring") {
		t.Fatal("GrowsIn ignored the declared seasons")
	}
}

func TestGoDeclaredCropKindsStillValidate(t *testing.T) {
	k := farming.CropKind{ID: "turnip", Stages: 3, DaysPerStage: 2}
	if err := k.Validate(); err != nil {
		t.Fatalf("Validate: %v", err)
	}
	for _, bad := range []farming.CropKind{
		{Stages: 1, DaysPerStage: 1},
		{ID: "a", DaysPerStage: 1},
		{ID: "a", Stages: 1},
		{ID: "a", Stages: 2, DaysPerStage: 1, Frames: []string{"x"}},
	} {
		err := bad.Validate()
		if !errors.Is(err, farming.ErrInvalidCrop) {
			t.Errorf("Validate(%+v) = %v, want ErrInvalidCrop", bad, err)
		}
		if _, werr := (&farming.Crop{Kind: bad.ID}).WateredDay(bad); werr == nil {
			t.Errorf("WateredDay accepted invalid kind %+v", bad)
		}
	}
}
