package cli

// Property-flag parsing + per-dataType dispatch for `pages create`'s repeatable
// `--property "name=value"` / `--unset-property name` flags. The logic is kept
// here (not inlined in pages.go) so the later `pages update` ticket can reuse the
// exact same grammar, dispatch table and lookups.
//
// The dispatch resolves a property NAME (case-insensitive) to its descriptor in
// the page type's effective metadata, then sets EXACTLY ONE field on the
// generated PropertyValueForm by dataType. Six dataTypes are read-only and are
// rejected client-side. Name->id lookups (enum value, page, page-type, user,
// asset key) go through the propertyLookup interface so they can be faked in
// unit tests. The token resolution lives in property_tokens.go and the two form
// fillers in property_fill_page.go and property_fill_asset.go (D-API-18).

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/42BV/normatik-cli/internal/api"
	"github.com/42BV/normatik-cli/internal/client"
	"github.com/42BV/normatik-cli/internal/render"
)

// ---- error type ----------------------------------------------------------

// propFlagError is a client-side validation failure for property flags. It
// carries the errorCode label, the primary detail line, optional indented extra
// lines (valid-values / did-you-mean / candidates) and the process exit code.
type propFlagError struct {
	code   string
	detail string
	extra  []string
	exit   int
	cause  error
}

func (e *propFlagError) Error() string { return e.code + ": " + e.detail }

func (e *propFlagError) Unwrap() error { return e.cause }

func usageError(detail string) *propFlagError {
	return &propFlagError{code: "USAGE", detail: detail, exit: 2}
}

// invalidRequest mirrors the server's INVALID_REQUEST class (exit 3).
func invalidRequest(detail string, extra ...string) *propFlagError {
	return &propFlagError{code: "INVALID_REQUEST", detail: detail, extra: extra, exit: 3}
}

// ---- parsing -------------------------------------------------------------

// propertyAssignment is one parsed `--property name=value` pair. value is the
// verbatim right-hand side (an empty string is a legitimate "set empty value").
type propertyAssignment struct {
	name  string
	value string
}

// parseAssignments splits each `--property` string on the FIRST `=` so that `=`
// is allowed inside the value. A string without any `=` is a usage error.
func parseAssignments(props []string) ([]propertyAssignment, *propFlagError) {
	out := make([]propertyAssignment, 0, len(props))
	for _, raw := range props {
		parts := strings.SplitN(raw, "=", 2)
		if len(parts) != 2 {
			return nil, usageError(fmt.Sprintf("--property %q must be in name=value form", raw))
		}
		name := strings.TrimSpace(parts[0])
		if name == "" {
			return nil, usageError(fmt.Sprintf("--property %q has an empty name", raw))
		}
		out = append(out, propertyAssignment{name: name, value: parts[1]})
	}
	return out, nil
}

// ---- lookups (faked in tests) -------------------------------------------

type enumValue struct {
	id    int64
	value string
}

// namedRef is an id+name candidate; note carries a secondary label (e.g. a
// page's pageTypeName) used only in candidate/ambiguity messages.
type namedRef struct {
	id   int64
	name string
	note string
}

// propertyLookup abstracts the network name->id resolutions so the dispatch is
// unit-testable with a stub.
type propertyLookup interface {
	EnumValues(ctx context.Context, domainEnumID int64) ([]enumValue, error)
	PagesByName(ctx context.Context, name string, allowedPageTypeID *int64) ([]namedRef, error)
	PageTypesByName(ctx context.Context, name string) ([]namedRef, error)
	UsersByEmail(ctx context.Context, email string) ([]namedRef, error)
	AssetByKey(ctx context.Context, key string) (int64, error)
}

// clientLookup is the production propertyLookup backed by the API client.
type clientLookup struct {
	c *client.Client
	// space scopes page-name resolution: names are unique per space, not globally.
	space    string
	ptCache  []namedRef
	ptLoaded bool
}

func newClientLookup(c *client.Client, space string) *clientLookup {
	return &clientLookup{c: c, space: space}
}

