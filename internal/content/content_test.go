package content

import (
	"context"
	"strings"
	"testing"

	"github.com/hihipy/metabase-omnibus/internal/fakemb"
	"github.com/hihipy/metabase-omnibus/internal/metabase"
)

type run struct {
	srv     *fakemb.Server
	cat     *Catalog
	res     *Result
	items   []Item
	skipped []Skipped
	library string // every shared definition, joined
	all     string // every item and definition, joined, for scanning
}

func export(t *testing.T, opt Options, personal bool) run {
	return exportFor(t, opt, personal, nil)
}

func exportFor(t *testing.T, opt Options, personal bool, dbs map[int]bool) run {
	return exportWith(t, fakemb.New(t), opt, personal, dbs)
}

func exportWith(t *testing.T, srv *fakemb.Server, opt Options, personal bool, dbs map[int]bool) run {
	t.Helper()
	c, err := metabase.New(context.Background(), metabase.Config{URL: srv.URL, APIKey: fakemb.APIKey, AllowHTTP: true})
	if err != nil {
		t.Fatal(err)
	}
	cat, err := List(context.Background(), c, personal)
	if err != nil {
		t.Fatal(err)
	}
	if dbs != nil {
		cat.Restrict(dbs)
	}
	keep := map[int]bool{}
	for _, col := range cat.Collections {
		keep[col.ID] = true
	}
	res, err := Export(context.Background(), c, cat, keep, opt)
	if err != nil {
		t.Fatal(err)
	}
	var b, lib strings.Builder
	for _, it := range res.Items {
		b.WriteString(it.Markdown)
	}
	for _, l := range res.Library {
		lib.WriteString(l.Markdown)
	}
	b.WriteString(lib.String())
	return run{srv, cat, res, res.Items, res.Skipped, lib.String(), b.String()}
}

func TestCollectionsSkipPersonalAndArchived(t *testing.T) {
	r := export(t, Options{}, false)
	var paths []string
	for _, c := range r.cat.Collections {
		paths = append(paths, c.Path)
	}
	want := "Our analytics|Our analytics > Finance|Our analytics > Finance > Reports"
	if got := strings.Join(paths, "|"); got != want {
		t.Errorf("collections = %s\nwant %s", got, want)
	}
	if r.srv.Saw("GET /api/card/12") || r.srv.Saw("GET /api/dashboard/4") {
		t.Error("fetched an item from a personal collection")
	}
}

func TestNoDescriptions(t *testing.T) {
	r := export(t, Options{}, false)
	for _, c := range append(fakemb.Canaries, fakemb.Description, fakemb.TextCard) {
		if strings.Contains(r.all, c) {
			t.Errorf("export without free text contains %s", c)
		}
	}
}

func TestDescriptions(t *testing.T) {
	r := export(t, Options{IncludeText: true}, false)
	for _, s := range []string{fakemb.Description, fakemb.TextCard} {
		if !strings.Contains(r.all, s) {
			t.Errorf("export with free text is missing %s", s)
		}
	}
	for _, c := range fakemb.Canaries {
		if strings.Contains(r.all, c) {
			t.Errorf("free text must never unlock %s", c)
		}
	}
}

func TestNativeQuestion(t *testing.T) {
	r := export(t, Options{FieldNames: map[int]string{202: "PUBLIC.PEOPLE.STATE"}, DBNames: map[int]string{1: "Sample Database"}}, false)
	for _, s := range []string{
		"### [Q10] Orders by state",
		"- Database: Sample Database",
		"[[AND STATE = {{state}}]]",
		"- Built on: [M11] Order base",
		"- Snippets: completed",
		"- On dashboards: [D3] Sales overview",
		"{{state}} string/=, filters column PUBLIC.PEOPLE.STATE",
		"Result columns: STATE Text, count BigInteger",
		"- Dates: created 2026-01-05, updated 2026-11-10, last run 2026-12-01",
		"average query time 1.3 s",
		"1 alert",
		"- Status: verified; pinned in its collection; shared by public link",
		`STATE as "State name"`,
		"- Click: STATE opens [D3] Sales overview",
	} {
		if !strings.Contains(r.all, s) {
			t.Errorf("export is missing %q", s)
		}
	}
}

func TestQueryBuilderIsCompiledNotRun(t *testing.T) {
	r := export(t, Options{}, false)
	if !r.srv.Saw("POST /api/dataset/native") {
		t.Error("the model was not compiled to SQL")
	}
	if !strings.Contains(r.all, "SQL, compiled from the query builder") || !strings.Contains(r.all, `FROM "PUBLIC"."ORDERS"`) {
		t.Error("compiled SQL is missing")
	}
	// fakemb fails the test by itself if anything asked it to run a query.
}

