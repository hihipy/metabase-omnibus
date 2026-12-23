package content

// Fetching: one request per card and dashboard, spread across a small worker
// pool, with failures recorded as skipped items rather than ending the run.
// Then the shared definitions (library.go) and who uses what: alerts,
// subscriptions, dashboards, links, and filters. Rendering waits until all
// of that is in, so every item can say what points at it.

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"

	"github.com/hihipy/metabase-omnibus/internal/metabase"
)

// ---------------------------------------------------------------- export

// Options controls what goes into the export beyond the definitions.
type Options struct {
	IncludeText bool           // descriptions, text cards, documents, and other free text
	NoCompile   bool           // skip compiling query-builder questions to SQL
	FieldNames  map[int]string // field ID to schema.table.column, from the schema export
	TableNames  map[int]string // table ID to schema.table, from the schema export
	DBNames     map[int]string
	Databases   map[int]bool // databases being exported; nil means every one
	Workers     int          // requests at once; 0 means 4
	Progress    func(done, total int, label string)
}

// Skipped is an item that could not be exported, and why. A run records
// these instead of stopping, and the guide lists them.
type Skipped struct {
	Label, Name, Collection, Reason string
}

// Item is one exported question, model, metric, or dashboard: its section of
// a questions file, plus the details the guide lists about it.
type Item struct {
	Collection  Collection
	Kind        string // question, model, metric, or dashboard
	Label       string // Q42, M11, MT7, or D3
	ID          int
	Name        string
	Display     string // how a question is drawn: table, bar, line...
	Created     string // YYYY-MM-DD
	Updated     string // YYYY-MM-DD
	LastRun     string // YYYY-MM-DD: the last time Metabase ran the query
	LastUsed    string // YYYY-MM-DD: the last view or use Metabase recorded
	Views       *int   // nil when this Metabase version does not count views
	AvgQuery    string // average query time, such as 1.2 s
	Status      []string
	SQL         string   // native, compiled, unavailable, or empty for a dashboard
	Dashboards  []string // for a question: the dashboards showing it
	UsedBy      []string // everything else that points at it
	Alerts      int      // alerts on a question; subscriptions on a dashboard
	Cards       int      // for a dashboard: how many cards it holds
	DatabaseID  int      // for a question: the database it queries, 0 when unknown
	Description string   // empty unless free text is included
	Markdown    string   // the whole section: Head, then SQLBlock, then Tail
	Head        string   // heading and details
	SQLBlock    string   // the fenced SQL, "" when there is none
	Tail        string   // result columns
	SQLText     string   // the SQL itself, compiled or as written
}

// InUse reports whether anything in the export points at the item.
func (it Item) InUse() bool { return len(it.Dashboards)+len(it.UsedBy)+it.Alerts > 0 }

// LastActive is the latest date Metabase recorded any activity on the item.
func (it Item) LastActive() string {
	latest := ""
	for _, d := range []string{it.Updated, it.LastRun, it.LastUsed} {
		if d > latest {
			latest = d
		}
	}
	return latest
}

// Result is everything one export read.
type Result struct {
	Items    []Item
	Library  []LibItem
	Skipped  []Skipped
	Coverage *Coverage
}

type card struct {
	apiCard
	x          apiCardExtra
	viz        vizInfo
	kind       string
	sql        string
	compiled   bool
	sqlError   string
	mbql       string
	tags       []apiTag
	cardDeps   []int
	snippets   []string
	dashboards []string
	actions    []string
	defs       []string
	persisted  string
	indexed    string
}

type dash struct {
	apiDashboard
	x     apiDashboardExtra
	cards []dashcard
}

type dashcard struct {
	apiDashcard
	x   apiDashcardExtra
	viz vizInfo
}

// exporter holds one export's state: the catalog, what was fetched, and who
// points at what.
type exporter struct {
	ctx  context.Context
	c    *metabase.Client
	cat  *Catalog
	opt  Options
	cov  *Coverage
	keep map[int]bool // collection IDs being exported

	mu        sync.Mutex
	cardUse   map[int][]string    // card ID to what points at it, besides dashboards
	dashUse   map[int][]string    // dashboard ID to what points at it
	snipUse   map[string][]string // snippet name to the cards using it
	actionUse map[int][]string    // action ID to the dashboards with a button for it
	alerts    map[int]int         // card ID to alerts
	subs      map[int]int         // dashboard ID to subscriptions
	exported  map[int]bool        // card IDs in this export
}