// cachingLookup memoizes name->id resolutions for the lifetime of a single
// command so that two properties needing the same enum / page-search / user-search
// trigger at most one client call per key (enum by domainEnumID, page by
// name+allowedPageTypeID, user by email). PageTypesByName is already cached by the
// underlying clientLookup and AssetByKey is not cached; both are delegated unchanged.
type cachingLookup struct {
	inner propertyLookup
	enums map[int64][]enumValue
	pages map[string][]namedRef
	users map[string][]namedRef
}

func newCachingLookup(inner propertyLookup) *cachingLookup {
	return &cachingLookup{
		inner: inner,
		enums: map[int64][]enumValue{},
		pages: map[string][]namedRef{},
		users: map[string][]namedRef{},
	}
}

func (l *cachingLookup) EnumValues(ctx context.Context, domainEnumID int64) ([]enumValue, error) {
	if v, ok := l.enums[domainEnumID]; ok {
		return v, nil
	}
	v, err := l.inner.EnumValues(ctx, domainEnumID)
	if err != nil {
		return nil, err
	}
	l.enums[domainEnumID] = v
	return v, nil
}

func (l *cachingLookup) PagesByName(ctx context.Context, name string, allowedPageTypeID *int64) ([]namedRef, error) {
	key := name + "|"
	if allowedPageTypeID != nil {
		key += strconv.FormatInt(*allowedPageTypeID, 10)
	}
	if v, ok := l.pages[key]; ok {
		return v, nil
	}
	v, err := l.inner.PagesByName(ctx, name, allowedPageTypeID)
	if err != nil {
		return nil, err
	}
	l.pages[key] = v
	return v, nil
}

func (l *cachingLookup) PageTypesByName(ctx context.Context, name string) ([]namedRef, error) {
	return l.inner.PageTypesByName(ctx, name)
}

func (l *cachingLookup) UsersByEmail(ctx context.Context, email string) ([]namedRef, error) {
	if v, ok := l.users[email]; ok {
		return v, nil
	}
	v, err := l.inner.UsersByEmail(ctx, email)
	if err != nil {
		return nil, err
	}
	l.users[email] = v
	return v, nil
}

func (l *cachingLookup) AssetByKey(ctx context.Context, key string) (int64, error) {
	return l.inner.AssetByKey(ctx, key)
}

func (l *clientLookup) AssetByKey(ctx context.Context, key string) (int64, error) {
	id, _, apiErr := fetchAssetByKey(ctx, l.c, key)
	if apiErr != nil {
		return 0, apiErr
	}
	return id, nil
}

func (l *clientLookup) EnumValues(ctx context.Context, domainEnumID int64) ([]enumValue, error) {
	body, apiErr := l.c.GetDomainEnum(ctx, domainEnumID)
	if apiErr != nil {
		return nil, apiErr
	}
	var de api.DomainEnumResult
	if err := json.Unmarshal(body, &de); err != nil {
		return nil, err
	}
	out := make([]enumValue, 0, len(de.Values))
	for _, v := range de.Values {
		out = append(out, enumValue{id: v.Id, value: v.Value})
	}
	return out, nil
}

func (l *clientLookup) PagesByName(ctx context.Context, name string, allowedPageTypeID *int64) ([]namedRef, error) {
	// size 200 == backend maxPageSize: fetch the candidate set in one call so an exact
	// name match is never silently dropped beyond a small first page.
	body, apiErr := l.c.SearchPages(ctx, name, 1, 200, allowedPageTypeID, l.space)
	if apiErr != nil {
		return nil, apiErr
	}
	var res api.PagePageSearchResult
	if err := json.Unmarshal(body, &res); err != nil {
		return nil, err
	}
	var out []namedRef
	if res.Content != nil {
		for _, p := range *res.Content {
			out = append(out, namedRef{id: p.Id, name: p.Name, note: derefStr(p.PageTypeName)})
		}
	}
	return out, nil
}

func (l *clientLookup) PageTypesByName(ctx context.Context, _ string) ([]namedRef, error) {
	if l.ptLoaded {
		return l.ptCache, nil
	}
	body, apiErr := l.c.ListPageTypes(ctx)
	if apiErr != nil {
		return nil, apiErr
	}
	var pts []api.PageTypeResult
	if err := unmarshalList(body, &pts); err != nil {
		return nil, err
	}
	out := make([]namedRef, 0, len(pts))
	for _, p := range pts {
		out = append(out, namedRef{id: p.Id, name: p.Name})
	}
	l.ptCache, l.ptLoaded = out, true
	return out, nil
}

