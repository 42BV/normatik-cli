package render

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
	"text/tabwriter"
)

// AssetGet renders GET /public/v1/assets/{id} for `assets get`: the key/value
// summary on top, with "inactive" from inactiveReasons, then one PROPERTY/VALUE
// row per value. JSON mode dumps the body verbatim.
func (p *Printer) AssetGet(body []byte, humanFields ...string) {
	if p.Mode == JSON {
		p.rawDump(body)
		return
	}
	p.Raw(withInactive(body), humanFields...)
	var m map[string]any
	if json.Unmarshal(body, &m) != nil {
		return
	}
	values := garr(m, "values")
	if len(values) == 0 {
		return
	}
	fmt.Fprintln(p.Out)
	tw := tabwriter.NewWriter(p.Out, 0, 2, 2, ' ', 0)
	if !p.Quiet {
		fmt.Fprintln(tw, "PROPERTY\tVALUE")
	}
	for _, it := range values {
		if vm, ok := it.(map[string]any); ok {
			fmt.Fprintf(tw, "%s\t%s\n", gstr(vm, "name"), assetValue(vm))
		}
	}
	_ = tw.Flush()
}

// withInactive adds "inactive" to an asset body for the summary: no without
// inactiveReasons, otherwise yes with every reason as "<field> = <value>", in
// the order of the server. A reason on a field that the type hides says so; the
// server names that value too. A body without inactiveReasons stays as it is.
func withInactive(body []byte) []byte {
	var m map[string]any
	if json.Unmarshal(body, &m) != nil {
		return body
	}
	reasons, ok := m["inactiveReasons"].([]any)
	if !ok {
		return body
	}
	m["inactive"] = false
	if len(reasons) > 0 {
		parts := make([]string, 0, len(reasons))
		for _, it := range reasons {
			if rm, ok := it.(map[string]any); ok {
				name, _ := rm["name"].(string)
				value, _ := rm["value"].(string)
				part := name + " = " + value
				if rm["hidden"] == true {
					part += " (hidden for this asset type)"
				}
				parts = append(parts, part)
			}
		}
		m["inactive"] = "yes (" + strings.Join(parts, ", ") + ")"
	}
	out, err := json.Marshal(m)
	if err != nil {
		return body
	}
	return out
}

// AssetChanges renders a Page<AssetChangeResult> for `assets activity`: one
// row per changed field with its old and new value, after the time, kind and
// actor of its change, newest first as the server sends them. A change without
// fields (ARCHIVE, UNARCHIVE) is one row. A change whose server left out changed
// links with assets the reader can't read (hasHiddenItems) gets one more row,
// "Changed links to hidden assets", instead of the row without fields. Numbers
// keep the text of the server, so the scale stays. JSON mode dumps the body
// verbatim.
func (p *Printer) AssetChanges(body []byte) {
	if p.Mode == JSON {
		p.rawDump(body)
		return
	}
	if len(p.Fields) > 0 {
		p.List(body)
		return
	}
	dec := json.NewDecoder(bytes.NewReader(body))
	dec.UseNumber()
	var page map[string]any
	if dec.Decode(&page) != nil {
		fmt.Fprintln(p.Out, terminalLine(string(body)))
		return
	}
	tw := tabwriter.NewWriter(p.Out, 0, 2, 2, ' ', 0)
	if !p.Quiet {
		fmt.Fprintln(tw, "PERFORMEDAT\tKIND\tACTOR\tFIELD\tOLD\tNEW")
	}
	for _, it := range garr(page, "content") {
		change, ok := it.(map[string]any)
		if !ok {
			continue
		}
		lead := gstr(change, "performedAt") + "\t" + gstr(change, "kind") + "\t" + assetChangeActor(gmap(change, "actor"))
		items := garr(change, "items")
		hidden := change["hasHiddenItems"] == true
		if len(items) == 0 && !hidden {
			fmt.Fprintln(tw, lead+"\t—\t—\t—")
			continue
		}
		for _, f := range items {
			if fm, ok := f.(map[string]any); ok {
				fmt.Fprintf(tw, "%s\t%s\t%s\t%s\n", lead, gstr(fm, "fieldName"),
					assetChangeValue(gmap(fm, "oldValue")), assetChangeValue(gmap(fm, "newValue")))
			}
		}
		if hidden {
			fmt.Fprintln(tw, lead+"\tChanged links to hidden assets\t—\t—")
		}
	}
	_ = tw.Flush()
	// The paging members come from the server too: a string or an array there
	// would reach the terminal as written.
	if num, ok := page["number"]; ok && !p.Quiet {
		fmt.Fprintf(p.Err, "\npage %s/%s · %s items total\n", terminalLine(fmt.Sprint(num)),
			terminalLine(fmt.Sprint(page["totalPages"])), terminalLine(fmt.Sprint(page["totalElements"])))
	}
}

