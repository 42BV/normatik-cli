package render

import (
	"encoding/json"
	"fmt"
	"strings"
	"text/tabwriter"
)

// workflowRoleSections are the sections of a PublicWorkflowRoleCompositeResult in print order,
// with whether their rows are users (name and email) or groups (name only).
var workflowRoleSections = []struct {
	key, title string
	users      bool
}{
	{"users", "Users", true},
	{"groups", "Groups", false},
	{"availableUsers", "Available users", true},
	{"availableGroups", "Available groups", false},
}

// WorkflowRoles renders a PublicWorkflowRoleCompositeResult in table mode: one table per
// requested section. The generic Raw printer would drop every section as a nested value and
// print nothing. An empty section prints "None"; a section holding more than its first page
// says how many of the total it shows. JSON mode dumps the body verbatim so the machine-readable contract
// is unchanged.
func (p *Printer) WorkflowRoles(body []byte) {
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
	printed := false
	for _, s := range workflowRoleSections {
		section, ok := m[s.key].(map[string]any)
		if !ok {
			continue
		}
		if printed {
			fmt.Fprintln(p.Out)
		}
		printed = true
		fmt.Fprintln(p.Out, s.title)
		p.workflowRoleTable(section, s.users)
	}
	if !printed {
		fmt.Fprintln(p.Out, "No section requested. Add --include users,groups to list the roles, or --include available for who has none.")
	}
}

func (p *Printer) workflowRoleTable(section map[string]any, users bool) {
	rows := garr(section, "content")
	if len(rows) == 0 {
		fmt.Fprintln(p.Out, "None")
		return
	}
	tw := tabwriter.NewWriter(p.Out, 0, 2, 2, ' ', 0)
	if !p.Quiet {
		if users {
			fmt.Fprintln(tw, "ID\tNAME\tEMAIL\tROLES")
		} else {
			fmt.Fprintln(tw, "ID\tNAME\tROLES")
		}
	}
	for _, it := range rows {
		r, ok := it.(map[string]any)
		if !ok {
			continue
		}
		if users {
			fmt.Fprintf(tw, "%s\t%s\t%s\t%s\n", gnumStr(r, "id"), cell(r["displayName"]), cell(r["email"]), rolesCell(r))
		} else {
			fmt.Fprintf(tw, "%s\t%s\t%s\n", gnumStr(r, "id"), cell(r["name"]), rolesCell(r))
		}
	}
	_ = tw.Flush()
	if total, ok := section["totalElements"].(float64); ok && int(total) > len(rows) && !p.Quiet {
		fmt.Fprintf(p.Out, "Showing %d of %d.\n", len(rows), int(total))
	}
}

// rolesCell joins the roles of a row. A user whose roles are stored but who cannot read the
// space (accessMissing) has inactive roles; the cell says so.
func rolesCell(r map[string]any) string {
	var roles []string
	for _, it := range garr(r, "roles") {
		if role, ok := it.(string); ok {
			roles = append(roles, role)
		}
	}
	if len(roles) == 0 {
		return "—"
	}
	out := strings.Join(roles, ", ")
	if missing, _ := r["accessMissing"].(bool); missing {
		out += " (inactive: no access to the space)"
	}
	return out
}
