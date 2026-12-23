package content

// API response types. Each is an allowlist: a field Metabase sends that is
// not named here is dropped when the response is decoded, so nothing new
// reaches an export by accident. coverage.go checks every response against
// the fields this tool knows, read or withheld, and names any it does not
// recognize in the guide, so a field the tool misses is visible instead of
// silently dropped.
//
// The core types decode as before. The fields added for usage, status, and
// links decode separately (the *Extra types), so a field whose type differs
// on some Metabase version costs that detail, not the whole item.

import (
	"encoding/json"
	"fmt"
	"strings"
)

// ---------------------------------------------------------------- core

type apiCollection struct {
	ID              json.RawMessage `json:"id"` // the root collection's ID is the string "root"
	Name            string          `json:"name"`
	Location        string          `json:"location"`
	PersonalOwnerID *int            `json:"personal_owner_id"`
	Archived        bool            `json:"archived"`
	Description     *string         `json:"description"`
	AuthorityLevel  *string         `json:"authority_level"`
	Type            *string         `json:"type"`
	Namespace       *string         `json:"namespace"`
}

type apiListItem struct {
	ID           int    `json:"id"`
	Name         string `json:"name"`
	Type         string `json:"type"`
	Dataset      bool   `json:"dataset"`
	Model        string `json:"model"` // only in /api/search results
	CollectionID *int   `json:"collection_id"`
	DatabaseID   *int   `json:"database_id"`
	Collection   *struct {
		ID json.RawMessage `json:"id"`
	} `json:"collection"` // /api/search nests it
	Archived bool `json:"archived"`
}

type apiCard struct {
	ID             int             `json:"id"`
	Name           string          `json:"name"`
	Description    *string         `json:"description"`
	Type           string          `json:"type"`
	Dataset        bool            `json:"dataset"` // older versions mark models this way
	Display        string          `json:"display"`
	CollectionID   *int            `json:"collection_id"`
	DatabaseID     *int            `json:"database_id"`
	UpdatedAt      string          `json:"updated_at"`
	Archived       bool            `json:"archived"`
	DatasetQuery   json.RawMessage `json:"dataset_query"`
	ResultMetadata []struct {
		Name     string `json:"name"`
		BaseType string `json:"base_type"`
	} `json:"result_metadata"`
}

// apiCardExtra is the rest of a card: dates, usage, status, and settings.
type apiCardExtra struct {
	CreatedAt          string          `json:"created_at"`
	LastQueryStart     *string         `json:"last_query_start"`
	LastUsedAt         *string         `json:"last_used_at"`
	AverageQueryTime   *float64        `json:"average_query_time"`
	ViewCount          *int            `json:"view_count"`
	DashboardCount     *int            `json:"dashboard_count"` // counts dashboards this export may not hold
	CollectionPosition *int            `json:"collection_position"`
	CacheTTL           *int            `json:"cache_ttl"`
	PublicUUID         *string         `json:"public_uuid"` // only whether it is set is kept
	EnableEmbedding    bool            `json:"enable_embedding"`
	DashboardID        *int            `json:"dashboard_id"` // a question saved inside a dashboard
	DocumentID         *int            `json:"document_id"`
	ModerationReviews  []apiReview     `json:"moderation_reviews"`
	Parameters         []apiParam      `json:"parameters"`
	Viz                json.RawMessage `json:"visualization_settings"`
}

type apiReview struct {
	Status     *string `json:"status"`
	MostRecent bool    `json:"most_recent"`
}

// apiParam is a filter on a dashboard or card. Its default and any fixed list
// of values are left out: either can be real data, such as an ID.
type apiParam struct {
	ID                 string   `json:"id"`
	Name               string   `json:"name"`
	Slug               string   `json:"slug"`
	Type               string   `json:"type"`
	Required           bool     `json:"required"`
	ValuesSourceType   *string  `json:"values_source_type"`
	FilteringParams    []string `json:"filteringParameters"`
	ValuesSourceConfig *struct {
		CardID *int `json:"card_id"`
	} `json:"values_source_config"`
}

