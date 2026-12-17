package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"

	"github.com/42BV/normatik-cli/internal/api"
	"github.com/42BV/normatik-cli/internal/client"
	"github.com/42BV/normatik-cli/internal/command"
	"github.com/42BV/normatik-cli/internal/weburl"
	"github.com/spf13/cobra"
)

// init registers the assets group. Assets are global: no --space and no
// --expand on any leaf.
func init() {
	command.Register(newAssetsCmd)
}

func newAssetsCmd() *cobra.Command {
	c := assetParent("assets", "Assets (list, get, activity, nql, create, update, archive, unarchive, delete)")
	c.AddCommand(newAssetsListCmd(), newAssetsGetCmd(), newAssetsActivityCmd(), newAssetsNqlCmd())
	addAssetsWrites(c)
	return c
}

// assetParent is parent for the asset groups: -o json keeps every number as
// the server wrote it (a NUMBER is a BigDecimal), also in the shared renderers.
func assetParent(use, short string) *cobra.Command {
	c := parent(use, short)
	c.Annotations = map[string]string{command.ExactNumbersAnnotation: "true"}
	return c
}

// The scope flags of assets list and assets nql: one text, so the help says
// the same about the subtypes everywhere (O9 = b).
const (
	assetTypeFlagHelp   = "asset type id. The asset list in the app filters on exactly this type. The API and the CLI include its subtypes, like @type in NQL."
	assetSchemaFlagHelp = "asset schema id or key prefix (e.g. CMDB)"
)

func newAssetsListCmd() *cobra.Command {
	var nql, schema string
	var typeID int64
	var includeInactive, includeArchived bool
	var pg paging
	list := &cobra.Command{
		Use:   "list",
		Short: "List assets, filtered with an NQL query, a schema or a type",
		Long: "Lists the assets you can read. Filter with --nql, --schema and --type; sort with ORDER BY in the query.\n" +
			"Inactive and archived assets are left out unless you pass --include-inactive or --include-archived.\n" +
			"A full sync must pass --include-inactive and --include-archived.",
		Example: "  normatik assets list --type 3 --size 50\n" +
			"  normatik assets list --nql '@type = Server AND \"Lifecycle status\" = \"In use\" ORDER BY @name'\n" +
			"  normatik assets list --schema CMDB --include-inactive --include-archived",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			const invocation = "normatik assets list"
			d, err := command.Build(cmd)
			if err != nil {
				return err
			}
			form := api.AssetNqlSearchForm{}
			if form.Schema, err = resolveAssetSchema(cmd.Context(), d, schema, invocation); err != nil {
				return err
			}
			if nql != "" {
				form.Nql = &nql
			}
			if cmd.Flags().Changed("type") {
				form.Type = &typeID
			}
			if includeArchived {
				form.Archived = &includeArchived
			}
			if includeInactive {
				include := api.AssetNqlSearchFormInactiveInclude
				form.Inactive = &include
			}
			// The scope lets the NQL_INVALID next step name the docs of this scope.
			nqlInvocation := invocation
			if form.Type != nil {
				nqlInvocation += fmt.Sprintf(" --type %d", typeID)
			} else if schema != "" {
				nqlInvocation += " --schema " + schema
			}
			// Always the POST route (D-NQL-60): one path, and every valid query
			// fits, also a long or non-ASCII one.
			body, apiErr := d.Client.SearchAssets(cmd.Context(), form, pg.page, pg.size)
			if apiErr != nil {
				return command.RenderNqlError(d.Printer, apiErr, nqlInvocation, nql)
			}
			// The hidden count only without --include-inactive (those assets are
			// listed then) and only on the first page (C14).
			var hidden int64
			if !includeInactive && pg.page <= 1 {
				res, apiErr := d.Client.CountHiddenSearchAssets(cmd.Context(), form)
				if apiErr != nil {
					return command.RenderNqlError(d.Printer, apiErr, nqlInvocation, nql)
				}
				hidden = res.Count
			}
			d.Printer.List(body, "id", "assetKey", "name", "inactive", "archived", "updated")
			switch {
			case hidden == 1:
				d.Printer.Message("1 inactive asset not shown. Pass --include-inactive, or ask for the inactive value in --nql.")
			case hidden > 1:
				d.Printer.Message("%d inactive assets not shown. Pass --include-inactive, or ask for the inactive value in --nql.", hidden)
			}
			return nil
		},
	}
	addPageSize(list, &pg)
	list.Flags().StringVar(&nql, "nql", "", "query in NQL; sort with ORDER BY")
	list.Flags().StringVar(&schema, "schema", "", assetSchemaFlagHelp)
	list.Flags().Int64Var(&typeID, "type", 0, assetTypeFlagHelp)
	list.Flags().BoolVar(&includeInactive, "include-inactive", false, "also list inactive assets")
	list.Flags().BoolVar(&includeArchived, "include-archived", false, "also list archived assets")
	return list
}

