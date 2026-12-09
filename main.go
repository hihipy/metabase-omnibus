// Command metabase-omnibus exports a Metabase instance into files built for AI review.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/hihipy/metabase-omnibus/internal/content"
	"github.com/hihipy/metabase-omnibus/internal/metabase"
	"github.com/hihipy/metabase-omnibus/internal/schema"
	"github.com/hihipy/metabase-omnibus/internal/ui"
)

// version is set at build time with -ldflags "-X main.version=..."
var version = "dev"

const usage = `metabase-omnibus exports a Metabase instance into files built for AI review.

Usage:
  metabase-omnibus [flags]           export everything for the databases you pick
  metabase-omnibus schema [flags]    export only the shape of those databases
  metabase-omnibus content [flags]   export only the questions and dashboards built on them
  metabase-omnibus version           print the version

Credentials come from environment variables, never from flags:
  METABASE_URL        https://your-metabase.example.com
  METABASE_API_KEY    preferred
  METABASE_USERNAME   with METABASE_PASSWORD, if you have no API key
  METABASE_SESSION    a browser session token, only if you sign in through single sign-on

Run "metabase-omnibus -h" for flags.
`

func main() {
	cmd, args := "all", os.Args[1:]
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		cmd, args = args[0], args[1:]
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()

	var err error
	switch cmd {
	case "all":
		err = run(ctx, args, true, true)
	case "schema":
		err = run(ctx, args, true, false)
	case "content":
		err = run(ctx, args, false, true)
	case "version":
		fmt.Println(version)
	case "help":
		fmt.Print(usage)
	default:
		fmt.Fprintf(os.Stderr, "unknown command %q\n\n%s", cmd, usage)
		os.Exit(2)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, ui.Bad("error: "+err.Error()))
		os.Exit(1)
	}
}

type flags struct {
	url, out, database, schema, collection, caBundle, schemaFormat, layout       string
	all, plain, hidden, audit, noText, personal, instance, rows, noCompile, http bool
	workers, maxTokens                                                           int
	timeout                                                                      time.Duration
}