func (l *clientLookup) UsersByEmail(ctx context.Context, email string) ([]namedRef, error) {
	body, apiErr := l.c.SearchUsers(ctx, email, 1, 200, nil)
	if apiErr != nil {
		return nil, apiErr
	}
	var users []api.UserResult
	if err := unmarshalList(body, &users); err != nil {
		return nil, err
	}
	var out []namedRef
	for _, u := range users {
		out = append(out, namedRef{id: u.Id, name: u.Email})
	}
	return out, nil
}

// unmarshalList tolerates either a bare JSON array or a Page<T> envelope
// ({"content":[...]}) so list endpoints with differing shapes both decode.
func unmarshalList[T any](body []byte, dst *[]T) error {
	if json.Unmarshal(body, dst) == nil && *dst != nil {
		return nil
	}
	var env struct {
		Content []T `json:"content"`
	}
	if err := json.Unmarshal(body, &env); err != nil {
		return err
	}
	*dst = env.Content
	return nil
}

// ---- dataType classification --------------------------------------------

// writableDataType reports whether a dataType can be set via --property. The six
// read-only types are derived/computed server-side.
func writableDataType(dt api.PropertyDescriptorResultDataType) bool {
	switch dt {
	case api.PropertyDescriptorResultDataTypeTEXT,
		api.PropertyDescriptorResultDataTypeMARKDOWN,
		api.PropertyDescriptorResultDataTypeENUM,
		api.PropertyDescriptorResultDataTypeDATE,
		api.PropertyDescriptorResultDataTypeDATETIME,
		api.PropertyDescriptorResultDataTypeNUMBER,
		api.PropertyDescriptorResultDataTypePAGEOUTGOING,
		api.PropertyDescriptorResultDataTypePAGETYPE,
		api.PropertyDescriptorResultDataTypeUSERLIST,
		api.PropertyDescriptorResultDataTypeASSETREFERENCE,
		api.PropertyDescriptorResultDataTypeENUMLIST:
		return true
	case api.PropertyDescriptorResultDataTypeURL, // asset types only
		api.PropertyDescriptorResultDataTypeCALCULATED,
		api.PropertyDescriptorResultDataTypeCONDITIONALENUM,
		api.PropertyDescriptorResultDataTypePAGEINCOMING,
		api.PropertyDescriptorResultDataTypePAGESELECTOR,
		api.PropertyDescriptorResultDataTypePROPERTYCHAIN,
		api.PropertyDescriptorResultDataTypePARENTPAGE:
		return false
	}
	return false
}

// lookupHint describes how a writable property's value is interpreted, for the
// `describe-properties` discovery output.
func lookupHint(desc api.PropertyDescriptorResult) string {
	dt := desc.DataType
	switch dt {
	case api.PropertyDescriptorResultDataTypeTEXT:
		return "free text"
	case api.PropertyDescriptorResultDataTypeMARKDOWN:
		return "markdown text"
	case api.PropertyDescriptorResultDataTypeENUM:
		if desc.DomainEnumName != nil {
			return "enum display value (enum: " + *desc.DomainEnumName + ")"
		}
		return "enum display value"
	case api.PropertyDescriptorResultDataTypeENUMLIST:
		hint := "enum display value or id:<n>, comma-separated (replaces the whole list)"
		if desc.DomainEnumName != nil {
			hint += " (enum: " + *desc.DomainEnumName + ")"
		}
		return hint
	case api.PropertyDescriptorResultDataTypeDATE:
		return "YYYY-MM-DD"
	case api.PropertyDescriptorResultDataTypeDATETIME:
		return "YYYY-MM-DDTHH:MM:SS (zone via --timezone)"
	case api.PropertyDescriptorResultDataTypeNUMBER:
		if desc.NumberFormat != nil && *desc.NumberFormat == api.PropertyDescriptorResultNumberFormatPERCENTAGE {
			return "number as percent, e.g. 12.5" + rangeSuffix(desc) + decimalsSuffix(desc)
		}
		return "number" + rangeSuffix(desc) + decimalsSuffix(desc)
	case api.PropertyDescriptorResultDataTypePAGEOUTGOING:
		if desc.AllowedPageTypeName != nil {
			return "page name or id:<n>, comma-separated (replaces the whole list; allowed type: " + *desc.AllowedPageTypeName + ")"
		}
		return "page name or id:<n>, comma-separated (replaces the whole list)"
	case api.PropertyDescriptorResultDataTypePAGETYPE:
		return "page-type name or id:<n>"
	case api.PropertyDescriptorResultDataTypeUSERLIST:
		return "user email or ext:<name>, comma-separated (replaces the whole list)"
	case api.PropertyDescriptorResultDataTypeASSETREFERENCE:
		return "asset ids or keys (id:<n> or key:<KEY>, comma-separated, in order). An empty value clears only the visible links; --unset-property removes every link, including frozen ones"
	case api.PropertyDescriptorResultDataTypeCALCULATED,
		api.PropertyDescriptorResultDataTypeCONDITIONALENUM,
		api.PropertyDescriptorResultDataTypePAGEINCOMING,
		api.PropertyDescriptorResultDataTypePAGESELECTOR,
		api.PropertyDescriptorResultDataTypePROPERTYCHAIN,
		api.PropertyDescriptorResultDataTypePARENTPAGE:
		return "read-only (computed/derived)"
	}
	return ""
}