type apiTag struct {
	Name        string          `json:"name"`
	DisplayName string          `json:"display-name"`
	Type        string          `json:"type"`
	CardID      *int            `json:"card-id"`
	SnippetName string          `json:"snippet-name"`
	WidgetType  string          `json:"widget-type"`
	Required    bool            `json:"required"`
	Dimension   json.RawMessage `json:"dimension"`
	FieldID     *int            `json:"field-id"` // replaces dimension from Metabase 0.66
}

// apiTags holds a query's template tags by name. The classic query shape
// sends them as a map; MBQL 5, the only shape Metabase 0.66 returns, sends a list.
type apiTags map[string]apiTag

func (t *apiTags) UnmarshalJSON(b []byte) error {
	byName := map[string]apiTag{}
	if len(b) > 0 && b[0] == '[' {
		var list []apiTag
		if err := json.Unmarshal(b, &list); err != nil {
			return err
		}
		for _, tag := range list {
			byName[tag.Name] = tag
		}
	} else if err := json.Unmarshal(b, &byName); err != nil {
		return err
	}
	// Keep one form for the column a filter points at, so the rest of the
	// export reads the same whichever version answered.
	for name, tag := range byName {
		if tag.FieldID != nil && len(tag.Dimension) == 0 {
			tag.Dimension = json.RawMessage(fmt.Sprintf(`["field",%d,null]`, *tag.FieldID))
			byName[name] = tag
		}
	}
	*t = byName
	return nil
}

type apiNative struct {
	Query        string  `json:"query"`
	TemplateTags apiTags `json:"template-tags"`
}

type apiQuery struct {
	Type     string            `json:"type"`
	Database int               `json:"database"`
	Native   *apiNative        `json:"native"`
	Stages   []json.RawMessage `json:"stages"` // MBQL 5, Metabase 0.57 and later
}

type apiStage struct {
	LibType      string  `json:"lib/type"`
	Native       string  `json:"native"`
	TemplateTags apiTags `json:"template-tags"`
}

type apiDashboard struct {
	ID           int     `json:"id"`
	Name         string  `json:"name"`
	Description  *string `json:"description"`
	CollectionID *int    `json:"collection_id"`
	Archived     bool    `json:"archived"`
	Parameters   []struct {
		ID   string `json:"id"`
		Name string `json:"name"`
		Slug string `json:"slug"`
		Type string `json:"type"`
	} `json:"parameters"`
	Tabs []struct {
		ID   int    `json:"id"`
		Name string `json:"name"`
	} `json:"tabs"`
	Dashcards    []apiDashcard `json:"dashcards"`
	OrderedCards []apiDashcard `json:"ordered_cards"` // older versions
}

type apiDashcard struct {
	CardID            *int `json:"card_id"`
	TabID             *int `json:"dashboard_tab_id"`
	Row               int  `json:"row"`
	Col               int  `json:"col"`
	SizeX             int  `json:"size_x"`
	SizeY             int  `json:"size_y"`
	ParameterMappings []struct {
		ParameterID string          `json:"parameter_id"`
		Target      json.RawMessage `json:"target"`
	} `json:"parameter_mappings"`
	Viz struct {
		Text        *string `json:"text"`
		CardTitle   string  `json:"card.title"`
		VirtualCard *struct {
			Display string `json:"display"`
		} `json:"virtual_card"`
	} `json:"visualization_settings"`
}

// apiDashboardExtra is the rest of a dashboard.
type apiDashboardExtra struct {
	CreatedAt          string             `json:"created_at"`
	UpdatedAt          string             `json:"updated_at"`
	LastViewedAt       *string            `json:"last_viewed_at"`
	LastUsedAt         *string            `json:"last_used_at"`
	ViewCount          *int               `json:"view_count"`
	AutoApplyFilters   *bool              `json:"auto_apply_filters"`
	CacheTTL           *int               `json:"cache_ttl"`
	Caveats            *string            `json:"caveats"`
	PointsOfInterest   *string            `json:"points_of_interest"`
	CollectionPosition *int               `json:"collection_position"`
	PublicUUID         *string            `json:"public_uuid"`
	EnableEmbedding    bool               `json:"enable_embedding"`
	Width              string             `json:"width"`
	ModerationReviews  []apiReview        `json:"moderation_reviews"`
	Parameters         []apiParam         `json:"parameters"`
	Dashcards          []apiDashcardExtra `json:"dashcards"`
	OrderedCards       []apiDashcardExtra `json:"ordered_cards"`
}