func run(ctx context.Context, args []string, doSchema, doContent bool) error {
	var f flags
	fs := flag.NewFlagSet("metabase-omnibus", flag.ContinueOnError)
	fs.Usage = func() { fmt.Fprint(os.Stderr, usage+"\nFlags:\n"); fs.PrintDefaults() }
	fs.StringVar(&f.url, "url", os.Getenv("METABASE_URL"), "Metabase URL (default: $METABASE_URL)")
	fs.StringVar(&f.out, "out", "", "output folder (default: a new folder in Downloads named metabase-<host>-<date>-<time>)")
	fs.StringVar(&f.database, "database", "", "databases by ID, name, or pattern, comma-separated; skips the picker")
	fs.StringVar(&f.schema, "schema", "", `only schemas matching these names or patterns, e.g. "sales*"`)
	fs.StringVar(&f.schemaFormat, "schema-format", "text", `"text" writes compact text with identical tables once; "json" writes sql-x-ray's JSON layout`)
	fs.IntVar(&f.maxTokens, "max-tokens", 100000, "split questions and schema files at about this many tokens each; 0 never splits")
	fs.StringVar(&f.layout, "layout", "", `"parts" splits into files of about -max-tokens each; "single" writes one Markdown file and a spreadsheet (default: ask, or parts with no terminal)`)
	fs.StringVar(&f.collection, "collection", "", `only collections whose path matches these patterns, e.g. "*Finance*"`)
	fs.BoolVar(&f.all, "all", false, "export every database without asking (the default when there is no terminal)")
	fs.BoolVar(&f.plain, "plain", false, "type your choice instead of using the interactive list")
	fs.BoolVar(&f.hidden, "include-hidden", false, "include tables and columns an admin hid in Metabase")
	fs.BoolVar(&f.audit, "include-audit", false, "include Metabase's own usage-analytics database")
	fs.BoolVar(&f.noText, "no-descriptions", false, "leave out descriptions, text cards, documents, and other free text people typed")
	fs.BoolVar(&f.personal, "include-personal", false, "include people's personal collections (off by default)")
	fs.BoolVar(&f.instance, "include-instance", false, "name the Metabase host inside the files (off by default)")
	fs.BoolVar(&f.rows, "row-counts", false, "include estimated row counts (a small count can identify a small group; off by default)")
	fs.BoolVar(&f.noCompile, "no-compile", false, "skip asking Metabase for the SQL behind query-builder questions")
	fs.StringVar(&f.caBundle, "ca-bundle", "", "PEM file with your organization's CA certificate")
	fs.BoolVar(&f.http, "allow-http", false, "allow plain http:// (local test servers only)")
	fs.IntVar(&f.workers, "workers", 4, "requests to Metabase at once")
	fs.DurationVar(&f.timeout, "timeout", 60*time.Second, "per-request timeout")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if f.url == "" {
		return errors.New("set METABASE_URL or pass -url")
	}
	if f.schemaFormat != "text" && f.schemaFormat != "json" {
		return fmt.Errorf("-schema-format must be text or json, not %q", f.schemaFormat)
	}
	if f.maxTokens < 0 {
		return fmt.Errorf("-max-tokens must be 0 or more, not %d", f.maxTokens)
	}
	if f.layout != "" && f.layout != "parts" && f.layout != "single" {
		return fmt.Errorf("-layout must be parts or single, not %q", f.layout)
	}
	out := os.Stderr // prompts and progress

	client, err := metabase.New(ctx, metabase.Config{
		URL:       f.url,
		APIKey:    os.Getenv("METABASE_API_KEY"),
		Session:   os.Getenv("METABASE_SESSION"),
		Username:  os.Getenv("METABASE_USERNAME"),
		Password:  os.Getenv("METABASE_PASSWORD"),
		CABundle:  f.caBundle,
		AllowHTTP: f.http,
		Timeout:   f.timeout,
	})
	if err != nil {
		return err
	}
	defer client.Close(context.Background())

	// 1. Pick databases. Everything else follows from them: their schemas, and
	// the collections holding questions that query them.
	dbs, err := schema.ListDatabases(ctx, client, f.audit)
	if err != nil {
		return err
	}
	if len(dbs) == 0 {
		return errors.New("these credentials can see no databases")
	}
	chosen, err := pickDatabases(dbs, f, client.Host(), out)
	if err != nil || len(chosen) == 0 {
		if err == nil {
			fmt.Fprintln(out, ui.Notice("cancelled, nothing written"))
		}
		return err
	}

	single, ok, err := chooseLayout(f, out)
	if err != nil {
		return err
	}
	if !ok {
		fmt.Fprintln(out, ui.Notice("cancelled, nothing written"))
		return nil
	}

	var cat *content.Catalog
	if doContent {
		if cat, err = content.List(ctx, client, f.personal); err != nil {
			return err
		}
	}
	now := time.Now()
	root := f.out
	if root == "" {
		root = defaultOut(client.Host(), now)
	}
	bd := &bundle{schemaNames: map[int][]string{}, dbNames: map[int]string{}, single: single}
	if f.instance {
		bd.host = client.Host()
	}
	for _, d := range dbs {
		bd.dbNames[d.ID] = d.Name
	}

	// 2. Each database's metadata: its schemas, and the column names the
	// questions' filters point at.
	fieldNames, tableNames := map[int]string{}, map[int]string{}
	read := map[int]bool{}
	for _, d := range chosen {
		fmt.Fprintln(out, ui.Bold("\n"+d.Name))
		meta, err := schema.FetchMetadata(ctx, client, d, f.hidden)
		if err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			fmt.Fprintln(out, ui.Bad("  could not read this database, so it was skipped: "+err.Error()))
			bd.failed = append(bd.failed, failedDB{d.Name, err.Error()})
			continue
		}
		read[d.ID] = true
		for id, name := range meta.FieldNames() {
			fieldNames[id] = name
		}
		for id, name := range meta.TableNames() {
			tableNames[id] = name
		}
		info := dbInfo{db: d}
		for _, s := range meta.Schemas() {
			bd.schemaNames[d.ID] = append(bd.schemaNames[d.ID], s.Name)
			if !doSchema || (f.schema != "" && !matchAny(f.schema, schemaLabel(s.Name))) {
				continue
			}
			doc := schema.Build(meta, s.Name, schemaOptions(f, client.Host()))
			bd.schemas = append(bd.schemas, schemaDoc{d, doc})
			info.schemas++
			info.tables += len(doc.Tables)
		}
		if doSchema {
			fmt.Fprintf(out, "  %s, %s\n", plural(info.schemas, "schema"), plural(info.tables, "table"))
		}
		bd.dbs = append(bd.dbs, info)
	}
	if len(read) == 0 {
		fmt.Fprintln(out, ui.Notice("\nnothing written"))
		return nil
	}

	// 3. Every question and dashboard built on the databases that were read,
	// fetched once, so a collection that spans databases stays together.
	if doContent {
		cat.Restrict(read)
		if err := exportContent(ctx, client, cat, fieldNames, tableNames, read, bd, f, out); err != nil {
			return err
		}
	}
	if len(bd.items) == 0 && len(bd.schemas) == 0 {
		fmt.Fprintln(out, ui.Notice("\nnothing written"))
		return nil
	}

	// 4. Lay the files out, then write them, the guide last.
	if err := bd.build(f.maxTokens*4, f.schemaFormat == "json"); err != nil {
		return err
	}
	if err := bd.write(root); err != nil {
		return err
	}
	if n := len(bd.skipped) + len(bd.failed); n > 0 {
		fmt.Fprintln(out, ui.Notice(fmt.Sprintf("\n%s and %s could not be exported. The guide lists each one and why.",
			plural(len(bd.failed), "database"), plural(len(bd.skipped), "item"))))
	}
	fmt.Fprintln(out, ui.Good("\nWrote "+root))
	start := guideName
	if bd.single {
		start = singleName
	}
	fmt.Fprintln(out, ui.Quiet(fmt.Sprintf("%s, about %s tokens in all. Start with %s.",
		plural(bd.fileCount(), "file"), thousands(bd.totalTokens()), start)))
	return nil
}

