package cli

import (
	"fmt"

	"github.com/42BV/normatik-cli/internal/api"
	"github.com/42BV/normatik-cli/internal/client"
	"github.com/42BV/normatik-cli/internal/command"
	"github.com/spf13/cobra"
)

// The group asset-property-descriptors (MR 2) manages the properties of an
// asset type, on the model of property-descriptors with --page-type-id:
// --asset-type-id is required on every leaf, structure writes take -f
// form.json and --required is the only loose flag (D-API-33). The groups
// layout and default read and set the order and the defaults of the type.

// The help of --required on create and update (D-API-30).
const assetPropertyRequiredHelp = "make the property required (true/false); overrides the form. " +
	"Turning required on does not check existing assets; their next update fails until the property has a value."

// The long help of delete, word for word from the CR (O16): the CLI asks the
// soft --confirm like property-descriptors delete and sends nothing extra.
const assetPropertyDeleteLong = "Deletes the property and its defaults on this asset type and its subtypes, and every value of it on all assets of these types, including archived and inactive assets.\n" +
	"Values are also deleted on a subtype that hides the property or has its own property with the same name.\n" +
	"This cannot be undone.\n" +
	"To look up affected assets first: normatik assets list --type <asset-type-id> --include-inactive --include-archived --nql '\"<name>\" IS NOT EMPTY'.\n" +
	"That list is incomplete: it misses a hidden property, and on a subtype with its own property of the same name it searches that property instead."

// The keys of the key/value output of create and update.
var assetPropertyWriteFields = []string{"id", "name", "dataType", "required"}

func newAssetPropertyDescriptorsCmd() *cobra.Command {
	c := assetParent("asset-property-descriptors", "Properties of an asset type (data-types, create, update, delete, visibility, layout, default)")
	c.AddCommand(newAssetPropertyDataTypesCmd())
	addWriteCommands(c, newAssetPropertyCreateCmd(), newAssetPropertyUpdateCmd(), newAssetPropertyDeleteCmd())

	visibility := parent("visibility", "Visibility of an inherited property on an asset type (set)")
	set := newAssetPropertyVisibilitySetCmd()
	// Only the writing leaf is marked, as with property-descriptors (RO2,
	// see commandtree.go), so a later reading leaf of this group stays a read.
	markWriteTree(set)
	visibility.AddCommand(set)

	layout := parent("layout", "Order of the properties of an asset type (get, set)")
	layoutSet := newAssetPropertyLayoutSetCmd()
	markWriteTree(layoutSet)
	layout.AddCommand(newAssetPropertyLayoutGetCmd(), layoutSet)

	// As with property-descriptors default: list is a read, only set and
	// clear are marked (RO2).
	defaults := parent("default", "Defaults of the properties of an asset type (list, set, clear)")
	defaultSet, defaultClear := newAssetPropertyDefaultSetCmd(), newAssetPropertyDefaultClearCmd()
	markWriteTree(defaultSet)
	markWriteTree(defaultClear)
	defaults.AddCommand(newAssetPropertyDefaultListCmd(), defaultSet, defaultClear)

	c.AddCommand(visibility, layout, defaults)
	return c
}

// The columns of layout get, the fields of AssetPropertyDescriptorResult.
var assetPropertyLayoutFields = []string{"id", "name", "assetTypeId", "hidden", "anchorDescriptorId"}

func newAssetPropertyLayoutGetCmd() *cobra.Command {
	var typeID int64
	cmd := &cobra.Command{
		Use:   "get",
		Short: "List the properties of the asset type in layout order, inherited ones included",
		Long: "Lists every property of the asset type in the order of the app, inherited properties included.\n" +
			"A property with another assetTypeId is inherited; its place among the other inherited properties is fixed.",
		Example: "  normatik asset-property-descriptors layout get --asset-type-id 41",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return runList(cmd, "normatik asset-property-descriptors layout get", func(d *command.Deps) ([]byte, *client.APIError) {
				return d.Client.GetAssetPropertyDescriptorLayout(cmd.Context(), typeID)
			}, assetPropertyLayoutFields...)
		},
	}
	addAssetTypeIDFlag(cmd, &typeID)
	return cmd
}