// apiDashcardExtra is the rest of a dashboard card: the questions combined
// into its chart, an action button, and its raw settings for links.
type apiDashcardExtra struct {
	Series []struct {
		ID   int    `json:"id"`
		Name string `json:"name"`
	} `json:"series"`
	ActionID         *int            `json:"action_id"`
	InlineParameters []string        `json:"inline_parameters"`
	Viz              json.RawMessage `json:"visualization_settings"`
}

type apiSnippet struct {
	ID           int     `json:"id"`
	Name         string  `json:"name"`
	Description  *string `json:"description"`
	Content      string  `json:"content"`
	CollectionID *int    `json:"collection_id"`
	Archived     bool    `json:"archived"`
}

// ---------------------------------------------------------------- library

// apiDefinition is a segment, a legacy metric, or a measure: a saved filter
// or calculation on one table.
type apiDefinition struct {
	ID                    int             `json:"id"`
	Name                  string          `json:"name"`
	Description           *string         `json:"description"`
	TableID               *int            `json:"table_id"`
	Definition            json.RawMessage `json:"definition"`
	DefinitionDescription *string         `json:"definition_description"` // Metabase's own wording
	HowCalculated         *string         `json:"how_is_this_calculated"`
	Caveats               *string         `json:"caveats"`
	PointsOfInterest      *string         `json:"points_of_interest"`
	Archived              bool            `json:"archived"`
	CreatedAt             string          `json:"created_at"`
	UpdatedAt             string          `json:"updated_at"`
	DatasetQuery          json.RawMessage `json:"dataset_query"` // set when /api/metric lists cards instead
}

type apiTimeline struct {
	ID           int     `json:"id"`
	Name         string  `json:"name"`
	Description  *string `json:"description"`
	CollectionID *int    `json:"collection_id"`
	Archived     bool    `json:"archived"`
	Default      bool    `json:"default"`
	Events       []struct {
		ID          int     `json:"id"`
		Name        string  `json:"name"`
		Description *string `json:"description"`
		Timestamp   string  `json:"timestamp"`
		TimeMatters bool    `json:"time_matters"`
		Archived    bool    `json:"archived"`
	} `json:"events"`
}

// apiAction is a model action. An HTTP action's template is left out: it can
// hold a URL with a token in it.
type apiAction struct {
	ID           int             `json:"id"`
	Name         string          `json:"name"`
	Description  *string         `json:"description"`
	Type         string          `json:"type"` // query, implicit, or http
	Kind         string          `json:"kind"` // for implicit actions: row/create, row/update...
	ModelID      *int            `json:"model_id"`
	DatabaseID   *int            `json:"database_id"`
	DatasetQuery json.RawMessage `json:"dataset_query"`
	Archived     bool            `json:"archived"`
	PublicUUID   *string         `json:"public_uuid"`
	Parameters   []struct {
		ID   string `json:"id"`
		Slug string `json:"slug"`
		Type string `json:"type"`
	} `json:"parameters"`
}

type apiDocument struct {
	ID           int             `json:"id"`
	Name         string          `json:"name"`
	CollectionID *int            `json:"collection_id"`
	Archived     bool            `json:"archived"`
	Document     json.RawMessage `json:"document"`
	Cards        json.RawMessage `json:"cards"`
	UpdatedAt    string          `json:"updated_at"`
}

