package cli

import (
	"context"
	"fmt"
	"strings"

	"github.com/42BV/normatik-cli/internal/api"
	"github.com/42BV/normatik-cli/internal/client"
)

// buildAsset is the asset form filler: it turns a (descriptor, rawValue) pair into an
// client.AssetValueForm by setting exactly one field according to the dataType, with the
// same token resolution as pages (D-API-18). A URL takes one link per --property;
// labels and more than one link go through -f.
func (pd propertyDispatcher) buildAsset(ctx context.Context, desc api.AssetPropertyDescriptorResult, name, rawValue string) (client.AssetValueForm, *propFlagError) {
	form := client.AssetValueForm{AssetValueForm: api.AssetValueForm{PropertyDescriptorId: desc.Id}}
	dt := desc.DataType
	switch dt {
	case api.AssetPropertyDescriptorResultDataTypeTEXT:
		v := rawValue
		form.TextValue = &v
	case api.AssetPropertyDescriptorResultDataTypeENUM:
		id, err := pd.resolveEnum(ctx, desc.DomainEnumId, name, rawValue)
		if err != nil {
			return form, err
		}
		form.EnumValueId = &id
	case api.AssetPropertyDescriptorResultDataTypeDATE:
		d, err := parseDate(name, rawValue)
		if err != nil {
			return form, err
		}
		form.DateValue = d
	case api.AssetPropertyDescriptorResultDataTypeDATETIME:
		v, err := pd.formatDateTime(name, rawValue)
		if err != nil {
			return form, err
		}
		form.DateTimeValue = &v
	case api.AssetPropertyDescriptorResultDataTypeNUMBER:
		n, err := parseExactNumber(name, rawValue)
		if err != nil {
			return form, err
		}
		form.NumericValue = &n
	case api.AssetPropertyDescriptorResultDataTypeUSERLIST:
		links, err := pd.resolveUsers(ctx, name, rawValue)
		if err != nil {
			return form, err
		}
		assetLinks := make([]api.AssetUserLinkForm, 0, len(links))
		for _, l := range links {
			assetLinks = append(assetLinks, api.AssetUserLinkForm{UserId: l.UserId, ExternalDisplayName: l.ExternalDisplayName})
		}
		form.UserLinks = &assetLinks
	case api.AssetPropertyDescriptorResultDataTypeURL:
		url := strings.TrimSpace(rawValue)
		if url == "" {
			return form, invalidRequest(fmt.Sprintf("property '%s' expects one URL, got an empty value", name),
				fmt.Sprintf("use --unset-property %s to remove the links, or -f for labels and more than one link", name))
		}
		form.Items = &[]api.AssetValueItemForm{{Url: url}}
	case api.AssetPropertyDescriptorResultDataTypePAGEOUTGOING:
		ids, err := pd.resolvePages(ctx, desc.AllowedPageTypeId, nil, name, rawValue)
		if err != nil {
			return form, err
		}
		form.PageIds = &ids
	case api.AssetPropertyDescriptorResultDataTypeASSETREFERENCE:
		ids, err := pd.resolveAssets(ctx, name, rawValue)
		if err != nil {
			return form, err
		}
		form.AssetIds = &ids
	case api.AssetPropertyDescriptorResultDataTypeMARKDOWN,
		api.AssetPropertyDescriptorResultDataTypeENUMLIST,
		api.AssetPropertyDescriptorResultDataTypePAGETYPE:
		return form, unsupportedDataType(name, string(dt), "asset types")
	case api.AssetPropertyDescriptorResultDataTypeCALCULATED,
		api.AssetPropertyDescriptorResultDataTypeCONDITIONALENUM,
		api.AssetPropertyDescriptorResultDataTypePAGEINCOMING,
		api.AssetPropertyDescriptorResultDataTypePAGESELECTOR,
		api.AssetPropertyDescriptorResultDataTypePROPERTYCHAIN,
		api.AssetPropertyDescriptorResultDataTypePARENTPAGE:
		return form, readOnlyError(name, string(dt))
	}
	return form, nil
}
