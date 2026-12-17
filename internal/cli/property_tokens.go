package cli

// Shared token resolution for --property (D-API-18): one grammar for pages and
// assets. A token is a name, id:<n>, email:<address>, ext:<name>, an enum value or
// key:<KEY> (ASSET_REFERENCE, via GET /public/v1/assets/by-key/{key}). The page
// filler (property_fill_page.go) and the asset filler (property_fill_asset.go) only
// map the resolved values onto the fields of their own form.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/42BV/normatik-cli/internal/api"
	"github.com/42BV/normatik-cli/internal/client"
	openapi_types "github.com/oapi-codegen/runtime/types"
)

// knownPrefixes are the disambiguation prefixes; an explicit prefix overrides the
// default (name-lookup) heuristic.
var knownPrefixes = []string{"id:", "name:", "email:", "ext:", "key:"}

// splitPrefix returns the recognised prefix (without the colon) and the rest of
// the token. ("", token) when no known prefix is present.
func splitPrefix(token string) (prefix, rest string) {
	for _, p := range knownPrefixes {
		if strings.HasPrefix(token, p) {
			return strings.TrimSuffix(p, ":"), token[len(p):]
		}
	}
	return "", token
}

// propertyDispatcher resolves the tokens of one --property value; the two form
// fillers (build for pages, buildAsset for assets) are its methods.
type propertyDispatcher struct {
	lookup   propertyLookup
	timezone string // IANA zone for DATE_TIME; resolved by the caller
}

func readOnlyError(name, dataType string) *propFlagError {
	return invalidRequest(fmt.Sprintf("property '%s' is read-only (%s) and cannot be set via --property", name, dataType))
}

// unsupportedDataType refuses a dataType that the owner (pages or asset types) cannot hold.
func unsupportedDataType(name, dataType, owner string) *propFlagError {
	return invalidRequest(fmt.Sprintf("property '%s' has dataType %s, which %s do not support", name, dataType, owner))
}

// ---- enum ----------------------------------------------------------------

func (pd propertyDispatcher) resolveEnum(ctx context.Context, domainEnumID *int64, name, rawValue string) (int64, *propFlagError) {
	prefix, rest := splitPrefix(strings.TrimSpace(rawValue))
	if prefix == "id" {
		id, err := strconv.ParseInt(rest, 10, 64)
		if err != nil {
			return 0, invalidRequest(fmt.Sprintf("property '%s' id:%s is not a numeric enum value id", name, rest))
		}
		return id, nil
	}
	if domainEnumID == nil {
		return 0, invalidRequest(fmt.Sprintf("property '%s' has no domain enum in the metadata", name))
	}
	values, err := pd.lookup.EnumValues(ctx, *domainEnumID)
	if err != nil {
		return 0, lookupFailed(name, err)
	}
	for _, v := range values {
		if strings.EqualFold(v.value, rest) {
			return v.id, nil
		}
	}
	allowed := make([]string, 0, len(values))
	shown := make([]string, 0, len(values))
	for _, v := range values {
		allowed = append(allowed, v.value)
		shown = append(shown, validValueLabel(v))
	}
	extra := []string{fmt.Sprintf("valid values for '%s': %s", name, strings.Join(shown, ", "))}
	if dym := closestName(rest, allowed); dym != "" {
		extra = append([]string{fmt.Sprintf("did you mean '%s'?", dym)}, extra...)
	}
	return 0, invalidRequest(fmt.Sprintf("property '%s' has no enum value %q", name, rest), extra...)
}

