package cli

import (
	"fmt"
	"strings"

	"github.com/42BV/normatik-cli/internal/api"
	"github.com/42BV/normatik-cli/internal/command"
	"github.com/spf13/cobra"
)

// The access of an asset schema (NORM-441): get, set and impact, with the
// flags of spaces access. A schema is an id or a key prefix, looked up in the
// schema list (resolveAssetSchema).

// assetSchemaAccessRefHelp ends the help of get, set and impact: how the
// schema argument is resolved, and which schemas the schema list has
// (AssetSchemaService#visible: what you read, everything for a Site admin).
const assetSchemaAccessRefHelp = "An argument of only digits is a schema id; anything else is a key prefix, looked up in the schema list.\n" +
	"That list holds every schema you can read, your own as Schema admin included; a Site admin gets every schema."

func newAssetSchemasAccessCmd() *cobra.Command {
	c := parent("access", "Access of an asset schema (get, set, impact)")

	get := &cobra.Command{
		Use:   "get <id|PREFIX>",
		Short: "Get the default access, the grants and the Schema admins of an asset schema",
		Long: "Shows the default access, the Schema admins and the user and group grants of an asset schema (Schema admin or Site admin).\n" +
			"The output of -o json can go back unchanged as the -f form of `access set`.\n" +
			assetSchemaAccessRefHelp,
		Example: "  normatik asset-schemas access get CMDB\n" +
			"  normatik asset-schemas access get CMDB -o json > access.json",
		Args: assetSchemaRefArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			const invocation = "normatik asset-schemas access get"
			d, err := command.Build(cmd)
			if err != nil {
				return err
			}
			id, err := resolveAssetSchema(cmd.Context(), d, args[0], invocation)
			if err != nil {
				return err
			}
			body, apiErr := d.Client.GetAssetSchemaAccess(cmd.Context(), *id)
			if apiErr != nil {
				return command.RenderError(d.Printer, apiErr, invocation)
			}
			d.Printer.SpaceAccess(body)
			return nil
		},
	}

	var mode, file string
	var users, groups []string
	var adminUsers, adminGroups []int64
	var confirmOwnLoss bool
	set := &cobra.Command{
		Use:   "set <id|PREFIX> --default-access NONE|READ|READ_WRITE",
		Short: "Save the default access, the COMPLETE grant lists and the Schema admins of an asset schema in one step",
		Long: "Replaces the access of an asset schema: the default access plus every user and group grant and every Schema admin.\n" +
			"What the form leaves out is removed. Grants are <id>:<level> with level READ|READ_WRITE; a Schema admin has Read & write, listed with --admin-user/--admin-group.\n" +
			"Use -f to start from a JSON form: an AssetSchemaAccessForm, or the output of `access get -o json` unchanged. Flags then override it.\n" +
			"The -f form replaces everything, so it is read strictly: a field it does not know is refused, and it must name all four lists " +
			"(users, groups, and the Schema admins as administratorUserIds/administratorGroupIds or as in `access get`); [] is an empty list, " +
			"and a flag can supply a list the file leaves out. Without -f, a list without its flag is sent empty, as in `spaces access set`.\n" +
			"A Site admin without the Schema admin role can only change the Schema admins. Removing your own Schema admin role needs --confirm-own-loss.\n" +
			assetSchemaAccessRefHelp,
		Example: "  normatik asset-schemas access set CMDB --default-access NONE --user 12:READ_WRITE --group 3:READ --admin-user 7\n" +
			"  normatik asset-schemas access get CMDB -o json > access.json && normatik asset-schemas access set CMDB -f access.json",
		Args: assetSchemaRefArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			const invocation = "normatik asset-schemas access set"
			f := api.AssetSchemaAccessForm{}
			if file != "" {
				loaded, detail := loadAssetSchemaAccessForm(file)
				if detail != "" {
					return cmdUsageError(cmd, detail)
				}
				f = loaded
			}
			if cmd.Flags().Changed("default-access") {
				f.DefaultAccess = api.AssetSchemaAccessFormDefaultAccess(mode)
			}
			if cmd.Flags().Changed("user") {
				f.Users = []api.AssetSchemaUserGrantForm{}
				for _, u := range users {
					id, level, err := parseGrant(u)
					if err != nil {
						return cmdUsageError(cmd, "--user "+err.Error())
					}
					f.Users = append(f.Users, api.AssetSchemaUserGrantForm{UserId: id, AccessLevel: api.AssetSchemaUserGrantFormAccessLevel(level)})
				}
			}
			if cmd.Flags().Changed("group") {
				f.Groups = []api.AssetSchemaGroupGrantForm{}
				for _, g := range groups {
					id, level, err := parseGrant(g)
					if err != nil {
						return cmdUsageError(cmd, "--group "+err.Error())
					}
					f.Groups = append(f.Groups, api.AssetSchemaGroupGrantForm{GroupId: id, AccessLevel: api.AssetSchemaGroupGrantFormAccessLevel(level)})
				}
			}
			if cmd.Flags().Changed("admin-user") {
				f.AdministratorUserIds = adminUsers
			}
			if cmd.Flags().Changed("admin-group") {
				f.AdministratorGroupIds = adminGroups
			}
			if cmd.Flags().Changed("confirm-own-loss") {
				f.ConfirmOwnLoss = boolPtr(confirmOwnLoss)
			}
			if detail := completeAssetSchemaAccessForm(&f, file != ""); detail != "" {
				return cmdUsageError(cmd, detail)
			}
			d, err := command.Build(cmd)
			if err != nil {
				return err
			}
			id, err := resolveAssetSchema(cmd.Context(), d, args[0], invocation)
			if err != nil {
				return err
			}
			body, apiErr := d.Client.UpdateAssetSchemaAccess(cmd.Context(), *id, f)
			if apiErr != nil {
				return command.RenderError(d.Printer, apiErr, invocation)
			}
			d.Printer.Message("Asset schema access saved.")
			d.Printer.SpaceAccess(body)
			return nil
		},
	}
	set.Flags().StringVar(&mode, "default-access", "", "default access for every user: NONE|READ|READ_WRITE")
	set.Flags().StringArrayVar(&users, "user", nil, "user grant <userId>:<READ|READ_WRITE> (repeatable)")
	set.Flags().StringArrayVar(&groups, "group", nil, "group grant <groupId>:<READ|READ_WRITE> (repeatable)")
	set.Flags().Int64SliceVar(&adminUsers, "admin-user", nil, "Schema admin user ids (comma-separated or repeated)")
	set.Flags().Int64SliceVar(&adminGroups, "admin-group", nil, "Schema admin group ids (comma-separated or repeated)")
	set.Flags().BoolVar(&confirmOwnLoss, "confirm-own-loss", false, "confirm a change that removes your own Schema admin role")
	set.Flags().StringVarP(&file, "file", "f", "", "JSON form file to start from (AssetSchemaAccessForm, or the output of access get -o json); every list must be in it or come from a flag")

	var impactMode string
	var impactUsers, impactGroups []int64
	impact := &cobra.Command{
		Use:   "impact <id|PREFIX> --default-access NONE|READ|READ_WRITE",
		Short: "Preview how many users gain or lose access if this configuration is saved",
		Long: "Pass every user and group that would hold a grant, Schema admins included.\n" +
			assetSchemaAccessRefHelp,
		Example: "  normatik asset-schemas access impact CMDB --default-access NONE --user-id 7,12 --group-id 3",
		Args:    assetSchemaRefArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			const invocation = "normatik asset-schemas access impact"
			defaultAccess := strings.ToUpper(strings.TrimSpace(impactMode))
			if detail := checkDefaultAccess(defaultAccess); detail != "" {
				return cmdUsageError(cmd, detail)
			}
			d, err := command.Build(cmd)
			if err != nil {
				return err
			}
			id, err := resolveAssetSchema(cmd.Context(), d, args[0], invocation)
			if err != nil {
				return err
			}
			body, apiErr := d.Client.PreviewAssetSchemaAccessImpact(cmd.Context(), *id, defaultAccess, impactUsers, impactGroups)
			if apiErr != nil {
				return command.RenderError(d.Printer, apiErr, invocation)
			}
			d.Printer.Raw(body, "usersLosingAccess", "usersGainingAccess")
			return nil
		},
	}
	impact.Flags().StringVar(&impactMode, "default-access", "", "default access for every user: NONE|READ|READ_WRITE")
	impact.Flags().Int64SliceVar(&impactUsers, "user-id", nil, "ids of every user that would hold a grant or the role (comma-separated or repeated)")
	impact.Flags().Int64SliceVar(&impactGroups, "group-id", nil, "ids of every group that would hold a grant or the role (comma-separated or repeated)")

	c.AddCommand(get, impact)
	addWriteCommands(c, set)
	return c
}

