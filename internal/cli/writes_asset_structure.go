package cli

import (
	"context"
	"fmt"
	"strings"

	"github.com/42BV/normatik-cli/internal/api"
	"github.com/42BV/normatik-cli/internal/client"
	"github.com/42BV/normatik-cli/internal/command"
	"github.com/42BV/normatik-cli/internal/weburl"
	"github.com/spf13/cobra"
)

// The structure writes of the asset-schemas and asset-types groups (MR 2):
// create and update with -f like page-types, and a soft --confirm on delete
// (D-API-33).

// assetSchemaKeyRule is the help of every schema write (R16).
const assetSchemaKeyRule = "The key prefix is fixed once the first asset key is issued, and a schema with issued keys can never be deleted."

// The keys of the key/value output of the schema and type writes.
var (
	assetSchemaWriteFields = []string{"id", "name", "keyPrefix", "keysIssued", "version"}
	assetTypeWriteFields   = []string{"id", "name", "abstractType", "parentId"}
)

func addAssetSchemasWrites(parent *cobra.Command) {
	addWriteCommands(parent, newAssetSchemasCreateCmd(), newAssetSchemasUpdateCmd(), newAssetSchemasDeleteCmd())
}

func addAssetTypesWrites(parent *cobra.Command) {
	addWriteCommands(parent, newAssetTypesCreateCmd(), newAssetTypesUpdateCmd(), newAssetTypesDeleteCmd())
}

func newAssetSchemasCreateCmd() *cobra.Command {
	var file string
	var adminUsers, adminGroups []int64
	cmd := &cobra.Command{
		Use:   "create",
		Short: "Create an asset schema (-f schema.json)",
		Long: "Creates an asset schema and its abstract root asset type with the schema name.\n" +
			"The key prefix has 2 to 4 uppercase letters or digits, starting with a letter.\n" + assetSchemaKeyRule + "\n" +
			"--admin-user and --admin-group name the first Schema admins; a flag replaces the list of the -f form.\n" +
			"A new schema needs at least one Schema admin: --admin-user or --admin-group, or the lists in the -f form.\n" +
			"You don't become its Schema admin yourself: name your own user id to read and manage the new schema.",
		Example: "  normatik asset-schemas create -f schema.json --admin-user 7   # {\"name\": \"Facilities\", \"keyPrefix\": \"FAC\"}\n" +
			"  normatik asset-schemas create -f schema.json --admin-user 7 --admin-group 3",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			d, form, err := buildWithForm[api.AssetSchemaCreateForm](cmd, file)
			if err != nil {
				return err
			}
			if cmd.Flags().Changed("admin-user") {
				form.AdministratorUserIds = &adminUsers
			}
			if cmd.Flags().Changed("admin-group") {
				form.AdministratorGroupIds = &adminGroups
			}
			// Fail closed before any request: the server refuses a schema
			// without a Schema admin (NORM-441 A4) with a field error.
			if isEmptyIDList(form.AdministratorUserIds) && isEmptyIDList(form.AdministratorGroupIds) {
				d.Printer.LocalError("SCHEMA_ADMIN_REQUIRED",
					"Choose a Schema admin. Pass --admin-user or --admin-group (or administratorUserIds or administratorGroupIds in the -f form).",
					"find the id of a user with 'normatik users search' or of a group with 'normatik groups search', and pass it as --admin-user or --admin-group", 2)
				return command.Handled(2)
			}
			body, apiErr := d.Client.CreateAssetSchema(cmd.Context(), form)
			if apiErr != nil {
				return command.RenderError(d.Printer, apiErr, "normatik asset-schemas create")
			}
			d.Printer.Raw(body, assetSchemaWriteFields...)
			return nil
		},
	}
	addFormFileFlag(cmd, &file, "AssetSchemaCreateForm JSON file (name, description, keyPrefix, administratorUserIds, administratorGroupIds) (required)")
	cmd.Flags().Int64SliceVar(&adminUsers, "admin-user", nil, "Schema admin user ids (comma-separated or repeated); this or --admin-group is required")
	cmd.Flags().Int64SliceVar(&adminGroups, "admin-group", nil, "Schema admin group ids (comma-separated or repeated); this or --admin-user is required")
	return cmd
}

// isEmptyIDList says whether an optional id list of a form names no id.
func isEmptyIDList(ids *[]int64) bool {
	return ids == nil || len(*ids) == 0
}

