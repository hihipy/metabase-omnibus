package content

// Visualization settings are free-form JSON whose keys change between
// Metabase versions and chart types, so they are read key by key: a key with
// an unexpected shape is skipped, and the rest still count.
//
// Only what says how items connect or what a reader sees is kept: links a
// click opens, link cards, renamed columns, the chart's axes, and text cards.
// A URL is never written: it can carry a token or an internal host.

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"
)

// link is where a click or a link card leads.
type link struct {
	Model  string // dashboard, question, url, crossfilter, action, or another Metabase name
	ID     int
	Column string // the column clicked, when the click is set per column
}

type vizInfo struct {
	Text           *string // text and heading cards
	Title          string  // card.title: a dashboard card's own title
	VirtualDisplay string  // text, heading, link, iframe, action, placeholder
	Clicks         []link
	LinkTo         *link // a link card's target
	Renames        []string
	Dims, Metrics  []string
}

func parseViz(raw json.RawMessage) vizInfo {
	var v vizInfo
	var m map[string]json.RawMessage
	if json.Unmarshal(raw, &m) != nil {
		return v
	}
	var s string
	if json.Unmarshal(m["text"], &s) == nil {
		v.Text = &s
	}
	json.Unmarshal(m["card.title"], &v.Title)
	var vc struct {
		Display string `json:"display"`
	}
	if json.Unmarshal(m["virtual_card"], &vc) == nil {
		v.VirtualDisplay = vc.Display
	}
	if l, ok := parseClick(m["click_behavior"]); ok {
		v.Clicks = append(v.Clicks, l)
	}
	var cols map[string]json.RawMessage
	if json.Unmarshal(m["column_settings"], &cols) == nil {
		keys := make([]string, 0, len(cols))
		for k := range cols {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			var cs map[string]json.RawMessage
			if json.Unmarshal(cols[k], &cs) != nil {
				continue
			}
			name := columnName(k)
			var title string
			if json.Unmarshal(cs["column_title"], &title) == nil && title != "" && title != name {
				v.Renames = append(v.Renames, fmt.Sprintf("%s as %q", name, title))
			}
			if l, ok := parseClick(cs["click_behavior"]); ok {
				l.Column = name
				v.Clicks = append(v.Clicks, l)
			}
		}
	}
	json.Unmarshal(m["graph.dimensions"], &v.Dims)
	json.Unmarshal(m["graph.metrics"], &v.Metrics)
	var lk struct {
		Entity *struct {
			ID    int    `json:"id"`
			Model string `json:"model"`
		} `json:"entity"`
		URL string `json:"url"`
	}
	if json.Unmarshal(m["link"], &lk) == nil {
		switch {
		case lk.Entity != nil:
			v.LinkTo = &link{Model: lk.Entity.Model, ID: lk.Entity.ID}
		case lk.URL != "":
			v.LinkTo = &link{Model: "url"}
		}
	}
	return v
}

// parseClick reads a click behavior. Only links and cross-filters say
// something about how items connect; menus and actions are noted by type.
func parseClick(raw json.RawMessage) (link, bool) {
	var cb struct {
		Type     string `json:"type"`
		LinkType string `json:"linkType"`
		TargetID *int   `json:"targetId"`
	}
	if len(raw) == 0 || json.Unmarshal(raw, &cb) != nil {
		return link{}, false
	}
	switch cb.Type {
	case "link":
		return link{Model: cb.LinkType, ID: intOr(cb.TargetID)}, cb.LinkType != ""
	case "crossfilter":
		return link{Model: "crossfilter"}, true
	case "action":
		return link{Model: "action"}, true
	}
	return link{}, false
}

// columnName turns a column_settings key, such as ["name","STATE"] or
// ["ref",["field",12,null]], into something a reader can follow.
func columnName(key string) string {
	var parts []json.RawMessage
	if json.Unmarshal([]byte(key), &parts) != nil || len(parts) < 2 {
		return key
	}
	var kind, name string
	json.Unmarshal(parts[0], &kind)
	if kind == "name" && json.Unmarshal(parts[1], &name) == nil {
		return name
	}
	return compactJSON(parts[1])
}

// describe says where a link leads, by label and name where it can.
func (cat *Catalog) describe(l link) string {
	switch l.Model {
	case "dashboard":
		return "opens " + cat.dashRef(l.ID)
	case "question", "card", "dataset", "model", "metric":
		return "opens " + cat.cardRef(l.ID)
	case "url":
		return "opens a web address (not written)"
	case "crossfilter":
		return "filters this dashboard"
	case "action":
		return "runs an action"
	case "page", "collection", "table", "document":
		return fmt.Sprintf("opens %s %d", l.Model, l.ID)
	}
	return "opens " + l.Model
}

func (v vizInfo) chart() string {
	var parts []string
	if len(v.Dims) > 0 {
		parts = append(parts, "by "+strings.Join(v.Dims, ", "))
	}
	if len(v.Metrics) > 0 {
		parts = append(parts, "showing "+strings.Join(v.Metrics, ", "))
	}
	return strings.Join(parts, "; ")
}
