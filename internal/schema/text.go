package schema

import (
	"fmt"
	"strings"
)

// The text layout: one block per table, built to cost few tokens and to read
// the same in every schema, so identical tables can be written once.
//
//	ORDERS  pk ID  rows ~18760
//	  fk USER_ID > PEOPLE.ID
//	  cols ID BIGINT, USER_ID INTEGER, TOTAL DOUBLE PRECISION
//
// A foreign key into the table's own schema names only the table, and only
// names the target column when it differs from the source column.

// TextFormatNote explains the text layout to a reader seeing it for the first time.
const TextFormatNote = "Each table is a block: its name, then pk (primary key), rows (an estimate, when included), " +
	"and \"hidden in Metabase\" when an admin hid it. Under it, fk lists foreign keys as column > table, " +
	"naming the target column only when it differs and the target schema only when it is another one. " +
	"cols lists columns in database order as name and type, marked (hidden) when an admin hid them."

// TableText renders one table as a text block. own is the table's schema,
// which foreign keys into the same schema leave out.
func TableText(t Table, own string) string {
	var b strings.Builder
	b.WriteString(quoteName(t.Name))
	if t.PrimaryKey != nil {
		b.WriteString("  pk " + joinNames(t.PrimaryKey.Columns))
	}
	if t.RowCountEstimate != nil {
		fmt.Fprintf(&b, "  rows ~%d", *t.RowCountEstimate)
	}
	if t.Hidden {
		b.WriteString("  hidden in Metabase")
	}
	b.WriteString("\n")
	if t.Description != "" {
		b.WriteString("  about " + oneLine(t.Description) + "\n")
	}
	if len(t.ForeignKeys) > 0 {
		var fks []string
		for _, fk := range t.ForeignKeys {
			to := quoteName(fk.ToTable)
			if fk.ToSchema != own {
				to = quoteName(fk.ToSchema) + "." + to
			}
			if !sameNames(fk.FromColumns, fk.ToColumns) {
				to += "." + joinNames(fk.ToColumns)
			}
			fks = append(fks, joinNames(fk.FromColumns)+" > "+to)
		}
		b.WriteString("  fk " + strings.Join(fks, ", ") + "\n")
	}
	var cols, notes []string
	for _, c := range t.Columns {
		col := quoteName(c.Name) + " " + c.DataType
		if c.Hidden {
			col += " (hidden)"
		}
		cols = append(cols, col)
		if c.Description != "" {
			notes = append(notes, quoteName(c.Name)+": "+oneLine(c.Description))
		}
	}
	b.WriteString("  cols " + strings.Join(cols, ", ") + "\n")
	if len(notes) > 0 {
		b.WriteString("  notes " + strings.Join(notes, "; ") + "\n")
	}
	return b.String()
}

// quoteName wraps a name in double quotes when a space, comma, or quote in it
// would make the line ambiguous.
func quoteName(s string) string {
	if s == "" || strings.ContainsAny(s, " ,\">.\t") {
		return `"` + strings.ReplaceAll(s, `"`, `""`) + `"`
	}
	return s
}

func joinNames(names []string) string {
	q := make([]string, len(names))
	for i, n := range names {
		q[i] = quoteName(n)
	}
	return strings.Join(q, "+")
}

func sameNames(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func oneLine(s string) string { return strings.Join(strings.Fields(s), " ") }
