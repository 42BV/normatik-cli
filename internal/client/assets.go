package client

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"

	"github.com/42BV/normatik-cli/internal/api"
)

// SearchAssets — POST /public/v1/assets/search. The query travels in the body,
// so a long or non-ASCII query works too. Paging via pageableEditor; sorting
// only through ORDER BY in the query.
func (c *Client) SearchAssets(ctx context.Context, form api.AssetNqlSearchForm, page, size int) ([]byte, *APIError) {
	return c.DoRaw(func() (*http.Response, error) {
		return c.api.SearchAssets(ctx, &api.SearchAssetsParams{}, form, pageableEditor(page, size, nil))
	})
}

// CountHiddenSearchAssets — POST /public/v1/assets/search/hidden-count: the
// number of inactive assets the same search leaves out.
func (c *Client) CountHiddenSearchAssets(ctx context.Context, form api.AssetNqlSearchForm) (*api.AssetHiddenCountResult, *APIError) {
	return Do[api.AssetHiddenCountResult](c, func() (*http.Response, error) {
		return c.api.CountHiddenSearchAssets(ctx, form)
	})
}

// ListAssetSchemas — GET /public/v1/asset-schemas.
func (c *Client) ListAssetSchemas(ctx context.Context) ([]byte, *APIError) {
	return c.DoRaw(func() (*http.Response, error) {
		return c.api.ListAssetSchemas(ctx)
	})
}

// CreateAssetSchema — POST /public/v1/asset-schemas: also creates the abstract
// root asset type with the schema name. The create form has its own type: it
// names the first Schema admins, the update form does not.
func (c *Client) CreateAssetSchema(ctx context.Context, form api.AssetSchemaCreateForm) ([]byte, *APIError) {
	return c.DoRaw(func() (*http.Response, error) {
		return c.api.CreateAssetSchema(ctx, form)
	})
}

// UpdateAssetSchema — PUT /public/v1/asset-schemas/{id}: version is required,
// read from the schema list.
func (c *Client) UpdateAssetSchema(ctx context.Context, id int64, form api.AssetSchemaForm) ([]byte, *APIError) {
	return c.DoRaw(func() (*http.Response, error) {
		return c.api.UpdateAssetSchema(ctx, id, form)
	})
}

// DeleteAssetSchema — DELETE /public/v1/asset-schemas/{id}: 409
// ASSET_SCHEMA_IN_USE with a reason while the schema is in use.
func (c *Client) DeleteAssetSchema(ctx context.Context, id int64) ([]byte, *APIError) {
	return c.DoRaw(func() (*http.Response, error) {
		return c.api.DeleteAssetSchema(ctx, id)
	})
}

// GetAssetSchemaAccess — GET /public/v1/asset-schemas/{id}/access: the default
// access, the grants and the Schema admins (Schema admin or Site admin).
func (c *Client) GetAssetSchemaAccess(ctx context.Context, id int64) ([]byte, *APIError) {
	return c.DoRaw(func() (*http.Response, error) { return c.api.GetAssetSchemaAccess(ctx, id) })
}

// UpdateAssetSchemaAccess — PUT /public/v1/asset-schemas/{id}/access: the
// complete form replaces the access; what is missing is removed.
func (c *Client) UpdateAssetSchemaAccess(ctx context.Context, id int64, f api.AssetSchemaAccessForm) ([]byte, *APIError) {
	return c.DoRaw(func() (*http.Response, error) { return c.api.UpdateAssetSchemaAccess(ctx, id, f) })
}

// PreviewAssetSchemaAccessImpact — GET /public/v1/asset-schemas/{id}/access-impact:
// how many active users gain or lose access if this configuration is saved.
func (c *Client) PreviewAssetSchemaAccessImpact(ctx context.Context, id int64, defaultAccess string, userIDs, groupIDs []int64) ([]byte, *APIError) {
	params := &api.PreviewAssetSchemaAccessImpactParams{DefaultAccess: api.PreviewAssetSchemaAccessImpactParamsDefaultAccess(defaultAccess)}
	if len(userIDs) > 0 {
		params.UserIds = &userIDs
	}
	if len(groupIDs) > 0 {
		params.GroupIds = &groupIDs
	}
	return c.DoRaw(func() (*http.Response, error) { return c.api.PreviewAssetSchemaAccessImpact(ctx, id, params) })
}

