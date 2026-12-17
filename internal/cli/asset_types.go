package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/42BV/normatik-cli/internal/api"
	"github.com/42BV/normatik-cli/internal/client"
	"github.com/42BV/normatik-cli/internal/command"
	"github.com/42BV/normatik-cli/internal/render"
	"github.com/42BV/normatik-cli/internal/weburl"
	"github.com/spf13/cobra"
)

// init registers the asset-schemas, asset-types and asset-property-descriptors
// groups. Like assets they are global: no --space and no --expand on any leaf.
func init() {
	command.Register(newAssetSchemasCmd)
	command.Register(newAssetTypesCmd)
	command.Register(newAssetPropertyDescriptorsCmd)
}

func newAssetSchemasCmd() *cobra.Command {
	c := assetParent("asset-schemas", "Asset schemas (list, create, update, delete, access)")
	list := &cobra.Command{
		Use: "list", Short: "List the asset schemas", Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return runList(cmd, "normatik asset-schemas list", func(d *command.Deps) ([]byte, *client.APIError) {
				return d.Client.ListAssetSchemas(cmd.Context())
			}, "id", "name", "keyPrefix", "keysIssued", "version")
		},
	}
	c.AddCommand(list, newAssetSchemasAccessCmd())
	addAssetSchemasWrites(c)
	return c
}

func newAssetTypesCmd() *cobra.Command {
	c := assetParent("asset-types", "Asset types (list, get, describe-properties, create, update, delete)")
	list := &cobra.Command{
		Use: "list", Short: "List the asset types of every schema as an indented tree", Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			const invocation = "normatik asset-types list"
			d, err := command.Build(cmd)
			if err != nil {
				return err
			}
			body, apiErr := d.Client.ListAssetTypes(cmd.Context())
			if apiErr != nil {
				return command.RenderError(d.Printer, apiErr, invocation)
			}
			if d.Printer.Mode == render.JSON {
				d.Printer.List(body)
				return nil
			}
			var roots []api.AssetTypeResult
			if err := json.Unmarshal(body, &roots); err != nil {
				return command.RenderError(d.Printer, &client.APIError{Body: body, Malformed: true}, invocation)
			}
			rows, _ := json.Marshal(assetTypeRows(roots, 0, nil))
			d.Printer.List(rows, "id", "name", "abstract", "schema")
			return nil
		},
	}
	get := &cobra.Command{
		Use: "get <id>", Short: "Get an asset type", Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			id, err := idArg(cmd, args[0])
			if err != nil {
				return command.Handled(2)
			}
			return runObjectURL(cmd, "normatik asset-types get", weburl.AssetList(id), func(d *command.Deps) ([]byte, *client.APIError) {
				return d.Client.GetAssetType(cmd.Context(), id)
			}, "id", "name", "abstractType", "parentId", "assetSchemaId")
		},
	}
	command.URLFlag(get)
	describe := &cobra.Command{
		Use:   "describe-properties <id>",
		Short: "Describe an asset type's properties (name, dataType, required, multiple, example)",
		Long: "Lists the properties of the asset type, inherited ones included, with a ready-to-paste\n" +
			"--property example for assets create and assets update.\n" +
			"A NUMBER takes a JSON number, such as 12 or 1250000.50; +5, .5 and 5. are refused.",
		Example: "  normatik asset-types describe-properties 3\n" +
			"  normatik asset-types describe-properties 3 --output json",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			const invocation = "normatik asset-types describe-properties"
			id, err := idArg(cmd, args[0])
			if err != nil {
				return command.Handled(2)
			}
			d, err := command.Build(cmd)
			if err != nil {
				return err
			}
			descriptors, apiErr := fetchAssetDescriptors(cmd.Context(), d.Client, id)
			if apiErr != nil {
				return command.RenderError(d.Printer, apiErr, invocation)
			}
			lookup := newCachingLookup(newClientLookup(d.Client, ""))
			rows := make([]assetPropertyRow, 0, len(descriptors))
			for _, desc := range descriptors {
				var enumValues []enumValue
				if desc.DataType == api.AssetPropertyDescriptorResultDataTypeENUM && desc.DomainEnumId != nil {
					values, err := lookup.EnumValues(cmd.Context(), *desc.DomainEnumId)
					var apiErr *client.APIError
					if isDecodedRateLimit(err) && errors.As(err, &apiErr) {
						return command.RenderError(d.Printer, apiErr, invocation)
					}
					enumValues = values
				}
				rows = append(rows, assetPropertyRow{
					Name:     desc.Name,
					DataType: string(desc.DataType),
					Required: desc.Required,
					Multiple: desc.Multiple,
					Example:  assetPropertyExample(desc, enumValues),
				})
			}
			body, _ := json.Marshal(rows)
			d.Printer.List(body, "name", "dataType", "required", "multiple", "example")
			return nil
		},
	}
	c.AddCommand(list, get, describe)
	addAssetTypesWrites(c)
	return c
}

