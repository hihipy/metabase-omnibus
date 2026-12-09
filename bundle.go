package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"github.com/hihipy/metabase-omnibus/internal/content"
	"github.com/hihipy/metabase-omnibus/internal/schema"
)

// The export is a handful of files in one flat folder, numbered in the order
// to read them, each name saying what it holds:
//
//	00-START-HERE-guide.md          what each file holds, every item, and what is worth a look
//	01-questions-alpha-to-beta.md   every dashboard and question, by collection
//	03-schema-shared-to-beta.md     the shape of every schema, identical tables written once
//	05-catalog.csv                  every item as a spreadsheet row
//
// The folder's name carries the instance and the time, so the files need not.
// Questions and schema files split at a token budget, between collections and
// schemas where it can, so each part fits an assistant's reading capacity.

// bundle is everything one run exports, before it is written.
type bundle struct {
	host     string // set only with -include-instance
	dbs      []dbInfo
	failed   []failedDB
	schemas  []schemaDoc
	items    []content.Item
	skipped  []content.Skipped
	library  []content.LibItem
	coverage *content.Coverage
	trash    []content.Trashed
	root     string // the root collection's name

	schemaNames map[int][]string // database ID to its schema names, for folding SQL
	dbNames     map[int]string

	// Filled in as files are written.
	files   []outFile
	itemOut map[int]string // index in items to the file holding it
	libOut  map[int]string // index in library to the file holding it
	num     int            // the last file number handed out
	single  bool           // one Markdown file instead of parts
	folds   map[int]fold
}

type dbInfo struct {
	db      schema.Database
	schemas int
	tables  int
}

// failedDB is a database whose metadata could not be read at all.
type failedDB struct{ name, reason string }

type schemaDoc struct {
	db  schema.Database
	doc schema.Doc
}

type outFile struct {
	name  string
	holds string
	body  string
	kind  string // questions, definitions, schema, or catalog
}

func (f outFile) bytes() int { return len(f.body) }

// markdown reports whether the file is one of the Markdown parts, which the
// single layout joins behind the guide.
func (f outFile) markdown() bool {
	return f.kind == "questions" || f.kind == "definitions" || f.kind == "schema"
}

// ---------------------------------------------------------------- splitting

// block is one unit a part can hold: a question, a table, a section's intro.
// section names the heading it sits under, so a part that starts partway
// through a section repeats the heading.
type block struct {
	section string
	text    string
	notes   []string // schema blocks: the common column notes the table uses
}

type part struct {
	body     strings.Builder
	sections []string
}

// pack fills parts in order, starting a new part when the next block would
// take the current one past budget bytes. A block larger than the budget gets
// a part to itself. A budget of 0 or less puts everything in one part. owner
// gives the part each block landed in.
func pack(blocks []block, budget int) (parts []*part, owner []int) {
	var cur *part
	last := ""
	seen := map[string]bool{}
	for _, bl := range blocks {
		heading := ""
		if cur == nil || bl.section != last {
			heading = "## " + bl.section + "\n\n"
		}
		if cur == nil || (budget > 0 && cur.body.Len() > 0 && cur.body.Len()+len(heading)+len(bl.text) > budget) {
			cur = &part{}
			parts = append(parts, cur)
			last = ""
		}
		if bl.section != last {
			title := bl.section
			if seen[title] {
				title += " (continued)"
			}
			cur.body.WriteString("## " + title + "\n\n")
			cur.sections = append(cur.sections, bl.section)
			seen[bl.section] = true
			last = bl.section
		}
		cur.body.WriteString(bl.text)
		owner = append(owner, len(parts)-1)
	}
	return parts, owner
}

// guideName is the guide's file name, which sorts first. In the single
// layout the guide opens singleName instead, and the catalog is catalogName.
const (
	guideName   = "00-START-HERE-guide.md"
	singleName  = "everything.md"
	catalogName = "catalog.csv"
)

// partTitle titles a part, leaving out "Part 1 of 1" when there is one.
func partTitle(title string, i, n int) string {
	if n == 1 {
		return "# " + title + "\n\n"
	}
	return fmt.Sprintf("# %s, Part %d of %d\n\n", title, i+1, n)
}

