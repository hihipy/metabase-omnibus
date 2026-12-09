package main

import (
	"context"
	"encoding/csv"
	"encoding/json"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/hihipy/metabase-omnibus/internal/content"
	"github.com/hihipy/metabase-omnibus/internal/fakemb"
	"github.com/hihipy/metabase-omnibus/internal/schema"
)

// exportAll runs the whole command against the fake and returns every file it
// wrote, keyed by path relative to the output folder.
func exportAll(t *testing.T, extra ...string) (*fakemb.Server, map[string]string) {
	t.Helper()
	srv := fakemb.New(t)
	return srv, exportFrom(t, srv, extra...)
}

// exportFrom runs the whole command against a given fake, so a test can set
// it up to fail first.
func exportFrom(t *testing.T, srv *fakemb.Server, extra ...string) map[string]string {
	t.Helper()
	return exportCmd(t, srv, true, true, extra...)
}

func exportCmd(t *testing.T, srv *fakemb.Server, doSchema, doContent bool, extra ...string) map[string]string {
	t.Helper()
	out := t.TempDir()
	t.Setenv("METABASE_API_KEY", fakemb.APIKey)
	t.Setenv("METABASE_USERNAME", "")
	t.Setenv("METABASE_PASSWORD", "")

	args := append([]string{"-url", srv.URL, "-allow-http", "-all", "-layout", "parts", "-out", out}, extra...)
	if err := run(context.Background(), args, doSchema, doContent); err != nil {
		t.Fatal(err)
	}

	files := map[string]string{}
	filepath.WalkDir(out, func(p string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(out, p)
		files[filepath.ToSlash(rel)] = string(b)
		return nil
	})
	return files
}

// file returns the one exported file whose name ends with suffix.
func file(t *testing.T, files map[string]string, suffix string) (string, string) {
	t.Helper()
	var found []string
	for name := range files {
		if strings.HasSuffix(name, suffix) {
			found = append(found, name)
		}
	}
	if len(found) != 1 {
		t.Fatalf("want one file ending in %s, found %v among %v", suffix, found, keys(files))
	}
	return found[0], files[found[0]]
}

func TestExportLayout(t *testing.T) {
	_, files := exportAll(t)
	want := []string{"00-START-HERE-guide.md", "01-questions-finance.md", "02-definitions.md", "03-schema-sample-database.md", "04-catalog.csv"}
	if strings.Join(keys(files), ",") != strings.Join(want, ",") {
		t.Errorf("wrote %v, want %v", keys(files), want)
	}
	for name := range files {
		if strings.Contains(name, "/") {
			t.Errorf("%s is in a subfolder; the export should be flat", name)
		}
		if strings.Contains(name, "Personal") || strings.Contains(name, "CANARY") {
			t.Errorf("wrote a file for a personal collection: %s", name)
		}
	}
}

func TestGuideListsEveryFileAndItem(t *testing.T) {
	_, files := exportAll(t)
	_, guide := file(t, files, "-guide.md")
	for name := range files {
		if !strings.Contains(guide, "`"+name+"`") {
			t.Errorf("the guide does not list %s", name)
		}
	}
	for _, want := range []string{"| D3 |", "| M11 |", "| Q10 |", "### Our analytics > Finance > Reports", "question, bar",
		"native", "compiled", "2026-11-10", "| Q10 | Orders by state | question, bar | Sample Database | D3 |",
		"| Sample Database | h2 | 2 | 3 | 3 |", "## Summary", "| SN2 | unused | snippet |", "### In the Trash", "| Q13 | Archived question |",
		"## What This Export Could and Could Not See", "| `/api/action` | model actions | these credentials may not read it |",
		"| card | `" + fakemb.UnknownField + "` | 1 of 3 |"} {
		if !strings.Contains(guide, want) {
			t.Errorf("the guide is missing %q:\n%s", want, guide)
		}
	}
}

