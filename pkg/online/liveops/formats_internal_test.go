package liveops

import (
	"testing"

	"github.com/nsgo-dev/nsgo-game/internal/formattest"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

// TestSyncStateExamplesOnFormatsPage loads each example of the sync state's entry on the File Formats page as CloudSyncer loads a slot's sync state, since the reader is unexported.
func TestSyncStateExamplesOnFormatsPage(t *testing.T) {
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node { return core.View{} })
	s := &CloudSyncer{state: app.Storage(), prefix: DefaultSyncStateKey}
	for _, ex := range formattest.Examples(t, "online/liveops#sync", "json") {
		if err := app.Storage().SetItem(s.stateKey("main"), string(ex.Data)); err != nil {
			t.Fatal(err)
		}
		st, err := s.loadState("main")
		if err != nil {
			t.Errorf("%s:%d: the example does not load: %v", ex.Page, ex.Line, err)
			continue
		}
		if st.Version != syncStateVersion || st.Hash == "" {
			t.Errorf("%s:%d: the example loads as %+v, want a synced slot of version %d", ex.Page, ex.Line, st, syncStateVersion)
		}
	}
}

// TestReviewStateExamplesOnFormatsPage decodes each example of the review prompt state entry on the File Formats page as ReviewPrompt does, since the decoder is unexported.
func TestReviewStateExamplesOnFormatsPage(t *testing.T) {
	for _, ex := range formattest.Examples(t, "online/liveops#review", "json") {
		st, err := decodeReviewState(string(ex.Data))
		if err != nil {
			t.Errorf("%s:%d: the example does not decode: %v", ex.Page, ex.Line, err)
			continue
		}
		if st.raw.Version != ReviewPromptStateVersion || st.raw.AppVersion == "" {
			t.Errorf("%s:%d: the example decodes as %+v, want version %d with appVersion", ex.Page, ex.Line, st.raw, ReviewPromptStateVersion)
		}
	}
}

// TestConsentRecordExamplesOnFormatsPage decodes each example of the consent records entry on the File Formats page through Consent's strict loader.
func TestConsentRecordExamplesOnFormatsPage(t *testing.T) {
	for _, ex := range formattest.Examples(t, "online/liveops#consent", "json") {
		mem := &consentFormatStore{v: map[string]string{DefaultConsentManagerKey: string(ex.Data)}}
		c := NewConsent(mem, "", "2026-11", OptIn)
		if c.Corrupt() {
			t.Errorf("%s:%d: the example failed strict Consent decoding", ex.Page, ex.Line)
			continue
		}
		if len(c.Snapshot()) == 0 {
			t.Errorf("%s:%d: the example decoded zero consent records", ex.Page, ex.Line)
		}
	}
}

// TestAgeRecordExamplesOnFormatsPage decodes each example of the age-gate record entry on the File Formats page through AgeGate's strict loader.
func TestAgeRecordExamplesOnFormatsPage(t *testing.T) {
	for _, ex := range formattest.Examples(t, "online/liveops#age-gate", "json") {
		store := &ageMem{v: map[string]string{DefaultAgeGateKey: string(ex.Data)}}
		g := NewAgeGate(store, DefaultAgeGateKey)
		if g.Corrupt() {
			t.Errorf("%s:%d: the example failed strict AgeGate decoding", ex.Page, ex.Line)
			continue
		}
		rec, ok := g.Record()
		if !ok || !rec.Band.Valid() || rec.AskedAt.IsZero() {
			t.Errorf("%s:%d: decoded %+v (ok=%v), want valid band and asked_at", ex.Page, ex.Line, rec, ok)
		}
	}
}

// TestBatchStateExamplesOnFormatsPage decodes each example of the analytics batch state entry on the File Formats page through BatchProvider's strict state loader.
func TestBatchStateExamplesOnFormatsPage(t *testing.T) {
	for _, ex := range formattest.Examples(t, "online/liveops#batch-state", "json") {
		st, err := decodeBatchState(ex.Data)
		if err != nil {
			t.Errorf("%s:%d: the example failed strict batch state decoding: %v", ex.Page, ex.Line, err)
			continue
		}
		if st.Version != BatchStateVersion || st.Install == "" {
			t.Errorf("%s:%d: decoded %+v, want version %d with install", ex.Page, ex.Line, st, BatchStateVersion)
		}
	}
}

// TestNewsCacheExamplesOnFormatsPage decodes each example of the news cache entry on the File Formats page through News's strict cache decoder.
func TestNewsCacheExamplesOnFormatsPage(t *testing.T) {
	for _, ex := range formattest.Examples(t, "online/liveops#news-cache", "json") {
		st, err := decodeNewsCache(ex.Data)
		if err != nil {
			t.Errorf("%s:%d: the example failed strict news cache decoding: %v", ex.Page, ex.Line, err)
			continue
		}
		if st.Version != NewsCacheVersion || len(st.Posts) == 0 {
			t.Errorf("%s:%d: decoded %+v, want version %d with posts", ex.Page, ex.Line, st, NewsCacheVersion)
		}
	}
}

type consentFormatStore struct{ v map[string]string }

func (s *consentFormatStore) Get(k string) (string, bool) { v, ok := s.v[k]; return v, ok }
func (s *consentFormatStore) Set(k, v string) error       { s.v[k] = v; return nil }