func (pd propertyDispatcher) resolveEnumList(ctx context.Context, domainEnumID *int64, name, rawValue string) ([]int64, *propFlagError) {
	tokens := splitMulti(rawValue)
	if !tryRawValueFirst(tokens) {
		return pd.resolveEnumListTokens(ctx, domainEnumID, name, tokens)
	}
	whole := strings.TrimSpace(rawValue)
	values, loadErr := pd.loadEnumValues(ctx, domainEnumID, name)
	if loadErr != nil {
		return nil, loadErr
	}
	exactWhole := filterExact(enumRefs(values), whole)
	tokenIDs, tokenErr := pd.resolveEnumListTokens(ctx, domainEnumID, name, tokens)
	switch {
	case len(exactWhole) == 1 && tokenErr == nil && len(tokenIDs) > 1:
		return nil, ambiguousWholeAndParts(name, whole, exactWhole[0].id)
	case len(exactWhole) == 1:
		if decodedLookupProblem(tokenErr) {
			return nil, tokenErr
		}
		return []int64{exactWhole[0].id}, nil
	case len(exactWhole) > 1:
		return nil, ambiguous(name, whole, exactWhole)
	default:
		return tokenIDs, tokenErr
	}
}

func (pd propertyDispatcher) resolveEnumListTokens(ctx context.Context, domainEnumID *int64, name string, tokens []string) ([]int64, *propFlagError) {
	ids := make([]int64, 0, len(tokens))
	var values []enumValue
	loaded := false
	for _, tok := range tokens {
		prefix, rest := splitPrefix(tok)
		if prefix == "id" {
			id, err := strconv.ParseInt(rest, 10, 64)
			if err != nil {
				return nil, invalidRequest(fmt.Sprintf("property '%s' id:%s is not a numeric enum value id", name, rest))
			}
			ids = append(ids, id)
			continue
		}
		if !loaded {
			var err *propFlagError
			values, err = pd.loadEnumValues(ctx, domainEnumID, name)
			if err != nil {
				return nil, err
			}
			loaded = true
		}
		exact := filterExact(enumRefs(values), rest)
		switch len(exact) {
		case 1:
			ids = append(ids, exact[0].id)
		case 0:
			return nil, unknownEnumListValue(name, rest, values)
		default:
			return nil, ambiguous(name, rest, exact)
		}
	}
	return ids, nil
}

func (pd propertyDispatcher) loadEnumValues(ctx context.Context, domainEnumID *int64, name string) ([]enumValue, *propFlagError) {
	if domainEnumID == nil {
		return nil, invalidRequest(fmt.Sprintf("property '%s' has no domain enum in the metadata", name))
	}
	values, err := pd.lookup.EnumValues(ctx, *domainEnumID)
	if err != nil {
		return nil, lookupFailed(name, err)
	}
	return values, nil
}

// validValueLabel shows an enum value in a "valid values" line. A label with a comma is
// quoted and carries its id: inside a list it can only be entered as id:n (D9; NORM-60,
// PO 2026-12-07).
func validValueLabel(v enumValue) string {
	if strings.Contains(v.value, ",") {
		return fmt.Sprintf(`"%s" (id:%d)`, v.value, v.id)
	}
	return v.value
}

func enumRefs(values []enumValue) []namedRef {
	out := make([]namedRef, 0, len(values))
	for _, v := range values {
		out = append(out, namedRef{id: v.id, name: v.value})
	}
	return out
}

func unknownEnumListValue(name, value string, values []enumValue) *propFlagError {
	allowed := make([]string, 0, len(values))
	shown := make([]string, 0, len(values))
	for _, v := range values {
		allowed = append(allowed, v.value)
		shown = append(shown, validValueLabel(v))
	}
	extra := []string{fmt.Sprintf("valid values for '%s': %s", name, strings.Join(shown, ", "))}
	if dym := closestName(value, allowed); dym != "" {
		extra = append([]string{fmt.Sprintf("did you mean '%s'?", dym)}, extra...)
	}
	extra = append(extra, "use id:<n> to reference an enumeration value by id")
	return invalidRequest(fmt.Sprintf("property '%s' has no enum value %q", name, value), extra...)
}

// ---- date, date-time, number ----------------------------------------------