func newAssetPropertyLayoutSetCmd() *cobra.Command {
	var typeID int64
	var file string
	cmd := &cobra.Command{
		Use:   "set -f layout.json",
		Short: "Save the order of the properties of the asset type (-f layout.json)",
		Long: "Saves the order of all properties of the asset type in one call. The -f form has two lists:\n" +
			"orderedDescriptorIds is every id of layout get in the new order; only properties declared on this asset type can move.\n" +
			"inheritedDescriptorIds is the ids of the inherited properties (another assetTypeId) in the order layout get shows them.\n" +
			"When the inherited order changed after you read it, the call fails with CONCURRENT_UPDATE (exit 7): run layout get again and send both lists again.",
		Example: "  normatik asset-property-descriptors layout set --asset-type-id 41 -f layout.json   # {\"orderedDescriptorIds\": [301, 310, 302], \"inheritedDescriptorIds\": [301, 302]}",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			// The invocation names the type, so the CONCURRENT_UPDATE line is
			// a runnable layout get (D-API-32).
			invocation := fmt.Sprintf("normatik asset-property-descriptors layout set --asset-type-id %d", typeID)
			d, form, err := buildWithForm[api.AssetPropertyDescriptorLayoutForm](cmd, file)
			if err != nil {
				return err
			}
			// A missing list would go out as null; refuse it before the request.
			if !formHasKey(file, "orderedDescriptorIds") || !formHasKey(file, "inheritedDescriptorIds") {
				d.Printer.LocalError("USAGE", "the -f form needs both orderedDescriptorIds and inheritedDescriptorIds: read them with layout get", "", 2)
				return command.Handled(2)
			}
			body, apiErr := d.Client.UpdateAssetPropertyDescriptorLayout(cmd.Context(), typeID, form)
			if apiErr != nil {
				return command.RenderError(d.Printer, apiErr, invocation)
			}
			writeResult(d, body, "Layout saved.")
			return nil
		},
	}
	addAssetTypeIDFlag(cmd, &typeID)
	addFormFileFlag(cmd, &file, "AssetPropertyDescriptorLayoutForm JSON file (orderedDescriptorIds, inheritedDescriptorIds; both required) (required)")
	return cmd
}

func newAssetPropertyDefaultListCmd() *cobra.Command {
	var typeID int64
	cmd := &cobra.Command{
		Use:   "list",
		Short: "List the default of every property of the asset type (state INHERIT, VALUE or EMPTY)",
		Long: "Lists per property the default that new assets of this type start with, and the asset type it comes from.\n" +
			"STATE is INHERIT (Use inherited default), VALUE (Set own value) or EMPTY (Explicitly no default);\n" +
			"VALUE and EMPTY mean this asset type has its own row. A default applies only to new assets.",
		Example: "  normatik asset-property-descriptors default list --asset-type-id 41",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			d, err := command.Build(cmd)
			if err != nil {
				return err
			}
			body, apiErr := d.Client.ListAssetPropertyDefaults(cmd.Context(), typeID)
			if apiErr != nil {
				return command.RenderError(d.Printer, apiErr, "normatik asset-property-descriptors default list")
			}
			d.Printer.AssetDefaults(body, typeID)
			return nil
		},
	}
	addAssetTypeIDFlag(cmd, &typeID)
	return cmd
}

func newAssetPropertyDefaultSetCmd() *cobra.Command {
	var typeID int64
	var file string
	var empty bool
	cmd := &cobra.Command{
		Use:   "set <id> -f payload.json | --empty",
		Short: "Set own value (-f payload.json), or set \"Explicitly no default\" (--empty)",
		Long: "Sets the own default of the property on this asset type; its subtypes inherit it unless they have their own.\n" +
			"--empty sets \"Explicitly no default\": new assets of this type start empty, also when an ancestor has a default. --empty wins over -f.\n" +
			"Asset (outgoing) and Page (outgoing) properties take only --empty. A default applies only to new assets.",
		Example: "  normatik asset-property-descriptors default set 310 --asset-type-id 41 -f default.json   # {\"numericValue\": 8}\n" +
			"  normatik asset-property-descriptors default set 310 --asset-type-id 41 --empty",
		Args: assetPropertyIDArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			id, _ := command.ParseID(args[0])
			if !empty && file == "" {
				return cmdUsageError(cmd, "pass the value with -f payload.json, or --empty for \"Explicitly no default\"")
			}
			d, err := command.Build(cmd)
			if err != nil {
				return err
			}
			// --empty wins over -f: an empty form is "Explicitly no default".
			var form client.DefaultValueSetForm
			if !empty {
				if form, err = loadForm[client.DefaultValueSetForm](file); err != nil {
					d.Printer.Message("Error [FORM]: could not read -f %q: %v", file, err)
					return command.Handled(2)
				}
			}
			body, apiErr := d.Client.SetAssetPropertyDefault(cmd.Context(), typeID, id, form)
			if apiErr != nil {
				return command.RenderError(d.Printer, apiErr, "normatik asset-property-descriptors default set "+args[0])
			}
			writeResult(d, body, "Default value set.")
			return nil
		},
	}
	addAssetTypeIDFlag(cmd, &typeID)
	cmd.Flags().StringVarP(&file, "file", "f", "", "DefaultValueSetForm JSON file with the value, e.g. {\"numericValue\": 8} (required unless --empty)")
	cmd.Flags().BoolVar(&empty, "empty", false, "set \"Explicitly no default\" (state EMPTY) instead of a value")
	return cmd
}

