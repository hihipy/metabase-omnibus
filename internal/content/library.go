package content

// The library is everything people define once and reuse: SQL snippets,
// segments, legacy metrics, measures, model actions, timelines, documents,
// transforms, and glossary terms. Each kind comes from its own endpoint, and
// each endpoint exists only in some Metabase versions, so a missing or
// forbidden one is recorded in the coverage and skipped.

import (
	"encoding/json"
	"fmt"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// LibItem is one shared definition.
type LibItem struct {
	Kind     string // a key of LibKinds
	Label    string // SN4, SG2, LM1, ME3, A7, TL2, DOC5, TR9, GL3
	ID       int
	Name     string
	Updated  string   // YYYY-MM-DD, when Metabase sends it
	UsedBy   []string // what points at it
	Tracked  bool     // whether this tool can tell when it is used
	Markdown string
}

// InUse reports whether anything in the export points at the definition.
func (l LibItem) InUse() bool { return !l.Tracked || len(l.UsedBy) > 0 }

// LibKinds orders the library's sections and names each one.
var LibKinds = []struct{ Kind, Title string }{
	{"snippet", "SQL Snippets"},
	{"segment", "Segments"},
	{"legacy metric", "Legacy Metrics"},
	{"measure", "Measures"},
	{"action", "Model Actions"},
	{"transform", "Transforms"},
	{"timeline", "Timelines"},
	{"document", "Documents"},
	{"glossary", "Glossary"},
}

var libPrefix = map[string]string{
	"snippet": "SN", "segment": "SG", "legacy metric": "LM", "measure": "ME", "action": "A",
	"transform": "TR", "timeline": "TL", "document": "DOC", "glossary": "GL",
}

type library struct {
	items        []LibItem
	modelActions map[int][]string // model ID to its actions
	persisted    map[int]string   // card ID to a status line
	indexed      map[int]string
	cardDefs     map[int][]string // card ID to the segments, metrics, and measures it uses
}

// MBQL 5 puts an options object between the clause name and the ID.
var defRefRe = map[string]*regexp.Regexp{
	"segment":       regexp.MustCompile(`\["segment",\s*(?:\{[^{}]*\},\s*)?(\d+)`),
	"legacy metric": regexp.MustCompile(`\["metric",\s*(?:\{[^{}]*\},\s*)?(\d+)`),
	"measure":       regexp.MustCompile(`\["measure",\s*(?:\{[^{}]*\},\s*)?(\d+)`),
}

// library reads every kind of shared definition, then records which cards
// use each one.
func (x *exporter) library(cards []card) library {
	lib := library{modelActions: map[int][]string{}, persisted: map[int]string{}, indexed: map[int]string{},
		cardDefs: map[int][]string{}}

	// Which cards refer to a segment, metric, or measure by ID.
	defUse := map[string]map[int][]string{}
	for kind, re := range defRefRe {
		defUse[kind] = map[int][]string{}
		for _, cd := range cards {
			self := fmt.Sprintf("[%s] %s", label(cd.kind, cd.ID), cd.Name)
			for _, m := range re.FindAllStringSubmatch(string(cd.DatasetQuery), -1) {
				id, _ := strconv.Atoi(m[1])
				defUse[kind][id] = appendUnique(defUse[kind][id], self)
			}
		}
	}

	x.snippetItems(&lib)
	for _, src := range []struct{ kind, path, what string }{
		{"segment", "/api/segment", "segments"},
		{"legacy metric", "/api/legacy-metric", "legacy metrics"},
		{"measure", "/api/measure", "measures"},
	} {
		x.definitionItems(&lib, src.kind, src.path, src.what, defUse[src.kind])
	}
	x.actionItems(&lib)
	x.transformItems(&lib)
	x.timelineItems(&lib)
	x.documentItems(&lib)
	x.glossaryItems(&lib)
	x.persistedModels(&lib)
	x.modelIndexes(&lib, cards)

	// The other direction: each card lists the definitions it uses.
	for _, l := range lib.items {
		if _, ok := defRefRe[l.Kind]; !ok {
			continue
		}
		for _, cd := range cards {
			self := fmt.Sprintf("[%s] %s", label(cd.kind, cd.ID), cd.Name)
			if contains(l.UsedBy, self) {
				lib.cardDefs[cd.ID] = append(lib.cardDefs[cd.ID], fmt.Sprintf("[%s] %s", l.Label, l.Name))
			}
		}
	}

	order := map[string]int{}
	for i, k := range LibKinds {
		order[k.Kind] = i
	}
	sort.SliceStable(lib.items, func(i, j int) bool {
		a, b := lib.items[i], lib.items[j]
		if a.Kind != b.Kind {
			return order[a.Kind] < order[b.Kind]
		}
		return strings.ToLower(a.Name) < strings.ToLower(b.Name)
	})
	return lib
}

func (x *exporter) add(lib *library, it LibItem, det *details, body string) {
	it.Label = libPrefix[it.Kind] + strconv.Itoa(it.ID)
	if it.Tracked {
		if len(it.UsedBy) == 0 {
			det.add("Used by", "nothing in this export")
		} else {
			det.list("Used by", it.UsedBy)
		}
	}
	it.Markdown = fmt.Sprintf("### [%s] %s\n\n%s%s\n", it.Label, it.Name, det.String(), body)
	lib.items = append(lib.items, it)
}

// ---------------------------------------------------------------- kinds

func (x *exporter) snippetItems(lib *library) {
	els, _ := x.list("/api/native-query-snippet", "SQL snippets", "snippet", nil)
	for _, el := range els {
		var s apiSnippet
		if json.Unmarshal(el, &s) != nil || s.Archived {
			continue
		}
		var det details
		det.add("Kind", "SQL snippet, used in SQL as {{snippet: "+s.Name+"}}")
		det.add("Description", x.text(strOr(s.Description)))
		x.add(lib, LibItem{Kind: "snippet", ID: s.ID, Name: s.Name, Tracked: true, UsedBy: x.snipUse[s.Name]},
			&det, fmt.Sprintf("\n```sql\n%s\n```\n", strings.Trim(s.Content, "\n ")))
	}
}

// definitionItems reads segments, legacy metrics, or measures. On Metabase
// versions before legacy metrics moved, /api/metric lists them; on later
// versions /api/metric lists metric cards, which the export already has.
func (x *exporter) definitionItems(lib *library, kind, path, what string, use map[int][]string) {
	els, ok := x.list(path, what, "", nil)
	if !ok && kind == "legacy metric" {
		els, _ = x.list("/api/metric", what+" (older name)", "", nil)
	}
	for _, el := range els {
		var d apiDefinition
		if json.Unmarshal(el, &d) != nil || d.Archived || len(d.DatasetQuery) > 0 || len(d.Definition) == 0 {
			continue
		}
		if _, ok := x.opt.TableNames[intOr(d.TableID)]; !ok && x.opt.Databases != nil && d.TableID != nil {
			continue // on a table in a database not being exported
		}
		x.cov.observe(strings.TrimPrefix(kind, "legacy "), el)
		var det details
		k := kind
		if t, ok := x.opt.TableNames[intOr(d.TableID)]; ok {
			k += " on table " + t
		} else if d.TableID != nil {
			k += fmt.Sprintf(" on table #%d", *d.TableID)
		}
		det.add("Kind", k)
		det.add("Dates", dates("created", day(d.CreatedAt), "updated", day(d.UpdatedAt)))
		det.add("Description", x.text(strOr(d.Description)))
		det.add("Metabase's summary", oneLine(strOr(d.DefinitionDescription)))
		det.add("How it is calculated", x.text(strOr(d.HowCalculated)))
		det.add("Caveats", x.text(strOr(d.Caveats)))
		det.add("Points of interest", x.text(strOr(d.PointsOfInterest)))
		body := fmt.Sprintf("\nDefinition, with field IDs named where the schema export knows them:\n\n```json\n%s\n```\n",
			nameFields(compactJSON(d.Definition), x.opt.FieldNames))
		x.add(lib, LibItem{Kind: kind, ID: d.ID, Name: d.Name, Updated: day(d.UpdatedAt), Tracked: true, UsedBy: use[d.ID]},
			&det, body)
	}
}

func (x *exporter) actionItems(lib *library) {
	els, _ := x.list("/api/action", "model actions", "action", nil)
	for _, el := range els {
		var a apiAction
		if json.Unmarshal(el, &a) != nil || a.Archived || !x.wantDB(a.DatabaseID) {
			continue
		}
		var det details
		kind := a.Type + " action"
		if a.Kind != "" {
			kind += " (" + a.Kind + ")"
		}
		if a.ModelID != nil {
			kind += " on " + x.cat.cardRef(*a.ModelID)
			lib.modelActions[*a.ModelID] = append(lib.modelActions[*a.ModelID], fmt.Sprintf("[A%d] %s", a.ID, a.Name))
		}
		det.add("Kind", kind)
		if a.DatabaseID != nil {
			det.add("Database", x.opt.DBNames[*a.DatabaseID])
		}
		if a.PublicUUID != nil && *a.PublicUUID != "" {
			det.add("Status", "shared by public link")
		}
		det.add("Description", x.text(strOr(a.Description)))
		var ps []string
		for _, p := range a.Parameters {
			ps = append(ps, p.Slug+" "+p.Type)
		}
		det.list("Inputs", ps)
		body := ""
		if sql, _ := nativeSQL(a.DatasetQuery); sql != "" {
			body = fmt.Sprintf("\n```sql\n%s\n```\n", strings.Trim(sql, "\n "))
		} else if a.Type == "http" {
			body = "\nAn HTTP request. Its address and body are not written: they can hold a token.\n"
		}
		x.add(lib, LibItem{Kind: "action", ID: a.ID, Name: a.Name, Tracked: true, UsedBy: x.actionUse[a.ID]}, &det, body)
	}
}

func (x *exporter) transformItems(lib *library) {
	els, _ := x.list("/api/transform", "transforms", "transform", nil)
	for _, el := range els {
		var t apiTransform
		if json.Unmarshal(el, &t) != nil || !x.wantDB(t.Target.Database) {
			continue
		}
		var det details
		det.add("Kind", "transform ("+t.Source.Type+")")
		target := t.Target.Name
		if t.Target.Schema != "" {
			target = t.Target.Schema + "." + target
		}
		if t.Target.Database != nil {
			target += " in " + x.opt.DBNames[*t.Target.Database]
		}
		det.add("Writes", strings.TrimSpace(target))
		det.add("Runs", t.RunTrigger)
		det.add("Updated", day(t.UpdatedAt))
		det.add("Description", x.text(strOr(t.Description)))
		body := ""
		switch sql, _ := nativeSQL(t.Source.Query); {
		case sql != "":
			body = fmt.Sprintf("\n```sql\n%s\n```\n", strings.Trim(sql, "\n "))
		case t.Source.Body != "":
			body = fmt.Sprintf("\n```python\n%s\n```\n", strings.Trim(t.Source.Body, "\n "))
		case len(t.Source.Query) > 0:
			if s, ok, _ := x.compile(t.Source.Query, nil); ok {
				body = fmt.Sprintf("\nSQL, compiled from the query builder:\n\n```sql\n%s\n```\n", strings.Trim(s, "\n "))
			} else {
				body = fmt.Sprintf("\nQuery builder definition:\n\n```json\n%s\n```\n", compactJSON(t.Source.Query))
			}
		}
		x.add(lib, LibItem{Kind: "transform", ID: t.ID, Name: t.Name, Updated: day(t.UpdatedAt)}, &det, body)
	}
}

// timelineItems keeps timelines in collections this export can see.
func (x *exporter) timelineItems(lib *library) {
	els, _ := x.list("/api/timeline", "timelines and their events", "timeline", url.Values{"include": {"events"}})
	for _, el := range els {
		var t apiTimeline
		if json.Unmarshal(el, &t) != nil || t.Archived {
			continue
		}
		col, ok := x.cat.byID[intOr(t.CollectionID)]
		if !ok {
			continue // a personal collection, or one these credentials cannot see
		}
		var det details
		det.add("Kind", "timeline in "+col.Path)
		det.add("Description", x.text(strOr(t.Description)))
		var b strings.Builder
		n := 0
		for _, e := range t.Events {
			if e.Archived {
				continue
			}
			n++
			when := day(e.Timestamp)
			if e.TimeMatters && len(e.Timestamp) >= 16 {
				when = e.Timestamp[:10] + " " + e.Timestamp[11:16]
			}
			line := fmt.Sprintf("- %s: %s", when, e.Name)
			if d := x.text(strOr(e.Description)); d != "" {
				line += ". " + d
			}
			b.WriteString(line + "\n")
		}
		det.add("Events", strconv.Itoa(n))
		body := ""
		if b.Len() > 0 {
			body = "\n" + b.String()
		}
		x.add(lib, LibItem{Kind: "timeline", ID: t.ID, Name: t.Name}, &det, body)
	}
}

// documentItems reads each document for the cards it embeds and, with free
// text on, its text.
func (x *exporter) documentItems(lib *library) {
	els, ok := x.list("/api/document", "documents", "document", nil)
	if !ok {
		return
	}
	for _, el := range els {
		var d apiDocument
		if json.Unmarshal(el, &d) != nil || d.Archived {
			continue
		}
		if len(d.Document) == 0 {
			var raw json.RawMessage
			if err := x.c.Get(x.ctx, fmt.Sprintf("/api/document/%d", d.ID), nil, &raw); err == nil {
				json.Unmarshal(raw, &d)
			}
		}
		col, ok := x.cat.byID[intOr(d.CollectionID)]
		if !ok {
			continue
		}
		self := fmt.Sprintf("[DOC%d] %s", d.ID, d.Name)
		var text []string
		var embeds []int
		walkDoc(d.Document, &text, &embeds)
		var refs []string
		for _, id := range embeds {
			refs = appendUnique(refs, x.cat.cardRef(id))
			x.use(x.cardUse, id, "embedded in "+self)
		}
		var det details
		det.add("Kind", "document in "+col.Path)
		det.add("Updated", day(d.UpdatedAt))
		det.list("Embeds", refs)
		body := ""
		if t := strings.TrimSpace(strings.Join(text, " ")); t != "" {
			body = "\nText: " + x.text(t) + "\n"
		}
		x.add(lib, LibItem{Kind: "document", ID: d.ID, Name: d.Name, Updated: day(d.UpdatedAt)}, &det, body)
	}
}

// walkDoc reads a document's ProseMirror tree: the text of its text nodes,
// and the card IDs of the nodes that embed a question.
func walkDoc(raw json.RawMessage, text *[]string, cards *[]int) {
	var node struct {
		Type    string            `json:"type"`
		Text    string            `json:"text"`
		Attrs   map[string]any    `json:"attrs"`
		Content []json.RawMessage `json:"content"`
	}
	if json.Unmarshal(raw, &node) != nil {
		return
	}
	if node.Text != "" {
		*text = append(*text, node.Text)
	}
	if strings.Contains(strings.ToLower(node.Type), "card") {
		for _, k := range []string{"id", "card_id", "cardId"} {
			if id, ok := node.Attrs[k].(float64); ok && id > 0 {
				*cards = appendUniqueInt(*cards, int(id))
			}
		}
	}
	for _, c := range node.Content {
		walkDoc(c, text, cards)
	}
}

func (x *exporter) glossaryItems(lib *library) {
	els, _ := x.list("/api/glossary", "glossary terms", "glossary", nil)
	for _, el := range els {
		var g apiGlossary
		if json.Unmarshal(el, &g) != nil {
			continue
		}
		var det details
		det.add("Definition", x.text(g.Definition))
		x.add(lib, LibItem{Kind: "glossary", ID: g.ID, Name: g.Term}, &det, "")
	}
}

// persistedModels notes which models Metabase keeps as a table in the
// database, a speed-up an admin turns on.
func (x *exporter) persistedModels(lib *library) {
	els, _ := x.list("/api/persist", "models saved as tables", "persisted model", nil)
	for _, el := range els {
		var p apiPersisted
		if json.Unmarshal(el, &p) != nil || p.CardID == 0 {
			continue
		}
		s := "saved as a table in the database"
		if p.State != "" {
			s += " (" + p.State + ")"
		}
		lib.persisted[p.CardID] = s
	}
}

// modelIndexes asks, model by model, which ones Metabase indexes so search
// can find their rows. The first missing endpoint stops the asking.
func (x *exporter) modelIndexes(lib *library, cards []card) {
	asked, found := 0, 0
	for _, cd := range cards {
		if cd.kind != "model" {
			continue
		}
		var raw json.RawMessage
		err := x.c.Get(x.ctx, "/api/model-index", url.Values{"model_id": {strconv.Itoa(cd.ID)}}, &raw)
		if err != nil {
			if missing(err) || asked == 0 {
				x.cov.endpoint("/api/model-index", "models indexed for search", 0, err)
				return
			}
			continue
		}
		asked++
		if idx, _ := decodeList[apiModelIndex](raw); len(idx) > 0 {
			found++
			lib.indexed[cd.ID] = "rows indexed for search"
		}
	}
	if asked > 0 {
		x.cov.endpoint("/api/model-index", fmt.Sprintf("models indexed for search (%s asked)", plural(asked, "model")), found, nil)
	}
}

// LibraryTitle names a kind's section.
func LibraryTitle(kind string) string {
	for _, k := range LibKinds {
		if k.Kind == kind {
			return k.Title
		}
	}
	return kind
}

// wantDB reports whether something on a database belongs in this export.
func (x *exporter) wantDB(id *int) bool {
	return x.opt.Databases == nil || id == nil || x.opt.Databases[*id]
}
