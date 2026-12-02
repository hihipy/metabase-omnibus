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

	bd.writeWorthALook(&b)
	bd.writeItems(&b)
	return b.String()
}

// writeWorthALook lists what a person reviewing the instance would want to
// check: questions on an unexpected database, SQL repeated across questions,
// and anything that could not be exported.
func (bd *bundle) writeWorthALook(b *strings.Builder) {
	cross := findCrossDB(bd.items)
	if len(cross) == 0 && len(bd.folds) == 0 && len(bd.skipped) == 0 {
		return
	}
	b.WriteString("\n## Worth a Look\n")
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
			fmt.Fprintf(b, "\n### %s\n\n| ID | Name | Type | Database | On dashboards | SQL | Updated |%s\n| --- | --- | --- | --- | --- | --- | --- |%s\n", last, fileCol, fileSep)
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
		fmt.Fprintf(b, "| %s | %s | %s | %s | %s | %s | %s |", it.Label, cell(it.Name), cell(kind),
			cell(bd.dbNames[it.DatabaseID]), cell(strings.Join(it.Dashboards, "; ")), cell(sql), it.Updated)
		if !bd.single {
			fmt.Fprintf(b, " %s |", fileNumber(bd.itemOut[i]))
		}
		b.WriteString("\n")
	}
}

// writeFiles lists the export's files and what each holds.
func (bd *bundle) writeFiles(b *strings.Builder, self string) {
	b.WriteString("## Files\n\n")
	if bd.single {
		md := 0
		for _, f := range bd.files {
			if f.kind == "questions" || f.kind == "schema" {
				md += f.bytes()
			}
		}
		var parts []string
		if len(bd.items) > 0 {
			parts = append(parts, "every dashboard and question by collection")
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
			if f.kind != "questions" && f.kind != "schema" {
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
	"display", "sql", "same_sql_as", "updated", "on_dashboards", "file",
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
			row := []string{
				bd.dbNames[it.DatabaseID], db, it.Kind, strconv.Itoa(it.ID), it.Label, it.Name,
				strconv.Itoa(it.Collection.ID), it.Collection.Path, it.Display, it.SQL, same, it.Updated,
				strings.Join(it.Dashboards, "; "), bd.itemOut[i],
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