func TestQuestionsFile(t *testing.T) {
	_, files := exportAll(t)
	_, q := file(t, files, "01-questions-finance.md")
	for _, want := range []string{"# Questions and Dashboards\n", content.FileNote,
		"## Our analytics > Finance\n", "### [D3] Sales overview", "### [M11] Order base",
		"## Our analytics > Finance > Reports\n", "### [Q10] Orders by state", "filters column PUBLIC.PEOPLE.STATE"} {
		if !strings.Contains(q, want) {
			t.Errorf("the questions file is missing %q", want)
		}
	}
	if strings.Index(q, "## Our analytics > Finance\n") > strings.Index(q, "## Our analytics > Finance > Reports\n") {
		t.Error("collections are out of order")
	}
	_, d := file(t, files, "02-definitions.md")
	for _, want := range []string{"# Shared Definitions\n", "## SQL Snippets\n", "### [SN1] completed", "## Segments\n",
		"### [SG1] Big orders", "## Timelines\n"} {
		if !strings.Contains(d, want) {
			t.Errorf("the definitions file is missing %q", want)
		}
	}
	if strings.Contains(q, "## SQL Snippets") {
		t.Error("snippets belong in the definitions file, not the questions file")
	}
}

func TestSkippedItemsAreListedNotLost(t *testing.T) {
	srv := fakemb.New(t)
	srv.Deny = map[string]int{"/api/card/10": 403}
	files := exportFrom(t, srv)
	_, guide := file(t, files, "-guide.md")
	if !strings.Contains(guide, "### Not Exported") || !strings.Contains(guide, "| Q10 | Orders by state |") || !strings.Contains(guide, "403") {
		t.Errorf("the guide should list the skipped question and why:\n%s", guide)
	}
	if _, q := file(t, files, "01-questions-finance.md"); !strings.Contains(q, "[M11] Order base") {
		t.Error("one denied question stopped the rest of the export")
	}
}

func TestUnreadableDatabaseDoesNotStopTheRun(t *testing.T) {
	srv := fakemb.New(t)
	srv.Deny = map[string]int{"/api/database/1/metadata": 403}
	files := exportFrom(t, srv)
	// With the only database unreadable there is nothing to write, and the
	// run still ends cleanly instead of with an error.
	if len(files) != 0 {
		t.Errorf("an export with nothing in it wrote %v", keys(files))
	}
}

func TestGuideListsFailedDatabases(t *testing.T) {
	bd := &bundle{dbNames: map[int]string{},
		dbs:    []dbInfo{{db: schema.Database{ID: 1, Name: "Sales DB", Engine: "postgres"}, schemas: 1, tables: 3}},
		failed: []failedDB{{"Finance DB", "GET /api/database/2/metadata: HTTP 403"}}}
	md := bd.guide(guideName)
	for _, want := range []string{"| Sales DB | postgres | 1 | 3 | 0 |", "| Finance DB | GET /api/database/2/metadata: HTTP 403 |"} {
		if !strings.Contains(md, want) {
			t.Errorf("the guide is missing %q:\n%s", want, md)
		}
	}
}

func TestSchemaText(t *testing.T) {
	_, files := exportAll(t)
	_, s := file(t, files, "-schema-sample-database.md")
	for _, want := range []string{"# Database Schema\n", "no data values", "## Sample Database, Schema ANALYTICS",
		"## Sample Database, Schema PUBLIC", "ORDERS  pk ID\n", "fk USER_ID > PEOPLE.ID", "MONTHLY\n  cols MONTH DATE"} {
		if !strings.Contains(s, want) {
			t.Errorf("the schema file is missing %q:\n%s", want, s)
		}
	}
	if strings.Contains(s, "Shared Tables") {
		t.Error("no table repeats, so there should be no Shared Tables group")
	}
}

func TestSchemaJSON(t *testing.T) {
	_, files := exportAll(t, "-schema-format", "json")
	_, raw := file(t, files, "-schema-sample-database.json")
	var docs []schema.Doc
	if err := json.Unmarshal([]byte(raw), &docs); err != nil {
		t.Fatalf("the JSON schema file does not parse: %v\n%s", err, raw)
	}
	var names []string
	for _, d := range docs {
		names = append(names, d.Metadata.Schema)
	}
	if strings.Join(names, ",") != "ANALYTICS,PUBLIC" || len(docs[1].Tables) != 2 {
		t.Errorf("schemas = %v", names)
	}
}