func (x *exporter) use(m map[int][]string, id int, by string) {
	x.mu.Lock()
	m[id] = appendUnique(m[id], by)
	x.mu.Unlock()
}

// Export fetches the chosen collections' cards and dashboards, the shared
// definitions they rely on, and who uses what, and renders each as Markdown.
func Export(ctx context.Context, c *metabase.Client, cat *Catalog, keep map[int]bool, opt Options) (*Result, error) {
	if cat.cov == nil {
		cat.cov = newCoverage()
	}
	x := &exporter{ctx: ctx, c: c, cat: cat, opt: opt, cov: cat.cov, keep: keep,
		cardUse: map[int][]string{}, dashUse: map[int][]string{}, snipUse: map[string][]string{},
		actionUse: map[int][]string{}, alerts: map[int]int{}, subs: map[int]int{},
		exported: map[int]bool{}}

	var dashList, cardList []apiListItem
	for _, it := range cat.dashboards {
		if keep[colID(it)] {
			dashList = append(dashList, it)
		}
	}
	for _, it := range cat.cards {
		if keep[colID(it)] {
			cardList = append(cardList, it)
			x.exported[it.ID] = true
		}
	}
	workers := opt.Workers
	if workers <= 0 {
		workers = 4
	}
	prog := &progress{total: len(dashList) + len(cardList), report: opt.Progress}
	res := &Result{Coverage: x.cov}
	skip := func(label string, it apiListItem, err error) {
		res.Skipped = append(res.Skipped, Skipped{label, it.Name, cat.byID[colID(it)].Path, err.Error()})
	}

	dashes, errs := fetchAll(ctx, dashList, workers, prog, x.fetchDashboard)
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	var gotDashes []dash
	for i, d := range dashes {
		if errs[i] != nil {
			skip("D"+strconv.Itoa(dashList[i].ID), dashList[i], errs[i])
			continue
		}
		gotDashes = append(gotDashes, d)
	}
	x.cov.endpoint("/api/dashboard/:id", "each dashboard", len(gotDashes), nil)

	fetched, errs := fetchAll(ctx, cardList, workers, prog, x.fetchCard)
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	var cards []card
	for i, cd := range fetched {
		if errs[i] != nil {
			it := cardList[i]
			skip(label(kindOf(apiCard{Type: it.Type, Dataset: it.Dataset}), it.ID), it, errs[i])
			continue
		}
		cards = append(cards, cd)
	}
	x.cov.endpoint("/api/card/:id", "each question, model, and metric", len(cards), nil)
	prog.finish()

	// Who points at what.
	onDash := map[int][]string{}
	for _, d := range gotDashes {
		x.linkDashboard(d, onDash)
	}
	for i := range cards {
		cards[i].dashboards = onDash[cards[i].ID]
		x.linkCard(cards[i])
	}
	x.fetchUsage()

	lib := x.library(cards)
	res.Library = lib.items
	for i := range cards {
		cards[i].actions = lib.modelActions[cards[i].ID]
		cards[i].defs = lib.cardDefs[cards[i].ID]
		cards[i].persisted = lib.persisted[cards[i].ID]
		cards[i].indexed = lib.indexed[cards[i].ID]
	}

	// Render.
	cardPath := map[int]string{}
	for _, cd := range cards {
		cardPath[cd.ID] = cat.byID[intOr(cd.CollectionID)].Path
	}
	for _, d := range gotDashes {
		res.Items = append(res.Items, x.dashboardItem(d, cardPath))
	}
	for _, cd := range cards {
		res.Items = append(res.Items, x.cardItem(cd))
	}
	sort.SliceStable(res.Items, func(i, j int) bool {
		a, b := res.Items[i], res.Items[j]
		if a.Collection.Path != b.Collection.Path {
			return a.Collection.Path < b.Collection.Path
		}
		if (a.Kind == "dashboard") != (b.Kind == "dashboard") {
			return a.Kind == "dashboard" // dashboards first in each collection
		}
		return a.Name < b.Name
	})
	return res, nil
}