func newAssetPropertyDefaultClearCmd() *cobra.Command {
	var typeID int64
	cmd := &cobra.Command{
		Use:     "clear <id>",
		Short:   "Remove the own default of this asset type so it uses the inherited default (state INHERIT)",
		Long:    "Removes the own row of the asset type: it uses the inherited default again. Not allowed on the asset type that declares the property.",
		Example: "  normatik asset-property-descriptors default clear 310 --asset-type-id 42",
		Args:    assetPropertyIDArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			id, _ := command.ParseID(args[0])
			return runWrite(cmd, "normatik asset-property-descriptors default clear "+args[0], "Default value reverted to inherit.", func(d *command.Deps) ([]byte, *client.APIError) {
				return d.Client.InheritAssetPropertyDefault(cmd.Context(), typeID, id)
			})
		},
	}
	addAssetTypeIDFlag(cmd, &typeID)
	return cmd
}

func newAssetPropertyDataTypesCmd() *cobra.Command {
	var typeID int64
	cmd := &cobra.Command{
		Use:   "data-types",
		Short: "List the data types a property of the asset type can have",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return runList(cmd, "normatik asset-property-descriptors data-types", func(d *command.Deps) ([]byte, *client.APIError) {
				return d.Client.ListAssetPropertyDataTypes(cmd.Context(), typeID)
			}, "dataType")
		},
	}
	addAssetTypeIDFlag(cmd, &typeID)
	return cmd
}

func newAssetPropertyCreateCmd() *cobra.Command {
	var typeID int64
	var file string
	var required bool
	cmd := &cobra.Command{
		Use:   "create",
		Short: "Create a property on an asset type (-f form.json, --required)",
		Long: "Creates a property on the asset type; its subtypes inherit it. Names are unique within the asset type.\n" +
			"An asset reference property needs allowedAssetTypeId. --required overrides the form.",
		Example: "  normatik asset-property-descriptors create --asset-type-id 41 -f capacity.json   # {\"name\": \"Capacity\", \"dataType\": \"NUMBER\"}\n" +
			"  normatik asset-property-descriptors data-types --asset-type-id 41   # the data types you can use",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			d, form, err := buildWithForm[api.AssetPropertyDescriptorForm](cmd, file)
			if err != nil {
				return err
			}
			if v := changedBool(cmd, "required", required); v != nil {
				form.Required = v
			}
			body, apiErr := d.Client.CreateAssetPropertyDescriptor(cmd.Context(), typeID, form)
			if apiErr != nil {
				return command.RenderError(d.Printer, apiErr, "normatik asset-property-descriptors create")
			}
			d.Printer.Raw(body, assetPropertyWriteFields...)
			return nil
		},
	}
	addAssetTypeIDFlag(cmd, &typeID)
	addFormFileFlag(cmd, &file, "AssetPropertyDescriptorForm JSON file (name, description, dataType, domainEnumId, multiple, required, allowedPageTypeId, allowedAssetTypeId) (required)")
	cmd.Flags().BoolVar(&required, "required", false, assetPropertyRequiredHelp)
	return cmd
}