func TestBadFlags(t *testing.T) {
	srv := fakemb.New(t)
	t.Setenv("METABASE_API_KEY", fakemb.APIKey)
	for _, args := range [][]string{{"-schema-format", "yaml"}, {"-max-tokens", "-1"}, {"-layout", "one"}} {
		all := append([]string{"-url", srv.URL, "-allow-http", "-all", "-out", t.TempDir()}, args...)
		if err := run(context.Background(), all, true, true); err == nil {
			t.Errorf("%v was accepted", args)
		}
	}
}

// The single layout writes one Markdown file, guide first, holding every
// question and the schema, beside the catalog. A tiny budget does not split
// it, and nothing is lost against the split layout.
func TestSingleLayout(t *testing.T) {
	_, files := exportAll(t, "-layout", "single", "-max-tokens", "20")
	want := []string{"catalog.csv", "everything.md"}
	if strings.Join(keys(files), ",") != strings.Join(want, ",") {
		t.Fatalf("wrote %v, want %v", keys(files), want)
	}
	md := files["everything.md"]
	g := strings.Index(md, "## Files")
	q := strings.Index(md, "# Questions and Dashboards\n")
	sc := strings.Index(md, "# Database Schema\n")
	if g < 0 || q < g || sc < q {
		t.Errorf("sections out of order or missing: guide %d, questions %d, schema %d", g, q, sc)
	}
	if strings.Contains(md, "Part 1 of") || strings.Contains(md, "(continued)") {
		t.Error("single layout was split")
	}
	if strings.Contains(md, "| File |") {
		t.Error("single layout guide still has a File column")
	}
	if !strings.Contains(md, "`catalog.csv`") {
		t.Error("guide does not mention the catalog")
	}
	_, parts := exportAll(t)
	for name, body := range parts {
		if !strings.Contains(name, "-questions-") {
			continue
		}
		for _, line := range strings.Split(body, "\n") {
			if strings.HasPrefix(line, "### [") && !strings.Contains(md, line) {
				t.Errorf("single layout is missing %q", line)
			}
		}
	}
	if !strings.Contains(files["catalog.csv"], ",everything.md") {
		t.Error("catalog file column does not point at everything.md")
	}
}

// With JSON schema the single layout keeps the schema as its own file.
func TestSingleLayoutJSON(t *testing.T) {
	_, files := exportAll(t, "-layout", "single", "-schema-format", "json")
	want := []string{"catalog.csv", "everything.md", "schema.json"}
	if strings.Join(keys(files), ",") != strings.Join(want, ",") {
		t.Fatalf("wrote %v, want %v", keys(files), want)
	}
	if strings.Contains(files["everything.md"], "the database schema") {
		t.Error("guide claims the Markdown file holds the schema")
	}
}

// A tiny budget splits every item into its own part; each still appears
// exactly once, the guide points at the right part, and a collection split
// across parts repeats its heading.
func TestSplitting(t *testing.T) {
	_, files := exportAll(t, "-max-tokens", "20")
	var parts []string
	for name := range files {
		if strings.Contains(name, "-questions-") {
			parts = append(parts, name)
		}
	}
	if len(parts) < 3 {
		t.Fatalf("a 20-token budget wrote %d questions files", len(parts))
	}
	_, guide := file(t, files, "-guide.md")
	for _, label := range []string{"D3", "M11", "Q10"} {
		holders := 0
		for _, p := range parts {
			if strings.Contains(files[p], "### ["+label+"] ") {
				holders++
				num := fileNumber(p)
				if !regexp.MustCompile(`\| ` + label + ` \|[^\n]*\| ` + num + ` \|\n`).MatchString(guide) {
					t.Errorf("the guide does not place %s in part %s", label, num)
				}
			}
		}
		if holders != 1 {
			t.Errorf("%s is in %d questions files", label, holders)
		}
	}
	continued := false
	for _, p := range parts {
		continued = continued || strings.Contains(files[p], " (continued)\n")
	}
	if !continued {
		t.Error("a collection split across parts should repeat its heading as continued")
	}
}

