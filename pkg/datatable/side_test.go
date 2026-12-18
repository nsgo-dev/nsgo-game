package datatable_test

import (
	"bytes"
	"errors"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/nsgo-dev/nsgo-game/pkg/datatable"
	"github.com/nsgo-dev/nsgo-game/pkg/jsonschema"
)

type dropRow struct {
	ID     string  `table:"id,key" schema:"required,minLength=1"`
	Item   string  `table:"item,ref=items" schema:"required"`
	Weight float64 `table:"weight,server" schema:"required,minimum=0"`
	Secret string  `table:"secret_tag,server"`
	Note   string  `table:"note,client"`
	Label  string  `table:"label,client" schema:"minLength=2"`
}

func TestSideStringParseAndIncludes(t *testing.T) {
	cases := []struct {
		side datatable.Side
		text string
	}{
		{datatable.Both, "both"},
		{datatable.Client, "client"},
		{datatable.Server, "server"},
	}
	for _, tc := range cases {
		if got := tc.side.String(); got != tc.text {
			t.Errorf("%v.String() = %q, want %q", tc.side, got, tc.text)
		}
		parsed, err := datatable.ParseSide(tc.text)
		if err != nil || parsed != tc.side {
			t.Errorf("ParseSide(%q) = (%v, %v), want (%v, nil)", tc.text, parsed, err, tc.side)
		}
	}
	if _, err := datatable.ParseSide("mobile"); err == nil {
		t.Fatal("ParseSide(mobile) succeeded, want error")
	}
	if got := datatable.Side(99).String(); got != "Side(99)" {
		t.Errorf("Side(99).String() = %q, want Side(99)", got)
	}

	// Visibility matrix: target.Includes(column)
	if !datatable.Both.Includes(datatable.Both) || !datatable.Both.Includes(datatable.Client) || !datatable.Both.Includes(datatable.Server) {
		t.Error("Both should include Both, Client, and Server columns")
	}
	if !datatable.Client.Includes(datatable.Both) || !datatable.Client.Includes(datatable.Client) || datatable.Client.Includes(datatable.Server) {
		t.Error("Client should include Both and Client columns and exclude Server columns")
	}
	if !datatable.Server.Includes(datatable.Both) || !datatable.Server.Includes(datatable.Server) || datatable.Server.Includes(datatable.Client) {
		t.Error("Server should include Both and Server columns and exclude Client columns")
	}
	if datatable.Side(99).Includes(datatable.Both) || datatable.Client.Includes(datatable.Side(99)) {
		t.Error("invalid Side must not include or be included")
	}
}

func TestSideTagValidationAndColumnSpec(t *testing.T) {
	rt, err := datatable.RowTypeFor[dropRow]()
	if err != nil {
		t.Fatalf("RowTypeFor[dropRow]: %v", err)
	}
	wantSides := map[string]datatable.Side{
		"id":         datatable.Both,
		"item":       datatable.Both,
		"weight":     datatable.Server,
		"secret_tag": datatable.Server,
		"note":       datatable.Client,
		"label":      datatable.Client,
	}
	for _, spec := range rt.Columns() {
		if want, ok := wantSides[spec.Name]; !ok || spec.Side != want {
			t.Errorf("column %q Side = %v, want %v", spec.Name, spec.Side, want)
		}
	}

	clientCols := rt.ColumnsForSide(datatable.Client)
	wantClient := []string{"id", "item", "note", "label"}
	if len(clientCols) != len(wantClient) {
		t.Fatalf("ColumnsForSide(Client) = %v, want %v", clientCols, wantClient)
	}
	for i, name := range wantClient {
		if clientCols[i].Name != name {
			t.Errorf("ColumnsForSide(Client)[%d] = %q, want %q", i, clientCols[i].Name, name)
		}
	}

	serverCols := rt.ColumnsForSide(datatable.Server)
	wantServer := []string{"id", "item", "weight", "secret_tag"}
	if len(serverCols) != len(wantServer) {
		t.Fatalf("ColumnsForSide(Server) = %v, want %v", serverCols, wantServer)
	}
	for i, name := range wantServer {
		if serverCols[i].Name != name {
			t.Errorf("ColumnsForSide(Server)[%d] = %q, want %q", i, serverCols[i].Name, name)
		}
	}

	if got := rt.ColumnsForSide(datatable.Side(99)); got != nil {
		t.Errorf("ColumnsForSide(invalid) = %v, want nil", got)
	}

	// Invalid tag combinations must be refused.
	type bothTags struct {
		X int `table:"x,server,client"`
	}
	type dupServer struct {
		X int `table:"x,server,server"`
	}
	type dupClient struct {
		X int `table:"x,client,client"`
	}
	type ignoredServer struct {
		X int `table:"-,server"`
	}
	type ignoredClient struct {
		X int `table:"-,client"`
	}
	type keyServer struct {
		ID string `table:"id,key,server"`
	}
	type keyClient struct {
		ID string `table:"id,key,client"`
	}

	for name, fn := range map[string]func() (*datatable.RowType, error){
		"server+client":  datatable.RowTypeFor[bothTags],
		"dup server":     datatable.RowTypeFor[dupServer],
		"dup client":     datatable.RowTypeFor[dupClient],
		"ignored server": datatable.RowTypeFor[ignoredServer],
		"ignored client": datatable.RowTypeFor[ignoredClient],
		"key server":     datatable.RowTypeFor[keyServer],
		"key client":     datatable.RowTypeFor[keyClient],
	} {
		if _, err := fn(); err == nil {
			t.Errorf("%s: RowTypeFor succeeded, want error", name)
		}
	}
}

