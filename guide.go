package main

import (
	"encoding/csv"
	"fmt"
	"io"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/hihipy/metabase-omnibus/internal/content"
)

// The guide is the file to give an assistant first: what every other file
// holds, every question and dashboard with the part that holds it, and the
// things worth a look. It is written last, so an export without one did not
// finish.

func (bd *bundle) guide(self string) string {
	var b strings.Builder
	b.WriteString("# Metabase Export Guide\n\n")
	if bd.host != "" {
		fmt.Fprintf(&b, "Source: %s\n\n", bd.host)
	}
	fmt.Fprintf(&b, "Generated %s by metabase-omnibus. %s\n\n", time.Now().UTC().Format("2006-01-02 15:04 UTC"), content.FileNote)

	bd.writeFiles(&b, self)

	b.WriteString("\n## Databases\n\n| Database | Engine | Schemas | Tables | Questions |\n| --- | --- | ---: | ---: | ---: |\n")
	for _, d := range bd.dbs {
		fmt.Fprintf(&b, "| %s | %s | %d | %d | %d |\n", cell(d.db.Name), cell(d.db.Engine), d.schemas, d.tables, bd.dbCounts(d.db.ID))
	}
	if len(bd.failed) > 0 {
		fmt.Fprintf(&b, "\n%s could not be read, even after retries, and are not in this export:\n\n| Database | Why |\n| --- | --- |\n",
			plural(len(bd.failed), "database"))
		for _, fd := range bd.failed {
			fmt.Fprintf(&b, "| %s | %s |\n", cell(fd.name), cell(fd.reason))
		}
	}

	bd.writeSummary(&b)
	bd.writeWorthALook(&b)
	bd.writeItems(&b)
	bd.writeLibrary(&b)
	bd.writeCoverage(&b)
	return b.String()
}

// writeSummary counts what the export holds, so a reader knows its size
// before opening anything.
func (bd *bundle) writeSummary(b *strings.Builder) {
	if len(bd.items)+len(bd.library)+len(bd.trash) == 0 {
		return
	}
	kinds := map[string]int{}
	var order []string
	for _, it := range bd.items {
		if kinds[it.Kind] == 0 {
			order = append(order, it.Kind)
		}
		kinds[it.Kind]++
	}
	for _, l := range bd.library {
		if kinds[l.Kind] == 0 {
			order = append(order, l.Kind)
		}
		kinds[l.Kind]++
	}
	b.WriteString("\n## Summary\n\n| What | Count |\n| --- | ---: |\n")
	for _, k := range order {
		fmt.Fprintf(b, "| %s | %d |\n", k, kinds[k])
	}
	if len(bd.trash) > 0 {
		fmt.Fprintf(b, "| in the trash | %d |\n", len(bd.trash))
	}
}