func TestPack(t *testing.T) {
	blocks := []block{{section: "A", text: "aaaa"}, {section: "A", text: "bbbb"}, {section: "B", text: "cccc"}}
	parts, owner := pack(blocks, 0)
	if len(parts) != 1 || strings.Join(owner2s(owner), "") != "000" {
		t.Errorf("budget 0: %d parts, owners %v", len(parts), owner)
	}
	parts, owner = pack(blocks, 12)
	if len(parts) != 3 || strings.Join(owner2s(owner), "") != "012" {
		t.Fatalf("budget 12: %d parts, owners %v", len(parts), owner)
	}
	if got := parts[1].body.String(); got != "## A (continued)\n\nbbbb" {
		t.Errorf("second part = %q", got)
	}
}

func owner2s(o []int) []string {
	s := make([]string, len(o))
	for i, n := range o {
		s[i] = string(rune('0' + n))
	}
	return s
}

func TestFindFolds(t *testing.T) {
	long := " FROM %s.participant p JOIN %s.site s ON p.site_id = s.id /* " + strings.Repeat("x", minFoldBytes) + " */"
	sql := func(s string) string { return "SELECT count(*)" + strings.ReplaceAll(long, "%s", s) }
	items := []content.Item{
		{Label: "Q1", Name: "Enrollment", DatabaseID: 1, SQLText: sql("s_a"), SQLBlock: "x"},
		{Label: "Q2", Name: "Enrollment", DatabaseID: 2, SQLText: sql("s_b"), SQLBlock: "x"},
		{Label: "Q3", Name: "Enrollment copy", DatabaseID: 1, SQLText: "  " + sql("s_a") + "\n", SQLBlock: "x"},
		{Label: "Q4", Name: "Other", DatabaseID: 1, SQLText: sql("s_a_old"), SQLBlock: "x"},
		{Label: "Q5", Name: "Short", DatabaseID: 1, SQLText: "SELECT 1", SQLBlock: "x"},
		{Label: "Q6", Name: "Short", DatabaseID: 2, SQLText: "SELECT 1", SQLBlock: "x"},
	}
	names := map[int][]string{1: {"s_a", "s_a_old"}, 2: {"s_b"}}
	folds := findFolds(items, names)
	if len(folds) != 3 || folds[1].first != 0 || folds[2].first != 0 || folds[3].first != 0 {
		t.Fatalf("folds = %+v", folds)
	}
	if note := foldNote(folds[1], items); note != "\nSQL: the same as [Q1] Enrollment, shown earlier, except that this one reads schema s_b where that one reads s_a.\n" {
		t.Errorf("note = %q", note)
	}
	if note := foldNote(folds[2], items); note != "\nSQL: the same as [Q1] Enrollment, shown earlier.\n" {
		t.Errorf("same-schema note = %q", note)
	}
	if _, ok := folds[5]; ok {
		t.Error("short SQL was folded")
	}
}

func TestReplaceWord(t *testing.T) {
	for _, c := range [][4]string{
		{"FROM s_a.t JOIN s_a_old.u", "s_a", "X", "FROM X.t JOIN s_a_old.u"},
		{`"s_a"."t"`, "s_a", "X", `"X"."t"`},
		{"s_a", "s_a", "X", "X"},
		{"xs_a", "s_a", "X", "xs_a"},
		{"abc", "", "X", "abc"},
	} {
		if got := replaceWord(c[0], c[1], c[2]); got != c[3] {
			t.Errorf("replaceWord(%q, %q) = %q, want %q", c[0], c[1], got, c[3])
		}
	}
}

func TestFindCrossDB(t *testing.T) {
	col := func(id int) content.Collection { return content.Collection{ID: id} }
	items := []content.Item{
		{Collection: col(5), DatabaseID: 1}, {Collection: col(5), DatabaseID: 1}, {Collection: col(5), DatabaseID: 1},
		{Collection: col(5), DatabaseID: 2},
		{Collection: col(5), Kind: "dashboard"},
		{Collection: col(6), DatabaseID: 1}, {Collection: col(6), DatabaseID: 2}, // a tie flags nothing
	}
	got := findCrossDB(items)
	if len(got) != 1 || got[0].item != 3 || got[0].usual != 1 || got[0].others != 3 {
		t.Errorf("findCrossDB = %+v", got)
	}
}