// nextName numbers the next file in reading order and names what it holds:
// 02-questions-lossos-to-lutzky.md.
func (bd *bundle) nextName(kind, label, ext string) string {
	bd.num++
	if label != "" {
		label = "-" + label
	}
	return fmt.Sprintf("%02d-%s%s.%s", bd.num, kind, label, ext)
}

// rangeLabel names a part by the first and last thing it holds.
func rangeLabel(names []string) string {
	var slugs []string
	for _, n := range names {
		if s := slug(n); s != "" && (len(slugs) == 0 || slugs[len(slugs)-1] != s) {
			slugs = append(slugs, s)
		}
	}
	switch len(slugs) {
	case 0:
		return ""
	case 1:
		return slugs[0]
	}
	return slugs[0] + "-to-" + slugs[len(slugs)-1]
}

// maxSlug caps a slug, so a part's name stays readable.
const maxSlug = 24

// slug shortens a collection or database name for a file name: the part
// before any " - ", without anything in parentheses, lowercased, with runs of
// other characters as one hyphen, cut at a hyphen near maxSlug.
// "Lutzky-Quisinostat(PROD) - Standard Questions" gives "lutzky-quisinostat".
func slug(s string) string {
	s, _, _ = strings.Cut(s, " - ")
	var b strings.Builder
	depth, dash := 0, false
	for _, r := range strings.ToLower(s) {
		switch {
		case r == '(':
			depth++
		case r == ')':
			if depth > 0 {
				depth--
			}
		case depth > 0:
		case r >= 'a' && r <= 'z' || r >= '0' && r <= '9':
			if dash && b.Len() > 0 {
				b.WriteByte('-')
			}
			b.WriteRune(r)
			dash = false
		default:
			dash = true
		}
	}
	out := b.String()
	if len(out) > maxSlug {
		cutMidWord := out[maxSlug] != '-'
		out = out[:maxSlug]
		if i := strings.LastIndexByte(out, '-'); cutMidWord && i > maxSlug/2 {
			out = out[:i]
		}
	}
	return out
}

// topCollection is the collection directly under the root that a path sits
// in, or the root itself.
func topCollection(path, root string) string {
	rest := strings.TrimPrefix(path, root+" > ")
	if rest == path {
		return path
	}
	top, _, _ := strings.Cut(rest, " > ")
	return top
}

// ---------------------------------------------------------------- questions

// minFoldBytes keeps short SQL whole: pointing elsewhere saves little there.
const minFoldBytes = 200

// fold records that an item's SQL matches an earlier item's.
type fold struct {
	first      int      // index of the earlier item, which shows the SQL
	own, other []string // schema names each one reads, when they differ
}

// findFolds groups questions whose SQL is the same once the schema names of
// their databases are set aside, as when one template question is copied
// into a collection per study. The first in export order keeps its SQL; the
// rest point to it.
func findFolds(items []content.Item, schemaNames map[int][]string) map[int]fold {
	folds := map[int]fold{}
	first := map[string]int{}
	for i, it := range items {
		if it.SQLText == "" || it.SQLBlock == "" || len(it.SQLText) < minFoldBytes {
			continue
		}
		key := strings.Join(strings.Fields(maskSchemas(it.SQLText, schemaNames[it.DatabaseID])), " ")
		j, ok := first[key]
		if !ok {
			first[key] = i
			continue
		}
		f := fold{first: j}
		own := schemasIn(it.SQLText, schemaNames[it.DatabaseID])
		other := schemasIn(items[j].SQLText, schemaNames[items[j].DatabaseID])
		if strings.Join(own, ",") != strings.Join(other, ",") {
			f.own, f.other = own, other
		}
		folds[i] = f
	}
	return folds
}

// foldNote replaces an item's SQL with a pointer to the item that shows it.
func foldNote(f fold, items []content.Item) string {
	base := items[f.first]
	note := fmt.Sprintf("\nSQL: the same as [%s] %s, shown earlier", base.Label, base.Name)
	if len(f.own) > 0 || len(f.other) > 0 {
		note += fmt.Sprintf(", except that this one reads schema %s where that one reads %s",
			orNone(f.own), orNone(f.other))
	}
	return note + ".\n"
}

