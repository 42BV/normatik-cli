package render

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
	"text/tabwriter"
)

// SpaceAccess renders a SpaceAccessResult in table mode: the access mode, then the
// Administrators and Access sections, each listing users and groups. The generic Raw
// printer would drop the four grant arrays as nested values, leaving only accessMode.
// An empty user or group list prints a "None" row so a missing grant is not mistaken
// for missing data. JSON mode dumps the body verbatim so the machine-readable contract is unchanged.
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
	fmt.Fprintf(p.Out, "accessMode  %s\n", cell(m["accessMode"]))

	fmt.Fprintln(p.Out, "\nAdministrators")
	p.grantTable(false, [][]string{
		grantRows("user", garr(m, "administratorUsers"), "displayName", false),
		grantRows("group", garr(m, "administratorGroups"), "groupName", false),
	})

	fmt.Fprintln(p.Out, "\nAccess")
	p.grantTable(true, [][]string{
		grantRows("user", garr(m, "users"), "displayName", true),
		grantRows("group", garr(m, "groups"), "groupName", true),
	})
}

// grantRows flattens one grant list into tab-separated rows: type, id, name and, for
// the Access section, the access level. The id key is userId or groupId by type. An
// empty list yields one row with "None" in place of the id, so each list keeps its own
// identity and a missing grant is never mistaken for missing data.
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
	if len(rows) == 0 {
		row := kind + "\tNone\t"
		if withLevel {
			row += "\t"
		}
		rows = append(rows, row)
	}
	return rows
}

func (p *Printer) grantTable(withLevel bool, lists [][]string) {
	var buf bytes.Buffer
	tw := tabwriter.NewWriter(&buf, 0, 2, 2, ' ', 0)
	if !p.Quiet {
		header := "TYPE\tID\tNAME"
		if withLevel {
			header += "\tLEVEL"
		}
		fmt.Fprintln(tw, header)
	}
	for _, l := range lists {
		for _, r := range l {
			fmt.Fprintln(tw, r)
		}
	}
	_ = tw.Flush()
	// "None" rows end in tabs so they take part in the column widths; drop the padding after them.
	for _, line := range strings.Split(strings.TrimSuffix(buf.String(), "\n"), "\n") {
		fmt.Fprintln(p.Out, strings.TrimRight(line, " "))
	}
}
