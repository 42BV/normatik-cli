package render

import (
	"encoding/json"
	"fmt"
	"text/tabwriter"
)

// SpaceAccess renders a SpaceAccessResult in table mode: the default access, then the
// Administrators and Access sections, each one table of users and groups. The generic Raw
// printer would drop the four grant arrays as nested values, leaving only defaultAccess.
// A section without users and groups prints "None", like a section of workflow-roles get.
// JSON mode dumps the body verbatim and --fields keeps the raw field names, so the
// machine-readable contract is unchanged.
// An AssetSchemaAccessResult has the same five fields and is shown the same way.
func (p *Printer) SpaceAccess(body []byte) {
	if p.Mode == JSON {
		p.rawDump(body)
		return
	}
	if len(p.Fields) > 0 {
		p.Raw(body)
		return
	}
	var m map[string]any
	if json.Unmarshal(body, &m) != nil {
		fmt.Fprintln(p.Out, terminalLine(string(body)))
		return
	}
	fmt.Fprintf(p.Out, "Default access  %s\n", cell(m["defaultAccess"]))

	fmt.Fprintln(p.Out, "\nAdministrators")
	p.grantTable(false, append(
		grantRows("user", garr(m, "administratorUsers"), "displayName", false),
		grantRows("group", garr(m, "administratorGroups"), "groupName", false)...))

	fmt.Fprintln(p.Out, "\nAccess")
	p.grantTable(true, append(
		grantRows("user", garr(m, "users"), "displayName", true),
		grantRows("group", garr(m, "groups"), "groupName", true)...))
}

// grantRows flattens one grant list into tab-separated rows: type, id, name and, for
// the Access section, the access level. The id key is userId or groupId by type.
func grantRows(kind string, items []any, nameKey string, withLevel bool) []string {
	var rows []string
	for _, it := range items {
		g, ok := it.(map[string]any)
		if !ok {
			continue
		}
		row := fmt.Sprintf("%s\t%s\t%s", kind, gnumStr(g, kind+"Id"), gstr(g, nameKey))
		if withLevel {
			row += "\t" + gstr(g, "accessLevel")
		}
		rows = append(rows, row)
	}
	return rows
}

// grantTable prints the rows of one section as a table, or "None" without rows.
func (p *Printer) grantTable(withLevel bool, rows []string) {
	if len(rows) == 0 {
		fmt.Fprintln(p.Out, "None")
		return
	}
	tw := tabwriter.NewWriter(p.Out, 0, 2, 2, ' ', 0)
	if !p.Quiet {
		header := "TYPE\tID\tNAME"
		if withLevel {
			header += "\tLEVEL"
		}
		fmt.Fprintln(tw, header)
	}
	for _, r := range rows {
		fmt.Fprintln(tw, r)
	}
	_ = tw.Flush()
}