type apiTransform struct {
	ID          int     `json:"id"`
	Name        string  `json:"name"`
	Description *string `json:"description"`
	Source      struct {
		Type  string          `json:"type"`
		Query json.RawMessage `json:"query"`
		Body  string          `json:"body"` // a Python transform's code
	} `json:"source"`
	Target struct {
		Type     string `json:"type"`
		Schema   string `json:"schema"`
		Name     string `json:"name"`
		Database *int   `json:"database"`
	} `json:"target"`
	RunTrigger string `json:"run_trigger"`
	UpdatedAt  string `json:"updated_at"`
}

type apiGlossary struct {
	ID         int    `json:"id"`
	Term       string `json:"term"`
	Definition string `json:"definition"`
}

type apiPersisted struct {
	CardID     int    `json:"card_id"`
	State      string `json:"state"`
	Active     bool   `json:"active"`
	SchemaName string `json:"schema_name"`
	TableName  string `json:"table_name"`
	RefreshEnd string `json:"refresh_end"`
}

type apiModelIndex struct {
	ID       int             `json:"id"`
	State    string          `json:"state"`
	ValueRef json.RawMessage `json:"value_ref"`
}

// ---------------------------------------------------------------- usage

// apiPulse is a dashboard subscription (or, before Metabase 0.39, an alert).
// Only what it points at and its channel types are kept, never recipients.
type apiPulse struct {
	DashboardID *int `json:"dashboard_id"`
	Archived    bool `json:"archived"`
	Cards       []struct {
		ID int `json:"id"`
	} `json:"cards"`
	Channels []struct {
		ChannelType string `json:"channel_type"`
		Enabled     bool   `json:"enabled"`
	} `json:"channels"`
}

type apiAlert struct {
	Archived bool `json:"archived"`
	Card     struct {
		ID int `json:"id"`
	} `json:"card"`
	Channels []struct {
		ChannelType string `json:"channel_type"`
		Enabled     bool   `json:"enabled"`
	} `json:"channels"`
}

// apiNotification is Metabase 0.54's single list of alerts and subscriptions.
type apiNotification struct {
	PayloadType string `json:"payload_type"`
	Active      *bool  `json:"active"`
	Archived    bool   `json:"archived"`
	Payload     struct {
		CardID      *int `json:"card_id"`
		DashboardID *int `json:"dashboard_id"`
	} `json:"payload"`
	PayloadID *int `json:"payload_id"`
	Handlers  []struct {
		ChannelType string `json:"channel_type"`
	} `json:"handlers"`
}

// ---------------------------------------------------------------- helpers

func decodeList[T any](raw json.RawMessage) ([]T, error) {
	s := strings.TrimSpace(string(raw))
	if strings.HasPrefix(s, "{") {
		var wrapped struct {
			Data []T `json:"data"`
		}
		err := json.Unmarshal(raw, &wrapped)
		return wrapped.Data, err
	}
	var list []T
	err := json.Unmarshal(raw, &list)
	return list, err
}

// rawList splits a list response into its elements, wrapped or not, so each
// can be checked for unknown fields.
func rawList(raw json.RawMessage) []json.RawMessage {
	list, _ := decodeList[json.RawMessage](raw)
	return list
}

func intID(raw json.RawMessage) (int, bool) {
	var n int
	if json.Unmarshal(raw, &n) == nil {
		return n, true
	}
	return 0, false
}

func intOr(p *int) int {
	if p == nil {
		return 0
	}
	return *p
}

func strOr(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}

// compactJSON writes JSON on one line, leaving <, >, and & as they are
// rather than escaping them for HTML.
func compactJSON(raw []byte) string {
	var v any
	if json.Unmarshal(raw, &v) != nil {
		return string(raw)
	}
	var b strings.Builder
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	enc.Encode(v)
	return strings.TrimSuffix(b.String(), "\n")
}

// day keeps the date of a Metabase timestamp: 2026-11-10T12:00:00Z gives 2026-11-10.
func day(ts string) string {
	if len(ts) >= 10 {
		return ts[:10]
	}
	return ""
}

func verified(reviews []apiReview) bool {
	for _, r := range reviews {
		if r.MostRecent && strOr(r.Status) == "verified" {
			return true
		}
	}
	return false
}