func orNone(names []string) string {
	if len(names) == 0 {
		return "(none)"
	}
	return strings.Join(names, ", ")
}

// maskSchemas replaces each whole-word schema name in sql with a marker.
func maskSchemas(sql string, names []string) string {
	for _, n := range names {
		sql = replaceWord(sql, n, "\x00")
	}
	return sql
}

// schemasIn lists the schema names that appear in sql as whole words.
func schemasIn(sql string, names []string) []string {
	var out []string
	for _, n := range names {
		if replaceWord(sql, n, "") != sql {
			out = append(out, n)
		}
	}
	sort.Strings(out)
	return out
}

// replaceWord replaces old wherever it is not part of a longer identifier.
func replaceWord(s, old, repl string) string {
	if old == "" {
		return s
	}
	var b strings.Builder
	for {
		i := strings.Index(s, old)
		if i < 0 {
			b.WriteString(s)
			return b.String()
		}
		end := i + len(old)
		if (i == 0 || !identChar(s[i-1])) && (end == len(s) || !identChar(s[end])) {
			b.WriteString(s[:i] + repl)
		} else {
			b.WriteString(s[:end])
		}
		s = s[end:]
	}
}

func identChar(c byte) bool {
	return c == '_' || c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= 0x80
}

func (bd *bundle) buildQuestions(budget int) {
	if len(bd.items) == 0 {
		return
	}
	bd.folds = findFolds(bd.items, bd.schemaNames)
	var blocks []block
	starts := make([]int, len(bd.items)) // block index of each item
	for i, it := range bd.items {
		text := it.Markdown
		if f, ok := bd.folds[i]; ok {
			text = it.Head + foldNote(f, bd.items) + it.Tail
		}
		starts[i] = len(blocks)
		blocks = append(blocks, block{section: it.Collection.Path, text: text})
	}

	parts, owner := pack(blocks, budget)
	bd.itemOut = map[int]string{}
	for i, p := range parts {
		var tops []string
		for _, sec := range p.sections {
			tops = append(tops, topCollection(sec, bd.root))
		}
		name := bd.nextName("questions", rangeLabel(tops), "md")
		var head strings.Builder
		fmt.Fprintf(&head, "%s%s\n\n", partTitle("Questions and Dashboards", i, len(parts)), content.FileNote)
		head.WriteString("Sections are collections. Each item is a ### heading followed by a list of labeled details " +
			"(Kind, Collection, Dates, Usage, Status, Built on, On dashboards, Used by...), then its SQL, then its result columns. " +
			"Each dashboard lists its cards in layout order. A question whose SQL repeats an earlier one points to it instead of repeating it. " +
			"Shared definitions (snippets, segments, actions...) are in their own file. The guide lists every item and the part that holds it.\n\n")
		bd.files = append(bd.files, outFile{name, partHolds(p.sections, bd.root), head.String() + p.body.String(), "questions"})
		for j := range bd.items {
			if owner[starts[j]] == i {
				bd.itemOut[j] = name
			}
		}
	}
}

// partHolds describes a questions part: its collections, with the root's
// name dropped from each path since every path shares it.
func partHolds(sections []string, root string) string {
	var cols []string
	for _, s := range sections {
		cols = append(cols, strings.TrimPrefix(s, root+" > "))
	}
	return "Collections " + strings.Join(cols, "; ")
}

// buildLibrary writes the shared definitions, one section per kind, split
// at the budget like the questions.
func (bd *bundle) buildLibrary(budget int) {
	if len(bd.library) == 0 {
		return
	}
	blocks := make([]block, len(bd.library))
	for i, l := range bd.library {
		blocks[i] = block{section: content.LibraryTitle(l.Kind), text: l.Markdown}
	}
	parts, owner := pack(blocks, budget)
	bd.libOut = map[int]string{}
	for i, p := range parts {
		name := bd.nextName("definitions", "", "md")
		var head strings.Builder
		fmt.Fprintf(&head, "%s%s\n\n", partTitle("Shared Definitions", i, len(parts)), content.FileNote)
		head.WriteString("What people defined once for questions and dashboards to reuse. Each one lists what in this export uses it; " +
			"\"nothing in this export\" means no exported question, dashboard, or document points at it, " +
			"though a question in a database or collection left out of the export still could.\n\n")
		bd.files = append(bd.files, outFile{name, strings.Join(p.sections, ", "), head.String() + p.body.String(), "definitions"})
		for j := range bd.library {
			if owner[j] == i {
				bd.libOut[j] = name
			}
		}
	}
}