// ---------------------------------------------------------------- fetching

func (x *exporter) fetchDashboard(it apiListItem) (dash, error) {
	var raw json.RawMessage
	if err := x.c.Get(x.ctx, fmt.Sprintf("/api/dashboard/%d", it.ID), nil, &raw); err != nil {
		return dash{}, err
	}
	x.cov.observe("dashboard", raw)
	var d dash
	if err := json.Unmarshal(raw, &d.apiDashboard); err != nil {
		return dash{}, fmt.Errorf("reading dashboard: %w", err)
	}
	if err := json.Unmarshal(raw, &d.x); err != nil {
		x.cov.note("dashboard: some details could not be read: " + err.Error())
	}
	core, extra := d.Dashcards, d.x.Dashcards
	if len(core) == 0 {
		core, extra = d.OrderedCards, d.x.OrderedCards
	}
	d.Dashcards = core
	for i, dc := range core {
		ec := dashcard{apiDashcard: dc}
		if i < len(extra) {
			ec.x = extra[i]
			ec.viz = parseViz(extra[i].Viz)
		}
		d.cards = append(d.cards, ec)
	}
	return d, nil
}

func (x *exporter) fetchCard(it apiListItem) (card, error) {
	var raw json.RawMessage
	// legacy-mbql keeps the query in the classic shape on Metabase 0.57 to
	// 0.65. Older versions ignore it, and 0.66 and later always send MBQL 5.
	if err := x.c.Get(x.ctx, fmt.Sprintf("/api/card/%d", it.ID), url.Values{"legacy-mbql": {"true"}}, &raw); err != nil {
		return card{}, err
	}
	x.cov.observe("card", raw)
	var cd card
	if err := json.Unmarshal(raw, &cd.apiCard); err != nil {
		return card{}, fmt.Errorf("reading card: %w", err)
	}
	if err := json.Unmarshal(raw, &cd.x); err != nil {
		x.cov.note("card: some details could not be read: " + err.Error())
	}
	cd.kind = kindOf(cd.apiCard)
	cd.viz = parseViz(cd.x.Viz)
	cd.fillQuery()
	if cd.sql == "" && !x.opt.NoCompile && len(cd.DatasetQuery) > 0 {
		cd.sql, cd.compiled, cd.sqlError = x.compile(cd.DatasetQuery, cd.DatabaseID)
		if cd.sqlError != "" {
			cd.mbql = compactJSON(cd.DatasetQuery)
		}
	}
	return cd, nil
}

// list reads a list endpoint, records how it went, and checks each element
// for unknown fields. A missing or forbidden endpoint is not an error for the
// export: it is recorded, and the export goes on without it.
func (x *exporter) list(path, what, kind string, q url.Values) ([]json.RawMessage, bool) {
	var raw json.RawMessage
	if err := x.c.Get(x.ctx, path, q, &raw); err != nil {
		x.cov.endpoint(path, what, 0, err)
		return nil, false
	}
	els := rawList(raw)
	if kind != "" {
		for _, el := range els {
			x.cov.observe(kind, el)
		}
	}
	x.cov.endpoint(path, what, len(els), nil)
	return els, true
}

// ---------------------------------------------------------------- links

// linkDashboard records what a dashboard points at: its cards, the
// questions combined into them, filter value sources, clicks, link cards,
// and action buttons.
func (x *exporter) linkDashboard(d dash, onDash map[int][]string) {
	self := fmt.Sprintf("[D%d] %s", d.ID, d.Name)
	for _, dc := range d.cards {
		if dc.CardID != nil {
			onDash[*dc.CardID] = appendUnique(onDash[*dc.CardID], self)
		}
		for _, s := range dc.x.Series {
			onDash[s.ID] = appendUnique(onDash[s.ID], self+" (combined into another card's chart)")
		}
		for _, l := range dc.viz.Clicks {
			x.useLink(l, self+", by a click")
		}
		if dc.viz.LinkTo != nil {
			x.useLink(*dc.viz.LinkTo, self+", by a link card")
		}
		if dc.x.ActionID != nil {
			x.use(x.actionUse, *dc.x.ActionID, self)
		}
	}
	for _, p := range d.x.Parameters {
		if p.ValuesSourceConfig != nil && p.ValuesSourceConfig.CardID != nil && strOr(p.ValuesSourceType) == "card" {
			x.use(x.cardUse, *p.ValuesSourceConfig.CardID, fmt.Sprintf("supplies the values of filter %q on %s", p.Name, self))
		}
	}
}