func TestMarshalYAMLSideAndReloadWithFullRowType(t *testing.T) {
	rows := []dropRow{
		{ID: "d1", Item: "sword", Weight: 0.15, Secret: "anti_cheat_tier_1", Note: "Rare blade", Label: "Epic"},
		{ID: "d2", Item: "potion", Weight: 0.85, Secret: "common_bucket", Note: "Restores HP", Label: "Common"},
	}

	// Client YAML strips server columns, keeps struct order, and is deterministic.
	client1, err := datatable.MarshalYAMLSide(rows, datatable.Client)
	if err != nil {
		t.Fatalf("MarshalYAMLSide(Client): %v", err)
	}
	client2, err := datatable.MarshalYAMLSide(rows, datatable.Client)
	if err != nil {
		t.Fatalf("MarshalYAMLSide(Client) 2: %v", err)
	}
	if !bytes.Equal(client1, client2) {
		t.Fatalf("MarshalYAMLSide(Client) not deterministic:\n%s\n---\n%s", client1, client2)
	}

	const wantClient = datatable.SchemaComment + "\n" + "version: 1\nrows:\n" +
		"  - id: d1\n    item: sword\n    note: Rare blade\n    label: Epic\n" +
		"  - id: d2\n    item: potion\n    note: Restores HP\n    label: Common\n"
	if string(client1) != wantClient {
		t.Fatalf("MarshalYAMLSide(Client) =\n%s\nwant:\n%s", client1, wantClient)
	}

	// Scan client output for any server column name or server-only value.
	for _, forbidden := range []string{"weight", "secret_tag", "anti_cheat_tier_1", "common_bucket"} {
		if strings.Contains(string(client1), forbidden) {
			t.Errorf("client output leaked %q:\n%s", forbidden, client1)
		}
	}

	// Client loads the stripped file with the full row type; missing server columns stay at zero
	// and schema:"required" on server column Weight does not block loading.
	loaded, err := datatable.LoadYAML[dropRow]("drops.yaml", client1)
	if err != nil {
		t.Fatalf("LoadYAML[dropRow] on client output: %v", err)
	}
	if len(loaded) != 2 {
		t.Fatalf("len(loaded) = %d, want 2", len(loaded))
	}
	if loaded[0].ID != "d1" || loaded[0].Item != "sword" || loaded[0].Note != "Rare blade" || loaded[0].Label != "Epic" {
		t.Errorf("loaded[0] = %+v", loaded[0])
	}
	if loaded[0].Weight != 0 || loaded[0].Secret != "" || loaded[1].Weight != 0 || loaded[1].Secret != "" {
		t.Errorf("server columns should stay zero on client load: %+v", loaded)
	}

	// Server YAML strips client columns.
	serverBytes, err := datatable.MarshalYAMLSide(rows, datatable.Server)
	if err != nil {
		t.Fatalf("MarshalYAMLSide(Server): %v", err)
	}
	const wantServer = datatable.SchemaComment + "\n" + "version: 1\nrows:\n" +
		"  - id: d1\n    item: sword\n    weight: 0.15\n    secret_tag: anti_cheat_tier_1\n" +
		"  - id: d2\n    item: potion\n    weight: 0.85\n    secret_tag: common_bucket\n"
	if string(serverBytes) != wantServer {
		t.Fatalf("MarshalYAMLSide(Server) =\n%s\nwant:\n%s", serverBytes, wantServer)
	}
	for _, forbidden := range []string{"note", "label", "Rare blade"} {
		if strings.Contains(string(serverBytes), forbidden) {
			t.Errorf("server output leaked %q:\n%s", forbidden, serverBytes)
		}
	}

	// Both matches MarshalYAML byte for byte.
	bothBytes, err := datatable.MarshalYAMLSide(rows, datatable.Both)
	if err != nil {
		t.Fatalf("MarshalYAMLSide(Both): %v", err)
	}
	fullBytes, err := datatable.MarshalYAML(rows)
	if err != nil {
		t.Fatalf("MarshalYAML: %v", err)
	}
	if !bytes.Equal(bothBytes, fullBytes) {
		t.Fatalf("MarshalYAMLSide(Both) differs from MarshalYAML:\n%s\n---\n%s", bothBytes, fullBytes)
	}

	// Invalid side fails.
	if _, err := datatable.MarshalYAMLSide(rows, datatable.Side(42)); err == nil {
		t.Fatal("MarshalYAMLSide(invalid) succeeded, want error")
	}

	// Row type with only server columns yields flow {} rows on client.
	type serverOnly struct {
		Odds float64 `table:"odds,server"`
	}
	emptyClient, err := datatable.MarshalYAMLSide([]serverOnly{{Odds: 0.5}}, datatable.Client)
	if err != nil {
		t.Fatalf("MarshalYAMLSide(serverOnly, Client): %v", err)
	}
	if want := datatable.SchemaComment + "\n" + "version: 1\nrows:\n  - {}\n"; string(emptyClient) != want {
		t.Fatalf("serverOnly Client =\n%s\nwant:\n%s", emptyClient, want)
	}
}

