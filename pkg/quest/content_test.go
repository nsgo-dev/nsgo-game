package quest_test

import (
	"encoding/json"
	"os"
	"reflect"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/quest"
	"github.com/nsgo-dev/nsgo-game/pkg/save"
)

func contentBook(t testing.TB) *quest.Book {
	t.Helper()
	b, err := quest.LoadFS(os.DirFS("testdata"), "content-updates.yaml")
	if err != nil {
		t.Fatalf("LoadFS content-updates.yaml: %v", err)
	}
	return b
}

func contentLog(t testing.TB) *quest.Log {
	t.Helper()
	l, err := quest.NewLog(contentBook(t))
	if err != nil {
		t.Fatalf("NewLog: %v", err)
	}
	return l
}

func TestRestoreContentRenamesObjective(t *testing.T) {
	l := contentLog(t)
	snap := quest.Snapshot{Version: quest.SnapshotVersion, Quests: []quest.QuestRecord{
		{ID: "hunt", State: quest.Active, Progress: map[string]int{"old-rats": 2}},
	}}
	report, err := l.RestoreContent(snap)
	if err != nil {
		t.Fatalf("RestoreContent: %v", err)
	}
	if l.State("hunt") != quest.Active {
		t.Fatalf("hunt = %s, want active", l.State("hunt"))
	}
	st, ok := l.Objective("hunt", "rats")
	if !ok || st.Progress != 2 {
		t.Fatalf("rats = %+v, %v", st, ok)
	}
	want := quest.RestoreReport{Objectives: []quest.ObjectiveChange{{Quest: "hunt", From: "old-rats", To: "rats", Progress: 2, Count: 2}}}
	if !reflect.DeepEqual(report, want) {
		t.Fatalf("report = %+v, want %+v", report, want)
	}
	if err := l.Restore(snap); err == nil {
		t.Fatal("strict Restore accepted an objective the book renamed")
	}
}

func TestRestoreContentRenamesQuest(t *testing.T) {
	l := contentLog(t)
	snap := quest.Snapshot{Version: quest.SnapshotVersion, Quests: []quest.QuestRecord{
		{ID: "old-hunt", State: quest.Active, Progress: map[string]int{"old-rats": 1}},
	}}
	report, err := l.RestoreContent(snap)
	if err != nil {
		t.Fatalf("RestoreContent: %v", err)
	}
	if l.State("hunt") != quest.Active || l.State("old-hunt") != quest.Inactive {
		t.Fatalf("hunt = %s, old-hunt = %s", l.State("hunt"), l.State("old-hunt"))
	}
	want := quest.RestoreReport{
		Quests:     []quest.QuestChange{{From: "old-hunt", To: "hunt", State: quest.Active, NewState: quest.Active, Progress: 1}},
		Objectives: []quest.ObjectiveChange{{Quest: "hunt", From: "old-rats", To: "rats", Progress: 1, Count: 1}},
	}
	if !reflect.DeepEqual(report, want) {
		t.Fatalf("report = %+v, want %+v", report, want)
	}
}

func TestRestoreContentRetiresQuest(t *testing.T) {
	l := contentLog(t)
	snap := quest.Snapshot{Version: quest.SnapshotVersion, Quests: []quest.QuestRecord{
		{ID: "old-quest", State: quest.Completed, Progress: map[string]int{"old-objective": 2}},
		{ID: "gather", State: quest.Active, Progress: map[string]int{"herbs": 1}},
	}}
	report, err := l.RestoreContent(snap)
	if err != nil {
		t.Fatalf("RestoreContent: %v", err)
	}
	if l.State("old-quest") != quest.Inactive {
		t.Fatalf("old-quest = %s, want inactive", l.State("old-quest"))
	}
	if st, _ := l.Objective("gather", "herbs"); st.Progress != 1 {
		t.Fatalf("gather herbs = %+v", st)
	}
	want := quest.RestoreReport{Quests: []quest.QuestChange{{From: "old-quest", State: quest.Completed, NewState: quest.Inactive, Progress: 2}}}
	if !reflect.DeepEqual(report, want) {
		t.Fatalf("report = %+v, want %+v", report, want)
	}
}