// linkCard records what a card points at.
func (x *exporter) linkCard(cd card) {
	self := fmt.Sprintf("[%s] %s", label(cd.kind, cd.ID), cd.Name)
	for _, id := range cd.cardDeps {
		x.use(x.cardUse, id, self+" builds on it")
	}
	for _, s := range cd.snippets {
		x.mu.Lock()
		x.snipUse[s] = appendUnique(x.snipUse[s], self)
		x.mu.Unlock()
	}
	for _, l := range cd.viz.Clicks {
		x.useLink(l, self+", by a click")
	}
	for _, p := range cd.x.Parameters {
		if p.ValuesSourceConfig != nil && p.ValuesSourceConfig.CardID != nil && strOr(p.ValuesSourceType) == "card" &&
			*p.ValuesSourceConfig.CardID != cd.ID {
			x.use(x.cardUse, *p.ValuesSourceConfig.CardID, fmt.Sprintf("supplies the values of filter %q on %s", p.Name, self))
		}
	}
	if cd.x.DashboardID != nil {
		x.use(x.cardUse, cd.ID, fmt.Sprintf("saved inside %s", x.cat.dashRef(*cd.x.DashboardID)))
	}
}

func (x *exporter) useLink(l link, by string) {
	switch l.Model {
	case "dashboard":
		x.use(x.dashUse, l.ID, "linked from "+by)
	case "question", "card", "dataset", "model", "metric":
		x.use(x.cardUse, l.ID, "linked from "+by)
	}
}

// fetchUsage counts alerts and subscriptions. Metabase 0.54 and later keep
// both in /api/notification; older versions use /api/alert and /api/pulse.
// Only counts are kept, never who receives them.
func (x *exporter) fetchUsage() {
	if els, ok := x.list("/api/notification", "alerts and subscriptions", "", nil); ok {
		for _, el := range els {
			var n apiNotification
			if json.Unmarshal(el, &n) != nil || n.Archived || (n.Active != nil && !*n.Active) {
				continue
			}
			switch {
			case strings.Contains(n.PayloadType, "card"):
				id := intOr(n.Payload.CardID)
				if id == 0 {
					id = intOr(n.PayloadID)
				}
				x.alerts[id]++
			case strings.Contains(n.PayloadType, "dashboard"):
				id := intOr(n.Payload.DashboardID)
				if id == 0 {
					id = intOr(n.PayloadID)
				}
				x.subs[id]++
			}
		}
		// Dashboard subscriptions may still live in /api/pulse.
	}
	if !x.notificationsOnly() {
		if els, ok := x.list("/api/alert", "alerts", "", nil); ok {
			for _, el := range els {
				var a apiAlert
				if json.Unmarshal(el, &a) != nil || a.Archived {
					continue
				}
				x.alerts[a.Card.ID]++
			}
		}
	}
	if els, ok := x.list("/api/pulse", "dashboard subscriptions", "", nil); ok {
		for _, el := range els {
			var p apiPulse
			if json.Unmarshal(el, &p) != nil || p.Archived {
				continue
			}
			if p.DashboardID != nil {
				x.subs[*p.DashboardID]++
				continue
			}
			for _, c := range p.Cards { // a scheduled report from before subscriptions
				x.alerts[c.ID]++
			}
		}
	}
}

// notificationsOnly reports whether /api/notification answered, which means
// /api/alert is gone or repeats it.
func (x *exporter) notificationsOnly() bool {
	for _, e := range x.cov.Endpoints() {
		if e.Path == "/api/notification" {
			return e.OK
		}
	}
	return false
}

// ---------------------------------------------------------------- workers

// progress counts finished requests across workers.
type progress struct {
	mu     sync.Mutex
	done   int
	total  int
	report func(done, total int, label string)
}