func TestDocumentFilterAndMarshalSide(t *testing.T) {
	rt, err := datatable.RowTypeFor[dropRow]()
	if err != nil {
		t.Fatalf("RowTypeFor: %v", err)
	}

	// Input has comments mentioning server columns, mixed-case server key, out-of-order columns,
	// and an omitted optional client column (`label` has schema:"minLength=2").
	const canonical = `# Server drop weights - keep secret!
version: 1
rows:
  - note: Rare blade
    WEIGHT: 0.25 # weight comment
    item: sword
    id: d1
    secret_tag: boss_drop
  - id: d2
    item: potion
    weight: 0.75
    note: Restores HP
    label: Common
`
	doc, err := datatable.ParseDocument("drops.yaml", []byte(canonical))
	if err != nil {
		t.Fatalf("ParseDocument: %v", err)
	}

	clientBytes1, err := doc.MarshalSide(rt, datatable.Client)
	if err != nil {
		t.Fatalf("MarshalSide(Client): %v", err)
	}
	clientBytes2, err := doc.MarshalSide(rt, datatable.Client)
	if err != nil {
		t.Fatalf("MarshalSide(Client) 2: %v", err)
	}
	if !bytes.Equal(clientBytes1, clientBytes2) {
		t.Fatalf("Document.MarshalSide not deterministic:\n%s\n---\n%s", clientBytes1, clientBytes2)
	}

	const wantClient = datatable.SchemaComment + "\n" + "version: 1\nrows:\n" +
		"  - id: d1\n    item: sword\n    note: Rare blade\n" +
		"  - id: d2\n    item: potion\n    note: Restores HP\n    label: Common\n"
	if string(clientBytes1) != wantClient {
		t.Fatalf("Document.MarshalSide(Client) =\n%s\nwant:\n%s", clientBytes1, wantClient)
	}

	// Verify no server column name (in any case) or comment survives in client output.
	lowerOut := strings.ToLower(string(clientBytes1))
	for _, forbidden := range []string{"weight", "secret_tag", "boss_drop", "secret"} {
		if strings.Contains(lowerOut, forbidden) {
			t.Errorf("Document client output leaked %q:\n%s", forbidden, clientBytes1)
		}
	}

	// Stripped output loads cleanly with full row type (even though optional `label` with
	// minLength=2 was omitted on row 1 and required server `weight` was stripped!).
	loaded, err := datatable.LoadYAML[dropRow]("drops.yaml", clientBytes1)
	if err != nil {
		t.Fatalf("LoadYAML[dropRow] on Document client output: %v", err)
	}
	if len(loaded) != 2 || loaded[0].Weight != 0 || loaded[0].Label != "" || loaded[1].Label != "Common" {
		t.Fatalf("unexpected loaded rows: %+v", loaded)
	}

	// FilterSide returns a clean Document with struct-ordered columns.
	filteredDoc, err := doc.FilterSide(rt, datatable.Server)
	if err != nil {
		t.Fatalf("FilterSide(Server): %v", err)
	}
	if cols := filteredDoc.Columns(); strings.Join(cols, ",") != "id,item,weight,secret_tag" {
		t.Errorf("filtered Server columns = %v, want [id item weight secret_tag]", cols)
	}

	// Error cases for FilterSide.
	if _, err := (*datatable.Document)(nil).FilterSide(rt, datatable.Client); err == nil {
		t.Error("nil Document FilterSide succeeded, want error")
	}
	if _, err := doc.FilterSide(nil, datatable.Client); err == nil {
		t.Error("nil RowType FilterSide succeeded, want error")
	}
	if _, err := doc.FilterSide(rt, datatable.Side(99)); err == nil {
		t.Error("invalid Side FilterSide succeeded, want error")
	}
}