// ---------------------------------------------------------------- schema

// sharedGroup is a set of tables that have the same shape in the same set of
// schemas, written once.
type sharedGroup struct {
	where  []string // "Database (schema)"
	tables []string // table texts
}

// maxListedShared is how many shared tables a schema names one by one before
// it gives a count instead.
const maxListedShared = 10

// minCommonNote is how many tables must carry the same column note before it
// is written once under Common Column Notes instead of in each table.
const minCommonNote = 3

const commonNotesSection = "Common Column Notes"

// commonNotesText writes the column notes that repeat across tables, once.
// heading is false when they open a file of their own, whose title names them.
func commonNotesText(notes []string, heading bool) string {
	var b strings.Builder
	if heading {
		b.WriteString("## " + commonNotesSection + "\n\n")
	}
	fmt.Fprintf(&b, "Column notes that appear on %d or more tables are written once here instead of in each table: %s. "+
		"A column with one of these names has this note unless its table gives another. "+
		"\"{table}\" and \"{schema}\" stand for the table and schema the column is in.\n\n",
		minCommonNote, plural(len(notes), "note"))
	for _, k := range notes {
		b.WriteString("- " + k + "\n")
	}
	return b.String() + "\n"
}

// schemaBlocks lays out every schema as text. A table with the same columns,
// types, and keys in two or more schemas goes in a Shared Tables group once,
// and each schema lists it by name.
func (bd *bundle) schemaBlocks() []block {
	// Column notes that repeat across many tables, such as "an identifier
	// for the related study" on every table with a study column, are
	// written once at the top instead of in every table.
	noteCount := map[string]int{}
	var noteOrder []string
	for _, sd := range bd.schemas {
		for _, t := range sd.doc.Tables {
			for _, c := range t.Columns {
				if k := schema.NoteKey(c, t.Name, sd.doc.Metadata.Schema); k != "" {
					if noteCount[k] == 0 {
						noteOrder = append(noteOrder, k)
					}
					noteCount[k]++
				}
			}
		}
	}
	common := map[string]bool{}
	for _, k := range noteOrder {
		if noteCount[k] >= minCommonNote {
			common[k] = true
		}
	}
	usesOf := map[string][]string{} // table text to the common notes it uses

	// A table's text, with its schema's quoted name masked so the same
	// table in two schemas compares equal even when its notes name the schema.
	tableText := func(t schema.Table, own string) string {
		return schema.MaskNames(schema.TableTextSkipping(t, own, common), "", own)
	}

	type loc struct{ db, schema string }
	byText := map[string][]loc{}
	var order []string
	for _, sd := range bd.schemas {
		for _, t := range sd.doc.Tables {
			text := tableText(t, sd.doc.Metadata.Schema)
			if _, ok := byText[text]; !ok {
				order = append(order, text)
				for _, c := range t.Columns {
					if k := schema.NoteKey(c, t.Name, sd.doc.Metadata.Schema); common[k] {
						usesOf[text] = append(usesOf[text], k)
					}
				}
			}
			byText[text] = append(byText[text], loc{sd.db.Name, schemaLabel(sd.doc.Metadata.Schema)})
		}
	}

	groups := map[string]*sharedGroup{}
	var groupOrder []string
	groupOf := map[string]string{} // table text to its group's key
	for _, text := range order {
		locs := byText[text]
		if len(locs) < 2 {
			continue
		}
		var where []string
		for _, l := range locs {
			where = append(where, l.db+" ("+l.schema+")")
		}
		key := strings.Join(where, "\x00")
		g, ok := groups[key]
		if !ok {
			g = &sharedGroup{where: where}
			groups[key] = g
			groupOrder = append(groupOrder, key)
		}
		g.tables = append(g.tables, text)
		groupOf[text] = key
	}
	groupNum := map[string]int{}
	var blocks []block
	for i, key := range groupOrder {
		g := groups[key]
		groupNum[key] = i + 1
		section := fmt.Sprintf("Shared Tables, Group %d", i+1)
		masked := ""
		for _, text := range g.tables {
			if strings.Contains(text, `"{schema}"`) {
				masked = ` "{schema}" stands for each one's schema.`
				break
			}
		}
		blocks = append(blocks, block{section: section, text: fmt.Sprintf("These %s are the same in each of: %s.%s\n\n",
			plural(len(g.tables), "table"), strings.Join(g.where, "; "), masked)})
		for _, text := range g.tables {
			blocks = append(blocks, block{section: section, text: "```text\n" + strings.TrimSuffix(text, "\n") + "\n```\n\n", notes: usesOf[text]})
		}
	}

	for _, sd := range bd.schemas {
		section := fmt.Sprintf("%s, Schema %s", sd.db.Name, schemaLabel(sd.doc.Metadata.Schema))
		var own []string
		var ownUses [][]string
		shared := map[string][]string{} // group key to the names of this schema's tables it holds
		for _, t := range sd.doc.Tables {
			text := tableText(t, sd.doc.Metadata.Schema)
			if key, ok := groupOf[text]; ok {
				shared[key] = append(shared[key], t.Name)
				continue
			}
			own = append(own, schema.TableTextSkipping(t, sd.doc.Metadata.Schema, common))
			ownUses = append(ownUses, usesOf[text])
		}
		intro := fmt.Sprintf("Database %s (%s). %s.", sd.db.Name, sd.doc.Metadata.Engine, plural(len(sd.doc.Tables), "table"))
		if len(shared) > 0 {
			var refs []string
			for _, key := range groupOrder {
				names := shared[key]
				switch {
				case len(names) == 0:
				case len(names) > maxListedShared:
					refs = append(refs, fmt.Sprintf("Group %d (%s)", groupNum[key], plural(len(names), "table")))
				default:
					refs = append(refs, fmt.Sprintf("Group %d (%s)", groupNum[key], strings.Join(names, ", ")))
				}
			}
			intro += fmt.Sprintf(" %s listed below; the rest are in Shared Tables %s.", plural(len(own), "table"), strings.Join(refs, ", "))
		}
		blocks = append(blocks, block{section: section, text: intro + "\n\n"})
		for i, text := range own {
			blocks = append(blocks, block{section: section, text: "```text\n" + strings.TrimSuffix(text, "\n") + "\n```\n\n", notes: ownUses[i]})
		}
	}
	return blocks
}

