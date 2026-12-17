package cli

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/42BV/normatik-cli/internal/api"
	"github.com/42BV/normatik-cli/internal/client"
	"github.com/42BV/normatik-cli/internal/command"
	"github.com/42BV/normatik-cli/internal/weburl"
	"github.com/spf13/cobra"
)

// addAssetsWrites registers the asset writes: create, update (PATCH only, O6),
// archive, unarchive and the permanent delete.
func addAssetsWrites(parent *cobra.Command) {
	addWriteCommands(parent, newAssetsCreateCmd(), newAssetsUpdateCmd(),
		assetRefWrite("archive", "Archive an asset", "Asset archived.", (*client.Client).ArchiveAsset),
		assetRefWrite("unarchive", "Unarchive an asset", "Asset unarchived.", (*client.Client).UnarchiveAsset),
		newAssetsDeleteCmd())
}

// assetWriteFields are the keys of the key/value output of create and update.
var assetWriteFields = []string{"id", "assetKey", "name", "version"}

func newAssetsCreateCmd() *cobra.Command {
	var name, file string
	var typeID int64
	var props []string
	cmd := &cobra.Command{
		Use:   "create",
		Short: "Create an asset (--asset-type-id, --name, --property, or -f form.json)",
		Long: "Creates an asset of an asset type. The server issues the key.\n" +
			"--property takes the property names of the type; flags override the -f form.\n" +
			"--url creates the asset first, then prints only the URL of the new asset.",
		Example: "  normatik assets create --asset-type-id 3 --name \"Mail server 2\" \\\n" +
			"      --property \"Serial number=SN-0102\" --property \"Lifecycle status=In use\"\n" +
			"  normatik assets create -f asset.json --name \"Mail server 3\"\n" +
			"  normatik asset-types describe-properties 3   # the properties you can set",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			const invocation = "normatik assets create"
			d, err := command.Build(cmd)
			if err != nil {
				return err
			}
			var form client.AssetForm
			if file != "" {
				if form, err = loadForm[client.AssetForm](file); err != nil {
					d.Printer.Message("Error [FORM]: could not read -f %q: %v", file, err)
					return command.Handled(2)
				}
			}
			if cmd.Flags().Changed("asset-type-id") {
				form.AssetTypeId = typeID
			}
			if cmd.Flags().Changed("name") {
				form.Name = name
			}
			if form.AssetTypeId == 0 || form.Name == "" {
				d.Printer.Message("Error [USAGE]: --asset-type-id and --name are required (via flags or -f form.json)")
				return command.Handled(2)
			}
			if len(props) > 0 {
				values, _, err := resolveAssetProperties(cmd, d, form.AssetTypeId, derefAssetValues(form.Values), nil, props, nil, invocation)
				if err != nil {
					return err
				}
				form.Values = &values
			}
			body, apiErr := d.Client.CreateAsset(cmd.Context(), form)
			if apiErr != nil {
				return command.RenderError(d.Printer, apiErr, invocation)
			}
			if command.PrintURL(d, cmd, weburl.Asset(responseID(body))) {
				return nil
			}
			d.Printer.Raw(body, assetWriteFields...)
			return nil
		},
	}
	cmd.Flags().Int64Var(&typeID, "asset-type-id", 0, "asset type id (required unless via -f)")
	cmd.Flags().StringVar(&name, "name", "", "asset name (required unless via -f)")
	cmd.Flags().StringArrayVar(&props, "property", nil, "set a property: \"name=value\" (repeatable; see `asset-types describe-properties`)")
	cmd.Flags().StringVarP(&file, "file", "f", "", "AssetForm JSON file (assetTypeId, name, values[]); flags override it")
	command.URLFlag(cmd)
	return cmd
}