// writeWorthALook lists what a person reviewing the instance would want to
// check: questions on an unexpected database, SQL repeated across questions,
// and anything that could not be exported.
func (bd *bundle) writeWorthALook(b *strings.Builder) {
	cross := findCrossDB(bd.items)
	unused := unusedItems(bd.items)
	var unusedLib []content.LibItem
	for _, l := range bd.library {
		if !l.InUse() {
			unusedLib = append(unusedLib, l)
		}
	}
	if len(cross)+len(bd.folds)+len(bd.skipped)+len(unused)+len(unusedLib)+len(bd.trash) == 0 {
		return
	}
	b.WriteString("\n## Worth a Look\n")
	if len(unused) > 0 {
		fmt.Fprintf(b, "\n### Questions Nothing Uses\n\n"+
			"%s: not on any dashboard, not built on by another question, not linked from a click or link card, "+
			"not the source of a filter's values, not embedded in a document, and with no alert. "+
			"Someone may still open them directly, so check before deleting. Never-run ones come first, then the longest idle.\n\n"+
			"| ID | Name | Collection | Created | Updated | Last run |\n| --- | --- | --- | --- | --- | --- |\n", plural(len(unused), "question"))
		for _, it := range unused {
			last := it.LastRun
			if last == "" {
				last = "never"
			}
			fmt.Fprintf(b, "| %s | %s | %s | %s | %s | %s |\n", it.Label, cell(it.Name), cell(collectionLabel(it.Collection)),
				it.Created, it.Updated, last)
		}
	}
	if len(unusedLib) > 0 {
		fmt.Fprintf(b, "\n### Shared Definitions Nothing Uses\n\n%s that no exported question, dashboard, or document points at.\n\n"+
			"| ID | Name | Kind |\n| --- | --- | --- |\n", plural(len(unusedLib), "definition"))
		for _, l := range unusedLib {
			fmt.Fprintf(b, "| %s | %s | %s |\n", l.Label, cell(l.Name), l.Kind)
		}
	}
	if len(bd.trash) > 0 {
		fmt.Fprintf(b, "\n### In the Trash\n\n%s archived in Metabase. They are not exported; Metabase keeps them until someone deletes or restores them.\n\n"+
			"| ID | Name | Kind | Collection |\n| --- | --- | --- | --- |\n", plural(len(bd.trash), "item"))
		for _, t := range bd.trash {
			fmt.Fprintf(b, "| %s | %s | %s | %s |\n", t.Label, cell(t.Name), t.Kind, cell(t.Collection))
		}
	}
	if len(cross) > 0 {
		b.WriteString("\n### Questions on a Different Database From Their Collection\n\n" +
			"Each of these queries a different database from most questions in its collection. It may be filed in the wrong collection or pointed at the wrong database.\n\n" +
			"| ID | Name | Collection | Its database | Most of the collection |\n| --- | --- | --- | --- | --- |\n")
		for _, c := range cross {
			it := bd.items[c.item]
			fmt.Fprintf(b, "| %s | %s | %s | %s | %s (%d) |\n", it.Label, cell(it.Name), cell(collectionLabel(it.Collection)),
				cell(bd.dbNames[it.DatabaseID]), cell(bd.dbNames[c.usual]), c.others)
		}
	}
	if len(bd.folds) > 0 {
		groups := map[int][]int{}
		var firsts []int
		for i := range bd.items {
			if f, ok := bd.folds[i]; ok {
				if groups[f.first] == nil {
					firsts = append(firsts, f.first)
				}
				groups[f.first] = append(groups[f.first], i)
			}
		}
		sort.Ints(firsts)
		fmt.Fprintf(b, "\n### Questions Sharing SQL\n\n"+
			"%s show the same SQL as an earlier question, apart from schema names, so the questions files show it once. "+
			"Copies like these are often one template used per study or team; check them together when changing one.\n\n"+
			"| Shown in | Same SQL |\n| --- | --- |\n", plural(len(bd.folds), "question"))
		for _, f := range firsts {
			var same []string
			for _, i := range groups[f] {
				same = append(same, bd.items[i].Label)
			}
			fmt.Fprintf(b, "| %s %s | %s |\n", bd.items[f].Label, cell(bd.items[f].Name), strings.Join(same, ", "))
		}
	}
	if len(bd.skipped) > 0 {
		fmt.Fprintf(b, "\n### Not Exported\n\n%s could not be fetched, even after retries. Everything else was exported.\n\n"+
			"| ID | Name | Collection | Why |\n| --- | --- | --- | --- |\n", plural(len(bd.skipped), "item"))
		for _, sk := range bd.skipped {
			fmt.Fprintf(b, "| %s | %s | %s | %s |\n", cell(sk.Label), cell(sk.Name), cell(sk.Collection), cell(sk.Reason))
		}
	}
}

// writeItems lists every question and dashboard, one table per collection.
func (bd *bundle) writeItems(b *strings.Builder) {
	if len(bd.items) == 0 {
		return
	}
	q, d := bd.counts()
	fmt.Fprintf(b, "\n## Every Question and Dashboard\n\n%s and %s, by collection. ", plural(q, "question"), plural(d, "dashboard"))
	if !bd.single {
		b.WriteString("File is the number of the questions file that holds each one. ")
	}
	b.WriteString("The same list is in the catalog spreadsheet, for Excel or a script.\n")
	fileCol, fileSep := " File |", " ---: |"
	if bd.single {
		fileCol, fileSep = "", ""
	}
	last := ""
	for i, it := range bd.items {
		if it.Collection.Path != last {
			last = it.Collection.Path
			fmt.Fprintf(b, "\n### %s\n\n| ID | Name | Type | Database | On dashboards | Used by | SQL | Updated | Last run |%s\n| --- | --- | --- | --- | --- | ---: | --- | --- | --- |%s\n", last, fileCol, fileSep)
		}
		kind := it.Kind
		if it.Display != "" {
			kind += ", " + it.Display
		}
		if it.Kind == "dashboard" {
			kind += ", " + plural(it.Cards, "card")
		}
		sql := it.SQL
		if f, ok := bd.folds[i]; ok {
			sql += ", same as " + bd.items[f.first].Label
		}
		dashes := make([]string, len(it.Dashboards))
		for j, d := range it.Dashboards {
			dashes[j], _, _ = strings.Cut(d, "]")
			dashes[j] = strings.TrimPrefix(dashes[j], "[")
		}
		fmt.Fprintf(b, "| %s | %s | %s | %s | %s | %d | %s | %s | %s |", it.Label, cell(it.Name), cell(kind),
			cell(bd.dbNames[it.DatabaseID]), cell(strings.Join(dashes, ", ")), len(it.UsedBy)+it.Alerts, cell(sql), it.Updated, it.LastRun)
		if !bd.single {
			fmt.Fprintf(b, " %s |", fileNumber(bd.itemOut[i]))
		}
		b.WriteString("\n")
	}
}

