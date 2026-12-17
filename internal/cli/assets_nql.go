package cli

import (
	"fmt"

	"github.com/42BV/normatik-cli/internal/api"
	"github.com/42BV/normatik-cli/internal/command"
	"github.com/spf13/cobra"
)

// newAssetsNqlCmd groups the NQL leaves under assets (O7: no top-level nql).
// Both leaves read: validate is a POST that runs nothing (D-API-13), so no
// markWriteTree.
func newAssetsNqlCmd() *cobra.Command {
	c := parent("nql", "NQL, the query language of the asset list (docs, validate)")
	c.AddCommand(newAssetsNqlDocsCmd(), newAssetsNqlValidateCmd())
	return c
}

// nqlScope holds --type and --schema of the nql leaves.
type nqlScope struct {
	typeID int64
	schema string
}

func (s *nqlScope) addFlags(cmd *cobra.Command) {
	cmd.Flags().Int64Var(&s.typeID, "type", 0, assetTypeFlagHelp)
	cmd.Flags().StringVar(&s.schema, "schema", "", assetSchemaFlagHelp)
}

// resolve returns the type and schema ids to send, and the invocation with the
// scope so the NQL_INVALID next step names the docs of this scope.
func (s *nqlScope) resolve(cmd *cobra.Command, d *command.Deps, invocation string) (typeID, schemaID *int64, scoped string, err error) {
	if schemaID, err = resolveAssetSchema(cmd.Context(), d, s.schema, invocation); err != nil {
		return nil, nil, "", err
	}
	scoped = invocation
	if cmd.Flags().Changed("type") {
		typeID = &s.typeID
		scoped += fmt.Sprintf(" --type %d", s.typeID)
	} else if s.schema != "" {
		scoped += " --schema " + s.schema
	}
	return typeID, schemaID, scoped, nil
}

func newAssetsNqlDocsCmd() *cobra.Command {
	var scope nqlScope
	docs := &cobra.Command{
		Use:   "docs [topic]",
		Short: "NQL documentation: the topics and, with --type or --schema, the fields",
		Long: "Shows the documentation of NQL, the query language of the asset list, live from the server.\n" +
			"Without a topic it prints all topics; with a topic, such as grammar or operators, only that topic.\n" +
			"With --type or --schema it also lists the fields of that scope with their data type and operators.\n" +
			"A field NQL can't use in that scope shows why, and the field per asset type.",
		Example: "  normatik assets nql docs\n" +
			"  normatik assets nql docs operators\n" +
			"  normatik assets nql docs --type 3\n" +
			"  normatik assets nql docs --schema CMDB -o json",
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			d, err := command.Build(cmd)
			if err != nil {
				return err
			}
			invocation := "normatik assets nql docs"
			params := api.GetAssetNqlDocsParams{}
			// The topic is a parameter, not a path segment.
			if len(args) == 1 {
				params.Topic = &args[0]
				invocation += " " + args[0]
			}
			if params.Type, params.Schema, _, err = scope.resolve(cmd, d, invocation); err != nil {
				return err
			}
			body, apiErr := d.Client.GetAssetNqlDocs(cmd.Context(), params)
			if apiErr != nil {
				return command.RenderError(d.Printer, apiErr, invocation)
			}
			d.Printer.NqlDocs(body)
			return nil
		},
	}
	scope.addFlags(docs)
	return docs
}

func newAssetsNqlValidateCmd() *cobra.Command {
	var scope nqlScope
	validate := &cobra.Command{
		Use:   "validate <query>",
		Short: "Check an NQL query without running it",
		Long: "Checks the query in the scope of --type or --schema without running it and prints its canonical form.\n" +
			"An invalid query exits with 3 and marks the position.",
		Example: "  normatik assets nql validate '\"Lifecycle status\" = Retired' --type 3\n" +
			"  normatik assets nql validate '@name ~ Mail ORDER BY @name' --schema CMDB",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			d, err := command.Build(cmd)
			if err != nil {
				return err
			}
			form := api.AssetNqlValidateForm{Nql: &args[0]}
			var invocation string
			if form.Type, form.Schema, invocation, err = scope.resolve(cmd, d, "normatik assets nql validate"); err != nil {
				return err
			}
			body, apiErr := d.Client.ValidateAssetNql(cmd.Context(), form)
			if apiErr != nil {
				return command.RenderNqlError(d.Printer, apiErr, invocation, args[0])
			}
			d.Printer.NqlCanonical(body)
			return nil
		},
	}
	scope.addFlags(validate)
	return validate
}