// resolveAssetSchema turns --schema <id|PREFIX> into a schema id: only digits
// is an id, anything else a key prefix looked up in GET
// /public/v1/asset-schemas. An empty value gives nil. An unknown prefix fails
// locally with exit 6, like an unknown id on the server. The hint names only the
// prefixes of schemas the caller reads (currentUserAccess set): a Site admin
// also gets the others in the list, and an assets list on one of those is 404.
func resolveAssetSchema(ctx context.Context, d *command.Deps, value, invocation string) (*int64, error) {
	if value == "" {
		return nil, nil
	}
	if id, err := command.ParseID(value); err == nil {
		return &id, nil
	}
	body, apiErr := d.Client.ListAssetSchemas(ctx)
	if apiErr != nil {
		return nil, command.RenderError(d.Printer, apiErr, invocation)
	}
	var schemas []api.AssetSchemaResult
	if err := json.Unmarshal(body, &schemas); err != nil {
		return nil, command.RenderError(d.Printer, &client.APIError{Body: body, Malformed: true}, invocation)
	}
	known := make([]string, 0, len(schemas))
	for _, s := range schemas {
		if strings.EqualFold(s.KeyPrefix, value) {
			return &s.Id, nil
		}
		if s.CurrentUserAccess != nil {
			known = append(known, s.KeyPrefix)
		}
	}
	hint := "You don't have access to any schema yet. Ask a Schema admin for access."
	switch {
	case len(known) > 0:
		hint = "Known key prefixes: " + strings.Join(known, ", ")
	case len(schemas) == 0 && isSiteAdmin(ctx, d):
		hint = "No asset schemas yet."
	}
	d.Printer.LocalError("ASSET_SCHEMA_NOT_FOUND", fmt.Sprintf("No asset schema has key prefix %q.", value), hint, 6)
	return nil, command.Handled(6)
}

// isSiteAdmin says whether the owner of the key holds the account role Site
// admin (GET /users/me, effectiveRoles). The schema list gives a Site admin
// every schema, so only for him an empty list means that no schema exists, as
// on the empty page of the Assets app. A failed request counts as no.
func isSiteAdmin(ctx context.Context, d *command.Deps) bool {
	body, apiErr := d.Client.Me(ctx)
	if apiErr != nil {
		return false
	}
	var me struct {
		EffectiveRoles []struct {
			Role string `json:"role"`
		} `json:"effectiveRoles"`
	}
	if json.Unmarshal(body, &me) != nil {
		return false
	}
	for _, r := range me.EffectiveRoles {
		if r.Role == "SITE_ADMIN" {
			return true
		}
	}
	return false
}