// CreateAssetType — POST /public/v1/asset-types: a subtype below parentId.
func (c *Client) CreateAssetType(ctx context.Context, form api.AssetTypeForm) ([]byte, *APIError) {
	return c.DoRaw(func() (*http.Response, error) {
		return c.api.CreateAssetType(ctx, form)
	})
}

// UpdateAssetType — PUT /public/v1/asset-types/{id}: replaces the whole type,
// without a version.
func (c *Client) UpdateAssetType(ctx context.Context, id int64, form api.AssetTypeForm) ([]byte, *APIError) {
	return c.DoRaw(func() (*http.Response, error) {
		return c.api.UpdateAssetType(ctx, id, form)
	})
}

// DeleteAssetType — DELETE /public/v1/asset-types/{id}: 409 ASSET_TYPE_IN_USE
// while the type has subtypes or assets.
func (c *Client) DeleteAssetType(ctx context.Context, id int64) ([]byte, *APIError) {
	return c.DoRaw(func() (*http.Response, error) {
		return c.api.DeleteAssetType(ctx, id)
	})
}

// ListAssetTypes — GET /public/v1/asset-types: the type tree, roots first.
func (c *Client) ListAssetTypes(ctx context.Context) ([]byte, *APIError) {
	return c.DoRaw(func() (*http.Response, error) {
		return c.api.ListAssetTypes(ctx)
	})
}

// GetAssetType — GET /public/v1/asset-types/{id}.
func (c *Client) GetAssetType(ctx context.Context, id int64) ([]byte, *APIError) {
	return c.DoRaw(func() (*http.Response, error) {
		return c.api.GetAssetType(ctx, id)
	})
}

// ListAssetTypePropertyDescriptors — GET /public/v1/asset-types/{id}/property-descriptors:
// the effective properties of the type, inherited ones included.
func (c *Client) ListAssetTypePropertyDescriptors(ctx context.Context, id int64) ([]byte, *APIError) {
	return c.DoRaw(func() (*http.Response, error) {
		return c.api.ListAssetTypePropertyDescriptors(ctx, id)
	})
}

// ListAssetPropertyDataTypes — GET /public/v1/asset-types/{id}/property-descriptors/data-types:
// the data types a property of the asset type can have.
func (c *Client) ListAssetPropertyDataTypes(ctx context.Context, typeID int64) ([]byte, *APIError) {
	return c.DoRaw(func() (*http.Response, error) {
		return c.api.ListAssetPropertyDataTypes(ctx, typeID)
	})
}

// CreateAssetPropertyDescriptor — POST /public/v1/asset-types/{id}/property-descriptors.
func (c *Client) CreateAssetPropertyDescriptor(ctx context.Context, typeID int64, form api.AssetPropertyDescriptorForm) ([]byte, *APIError) {
	return c.DoRaw(func() (*http.Response, error) {
		return c.api.CreateAssetPropertyDescriptor(ctx, typeID, form)
	})
}

// UpdateAssetPropertyDescriptor — PUT /public/v1/asset-types/{id}/property-descriptors/{descriptorId}:
// replaces the whole property, without a version.
func (c *Client) UpdateAssetPropertyDescriptor(ctx context.Context, typeID, descriptorID int64, form api.AssetPropertyDescriptorForm) ([]byte, *APIError) {
	return c.DoRaw(func() (*http.Response, error) {
		return c.api.UpdateAssetPropertyDescriptor(ctx, typeID, descriptorID, form)
	})
}

// DeleteAssetPropertyDescriptor — DELETE /public/v1/asset-types/{id}/property-descriptors/{descriptorId}:
// permanent, also for the values on all assets of the type and its subtypes.
func (c *Client) DeleteAssetPropertyDescriptor(ctx context.Context, typeID, descriptorID int64) ([]byte, *APIError) {
	return c.DoRaw(func() (*http.Response, error) {
		return c.api.DeleteAssetPropertyDescriptor(ctx, typeID, descriptorID)
	})
}