func rangeSuffix(desc api.PropertyDescriptorResult) string {
	if desc.MinValue == nil && desc.MaxValue == nil {
		return ""
	}
	lo, hi := "", ""
	if desc.MinValue != nil {
		lo = trimFloat(float64(*desc.MinValue))
	}
	if desc.MaxValue != nil {
		hi = trimFloat(float64(*desc.MaxValue))
	}
	return fmt.Sprintf(" [%s, %s]", dashEmpty(lo), dashEmpty(hi))
}

// decimalsSuffix appends the descriptor's display precision to a NUMBER hint. This
// is a presentation hint only: it says how many fractional digits the value is
// SHOWN with, not how many the caller may type. The backend does not enforce it,
// so a value like 12.5 is accepted even when the display precision is 0.
func decimalsSuffix(desc api.PropertyDescriptorResult) string {
	if desc.Decimals == nil {
		return ""
	}
	return fmt.Sprintf(" (display: %d decimals)", *desc.Decimals)
}

// describeEnumValues resolves an ENUM descriptor's allowed display values for the
// self-contained describe-properties output. It degrades to nil (no values) when
// the descriptor is not an enum, carries no domain enum id, or the lookup fails
// with a permission/transport error — the caller still shows the enum name from
// the hint. A decoded 429 is returned so describe-properties cannot swallow it.
func describeEnumValues(ctx context.Context, lookup propertyLookup, desc api.PropertyDescriptorResult) ([]string, error) {
	if (desc.DataType != api.PropertyDescriptorResultDataTypeENUM && desc.DataType != api.PropertyDescriptorResultDataTypeENUMLIST) || desc.DomainEnumId == nil {
		return nil, nil
	}
	values, err := lookup.EnumValues(ctx, *desc.DomainEnumId)
	if err != nil {
		if isDecodedRateLimit(err) {
			return nil, err
		}
		return nil, nil
	}
	out := make([]string, 0, len(values))
	for _, v := range values {
		out = append(out, v.value)
	}
	return out, nil
}

// describeHint builds the human-readable lookup hint, folding the resolved enum
// values inline so the table output stays self-contained (arrays render as "…" in
// table cells, so the values must live in the hint string).
func describeHint(desc api.PropertyDescriptorResult, enumValues []string) string {
	hint := lookupHint(desc)
	if len(enumValues) > 0 && (desc.DataType == api.PropertyDescriptorResultDataTypeENUM || desc.DataType == api.PropertyDescriptorResultDataTypeENUMLIST) {
		hint += "; values: " + render.JoinNames(enumValues)
	}
	return hint
}

