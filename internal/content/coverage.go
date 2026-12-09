package content

// Coverage is how the export shows what it could not see. Two things are
// recorded on every run:
//
//   - Each endpoint the tool asked for, and what came back: how many items,
//     or that the endpoint is missing in this Metabase version, or that the
//     credentials may not read it.
//   - Each field Metabase sent that this tool does not know, by name only.
//     A field is known when the tool reads it or leaves it out on purpose
//     (the withheld lists below). A field in neither list is new: a Metabase
//     upgrade added it, or this tool has not caught up. Its value is never
//     written; only its name and how often it appeared.

import (
	"encoding/json"
	"errors"
	"sort"
	"sync"

	"github.com/hihipy/metabase-omnibus/internal/metabase"
)

// Coverage collects endpoint results and unknown fields during one export.
type Coverage struct {
	mu        sync.Mutex
	endpoints []Endpoint
	unknown   map[string]map[string]int // kind to field to count
	checked   map[string]int            // kind to objects checked
	notes     []string
}

// Endpoint is one API call and what it gave.
type Endpoint struct {
	Path, What, Result string
	OK                 bool
}

// UnknownField is a field Metabase sent that this tool does not know.
type UnknownField struct {
	Kind, Field string
	Count, Of   int
}

func newCoverage() *Coverage {
	return &Coverage{unknown: map[string]map[string]int{}, checked: map[string]int{}}
}

// Endpoints lists every endpoint asked for, in the order asked.
func (c *Coverage) Endpoints() []Endpoint {
	if c == nil {
		return nil
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]Endpoint(nil), c.endpoints...)
}