func (p *progress) step(label string) {
	if p.report == nil {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.done++
	p.report(p.done, p.total, label)
}

func (p *progress) finish() {
	if p.report != nil {
		p.report(p.total, p.total, "done")
	}
}

// fetchAll runs fetch for every item with up to workers at once and returns
// results and errors in the items' order, so the export comes out the same
// however the requests interleave.
func fetchAll[T any](ctx context.Context, items []apiListItem, workers int, prog *progress, fetch func(apiListItem) (T, error)) ([]T, []error) {
	results := make([]T, len(items))
	errs := make([]error, len(items))
	jobs := make(chan int)
	var wg sync.WaitGroup
	for w := 0; w < min(workers, len(items)); w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range jobs {
				results[i], errs[i] = fetch(items[i])
				prog.step(items[i].Name)
			}
		}()
	}
	for i := range items {
		if ctx.Err() != nil {
			break
		}
		jobs <- i
	}
	close(jobs)
	wg.Wait()
	return results, errs
}

// ---------------------------------------------------------------- queries

func kindOf(c apiCard) string {
	switch {
	case c.Type != "":
		return c.Type
	case c.Dataset:
		return "model"
	}
	return "question"
}

func label(kind string, id int) string {
	switch kind {
	case "model":
		return "M" + strconv.Itoa(id)
	case "metric":
		return "MT" + strconv.Itoa(id)
	}
	return "Q" + strconv.Itoa(id)
}

// cardRefRe finds the saved questions a query builds on: "card__5" in the
// classic shape, "source-card": 5 in MBQL 5.
var cardRefRe = regexp.MustCompile(`card__(\d+)|"source-card":\s*(\d+)`)

// nativeSQL reads native SQL and template tags from either query shape.
func nativeSQL(raw json.RawMessage) (string, map[string]apiTag) {
	var q apiQuery
	if json.Unmarshal(raw, &q) != nil {
		return "", nil
	}
	switch {
	case q.Native != nil:
		return q.Native.Query, q.Native.TemplateTags
	case len(q.Stages) > 0:
		var st apiStage
		if json.Unmarshal(q.Stages[len(q.Stages)-1], &st) == nil && strings.HasSuffix(st.LibType, "native") {
			return st.Native, st.TemplateTags
		}
	}
	return "", nil
}

// fillQuery reads native SQL and template tags, and finds the saved
// questions and snippets the card builds on.
func (cd *card) fillQuery() {
	sql, tags := nativeSQL(cd.DatasetQuery)
	cd.sql = sql
	for _, t := range tags {
		switch t.Type {
		case "card":
			if t.CardID != nil {
				cd.cardDeps = appendUniqueInt(cd.cardDeps, *t.CardID)
			}
		case "snippet":
			cd.snippets = appendUnique(cd.snippets, t.SnippetName)
		default:
			cd.tags = append(cd.tags, t)
		}
	}
	sort.Slice(cd.tags, func(i, j int) bool { return cd.tags[i].Name < cd.tags[j].Name })
	for _, m := range cardRefRe.FindAllStringSubmatch(string(cd.DatasetQuery), -1) {
		// Only one of the two groups matches, so joining them gives the ID.
		if id, err := strconv.Atoi(m[1] + m[2]); err == nil && id != cd.ID {
			cd.cardDeps = appendUniqueInt(cd.cardDeps, id)
		}
	}
	sort.Ints(cd.cardDeps)
	sort.Strings(cd.snippets)
}

// compile asks Metabase for the SQL behind a query-builder query. This
// compiles the query; it does not run it.
func (x *exporter) compile(query json.RawMessage, dbID *int) (sql string, ok bool, errText string) {
	var body map[string]any
	if json.Unmarshal(query, &body) != nil {
		return "", false, "the query could not be read"
	}
	if db, isNum := body["database"].(float64); (!isNum || db <= 0) && dbID != nil {
		body["database"] = *dbID
	}
	body["pretty"] = true
	var out struct {
		Query string `json:"query"`
	}
	if err := x.c.Post(x.ctx, "/api/dataset/native", body, &out); err != nil {
		return "", false, err.Error()
	}
	return out.Query, true, ""
}
