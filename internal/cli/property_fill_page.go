package cli

import (
	"context"
	"fmt"

	"github.com/42BV/normatik-cli/internal/api"
)

// build is the page form filler: it turns a (descriptor, rawValue) pair into a
// PropertyValueForm by setting exactly one field according to the dataType. The
// tokens are resolved by the shared resolution in property_tokens.go.
func (pd propertyDispatcher) build(ctx context.Context, desc api.PropertyDescriptorResult, name, rawValue string) (api.PropertyValueForm, *propFlagError) {
	form := api.PropertyValueForm{PropertyDescriptorId: desc.Id}
	if desc.DataType == "" {
		return form, invalidRequest(fmt.Sprintf("property '%s' has no dataType in the metadata", name))
	}
	dt := desc.DataType
	switch dt {
	case api.PropertyDescriptorResultDataTypeTEXT, api.PropertyDescriptorResultDataTypeMARKDOWN:
		v := rawValue
		form.TextValue = &v
	case api.PropertyDescriptorResultDataTypeENUM:
		id, err := pd.resolveEnum(ctx, desc.DomainEnumId, name, rawValue)
		if err != nil {
			return form, err
		}
		form.EnumValueId = &id
	case api.PropertyDescriptorResultDataTypeENUMLIST:
		ids, err := pd.resolveEnumList(ctx, desc.DomainEnumId, name, rawValue)
		if err != nil {
			return form, err
		}
		form.EnumValueIds = &ids
	case api.PropertyDescriptorResultDataTypeDATE:
		d, err := parseDate(name, rawValue)
		if err != nil {
			return form, err
		}
		form.DateValue = d
	case api.PropertyDescriptorResultDataTypeDATETIME:
		v, err := pd.formatDateTime(name, rawValue)
		if err != nil {
			return form, err
		}
		form.DateTimeValue = &v
	case api.PropertyDescriptorResultDataTypeNUMBER:
		percentage := desc.NumberFormat != nil && *desc.NumberFormat == api.PropertyDescriptorResultNumberFormatPERCENTAGE
		f, err := parseNumber(name, rawValue, desc.MinValue, desc.MaxValue, percentage)
		if err != nil {
			return form, err
		}
		form.NumericValue = &f
	case api.PropertyDescriptorResultDataTypePAGEOUTGOING:
		ids, err := pd.resolvePages(ctx, desc.AllowedPageTypeId, desc.AllowedPageTypeName, name, rawValue)
		if err != nil {
			return form, err
		}
		form.PageReferenceIds = &ids
	case api.PropertyDescriptorResultDataTypePAGETYPE:
		id, err := pd.resolvePageType(ctx, name, rawValue)
		if err != nil {
			return form, err
		}
		form.SelectedPageTypeId = &id
	case api.PropertyDescriptorResultDataTypeUSERLIST:
		links, err := pd.resolveUsers(ctx, name, rawValue)
		if err != nil {
			return form, err
		}
		form.UserLinks = &links
	case api.PropertyDescriptorResultDataTypeASSETREFERENCE:
		ids, err := pd.resolveAssets(ctx, name, rawValue)
		if err != nil {
			return form, err
		}
		form.AssetIds = &ids
	case api.PropertyDescriptorResultDataTypeURL:
		return form, unsupportedDataType(name, string(dt), "pages")
	case api.PropertyDescriptorResultDataTypeCALCULATED,
		api.PropertyDescriptorResultDataTypeCONDITIONALENUM,
		api.PropertyDescriptorResultDataTypePAGEINCOMING,
		api.PropertyDescriptorResultDataTypePAGESELECTOR,
		api.PropertyDescriptorResultDataTypePROPERTYCHAIN,
		api.PropertyDescriptorResultDataTypePARENTPAGE:
		return form, readOnlyError(name, string(dt))
	}
	return form, nil
}