// Unknown lists unknown fields by kind, then field name.
func (c *Coverage) Unknown() []UnknownField {
	if c == nil {
		return nil
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	var out []UnknownField
	for kind, fields := range c.unknown {
		for f, n := range fields {
			out = append(out, UnknownField{kind, f, n, c.checked[kind]})
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Kind != out[j].Kind {
			return out[i].Kind < out[j].Kind
		}
		return out[i].Field < out[j].Field
	})
	return out
}

// Notes are details that could not be read on some items, such as a field
// whose type differs on this Metabase version.
func (c *Coverage) Notes() []string {
	if c == nil {
		return nil
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	out := append([]string(nil), c.notes...)
	sort.Strings(out)
	return out
}

func (c *Coverage) endpoint(path, what string, n int, err error) {
	e := Endpoint{Path: path, What: what, OK: err == nil}
	if err == nil {
		e.Result = plural(n, "item") + " read"
	} else {
		e.Result = explain(err)
	}
	c.mu.Lock()
	c.endpoints = append(c.endpoints, e)
	c.mu.Unlock()
}

func (c *Coverage) note(s string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !contains(c.notes, s) {
		c.notes = append(c.notes, s)
	}
}

// explain turns an API error into a short reason for the guide.
func explain(err error) string {
	var h *metabase.HTTPError
	if errors.As(err, &h) {
		switch h.Status {
		case 404:
			return "not in this Metabase version"
		case 403:
			return "these credentials may not read it"
		case 401:
			return "not signed in"
		case 400:
			return "Metabase refused the request (400)"
		}
	}
	return err.Error()
}

// missing reports whether an error means the endpoint does not exist here.
func missing(err error) bool {
	var h *metabase.HTTPError
	return errors.As(err, &h) && h.Status == 404
}

// observe checks one object's top-level fields against what the tool knows,
// then the nested objects it reads.
func (c *Coverage) observe(kind string, raw json.RawMessage) {
	var obj map[string]json.RawMessage
	if json.Unmarshal(raw, &obj) != nil {
		return
	}
	known := knownFields[kind]
	c.mu.Lock()
	c.checked[kind]++
	for f := range obj {
		if !known[f] {
			if c.unknown[kind] == nil {
				c.unknown[kind] = map[string]int{}
			}
			c.unknown[kind][f]++
		}
	}
	c.mu.Unlock()
	for field, sub := range nestedKinds[kind] {
		for _, el := range rawList(obj[field]) {
			c.observe(sub, el)
		}
	}
}

// nestedKinds names the lists inside an object that are checked too.
var nestedKinds = map[string]map[string]string{
	"card":      {"parameters": "parameter"},
	"dashboard": {"dashcards": "dashcard", "ordered_cards": "dashcard", "parameters": "parameter"},
	"timeline":  {"events": "timeline event"},
}

// ---------------------------------------------------------------- known fields

// Fields left out on purpose everywhere: people, permissions for the signed-in
// user, internal IDs, and nested copies of objects exported on their own.
var withheldEverywhere = []string{
	"creator", "creator_id", "made_public_by_id", "updated_by_id", "last_used_by_id",
	"can_write", "can_delete", "can_restore", "can_manage_db", "can_run_adhoc_query",
	"entity_id", "last-edit-info", "initially_published_at", "archived_directly",
	"archive_operation_id", "metabase_version", "collection", "embedding_params",
	"embedding_type", "is_remote_synced", "owner", "owner_email", "owner_user_id",
}

// Read fields are used in the export. Withheld fields are known and left out:
// the reason is in docs/api.md.
var (
	readFields = map[string][]string{
		"card": {"id", "name", "description", "type", "dataset", "display", "collection_id", "database_id",
			"created_at", "updated_at", "archived", "dataset_query", "result_metadata", "visualization_settings",
			"cache_ttl", "collection_position", "public_uuid", "enable_embedding", "last_query_start", "last_used_at",
			"average_query_time", "view_count", "moderation_reviews", "dashboard_id", "dashboard_count",
			"parameters", "query_type", "document_id"},
		"dashboard": {"id", "name", "description", "collection_id", "archived", "parameters", "tabs", "dashcards",
			"ordered_cards", "created_at", "updated_at", "auto_apply_filters", "cache_ttl", "caveats",
			"points_of_interest", "collection_position", "public_uuid", "enable_embedding", "width", "view_count",
			"last_viewed_at", "last_used_at", "moderation_reviews"},
		"dashcard": {"card_id", "dashboard_tab_id", "row", "col", "size_x", "size_y", "parameter_mappings",
			"visualization_settings", "series", "action_id", "inline_parameters"},
		"parameter": {"id", "name", "slug", "type", "required", "values_source_type", "values_source_config",
			"filteringParameters"},
		"collection": {"id", "name", "location", "personal_owner_id", "archived", "description", "authority_level",
			"type", "namespace"},
		"snippet":        {"id", "name", "description", "content", "collection_id", "archived"},
		"segment":        definitionFields,
		"metric":         definitionFields,
		"measure":        definitionFields,
		"timeline":       {"id", "name", "description", "collection_id", "archived", "default", "events"},
		"timeline event": {"id", "name", "description", "timestamp", "time_matters", "archived"},
		"action": {"id", "name", "description", "type", "kind", "model_id", "database_id", "dataset_query",
			"archived", "public_uuid", "parameters"},
		"document":        {"id", "name", "collection_id", "archived", "document", "cards", "updated_at"},
		"transform":       {"id", "name", "description", "source", "target", "run_trigger", "updated_at"},
		"glossary":        {"id", "term", "definition"},
		"persisted model": {"card_id", "state", "active", "schema_name", "table_name", "refresh_end"},
	}
	definitionFields = []string{"id", "name", "description", "table_id", "definition", "definition_description",
		"how_is_this_calculated", "caveats", "points_of_interest", "archived", "created_at", "updated_at"}

	withheldFields = map[string][]string{
		// table_id: the SQL names the table. parameter_mappings: a card's own
		// mappings repeat its dashboards'. collection_preview, dashboard,
		// dashboard_tab_id, size, source_card_id: layout or covered by Built on.
		"card": {"table_id", "parameter_mappings", "collection_preview", "dashboard", "dashboard_tab_id",
			"size", "source_card_id", "card_schema", "is_write", "based_on_upload", "persisted",
			"parameter_usage_count", "result_metadata_hash", "can_manage_db", "collection_id_hash"},
		// param_values, param_fields, last_used_param_values: real data values.
		"dashboard": {"param_values", "param_fields", "last_used_param_values", "collection_authority_level",
			"position", "show_in_getting_started", "dashboard_load_id"},
		// card, action: copies of objects exported on their own.
		"dashcard": {"id", "card", "action", "dashboard_id", "created_at", "updated_at",
			"collection_authority_level"},
		// default, values, value: can be real data.
		"parameter": {"default", "values", "value", "options", "sectionId", "isMultiSelect", "temporal_units",
			"values_query_type", "target", "card_id", "display-name", "required_default"},
		"collection": {"is_personal", "slug", "created_at", "effective_location", "effective_ancestors",
			"can_delete", "is_sample", "parent_id", "here", "below", "children", "personal_owner"},
		"snippet":  {"created_at", "updated_at", "template_tags"},
		"segment":  {"show_in_getting_started", "table", "query_description"},
		"metric":   {"show_in_getting_started", "table", "query_description", "database_id"},
		"measure":  {"table", "query_description"},
		"timeline": {"icon", "created_at", "updated_at"},
		// question_id: the event's source question; source: how it was made.
		"timeline event": {"icon", "timeline_id", "created_at", "updated_at", "source", "question_id", "timezone"},
		// template, response_handle, error_handle: an HTTP action's request,
		// which can hold a token.
		"action": {"template", "response_handle", "error_handle", "visualization_settings", "parameter_mappings",
			"created_at", "updated_at", "model", "database_enabled_actions"},
		"document": {"created_at", "collection_position", "view_count", "last_viewed_at"},
		// last_run: run history; table: the target table's metadata.
		"transform": {"created_at", "tag_ids", "last_run", "table", "source_type", "collection_id"},
		"glossary":  {"created_at", "updated_at"},
		// error: a database error message can echo data.
		"persisted model": {"id", "database_id", "database_name", "card_name", "collection_id", "collection_name",
			"collection_slug", "columns", "error", "refresh_begin", "next-fire-time", "query_hash",
			"definition", "creator", "creator_id"},
	}

	knownFields = func() map[string]map[string]bool {
		out := map[string]map[string]bool{}
		for kind, fields := range readFields {
			set := map[string]bool{}
			for _, list := range [][]string{fields, withheldFields[kind], withheldEverywhere} {
				for _, f := range list {
					set[f] = true
				}
			}
			out[kind] = set
		}
		return out
	}()
)

// KnownFields lists the fields of one kind, read or withheld, for the docs.
func KnownFields(kind string) (read, withheld []string) {
	read = append(read, readFields[kind]...)
	withheld = append(withheld, withheldFields[kind]...)
	sort.Strings(read)
	sort.Strings(withheld)
	return
}
