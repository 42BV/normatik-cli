package render

import (
	"fmt"
	"strings"
	"text/tabwriter"
)

// roleList joins a JSON array of role names ("SITE_ADMIN, SYS_ADMIN"); ok is false when the value
// is not an array of strings. An empty set prints as "—": the set is empty, not unknown.
func roleList(v any) (string, bool) {
	items, ok := v.([]any)
	if !ok {
		return "", false
	}
	names := make([]string, 0, len(items))
	for _, it := range items {
		s, ok := it.(string)
		if !ok {
			return "", false
		}
		names = append(names, terminalLine(s))
	}
	if len(names) == 0 {
		return "—", true
	}
	return strings.Join(names, ", "), true
}

// accountRoleSections prints, below the flat summary of a user or group, where each role comes
// from: effectiveRoles (account roles, with their DIRECT or GROUP sources) and spaceRoles (the
// direct, effective and via-group roles per space). The flat `roles` line only has the direct
// set; roles granted through a group are separate sources and show up here.
func (p *Printer) accountRoleSections(m map[string]any) {
	if eff := garr(m, "effectiveRoles"); len(eff) > 0 {
		fmt.Fprintln(p.Out, "\nEffective roles")
		tw := tabwriter.NewWriter(p.Out, 0, 2, 2, ' ', 0)
		if !p.Quiet {
			fmt.Fprintln(tw, "ROLE\tSOURCE")
		}
		for _, it := range eff {
			r, ok := it.(map[string]any)
			if !ok {
				continue
			}
			fmt.Fprintf(tw, "%s\t%s\n", gstr(r, "role"), roleSources(garr(r, "sources")))
		}
		_ = tw.Flush()
	}
	if spaces := garr(m, "spaceRoles"); len(spaces) > 0 {
		fmt.Fprintln(p.Out, "\nSpace roles")
		tw := tabwriter.NewWriter(p.Out, 0, 2, 2, ' ', 0)
		if !p.Quiet {
			fmt.Fprintln(tw, "SPACE\tDIRECT\tEFFECTIVE\tVIA GROUPS")
		}
		for _, it := range spaces {
			r, ok := it.(map[string]any)
			if !ok {
				continue
			}
			direct, _ := roleList(r["directRoles"])
			effective, _ := roleList(r["effectiveRoles"])
			space := gstr(gmap(r, "space"), "key")
			if missing, _ := r["accessMissing"].(bool); missing {
				effective += " (inactive: no access to the space)"
			}
			fmt.Fprintf(tw, "%s\t%s\t%s\t%s\n", space, direct, effective, viaGroups(garr(r, "viaGroups")))
		}
		_ = tw.Flush()
	}
}

// roleSources describes the sources of one effective account role: "direct" and/or "group <name>".
func roleSources(sources []any) string {
	var out []string
	for _, it := range sources {
		s, ok := it.(map[string]any)
		if !ok {
			continue
		}
		if gstr(s, "type") == "GROUP" {
			out = append(out, "group "+gstr(s, "groupName"))
		} else {
			out = append(out, "direct")
		}
	}
	if len(out) == 0 {
		return "—"
	}
	return strings.Join(out, ", ")
}

// viaGroups describes the groups that grant space roles: "Redactie (PUBLISHER)".
func viaGroups(groups []any) string {
	var out []string
	for _, it := range groups {
		g, ok := it.(map[string]any)
		if !ok {
			continue
		}
		roles, _ := roleList(g["roles"])
		out = append(out, fmt.Sprintf("%s (%s)", gstr(g, "name"), roles))
	}
	if len(out) == 0 {
		return "—"
	}
	return strings.Join(out, "; ")
}