func parseDate(name, rawValue string) (*openapi_types.Date, *propFlagError) {
	v := strings.TrimSpace(rawValue)
	t, err := time.Parse("2006-01-02", v)
	if err != nil {
		return nil, &propFlagError{code: "DATE_TIME_FORMAT_INVALID", exit: 3,
			detail: fmt.Sprintf("property '%s' expects a date YYYY-MM-DD, got %q", name, v)}
	}
	return &openapi_types.Date{Time: t}, nil
}

func (pd propertyDispatcher) formatDateTime(name, rawValue string) (string, *propFlagError) {
	v := strings.TrimSpace(rawValue)
	if _, err := time.Parse("2006-01-02T15:04:05", v); err != nil {
		return "", &propFlagError{code: "DATE_TIME_FORMAT_INVALID", exit: 3,
			detail: fmt.Sprintf("property '%s' expects YYYY-MM-DDTHH:MM:SS, got %q", name, v)}
	}
	zone := pd.timezone
	if zone == "" {
		zone = "UTC"
	}
	return v + "[" + zone + "]", nil
}

// parseNumber validates against min/max in DISPLAY units (percent for a PERCENTAGE
// descriptor, the same units the user types and the metadata holds) and returns the
// wire value.
func parseNumber(name, rawValue string, minValue, maxValue *float32, percentage bool) (float32, *propFlagError) {
	v := strings.TrimSpace(rawValue)
	display, err := strconv.ParseFloat(v, 64)
	if err != nil {
		return 0, invalidRequest(fmt.Sprintf("property '%s' expects a number, got %q", name, v))
	}
	if (minValue != nil && display < float64(*minValue)) ||
		(maxValue != nil && display > float64(*maxValue)) {
		return 0, &propFlagError{code: "NUMBER_OUT_OF_RANGE", exit: 3,
			detail: fmt.Sprintf("property '%s' value %s out of range %s", name, trimFloat(display), rangeBracket(minValue, maxValue))}
	}
	if percentage {
		display /= 100
	}
	return float32(display), nil
}

// parseExactNumber returns a NUMBER of an asset as written, so a BigDecimal on
// the server gets every digit; parseNumber goes through float32. It takes only
// a JSON number: no range, no percentage (assets have neither).
func parseExactNumber(name, rawValue string) (json.Number, *propFlagError) {
	v := strings.TrimSpace(rawValue)
	if v == "" || !(v[0] == '-' || ('0' <= v[0] && v[0] <= '9')) || !json.Valid([]byte(v)) {
		return "", invalidRequest(fmt.Sprintf("property '%s' expects a JSON number, such as 12 or 1250000.50, got %q", name, v))
	}
	return json.Number(v), nil
}

func rangeBracket(minValue, maxValue *float32) string {
	lo, hi := "", ""
	if minValue != nil {
		lo = trimFloat(float64(*minValue))
	}
	if maxValue != nil {
		hi = trimFloat(float64(*maxValue))
	}
	return fmt.Sprintf("[%s, %s]", dashEmpty(lo), dashEmpty(hi))
}

// ---- asset references ------------------------------------------------------

// resolveAssets accepts id:<n> and key:<KEY> tokens, in order. An empty value
// yields an empty list (clears the visible links).
func (pd propertyDispatcher) resolveAssets(ctx context.Context, name, rawValue string) ([]int64, *propFlagError) {
	tokens := splitMulti(rawValue)
	ids := make([]int64, 0, len(tokens))
	for _, tok := range tokens {
		prefix, rest := splitPrefix(tok)
		switch prefix {
		case "id":
			id, err := strconv.ParseInt(rest, 10, 64)
			if err != nil {
				return nil, invalidRequest(fmt.Sprintf("property '%s' id:%s is not a numeric asset id", name, rest))
			}
			ids = append(ids, id)
		case "key":
			if strings.TrimSpace(rest) == "" {
				return nil, invalidRequest(fmt.Sprintf("property '%s' key: needs an asset key, such as key:CMDB-1", name))
			}
			id, err := pd.lookup.AssetByKey(ctx, rest)
			if err != nil {
				return nil, lookupFailed(name, err)
			}
			ids = append(ids, id)
		default:
			return nil, invalidRequest(fmt.Sprintf(
				"property '%s' takes asset ids or keys (id:<n> or key:<KEY>), got %q", name, tok))
		}
	}
	return ids, nil
}

