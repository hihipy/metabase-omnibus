# MetabaseOmnibus

[![Link Check](https://github.com/hihipy/metabase-omnibus/actions/workflows/links.yml/badge.svg)](https://github.com/hihipy/metabase-omnibus/actions/workflows/links.yml)
[![License: CC BY-NC-SA 4.0](https://img.shields.io/badge/License-CC%20BY--NC--SA%204.0-lightgrey.svg)](https://creativecommons.org/licenses/by-nc-sa/4.0/)

**Built with**

[![GitHub Actions](https://img.shields.io/badge/GitHub%20Actions-2088FF?style=flat&logo=githubactions&logoColor=white)](https://github.com/features/actions)
[![Go](https://img.shields.io/badge/Go-00ADD8?style=flat&logo=go&logoColor=white)](https://go.dev)
[![JSON](https://img.shields.io/badge/JSON-000000?style=flat&logo=json&logoColor=white)](https://www.json.org)
[![Markdown](https://img.shields.io/badge/Markdown-000000?style=flat&logo=markdown&logoColor=white)](https://commonmark.org)
[![Metabase](https://img.shields.io/badge/Metabase-509EE3?style=flat&logo=metabase&logoColor=white)](https://www.metabase.com)

**Everything in a Metabase, in files an AI can read, with none of the data.**

MetabaseOmnibus reads a Metabase and writes down how it is built: the shape of every database behind it, and every question, model, metric, and dashboard people made on top of it, with the SQL behind each one. Hand the result to ChatGPT or Claude and ask it to write a query, review a report, or find what could be cleaned up. It never sees a single record.

**Quick start:** download the file for your computer from [Releases](https://github.com/hihipy/metabase-omnibus/releases), get an API key from your Metabase admin, then:

```bash
export METABASE_URL="https://metabase.example.com"
export METABASE_API_KEY="paste-your-key-here"
./metabase-omnibus
```

Pick the databases you want and how to lay out the files, and the export lands in your Downloads folder. On Windows, use `$env:METABASE_URL = "..."` and `.\metabase-omnibus.exe` instead. The sections below explain each step.

---

## What problem this solves

Say you want an AI assistant's help with your Metabase. To write a query, it needs to know your tables and columns. To review a report, it needs the SQL. To spot duplicate or abandoned questions, it needs all of them at once. Today that means clicking into question after question and copying SQL by hand, and describing your tables from memory.

Metabase's own export (serialization) covers this, but only on its paid plans, and it is built for moving content between servers rather than for reading.

There is a second problem. Much of what Metabase stores about a database comes from scanning its values: the smallest and largest number in a column, its most common entries, the options in a filter dropdown. If your data is sensitive, those must never leave. Generic export tools copy them along with everything else.

MetabaseOmnibus does both jobs. It collects the whole picture, and it leaves out everything that came from the data.

---

## Installing it

### The quick way: download it

Go to [Releases](https://github.com/hihipy/metabase-omnibus/releases) and download the file for your computer:

| Your computer | File name ends in |
| --- | --- |
| Windows | `windows-amd64.zip` (or `windows-arm64.zip` on an ARM laptop such as a Surface Pro X) |
| Mac with Apple silicon (M1 and later) | `darwin-arm64.tar.gz` |
| Mac with an Intel chip | `darwin-amd64.tar.gz` |
| Linux | `linux-amd64.tar.gz` (or `linux-arm64.tar.gz`) |

Each name starts with the version, such as `metabase-omnibus-2026.12.1-darwin-arm64.tar.gz`.

Unpack it. Inside is the program, `metabase-omnibus` (`metabase-omnibus.exe` on Windows), with this README and the license. That one file is the whole tool: nothing to install, nothing running in the background.

**The first run may get a warning**, because the program is not signed with a paid Apple or Microsoft certificate:

- **macOS** may say the developer cannot be verified. In Terminal, in the folder with the program, run `xattr -d com.apple.quarantine metabase-omnibus` once.
- **Windows** may block a program downloaded from the internet. In PowerShell, in the folder with the program, run `Unblock-File .\metabase-omnibus.exe` once.

To confirm the download is exactly what was published, compare its fingerprint with the one listed in `SHA256SUMS.txt` on the same Releases page: `shasum -a 256 <file>` on macOS or Linux, `Get-FileHash <file>` on Windows.

To confirm it was built by this repository's release workflow, and not uploaded by hand, check its attestation with the [GitHub CLI](https://cli.github.com): `gh attestation verify <file> --repo hihipy/metabase-omnibus`. Releases from 2026.11.3 on carry one.

### Or build it yourself

You need Go, the programming language this tool is written in. It is free.

**macOS.** If you have [Homebrew](https://brew.sh), open **Terminal** and run `brew install go`. If you do not have Homebrew, download the macOS installer from [go.dev/dl](https://go.dev/dl/) and double-click it.

**Windows.** Download the Windows installer from [go.dev/dl](https://go.dev/dl/) and run it. Then use **PowerShell** wherever this page says Terminal.

**Linux.** Use your package manager, for example `sudo apt install golang-go`, or download from [go.dev/dl](https://go.dev/dl/).

Then run these three lines one at a time:

```bash
git clone https://github.com/hihipy/metabase-omnibus.git
cd metabase-omnibus
go build
```

The first line copies this project to your computer. The second moves into the folder it created. The third builds the program, which takes a few seconds and prints nothing when it works.

---

## Signing in

The tool needs two things from you: your Metabase's address, and a way to sign in.

**An API key is best.** A Metabase admin creates one in Metabase's admin settings, under API keys. Metabase's guide to [API keys](https://www.metabase.com/docs/latest/people-and-groups/api-keys) walks through it. The key belongs to a group and gets exactly that group's access, so pick a group that can see what you want to export and nothing more. A group meant for analysts is usually right. Avoid the Administrators group: an admin key can change settings and permissions, and this tool only needs to read.

**Your Metabase username and password also work**, as `METABASE_USERNAME` and `METABASE_PASSWORD`, unless your organization signs in through single sign-on.

**Single sign-on with no key and no password** is the last resort. You can lend the tool your browser's signed-in session instead:

1. Sign in to Metabase in your browser.
2. Open the browser's developer tools (**F12**, or **Cmd+Option+I** on a Mac), find **Cookies** for your Metabase's address, and copy the value of `metabase.SESSION`.
3. Set it as `METABASE_SESSION` instead of a key.

That value is your whole signed-in session, with everything your account can do, so treat it like your password and close the terminal when you are done. It stops working when the session expires or you sign out. An API key is still better: ask an admin for one if you can.

Treat the key like a password. Keep it in a password manager, and do not put it in a shared folder or anything you commit. Admins can see what each key has been used for on Metabase's [API key usage](https://www.metabase.com/docs/latest/monitor/api-key-usage) page, which is one more reason to give every person their own key.

The tool only reads the sign-in from your environment, never from what you type after the command, so it never lands in your command history.

---

## Using it

**macOS or Linux:**

```bash
export METABASE_URL="https://metabase.example.com"
export METABASE_API_KEY="paste-your-key-here"
./metabase-omnibus
```

**Windows (PowerShell):**

```powershell
$env:METABASE_URL = "https://metabase.example.com"
$env:METABASE_API_KEY = "paste-your-key-here"
.\metabase-omnibus.exe
```

It asks two questions, which databases to include and how to lay out the files, then writes a folder named for your Metabase and the time, such as `metabase-example-20261120-1925`, into your **Downloads** folder. Every run gets its own folder, so an old export is never mixed into a new one. Everything about each database you pick comes along: the shape of its tables, and every question and dashboard built on it. By default the folder holds a handful of files, numbered in the order to read them, and you start with `00-START-HERE-guide.md`. The next section shows the other layout, one Markdown file.

Those two `export` or `$env:` lines last until you close the window, so later runs in the same window need only the last line.

To export only one part:

```bash
./metabase-omnibus schema     # only the shape of each database
./metabase-omnibus content    # only the questions and dashboards built on each one
```

To save it somewhere else, name the folder:

```bash
./metabase-omnibus -out ~/Desktop/metabase-export
```

---

## Picking what to include

The first question is which databases. Most people use Metabase with one database per project, team, or study, so that choice decides everything else: each database's schemas come along, and so does every collection holding questions that query it. Collections built on databases you did not pick are left out.

Nothing starts selected. Move with the arrow keys and press **x** to select a database, marked `[x]`, or **ctrl+a** to select them all. With a long list, type **/** and part of a name to narrow it, for example `PROD`. Press **enter** to confirm, or **ctrl+c** to cancel. Enter does nothing until at least one database is selected, so an empty export cannot happen by accident. The keys are always listed at the bottom of the screen. If there is only one database, it is chosen for you.

If you already know what you want, name it and skip the question. Patterns work, with `*` standing for anything:

```bash
./metabase-omnibus -database "*PROD*"
```

That takes every database with PROD in its name, which is the quick way to leave out test copies.

To narrow further inside the databases you pick, name schemas or collections the same way:

```bash
./metabase-omnibus -database "Sales DB" -schema "reporting" -collection "*Finance*"
```

To take everything without being asked, add `-all`. If the list does not draw properly in your terminal, add `-plain` to type your choice instead: numbers (`1,4,7-9`), names, patterns (`sales*`), or `*` for everything. Put a minus on every entry to take everything except those (`-*_test`).

The second question is how to lay out the files, described under [What the finished folder looks like](#what-the-finished-folder-looks-like). `-all` and `-database` do not answer it, so add `-layout` too to run with no questions at all. With `-plain`, you answer it by typing 1 or 2.

---

## What gets exported

**The shape of each database.** Schema, table, and column names, column types, primary keys, and foreign keys with the column they point to. Written as one short block per table, or in the JSON layout of [sql-x-ray](https://github.com/hihipy/sql-x-ray) if you ask.

**Every question, model, and metric.** Its name, type, database, and description; when it was created, last changed, and last run; its average query time and any alerts on it; whether it is verified, pinned, shared by public link, or cached; its SQL; the variables it takes; which saved questions, snippets, and segments it builds on; which dashboards show it, including as a second series in another card's chart; what else points at it, such as a click on another card or a dashboard filter that takes its values from it; its renamed columns and chart axes; and the names and types of the columns it returns. For questions built with Metabase's visual editor, Metabase translates them into SQL without running them.

**Every dashboard.** Its description, filters, and tabs; every card in layout order, including text, heading, and link cards; which filter feeds which variable or column on each card; where a click on a card leads; and how many subscriptions it has.

**Every shared definition.** SQL snippets, segments, legacy metrics, measures, model actions, transforms, timelines and their events, documents, and glossary terms, each with what uses it. Which of these exist depends on your Metabase's version.

**What could not be seen.** The guide lists every list the tool asked Metabase for and what came back, including the ones your version lacks or your sign-in may not read. It also names any field Metabase sent that the tool does not know yet, so a Metabase upgrade cannot hide something from the export without saying so.

**Never exported, whatever you choose:**

- Any value stored in your data, and any query result
- Statistics Metabase gathered by scanning values: smallest, largest, most common
- The options in filter dropdowns
- Default values for filters, since a default can be a real value such as an ID
- Who created or edited anything, and who receives alerts and subscriptions
- Database hostnames, usernames, and passwords
- Web addresses in link cards, embedded pages, and HTTP actions, which can carry a token
- Metabase's guesses about what a column holds, which partly come from scanning its values

**Included unless you turn it off:**

- **Descriptions, text cards, documents, and other notes people typed** (`-no-descriptions` leaves them out). They explain what things are for, which is most of what a reviewer needs, but they could say anything, so read them before sharing an export outside your organization.

**Left out unless you ask:**

- **Personal collections** (`-include-personal`). These are people's own drafts.
- **Row counts** (`-row-counts`). A small count, such as a table with 12 rows, can say something about a small group of people.
- **Your Metabase's address** (`-include-instance`). It identifies your organization and adds nothing to a query.

The tool only reads. It never runs a query against your data and never changes anything in Metabase. Its tests check both: see [For developers](#for-developers).

---

## Handing the files to an AI assistant

Three things are worth knowing before you paste these into ChatGPT or Claude.

**Upload the whole folder, or only what the question needs.** Each file's name says what it holds, and each file says what it is at the top. In the split layout, a large Metabase splits into parts so each fits an assistant's reading capacity, and the guide says which part holds which collection or schema. For a question about one report, the guide and the part holding it are often enough. Smaller uploads cost less and leave the assistant more room to think. In the one-file layout, upload `everything.md`, which can be far larger than a standard chat holds.

**Read the SQL before sharing it outside your organization.** Questions are exported exactly as written. If someone typed a value into a query, such as `WHERE id = 42`, that value is in the export. The tool cannot remove it without changing the SQL, so every content file says so at the top.

**Tell the assistant how to treat it.** Something like this, pasted above the files, works well:

```text
These files describe the structure of a Metabase and the databases behind it: schemas, tables, columns, data types, keys, saved questions with their SQL, and dashboards. They contain no row-level data. Use the names in them only inside the SQL you write, and do not infer anything about individual people. If anything looks like personal data, credentials, or connection details, stop and say only that potentially sensitive content was detected, without displaying it.
```

---

## What the finished folder looks like

After you pick databases, the tool asks which of two layouts you want. `-layout parts` or `-layout single` answers ahead of time. Without a terminal, such as in a scheduled job, it splits.

**Split for AI chats**, the default, is one flat folder with a few files, numbered in the order to read them. Each name says what the file holds, from the first collection or database in it to the last:

```
metabase-example-20261120-1925/
├── 00-START-HERE-guide.md                  what every file holds, and every question listed
├── 01-questions-finance-to-marketing.md    every dashboard and question, grouped by collection
├── 02-questions-operations-to-sales.md
├── 03-definitions.md                       snippets, segments, actions, and other shared definitions
├── 04-schema-shared-to-sales-db.md         the shape of every table in every database you picked
├── 05-schema-warehouse.md
└── 06-catalog.csv                          every question and dashboard as a spreadsheet row
```

The questions, definitions, and schema files split into parts of about 100,000 tokens each, which fits a standard chat with room to spare. A small Metabase fits in one part of each. To change the size, use `-max-tokens`: for example `-max-tokens 400000` for an assistant that reads more at once, or `-max-tokens 0` to never split. Parts break between collections and between schemas where they can.

**As few files as possible** puts everything in one Markdown file, for an assistant that reads a lot at once or when cost does not matter:

```
metabase-example-20261120-1925/
├── everything.md    the guide, then every dashboard and question, the shared definitions, and the schema
└── catalog.csv      every question and dashboard as a spreadsheet row
```

Nothing is split in this layout, and `-max-tokens` is ignored. With `-schema-format json`, the schema is a third file, `schema.json`.

The folder's name carries your Metabase's name and the time of the export, so two exports never mix.

**The guide** lists every file with its size in tokens, every database, a count of everything exported, and every question and dashboard, grouped by collection: its ID, name, type, database, the dashboards that show it, how many other things use it, whether its SQL was written by hand or translated from the visual editor, when it last changed and last ran, and, in the split layout, which numbered file holds it. It lists every shared definition the same way, and ends with what the export could and could not see. In the one-file layout, the guide opens `everything.md` and says what follows it. It also has a **Worth a Look** section:

- **Questions nothing uses.** Not on any dashboard, not built on, not linked, not a filter's source of values, not in a document, and with no alert. Never-run ones come first, then the longest idle. People may still open them directly, so check before deleting.
- **Shared definitions nothing uses.** Snippets, segments, and the like that no exported question or dashboard points at.
- **In the trash.** Archived items, by name, still waiting to be deleted or restored.
- **Questions on a different database from their collection.** A question that queries a different database from most of its collection was often filed in the wrong place or pointed at the wrong database.
- **Questions sharing SQL.** Questions whose SQL is the same apart from schema names and spacing, such as one template copied into a collection per study. The questions show that SQL once, and each copy points to it and names the schema it reads instead, which saves room and shows which questions to change together. SQL under 200 characters is always shown in full, since pointing elsewhere would save little.
- **Not exported.** Anything that could not be fetched, and why.

**A questions file** has one section per collection, and one entry per dashboard or question:

````markdown
## Our analytics > Finance

### [Q42] Revenue by region

- Kind: question, drawn as bar, written in SQL
- Collection: Our analytics > Finance
- Database: Sales DB
- Dates: created 2025-03-02, updated 2026-11-10, last run 2026-12-01
- Usage: average query time 1.2 s; 1 alert
- Status: verified
- Description: Monthly revenue by sales region, for the finance review
- Built on: [M17] Order base
- On dashboards: [D3] Sales overview
- Variables: {{region}} string/=, filters column public.customers.region

```sql
SELECT region, SUM(total) FROM {{#17}} [[WHERE {{region}}]] GROUP BY region
```

Result columns: region Text, sum Decimal
````

**A schema file** has one section per schema, and one short block per table: its primary key, its foreign keys, and its columns with their types.

````markdown
## Sales DB, Schema public

```text
orders  pk id
  fk customer_id > customers.id
  cols id int8, customer_id int8, total numeric, created_at timestamptz
```
````

A table with the same columns, types, and keys in two or more schemas, as happens when every study or client gets its own copy of the same database, is written once under **Shared Tables**, and each schema says which of its tables are there: by name when a group holds 10 or fewer of them, otherwise as a count. Tables that Metabase reports without a schema, as it does for its own Sample Database, are listed under `(no schema)`. A table that differs between schemas only where its notes name the schema still counts as the same.

A column note that appears on three or more tables, such as the generated "an integer identifier for the related study" that some databases put on every table with a study column, is written once under **Common Column Notes**, with `{table}` and `{schema}` standing in for the names, instead of in every table. When the schema fits in one file, they open it. When it splits, they get a file of their own, such as `04-schema-common-column-notes.md`, and every schema file says to read it alongside. Other column notes are one per line under their table.

To get the schema in the JSON layout of [sql-x-ray](https://github.com/hihipy/sql-x-ray) instead, add `-schema-format json`. Those files hold a JSON array with one document per schema, and are larger.

**The catalog** holds the guide's list of questions and dashboards as a spreadsheet, for Excel or a script, one row each. The columns are the database and its ID, the kind, the ID and label such as `Q42`, the name, the collection's ID and path, the display, whether the SQL was written by hand or translated, the question it shares SQL with, when it was created, last changed, last ran, and last used, its views and average query time where Metabase records them, its status, its dashboards, what else uses it, its alerts or subscriptions, whether anything uses it at all, its description, and the file that holds it. The IDs are there for a script that acts on the rows. Any value starting with `=`, `+`, `-`, `@`, a tab, or a carriage return gets a leading `'`, so Excel shows it as text instead of running it as a formula. Names come from whoever wrote them in Metabase, and a spreadsheet that runs them would be a way to attack whoever opens the file.

---

## All the options

| Option | What it does |
|---|---|
| `-url URL` | Your Metabase's address, instead of setting `METABASE_URL` |
| `-out PATH` | The export folder to write; defaults to a new, timestamped folder in `~/Downloads` |
| `-database LIST` | Use these databases, by name, number, or pattern, without asking |
| `-schema LIST` | Within the chosen databases, keep only the schemas that match |
| `-collection LIST` | Within the chosen databases, keep only the collections whose path matches |
| `-all` | Take every database without asking, which is also what happens with no terminal |
| `-plain` | Type your choice instead of using the interactive list |
| `-max-tokens N` | Split the questions and schema files at about this many tokens each, default `100000`; `0` never splits |
| `-layout parts` or `-layout single` | Split the export into numbered files, or put it in one Markdown file; skips the question |
| `-schema-format json` | Write the schema in sql-x-ray's JSON layout instead of the shorter text layout |
| `-no-descriptions` | Leave out descriptions, text cards, documents, and other notes people typed |
| `-include-personal` | Keep people's personal collections |
| `-include-hidden` | Keep tables and columns an admin hid in Metabase |
| `-include-audit` | Keep Metabase's own usage-analytics database |
| `-include-instance` | Write your Metabase's address into the files |
| `-row-counts` | Keep estimated row counts |
| `-no-compile` | Skip asking Metabase for the SQL behind visual-editor questions |
| `-ca-bundle FILE` | Trust your organization's own security certificate |
| `-workers N` | How many requests to send Metabase at once, default `4`. Lower it if your Metabase is small or busy |
| `-timeout DURATION` | How long to wait for each answer from Metabase, default `60s` |
| `-allow-http` | Allow a plain `http://` address, for a local test server only; your key would otherwise cross the network unencrypted |

Running `./metabase-omnibus -help` prints all of this in the terminal.

Headings and warnings are color-highlighted when you run it in a terminal. Setting `NO_COLOR` turns the highlighting off.

---

## How it talks to Metabase

Only through Metabase's own API, and only to read: databases and their tables and columns, collections, questions, dashboards, the shared definitions, and how many alerts and subscriptions point at each item. It never runs a query. [docs/api.md](docs/api.md) lists every call it makes and what it keeps from each, and maps what else the Metabase API can do and where it stops.

---

## When something goes wrong

**A hiccup is retried.** If Metabase is briefly busy or a connection drops, the tool waits and tries again, up to three more times, sooner or later as Metabase asks.

**A failure skips one thing, not the run.** If a question, dashboard, or database still cannot be fetched, for example because your key cannot open it, the tool skips it, keeps going, and says so at the end. The guide lists each skipped item with the reason. Nothing goes missing quietly.

**Ctrl+C stops it** at any time. Each run writes to its own new folder, and the guide is written last, so a folder without one is from a run that did not finish. In the one-file layout, the whole Markdown file is written last.

---

## Things it cannot do

**It sees what Metabase knows, not what the database knows.** Views look like ordinary tables, and there are no indexes, stored procedures, or detail about which columns can be empty. If you need those, run [sql-x-ray](https://github.com/hihipy/sql-x-ray) against the database directly.

**It sees only what your sign-in can see.** A collection or database your group cannot open is left out without a word, because the tool cannot know it exists.

**Visual-editor questions need permission to write SQL.** Translating them into SQL needs the same access as writing SQL by hand in that database. Without it, the file shows Metabase's own description of the question instead, which an assistant can still read.

**Single sign-on needs a workaround.** If your organization signs in only through single sign-on and you have no API key, the tool cannot sign in by itself. Borrowing your browser session works, as described under [Signing in](#signing-in), but an API key from an admin is simpler and safer.

---

## For developers

Written in Go. The interactive list is Charm's [huh](https://github.com/charmbracelet/huh), styled with [Lip Gloss](https://github.com/charmbracelet/lipgloss); everything else is the standard library. Dependencies are pinned by version and checksum in `go.sum`.

```
metabase-omnibus/
├── main.go                  commands, flags, sign-in, the database and layout questions
├── bundle.go                the two layouts, splitting into parts, shared tables, repeated SQL, and the Worth a Look checks
├── guide.go                 the guide and the catalog
└── internal/
    ├── metabase/client.go   API client: sign-in, certificates, retries, refuses redirects and plain http
    ├── schema/              database shape: sql-x-ray's JSON layout (schema.go) and the short text layout (text.go)
    ├── content/             collections (content.go), API types (api.go), fetching and links (fetch.go), file text (render.go),
    │                        chart and click settings (viz.go), shared definitions (library.go), what was seen (coverage.go)
    ├── ui/                  the huh lists, the typed fallbacks, color, progress bar
    └── fakemb/fakemb.go     a fake Metabase for the tests
```

```bash
go test ./...
```

The tests run against a fake Metabase built from Metabase's Sample Database, so no server or key is needed. The fake hides a marker string everywhere a real Metabase could hand back something private: value statistics, filter defaults, people's names, connection details, personal collections, and the key itself. A test fails if any marker shows up in any exported file, and the fake fails the run outright if the tool ever asks it to run a query. GitHub runs the same tests on Windows, macOS, and Linux for every change, checks the dependencies with [govulncheck](https://go.dev/doc/tutorial/govulncheck), and fuzzes the folder naming, the spreadsheet escaping, and the typed picker input with random input.

A second set of checks runs the tool against a real Metabase in Docker, the latest release and the long-term support release, on every change and every Monday. It sets the instance up from nothing, adds a question, a dashboard, and a snippet, exports, and fails if a password, key, person's name, or field value turns up in the files. To run it yourself against a throwaway Metabase:

```bash
docker run -d -p 3000:3000 --name mb-it metabase/metabase:latest
MB_IT_URL=http://localhost:3000 go test -tags integration -run Integration -v .
```

Every response from Metabase is read through a list of the fields the tool wants, so anything a future version of Metabase adds is dropped rather than passed along.

### Making a release

Tag a commit with a version and push the tag. This project uses dates for versions, year then month then release number, such as `2026.12.1`:

```bash
git tag 2026.12.1
git push origin 2026.12.1
```

GitHub then runs the tests, builds the program for Windows, macOS, and Linux, attests where each file came from, and publishes them with their fingerprints on the Releases page. `metabase-omnibus version` reports the tag it was built from.

---

## License

This project is licensed under [CC BY-NC-SA 4.0](https://creativecommons.org/licenses/by-nc-sa/4.0/).

- **Attribution.** Credit the original work.
- **NonCommercial.** No commercial use.
- **ShareAlike.** Derivatives must use the same license.