func newAssetPropertyUpdateCmd() *cobra.Command {
	var typeID int64
	var file string
	var required bool
	cmd := &cobra.Command{
		Use:   "update <id>",
		Short: "Update a property of an asset type (-f form.json, --required; full replacement, no version)",
		Long: "-f must contain the full property; an omitted description or allowedPageTypeId is cleared.\n" +
			"An omitted multiple or required keeps its value; dataType and domainEnumId can't change.\n" +
			"There is no version: the form also overwrites a change saved after you read the property.\n" +
			"--required overrides the form.",
		Example: "  normatik asset-property-descriptors update 310 --asset-type-id 41 -f capacity.json --required",
		Args:    assetPropertyIDArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			id, _ := command.ParseID(args[0])
			d, form, err := buildWithForm[api.AssetPropertyDescriptorForm](cmd, file)
			if err != nil {
				return err
			}
			if v := changedBool(cmd, "required", required); v != nil {
				form.Required = v
			}
			body, apiErr := d.Client.UpdateAssetPropertyDescriptor(cmd.Context(), typeID, id, form)
			if apiErr != nil {
				return command.RenderError(d.Printer, apiErr, "normatik asset-property-descriptors update "+args[0])
			}
			d.Printer.Raw(body, assetPropertyWriteFields...)
			return nil
		},
	}
	addAssetTypeIDFlag(cmd, &typeID)
	addFormFileFlag(cmd, &file, "AssetPropertyDescriptorForm JSON file with the full property; an omitted description or allowedPageTypeId is cleared (required)")
	cmd.Flags().BoolVar(&required, "required", false, assetPropertyRequiredHelp)
	return cmd
}

func newAssetPropertyDeleteCmd() *cobra.Command {
	var typeID int64
	cmd := &cobra.Command{
		Use:     "delete <id>",
		Short:   "Delete a property",
		Long:    assetPropertyDeleteLong,
		Example: "  normatik asset-property-descriptors delete 310 --asset-type-id 41 --confirm",
		Args:    assetPropertyIDArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			id, _ := command.ParseID(args[0])
			d, err := command.Build(cmd)
			if err != nil {
				return err
			}
			// Nothing goes to the server without --confirm, and the flag is
			// not part of the request (O16).
			if e := confirmSoft(cmd, d); e != nil {
				return e
			}
			body, apiErr := d.Client.DeleteAssetPropertyDescriptor(cmd.Context(), typeID, id)
			if apiErr != nil {
				return command.RenderError(d.Printer, apiErr, "normatik asset-property-descriptors delete "+args[0])
			}
			writeResult(d, body, "Property deleted.")
			return nil
		},
	}
	addAssetTypeIDFlag(cmd, &typeID)
	addSoftConfirm(cmd)
	return cmd
}

func newAssetPropertyVisibilitySetCmd() *cobra.Command {
	var typeID int64
	var hidden bool
	cmd := &cobra.Command{
		Use:     "set <id> --hidden",
		Short:   "Hide or show an inherited property on the asset type and its subtypes (--hidden=true|false)",
		Example: "  normatik asset-property-descriptors visibility set 305 --asset-type-id 41 --hidden=true",
		Args:    assetPropertyIDArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			id, _ := command.ParseID(args[0])
			return runWrite(cmd, "normatik asset-property-descriptors visibility set "+args[0], "Visibility set.", func(d *command.Deps) ([]byte, *client.APIError) {
				return d.Client.SetAssetPropertyDescriptorHidden(cmd.Context(), typeID, id, hidden)
			})
		},
	}
	addAssetTypeIDFlag(cmd, &typeID)
	cmd.Flags().BoolVar(&hidden, "hidden", false, "hide (true) or show (false) the inherited property on this asset type and its subtypes (required)")
	_ = cmd.MarkFlagRequired("hidden")
	return cmd
}

// addAssetTypeIDFlag registers the required --asset-type-id of every leaf.
func addAssetTypeIDFlag(cmd *cobra.Command, typeID *int64) {
	cmd.Flags().Int64Var(typeID, "asset-type-id", 0, "asset type id (required; see asset-types list)")
	_ = cmd.MarkFlagRequired("asset-type-id")
}

// assetPropertyIDArgs is the Args of the leaves on one property <id>: exactly
// one argument, a number, checked before any request.
func assetPropertyIDArgs(cmd *cobra.Command, args []string) error {
	if err := cobra.ExactArgs(1)(cmd, args); err != nil {
		return err
	}
	if _, err := command.ParseID(args[0]); err != nil {
		return cmdUsageError(cmd, fmt.Sprintf("the property id %q is not a number: pass an id such as 310", args[0]))
	}
	return nil
}