// assetChangeActor names the actor of a change like the Activity tab does.
func assetChangeActor(actor map[string]any) string {
	switch kind := gstr(actor, "kind"); kind {
	case "USER":
		return gstr(actor, "displayName")
	case "DELETED_USER":
		return "Deleted user"
	case "SYSTEM":
		return "System"
	default:
		return kind
	}
}

// assetChangeValue formats one AssetChangeValueResult: only the field of its
// data type is set. Assets read "KEY · name", a deleted one with "(deleted)";
// assets and pages the reader may not read are only counted. An empty side is
// "—".
func assetChangeValue(v map[string]any) string {
	if s := firstStr(v, "text", "date", "dateTime"); s != "" {
		return s
	}
	if n, ok := v["number"].(json.Number); ok {
		return n.String()
	}
	if enum := gmap(v, "enumValue"); enum != nil {
		return gstr(enum, "value")
	}
	var parts []string
	for _, it := range garr(v, "assets") {
		if am, ok := it.(map[string]any); ok {
			label := gstr(am, "assetKey") + " · " + gstr(am, "name")
			if am["deleted"] == true {
				label += " (deleted)"
			}
			parts = append(parts, label)
		}
	}
	parts = appendHidden(parts, v["hiddenAssetCount"], "asset")
	for _, it := range garr(v, "users") {
		if um, ok := it.(map[string]any); ok {
			parts = append(parts, gstr(um, "displayName"))
		}
	}
	for _, it := range garr(v, "items") {
		if im, ok := it.(map[string]any); ok {
			if label := gstr(im, "label"); label != "" {
				parts = append(parts, label+" ("+gstr(im, "url")+")")
			} else {
				parts = append(parts, gstr(im, "url"))
			}
		}
	}
	if pages := gmap(v, "pages"); pages != nil {
		for _, it := range garr(pages, "visible") {
			if pm, ok := it.(map[string]any); ok {
				parts = append(parts, gstr(pm, "name"))
			}
		}
		parts = appendHidden(parts, pages["hiddenCount"], "page")
	}
	if len(parts) == 0 {
		return "—"
	}
	return strings.Join(parts, ", ")
}

// appendHidden adds "+1 hidden <noun>" or "+N hidden <noun>s" for a count
// above 0.
func appendHidden(parts []string, count any, noun string) []string {
	n, _ := count.(json.Number)
	switch c, _ := n.Int64(); {
	case c == 1:
		return append(parts, "+1 hidden "+noun)
	case c > 1:
		return append(parts, fmt.Sprintf("+%d hidden %ss", c, noun))
	}
	return parts
}

// assetValue formats one AssetValueResult. URL links show "label (url)", an
// enum value its name (enumValueDisplay), or its id as the id:<n> token from an
// older server without that name. The other data types use the page formatter,
// so references to assets the reader cannot see show as +N hidden assets
// (NORM-440).
func assetValue(vm map[string]any) string {
	if items := garr(vm, "items"); len(items) > 0 {
		links := make([]string, 0, len(items))
		for _, it := range items {
			im, ok := it.(map[string]any)
			if !ok {
				continue
			}
			if label := gstr(im, "label"); label != "" {
				links = append(links, label+" ("+gstr(im, "url")+")")
			} else {
				links = append(links, gstr(im, "url"))
			}
		}
		return strings.Join(links, ", ")
	}
	if id := gnumStr(vm, "enumValueId"); id != "" {
		if name := gstr(vm, "enumValueDisplay"); name != "" {
			return name
		}
		return "id:" + id
	}
	return propValue(vm)
}