func TestSharedTables(t *testing.T) {
	table := func(name string, own string) schema.Table {
		return schema.Table{Name: name, PrimaryKey: &schema.PrimaryKey{Columns: []string{"id"}},
			ForeignKeys: []schema.ForeignKey{{FromColumns: []string{"site_id"}, ToSchema: own, ToTable: "site", ToColumns: []string{"site_id"}}},
			Columns:     []schema.Column{{Name: "id", DataType: "int8"}, {Name: "site_id", DataType: "int8"}}}
	}
	doc := func(s string, extra ...schema.Table) schema.Doc {
		return schema.Doc{Metadata: schema.DocMetadata{Schema: s, Engine: "postgres"}, Tables: append([]schema.Table{table("query", s)}, extra...)}
	}
	bd := &bundle{schemas: []schemaDoc{
		{schema.Database{ID: 1, Name: "Study A"}, doc("s_a", schema.Table{Name: "ig_ae", Columns: []schema.Column{{Name: "x", DataType: "text"}}})},
		{schema.Database{ID: 2, Name: "Study B"}, doc("s_b")},
	}}
	var all strings.Builder
	for _, bl := range bd.schemaBlocks() {
		all.WriteString("[" + bl.section + "] " + bl.text)
	}
	got := all.String()
	for _, want := range []string{
		"[Shared Tables, Group 1] These 1 table are the same in each of: Study A (s_a); Study B (s_b).",
		"query  pk id\n  fk site_id > site\n",
		"[Study A, Schema s_a] Database Study A (postgres). 2 tables. 1 table listed below; the rest are in Shared Tables Group 1 (query).",
		"ig_ae\n  cols x text",
		"[Study B, Schema s_b] Database Study B (postgres). 1 table. 0 tables listed below",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("schema blocks are missing %q:\n%s", want, got)
		}
	}
	if strings.Count(got, "query  pk id") != 1 {
		t.Errorf("the shared table is written more than once:\n%s", got)
	}
}

// OpenClinica Insight-style notes: the same note on many tables, naming the
// table and schema in SQL quotes.
func TestCommonColumnNotes(t *testing.T) {
	note := func(tbl, s string) string {
		return `The related Study. SQL column name: "` + s + `"."` + tbl + `"."study_id"`
	}
	table := func(name, s string, own string) schema.Table {
		return schema.Table{Name: name, Description: `Table "` + s + `"."` + name + `"`, Columns: []schema.Column{
			{Name: "study_id", DataType: "int8", Description: note(name, s)},
			{Name: own, DataType: "text", Description: "Only on " + name},
		}}
	}
	doc := func(s string, tables ...schema.Table) schema.Doc {
		return schema.Doc{Metadata: schema.DocMetadata{Schema: s, Engine: "postgres"}, Tables: tables}
	}
	bd := &bundle{schemas: []schemaDoc{
		{schema.Database{ID: 1, Name: "Study A"}, doc("s_a", table("site", "s_a", "site_name"), table("ig_ae", "s_a", "ae_term"))},
		{schema.Database{ID: 2, Name: "Study B"}, doc("s_b", table("site", "s_b", "site_name"))},
	}}
	bd.buildSchemaText(0)
	if len(bd.files) != 1 {
		t.Fatalf("want one schema file without a budget, got %d", len(bd.files))
	}
	got := bd.files[0].body
	for _, want := range []string{
		"## Common Column Notes\n\nColumn notes that appear on 3 or more tables are written once here instead of in each table: 1 note.",
		`- study_id: The related Study. SQL column name: "{schema}"."{table}"."study_id"`,
		`These 1 table are the same in each of: Study A (s_a); Study B (s_b). "{schema}" stands for each one's schema.`,
		`about Table "{schema}"."site"`,
		`ig_ae`, `about Table "s_a"."ig_ae"`, "  notes\n    ae_term: Only on ig_ae\n",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("schema is missing %q:\n%s", want, got)
		}
	}
	if strings.Count(got, "The related Study") != 1 {
		t.Errorf("the common note is written more than once:\n%s", got)
	}
	if !strings.HasPrefix(bd.files[0].holds, "Common Column Notes; ") {
		t.Errorf("holds = %q", bd.files[0].holds)
	}

	// Split into the smallest parts: the notes get a file of their own, first,
	// and every part points to it instead of repeating them.
	bd.files, bd.num = nil, 0
	bd.buildSchemaText(1)
	if len(bd.files) < 3 || bd.files[0].name != "01-schema-common-column-notes.md" {
		t.Fatalf("want the notes file first, then parts; got %d files, first %q", len(bd.files), bd.files[0].name)
	}
	if !strings.Contains(bd.files[0].body, "- study_id: The related Study") {
		t.Errorf("the notes file is missing the note:\n%s", bd.files[0].body)
	}
	for _, f := range bd.files[1:] {
		if strings.Contains(f.body, "The related Study") || !strings.Contains(f.body, "`01-schema-common-column-notes.md`") {
			t.Errorf("%s should point to the notes file, not repeat it:\n%s", f.name, f.body)
		}
	}
}

