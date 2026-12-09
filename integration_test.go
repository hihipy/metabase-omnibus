//go:build integration

// The integration test runs the whole export against a real Metabase, which
// the Integration workflow starts in Docker. It sets the instance up from
// scratch through the API: the first admin, a SQL question, a dashboard, a
// snippet, and an API key. Then it exports and checks the result.
//
// Run it locally against a throwaway Metabase, never one with real data:
//
//	docker run -d -p 3000:3000 --name mb-it metabase/metabase:latest
//	MB_IT_URL=http://localhost:3000 go test -tags integration -run Integration -v .
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"
)

const (
	itEmail    = "it-admin@example.com"
	itPassword = "Omnibus-IT-pass-7319"
	itSQL      = "SELECT STATE, COUNT(*) AS PEOPLE_COUNT FROM PEOPLE WHERE {{snippet: it_active_states}} GROUP BY STATE"
	itQuestion = "IT people by state"
	itDash     = "IT overview"
	itSnippet  = "it_active_states"
)

// itClient is the bare HTTP the setup needs. It is separate from the tool's
// client on purpose: the test should not trust the code it is testing to set
// up the instance.
type itClient struct {
	base    string
	session string
	t       *testing.T
}

func (c *itClient) call(method, path string, body any, out any) int {
	c.t.Helper()
	var r io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		r = bytes.NewReader(b)
	}
	req, _ := http.NewRequest(method, c.base+path, r)
	req.Header.Set("Content-Type", "application/json")
	if c.session != "" {
		req.Header.Set("X-Metabase-Session", c.session)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return 0
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	if out != nil && resp.StatusCode < 300 {
		if err := json.Unmarshal(raw, out); err != nil {
			c.t.Fatalf("%s %s: decoding %q: %v", method, path, raw, err)
		}
	}
	if resp.StatusCode >= 300 {
		c.t.Logf("%s %s: %d %s", method, path, resp.StatusCode, raw)
	}
	return resp.StatusCode
}

func (c *itClient) must(method, path string, body any, out any) {
	c.t.Helper()
	if code := c.call(method, path, body, out); code < 200 || code >= 300 {
		c.t.Fatalf("%s %s failed with %d", method, path, code)
	}
}

// until polls f every two seconds until it reports true or the time runs out.
func until(t *testing.T, what string, limit time.Duration, f func() bool) {
	t.Helper()
	deadline := time.Now().Add(limit)
	for !f() {
		if time.Now().After(deadline) {
			t.Fatalf("gave up waiting for %s after %s", what, limit)
		}
		time.Sleep(2 * time.Second)
	}
}