// AssetDefaults renders the defaults of the properties of asset type typeID
// for `asset-property-descriptors default list`: DESCRIPTOR, STATE, VALUE and
// SOURCE. The state comes from the source of the effective default: the own
// row of the type is VALUE, or EMPTY when its payload carries no value; any
// other row is INHERIT. Numbers keep the text of the server. JSON mode dumps the body
// verbatim; --fields projects the raw rows.
func (p *Printer) AssetDefaults(body []byte, typeID int64) {
	if p.Mode == JSON {
		p.rawDump(body)
		return
	}
	if len(p.Fields) > 0 {
		p.List(body)
		return
	}
	dec := json.NewDecoder(bytes.NewReader(body))
	dec.UseNumber()
	var rows []map[string]any
	if dec.Decode(&rows) != nil {
		fmt.Fprintln(p.Out, terminalLine(string(body)))
		return
	}
	tw := tabwriter.NewWriter(p.Out, 0, 2, 2, ' ', 0)
	if !p.Quiet {
		fmt.Fprintln(tw, "DESCRIPTOR\tSTATE\tVALUE\tSOURCE")
	}
	for _, r := range rows {
		value := assetDefaultValue(r)
		state := "INHERIT"
		if jsonNum(r, "effectiveDefaultSourceTypeId") == fmt.Sprint(typeID) {
			state = "VALUE"
			if emptyPayload(gmap(r, "effectiveDefaultPayload")) {
				state = "EMPTY"
			}
		}
		source := "—"
		if id := jsonNum(r, "effectiveDefaultSourceTypeId"); id != "" {
			source = gstr(r, "effectiveDefaultSourceTypeName") + " (" + id + ")"
		}
		if value == "" {
			value = "—"
		}
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\n", jsonNum(r, "descriptorId"), state, value, source)
	}
	_ = tw.Flush()
}

// assetDefaultValue formats the effective default of one
// AssetPropertyDefaultResult; empty when the payload has no value. An enum
// value shows its name, an asset "KEY · name" with the assets the reader may
// not read counted, a page its name.
func assetDefaultValue(r map[string]any) string {
	payload := gmap(r, "effectiveDefaultPayload")
	if payload == nil {
		return ""
	}
	if s := firstStr(payload, "textValue", "dateValue", "userToken"); s != "" {
		return s
	}
	if n := jsonNum(payload, "numericValue"); n != "" {
		return n
	}
	if id := jsonNum(payload, "enumValueId"); id != "" {
		if name := gstr(r, "effectiveDefaultReferenceName"); name != "" {
			return name
		}
		return "id:" + id
	}
	if len(garr(payload, "items")) > 0 {
		return assetValue(payload)
	}
	var parts []string
	for _, it := range garr(r, "effectiveDefaultAssets") {
		if am, ok := it.(map[string]any); ok {
			parts = append(parts, gstr(am, "assetKey")+" · "+gstr(am, "name"))
		}
	}
	parts = appendHidden(parts, r["effectiveDefaultHiddenAssetCount"], "asset")
	for _, it := range garr(r, "effectiveDefaultPages") {
		if pm, ok := it.(map[string]any); ok {
			parts = append(parts, gstr(pm, "name"))
		}
	}
	return strings.Join(parts, ", ")
}

// emptyPayload reports whether a DefaultValuePayload carries no value: core
// leaves out every unset field, so only version remains.
func emptyPayload(payload map[string]any) bool {
	for k := range payload {
		if k != "version" {
			return false
		}
	}
	return true
}

// jsonNum returns a number decoded with UseNumber as written; empty when the
// key is absent or null.
func jsonNum(m map[string]any, k string) string {
	if n, ok := m[k].(json.Number); ok {
		return n.String()
	}
	return ""
}