func TestRestoreContentRetiresObjectives(t *testing.T) {
	l := contentLog(t)
	snap := quest.Snapshot{Version: quest.SnapshotVersion, Quests: []quest.QuestRecord{
		{ID: "hunt", State: quest.Active, Progress: map[string]int{"old-map": 2, "old-cave": 1}},
	}}
	report, err := l.RestoreContent(snap)
	if err != nil {
		t.Fatalf("RestoreContent: %v", err)
	}
	if st, _ := l.Objective("hunt", "cave"); st.Progress != 1 {
		t.Fatalf("cave = %+v", st)
	}
	want := quest.RestoreReport{Objectives: []quest.ObjectiveChange{
		{Quest: "hunt", From: "old-cave", To: "cave", Progress: 1, Count: 1},
		{Quest: "hunt", From: "old-map", Progress: 2},
	}}
	if !reflect.DeepEqual(report, want) {
		t.Fatalf("report = %+v, want %+v", report, want)
	}
	if err := l.Restore(snap); err == nil {
		t.Fatal("strict Restore accepted a retired objective")
	}
}

func TestRestoreContentClampsLoweredCount(t *testing.T) {
	l := contentLog(t)
	snap := quest.Snapshot{Version: quest.SnapshotVersion, Quests: []quest.QuestRecord{
		{ID: "hunt", State: quest.Active, Progress: map[string]int{"rats": 5}},
	}}
	report, err := l.RestoreContent(snap)
	if err != nil {
		t.Fatalf("RestoreContent: %v", err)
	}
	if st, _ := l.Objective("hunt", "rats"); st.Progress != 3 {
		t.Fatalf("rats = %+v", st)
	}
	want := quest.RestoreReport{Objectives: []quest.ObjectiveChange{{Quest: "hunt", From: "rats", To: "rats", Progress: 5, Count: 3}}}
	if !reflect.DeepEqual(report, want) {
		t.Fatalf("report = %+v, want %+v", report, want)
	}
}

func TestRestoreContentCompletesAnActiveQuest(t *testing.T) {
	l := contentLog(t)
	snap := quest.Snapshot{Version: quest.SnapshotVersion, Quests: []quest.QuestRecord{
		{ID: "gather", State: quest.Active, Progress: map[string]int{"herbs": 3}},
	}}
	report, err := l.RestoreContent(snap)
	if err != nil {
		t.Fatalf("RestoreContent: %v", err)
	}
	if l.State("gather") != quest.Completed {
		t.Fatalf("gather = %s, want completed", l.State("gather"))
	}
	want := quest.RestoreReport{
		Quests:     []quest.QuestChange{{From: "gather", To: "gather", State: quest.Active, NewState: quest.Completed, Progress: 3}},
		Objectives: []quest.ObjectiveChange{{Quest: "gather", From: "herbs", To: "herbs", Progress: 3, Count: 2}},
	}
	if !reflect.DeepEqual(report, want) {
		t.Fatalf("report = %+v, want %+v", report, want)
	}
}

func TestSavePartContentAppliesBookOnLoad(t *testing.T) {
	l := contentLog(t)
	var reports []quest.RestoreReport
	part := l.SavePartContent(func(r quest.RestoreReport) { reports = append(reports, r) })
	staged, ok := part.(save.StagedPart)
	if !ok {
		t.Fatalf("SavePartContent returned %T, want save.StagedPart", part)
	}
	raw, err := json.Marshal(quest.Snapshot{Version: quest.SnapshotVersion, Quests: []quest.QuestRecord{
		{ID: "old-hunt", State: quest.Active, Progress: map[string]int{"old-rats": 1}},
		{ID: "old-quest", State: quest.Completed},
	}})
	if err != nil {
		t.Fatal(err)
	}
	apply, err := staged.PrepareLoad(raw)
	if err != nil {
		t.Fatalf("PrepareLoad: %v", err)
	}
	apply()
	if l.State("hunt") != quest.Active || l.State("old-quest") != quest.Inactive {
		t.Fatalf("hunt = %s, old-quest = %s", l.State("hunt"), l.State("old-quest"))
	}
	if len(reports) != 1 {
		t.Fatalf("reports = %d, want 1", len(reports))
	}
	want := quest.RestoreReport{
		Quests: []quest.QuestChange{
			{From: "old-hunt", To: "hunt", State: quest.Active, NewState: quest.Active, Progress: 1},
			{From: "old-quest", State: quest.Completed, NewState: quest.Inactive},
		},
		Objectives: []quest.ObjectiveChange{{Quest: "hunt", From: "old-rats", To: "rats", Progress: 1, Count: 1}},
	}
	if !reflect.DeepEqual(reports[0], want) {
		t.Fatalf("report = %+v, want %+v", reports[0], want)
	}
}