func TestNoCompile(t *testing.T) {
	r := export(t, Options{NoCompile: true}, false)
	if r.srv.Saw("POST /api/dataset/native") {
		t.Error("-no-compile still compiled")
	}
}

func TestDashboard(t *testing.T) {
	r := export(t, Options{}, false)
	for _, s := range []string{
		"### [D3] Sales overview",
		"- Filters: State (string/=, values from [M11] Order base)",
		`[Q10] Orders by state (shown as "Orders, by state") in Our analytics > Finance > Reports`,
		"Combined in one chart with [Q15] Second series",
		"State to variable {{state}}",
		"text card: (left out",
		"link card that opens a web address (not written)",
		"- Subscriptions: 1",
		"- Used by: linked from [Q10] Orders by state, by a click",
	} {
		if !strings.Contains(r.all, s) {
			t.Errorf("dashboard is missing %q", s)
		}
	}
}

func TestLibrary(t *testing.T) {
	r := export(t, Options{FieldNames: map[int]string{102: "PUBLIC.ORDERS.TOTAL"}, TableNames: map[int]string{2: "PUBLIC.ORDERS"}}, false)
	for _, s := range []string{
		"### [SN1] completed", "STATUS = 'complete'", "- Used by: [Q10] Orders by state",
		"### [SN2] unused", "- Used by: nothing in this export",
		"### [SG1] Big orders", "segment on table PUBLIC.ORDERS", `[">",["field","PUBLIC.ORDERS.TOTAL"`, "- Used by: [M11] Order base",
		"### [SG2] Unused segment",
		"### [TL1] Launches", "- 2026-03-01: Store opened",
	} {
		if !strings.Contains(r.library, s) {
			t.Errorf("library is missing %q", s)
		}
	}
	if strings.Contains(r.library, "CANARY_PERSONAL") {
		t.Error("a timeline in a personal collection was exported")
	}
	unused := map[string]bool{}
	for _, l := range r.res.Library {
		if !l.InUse() {
			unused[l.Label] = true
		}
	}
	if !unused["SN2"] || !unused["SG2"] || unused["SN1"] || unused["SG1"] || unused["TL1"] {
		t.Errorf("unused definitions = %v, want SN2 and SG2", unused)
	}
}

func TestUsage(t *testing.T) {
	r := export(t, Options{}, false)
	byLabel := map[string]Item{}
	for _, it := range r.items {
		byLabel[it.Label] = it
	}
	if q := byLabel["Q15"]; !q.InUse() || !strings.Contains(strings.Join(q.Dashboards, ";"), "combined into another card's chart") {
		t.Errorf("a question shown only as a second series must count as on its dashboard: %+v", q.Dashboards)
	}
	if m := byLabel["M11"]; !strings.Contains(m.Markdown, "- Uses definitions: [SG1] Big orders") || !strings.Contains(m.Markdown, "supplies the values of filter") || !strings.Contains(m.Markdown, "saved as a table in the database") {
		t.Errorf("M11 is missing its filter-source use or its persisted status:\n%s", m.Markdown)
	}
	if m := byLabel["M11"]; !strings.Contains(m.Markdown, "on 1 dashboard outside this export") {
		t.Errorf("M11 sits on a dashboard in a personal collection, which should count as a use:\n%s", m.Markdown)
	}
	if q := byLabel["Q10"]; q.Alerts != 1 || q.LastRun != "2026-12-01" {
		t.Errorf("Q10 alerts = %d, last run = %q", q.Alerts, q.LastRun)
	}
	if d := byLabel["D3"]; d.Alerts != 1 {
		t.Errorf("D3 subscriptions = %d, want 1", d.Alerts)
	}
}

func TestCoverage(t *testing.T) {
	r := export(t, Options{}, false)
	got := map[string]string{}
	for _, e := range r.res.Coverage.Endpoints() {
		got[e.Path] = e.Result
	}
	for path, want := range map[string]string{
		"/api/action":          "these credentials may not read it",
		"/api/notification":    "not in this Metabase version",
		"/api/segment":         "2 items read",
		"/api/card?f=archived": "2 items read",
	} {
		if got[path] != want {
			t.Errorf("coverage for %s = %q, want %q", path, got[path], want)
		}
	}
	found := false
	for _, u := range r.res.Coverage.Unknown() {
		if u.Kind == "card" && u.Field == fakemb.UnknownField {
			found = true
		}
		if u.Field == "last-edit-info" || u.Field == "creator" {
			t.Errorf("%s is withheld on purpose, not unknown", u.Field)
		}
	}
	if !found {
		t.Errorf("unknown fields = %+v, want %s on card", r.res.Coverage.Unknown(), fakemb.UnknownField)
	}
	trash := r.cat.Trash()
	if len(trash) != 1 || trash[0].Label != "Q13" {
		t.Errorf("trash = %+v, want Q13", trash)
	}
}