func TestIntegration(t *testing.T) {
	base := strings.TrimRight(os.Getenv("MB_IT_URL"), "/")
	if base == "" {
		t.Skip("MB_IT_URL is not set; see the comment at the top of this file")
	}
	c := &itClient{base: base, t: t}

	// Metabase answers 503 while it migrates its own database on first start.
	// The setup token appears in the public session properties once it is up.
	var props struct {
		SetupToken string `json:"setup-token"`
	}
	until(t, "Metabase to start", 5*time.Minute, func() bool {
		return c.call("GET", "/api/session/properties", nil, &props) == 200 && props.SetupToken != ""
	})

	var setup struct {
		ID string `json:"id"`
	}
	c.must("POST", "/api/setup", map[string]any{
		"token": props.SetupToken,
		"user": map[string]any{
			"email": itEmail, "first_name": "Ada", "last_name": "Canary", "password": itPassword,
		},
		"prefs": map[string]any{"site_name": "Omnibus IT"},
	}, &setup)
	c.session = setup.ID

	// The Sample Database is added at startup, sometimes just after setup.
	var dbID int
	until(t, "the Sample Database", 2*time.Minute, func() bool {
		var dbs struct {
			Data []struct {
				ID       int    `json:"id"`
				IsSample bool   `json:"is_sample"`
				Name     string `json:"name"`
			} `json:"data"`
		}
		if c.call("GET", "/api/database", nil, &dbs) != 200 {
			return false
		}
		for _, d := range dbs.Data {
			if d.IsSample || d.Name == "Sample Database" {
				dbID = d.ID
				return true
			}
		}
		return false
	})

	// Metabase lists the Sample Database before it has synced its tables, and
	// an export taken then has no schema to write. Wait for ORDERS to have
	// columns.
	until(t, "the Sample Database to sync", 3*time.Minute, func() bool {
		var meta struct {
			Tables []struct {
				Name   string            `json:"name"`
				Fields []json.RawMessage `json:"fields"`
			} `json:"tables"`
		}
		if c.call("GET", fmt.Sprintf("/api/database/%d/metadata", dbID), nil, &meta) != 200 {
			return false
		}
		for _, tb := range meta.Tables {
			if tb.Name == "ORDERS" && len(tb.Fields) > 0 {
				return true
			}
		}
		return false
	})

	// The export lists every snippet and what uses it, so the question
	// below uses this one.
	var snippet struct {
		ID int `json:"id"`
	}
	c.must("POST", "/api/native-query-snippet", map[string]any{
		"name": itSnippet, "content": "STATE IN ('FL', 'GA')",
	}, &snippet)
	tag := "snippet: " + itSnippet

	var card struct {
		ID int `json:"id"`
	}
	c.must("POST", "/api/card", map[string]any{
		"name":                   itQuestion,
		"display":                "table",
		"visualization_settings": map[string]any{},
		"dataset_query": map[string]any{
			"type": "native", "database": dbID,
			"native": map[string]any{
				"query": itSQL,
				"template-tags": map[string]any{tag: map[string]any{
					"id": "6f1e2a7c-0d3b-4e55-9a61-1c2d3e4f5a6b", "name": tag, "display-name": "Snippet",
					"type": "snippet", "snippet-name": itSnippet, "snippet-id": snippet.ID,
				}},
			},
		},
	}, &card)

	var dash struct {
		ID int `json:"id"`
	}
	c.must("POST", "/api/dashboard", map[string]any{"name": itDash}, &dash)
	c.must("PUT", fmt.Sprintf("/api/dashboard/%d", dash.ID), map[string]any{
		"dashcards": []map[string]any{{"id": -1, "card_id": card.ID, "row": 0, "col": 0, "size_x": 12, "size_y": 6}},
	}, nil)

	// The key goes in the Administrators group so the check covers everything
	// on the instance, rather than whatever a default group can see.
	var groups []struct {
		ID   int    `json:"id"`
		Name string `json:"name"`
	}
	c.must("GET", "/api/permissions/group", nil, &groups)
	adminGroup := 0
	for _, g := range groups {
		if g.Name == "Administrators" {
			adminGroup = g.ID
		}
	}
	if adminGroup == 0 {
		t.Fatalf("no Administrators group in %v", groups)
	}
	var key struct {
		Key string `json:"unmasked_key"`
	}
	c.must("POST", "/api/api-key", map[string]any{"name": "omnibus-it", "group_id": adminGroup}, &key)
	if key.Key == "" {
		t.Fatal("the API key came back empty")
	}

	// Whether the field values check below means anything depends on whether
	// Metabase has scanned them yet, so say which it is.
	var meta json.RawMessage
	c.must("GET", fmt.Sprintf("/api/database/%d/metadata?include_hidden=true", dbID), nil, &meta)
	scanned := bytes.Contains(meta, []byte("Doohickey"))
	t.Logf("Metabase serves PRODUCTS.CATEGORY values in metadata: %v", scanned)

	t.Setenv("METABASE_API_KEY", key.Key)
	t.Setenv("METABASE_SESSION", "")
	t.Setenv("METABASE_USERNAME", "")
	t.Setenv("METABASE_PASSWORD", "")
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	export := func(extra ...string) map[string]string {
		out := t.TempDir()
		args := append([]string{"-url", base, "-allow-http", "-all", "-layout", "parts", "-out", out}, extra...)
		if err := run(ctx, args, true, true); err != nil {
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
		t.Logf("exported %d files with %v", len(files), extra)
		return files
	}

	// The default export carries descriptions, which are free text: the
	// Sample Database's own notes name product categories such as Gizmo.
	// The checks for scanned values below therefore run on an export without
	// them; this one checks descriptions arrive and nothing secret does.
	for name, body := range export() {
		for _, secret := range []string{key.Key, itPassword, setup.ID, itEmail, "Canary"} {
			if strings.Contains(body, secret) {
				t.Errorf("default export: %s contains %q", name, secret)
			}
		}
		if strings.Contains(name, "-schema-") && !strings.Contains(body, "  about ") && !strings.Contains(body, "  notes\n") &&
			!strings.Contains(body, "## Common Column Notes") {
			t.Errorf("default export: %s carries no table or column descriptions", name)
		}
	}

	files := export("-no-descriptions")

	byEnd := func(suffix string) string {
		for name := range files {
			if strings.HasSuffix(name, suffix) {
				return name
			}
		}
		return ""
	}
	guide, catalog := byEnd("-guide.md"), byEnd("-catalog.csv")
	questions, schemaFile, definitions := "", "", ""
	for name := range files {
		switch {
		case strings.Contains(name, "-questions"):
			questions = name
		case strings.Contains(name, "-definitions"):
			definitions = name
		case strings.Contains(name, "-schema"):
			schemaFile = name
		}
	}
	if guide == "" || questions == "" || schemaFile == "" || catalog == "" {
		var names []string
		for name := range files {
			names = append(names, name)
		}
		sort.Strings(names)
		t.Fatalf("want a guide, a questions file, a schema file, and a catalog; wrote:\n%s", strings.Join(names, "\n"))
	}
	for name := range files {
		if strings.Contains(name, "/") {
			t.Errorf("%s is in a subfolder; the export should be flat", name)
		}
	}

	// Metabase reports the Sample Database's tables with no schema on some
	// versions and PUBLIC on others, so look for the tables, not the schema.
	for _, table := range []string{"ORDERS  pk ID", "PRODUCTS  pk ID"} {
		if !strings.Contains(files[schemaFile], table) {
			t.Errorf("the schema file is missing %q", table)
		}
	}

	q := files[questions]
	if !strings.Contains(q, fmt.Sprintf("### [Q%d] %s", card.ID, itQuestion)) || !strings.Contains(q, itSQL) {
		t.Errorf("the questions file does not carry question %d and its SQL:\n%s", card.ID, q)
	}
	if !strings.Contains(q, fmt.Sprintf("### [D%d] %s", dash.ID, itDash)) {
		t.Errorf("the questions file does not carry dashboard %d:\n%s", dash.ID, q)
	}
	if d := files[definitions]; !strings.Contains(d, "## SQL Snippets") || !strings.Contains(d, "] "+itSnippet) {
		t.Errorf("the definitions file does not list snippet %s", itSnippet)
	}
	if !strings.Contains(files[guide], fmt.Sprintf("| Q%d | %s |", card.ID, itQuestion)) {
		t.Errorf("the guide does not list question %d", card.ID)
	}

	// Nothing private leaves: no credentials, no creator, no field values or
	// fingerprints in the schema.
	for name, body := range files {
		for _, secret := range []string{key.Key, itPassword, setup.ID, itEmail, "Canary"} {
			if strings.Contains(body, secret) {
				t.Errorf("%s contains %q", name, secret)
			}
		}
		if strings.Contains(name, "-schema-") {
			for _, value := range []string{"Doohickey", "Gizmo", "fingerprint", "has_field_values"} {
				if strings.Contains(body, value) {
					t.Errorf("%s contains %q", name, value)
				}
			}
		}
	}
}