// ---- pages and page types ----------------------------------------------------

func (pd propertyDispatcher) resolvePages(ctx context.Context, allowedPageTypeID *int64, allowedPageTypeName *string, name, rawValue string) ([]int64, *propFlagError) {
	tokens := splitMulti(rawValue)
	if !tryRawValueFirst(tokens) {
		return pd.resolvePageTokens(ctx, allowedPageTypeID, allowedPageTypeName, name, tokens)
	}
	whole := strings.TrimSpace(rawValue)
	candidates, err := pd.lookup.PagesByName(ctx, whole, allowedPageTypeID)
	if err != nil {
		return nil, lookupFailed(name, err)
	}
	exactWhole := filterExact(candidates, whole)
	tokenIDs, tokenErr := pd.resolvePageTokens(ctx, allowedPageTypeID, allowedPageTypeName, name, tokens)
	switch {
	case len(exactWhole) == 1 && tokenErr == nil && len(tokenIDs) > 1:
		return nil, ambiguousWholeAndParts(name, whole, exactWhole[0].id)
	case len(exactWhole) == 1:
		if decodedLookupProblem(tokenErr) {
			return nil, tokenErr
		}
		return []int64{exactWhole[0].id}, nil
	case len(exactWhole) > 1:
		return nil, ambiguous(name, whole, exactWhole)
	default:
		return tokenIDs, tokenErr
	}
}

func (pd propertyDispatcher) resolvePageTokens(ctx context.Context, allowedPageTypeID *int64, allowedPageTypeName *string, name string, tokens []string) ([]int64, *propFlagError) {
	ids := make([]int64, 0, len(tokens))
	for _, tok := range tokens {
		prefix, rest := splitPrefix(tok)
		if prefix == "id" {
			id, err := strconv.ParseInt(rest, 10, 64)
			if err != nil {
				return nil, invalidRequest(fmt.Sprintf("property '%s' id:%s is not a numeric page id", name, rest))
			}
			ids = append(ids, id)
			continue
		}
		candidates, err := pd.lookup.PagesByName(ctx, rest, allowedPageTypeID)
		if err != nil {
			return nil, lookupFailed(name, err)
		}
		exact := filterExact(candidates, rest)
		switch len(exact) {
		case 1:
			ids = append(ids, exact[0].id)
		case 0:
			return nil, pageNotFound(name, rest, allowedPageTypeName, candidates)
		default:
			return nil, ambiguous(name, rest, exact)
		}
	}
	return ids, nil
}

func pageNotFound(name, value string, allowedPageTypeName *string, candidates []namedRef) *propFlagError {
	var extra []string
	if allowedPageTypeName != nil {
		extra = append(extra, "allowed page type: "+*allowedPageTypeName)
	}
	if len(candidates) > 0 {
		extra = append(extra, "near matches: "+joinCandidates(candidates))
	}
	extra = append(extra, "use id:<n> to reference a page by id")
	return invalidRequest(fmt.Sprintf("property '%s': no page named %q", name, value), extra...)
}