// unusedItems lists questions, models, and metrics nothing in the export
// points at: never-run ones first, then the longest idle.
func unusedItems(items []content.Item) []content.Item {
	var out []content.Item
	for _, it := range items {
		if it.Kind != "dashboard" && !it.InUse() {
			out = append(out, it)
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		a, b := out[i].LastActive(), out[j].LastActive()
		if (out[i].LastRun == "") != (out[j].LastRun == "") {
			return out[i].LastRun == ""
		}
		return a < b
	})
	return out
}

// writeLibrary lists every shared definition and the file that holds it.
func (bd *bundle) writeLibrary(b *strings.Builder) {
	if len(bd.library) == 0 {
		return
	}
	fmt.Fprintf(b, "\n## Every Shared Definition\n\n%s: snippets, segments, actions, and the like. "+
		"Used by counts what in this export points at each one; a dash means this tool cannot tell.\n\n", plural(len(bd.library), "definition"))
	fileCol, fileSep := " File |", " ---: |"
	if bd.single {
		fileCol, fileSep = "", ""
	}
	fmt.Fprintf(b, "| ID | Name | Kind | Used by |%s\n| --- | --- | --- | ---: |%s\n", fileCol, fileSep)
	for i, l := range bd.library {
		used := "-"
		if l.Tracked {
			used = strconv.Itoa(len(l.UsedBy))
		}
		fmt.Fprintf(b, "| %s | %s | %s | %s |", l.Label, cell(l.Name), l.Kind, used)
		if !bd.single {
			fmt.Fprintf(b, " %s |", fileNumber(bd.libOut[i]))
		}
		b.WriteString("\n")
	}
}

// writeCoverage says what the export asked Metabase for, what came back, and
// any field Metabase sent that this tool does not know, so a gap is visible
// instead of silent.
func (bd *bundle) writeCoverage(b *strings.Builder) {
	if bd.coverage == nil {
		return
	}
	b.WriteString("\n## What This Export Could and Could Not See\n\n" +
		"Every list Metabase was asked for, and what came back. \"Not in this Metabase version\" is normal: " +
		"each version has some of these and not others.\n\n| Asked for | What | Result |\n| --- | --- | --- |\n")
	for _, e := range bd.coverage.Endpoints() {
		fmt.Fprintf(b, "| `%s` | %s | %s |\n", e.Path, cell(e.What), cell(e.Result))
	}
	if u := bd.coverage.Unknown(); len(u) > 0 {
		b.WriteString("\n### Fields This Tool Does Not Know\n\n" +
			"Metabase sent these fields, and this tool neither reads them nor leaves them out on purpose, so they are not in the export. " +
			"A Metabase upgrade usually adds them. Only the names are written, never the values. If one matters, report it to the tool's maintainer.\n\n" +
			"| On | Field | Seen on |\n| --- | --- | --- |\n")
		for _, f := range u {
			fmt.Fprintf(b, "| %s | `%s` | %d of %d |\n", f.Kind, cell(f.Field), f.Count, f.Of)
		}
	}
	if notes := bd.coverage.Notes(); len(notes) > 0 {
		b.WriteString("\n### Details That Could Not Be Read\n\n")
		for _, n := range notes {
			fmt.Fprintf(b, "- %s\n", n)
		}
	}
}