func TestCatalog(t *testing.T) {
	_, files := exportAll(t)
	_, raw := file(t, files, "-catalog.csv")
	if !strings.HasPrefix(raw, "\ufeff") {
		t.Error("the catalog should start with a UTF-8 byte-order mark for Excel")
	}
	rows, err := csv.NewReader(strings.NewReader(strings.TrimPrefix(raw, "\ufeff"))).ReadAll()
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(rows[0], ",") != strings.Join(catalogHeader, ",") {
		t.Errorf("header = %v", rows[0])
	}
	if len(rows) != 5 { // header plus D3, M11, Q10, Q15
		t.Fatalf("got %d rows, want a header and 4 items:\n%s", len(rows), raw)
	}
	byLabel := map[string][]string{}
	for _, r := range rows[1:] {
		byLabel[r[4]] = r
	}
	q := byLabel["Q10"]
	if q == nil || q[0] != "Sample Database" || q[1] != "1" || q[2] != "question" || q[6] != "6" ||
		q[7] != "Our analytics > Finance > Reports" || q[9] != "native" || q[13] != "2026-12-01" ||
		q[18] != "[D3] Sales overview" || q[20] != "1" || q[21] != "true" {
		t.Errorf("Q10 row = %v", q)
	}
	if _, ok := files[q[len(q)-1]]; !ok {
		t.Errorf("the catalog's file column %q does not name a written file", q[len(q)-1])
	}
}