func TestRequiredOnServerColumnCheckedOnCanonicalNotClientLoad(t *testing.T) {
	// Canonical file missing required server column `weight`.
	const missingServerReq = "version: 1\nrows:\n  - id: d1\n    item: sword\n    note: Rare blade\n"

	// 1. Typed check (ValidateDocument / CheckFS / FilterSide / Schema) MUST refuse it.
	rt, err := datatable.RowTypeFor[dropRow]()
	if err != nil {
		t.Fatalf("RowTypeFor: %v", err)
	}
	doc, err := datatable.ParseDocument("drops.yaml", []byte(missingServerReq))
	if err != nil {
		t.Fatalf("ParseDocument: %v", err)
	}
	if err := rt.ValidateDocument("drops.yaml", doc); !errors.Is(err, datatable.ErrConstraint) {
		t.Fatalf("ValidateDocument error = %v, want ErrConstraint", err)
	}
	if _, err := doc.MarshalSide(rt, datatable.Client); !errors.Is(err, datatable.ErrConstraint) {
		t.Fatalf("MarshalSide error = %v, want ErrConstraint", err)
	}

	type itemRow struct {
		ID string `table:"id,key"`
	}
	reg := datatable.NewRegistry()
	if err := datatable.RegisterNamedRowType[itemRow](reg, "items", "data/items.yaml"); err != nil {
		t.Fatal(err)
	}
	if err := datatable.RegisterNamedRowType[dropRow](reg, "drops", "data/drops.yaml"); err != nil {
		t.Fatal(err)
	}
	fsys := fstest.MapFS{
		"data/items.yaml": {Data: []byte("version: 1\nrows:\n  - id: sword\n")},
		"data/drops.yaml": {Data: []byte(missingServerReq)},
	}
	problems := reg.CheckFS(fsys)
	if len(problems) != 1 || !strings.Contains(problems[0].Message, "weight") {
		t.Fatalf("CheckFS problems = %+v, want 1 problem mentioning weight", problems)
	}

	s, err := datatable.Schema[dropRow](jsonschema.Options{})
	if err != nil {
		t.Fatalf("Schema: %v", err)
	}
	if err := s.ValidateYAML([]byte(missingServerReq)); err == nil {
		t.Fatal("Schema.ValidateYAML accepted canonical row missing required server column weight")
	}

	// 2. Client LoadYAML, LoadCSV, and LoadJSON on stripped inputs MUST succeed (missing server column stays zero).
	rows, err := datatable.LoadYAML[dropRow]("drops.yaml", []byte(missingServerReq))
	if err != nil {
		t.Fatalf("LoadYAML[dropRow] failed on stripped file missing server required column: %v", err)
	}
	if len(rows) != 1 || rows[0].Weight != 0 {
		t.Fatalf("rows = %+v", rows)
	}
	csvRows, err := datatable.LoadCSV[dropRow]("drops.csv", []byte("id,item,note\nd1,sword,Rare blade\n"))
	if err != nil {
		t.Fatalf("LoadCSV[dropRow] failed on stripped file missing server required column: %v", err)
	}
	if len(csvRows) != 1 || csvRows[0].Weight != 0 || csvRows[0].Note != "Rare blade" {
		t.Fatalf("csvRows = %+v", csvRows)
	}
	jsonRows, err := datatable.LoadJSON[dropRow]("drops.json", []byte(`[{"id":"d1","item":"sword","note":"Rare blade"}]`))
	if err != nil {
		t.Fatalf("LoadJSON[dropRow] failed on stripped file missing server required column: %v", err)
	}
	if len(jsonRows) != 1 || jsonRows[0].Weight != 0 || jsonRows[0].Note != "Rare blade" {
		t.Fatalf("jsonRows = %+v", jsonRows)
	}

	// 3. Required on a Both-side column (`item`) is STILL enforced by LoadYAML, LoadCSV, and LoadJSON.
	const missingBothReq = "version: 1\nrows:\n  - id: d1\n    note: Rare blade\n"
	if _, err := datatable.LoadYAML[dropRow]("drops.yaml", []byte(missingBothReq)); !errors.Is(err, datatable.ErrConstraint) {
		t.Fatalf("LoadYAML missing Both required column error = %v, want ErrConstraint", err)
	}
	if _, err := datatable.LoadCSV[dropRow]("drops.csv", []byte("id,note\nd1,Rare blade\n")); !errors.Is(err, datatable.ErrConstraint) {
		t.Fatalf("LoadCSV missing Both required column error = %v, want ErrConstraint", err)
	}
	if _, err := datatable.LoadJSON[dropRow]("drops.json", []byte(`[{"id":"d1","note":"Rare blade"}]`)); !errors.Is(err, datatable.ErrConstraint) {
		t.Fatalf("LoadJSON missing Both required column error = %v, want ErrConstraint", err)
	}

	// 4. Value constraints on a server column ARE still enforced if the cell is present.
	const badServerValue = "version: 1\nrows:\n  - id: d1\n    item: sword\n    weight: -1\n"
	if _, err := datatable.LoadYAML[dropRow]("drops.yaml", []byte(badServerValue)); !errors.Is(err, datatable.ErrConstraint) {
		t.Fatalf("LoadYAML negative server weight error = %v, want ErrConstraint", err)
	}
}

func TestEmbeddedStructSideTags(t *testing.T) {
	type baseColumns struct {
		ID     string  `table:"id,key"`
		Weight float64 `table:"weight,server"`
	}
	type fullRow struct {
		baseColumns
		Note string `table:"note,client"`
	}
	rt, err := datatable.RowTypeFor[fullRow]()
	if err != nil {
		t.Fatalf("RowTypeFor[fullRow]: %v", err)
	}
	clientCols := rt.ColumnsForSide(datatable.Client)
	if len(clientCols) != 2 || clientCols[0].Name != "id" || clientCols[1].Name != "note" {
		t.Fatalf("ColumnsForSide(Client) = %+v, want [id note]", clientCols)
	}
	out, err := datatable.MarshalYAMLSide([]fullRow{{baseColumns: baseColumns{ID: "d1", Weight: 0.4}, Note: "Hi"}}, datatable.Client)
	if err != nil {
		t.Fatalf("MarshalYAMLSide: %v", err)
	}
	if strings.Contains(string(out), "weight") || !strings.Contains(string(out), "note: Hi") {
		t.Fatalf("unexpected embedded client output:\n%s", out)
	}
}
