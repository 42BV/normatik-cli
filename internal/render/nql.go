package render

import (
	"encoding/json"
	"fmt"
	"strings"
	"text/tabwriter"
	"unicode"
	"unicode/utf8"

	"github.com/42BV/normatik-cli/internal/api"
	"github.com/42BV/normatik-cli/internal/catalog"
	"github.com/42BV/normatik-cli/internal/problem"
	"github.com/charmbracelet/x/ansi"
)

// NqlProblem renders an NQL_INVALID problem for the query the command sent. In
// table mode: the error line, the problem with its position and message, the
// query line with a caret under the marked range, the suggestions, the hint
// and the synthesized next step. JSON mode keeps the standard error envelope,
// which already carries problem, line, column, endColumn, expected and
// suggestions.
func (p *Printer) NqlProblem(pr *problem.Problem, query, suggestion string) {
	if p.Mode == JSON {
		p.Problem(pr, suggestion)
		return
	}
	message := pr.Title
	if e, ok := catalog.Lookup(pr.ErrorCode); ok && e.UserMessage != "" {
		message = e.UserMessage
	}
	fmt.Fprintf(p.Err, "Error [%s] (HTTP %d): %s\n", terminalLine(pr.ErrorCode), pr.Status, terminalLine(message))
	var diagnostic struct {
		Problem     string `json:"problem"`
		Line        int    `json:"line"`
		Column      int    `json:"column"`
		EndColumn   int    `json:"endColumn"`
		Suggestions []struct {
			Label string `json:"label"`
		} `json:"suggestions"`
	}
	if raw, err := json.Marshal(pr.Raw); err == nil {
		_ = json.Unmarshal(raw, &diagnostic)
	}
	// A problem without a position (QUERY_TIMEOUT) has no caret.
	if diagnostic.Line > 0 {
		fmt.Fprintf(p.Err, "  %s at %d:%d: %s\n", terminalLine(diagnostic.Problem), diagnostic.Line, diagnostic.Column, terminalLine(pr.Detail))
		if text, caret, ok := nqlCaret(query, diagnostic.Line, diagnostic.Column, diagnostic.EndColumn); ok {
			fmt.Fprintf(p.Err, "    %s\n    %s\n", text, caret)
		}
	} else {
		fmt.Fprintf(p.Err, "  %s: %s\n", terminalLine(diagnostic.Problem), terminalLine(pr.Detail))
	}
	for _, s := range diagnostic.Suggestions {
		fmt.Fprintf(p.Err, "  Suggestion: %s\n", terminalLine(s.Label))
	}
	if pr.Hint != "" {
		fmt.Fprintf(p.Err, "  Hint: %s\n", terminalLine(pr.Hint))
	}
	if suggestion != "" {
		fmt.Fprintf(p.Err, "  Try:  %s\n", terminalLine(suggestion))
	}
}

// nqlCaret returns the given line of query and a caret line under the UTF-16
// range [column, endColumn) of that line: 1-based with an exclusive end, as
// the server reports NQL positions. Columns become terminal columns, so a wide
// character or an emoji takes two. An empty range gets one caret right after
// the marked position. ok is false when the line does not exist.
func nqlCaret(query string, line, column, endColumn int) (text, caret string, ok bool) {
	lines := strings.Split(strings.NewReplacer("\r\n", "\n", "\r", "\n").Replace(query), "\n")
	if line < 1 || line > len(lines) {
		return "", "", false
	}
	l := lines[line-1]
	start := utf16ByteOffset(l, column-1, false)
	end := max(start, utf16ByteOffset(l, endColumn-1, true))
	// Sanitize per part: a replaced control character keeps its width of one.
	prefix, marked := terminalLine(l[:start]), terminalLine(l[start:end])
	caret = strings.Repeat(" ", ansi.StringWidth(prefix)) + strings.Repeat("^", max(1, ansi.StringWidth(marked)))
	return prefix + marked + terminalLine(l[end:]), caret, true
}

// utf16ByteOffset returns the byte offset in s of the given number of UTF-16
// units. An offset inside a surrogate pair rounds to the start of that
// character, or to its end when up is set, so the caret covers the character.
func utf16ByteOffset(s string, units int, up bool) int {
	u := 0
	for i, r := range s {
		if u >= units {
			return i
		}
		w := 1
		if r >= 0x10000 {
			w = 2
		}
		if u+w > units {
			if up {
				_, size := utf8.DecodeRuneInString(s[i:])
				return i + size
			}
			return i
		}
		u += w
	}
	return len(s)
}