// writeFiles lists the export's files and what each holds.
func (bd *bundle) writeFiles(b *strings.Builder, self string) {
	b.WriteString("## Files\n\n")
	if bd.single {
		md := 0
		for _, f := range bd.files {
			if f.markdown() {
				md += f.bytes()
			}
		}
		var parts []string
		if len(bd.items) > 0 {
			parts = append(parts, "every dashboard and question by collection")
		}
		if len(bd.library) > 0 {
			parts = append(parts, "the shared definitions")
		}
		for _, f := range bd.files {
			if f.kind == "schema" {
				parts = append(parts, "the database schema")
				break
			}
		}
		fmt.Fprintf(b, "This file holds this guide, then %s. It comes to about %s tokens beyond this guide.\n\n",
			strings.Join(parts, ", then "), thousands(tokens(md)))
		var rest []outFile
		for _, f := range bd.files {
			if !f.markdown() {
				rest = append(rest, f)
			}
		}
		if len(rest) > 0 {
			b.WriteString("| Beside it | Holds | Tokens |\n| --- | --- | ---: |\n")
			for _, f := range rest {
				fmt.Fprintf(b, "| `%s` | %s | %s |\n", f.name, cell(f.holds), thousands(tokens(f.bytes())))
			}
		}
		return
	}
	total := 0
	for _, f := range bd.files {
		total += tokens(f.bytes())
	}
	fmt.Fprintf(b, "Read this guide first. The files are numbered in reading order, and each name says what it holds. "+
		"The others come to about %s tokens; to save room, give an assistant only the files a question needs.\n\n", thousands(total))
	b.WriteString("| File | Holds | Tokens |\n| --- | --- | ---: |\n")
	fmt.Fprintf(b, "| `%s` | This guide | |\n", self)
	for _, f := range bd.files {
		fmt.Fprintf(b, "| `%s` | %s | %s |\n", f.name, cell(f.holds), thousands(tokens(f.bytes())))
	}
}

// fileNumber turns 02-questions-lossos-to-lutzky.md into 02.
func fileNumber(name string) string {
	n, _, _ := strings.Cut(name, "-")
	return n
}

// collectionLabel is a collection's path without the root, which every path shares.
func collectionLabel(c content.Collection) string {
	if len(c.Parts) <= 1 {
		return c.Path
	}
	return strings.Join(c.Parts[1:], " > ")
}

// ---------------------------------------------------------------- catalog

// catalogHeader names the catalog's columns. collection_id and id are what a
// script needs to act on a row; the rest is for people reading it.
var catalogHeader = []string{
	"database", "database_id", "kind", "id", "label", "name", "collection_id", "collection_path",
	"display", "sql", "same_sql_as", "created", "updated", "last_run", "last_used", "views", "avg_query_time",
	"status", "on_dashboards", "used_by", "alerts_or_subscriptions", "in_use", "description", "file",
}

// writeCatalog writes every question and dashboard as one CSV row. It starts
// with a UTF-8 byte-order mark so Excel reads accented names correctly.
func (bd *bundle) buildCatalog() {
	if len(bd.items) == 0 {
		return
	}
	name := catalogName
	if !bd.single {
		name = bd.nextName("catalog", "", "csv")
	}
	var buf strings.Builder
	err := func(w io.Writer) error {
		if _, err := io.WriteString(w, "\ufeff"); err != nil {
			return err
		}
		cw := csv.NewWriter(w)
		if err := cw.Write(catalogHeader); err != nil {
			return err
		}
		for i, it := range bd.items {
			db := ""
			if it.DatabaseID != 0 {
				db = strconv.Itoa(it.DatabaseID)
			}
			same := ""
			if f, ok := bd.folds[i]; ok {
				same = bd.items[f.first].Label
			}
			views := ""
			if it.Views != nil {
				views = strconv.Itoa(*it.Views)
			}
			row := []string{
				bd.dbNames[it.DatabaseID], db, it.Kind, strconv.Itoa(it.ID), it.Label, it.Name,
				strconv.Itoa(it.Collection.ID), it.Collection.Path, it.Display, it.SQL, same,
				it.Created, it.Updated, it.LastRun, it.LastUsed, views, it.AvgQuery, strings.Join(it.Status, "; "),
				strings.Join(it.Dashboards, "; "), strings.Join(it.UsedBy, "; "), strconv.Itoa(it.Alerts),
				strconv.FormatBool(it.InUse()), it.Description, bd.itemOut[i],
			}
			for i := range row {
				row[i] = csvSafe(row[i])
			}
			if err := cw.Write(row); err != nil {
				return err
			}
		}
		cw.Flush()
		return cw.Error()
	}(&buf)
	if err != nil {
		panic(err) // a strings.Builder does not fail
	}
	bd.files = append(bd.files, outFile{name, "Every question and dashboard as a spreadsheet row, for Excel or a script", buf.String(), "catalog"})
}

// csvSafe stops a spreadsheet from running a cell as a formula. Names come
// from whoever wrote them in Metabase, and Excel treats a cell starting with
// = + - @ (or a tab or carriage return) as a formula, which is a known way to
// attack whoever opens the file. A leading apostrophe makes Excel show the
// text as written; a script reading the file back strips it.
func csvSafe(s string) string {
	if s != "" && strings.ContainsRune("=+-@\t\r", rune(s[0])) {
		return "'" + s
	}
	return s
}

// tokens estimates how much of an AI assistant's reading capacity a file
// uses: about one token per four characters of English or code.
func tokens(bytes int) int { return (bytes + 3) / 4 }
