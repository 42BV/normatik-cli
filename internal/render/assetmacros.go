package render

// Render routes for the Assets macros (NORM-320 D-MAC-72, D-MAC-74): :asset
// from macroData.assetLinks and ::assets as the source of its block.

import "strings"

// assetInline renders :asset{id} as "<KEY> · <name>", with " (inactive)" for an
// inactive asset. assetLinks holds only the ids the reader may see, keyed by
// the id as text. An id in hiddenAssetIds exists in a schema the reader does
// not read, archived or not, and reads "Hidden asset", without id or key
// (NORM-441 D-RPS-27, D-RPS-31; norm-290, 2026-12-16). Any other id
// (nonexistent, archived in a readable schema, or the module off, which gives
// empty collections: D-MAC-9) reads "Asset not found (id: …).". A key that was
// never turned into an id reads "Asset not found (<KEY>)." (D-MAC-20): the
// server never looks a key up on read. Key and name are server text and go through terminalLine. In a
// MARKDOWN property value the map is the value's own (forPropertyAssets).
// Without any macroData (null, as in a reference-table cell from the public
// bulk property-values route) nothing was looked up, so the source shows in the
// neutral form of the web (D-MAC-24): "Asset 123" for an id, the key for a key,
// and "[asset]" when the source has neither.
func (idx *macroIndex) assetInline(a map[string]string) string {
	id := a["id"]
	links, resolved := idx.assetLinks()
	if !resolved {
		switch {
		case id != "":
			return terminalLine("Asset " + id)
		case a["key"] != "":
			return terminalLine(a["key"])
		}
		return "[asset]"
	}
	if id == "" && a["key"] != "" {
		return terminalLine("Asset not found (" + a["key"] + ").")
	}
	link, ok := links[id].(map[string]any)
	if !ok && id != "" && idx.assetHidden(id) {
		return "Hidden asset"
	}
	if id == "" || !ok {
		return terminalLine("Asset not found (id: " + id + ").")
	}
	label := terminalLine(gtext(link, "assetKey") + " · " + gtext(link, "name"))
	if inactive, _ := link["inactive"].(bool); inactive {
		label += " (inactive)"
	}
	return label
}

// renderAssets renders ::assets as one line with the source of the block. The
// public page view gives no rows (D-MAC-72) and the CLI does not read the
// attributes (decision of the lead 2026-12-11), so the query shows exactly as
// the author wrote it. The source goes through terminalLine (CWE-150). A
// ":::assets" container has no source line and keeps the generic fallback.
func renderAssets(n *dnode, idx *macroIndex, width int) string {
	if n.source == "" {
		return renderUnknownMacro(n, idx, width)
	}
	return "Asset list: " + terminalLine(strings.TrimSpace(n.source)) + " (open the page to see the rows)"
}