// assetSchemaAccessFile is the -f form of access set. It takes an
// AssetSchemaAccessForm and also the answer of access get as it is: that answer
// names the Schema admins in administratorUsers and administratorGroups, with
// their names, where the form has id lists. The grant lists have the same keys
// in both; the names in them are ignored. The file replaces everything, so it
// is read strictly: a field of neither shape is refused (a misspelled
// administratorUserIds would otherwise remove every Schema admin), and a list
// is a pointer, nil when the file leaves it out.
type assetSchemaAccessFile struct {
	DefaultAccess         api.AssetSchemaAccessFormDefaultAccess     `json:"defaultAccess"`
	ConfirmOwnLoss        *bool                                      `json:"confirmOwnLoss"`
	Users                 *[]api.AssetSchemaUserGrantResult          `json:"users"`
	Groups                *[]api.AssetSchemaGroupGrantResult         `json:"groups"`
	AdministratorUserIds  *[]int64                                   `json:"administratorUserIds"`
	AdministratorGroupIds *[]int64                                   `json:"administratorGroupIds"`
	AdministratorUsers    *[]api.AssetSchemaAdministratorUserResult  `json:"administratorUsers"`
	AdministratorGroups   *[]api.AssetSchemaAdministratorGroupResult `json:"administratorGroups"`
}