func (pd propertyDispatcher) resolvePageType(ctx context.Context, name, rawValue string) (int64, *propFlagError) {
	prefix, rest := splitPrefix(strings.TrimSpace(rawValue))
	if prefix == "id" {
		id, err := strconv.ParseInt(rest, 10, 64)
		if err != nil {
			return 0, invalidRequest(fmt.Sprintf("property '%s' id:%s is not a numeric page-type id", name, rest))
		}
		return id, nil
	}
	candidates, err := pd.lookup.PageTypesByName(ctx, rest)
	if err != nil {
		return 0, lookupFailed(name, err)
	}
	exact := filterExact(candidates, rest)
	switch len(exact) {
	case 1:
		return exact[0].id, nil
	case 0:
		extra := []string{"use id:<n> to reference a page type by id"}
		if dym := closestName(rest, refNames(candidates)); dym != "" {
			extra = append([]string{fmt.Sprintf("did you mean '%s'?", dym)}, extra...)
		}
		return 0, invalidRequest(fmt.Sprintf("property '%s': no page type named %q", name, rest), extra...)
	default:
		return 0, ambiguous(name, rest, exact)
	}
}

// ---- users ---------------------------------------------------------------------

func (pd propertyDispatcher) resolveUsers(ctx context.Context, name, rawValue string) ([]api.UserLinkForm, *propFlagError) {
	tokens := splitMulti(rawValue)
	if !tryRawValueFirst(tokens) {
		return pd.resolveUserTokens(ctx, name, tokens)
	}
	whole := strings.TrimSpace(rawValue)
	candidates, err := pd.lookup.UsersByEmail(ctx, whole)
	if err != nil {
		return nil, lookupFailed(name, err)
	}
	exactWhole := filterExact(candidates, whole)
	tokenLinks, tokenErr := pd.resolveUserTokens(ctx, name, tokens)
	switch {
	case len(exactWhole) == 1 && tokenErr == nil && len(tokenLinks) > 1:
		return nil, ambiguousWholeAndParts(name, whole, exactWhole[0].id)
	case len(exactWhole) == 1:
		if decodedLookupProblem(tokenErr) {
			return nil, tokenErr
		}
		id := exactWhole[0].id
		return []api.UserLinkForm{{UserId: &id}}, nil
	case len(exactWhole) > 1:
		return nil, ambiguous(name, whole, exactWhole)
	default:
		return tokenLinks, tokenErr
	}
}

func (pd propertyDispatcher) resolveUserTokens(ctx context.Context, name string, tokens []string) ([]api.UserLinkForm, *propFlagError) {
	links := make([]api.UserLinkForm, 0, len(tokens))
	for _, tok := range tokens {
		prefix, rest := splitPrefix(tok)
		switch prefix {
		case "ext":
			ext := rest
			links = append(links, api.UserLinkForm{ExternalDisplayName: &ext})
		case "id":
			id, err := strconv.ParseInt(rest, 10, 64)
			if err != nil {
				return nil, invalidRequest(fmt.Sprintf("property '%s' id:%s is not a numeric user id", name, rest))
			}
			links = append(links, api.UserLinkForm{UserId: &id})
		default: // "" or "email"
			candidates, err := pd.lookup.UsersByEmail(ctx, rest)
			if err != nil {
				return nil, lookupFailed(name, err)
			}
			exact := filterExact(candidates, rest)
			switch len(exact) {
			case 1:
				id := exact[0].id
				links = append(links, api.UserLinkForm{UserId: &id})
			case 0:
				return nil, invalidRequest(
					fmt.Sprintf("property '%s': no user with email %q", name, rest),
					"use ext:<name> for an external (non-account) user")
			default:
				return nil, ambiguous(name, rest, exact)
			}
		}
	}
	return links, nil
}

// ---- shared helpers ------------------------------------------------------------

func lookupFailed(name string, err error) *propFlagError {
	var apiErr *client.APIError
	if errors.As(err, &apiErr) && apiErr.Problem != nil {
		return &propFlagError{
			code:   apiErr.Problem.ErrorCode,
			detail: fmt.Sprintf("property '%s'", name),
			exit:   apiErr.Problem.ExitCode(),
			cause:  apiErr,
		}
	}
	return &propFlagError{code: "LOOKUP_FAILED", exit: 1,
		detail: fmt.Sprintf("could not resolve property '%s': %v", name, err)}
}