// SetAssetPropertyDescriptorHidden — PUT /public/v1/asset-types/{id}/property-descriptors/{descriptorId}/hidden.
func (c *Client) SetAssetPropertyDescriptorHidden(ctx context.Context, typeID, descriptorID int64, hidden bool) ([]byte, *APIError) {
	return c.DoRaw(func() (*http.Response, error) {
		return c.api.SetAssetPropertyDescriptorHidden(ctx, typeID, descriptorID, api.AssetPropertyDescriptorHiddenForm{Hidden: hidden})
	})
}

// GetAssetPropertyDescriptorLayout — GET /public/v1/asset-types/{id}/property-descriptors/layout:
// every property of the type in layout order, inherited ones included.
func (c *Client) GetAssetPropertyDescriptorLayout(ctx context.Context, typeID int64) ([]byte, *APIError) {
	return c.DoRaw(func() (*http.Response, error) {
		return c.api.GetAssetPropertyDescriptorLayout(ctx, typeID)
	})
}

// UpdateAssetPropertyDescriptorLayout — PUT /public/v1/asset-types/{id}/property-descriptors/layout:
// 409 CONCURRENT_UPDATE when the inherited order changed since it was read.
func (c *Client) UpdateAssetPropertyDescriptorLayout(ctx context.Context, typeID int64, form api.AssetPropertyDescriptorLayoutForm) ([]byte, *APIError) {
	return c.DoRaw(func() (*http.Response, error) {
		return c.api.UpdateAssetPropertyDescriptorLayout(ctx, typeID, form)
	})
}

// ListAssetPropertyDefaults — GET /public/v1/asset-types/{id}/property-descriptors/defaults:
// per property the effective and the inherited default with their source.
func (c *Client) ListAssetPropertyDefaults(ctx context.Context, typeID int64) ([]byte, *APIError) {
	return c.DoRaw(func() (*http.Response, error) {
		return c.api.ListAssetPropertyDefaults(ctx, typeID)
	})
}

// DefaultValueSetForm is api.DefaultValueSetForm with numericValue as the
// number as written, like AssetValueForm: the generated *float32 rounds it,
// while core takes a BigDecimal. Without any value it is "Explicitly no
// default".
type DefaultValueSetForm struct {
	api.DefaultValueSetForm
	NumericValue *json.Number `json:"numericValue,omitempty"`
}

// SetAssetPropertyDefault — PUT /public/v1/asset-types/{id}/property-descriptors/{descriptorId}/default.
func (c *Client) SetAssetPropertyDefault(ctx context.Context, typeID, descriptorID int64, form DefaultValueSetForm) ([]byte, *APIError) {
	payload, err := json.Marshal(form)
	if err != nil {
		return nil, &APIError{Transport: err}
	}
	return c.DoRaw(func() (*http.Response, error) {
		return c.api.SetAssetPropertyDefaultWithBody(ctx, typeID, descriptorID, "application/json", bytes.NewReader(payload))
	})
}

// InheritAssetPropertyDefault — DELETE /public/v1/asset-types/{id}/property-descriptors/{descriptorId}/default:
// the type uses the inherited default again; idempotent.
func (c *Client) InheritAssetPropertyDefault(ctx context.Context, typeID, descriptorID int64) ([]byte, *APIError) {
	return c.DoRaw(func() (*http.Response, error) {
		return c.api.InheritAssetPropertyDefault(ctx, typeID, descriptorID)
	})
}

// GetAsset — GET /public/v1/assets/{id}.
func (c *Client) GetAsset(ctx context.Context, id int64) ([]byte, *APIError) {
	return c.DoRaw(func() (*http.Response, error) {
		return c.api.GetAsset(ctx, id)
	})
}

// GetAssetByKey — GET /public/v1/assets/by-key/{key}.
func (c *Client) GetAssetByKey(ctx context.Context, key string) ([]byte, *APIError) {
	return c.DoRaw(func() (*http.Response, error) {
		return c.api.GetAssetByKey(ctx, key)
	})
}