func TestPersonalOptIn(t *testing.T) {
	r := export(t, Options{}, true)
	found := false
	for _, c := range r.cat.Collections {
		found = found || c.Personal
	}
	if !found {
		t.Error("-include-personal did not include the personal collection")
	}
}

func TestRestrictToDatabases(t *testing.T) {
	all := export(t, Options{}, false)
	if !strings.Contains(all.all, "Other database question") {
		t.Fatal("with no database chosen, every question should be exported")
	}
	one := exportFor(t, Options{}, false, map[int]bool{1: true})
	if strings.Contains(one.all, "Other database question") || one.srv.Saw("GET /api/card/14") {
		t.Error("a question on an unchosen database was exported or fetched")
	}
	if !strings.Contains(one.all, "Orders by state") || !strings.Contains(one.all, "Sales overview") {
		t.Error("questions and dashboards on the chosen database went missing")
	}
	none := exportFor(t, Options{}, false, map[int]bool{99: true})
	if len(none.items) != 0 {
		t.Errorf("no question uses database 99, but %d items were exported", len(none.items))
	}
}

func TestItemDetails(t *testing.T) {
	r := export(t, Options{}, false)
	byLabel := map[string]Item{}
	for _, it := range r.items {
		byLabel[it.Label] = it
		if !strings.HasPrefix(it.Markdown, "### ["+it.Label+"] ") {
			t.Errorf("%s does not open with its own heading", it.Label)
		}
		if it.Markdown != it.Head+it.SQLBlock+it.Tail {
			t.Errorf("%s: Markdown is not Head, SQLBlock, and Tail joined", it.Label)
		}
	}
	q, m, d := byLabel["Q10"], byLabel["M11"], byLabel["D3"]
	if q.Kind != "question" || q.SQL != "native" || q.Display != "bar" || q.Updated != "2026-11-10" ||
		q.Collection.Path != "Our analytics > Finance > Reports" || len(q.Dashboards) != 1 {
		t.Errorf("Q10 = %+v", q)
	}
	if m.Kind != "model" || m.SQL != "compiled" {
		t.Errorf("M11 = %+v", m)
	}
	if d.Kind != "dashboard" || d.Cards != 3 {
		t.Errorf("D3 = %+v", d)
	}
	if r.items[0].Label != "D3" {
		t.Errorf("dashboards should come first in their collection; first item is %s", r.items[0].Label)
	}
}

func TestOneFailureSkipsOneItem(t *testing.T) {
	srv := fakemb.New(t)
	srv.Deny = map[string]int{"/api/card/11": 403, "/api/dashboard/3": 500}
	r := exportWith(t, srv, Options{}, false, nil)
	if len(r.skipped) != 2 {
		t.Fatalf("skipped = %+v, want the model and the dashboard", r.skipped)
	}
	got := r.skipped[0].Label + " " + r.skipped[1].Label
	if got != "D3 M11" {
		t.Errorf("skipped labels = %q, want D3 then M11", got)
	}
	for _, sk := range r.skipped {
		if sk.Reason == "" || sk.Collection == "" || sk.Name == "" {
			t.Errorf("skipped entry is missing details: %+v", sk)
		}
	}
	if !strings.Contains(r.all, "### [Q10] Orders by state") {
		t.Error("the question that could be fetched was not exported")
	}
}

func TestParallelExportKeepsItsOrder(t *testing.T) {
	one := export(t, Options{Workers: 1}, false)
	many := export(t, Options{Workers: 8}, false)
	if one.all != many.all {
		t.Error("the export changed with the number of workers")
	}
}

func TestRootNameComesFromMetabase(t *testing.T) {
	srv := fakemb.New(t)
	srv.RootName = "Unsere Analysen"
	r := exportWith(t, srv, Options{}, false, nil)
	if r.cat.Collections[0].Path != "Unsere Analysen" || !strings.Contains(r.all, "Unsere Analysen > Finance > Reports") {
		t.Errorf("root = %q; the root collection's own name should be used", r.cat.Collections[0].Path)
	}
}