func newAssetsGetCmd() *cobra.Command {
	get := &cobra.Command{
		Use:   "get <id|KEY>",
		Short: "Get one asset by id or key, with its property values",
		Long: "An argument of only digits is an asset id; anything else is an asset key, such as CMDB-31.\n" +
			"A reference to an asset you cannot read is counted as +N hidden assets.\n" +
			"An enumeration value shows its name. The line inactive is no, or yes with every reason,\n" +
			"such as yes (Asset lifecycle = Retired).",
		Example: "  normatik assets get CMDB-31\n" +
			"  normatik assets get 31 --output json\n" +
			"  open $(normatik assets get CMDB-31 --url)",
		Args: assetRefArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			const invocation = "normatik assets get"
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
			if command.PrintURL(d, cmd, weburl.Asset(id)) {
				return nil
			}
			d.Printer.AssetGet(body, "id", "assetTypeId", "assetKey", "name", "version", "archived", "inactive")
			return nil
		},
	}
	command.URLFlag(get)
	return get
}

func newAssetsActivityCmd() *cobra.Command {
	var pg paging
	activity := &cobra.Command{
		Use:   "activity <id|KEY>",
		Short: "Show the Activity of an asset: who changed which fields, newest first",
		Long: "An argument of only digits is an asset id; anything else is an asset key, such as CMDB-31.\n" +
			"Each changed field is one row with its old and new value. Archive and unarchive change no fields.",
		Example: "  normatik assets activity CMDB-31\n" +
			"  normatik assets activity 31 --page 2 --size 50\n" +
			"  normatik assets activity CMDB-31 --output json",
		Args: assetRefArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			const invocation = "normatik assets activity"
			d, err := command.Build(cmd)
			if err != nil {
				return err
			}
			id, _, apiErr := resolveAssetRef(cmd.Context(), d.Client, args[0])
			var body []byte
			if apiErr == nil {
				body, apiErr = d.Client.ListAssetChanges(cmd.Context(), id, pg.page, pg.size)
			}
			if apiErr != nil {
				return command.RenderError(d.Printer, apiErr, invocation)
			}
			d.Printer.AssetChanges(body)
			return nil
		},
	}
	addPageSize(activity, &pg)
	return activity
}

// assetRefArgs is the Args of every command on one <id|KEY>: exactly one
// argument, and an empty one is refused before any request.
func assetRefArgs(cmd *cobra.Command, args []string) error {
	if err := cobra.ExactArgs(1)(cmd, args); err != nil {
		return err
	}
	if strings.TrimSpace(args[0]) == "" {
		return cmdUsageError(cmd, "the asset id or key is empty: pass an id such as 31 or a key such as CMDB-31")
	}
	return nil
}

// resolveAssetRef resolves the <id|KEY> argument of an asset command. Only
// digits is an id and costs no request; anything else is a key, read with GET
// /public/v1/assets/by-key/{key}. body is that response (nil for an id), so a
// command that shows the asset needs no second read.
func resolveAssetRef(ctx context.Context, c *client.Client, ref string) (int64, []byte, *client.APIError) {
	if ref != "" && strings.Trim(ref, "0123456789") == "" {
		if id, err := strconv.ParseInt(ref, 10, 64); err == nil {
			return id, nil, nil
		}
	}
	return fetchAssetByKey(ctx, c, ref)
}

// fetchAssetByKey reads one asset by its key and returns its id and the body.
func fetchAssetByKey(ctx context.Context, c *client.Client, key string) (int64, []byte, *client.APIError) {
	body, apiErr := c.GetAssetByKey(ctx, key)
	if apiErr != nil {
		return 0, nil, apiErr
	}
	asset, apiErr := decodeAssetHead(body)
	if apiErr != nil {
		return 0, nil, apiErr
	}
	return asset.Id, body, nil
}

// assetHead is the part of an asset the CLI reads itself. The commands print
// the body as the server sent it, so they decode only these fields and not
// the whole api.AssetResult.
type assetHead struct {
	Id          int64  `json:"id"`
	AssetTypeId int64  `json:"assetTypeId"`
	AssetKey    string `json:"assetKey"`
}

// decodeAssetHead decodes an asset body into assetHead; a body without an id
// is a malformed response.
func decodeAssetHead(body []byte) (assetHead, *client.APIError) {
	var asset assetHead
	if json.Unmarshal(body, &asset) != nil || asset.Id == 0 {
		return assetHead{}, &client.APIError{Body: body, Malformed: true}
	}
	return asset, nil
}