func newAssetSchemasUpdateCmd() *cobra.Command {
	var file string
	var version int64
	cmd := &cobra.Command{
		Use:   "update <id|PREFIX>",
		Short: "Update an asset schema (-f schema.json); --version is required",
		Long: "Replaces the name, description and key prefix with the -f form.\n" +
			"--version is the version from `normatik asset-schemas list`, passed unchanged; a stale version fails with CONCURRENT_UPDATE.\n" +
			"An argument of only digits is a schema id; anything else is a key prefix, looked up in the schema list.\n" + assetSchemaKeyRule,
		Example: "  normatik asset-schemas update FAC -f schema.json --version 0\n" +
			"  normatik asset-schemas update 3 -f schema.json   # AssetSchemaForm with version",
		Args: assetSchemaRefArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			ref := args[0]
			invocation := "normatik asset-schemas update " + ref
			d, form, err := buildWithForm[api.AssetSchemaForm](cmd, file)
			if err != nil {
				return err
			}
			if cmd.Flags().Changed("version") {
				form.Version = &version
			}
			// Fail closed before any request: the version comes from the list,
			// the CLI never fetches it (precedent assets update).
			if form.Version == nil {
				d.Printer.LocalError("VERSION_REQUIRED",
					"a real update requires the optimistic-lock token: pass --version (or \"version\" in the -f form)",
					"read version from 'normatik asset-schemas list' and pass it unchanged as --version", 2)
				return command.Handled(2)
			}
			id, err := resolveAssetSchema(cmd.Context(), d, ref, invocation)
			if err != nil {
				return err
			}
			body, apiErr := d.Client.UpdateAssetSchema(cmd.Context(), *id, form)
			if apiErr != nil {
				return command.RenderError(d.Printer, apiErr, invocation)
			}
			d.Printer.Raw(body, assetSchemaWriteFields...)
			return nil
		},
	}
	cmd.Flags().Int64Var(&version, "version", 0, "required: the version read from `asset-schemas list`, passed unchanged (missing → VERSION_REQUIRED, stale → CONCURRENT_UPDATE); wins over the -f form")
	addFormFileFlag(cmd, &file, "AssetSchemaForm JSON file (name, description, keyPrefix, version) (required)")
	return cmd
}

func newAssetSchemasDeleteCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "delete <id|PREFIX>",
		Short: "Delete an asset schema and its root asset type",
		Long: "Deletes the asset schema with its abstract root asset type. A schema with asset types below the root,\n" +
			"or whose root is the allowed asset type of a property, can't be deleted either (ASSET_SCHEMA_IN_USE, exit 7).\n" +
			assetSchemaKeyRule + "\n" +
			"An argument of only digits is a schema id; anything else is a key prefix, looked up in the schema list.",
		Example: "  normatik asset-schemas delete FAC --confirm",
		Args:    assetSchemaRefArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			invocation := "normatik asset-schemas delete " + args[0]
			d, err := command.Build(cmd)
			if err != nil {
				return err
			}
			// The confirmation comes before any request, also the prefix lookup.
			if e := confirmSoft(cmd, d); e != nil {
				return e
			}
			id, err := resolveAssetSchema(cmd.Context(), d, args[0], invocation)
			if err != nil {
				return err
			}
			body, apiErr := d.Client.DeleteAssetSchema(cmd.Context(), *id)
			if apiErr != nil {
				return command.RenderError(d.Printer, apiErr, invocation)
			}
			writeResult(d, body, "Asset schema deleted.")
			return nil
		},
	}
	addSoftConfirm(cmd)
	return cmd
}

func newAssetTypesCreateCmd() *cobra.Command {
	var file string
	cmd := &cobra.Command{
		Use:   "create",
		Short: "Create an asset type below a parent (-f type.json)",
		Long: "Creates a subtype below parentId, in the asset schema of its parent. parentId is required:\n" +
			"the root asset type of a schema is created with the schema (see asset-types list).\n" +
			"Names are unique within an asset schema.\n" +
			"--url creates the asset type first, then prints only the URL of its asset list.",
		Example: "  normatik asset-types create -f type.json   # {\"name\": \"Meeting room\", \"parentId\": 40, \"abstractType\": false}",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			d, form, err := buildWithForm[api.AssetTypeForm](cmd, file)
			if err != nil {
				return err
			}
			body, apiErr := d.Client.CreateAssetType(cmd.Context(), form)
			if apiErr != nil {
				return command.RenderError(d.Printer, apiErr, "normatik asset-types create")
			}
			if command.PrintURL(d, cmd, weburl.AssetList(responseID(body))) {
				return nil
			}
			d.Printer.Raw(body, assetTypeWriteFields...)
			return nil
		},
	}
	addFormFileFlag(cmd, &file, "AssetTypeForm JSON file (name, description, abstractType, parentId) (required)")
	command.URLFlag(cmd)
	return cmd
}