// describeExample returns a ready-to-paste `--property "name=value"` string for a
// writable descriptor so an agent can construct a call without a second command.
// Read-only descriptors return "" (no example).
func describeExample(desc api.PropertyDescriptorResult, enumValues []string) string {
	name := desc.Name
	switch desc.DataType {
	case api.PropertyDescriptorResultDataTypeTEXT:
		return name + "=some text"
	case api.PropertyDescriptorResultDataTypeMARKDOWN:
		return name + "=**markdown** text"
	case api.PropertyDescriptorResultDataTypeENUM:
		if len(enumValues) > 0 {
			return name + "=" + enumValues[0]
		}
		return name + "=<enum value>"
	case api.PropertyDescriptorResultDataTypeENUMLIST:
		switch len(enumValues) {
		case 0:
			return name + "=id:1,id:2"
		case 1:
			return name + "=" + enumValues[0]
		default:
			return name + "=" + enumValues[0] + "," + enumValues[1]
		}
	case api.PropertyDescriptorResultDataTypeDATE:
		return name + "=2026-07-01"
	case api.PropertyDescriptorResultDataTypeDATETIME:
		return name + "=2026-07-01T09:00:00"
	case api.PropertyDescriptorResultDataTypeNUMBER:
		return name + "=" + numberExample(desc)
	case api.PropertyDescriptorResultDataTypePAGEOUTGOING:
		return name + "=id:123"
	case api.PropertyDescriptorResultDataTypePAGETYPE:
		return name + "=id:3"
	case api.PropertyDescriptorResultDataTypeUSERLIST:
		return name + "=email:user@example.com"
	case api.PropertyDescriptorResultDataTypeASSETREFERENCE:
		return name + "=id:1"
	case api.PropertyDescriptorResultDataTypeCALCULATED,
		api.PropertyDescriptorResultDataTypeCONDITIONALENUM,
		api.PropertyDescriptorResultDataTypePAGEINCOMING,
		api.PropertyDescriptorResultDataTypePAGESELECTOR,
		api.PropertyDescriptorResultDataTypePROPERTYCHAIN,
		api.PropertyDescriptorResultDataTypePARENTPAGE:
		return ""
	}
	return ""
}

// numberExample picks a concrete value that satisfies the descriptor's min/max
// bounds (both expressed in display units, percent for a PERCENTAGE descriptor).
func numberExample(desc api.PropertyDescriptorResult) string {
	switch {
	case desc.MinValue != nil:
		return trimFloat(float64(*desc.MinValue))
	case desc.MaxValue != nil:
		return trimFloat(float64(*desc.MaxValue))
	default:
		return "1"
	}
}

// ---- merge orchestrator --------------------------------------------------

// dispatchAssignments parses --property and dispatches each assignment against the
// descriptor metadata, returning the resulting values in input order. It is the
// shared core for both the create and update property-flag paths; the dispatcher
// (and its lookups) live here and are never duplicated per command.
func dispatchAssignments(ctx context.Context, props []string, descriptors []api.PropertyDescriptorResult, pd propertyDispatcher) ([]api.PropertyValueForm, *propFlagError) {
	assignments, perr := parseAssignments(props)
	if perr != nil {
		return nil, perr
	}
	out := make([]api.PropertyValueForm, 0, len(assignments))
	for _, a := range assignments {
		desc, ok := findDescriptor(descriptors, a.name)
		if !ok {
			return nil, unknownProperty(a.name, descriptors)
		}
		pv, derr := pd.build(ctx, *desc, a.name, a.value)
		if derr != nil {
			return nil, derr
		}
		out = append(out, pv)
	}
	return out, nil
}

// resolveUnsetIDs maps each --unset-property name to its descriptor id (an unknown
// name yields the same did-you-mean error as --property). Duplicates are dropped.
func resolveUnsetIDs(unsets []string, descriptors []api.PropertyDescriptorResult) ([]int64, *propFlagError) {
	seen := map[int64]bool{}
	ids := make([]int64, 0, len(unsets))
	for _, raw := range unsets {
		nm := strings.TrimSpace(raw)
		if nm == "" {
			return nil, usageError("--unset-property requires a property name")
		}
		desc, ok := findDescriptor(descriptors, nm)
		if !ok {
			return nil, unknownProperty(nm, descriptors)
		}
		id := desc.Id
		if !seen[id] {
			seen[id] = true
			ids = append(ids, id)
		}
	}
	return ids, nil
}

