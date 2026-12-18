package audit_test

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/online/audit"
)

func TestReadFiltersAndPages(t *testing.T) {
	dir := t.TempDir()
	w, err := audit.Open(audit.Options{Dir: dir})
	if err != nil {
		t.Fatal(err)
	}
	start := time.Date(2026, 11, 29, 23, 59, 0, 0, time.UTC)
	for i, a := range []string{"peer.kick", "admin.signin", "peer.kick", "accounts.suspend", "peer.kick"} {
		w.Log(audit.Record{Time: start.Add(time.Duration(i) * 30 * time.Second), Actor: "op:ada", Action: a, Subject: "s", Data: map[string]any{"i": i}})
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	page, err := audit.Read(dir, audit.Query{})
	if err != nil || len(page.Records) != 5 || page.Next != "" {
		t.Fatalf("all: %d records, next %q, %v", len(page.Records), page.Next, err)
	}
	if page.Records[1].Action != "admin.signin" || page.Records[1].Data["i"] != float64(1) || !page.Records[1].Time.Equal(start.Add(30*time.Second)) {
		t.Errorf("record %+v", page.Records[1])
	}
	page, _ = audit.Read(dir, audit.Query{Action: "peer.kick", From: start.Add(time.Second)})
	if len(page.Records) != 2 {
		t.Errorf("kicks after the first: %d", len(page.Records))
	}
	page, _ = audit.Read(dir, audit.Query{Action: "a*", To: start.Add(90 * time.Second)})
	if len(page.Records) != 1 || page.Records[0].Action != "admin.signin" {
		t.Errorf("prefix: %+v", page.Records)
	}
	var got []string
	q := audit.Query{Limit: 2}
	for {
		page, err := audit.Read(dir, q)
		if err != nil {
			t.Fatal(err)
		}
		for _, r := range page.Records {
			got = append(got, r.Action)
		}
		if page.Next == "" {
			break
		}
		q.Cursor = page.Next
	}
	if strings.Join(got, ",") != "peer.kick,admin.signin,peer.kick,accounts.suspend,peer.kick" {
		t.Errorf("paged: %v", got)
	}
	if _, err := audit.Read(dir, audit.Query{Cursor: "2026-11-30"}); !errors.Is(err, audit.ErrCursor) {
		t.Errorf("bad cursor: %v", err)
	}
	if _, err := audit.Read(dir, audit.Query{Limit: audit.MaxReadLimit + 1}); err == nil {
		t.Error("limit above the maximum accepted")
	}
	if page, err := audit.Read(filepath.Join(dir, "missing"), audit.Query{}); err != nil || len(page.Records) != 0 {
		t.Errorf("missing directory: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "2026-12-02.jsonl"), []byte(`{"v":1,"time":"2026-12-02T00:00:00.000Z","actor":"a","action":"b","subject":"c","extra":1}`+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	// A corrupt line is skipped and counted, not a failure of every read of its day, and a last line with no newline is a record still being appended.
	torn := `{"v":1,"time":"2026-12-02T00:00:01.000Z","actor":"a","action":"torn"`
	good := `{"v":1,"time":"2026-12-02T00:00:02.000Z","actor":"a","action":"good","subject":"c"}`
	tail := `{"v":1,"time":"2026-12-02T00:00:03.000Z","actor":"a","action":"partial","subject":"c"}`
	f, err := os.OpenFile(filepath.Join(dir, "2026-12-02.jsonl"), os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteString(torn + "\n" + good + "\n" + tail); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	page, err = audit.Read(dir, audit.Query{From: time.Date(2026, 12, 2, 0, 0, 0, 0, time.UTC)})
	if err != nil || page.Corrupt != 2 || len(page.Records) != 1 || page.Records[0].Action != "good" {
		t.Errorf("with corrupt lines: %+v, %v", page, err)
	}
}