// assetTypeRow is one row of asset-types list: the name is indented by two
// spaces per level, so the tree reads as one table.
type assetTypeRow struct {
	ID       int64  `json:"id"`
	Name     string `json:"name"`
	Abstract bool   `json:"abstract"`
	Schema   int64  `json:"schema"`
}

// assetTypeRows flattens the type tree depth-first in the order of the server.
func assetTypeRows(types []api.AssetTypeResult, depth int, rows []assetTypeRow) []assetTypeRow {
	for _, t := range types {
		rows = append(rows, assetTypeRow{ID: t.Id, Name: strings.Repeat("  ", depth) + t.Name, Abstract: t.AbstractType, Schema: t.AssetSchemaId})
		rows = assetTypeRows(t.Children, depth+1, rows)
	}
	return rows
}

// fetchAssetDescriptors loads the effective properties of an asset type, the
// metadata for --property on assets and for describe-properties.
func fetchAssetDescriptors(ctx context.Context, c *client.Client, typeID int64) ([]api.AssetPropertyDescriptorResult, *client.APIError) {
	body, apiErr := c.ListAssetTypePropertyDescriptors(ctx, typeID)
	if apiErr != nil {
		return nil, apiErr
	}
	var descriptors []api.AssetPropertyDescriptorResult
	if err := json.Unmarshal(body, &descriptors); err != nil {
		return nil, &client.APIError{Body: body, Malformed: true}
	}
	return descriptors, nil
}

// assetPropertyRow is one row of asset-types describe-properties.
type assetPropertyRow struct {
	Name     string `json:"name"`
	DataType string `json:"dataType"`
	Required bool   `json:"required"`
	Multiple bool   `json:"multiple"`
	Example  string `json:"example,omitempty"`
}

// assetPropertyExample is a --property example that the asset filler
// (buildAsset) accepts, or "" for a data type it refuses. An ENUM uses its
// first value when the enum could be read.
func assetPropertyExample(desc api.AssetPropertyDescriptorResult, enumValues []enumValue) string {
	var value string
	switch desc.DataType {
	case api.AssetPropertyDescriptorResultDataTypeTEXT:
		value = "some text"
	case api.AssetPropertyDescriptorResultDataTypeENUM:
		value = "<enum value>"
		if len(enumValues) > 0 {
			value = enumValues[0].value
		}
	case api.AssetPropertyDescriptorResultDataTypeDATE:
		value = "2026-07-01"
	case api.AssetPropertyDescriptorResultDataTypeDATETIME:
		value = "2026-07-01T09:00:00"
	case api.AssetPropertyDescriptorResultDataTypeNUMBER:
		value = "1"
	case api.AssetPropertyDescriptorResultDataTypeUSERLIST:
		value = "email:user@example.com"
	case api.AssetPropertyDescriptorResultDataTypeURL:
		value = "https://example.com"
	case api.AssetPropertyDescriptorResultDataTypePAGEOUTGOING:
		value = "id:123"
	case api.AssetPropertyDescriptorResultDataTypeASSETREFERENCE:
		value = "key:CMDB-1"
	case api.AssetPropertyDescriptorResultDataTypeMARKDOWN,
		api.AssetPropertyDescriptorResultDataTypeENUMLIST,
		api.AssetPropertyDescriptorResultDataTypePAGETYPE,
		api.AssetPropertyDescriptorResultDataTypeCALCULATED,
		api.AssetPropertyDescriptorResultDataTypeCONDITIONALENUM,
		api.AssetPropertyDescriptorResultDataTypePAGEINCOMING,
		api.AssetPropertyDescriptorResultDataTypePAGESELECTOR,
		api.AssetPropertyDescriptorResultDataTypePROPERTYCHAIN,
		api.AssetPropertyDescriptorResultDataTypePARENTPAGE:
		return ""
	}
	if value == "" {
		return ""
	}
	return fmt.Sprintf("--property %q", desc.Name+"="+value)
}