// loadAssetSchemaAccessForm reads the -f file into the form. An unknown field,
// or a file that names the Schema admins in both shapes, is refused; detail is
// the reason, empty when the file is usable. A list the file leaves out stays
// nil, for completeAssetSchemaAccessForm to refuse unless a flag supplies it.
func loadAssetSchemaAccessForm(path string) (api.AssetSchemaAccessForm, string) {
	loaded, err := loadStrictForm[assetSchemaAccessFile](path)
	if err != nil {
		if field, ok := strings.CutPrefix(err.Error(), "json: unknown field "); ok {
			return api.AssetSchemaAccessForm{}, "the -f form has an unknown field " + field
		}
		return api.AssetSchemaAccessForm{}, fmt.Sprintf("could not read form: %v", err)
	}
	f := api.AssetSchemaAccessForm{DefaultAccess: loaded.DefaultAccess, ConfirmOwnLoss: loaded.ConfirmOwnLoss}
	if loaded.Users != nil {
		f.Users = []api.AssetSchemaUserGrantForm{}
		for _, u := range *loaded.Users {
			f.Users = append(f.Users, api.AssetSchemaUserGrantForm{UserId: u.UserId, AccessLevel: api.AssetSchemaUserGrantFormAccessLevel(u.AccessLevel)})
		}
	}
	if loaded.Groups != nil {
		f.Groups = []api.AssetSchemaGroupGrantForm{}
		for _, g := range *loaded.Groups {
			f.Groups = append(f.Groups, api.AssetSchemaGroupGrantForm{GroupId: g.GroupId, AccessLevel: api.AssetSchemaGroupGrantFormAccessLevel(g.AccessLevel)})
		}
	}
	if loaded.AdministratorUserIds != nil {
		f.AdministratorUserIds = *loaded.AdministratorUserIds
	}
	if loaded.AdministratorGroupIds != nil {
		f.AdministratorGroupIds = *loaded.AdministratorGroupIds
	}
	if loaded.AdministratorUsers != nil {
		if f.AdministratorUserIds != nil {
			return f, "the -f form has both administratorUserIds and administratorUsers: keep one"
		}
		f.AdministratorUserIds = []int64{}
		for _, u := range *loaded.AdministratorUsers {
			f.AdministratorUserIds = append(f.AdministratorUserIds, u.UserId)
		}
	}
	if loaded.AdministratorGroups != nil {
		if f.AdministratorGroupIds != nil {
			return f, "the -f form has both administratorGroupIds and administratorGroups: keep one"
		}
		f.AdministratorGroupIds = []int64{}
		for _, g := range *loaded.AdministratorGroups {
			f.AdministratorGroupIds = append(f.AdministratorGroupIds, g.GroupId)
		}
	}
	return f, ""
}