func newAssetsUpdateCmd() *cobra.Command {
	var name, file string
	var version int64
	var props, unsets []string
	cmd := &cobra.Command{
		Use:   "update <id|KEY>",
		Short: "Update an asset with PATCH (--name, --property, --unset-property, -f); --version is required",
		Long: "Changes only what you pass: the name, the properties of --property and --unset-property. Other values stay.\n" +
			"--version is the version from `normatik assets get <id|KEY>`, passed unchanged; a stale version fails with CONCURRENT_UPDATE.\n" +
			"An argument of only digits is an asset id; anything else is an asset key.",
		Example: "  normatik assets update CMDB-57 --version 0 --property \"Lifecycle status=In repair\"\n" +
			"  normatik assets update CMDB-57 --version 2 --name \"Mail server 3\" --unset-property \"Serial number\"\n" +
			"  normatik assets update 57 -f patch.json   # AssetPatchForm with version",
		Args: assetRefArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			ref := args[0]
			invocation := "normatik assets update " + ref
			d, err := command.Build(cmd)
			if err != nil {
				return err
			}
			var form client.AssetPatchForm
			if file != "" {
				if form, err = loadForm[client.AssetPatchForm](file); err != nil {
					d.Printer.Message("Error [FORM]: could not read -f %q: %v", file, err)
					return command.Handled(2)
				}
			}
			if cmd.Flags().Changed("version") {
				form.Version = &version
			}
			// Without a change core still raises the version and writes an audit
			// entry, so refuse it like pages update does.
			if !cmd.Flags().Changed("name") && len(props) == 0 && len(unsets) == 0 && file == "" {
				d.Printer.Message("Error [USAGE]: nothing to update — pass --name, --property/--unset-property, or -f <form>")
				return command.Handled(2)
			}
			// Fail closed before any request: the version comes from an earlier
			// read, the CLI never fetches it (precedent pages update).
			if form.Version == nil {
				d.Printer.LocalError("VERSION_REQUIRED",
					"a real update requires the optimistic-lock token: pass --version (or \"version\" in the -f form)",
					fmt.Sprintf("read version from 'normatik assets get %s' and pass it unchanged as --version", ref), 2)
				return command.Handled(2)
			}
			if cmd.Flags().Changed("name") {
				form.Name = &name
			}
			withProps := len(props) > 0 || len(unsets) > 0
			id, body, apiErr := resolveAssetRef(cmd.Context(), d.Client, ref)
			// The property names need the asset type, so an id is read too.
			if apiErr == nil && body == nil && withProps {
				body, apiErr = d.Client.GetAsset(cmd.Context(), id)
			}
			if apiErr != nil {
				return command.RenderError(d.Printer, apiErr, invocation)
			}
			if withProps {
				asset, apiErr := decodeAssetHead(body)
				if apiErr != nil {
					return command.RenderError(d.Printer, apiErr, invocation)
				}
				var fileUnsets []int64
				if form.UnsetDescriptorIds != nil {
					fileUnsets = *form.UnsetDescriptorIds
				}
				values, unsetIDs, err := resolveAssetProperties(cmd, d, asset.AssetTypeId, derefAssetValues(form.Values), fileUnsets, props, unsets, invocation)
				if err != nil {
					return err
				}
				if len(values) > 0 || form.Values != nil {
					form.Values = &values
				}
				form.UnsetDescriptorIds = nil
				if len(unsetIDs) > 0 {
					form.UnsetDescriptorIds = &unsetIDs
				}
			}
			body, apiErr = d.Client.PatchAsset(cmd.Context(), id, form)
			if apiErr != nil {
				return command.RenderError(d.Printer, apiErr, invocation)
			}
			d.Printer.Raw(body, assetWriteFields...)
			return nil
		},
	}
	cmd.Flags().Int64Var(&version, "version", 0, "required: the version read from `assets get`, passed unchanged (missing → VERSION_REQUIRED, stale → CONCURRENT_UPDATE)")
	cmd.Flags().StringVar(&name, "name", "", "new name; without it the name stays")
	cmd.Flags().StringArrayVar(&props, "property", nil, "set a property: \"name=value\" (repeatable); other properties keep their value")
	cmd.Flags().StringArrayVar(&unsets, "unset-property", nil, "remove the value of a property by name (repeatable)")
	cmd.Flags().StringVarP(&file, "file", "f", "", "AssetPatchForm JSON file (name, values[], unsetDescriptorIds, version); flags override it")
	return cmd
}

// assetRefWrite builds a write on one <id|KEY> without confirmation (archive
// and unarchive are reversible). A key is read with by-key first.
func assetRefWrite(name, short, success string, fn func(*client.Client, context.Context, int64) ([]byte, *client.APIError)) *cobra.Command {
	return &cobra.Command{
		Use:   name + " <id|KEY>",
		Short: short,
		Args:  assetRefArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			invocation := "normatik assets " + name + " " + args[0]
			d, err := command.Build(cmd)
			if err != nil {
				return err
			}
			id, body, apiErr := resolveAssetRef(cmd.Context(), d.Client, args[0])
			if apiErr == nil {
				body, apiErr = fn(d.Client, cmd.Context(), id)
			}
			if apiErr != nil {
				return command.RenderError(d.Printer, apiErr, invocation)
			}
			writeResult(d, body, success)
			return nil
		},
	}
}

func newAssetsDeleteCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "delete <id|KEY>",
		Short: "Delete an archived asset PERMANENTLY (irreversible)",
		Long: "Deletes the asset for good; assets have no trash. Only an archived asset can be deleted.\n" +
			"--confirm takes the asset key, also when you pass the id: the CLI reads the asset first and compares its key.",
		Example: "  normatik assets archive CMDB-57\n" +
			"  normatik assets delete CMDB-57 --confirm=CMDB-57",
		Args: assetRefArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			invocation := "normatik assets delete " + args[0]
			d, err := command.Build(cmd)
			if err != nil {
				return err
			}
			id, body, apiErr := resolveAssetRef(cmd.Context(), d.Client, args[0])
			if apiErr == nil && body == nil {
				body, apiErr = d.Client.GetAsset(cmd.Context(), id)
			}
			if apiErr != nil {
				return command.RenderError(d.Printer, apiErr, invocation)
			}
			asset, apiErr := decodeAssetHead(body)
			if apiErr == nil && asset.AssetKey == "" {
				apiErr = &client.APIError{Body: body, Malformed: true}
			}
			if apiErr != nil {
				return command.RenderError(d.Printer, apiErr, invocation)
			}
			if e := confirmHard(cmd, d, asset.AssetKey); e != nil {
				return e
			}
			body, apiErr = d.Client.DeleteAsset(cmd.Context(), id)
			if apiErr != nil {
				return command.RenderError(d.Printer, apiErr, invocation)
			}
			writeResult(d, body, "Asset permanently deleted.")
			return nil
		},
	}
	cmd.Flags().String("confirm", "", "confirm with the asset key, such as CMDB-57, also when you pass the id (irreversible)")
	return cmd
}

func derefAssetValues(p *[]client.AssetValueForm) []client.AssetValueForm {
	if p == nil {
		return nil
	}
	return *p
}

// resolveAssetProperties merges --property and --unset-property onto the
// values and unsets of the -f form with the effective properties of the asset
// type. It only reads; a client-side error is rendered and returned as the exit.
func resolveAssetProperties(cmd *cobra.Command, d *command.Deps, typeID int64, base []client.AssetValueForm, baseUnsets []int64, props, unsets []string, invocation string) ([]client.AssetValueForm, []int64, error) {
	descriptors, apiErr := fetchAssetDescriptors(cmd.Context(), d.Client, typeID)
	if apiErr != nil {
		return nil, nil, command.RenderError(d.Printer, apiErr, invocation)
	}
	// Assets are global: page names in a page reference resolve without --space.
	pd := propertyDispatcher{lookup: newCachingLookup(newClientLookup(d.Client, "")), timezone: localZoneName()}
	values, unsetIDs, perr := applyAssetPropertyFlags(cmd.Context(), base, baseUnsets, props, unsets, descriptors, pd)
	if perr != nil {
		return nil, nil, renderPropError(d, perr, invocation)
	}
	return values, unsetIDs, nil
}

// applyAssetPropertyFlags resolves each --property with the asset filler and
// sets it over the base value of the same property, and drops a base unset of
// that property. An --unset-property drops that property from the values and
// adds its descriptor id to the unsets. Core writes the values first and
// unsets after, so a property must never be in both.
func applyAssetPropertyFlags(ctx context.Context, base []client.AssetValueForm, baseUnsets []int64, props, unsets []string, descriptors []api.AssetPropertyDescriptorResult, pd propertyDispatcher) ([]client.AssetValueForm, []int64, *propFlagError) {
	find := func(name string) (api.AssetPropertyDescriptorResult, *propFlagError) {
		var writable []string
		for _, desc := range descriptors {
			if strings.EqualFold(desc.Name, name) {
				return desc, nil
			}
			if assetPropertyExample(desc, nil) != "" {
				writable = append(writable, desc.Name)
			}
		}
		return api.AssetPropertyDescriptorResult{}, unknownPropertyName(name, writable)
	}
	assignments, perr := parseAssignments(props)
	if perr != nil {
		return nil, nil, perr
	}
	values := slices.Clone(base)
	unsetIDs := slices.Clone(baseUnsets)
	for _, a := range assignments {
		desc, perr := find(a.name)
		if perr != nil {
			return nil, nil, perr
		}
		value, perr := pd.buildAsset(ctx, desc, a.name, a.value)
		if perr != nil {
			return nil, nil, perr
		}
		values = slices.DeleteFunc(values, func(v client.AssetValueForm) bool { return v.PropertyDescriptorId == desc.Id })
		values = append(values, value)
		unsetIDs = slices.DeleteFunc(unsetIDs, func(id int64) bool { return id == desc.Id })
	}
	for _, raw := range unsets {
		name := strings.TrimSpace(raw)
		if name == "" {
			return nil, nil, usageError("--unset-property requires a property name")
		}
		desc, perr := find(name)
		if perr != nil {
			return nil, nil, perr
		}
		values = slices.DeleteFunc(values, func(v client.AssetValueForm) bool { return v.PropertyDescriptorId == desc.Id })
		if !slices.Contains(unsetIDs, desc.Id) {
			unsetIDs = append(unsetIDs, desc.Id)
		}
	}
	return values, unsetIDs, nil
}