func (bd *bundle) buildSchemaText(budget int) {
	blocks := bd.schemaBlocks()
	if len(blocks) == 0 {
		return
	}
	parts, _ := pack(blocks, budget)

	// Column notes that repeat across tables. With one schema file they open
	// it; with several they get a file of their own that every part points
	// to, since repeating them in each part would add about half again to
	// the schema's size on a Metabase whose tables share generated notes.
	seen := map[string]bool{}
	var notes []string
	for _, bl := range blocks {
		for _, k := range bl.notes {
			if !seen[k] {
				seen[k] = true
				notes = append(notes, k)
			}
		}
	}
	sort.Strings(notes)
	head := func(i, n int) string {
		return fmt.Sprintf("%s%s %s\n\n%s\n\n", partTitle("Database Schema", i, n),
			schema.PrivacyNote, schema.Limitations, schema.TextFormatNote)
	}
	pointer := ""
	if len(notes) > 0 && len(parts) > 1 {
		name := bd.nextName("schema", "common-column-notes", "md")
		pointer = fmt.Sprintf("Column notes that repeat across tables are written once in `%s`, not in each table. Read it alongside this file.\n\n", name)
		bd.files = append(bd.files, outFile{name, commonNotesSection, "# Database Schema, " + commonNotesSection + "\n\n" +
			schema.PrivacyNote + "\n\n" + commonNotesText(notes, false), "schema"})
	}
	for i, p := range parts {
		name := bd.nextName("schema", rangeLabel(schemaOwners(p.sections)), "md")
		h, holds := head(i, len(parts))+pointer, p.sections
		if len(notes) > 0 && len(parts) == 1 {
			h += commonNotesText(notes, true)
			holds = append([]string{commonNotesSection}, holds...)
		}
		bd.files = append(bd.files, outFile{name, schemaHolds(holds), h + p.body.String(), "schema"})
	}
}