func schemaOptions(f flags, host string) schema.Options {
	opt := schema.Options{IncludeDescriptions: !f.noText, RowCounts: f.rows}
	if f.instance {
		opt.Instance = host
	}
	return opt
}

// exportContent fetches the questions and dashboards in the collections that
// hold any, narrowed by -collection.
func exportContent(ctx context.Context, client *metabase.Client, cat *content.Catalog, fieldNames, tableNames map[int]string,
	dbIDs map[int]bool, bd *bundle, f flags, out io.Writer) error {

	keep := map[int]bool{}
	for _, c := range cat.Collections {
		cards, dashes := cat.Counts(c.ID)
		if cards+dashes > 0 && (f.collection == "" || matchAny(f.collection, c.Path)) {
			keep[c.ID] = true
		}
	}
	fmt.Fprintln(out, ui.Bold("\nQuestions and dashboards"))
	if len(keep) == 0 {
		fmt.Fprintln(out, ui.Quiet("  none"))
		return nil
	}
	res, err := content.Export(ctx, client, cat, keep, content.Options{
		IncludeText: !f.noText,
		NoCompile:   f.noCompile,
		FieldNames:  fieldNames,
		TableNames:  tableNames,
		DBNames:     bd.dbNames,
		Databases:   dbIDs,
		Workers:     f.workers,
		Progress:    func(done, total int, label string) { ui.Progress(done, total, "items", label) },
	})
	if err != nil {
		return err
	}
	bd.items, bd.library, bd.skipped, bd.root = res.Items, res.Library, res.Skipped, cat.RootName()
	bd.coverage, bd.trash = res.Coverage, cat.Trash()
	q, d := bd.counts()
	fmt.Fprintf(out, "  %s, %s, %s\n", plural(q, "question"), plural(d, "dashboard"), plural(len(res.Library), "shared definition"))
	if len(res.Skipped) > 0 {
		fmt.Fprintln(out, ui.Notice(fmt.Sprintf("  %s could not be exported; the guide lists them and why", plural(len(res.Skipped), "item"))))
	}
	if n := len(res.Coverage.Unknown()); n > 0 {
		fmt.Fprintln(out, ui.Notice(fmt.Sprintf("  Metabase sent %s this tool does not know; the guide names them", plural(n, "field"))))
	}
	return nil
}