func tryRawValueFirst(tokens []string) bool {
	if len(tokens) < 2 {
		return false
	}
	for _, tok := range tokens {
		if prefix, _ := splitPrefix(tok); prefix != "" {
			return false
		}
	}
	return true
}

func decodedLookupProblem(err *propFlagError) bool {
	if err == nil {
		return false
	}
	var apiErr *client.APIError
	return errors.As(err, &apiErr) && apiErr.Problem != nil
}

func ambiguousWholeAndParts(name, whole string, wholeID int64) *propFlagError {
	return invalidRequest(
		fmt.Sprintf("property '%s': %q matches both the whole value and its comma-separated parts", name, whole),
		fmt.Sprintf("did you mean the whole value %q (id:%d)?", whole, wholeID),
	)
}

func ambiguous(name, value string, matches []namedRef) *propFlagError {
	return invalidRequest(
		fmt.Sprintf("property '%s': %q is ambiguous (%d matches)", name, value, len(matches)),
		"candidates: "+joinCandidates(matches),
		fmt.Sprintf("disambiguate with id:<n>, e.g. id:%d", matches[0].id))
}

func joinCandidates(refs []namedRef) string {
	parts := make([]string, 0, len(refs))
	for _, r := range refs {
		s := fmt.Sprintf("%d %s", r.id, r.name)
		if r.note != "" {
			s += " (" + r.note + ")"
		}
		parts = append(parts, s)
	}
	return strings.Join(parts, ", ")
}

// filterExact keeps refs whose name matches the target case-insensitively.
func filterExact(refs []namedRef, target string) []namedRef {
	var out []namedRef
	for _, r := range refs {
		if strings.EqualFold(r.name, target) {
			out = append(out, r)
		}
	}
	return out
}

func refNames(refs []namedRef) []string {
	out := make([]string, 0, len(refs))
	for _, r := range refs {
		out = append(out, r.name)
	}
	return out
}

// splitMulti splits a multi-value (array dataType) value on commas, trimming and
// dropping empties.
func splitMulti(value string) []string {
	var out []string
	for _, p := range strings.Split(value, ",") {
		if t := strings.TrimSpace(p); t != "" {
			out = append(out, t)
		}
	}
	return out
}

// closestName suggests a candidate for a mistyped name, case-insensitively (NORM-60,
// PO 2026-12-07). First a candidate that starts with the input, then one that contains
// it; within a step the shortest wins, then candidate order; a one-character input skips
// this step. Otherwise the smallest edit distance, at most one edit per three characters
// of the input, rounded up, between 1 and 3. Otherwise "".
func closestName(target string, candidates []string) string {
	target = strings.ToLower(strings.TrimSpace(target))
	if target == "" {
		return ""
	}
	length := len([]rune(target))
	if length > 1 {
		for _, matches := range []func(string) bool{
			func(c string) bool { return strings.HasPrefix(c, target) },
			func(c string) bool { return strings.Contains(c, target) },
		} {
			best := ""
			for _, c := range candidates {
				if matches(strings.ToLower(c)) && (best == "" || len([]rune(c)) < len([]rune(best))) {
					best = c
				}
			}
			if best != "" {
				return best
			}
		}
	}
	limit := min(max((length+2)/3, 1), 3)
	best, bestD := "", limit+1
	for _, c := range candidates {
		if d := levenshtein(target, strings.ToLower(c)); d < bestD {
			best, bestD = c, d
		}
	}
	return best
}

func levenshtein(a, b string) int {
	la, lb := len(a), len(b)
	prev := make([]int, lb+1)
	for j := 0; j <= lb; j++ {
		prev[j] = j
	}
	for i := 1; i <= la; i++ {
		cur := make([]int, lb+1)
		cur[0] = i
		for j := 1; j <= lb; j++ {
			cost := 1
			if a[i-1] == b[j-1] {
				cost = 0
			}
			cur[j] = minInt(cur[j-1]+1, minInt(prev[j]+1, prev[j-1]+cost))
		}
		prev = cur
	}
	return prev[lb]
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}