// schemaOwners names what each schema section belongs to: "shared" for a
// Shared Tables group, otherwise the database.
func schemaOwners(sections []string) []string {
	out := make([]string, len(sections))
	for i, s := range sections {
		if strings.HasPrefix(s, "Shared Tables") || s == commonNotesSection {
			out[i] = "shared"
			continue
		}
		db, _, _ := strings.Cut(s, ", Schema ")
		out[i] = db
	}
	return out
}

// schemaHolds describes a schema part, folding a run of shared-table groups
// into one range.
func schemaHolds(sections []string) string {
	const shared = "Shared Tables, Group "
	var out []string
	first, last := 0, 0
	flush := func() {
		switch {
		case first == 0:
		case first == last:
			out = append(out, fmt.Sprintf("Shared Tables group %d", first))
		default:
			out = append(out, fmt.Sprintf("Shared Tables groups %d to %d", first, last))
		}
		first = 0
	}
	for _, s := range sections {
		if n, err := strconv.Atoi(strings.TrimPrefix(s, shared)); err == nil && strings.HasPrefix(s, shared) {
			if first == 0 {
				first = n
			}
			last = n
			continue
		}
		flush()
		out = append(out, s)
	}
	flush()
	return strings.Join(out, "; ")
}

// writeSchemaJSON writes the schemas in sql-x-ray's JSON layout instead: a
// JSON array of documents, one per schema, a schema split into numbered
// documents when it alone passes the budget.
func (bd *bundle) buildSchemaJSON(budget int) error {
	var docs [][]byte
	var labels []string
	for _, sd := range bd.schemas {
		chunks := splitDoc(sd.doc, budget)
		for k, d := range chunks {
			if len(chunks) > 1 {
				d.Metadata.Part = fmt.Sprintf("%d of %d", k+1, len(chunks))
			}
			var b bytes.Buffer
			if err := schema.WriteDoc(&b, d); err != nil {
				return err
			}
			docs = append(docs, bytes.TrimRight(b.Bytes(), "\n"))
			labels = append(labels, fmt.Sprintf("%s, Schema %s", sd.db.Name, schemaLabel(sd.doc.Metadata.Schema)))
		}
	}
	if len(docs) == 0 {
		return nil
	}
	if bd.single {
		budget = 0
	}
	var groups [][]int
	size := 0
	for i, d := range docs {
		if len(groups) == 0 || (budget > 0 && size > 0 && size+len(d) > budget) {
			groups = append(groups, nil)
			size = 0
		}
		groups[len(groups)-1] = append(groups[len(groups)-1], i)
		size += len(d) + 2
	}
	for _, idx := range groups {
		var owners []string
		for _, i := range idx {
			db, _, _ := strings.Cut(labels[i], ", Schema ")
			owners = append(owners, db)
		}
		name := bd.nextName("schema", rangeLabel(owners), "json")
		if bd.single {
			name = "schema.json"
		}
		var holds []string
		var b bytes.Buffer
		b.WriteString("[\n")
		for k, i := range idx {
			if k > 0 {
				b.WriteString(",\n")
			}
			b.Write(docs[i])
			if len(holds) == 0 || holds[len(holds)-1] != labels[i] {
				holds = append(holds, labels[i])
			}
		}
		b.WriteString("\n]\n")
		bd.files = append(bd.files, outFile{name, strings.Join(holds, "; "), b.String(), "json"})
	}
	return nil
}

// splitDoc cuts a schema's document into pieces of about budget bytes each,
// between tables.
func splitDoc(d schema.Doc, budget int) []schema.Doc {
	if budget <= 0 {
		return []schema.Doc{d}
	}
	var out []schema.Doc
	cur := d
	cur.Tables = nil
	size := 0
	for _, t := range d.Tables {
		line, _ := json.Marshal(t)
		if len(cur.Tables) > 0 && size+len(line) > budget {
			out = append(out, cur)
			cur = d
			cur.Tables = nil
			size = 0
		}
		cur.Tables = append(cur.Tables, t)
		size += len(line)
	}
	return append(out, cur)
}