// NqlDocs renders the NQL docs (GET /assets/nql/docs): with a scope first the
// fields (FIELD, DATATYPE, OPERATORS, SORTABLE), then each topic with its text,
// its entries and its examples. A field NQL can't use in the scope shows "-" in
// the table and, below it, its problem, message and the field per asset type.
// JSON mode dumps the body verbatim.
func (p *Printer) NqlDocs(body []byte) {
	if p.Mode == JSON {
		p.rawDump(body)
		return
	}
	var docs api.AssetNqlDocsResult
	if json.Unmarshal(body, &docs) != nil {
		fmt.Fprintln(p.Out, terminalLine(string(body)))
		return
	}
	if len(docs.Fields) > 0 {
		p.nqlFields(docs.Fields)
	}
	for i, t := range docs.Topics {
		if i > 0 || len(docs.Fields) > 0 {
			fmt.Fprintln(p.Out)
		}
		fmt.Fprintln(p.Out, terminalLine(t.Topic))
		for _, line := range strings.Split(terminalText(t.Text), "\n") {
			fmt.Fprintf(p.Out, "  %s\n", line)
		}
		if len(t.Entries) > 0 {
			fmt.Fprintln(p.Out)
			tw := tabwriter.NewWriter(p.Out, 0, 2, 2, ' ', 0)
			if !p.Quiet {
				fmt.Fprintln(tw, "  NAME\tTEXT\tEXAMPLE")
			}
			for _, e := range t.Entries {
				fmt.Fprintf(tw, "  %s\t%s\t%s\n", terminalLine(e.Name), terminalLine(e.Text), terminalLine(e.Example))
			}
			_ = tw.Flush()
		}
		if len(t.Examples) > 0 {
			fmt.Fprintln(p.Out, "\n  Examples:")
			for _, e := range t.Examples {
				fmt.Fprintf(p.Out, "    %s\n", terminalLine(e))
			}
		}
	}
}

func (p *Printer) nqlFields(fields []api.AssetNqlDocsField) {
	tw := tabwriter.NewWriter(p.Out, 0, 2, 2, ' ', 0)
	if !p.Quiet {
		fmt.Fprintln(tw, "FIELD\tDATATYPE\tOPERATORS\tSORTABLE")
	}
	var unusable []api.AssetNqlDocsField
	for _, f := range fields {
		dataType, operators := "-", "-"
		if f.DataType != nil {
			dataType = string(*f.DataType)
		}
		if len(f.Operators) > 0 {
			symbols := make([]string, len(f.Operators))
			for i, o := range f.Operators {
				symbols[i] = nqlOperatorSymbol(o)
			}
			operators = strings.Join(symbols, ", ")
		}
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\n", terminalLine(nqlName(f.Name)), terminalLine(dataType),
			terminalLine(operators), cell(f.Sortable))
		if f.Problem != nil {
			unusable = append(unusable, f)
		}
	}
	_ = tw.Flush()
	for _, f := range unusable {
		message := ""
		if f.Message != nil {
			message = *f.Message
		}
		fmt.Fprintf(p.Out, "\n%s: %s: %s\n", terminalLine(nqlName(f.Name)), terminalLine(string(*f.Problem)), terminalLine(message))
		for _, t := range f.Types {
			fmt.Fprintf(p.Out, "  %s (%d): %s (%s)\n", terminalLine(t.TypeName), t.TypeId,
				terminalLine(nqlName(t.Name)), terminalLine(string(t.DataType)))
		}
	}
}

// nqlOperatorSymbol writes an operator as in a query (NqlOperator.symbol in
// core). An operator the CLI does not know keeps its name.
func nqlOperatorSymbol(o api.AssetNqlDocsFieldOperators) string {
	symbols := map[api.AssetNqlDocsFieldOperators]string{
		api.EQUALS: "=", api.NOTEQUALS: "!=", api.LESSTHAN: "<", api.GREATERTHAN: ">",
		api.LESSTHANOREQUAL: "<=", api.GREATERTHANOREQUAL: ">=", api.CONTAINS: "~",
		api.IN: "IN", api.NOTIN: "NOT IN", api.ISEMPTY: "IS EMPTY", api.ISNOTEMPTY: "IS NOT EMPTY",
	}
	if s, ok := symbols[o]; ok {
		return s
	}
	return string(o)
}

// nqlKeywords are the NQL keywords and booleans: a field with such a name needs
// quotes.
var nqlKeywords = map[string]bool{"AND": true, "OR": true, "NOT": true, "IN": true, "IS": true, "EMPTY": true,
	"ORDER": true, "BY": true, "ASC": true, "DESC": true, "TRUE": true, "FALSE": true}

// nqlName writes a field name as a query needs it: bare when NQL reads it as
// one name (NqlChars.isName in core: a letter, then letters, ASCII digits, _
// and -, no keyword), otherwise between double quotes with \" and \\.
func nqlName(name string) string {
	bare := name != "" && !nqlKeywords[strings.ToUpper(name)]
	for i, r := range name {
		if !unicode.IsLetter(r) && (i == 0 || !(r >= '0' && r <= '9' || r == '_' || r == '-')) {
			bare = false
			break
		}
	}
	if bare {
		return name
	}
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(name) + `"`
}

// NqlCanonical renders the result of nql validate: the canonical query alone on
// stdout, or the body verbatim in JSON mode.
func (p *Printer) NqlCanonical(body []byte) {
	if p.Mode == JSON {
		p.rawDump(body)
		return
	}
	var res api.AssetNqlValidateResult
	if json.Unmarshal(body, &res) != nil {
		fmt.Fprintln(p.Out, terminalLine(string(body)))
		return
	}
	fmt.Fprintln(p.Out, terminalText(res.Nql))
}
