package content

// Rendering: one Markdown section per card and dashboard. The export bundles
// many sections into one file, so each opens with its own ### heading and a
// list of labeled details, so a reader (or an assistant) that lands on one
// section alone knows where it lives and what points at it.

import (
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// FileNote explains the export; the guide and every questions file carry it.
const FileNote = "Definitions only: no query results. SQL is shown as written, so any literal typed into a query is included. " +
	"IDs: Q question, M model, MT metric, D dashboard, SN snippet, SG segment, LM legacy metric, ME measure, " +
	"TR transform, A action, TL timeline, DOC document, GL glossary term. " +
	"SQL uses Metabase syntax: {{variable}}, [[optional clause]], {{#id}} for a saved question, {{snippet: name}} for a snippet."

// textLeftOut stands in for free text when descriptions are turned off.
const textLeftOut = "(left out: run without -no-descriptions to include it)"

var (
	tagTargetRe   = regexp.MustCompile(`\["template-tag",\s*"([^"]+)"\]`)
	fieldTargetRe = regexp.MustCompile(`\["field",\s*(\d+)`)
)

// target describes what a filter feeds: a SQL variable or a column.
func target(raw []byte, fields map[int]string) string {
	s := string(raw)
	if m := tagTargetRe.FindStringSubmatch(s); m != nil {
		return "variable {{" + m[1] + "}}"
	}
	if m := fieldTargetRe.FindStringSubmatch(s); m != nil {
		id, _ := strconv.Atoi(m[1])
		if name, ok := fields[id]; ok {
			return "column " + name
		}
		return "field #" + m[1]
	}
	return compactJSON(raw)
}

// nameFields swaps field IDs in a query definition for column names, so a
// segment or metric reads without the schema beside it.
func nameFields(def string, fields map[int]string) string {
	return fieldTargetRe.ReplaceAllStringFunc(def, func(m string) string {
		id, _ := strconv.Atoi(fieldTargetRe.FindStringSubmatch(m)[1])
		if name, ok := fields[id]; ok {
			return `["field","` + name + `"`
		}
		return m
	})
}

// details writes a labeled list, skipping empty values.
type details struct{ b strings.Builder }

func (d *details) add(label, value string) {
	if value != "" {
		fmt.Fprintf(&d.b, "- %s: %s\n", label, value)
	}
}

func (d *details) list(label string, values []string) {
	if len(values) > 0 {
		d.add(label, strings.Join(values, "; "))
	}
}

func (d *details) String() string { return d.b.String() }

// dates joins the dates a reader would want, in order.
func dates(pairs ...string) string {
	var out []string
	for i := 0; i+1 < len(pairs); i += 2 {
		if pairs[i+1] != "" {
			out = append(out, pairs[i]+" "+pairs[i+1])
		}
	}
	return strings.Join(out, ", ")
}

func (x *exporter) text(s string) string {
	s = oneLine(s)
	if s == "" {
		return ""
	}
	if !x.opt.IncludeText {
		return textLeftOut
	}
	return s
}

// collection fills a collection's description when free text is included.
func (x *exporter) collection(id int) Collection {
	c := x.cat.byID[id]
	if x.opt.IncludeText {
		c.Description = x.cat.colDesc[id]
	}
	return c
}

func status(pinned *int, public *string, embedded bool, cacheTTL *int, reviews []apiReview) []string {
	var out []string
	if verified(reviews) {
		out = append(out, "verified")
	}
	if pinned != nil {
		out = append(out, "pinned in its collection")
	}
	if public != nil && *public != "" {
		out = append(out, "shared by public link")
	}
	if embedded {
		out = append(out, "embedding on")
	}
	if cacheTTL != nil && *cacheTTL > 0 {
		out = append(out, fmt.Sprintf("results cached %d h", *cacheTTL))
	}
	return out
}

// ---------------------------------------------------------------- dashboards

func (x *exporter) dashboardItem(d dash, cardPath map[int]string) Item {
	cat := x.cat
	self := fmt.Sprintf("[D%d] %s", d.ID, d.Name)
	it := Item{Collection: x.collection(intOr(d.CollectionID)), Kind: "dashboard", Label: "D" + strconv.Itoa(d.ID),
		ID: d.ID, Name: d.Name, Cards: len(d.cards), Created: day(d.x.CreatedAt), Updated: day(d.x.UpdatedAt),
		LastUsed: latest(day(strOr(d.x.LastViewedAt)), day(strOr(d.x.LastUsedAt))), Views: d.x.ViewCount,
		UsedBy: x.dashUse[d.ID], Alerts: x.subs[d.ID]}
	it.Status = status(d.x.CollectionPosition, d.x.PublicUUID, d.x.EnableEmbedding, d.x.CacheTTL, d.x.ModerationReviews)
	if d.x.AutoApplyFilters != nil && !*d.x.AutoApplyFilters {
		it.Status = append(it.Status, "filters apply on a button press")
	}
	if d.x.Width == "full" {
		it.Status = append(it.Status, "full width")
	}
	if x.opt.IncludeText {
		it.Description = oneLine(strOr(d.Description))
	}

	var b strings.Builder
	fmt.Fprintf(&b, "### %s\n\n", self)
	var det details
	kind := "dashboard, " + plural(len(d.cards), "card")
	if len(d.Tabs) > 1 {
		kind += ", " + plural(len(d.Tabs), "tab")
	}
	det.add("Kind", kind)
	det.add("Collection", it.Collection.Path)
	det.add("Dates", dates("created", it.Created, "updated", it.Updated, "last viewed", it.LastUsed))
	if it.Views != nil {
		det.add("Views", strconv.Itoa(*it.Views))
	}
	det.list("Status", it.Status)
	det.add("Description", x.text(strOr(d.Description)))
	det.add("Caveats", x.text(strOr(d.x.Caveats)))
	det.add("Points of interest", x.text(strOr(d.x.PointsOfInterest)))
	if n := x.subs[d.ID]; n > 0 {
		det.add("Subscriptions", strconv.Itoa(n))
	}
	det.list("Used by", it.UsedBy)

	pname := map[string]string{}
	var filters []string
	params := d.x.Parameters
	if len(params) == 0 {
		for _, p := range d.Parameters {
			params = append(params, apiParam{ID: p.ID, Name: p.Name, Slug: p.Slug, Type: p.Type})
		}
	}
	for _, p := range params {
		pname[p.ID] = p.Name
	}
	for _, p := range params {
		var extra []string
		extra = append(extra, p.Type)
		if p.Required {
			extra = append(extra, "required")
		}
		switch strOr(p.ValuesSourceType) {
		case "card":
			if p.ValuesSourceConfig != nil && p.ValuesSourceConfig.CardID != nil {
				extra = append(extra, "values from "+cat.cardRef(*p.ValuesSourceConfig.CardID))
			}
		case "static-list":
			extra = append(extra, "values from a fixed list (not written)")
		}
		var linked []string
		for _, id := range p.FilteringParams {
			if n, ok := pname[id]; ok {
				linked = append(linked, n)
			}
		}
		if len(linked) > 0 {
			extra = append(extra, "narrowed by "+strings.Join(linked, ", "))
		}
		filters = append(filters, fmt.Sprintf("%s (%s)", p.Name, strings.Join(extra, ", ")))
	}
	det.list("Filters", filters)
	b.WriteString(det.String())
	b.WriteString("\n")

	tabs := map[int]string{}
	for _, t := range d.Tabs {
		tabs[t.ID] = t.Name
	}
	dcs := append([]dashcard(nil), d.cards...)
	sort.SliceStable(dcs, func(i, j int) bool {
		ti, tj := intOr(dcs[i].TabID), intOr(dcs[j].TabID)
		if ti != tj {
			return ti < tj
		}
		if dcs[i].Row != dcs[j].Row {
			return dcs[i].Row < dcs[j].Row
		}
		return dcs[i].Col < dcs[j].Col
	})
	if len(dcs) > 0 {
		b.WriteString("Cards, in layout order (row,column width x height):\n\n")
	}
	for _, dc := range dcs {
		pos := fmt.Sprintf("%d,%d %dx%d", dc.Row, dc.Col, dc.SizeX, dc.SizeY)
		if tab, ok := tabs[intOr(dc.TabID)]; ok && len(tabs) > 1 {
			pos = "tab " + tab + ", " + pos
		}
		b.WriteString(x.dashcardLine(pos, dc, pname, cardPath) + "\n")
	}
	b.WriteString("\n")
	it.Markdown, it.Head = b.String(), b.String()
	return it
}

func (x *exporter) dashcardLine(pos string, dc dashcard, pname map[string]string, cardPath map[int]string) string {
	cat := x.cat
	if dc.CardID == nil {
		kind := dc.viz.VirtualDisplay
		if kind == "" {
			kind = "text"
		}
		switch {
		case dc.x.ActionID != nil:
			return fmt.Sprintf("- %s: action button for [A%d]", pos, *dc.x.ActionID)
		case dc.viz.LinkTo != nil:
			return fmt.Sprintf("- %s: link card that %s", pos, cat.describe(*dc.viz.LinkTo))
		case kind == "iframe":
			return fmt.Sprintf("- %s: embedded web page (address not written)", pos)
		case dc.viz.Text != nil:
			return fmt.Sprintf("- %s: %s card: %s", pos, kind, x.text(*dc.viz.Text))
		}
		return fmt.Sprintf("- %s: %s card", pos, kind)
	}
	id := *dc.CardID
	line := fmt.Sprintf("- %s: %s", pos, cat.cardRef(id))
	if dc.viz.Title != "" && dc.viz.Title != cat.cardNames[id] {
		line += fmt.Sprintf(" (shown as %q)", dc.viz.Title)
	}
	if f, ok := cardPath[id]; ok && f != "" {
		line += " in " + f
	}
	var series []string
	for _, s := range dc.x.Series {
		series = append(series, cat.cardRef(s.ID))
	}
	if len(series) > 0 {
		line += ". Combined in one chart with " + strings.Join(series, ", ")
	}
	var wires []string
	for _, m := range dc.ParameterMappings {
		wires = append(wires, fmt.Sprintf("%s to %s", pname[m.ParameterID], target(m.Target, x.opt.FieldNames)))
	}
	if len(wires) > 0 {
		line += ". Filters: " + strings.Join(wires, "; ")
	}
	if len(dc.x.InlineParameters) > 0 {
		var names []string
		for _, id := range dc.x.InlineParameters {
			names = append(names, pname[id])
		}
		line += ". Filters shown on the card: " + strings.Join(names, ", ")
	}
	if clicks := x.clicks(dc.viz); clicks != "" {
		line += ". Click: " + clicks
	}
	return line
}

func (x *exporter) clicks(v vizInfo) string {
	var out []string
	for _, l := range v.Clicks {
		s := x.cat.describe(l)
		if l.Column != "" {
			s = l.Column + " " + s
		}
		out = append(out, s)
	}
	return strings.Join(out, "; ")
}

// ---------------------------------------------------------------- cards

func (x *exporter) cardItem(cd card) Item {
	cat := x.cat
	it := Item{Collection: x.collection(intOr(cd.CollectionID)), Kind: cd.kind, Label: label(cd.kind, cd.ID),
		ID: cd.ID, Name: cd.Name, Display: cd.Display, Dashboards: cd.dashboards, SQLText: cd.sql,
		Created: day(cd.x.CreatedAt), Updated: day(cd.UpdatedAt), LastRun: day(strOr(cd.x.LastQueryStart)),
		LastUsed: day(strOr(cd.x.LastUsedAt)), Views: cd.x.ViewCount, UsedBy: x.cardUse[cd.ID], Alerts: x.alerts[cd.ID]}
	if cd.DatabaseID != nil {
		it.DatabaseID = *cd.DatabaseID
	}
	// Metabase counts every dashboard a card is on, including ones in
	// collections this export leaves out, which would otherwise make the
	// card look unused.
	if n := cd.x.DashboardCount; n != nil {
		here := 0
		for _, d := range cd.dashboards {
			if !strings.Contains(d, "(combined") {
				here++
			}
		}
		if *n > here {
			it.UsedBy = append(append([]string(nil), it.UsedBy...), fmt.Sprintf("on %s outside this export", plural(*n-here, "dashboard")))
		}
	}
	if t := cd.x.AverageQueryTime; t != nil && *t > 0 {
		it.AvgQuery = seconds(*t)
	}
	it.Status = status(cd.x.CollectionPosition, cd.x.PublicUUID, cd.x.EnableEmbedding, cd.x.CacheTTL, cd.x.ModerationReviews)
	if cd.persisted != "" {
		it.Status = append(it.Status, cd.persisted)
	}
	if cd.indexed != "" {
		it.Status = append(it.Status, cd.indexed)
	}
	if x.opt.IncludeText {
		it.Description = oneLine(strOr(cd.Description))
	}
	switch {
	case cd.sql != "" && cd.compiled:
		it.SQL = "compiled"
	case cd.sql != "":
		it.SQL = "native"
	default:
		it.SQL = "unavailable"
	}

	var b strings.Builder
	fmt.Fprintf(&b, "### [%s] %s\n\n", it.Label, cd.Name)
	var det details
	kind := cd.kind
	if cd.Display != "" {
		kind += ", drawn as " + cd.Display
	}
	switch it.SQL {
	case "native":
		kind += ", written in SQL"
	case "compiled":
		kind += ", built in the query builder"
	}
	det.add("Kind", kind)
	det.add("Collection", it.Collection.Path)
	if cd.DatabaseID != nil {
		if name, ok := x.opt.DBNames[*cd.DatabaseID]; ok {
			det.add("Database", name)
		}
	}
	det.add("Dates", dates("created", it.Created, "updated", it.Updated, "last run", it.LastRun, "last used", it.LastUsed))
	var usage []string
	if it.Views != nil {
		usage = append(usage, plural(*it.Views, "view"))
	}
	if it.AvgQuery != "" {
		usage = append(usage, "average query time "+it.AvgQuery)
	}
	if it.Alerts > 0 {
		usage = append(usage, plural(it.Alerts, "alert"))
	}
	det.list("Usage", usage)
	det.list("Status", it.Status)
	det.add("Description", x.text(strOr(cd.Description)))
	var deps []string
	for _, id := range cd.cardDeps {
		deps = append(deps, cat.cardRef(id))
	}
	det.list("Built on", deps)
	det.list("Uses definitions", cd.defs)
	det.add("Snippets", strings.Join(cd.snippets, ", "))
	det.list("On dashboards", cd.dashboards)
	det.list("Used by", it.UsedBy)
	det.list("Actions", cd.actions)
	if len(cd.tags) > 0 {
		var ps []string
		for _, t := range cd.tags {
			kind := t.WidgetType
			if kind == "" {
				kind = t.Type
			}
			p := fmt.Sprintf("{{%s}} %s", t.Name, kind)
			if t.Required {
				p += ", required"
			}
			if m := fieldTargetRe.FindStringSubmatch(string(t.Dimension)); m != nil {
				p += ", filters " + target(t.Dimension, x.opt.FieldNames)
			}
			ps = append(ps, p)
		}
		det.list("Variables", ps)
	}
	det.add("Chart", cd.viz.chart())
	det.add("Renamed columns", strings.Join(cd.viz.Renames, ", "))
	det.add("Click", x.clicks(cd.viz))
	it.Head = b.String() + det.String()

	switch {
	case cd.sql != "" && cd.compiled:
		it.SQLBlock = fmt.Sprintf("\nSQL, compiled from the query builder:\n\n```sql\n%s\n```\n", strings.Trim(cd.sql, "\n "))
	case cd.sql != "":
		it.SQLBlock = fmt.Sprintf("\n```sql\n%s\n```\n", strings.Trim(cd.sql, "\n "))
	case cd.sqlError != "":
		it.SQLBlock = fmt.Sprintf("\nSQL not available (%s). Query builder definition:\n\n```json\n%s\n```\n", cd.sqlError, cd.mbql)
	}

	var t strings.Builder
	if len(cd.ResultMetadata) > 0 {
		var cols []string
		for _, col := range cd.ResultMetadata {
			cols = append(cols, col.Name+" "+strings.TrimPrefix(col.BaseType, "type/"))
		}
		fmt.Fprintf(&t, "\nResult columns: %s\n", strings.Join(cols, ", "))
	}
	t.WriteString("\n")
	it.Tail = t.String()
	it.Markdown = it.Head + it.SQLBlock + it.Tail
	return it
}

// seconds turns milliseconds into a short duration: 850 ms, 1.2 s, 3 min.
func seconds(ms float64) string {
	switch {
	case ms < 1000:
		return fmt.Sprintf("%.0f ms", ms)
	case ms < 60000:
		return fmt.Sprintf("%.1f s", ms/1000)
	}
	return fmt.Sprintf("%.1f min", ms/60000)
}

func latest(ds ...string) string {
	out := ""
	for _, d := range ds {
		if d > out {
			out = d
		}
	}
	return out
}

// ---------------------------------------------------------------- helpers

func oneLine(s string) string { return strings.Join(strings.Fields(s), " ") }

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

func appendUnique(list []string, s string) []string {
	if contains(list, s) {
		return list
	}
	return append(list, s)
}

func appendUniqueInt(list []int, n int) []int {
	for _, x := range list {
		if x == n {
			return list
		}
	}
	return append(list, n)
}

func plural(n int, noun string) string {
	if n == 1 {
		return "1 " + noun
	}
	return strconv.Itoa(n) + " " + noun + "s"
}