// applyPropertyFlags merges --property / --unset-property onto a base
// propertyValues slice (from -f form.json) for the CREATE path. It returns the
// merged slice sorted by descriptorId for deterministic output. base values are
// kept unless overridden or unset; unknown names and read-only types are rejected
// client-side. On create there is no stored value, so an unset simply drops the
// descriptor from the outgoing set.
func applyPropertyFlags(ctx context.Context, base []api.PropertyValueForm, props, unsets []string, descriptors []api.PropertyDescriptorResult, pd propertyDispatcher) ([]api.PropertyValueForm, *propFlagError) {
	assigned, perr := dispatchAssignments(ctx, props, descriptors, pd)
	if perr != nil {
		return nil, perr
	}
	unsetIDs, perr := resolveUnsetIDs(unsets, descriptors)
	if perr != nil {
		return nil, perr
	}

	byID := make(map[int64]api.PropertyValueForm, len(base))
	order := make([]int64, 0, len(base))
	put := func(pv api.PropertyValueForm) {
		if _, seen := byID[pv.PropertyDescriptorId]; !seen {
			order = append(order, pv.PropertyDescriptorId)
		}
		byID[pv.PropertyDescriptorId] = pv
	}
	for _, pv := range base {
		put(pv)
	}
	for _, pv := range assigned {
		put(pv)
	}
	for _, id := range unsetIDs {
		if _, seen := byID[id]; seen {
			delete(byID, id)
			order = removeID(order, id)
		}
	}

	sort.Slice(order, func(i, j int) bool { return order[i] < order[j] })
	out := make([]api.PropertyValueForm, 0, len(order))
	for _, id := range order {
		out = append(out, byID[id])
	}
	return out, nil
}

// applyPropertyFlagsPatch merges --property / --unset-property onto a base
// propertyValues slice (from -f PageEditForm) for the UPDATE/PATCH path. Unlike
// create, removal is expressed through the returned unsetPropertyDescriptorIds
// (PATCH semantics) rather than by dropping the value; a descriptor that is unset
// is also stripped from the value delta so the same PATCH never both sets and
// unsets it.
func applyPropertyFlagsPatch(ctx context.Context, base []api.PropertyValueEditForm, props, unsets []string, descriptors []api.PropertyDescriptorResult, pd propertyDispatcher) (values []api.PropertyValueEditForm, unsetIDs []int64, err *propFlagError) {
	assigned, perr := dispatchAssignments(ctx, props, descriptors, pd)
	if perr != nil {
		return nil, nil, perr
	}
	unsetIDs, perr = resolveUnsetIDs(unsets, descriptors)
	if perr != nil {
		return nil, nil, perr
	}

	byID := make(map[int64]api.PropertyValueEditForm, len(base))
	order := make([]int64, 0, len(base))
	put := func(pv api.PropertyValueEditForm) {
		if _, seen := byID[pv.PropertyDescriptorId]; !seen {
			order = append(order, pv.PropertyDescriptorId)
		}
		byID[pv.PropertyDescriptorId] = pv
	}
	for _, pv := range base {
		put(pv)
	}
	for _, pv := range assigned {
		put(toEditForm(pv))
	}
	for _, id := range unsetIDs {
		if _, seen := byID[id]; seen {
			delete(byID, id)
			order = removeID(order, id)
		}
	}

	sort.Slice(order, func(i, j int) bool { return order[i] < order[j] })
	values = make([]api.PropertyValueEditForm, 0, len(order))
	for _, id := range order {
		values = append(values, byID[id])
	}
	return values, unsetIDs, nil
}

// toEditForm maps a dispatched create-style PropertyValueForm to the PATCH edit
// form. The two shapes are identical except for EditForm's optional Id (which the
// dispatcher never sets), so every value field is carried over 1:1.
func toEditForm(pv api.PropertyValueForm) api.PropertyValueEditForm {
	return api.PropertyValueEditForm{
		PropertyDescriptorId:      pv.PropertyDescriptorId,
		TextValue:                 pv.TextValue,
		EnumValueId:               pv.EnumValueId,
		DateValue:                 pv.DateValue,
		DateTimeValue:             pv.DateTimeValue,
		NumericValue:              pv.NumericValue,
		PageReferenceIds:          pv.PageReferenceIds,
		AssetIds:                  pv.AssetIds,
		EnumValueIds:              pv.EnumValueIds,
		SelectedPageTypeId:        pv.SelectedPageTypeId,
		UserLinks:                 pv.UserLinks,
		DisplayColumns:            pv.DisplayColumns,
		NameColumnWidthPercentage: pv.NameColumnWidthPercentage,
		Version:                   pv.Version,
	}
}