// ListAssetChanges — GET /public/v1/assets/{id}/changes: the Activity of the
// asset, newest first. Paging via pageableEditor; the route takes no sort.
func (c *Client) ListAssetChanges(ctx context.Context, id int64, page, size int) ([]byte, *APIError) {
	return c.DoRaw(func() (*http.Response, error) {
		return c.api.ListAssetChanges(ctx, id, &api.ListAssetChangesParams{}, pageableEditor(page, size, nil))
	})
}

// GetAssetNqlDocs — GET /public/v1/assets/nql/docs: one topic or all topics,
// and with type or schema the fields of that scope. The topic is a parameter,
// not a path segment.
func (c *Client) GetAssetNqlDocs(ctx context.Context, params api.GetAssetNqlDocsParams) ([]byte, *APIError) {
	return c.DoRaw(func() (*http.Response, error) {
		return c.api.GetAssetNqlDocs(ctx, &params)
	})
}

// ValidateAssetNql — POST /public/v1/assets/nql/validate: the canonical form of
// the query, without running it.
func (c *Client) ValidateAssetNql(ctx context.Context, form api.AssetNqlValidateForm) ([]byte, *APIError) {
	return c.DoRaw(func() (*http.Response, error) {
		return c.api.ValidateAssetNql(ctx, form)
	})
}

// AssetValueForm is api.AssetValueForm with numericValue as the number as
// written. The generated *float32 rounds 16777217 to 16777216 before sending,
// while core takes a BigDecimal. In encoding/json the field of this struct
// wins over the embedded field with the same name, in both directions.
type AssetValueForm struct {
	api.AssetValueForm
	NumericValue *json.Number `json:"numericValue,omitempty"`
}

// AssetForm is api.AssetForm with values of AssetValueForm.
type AssetForm struct {
	api.AssetForm
	Values *[]AssetValueForm `json:"values,omitempty"`
}

// AssetPatchForm is api.AssetPatchForm with values of AssetValueForm.
type AssetPatchForm struct {
	api.AssetPatchForm
	Values *[]AssetValueForm `json:"values,omitempty"`
}

// CreateAsset — POST /public/v1/assets.
func (c *Client) CreateAsset(ctx context.Context, form AssetForm) ([]byte, *APIError) {
	payload, err := json.Marshal(form)
	if err != nil {
		return nil, &APIError{Transport: err}
	}
	return c.DoRaw(func() (*http.Response, error) {
		return c.api.CreateAssetWithBody(ctx, "application/json", bytes.NewReader(payload))
	})
}

// PatchAsset — PATCH /public/v1/assets/{id}: values merge per descriptor,
// unsetDescriptorIds clears; version is required.
func (c *Client) PatchAsset(ctx context.Context, id int64, form AssetPatchForm) ([]byte, *APIError) {
	payload, err := json.Marshal(form)
	if err != nil {
		return nil, &APIError{Transport: err}
	}
	return c.DoRaw(func() (*http.Response, error) {
		return c.api.PatchAssetWithBody(ctx, id, "application/json", bytes.NewReader(payload))
	})
}

// ArchiveAsset — POST /public/v1/assets/{id}/archive.
func (c *Client) ArchiveAsset(ctx context.Context, id int64) ([]byte, *APIError) {
	return c.DoRaw(func() (*http.Response, error) {
		return c.api.ArchiveAsset(ctx, id)
	})
}

// UnarchiveAsset — POST /public/v1/assets/{id}/unarchive.
func (c *Client) UnarchiveAsset(ctx context.Context, id int64) ([]byte, *APIError) {
	return c.DoRaw(func() (*http.Response, error) {
		return c.api.UnarchiveAsset(ctx, id)
	})
}

// DeleteAsset — DELETE /public/v1/assets/{id}: permanent, only for an archived
// asset (409 ASSET_NOT_ARCHIVED otherwise).
func (c *Client) DeleteAsset(ctx context.Context, id int64) ([]byte, *APIError) {
	return c.DoRaw(func() (*http.Response, error) {
		return c.api.DeleteAsset(ctx, id)
	})
}