func newAssetTypesUpdateCmd() *cobra.Command {
	var file string
	cmd := &cobra.Command{
		Use:   "update <id>",
		Short: "Update an asset type (-f type.json; full replacement, no version)",
		Long: "Replaces the whole asset type with the -f form: an omitted description is cleared and an omitted abstractType is false.\n" +
			"parentId must be the current parent; an asset type can't be moved.\n" +
			"There is no version: the form also overwrites a change saved after you read the asset type.\n" +
			"When two updates of the same asset type are processed at the same time, one can fail with CONCURRENT_UPDATE (exit 7):\n" +
			"read it again with `normatik asset-types get <id>`, review the change and retry.",
		Example: "  normatik asset-types get 41 -o json   # read it right before\n" +
			"  normatik asset-types update 41 -f type.json",
		Args: assetTypeIDArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			id, _ := command.ParseID(args[0])
			d, form, err := buildWithForm[api.AssetTypeForm](cmd, file)
			if err != nil {
				return err
			}
			body, apiErr := d.Client.UpdateAssetType(cmd.Context(), id, form)
			if apiErr != nil {
				return command.RenderError(d.Printer, apiErr, "normatik asset-types update "+args[0])
			}
			d.Printer.Raw(body, assetTypeWriteFields...)
			return nil
		},
	}
	addFormFileFlag(cmd, &file, "AssetTypeForm JSON file (name, description, abstractType, parentId); full replacement (required)")
	return cmd
}

func newAssetTypesDeleteCmd() *cobra.Command {
	cmd := idWrite("delete <id>", "Delete an asset type and its properties", "normatik asset-types delete", "Asset type deleted.", "soft",
		func(d *command.Deps, ctx context.Context, id int64) ([]byte, *client.APIError) {
			return d.Client.DeleteAssetType(ctx, id)
		})
	cmd.Long = "Deletes the asset type with its properties. The root asset type of a schema, an asset type with subtypes\n" +
		"or assets (archived assets included), and an asset type that is the allowed asset type of a property\n" +
		"can't be deleted (ASSET_TYPE_IN_USE, exit 7)."
	cmd.Example = "  normatik asset-types delete 41 --confirm"
	cmd.Args = assetTypeIDArgs
	return cmd
}

// addFormFileFlag registers the required -f of a structure write.
func addFormFileFlag(cmd *cobra.Command, file *string, usage string) {
	cmd.Flags().StringVarP(file, "file", "f", "", usage)
	_ = cmd.MarkFlagRequired("file")
}

// buildWithForm builds the dependencies and loads the -f form of a structure
// write; an unreadable form fails locally with exit 2.
func buildWithForm[T any](cmd *cobra.Command, file string) (*command.Deps, T, error) {
	var form T
	d, err := command.Build(cmd)
	if err != nil {
		return nil, form, err
	}
	if form, err = loadForm[T](file); err != nil {
		d.Printer.Message("Error [FORM]: could not read -f %q: %v", file, err)
		return nil, form, command.Handled(2)
	}
	return d, form, nil
}

// assetSchemaRefArgs is the Args of every command on one <id|PREFIX>: exactly
// one argument, and an empty one is refused before any request.
func assetSchemaRefArgs(cmd *cobra.Command, args []string) error {
	if err := cobra.ExactArgs(1)(cmd, args); err != nil {
		return err
	}
	if strings.TrimSpace(args[0]) == "" {
		return cmdUsageError(cmd, "the asset schema id or key prefix is empty: pass an id such as 3 or a key prefix such as CMDB")
	}
	return nil
}

// assetTypeIDArgs is the Args of the asset type writes on one <id>: exactly
// one argument, a number, checked before any request.
func assetTypeIDArgs(cmd *cobra.Command, args []string) error {
	if err := cobra.ExactArgs(1)(cmd, args); err != nil {
		return err
	}
	if _, err := command.ParseID(args[0]); err != nil {
		return cmdUsageError(cmd, fmt.Sprintf("the asset type id %q is not a number: pass an id such as 41 (see asset-types list)", args[0]))
	}
	return nil
}