// completeAssetSchemaAccessForm makes the form complete and refuses an empty,
// incomplete or contradictory form before any request: no or an unknown
// default access, a list that the -f file leaves out and no flag supplies
// (fromFile), an unknown level, or a user or group twice in one list. Without
// -f a list without its flag is an empty one, as in spaces access set: what is
// missing is removed. detail is the reason, empty when the form can be sent.
func completeAssetSchemaAccessForm(f *api.AssetSchemaAccessForm, fromFile bool) string {
	f.DefaultAccess = api.AssetSchemaAccessFormDefaultAccess(strings.ToUpper(strings.TrimSpace(string(f.DefaultAccess))))
	if detail := checkDefaultAccess(string(f.DefaultAccess)); detail != "" {
		return detail
	}
	if fromFile {
		for _, l := range []struct {
			missing     bool
			field, flag string
		}{
			{f.Users == nil, "users", "--user"},
			{f.Groups == nil, "groups", "--group"},
			{f.AdministratorUserIds == nil, "administratorUserIds (or administratorUsers)", "--admin-user"},
			{f.AdministratorGroupIds == nil, "administratorGroupIds (or administratorGroups)", "--admin-group"},
		} {
			if l.missing {
				return "the -f form has no " + l.field + ": list every one, [] for none, or pass " + l.flag
			}
		}
	}
	if f.Users == nil {
		f.Users = []api.AssetSchemaUserGrantForm{}
	}
	if f.Groups == nil {
		f.Groups = []api.AssetSchemaGroupGrantForm{}
	}
	if f.AdministratorUserIds == nil {
		f.AdministratorUserIds = []int64{}
	}
	if f.AdministratorGroupIds == nil {
		f.AdministratorGroupIds = []int64{}
	}
	userIDs := make([]int64, 0, len(f.Users))
	for _, u := range f.Users {
		if !grantLevel(string(u.AccessLevel)) {
			return "each grant level must be READ or READ_WRITE"
		}
		userIDs = append(userIDs, u.UserId)
	}
	groupIDs := make([]int64, 0, len(f.Groups))
	for _, g := range f.Groups {
		if !grantLevel(string(g.AccessLevel)) {
			return "each grant level must be READ or READ_WRITE"
		}
		groupIDs = append(groupIDs, g.GroupId)
	}
	for _, l := range []struct {
		ids           []int64
		subject, list string
	}{
		{userIDs, "user", "user grants"},
		{groupIDs, "group", "group grants"},
		{f.AdministratorUserIds, "user", "Schema admins"},
		{f.AdministratorGroupIds, "group", "Schema admins"},
	} {
		if hasDuplicate(l.ids) {
			return "each " + l.subject + " can appear only once in the " + l.list
		}
	}
	return ""
}

// checkDefaultAccess refuses a missing or unknown default access; the value is
// already in upper case.
func checkDefaultAccess(v string) string {
	switch v {
	case "":
		return "--default-access is required (NONE|READ|READ_WRITE)"
	case "NONE", "READ", "READ_WRITE":
		return ""
	default:
		return "--default-access must be NONE, READ or READ_WRITE"
	}
}

func grantLevel(v string) bool { return v == "READ" || v == "READ_WRITE" }

func hasDuplicate(ids []int64) bool {
	seen := make(map[int64]bool, len(ids))
	for _, id := range ids {
		if seen[id] {
			return true
		}
		seen[id] = true
	}
	return false
}