func TestCSVSafe(t *testing.T) {
	for in, want := range map[string]string{
		"=HYPERLINK(\"x\")": "'=HYPERLINK(\"x\")",
		"+1":                "'+1",
		"-draft":            "'-draft",
		"@SUM(A1)":          "'@SUM(A1)",
		"Orders by state":   "Orders by state",
		"":                  "",
	} {
		if got := csvSafe(in); got != want {
			t.Errorf("csvSafe(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestDefaultOut(t *testing.T) {
	now := time.Date(2026, 11, 20, 19, 25, 0, 0, time.Local)
	for host, want := range map[string]string{
		"lakeshore.insight.example.io": "metabase-lakeshore-20261120-1925",
		"metabase.acme.com":            "metabase-acme-20261120-1925",
		"www.acme.com:3000":            "metabase-acme-20261120-1925",
		"localhost:3000":               "metabase-localhost-20261120-1925",
	} {
		if got := filepath.Base(defaultOut(host, now)); got != want {
			t.Errorf("defaultOut(%q) = %q, want %q", host, got, want)
		}
	}
}

func TestSlug(t *testing.T) {
	for in, want := range map[string]string{
		"Lutzky-Quisinostat(PROD) - Standard Questions": "lutzky-quisinostat",
		"20251062-Hosein(PROD) - Standard Questions":    "20251062-hosein",
		"Schlumbrecht/George-Niraparib(PROD)":           "schlumbrecht-george",
		"Our analytics":                                 "our-analytics",
		"Alderuccio-Loncastuximab Tesirine(PROD)":       "alderuccio-loncastuximab",
		"(PROD)": "",
	} {
		if got := slug(in); got != want {
			t.Errorf("slug(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestRangeLabel(t *testing.T) {
	for _, c := range []struct {
		in   []string
		want string
	}{
		{[]string{"Wang(PROD)", "Wang(PROD)"}, "wang"},
		{[]string{"shared", "Lossos(PROD)", "Wang(PROD)"}, "shared-to-wang"},
		{nil, ""},
	} {
		if got := rangeLabel(c.in); got != c.want {
			t.Errorf("rangeLabel(%v) = %q, want %q", c.in, got, c.want)
		}
	}
}

func TestTopCollection(t *testing.T) {
	if got := topCollection("Our analytics > Finance > Reports", "Our analytics"); got != "Finance" {
		t.Errorf("topCollection = %q", got)
	}
	if got := topCollection("Our analytics", "Our analytics"); got != "Our analytics" {
		t.Errorf("topCollection of the root = %q", got)
	}
}

func TestUnusedItems(t *testing.T) {
	items := []content.Item{
		{Label: "D1", Kind: "dashboard"},
		{Label: "Q1", Kind: "question", Updated: "2026-01-01", LastRun: "2026-06-01"},
		{Label: "Q2", Kind: "question", Updated: "2025-01-01"},
		{Label: "Q3", Kind: "question", Updated: "2024-01-01", LastRun: "2024-02-01"},
		{Label: "Q4", Kind: "question", Dashboards: []string{"[D1] x"}},
		{Label: "Q5", Kind: "question", Alerts: 1},
	}
	var got []string
	for _, it := range unusedItems(items) {
		got = append(got, it.Label)
	}
	if strings.Join(got, ",") != "Q2,Q3,Q1" {
		t.Errorf("unused = %v, want never-run Q2 first, then Q3 and Q1 by last activity", got)
	}
}

func TestPartHolds(t *testing.T) {
	got := partHolds([]string{"Our analytics", "Our analytics > Finance"}, "Our analytics")
	if got != "Collections Our analytics; Finance" {
		t.Errorf("partHolds = %q", got)
	}
}

func TestSchemaHolds(t *testing.T) {
	got := schemaHolds([]string{"Shared Tables, Group 1", "Shared Tables, Group 2", "Shared Tables, Group 3", "A, Schema s", "B, Schema t"})
	if got != "Shared Tables groups 1 to 3; A, Schema s; B, Schema t" {
		t.Errorf("schemaHolds = %q", got)
	}
	if got := schemaHolds([]string{"Shared Tables, Group 4", "A, Schema s"}); got != "Shared Tables group 4; A, Schema s" {
		t.Errorf("schemaHolds = %q", got)
	}
}

func TestFileNumber(t *testing.T) {
	for in, want := range map[string]string{"02-questions-lossos-to-lutzky.md": "02", "": ""} {
		if got := fileNumber(in); got != want {
			t.Errorf("fileNumber(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestSchemaAndContentCommands(t *testing.T) {
	srv := fakemb.New(t)
	for _, c := range []struct {
		schema, content bool
		has, lacks      string
	}{
		{true, false, "01-schema-sample-database.md", "-questions-"},
		{false, true, "01-questions-finance.md", "-schema-"},
	} {
		files := exportCmd(t, srv, c.schema, c.content)
		var has, lacks bool
		for name := range files {
			has = has || strings.HasSuffix(name, c.has)
			lacks = lacks || strings.Contains(name, c.lacks)
		}
		if !has || lacks {
			t.Errorf("schema=%v content=%v: want a file ending %s and none with %s: %v", c.schema, c.content, c.has, c.lacks, keys(files))
		}
	}
}

func TestSchemaFilter(t *testing.T) {
	_, files := exportAll(t, "-schema", "PUB*")
	_, s := file(t, files, "-schema-sample-database.md")
	if strings.Contains(s, "Schema ANALYTICS") {
		t.Error("-schema PUB* still wrote the ANALYTICS schema")
	}
	if !strings.Contains(s, "Schema PUBLIC") {
		t.Error("-schema PUB* dropped the PUBLIC schema")
	}
}

func TestThousands(t *testing.T) {
	for in, want := range map[int]string{0: "0", 999: "999", 1000: "1,000", 1234567: "1,234,567"} {
		if got := thousands(in); got != want {
			t.Errorf("thousands(%d) = %q, want %q", in, got, want)
		}
	}
}

// The whole point of the tool: nothing private leaves, whatever ends up in the
// export. Every canary the fake planted must be absent from every file and
// every file name.
func TestNothingPrivateLeaves(t *testing.T) {
	srv, files := exportAll(t, "-no-descriptions")
	u, _ := url.Parse(srv.URL)
	forbidden := append([]string{u.Host, u.Hostname(), fakemb.Description, fakemb.TextCard}, fakemb.Canaries...)
	for name, body := range files {
		for _, c := range forbidden {
			if strings.Contains(body, c) || strings.Contains(name, c) {
				t.Errorf("%s contains %q", name, c)
			}
		}
	}
}

func TestOptInsStillProtectCanaries(t *testing.T) {
	_, files := exportAll(t, "-include-instance", "-row-counts")
	for name, body := range files {
		for _, c := range fakemb.Canaries {
			if strings.Contains(body, c) {
				t.Errorf("%s contains %q with every opt-in on", name, c)
			}
		}
	}
}

// Choosing databases for the schema export narrows the questions too.
func TestDatabaseChoiceNarrowsContent(t *testing.T) {
	_, files := exportAll(t)
	for name, body := range files {
		if strings.Contains(body, "Other database question") {
			t.Errorf("%s holds a question on a database that was not chosen", name)
		}
	}
}

func TestSafeName(t *testing.T) {
	cases := map[string]string{
		"Sales DB":       "Sales DB",
		`a/b\c:d*e?f"g`:  "a_b_c_d_e_f_g",
		"  trailing. ":   "trailing",
		"":               "_",
		"<CON>|pipe":     "_CON__pipe",
		"s_20200001prod": "s_20200001prod",
	}
	for in, want := range cases {
		if got := safeName(in); got != want {
			t.Errorf("safeName(%q) = %q, want %q", in, got, want)
		}
	}
}

func keys(m map[string]string) []string {
	var out []string
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func TestSafeNameWindowsAndLength(t *testing.T) {
	for in, want := range map[string]string{
		"CON":         "CON_",
		"nul":         "nul_",
		"Com1":        "Com1_",
		"LPT9.json":   "LPT9_.json",
		"CON .txt":    "CON _.txt",
		"COM0":        "COM0",
		"CONSOLE":     "CONSOLE",
		"Contracts":   "Contracts",
		"Orders":      "Orders",
		"(no schema)": "(no schema)",
	} {
		if got := safeName(in); got != want {
			t.Errorf("safeName(%q) = %q, want %q", in, got, want)
		}
	}

	long := strings.Repeat("é", 150) // 300 bytes
	got := safeName(long)
	if len(got) > maxName || !utf8.ValidString(got) {
		t.Errorf("safeName of a 300-byte name gave %d bytes, valid UTF-8 %v", len(got), utf8.ValidString(got))
	}
	// A device name at the cap: the underscore must not push it over, and a
	// second pass must change nothing.
	atCap := safeName("CON." + strings.Repeat("a", maxName-4))
	if len(atCap) > maxName || safeName(atCap) != atCap || !strings.HasPrefix(atCap, "CON_.") {
		t.Errorf("device name at the cap: %d bytes, stable %v, %q", len(atCap), safeName(atCap) == atCap, atCap[:8])
	}
	if got := safeName(strings.Repeat("a", maxName-1) + " ." + "b"); strings.HasSuffix(got, " ") || strings.HasSuffix(got, ".") {
		t.Errorf("a cut name ends in a space or dot: %q", got[len(got)-3:])
	}
}

func TestSchemaLabel(t *testing.T) {
	if schemaLabel("") != "(no schema)" || schemaLabel("PUBLIC") != "PUBLIC" {
		t.Errorf("schemaLabel: %q, %q", schemaLabel(""), schemaLabel("PUBLIC"))
	}
}