// ---------------------------------------------------------------- flags

// crossDB is a question that queries a different database from most of the
// questions in its collection, which usually means it was filed or pointed
// at the wrong place.
type crossDB struct {
	item   int
	usual  int
	others int // questions in the collection on the usual database
}

func findCrossDB(items []content.Item) []crossDB {
	byCol := map[int]map[int]int{}
	for _, it := range items {
		if it.DatabaseID == 0 {
			continue
		}
		if byCol[it.Collection.ID] == nil {
			byCol[it.Collection.ID] = map[int]int{}
		}
		byCol[it.Collection.ID][it.DatabaseID]++
	}
	usual := map[int]int{}
	for col, counts := range byCol {
		best, bestN, total := 0, 0, 0
		for db, n := range counts {
			total += n
			if n > bestN || n == bestN && db < best {
				best, bestN = db, n
			}
		}
		if len(counts) > 1 && bestN*2 > total {
			usual[col] = best
		}
	}
	var out []crossDB
	for i, it := range items {
		u, ok := usual[it.Collection.ID]
		if ok && it.DatabaseID != 0 && it.DatabaseID != u {
			out = append(out, crossDB{i, u, byCol[it.Collection.ID][u]})
		}
	}
	return out
}

// ---------------------------------------------------------------- shared helpers

// noSchema names the tables Metabase reports without a schema, as it does for
// its own Sample Database.
const noSchema = "(no schema)"

// schemaLabel is how a schema is named in headings.
func schemaLabel(name string) string {
	if name == "" {
		return noSchema
	}
	return name
}

func (bd *bundle) counts() (questions, dashboards int) {
	for _, it := range bd.items {
		if it.Kind == "dashboard" {
			dashboards++
		} else {
			questions++
		}
	}
	return
}

func (bd *bundle) dbCounts(id int) (questions int) {
	for _, it := range bd.items {
		if it.DatabaseID == id {
			questions++
		}
	}
	return
}

// ---------------------------------------------------------------- writing

// build lays out every file in memory: the questions and schema parts, then
// the catalog. In the single layout nothing is split, and the questions and
// schema are later joined behind the guide in one file.
func (bd *bundle) build(budget int, schemaJSON bool) error {
	if bd.single {
		budget = 0
	}
	bd.buildQuestions(budget)
	bd.buildLibrary(budget)
	if schemaJSON {
		if err := bd.buildSchemaJSON(budget); err != nil {
			return err
		}
	} else {
		bd.buildSchemaText(budget)
	}
	if bd.single {
		for i := range bd.itemOut {
			bd.itemOut[i] = singleName
		}
		for i := range bd.libOut {
			bd.libOut[i] = singleName
		}
	}
	bd.buildCatalog()
	return nil
}

// write puts every file in dir, the guide last, so a folder without one is
// from a run that did not finish. In the single layout the guide opens the
// one Markdown file, followed by the questions and the schema.
func (bd *bundle) write(dir string) error {
	if !bd.single {
		for _, f := range bd.files {
			if err := writeText(filepath.Join(dir, f.name), f.body); err != nil {
				return err
			}
		}
		return writeText(filepath.Join(dir, guideName), bd.guide(guideName))
	}
	var md strings.Builder
	var rest []outFile
	for _, f := range bd.files {
		if f.markdown() {
			md.WriteString("\n" + f.body)
			continue
		}
		rest = append(rest, f)
	}
	for _, f := range rest {
		if err := writeText(filepath.Join(dir, f.name), f.body); err != nil {
			return err
		}
	}
	return writeText(filepath.Join(dir, singleName), bd.guide(singleName)+md.String())
}

// totalTokens estimates every file the export writes, the guide included.
func (bd *bundle) totalTokens() int {
	n := tokens(len(bd.guide(guideName)))
	for _, f := range bd.files {
		n += tokens(f.bytes())
	}
	return n
}

// fileCount is how many files the export writes.
func (bd *bundle) fileCount() int {
	if !bd.single {
		return len(bd.files) + 1
	}
	n := 1
	for _, f := range bd.files {
		if !f.markdown() {
			n++
		}
	}
	return n
}