// findDescriptor matches a descriptor by name, case-insensitively.
func findDescriptor(descriptors []api.PropertyDescriptorResult, name string) (*api.PropertyDescriptorResult, bool) {
	for i := range descriptors {
		if strings.EqualFold(descriptors[i].Name, name) {
			return &descriptors[i], true
		}
	}
	return nil, false
}

// unknownProperty reports an unknown property name with the writable candidates
// and a did-you-mean suggestion.
func unknownProperty(name string, descriptors []api.PropertyDescriptorResult) *propFlagError {
	var writable []string
	for _, d := range descriptors {
		if writableDataType(d.DataType) {
			writable = append(writable, d.Name)
		}
	}
	return unknownPropertyName(name, writable)
}

// unknownPropertyName is unknownProperty for a list of writable names, shared
// by the page and the asset property flags.
func unknownPropertyName(name string, writable []string) *propFlagError {
	extra := []string{fmt.Sprintf("valid values for 'property': %s", strings.Join(writable, ", "))}
	if dym := closestName(name, writable); dym != "" {
		extra = append([]string{fmt.Sprintf("did you mean '%s'?", dym)}, extra...)
	}
	return invalidRequest(fmt.Sprintf("unknown property %q", name), extra...)
}

// ---- shared formatting / utility helpers --------------------------------

func isDecodedRateLimit(err error) bool {
	var apiErr *client.APIError
	if !errors.As(err, &apiErr) {
		return false
	}
	if apiErr.Status == 429 {
		return true
	}
	return apiErr.Problem != nil && apiErr.Problem.ErrorCode == "RATE_LIMIT_EXCEEDED"
}

func removeID(ids []int64, id int64) []int64 {
	out := ids[:0]
	for _, v := range ids {
		if v != id {
			out = append(out, v)
		}
	}
	return out
}

func trimFloat(f float64) string { return strconv.FormatFloat(f, 'g', -1, 64) }

func dashEmpty(s string) string {
	if s == "" {
		return "-"
	}
	return s
}

func derefStr(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}

// f32ToF64Ptr widens an optional float32 (the descriptor's numeric bounds) to a
// float64 pointer for stable JSON output, preserving nil.
func f32ToF64Ptr(p *float32) *float64 {
	if p == nil {
		return nil
	}
	v := float64(*p)
	return &v
}

func derefEditValues(p *[]api.PropertyValueEditForm) []api.PropertyValueEditForm {
	if p == nil {
		return nil
	}
	return *p
}

// fetchPage GETs a page (raw, resolveMacros=false) and unmarshals the composite
// result. It is the update path's metadata source: the response carries
// availablePropertyDescriptors, workflowEnabled and version (no separate
// GetPageType round-trip needed).
func fetchPage(ctx context.Context, c *client.Client, id int64) (*api.PublicPageCompositeResult, *client.APIError) {
	body, apiErr := c.GetPage(ctx, id, nil, false)
	if apiErr != nil {
		return nil, apiErr
	}
	var page api.PublicPageCompositeResult
	if err := json.Unmarshal(body, &page); err != nil {
		return nil, &client.APIError{Status: 0, Body: body, Malformed: true}
	}
	return &page, nil
}

// localZoneName resolves the host IANA zone for DATE_TIME values when the user
// did not pass --timezone. Falls back through TZ, the /etc/localtime symlink and
// finally UTC.
func localZoneName() string {
	if tz := os.Getenv("TZ"); tz != "" && tz != "Local" {
		return tz
	}
	if target, err := os.Readlink("/etc/localtime"); err == nil {
		if i := strings.Index(target, "zoneinfo/"); i >= 0 {
			return target[i+len("zoneinfo/"):]
		}
	}
	if n := time.Local.String(); n != "" && n != "Local" {
		return n
	}
	return "UTC"
}