// chooseLayout reports whether to write one Markdown file, taking -layout
// when given and otherwise asking. With no terminal it splits. ok is false
// when the user cancelled.
func chooseLayout(f flags, out io.Writer) (single, ok bool, err error) {
	switch {
	case f.layout != "":
		return f.layout == "single", true, nil
	case !ui.Interactive():
		return false, true, nil
	}
	split := fmt.Sprintf("Split for AI chats: files of about %s tokens each, give an assistant only what it needs", thousands(f.maxTokens))
	if f.maxTokens == 0 {
		split = "Split for AI chats: questions and schema in separate files"
	}
	i, err := ui.Choose("How should the files be laid out?", []string{
		split,
		"As few files as possible: one Markdown file and a spreadsheet, for when size does not matter",
	}, f.plain, out)
	if err != nil || i < 0 {
		return false, false, err
	}
	return i == 1, true, nil
}

func pickDatabases(dbs []schema.Database, f flags, host string, out io.Writer) ([]schema.Database, error) {
	switch {
	case f.database != "":
		return matchDatabases(dbs, f.database)
	case f.all || !ui.Interactive() || len(dbs) == 1:
		return dbs, nil
	}
	items := make([]ui.Item, len(dbs))
	for i, d := range dbs {
		items[i] = ui.Item{Name: d.Name, Detail: d.Engine, Count: "#" + strconv.Itoa(d.ID)}
	}
	fmt.Fprintln(out, ui.Bold(fmt.Sprintf("\n%s: %s", host, plural(len(dbs), "database"))))
	picked, err := ui.Pick(items, "databases", f.plain, out)
	if err != nil {
		return nil, err
	}
	chosen := make([]schema.Database, len(picked))
	for i, j := range picked {
		chosen[i] = dbs[j]
	}
	return chosen, nil
}

// ---------------------------------------------------------------- helpers

func writeText(path, text string) error {
	_, err := writeCounted(path, func(w io.Writer) error { _, err := io.WriteString(w, text); return err })
	return err
}

// writeCounted writes a file, creating its folders, and reports its size.
func writeCounted(path string, write func(io.Writer) error) (int, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return 0, err
	}
	f, err := os.Create(path)
	if err != nil {
		return 0, err
	}
	cw := &countWriter{w: f}
	if err := write(cw); err != nil {
		f.Close()
		return 0, err
	}
	return cw.n, f.Close()
}

type countWriter struct {
	w io.Writer
	n int
}

func (c *countWriter) Write(p []byte) (int, error) {
	n, err := c.w.Write(p)
	c.n += n
	return n, err
}

// maxName caps a folder or file name in bytes. macOS and Linux refuse names
// over 255 bytes, and an item's file name adds an ID and an extension to it.
const maxName = 200

// safeName turns a name into a folder or file name that works on Windows,
// macOS, and Linux: no characters any of them refuse, no leading or trailing
// space or dot, at most maxName bytes, and never a name Windows reserves for
// a device, such as CON or NUL.
func safeName(s string) string {
	s = strings.Map(func(r rune) rune {
		if r < 32 || strings.ContainsRune(`<>:"/\|?*`, r) {
			return '_'
		}
		return r
	}, s)
	s = capName(strings.Trim(s, " ."))
	if s == "" {
		return "_"
	}
	if reservedName(s) {
		// CON.json becomes CON_.json, keeping any extension. The underscore
		// can take the name one byte over the cap, so cap it again; the cut
		// falls in the extension, after the underscore.
		i := strings.IndexByte(s, '.')
		if i < 0 {
			i = len(s)
		}
		s = capName(s[:i] + "_" + s[i:])
	}
	return s
}

// capName cuts a name to maxName bytes without splitting a character, then
// drops any space or dot the cut leaves at the end.
func capName(s string) string {
	if len(s) <= maxName {
		return s
	}
	cut := maxName
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return strings.TrimRight(s[:cut], " .")
}

// reservedName reports whether Windows treats a name as a device. The test
// is on the part before the first dot, so CON.json is reserved too.
func reservedName(s string) bool {
	base, _, _ := strings.Cut(s, ".")
	base = strings.ToUpper(strings.TrimRight(base, " "))
	switch base {
	case "CON", "PRN", "AUX", "NUL", "CONIN$", "CONOUT$":
		return true
	}
	return len(base) == 4 && (strings.HasPrefix(base, "COM") || strings.HasPrefix(base, "LPT")) &&
		base[3] >= '1' && base[3] <= '9'
}

// defaultOut names the export folder after the instance and the time, such as
// metabase-acme-20261120-1925, and puts it in Downloads, or the current folder
// when there is none. A second run in the same minute gets a suffix.
func defaultOut(host string, now time.Time) string {
	name := "metabase-" + shortHost(host) + "-" + now.Format("20060102-1504")
	base := "."
	if home, err := os.UserHomeDir(); err == nil {
		dl := filepath.Join(home, "Downloads")
		if info, err := os.Stat(dl); err == nil && info.IsDir() {
			base = dl
		}
	}
	path := filepath.Join(base, name)
	for i := 2; ; i++ {
		if _, err := os.Stat(path); os.IsNotExist(err) {
			return path
		}
		path = filepath.Join(base, fmt.Sprintf("%s-%d", name, i))
	}
}

// shortHost keeps the part of a host name that tells instances apart:
// metabase.acme.com gives acme, and acme.metabaseapp.com gives acme.
func shortHost(host string) string {
	host = strings.ToLower(strings.Split(host, ":")[0])
	for _, label := range strings.Split(host, ".") {
		if label != "" && label != "www" && label != "metabase" && label != "bi" && label != "analytics" {
			return safeName(label)
		}
	}
	return "export"
}

func matchDatabases(dbs []schema.Database, list string) ([]schema.Database, error) {
	var out []schema.Database
	seen := map[int]bool{}
	for _, p := range splitList(list) {
		matched := false
		for _, d := range dbs {
			if strconv.Itoa(d.ID) == p || ui.MatchName(p, d.Name) {
				if !seen[d.ID] {
					out = append(out, d)
					seen[d.ID] = true
				}
				matched = true
			}
		}
		if !matched {
			return nil, fmt.Errorf("no database matches %q: check the name or ID and your group's access", p)
		}
	}
	return out, nil
}

func matchAny(list, s string) bool {
	for _, p := range splitList(list) {
		if ui.MatchName(p, s) {
			return true
		}
	}
	return false
}

func splitList(s string) []string {
	var out []string
	for _, p := range strings.Split(s, ",") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

func cell(s string) string { return strings.ReplaceAll(s, "|", `\|`) }

func plural(n int, noun string) string {
	if n == 1 {
		return "1 " + noun
	}
	return strconv.Itoa(n) + " " + noun + "s"
}

func thousands(n int) string {
	s := strconv.Itoa(n)
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	return s
}
