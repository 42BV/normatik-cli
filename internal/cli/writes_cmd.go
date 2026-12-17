package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"

	"github.com/42BV/normatik-cli/internal/api"
	"github.com/42BV/normatik-cli/internal/client"
	"github.com/42BV/normatik-cli/internal/command"
	"github.com/42BV/normatik-cli/internal/weburl"
	openapi_types "github.com/oapi-codegen/runtime/types"
	"github.com/spf13/cobra"
)

func writeResult(d *command.Deps, body []byte, success string, fields ...string) {
	if strings.TrimSpace(string(body)) == "" {
		d.Printer.Message("%s", success)
		return
	}
	d.Printer.Raw(body, fields...)
}

// idWrite builds a write command taking one positional <id>. confirm ∈ {none,soft,hard}.
func idWrite(use, short, invocation, success, confirm string, fn func(*command.Deps, context.Context, int64) ([]byte, *client.APIError)) *cobra.Command {
	cmd := &cobra.Command{
		Use: use, Short: short, Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			id, perr := command.ParseID(args[0])
			if perr != nil {
				return command.Handled(2)
			}
			d, err := command.Build(cmd)
			if err != nil {
				return err
			}
			if confirm == "soft" {
				if e := confirmSoft(cmd, d); e != nil {
					return e
				}
			} else if confirm == "hard" {
				if e := confirmHard(cmd, d, args[0]); e != nil {
					return e
				}
			}
			body, apiErr := fn(d, cmd.Context(), id)
			if apiErr != nil {
				return command.RenderError(d.Printer, apiErr, invocation)
			}
			writeResult(d, body, success)
			return nil
		},
	}
	if confirm == "soft" {
		addSoftConfirm(cmd)
	} else if confirm == "hard" {
		addHardConfirm(cmd)
	}
	return cmd
}

// formFileWrite builds a create/update command that loads its body from -f form.json.
func formFileWrite[T any](use, short, invocation, success string, fn func(*command.Deps, context.Context, T) ([]byte, *client.APIError)) *cobra.Command {
	var file string
	cmd := &cobra.Command{
		Use: use, Short: short,
		RunE: func(cmd *cobra.Command, _ []string) error {
			d, err := command.Build(cmd)
			if err != nil {
				return err
			}
			form, lerr := loadForm[T](file)
			if lerr != nil {
				d.Printer.Message("Error [FORM]: could not read -f %q: %v", file, lerr)
				return command.Handled(2)
			}
			body, apiErr := fn(d, cmd.Context(), form)
			if apiErr != nil {
				return command.RenderError(d.Printer, apiErr, invocation)
			}
			writeResult(d, body, success)
			return nil
		},
	}
	cmd.Flags().StringVarP(&file, "file", "f", "", "JSON file containing the form (required)")
	_ = cmd.MarkFlagRequired("file")
	return cmd
}

// idFormFileWrite is formFileWrite with a leading positional <id>.
func idFormFileWrite[T any](use, short, invocation, success string, fn func(*command.Deps, context.Context, int64, T) ([]byte, *client.APIError)) *cobra.Command {
	var file string
	cmd := &cobra.Command{
		Use: use, Short: short, Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			id, perr := command.ParseID(args[0])
			if perr != nil {
				return command.Handled(2)
			}
			d, err := command.Build(cmd)
			if err != nil {
				return err
			}
			form, lerr := loadForm[T](file)
			if lerr != nil {
				d.Printer.Message("Error [FORM]: could not read -f %q: %v", file, lerr)
				return command.Handled(2)
			}
			body, apiErr := fn(d, cmd.Context(), id, form)
			if apiErr != nil {
				return command.RenderError(d.Printer, apiErr, invocation)
			}
			writeResult(d, body, success)
			return nil
		},
	}
	cmd.Flags().StringVarP(&file, "file", "f", "", "JSON file containing the form (required)")
	_ = cmd.MarkFlagRequired("file")
	return cmd
}

// responseID extracts the numeric "id" field from a create response body, to
// build the --url of the just-created resource (CR-besluit: writes execute
// first, then the URL comes from the response — never resolved before the
// write happened). A body that fails to unmarshal (impossible on a successful
// response by contract) yields the zero id.
func responseID(body []byte) int64 {
	var v struct {
		ID int64 `json:"id"`
	}
	_ = json.Unmarshal(body, &v)
	return v.ID
}

// responseSlug is responseID's slug counterpart — work-item-types is the only
// slug-keyed route in the mapping table (CR-besluit 3).
func responseSlug(body []byte) string {
	var v struct {
		Slug string `json:"slug"`
	}
	_ = json.Unmarshal(body, &v)
	return v.Slug
}

// runWriteURL is runWrite (writehelpers.go) with --url support: the write
// always executes first, then when --url is set urlPath(body) is resolved and
// printed instead of the normal write result (CR-besluit: never resolve --url
// before the write happened). urlPath ignores body for commands whose touched
// resource is already known from args (e.g. update); create commands read the
// new resource's id/slug from the response via responseID/responseSlug.
func runWriteURL(cmd *cobra.Command, invocation, successMsg string, fn func(*command.Deps) ([]byte, *client.APIError), urlPath func(body []byte) string, fields ...string) error {
	return runWriteURLFor(cmd, invocation, successMsg, fn, func(_ *command.Deps, body []byte) string { return urlPath(body) }, fields...)
}

// runWriteURLFor is runWriteURL with a URL that may need a further read
// after the write (definitionurl.go).
func runWriteURLFor(cmd *cobra.Command, invocation, successMsg string, fn func(*command.Deps) ([]byte, *client.APIError), urlPath func(d *command.Deps, body []byte) string, fields ...string) error {
	d, err := command.Build(cmd)
	if err != nil {
		return err
	}
	body, apiErr := fn(d)
	if apiErr != nil {
		return command.RenderError(d.Printer, apiErr, invocation)
	}
	if command.PrintURL(d, cmd, urlPath(d, body)) {
		return nil
	}
	writeResult(d, body, successMsg, fields...)
	return nil
}

// idWriteURL is idWrite with --url support; see runWriteURL. urlPath
// builds the frontend path from the id already known from args — e.g. a
// delete prints the list route (the detail page is gone), an
// activate/reactivate prints the still-existing detail route (mapping
// table). Also used by the pages-family writes in writes_pages.go
// (revisions start, restriction create/remove, trash restore/purge).
// confirm ∈ {none,soft,hard}.
func idWriteURL(use, short, invocation, success, confirm string, fn func(*command.Deps, context.Context, int64) ([]byte, *client.APIError), urlPath func(id int64) string) *cobra.Command {
	cmd := &cobra.Command{
		Use: use, Short: short, Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			id, perr := command.ParseID(args[0])
			if perr != nil {
				return command.Handled(2)
			}
			d, err := command.Build(cmd)
			if err != nil {
				return err
			}
			if confirm == "soft" {
				if e := confirmSoft(cmd, d); e != nil {
					return e
				}
			} else if confirm == "hard" {
				if e := confirmHard(cmd, d, args[0]); e != nil {
					return e
				}
			}
			body, apiErr := fn(d, cmd.Context(), id)
			if apiErr != nil {
				return command.RenderError(d.Printer, apiErr, invocation)
			}
			if command.PrintURL(d, cmd, urlPath(id)) {
				return nil
			}
			writeResult(d, body, success)
			return nil
		},
	}
	if confirm == "soft" {
		addSoftConfirm(cmd)
	} else if confirm == "hard" {
		addHardConfirm(cmd)
	}
	command.URLFlag(cmd)
	return cmd
}

// formFileWriteURL is formFileWrite with --url support; see runWriteURL.
func formFileWriteURL[T any](use, short, invocation, success string, fn func(*command.Deps, context.Context, T) ([]byte, *client.APIError), urlPath func(body []byte) string) *cobra.Command {
	var file string
	cmd := &cobra.Command{
		Use: use, Short: short,
		RunE: func(cmd *cobra.Command, _ []string) error {
			d, err := command.Build(cmd)
			if err != nil {
				return err
			}
			form, lerr := loadForm[T](file)
			if lerr != nil {
				d.Printer.Message("Error [FORM]: could not read -f %q: %v", file, lerr)
				return command.Handled(2)
			}
			body, apiErr := fn(d, cmd.Context(), form)
			if apiErr != nil {
				return command.RenderError(d.Printer, apiErr, invocation)
			}
			if command.PrintURL(d, cmd, urlPath(body)) {
				return nil
			}
			writeResult(d, body, success)
			return nil
		},
	}
	cmd.Flags().StringVarP(&file, "file", "f", "", "JSON file containing the form (required)")
	_ = cmd.MarkFlagRequired("file")
	command.URLFlag(cmd)
	return cmd
}

// idFormFileWriteURL is idFormFileWrite with --url support; see runWriteURL.
func idFormFileWriteURL[T any](use, short, invocation, success string, fn func(*command.Deps, context.Context, int64, T) ([]byte, *client.APIError), urlPath func(id int64, body []byte) string) *cobra.Command {
	var file string
	cmd := &cobra.Command{
		Use: use, Short: short, Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			id, perr := command.ParseID(args[0])
			if perr != nil {
				return command.Handled(2)
			}
			d, err := command.Build(cmd)
			if err != nil {
				return err
			}
			form, lerr := loadForm[T](file)
			if lerr != nil {
				d.Printer.Message("Error [FORM]: could not read -f %q: %v", file, lerr)
				return command.Handled(2)
			}
			body, apiErr := fn(d, cmd.Context(), id, form)
			if apiErr != nil {
				return command.RenderError(d.Printer, apiErr, invocation)
			}
			if command.PrintURL(d, cmd, urlPath(id, body)) {
				return nil
			}
			writeResult(d, body, success)
			return nil
		},
	}
	cmd.Flags().StringVarP(&file, "file", "f", "", "JSON file containing the form (required)")
	_ = cmd.MarkFlagRequired("file")
	command.URLFlag(cmd)
	return cmd
}

// ---- users ----

// accountRoles splits a comma-separated account role list; an empty value is no role. The server
// validates the names, so a mistyped role comes back as a 400 with the valid values.
func accountRoles[T ~string](value string) []T {
	roles := []T{}
	for _, name := range strings.Split(value, ",") {
		if name = strings.TrimSpace(name); name != "" {
			roles = append(roles, T(name))
		}
	}
	return roles
}

func addUsersWrites(c *cobra.Command) {
	var dn, email string
	var internal, external bool
	var roles string
	create := &cobra.Command{
		Use:   "create",
		Short: "Create a user (external by default, or --internal with account roles)",
		Example: "  normatik users create --display-name \"Jan\" --email jan@x.nl\n" +
			"  normatik users create --internal --display-name \"Jan\" --email jan@x.nl --roles SITE_ADMIN",
		RunE: func(cmd *cobra.Command, _ []string) error {
			if internal {
				if email == "" || !cmd.Flags().Changed("roles") {
					fmt.Fprintln(os.Stderr, "Error: --internal requires --email and --roles")
					return command.Handled(2)
				}
				f := api.InternalUserForm{
					DisplayName:  dn,
					Email:        openapi_types.Email(email),
					Roles:        accountRoles[api.InternalUserFormRoles](roles),
					CreationMode: api.InternalUserFormCreationModeSENDACTIVATIONEMAIL,
				}
				return runWriteURL(cmd, "normatik users create", "User created.", func(d *command.Deps) ([]byte, *client.APIError) {
					return d.Client.CreateInternalUser(cmd.Context(), f)
				}, func(body []byte) string { return weburl.AdminUser(responseID(body)) }, "id", "displayName", "email", "roles", "status", "activationEmailExpiresAt")
			}
			f := api.ExternalUserForm{DisplayName: dn}
			if email != "" {
				e := openapi_types.Email(email)
				f.Email = &e
			}
			return runWriteURL(cmd, "normatik users create", "User created.", func(d *command.Deps) ([]byte, *client.APIError) {
				return d.Client.CreateExternalUser(cmd.Context(), f)
			}, func(body []byte) string { return weburl.AdminUser(responseID(body)) }, "id", "displayName", "email")
		},
	}
	create.Flags().StringVar(&dn, "display-name", "", "display name (required)")
	create.Flags().StringVar(&email, "email", "", "email address (required with --internal)")
	create.Flags().BoolVar(&internal, "internal", false, "create an internal user with account roles (PENDING; requests the activation email)")
	create.Flags().BoolVar(&external, "external", false, "create an external user (default)")
	create.Flags().StringVar(&roles, "roles", "", "complete list of direct account roles for --internal: SITE_ADMIN,SYS_ADMIN; --roles '' for none (required with --internal)")
	_ = create.MarkFlagRequired("display-name")
	create.MarkFlagsMutuallyExclusive("internal", "external")
	command.URLFlag(create)

	var udn, uemail, uroles string
	var setPassword bool
	update := &cobra.Command{
		Use: "update <id>", Short: "Update a user (admin)", Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			id, perr := command.ParseID(args[0])
			if perr != nil {
				return command.Handled(2)
			}
			f := api.UserForm{DisplayName: udn, Email: openapi_types.Email(uemail), Roles: accountRoles[api.UserFormRoles](uroles)}
			if setPassword {
				// NORMATIK-12: the secret is read via a hidden prompt or bounded stdin,
				// never from argv (no shell history / ps / CI-tracing exposure).
				pw, rerr := readNewUserPassword()
				if rerr != nil {
					fmt.Fprintf(os.Stderr, "Error: %v\n", rerr)
					return command.Handled(2)
				}
				f.Password = strPtr(pw)
			}
			return runWriteURL(cmd, "normatik users update", "User updated.", func(d *command.Deps) ([]byte, *client.APIError) {
				return d.Client.UpdateUser(cmd.Context(), id, f)
			}, func([]byte) string { return weburl.AdminUser(id) }, "id", "displayName", "email", "roles")
		},
	}
	update.Flags().StringVar(&udn, "display-name", "", "display name (required)")
	update.Flags().StringVar(&uemail, "email", "", "email address (required)")
	update.Flags().StringVar(&uroles, "roles", "", "complete list of direct account roles (required): SITE_ADMIN,SYS_ADMIN; --roles '' removes all direct roles (roles via groups stay)")
	update.Flags().BoolVar(&setPassword, "set-password", false, "set a new password; read from a hidden prompt or piped stdin, never from argv")
	_ = update.MarkFlagRequired("display-name")
	_ = update.MarkFlagRequired("email")
	_ = update.MarkFlagRequired("roles")
	command.URLFlag(update)

	// Delete points at the bare list route (mapping table): the detail page
	// is gone after a soft-delete, unlike reactivate which lands back on it.
	del := idWriteURL("delete <id>", "Delete a user (soft, admin)", "normatik users delete", "User deleted.", "soft",
		func(d *command.Deps, ctx context.Context, id int64) ([]byte, *client.APIError) {
			return d.Client.DeleteUser(ctx, id)
		}, func(int64) string { return weburl.AdminUsers() })
	react := idWriteURL("reactivate <id>", "Reactivate a soft-deleted user", "normatik users reactivate", "User reactivated.", "none",
		func(d *command.Deps, ctx context.Context, id int64) ([]byte, *client.APIError) {
			return d.Client.ReactivateUser(ctx, id)
		}, weburl.AdminUser)

	var replacement int64
	perm := &cobra.Command{
		Use: "permanent-delete <id>", Short: "Delete a user PERMANENTLY (irreversible)", Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			id, perr := command.ParseID(args[0])
			if perr != nil {
				return command.Handled(2)
			}
			d, err := command.Build(cmd)
			if err != nil {
				return err
			}
			if e := confirmHard(cmd, d, args[0]); e != nil {
				return e
			}
			f := api.PermanentDeleteForm{}
			if cmd.Flags().Changed("replacement-owner-id") {
				f.ReplacementOwnerId = i64Ptr(replacement)
			}
			body, apiErr := d.Client.PermanentDeleteUser(cmd.Context(), id, f)
			if apiErr != nil {
				return command.RenderError(d.Printer, apiErr, "normatik users permanent-delete")
			}
			writeResult(d, body, "User permanently deleted.")
			return nil
		},
	}
	perm.Flags().Int64Var(&replacement, "replacement-owner-id", 0, "replacement owner for orphaned resources")
	addHardConfirm(perm)

	// send-activation-email resolves its positional arg as an id first, falling
	// back to an exact email lookup (GetUserByEmail, NORM-znuqrgfu) so a caller
	// can request the mail again for an account it just created by address.
	sendActivation := &cobra.Command{
		Use:   "send-activation-email <id|email>",
		Short: "(Re)send the account activation email for an existing user (admin)",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			d, err := command.Build(cmd)
			if err != nil {
				return err
			}
			id, perr := command.ParseID(args[0])
			if perr != nil {
				body, apiErr := d.Client.GetUserByEmail(cmd.Context(), args[0])
				if apiErr != nil {
					return command.RenderError(d.Printer, apiErr, "normatik users send-activation-email")
				}
				id = responseID(body)
			}
			body, apiErr := d.Client.SendUserActivationEmail(cmd.Context(), id)
			if apiErr != nil {
				return command.RenderError(d.Printer, apiErr, "normatik users send-activation-email")
			}
			writeResult(d, body, "Activation email requested.", "requestedAt", "expiresAt")
			return nil
		},
	}

	addWriteCommands(c, create, update, del, react, perm, sendActivation)
}

// ---- groups ----

func addGroupsWrites(c *cobra.Command) {
	bindGroup := func(cmd *cobra.Command, name, desc, roles string) api.UserGroupForm {
		f := api.UserGroupForm{Name: name}
		if cmd.Flags().Changed("description") {
			f.Description = strPtr(desc)
		}
		if cmd.Flags().Changed("roles") {
			list := accountRoles[api.UserGroupFormRoles](roles)
			f.Roles = &list
		}
		return f
	}
	var cn, cdesc, croles string
	create := &cobra.Command{
		Use: "create", Short: "Create a group",
		RunE: func(cmd *cobra.Command, _ []string) error {
			f := bindGroup(cmd, cn, cdesc, croles)
			return runWriteURL(cmd, "normatik groups create", "Group created.", func(d *command.Deps) ([]byte, *client.APIError) {
				return d.Client.CreateGroup(cmd.Context(), f)
			}, func(body []byte) string { return weburl.AdminGroup(responseID(body)) }, "id", "name")
		},
	}
	create.Flags().StringVar(&cn, "name", "", "group name (required)")
	create.Flags().StringVar(&cdesc, "description", "", "description")
	create.Flags().StringVar(&croles, "roles", "", "complete list of account roles the group grants: SITE_ADMIN,SYS_ADMIN; --roles '' removes them all; omit to keep them")
	_ = create.MarkFlagRequired("name")
	command.URLFlag(create)

	var un, udesc, uroles string
	update := &cobra.Command{
		Use: "update <id>", Short: "Update a group", Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			id, perr := command.ParseID(args[0])
			if perr != nil {
				return command.Handled(2)
			}
			f := bindGroup(cmd, un, udesc, uroles)
			return runWriteURL(cmd, "normatik groups update", "Group updated.", func(d *command.Deps) ([]byte, *client.APIError) {
				return d.Client.UpdateGroup(cmd.Context(), id, f)
			}, func([]byte) string { return weburl.AdminGroup(id) }, "id", "name")
		},
	}
	update.Flags().StringVar(&un, "name", "", "group name (required)")
	update.Flags().StringVar(&udesc, "description", "", "description")
	update.Flags().StringVar(&uroles, "roles", "", "complete list of account roles the group grants: SITE_ADMIN,SYS_ADMIN; --roles '' removes them all; omit to keep them")
	_ = update.MarkFlagRequired("name")
	command.URLFlag(update)

	activate := idWriteURL("activate <id>", "Activate a group", "normatik groups activate", "Group activated.", "none",
		func(d *command.Deps, ctx context.Context, id int64) ([]byte, *client.APIError) {
			return d.Client.ActivateGroup(ctx, id)
		}, weburl.AdminGroup)
	deactivate := idWriteURL("deactivate <id>", "Deactivate a group", "normatik groups deactivate", "Group deactivated.", "none",
		func(d *command.Deps, ctx context.Context, id int64) ([]byte, *client.APIError) {
			return d.Client.DeactivateGroup(ctx, id)
		}, weburl.AdminGroup)

	members := &cobra.Command{Use: "members", Short: "Group members (add, remove)", RunE: command.UnknownSub}
	var userID int64
	addM := &cobra.Command{
		Use: "add <groupId>", Short: "Add a member (--user-id)", Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			gid, perr := command.ParseID(args[0])
			if perr != nil {
				return command.Handled(2)
			}
			return runWriteURL(cmd, "normatik groups members add", "Member added.", func(d *command.Deps) ([]byte, *client.APIError) {
				return d.Client.AddGroupMember(cmd.Context(), gid, api.AddMemberForm{UserId: userID})
			}, func([]byte) string { return weburl.AdminGroup(gid) })
		},
	}
	addM.Flags().Int64Var(&userID, "user-id", 0, "user id (required)")
	_ = addM.MarkFlagRequired("user-id")
	command.URLFlag(addM)
	remM := &cobra.Command{
		Use: "remove <groupId> <userId>", Short: "Remove a member", Args: cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			gid, e1 := command.ParseID(args[0])
			uid, e2 := command.ParseID(args[1])
			if e1 != nil || e2 != nil {
				return command.Handled(2)
			}
			d, err := command.Build(cmd)
			if err != nil {
				return err
			}
			if e := confirmSoft(cmd, d); e != nil {
				return e
			}
			body, apiErr := d.Client.RemoveGroupMember(cmd.Context(), gid, uid)
			if apiErr != nil {
				return command.RenderError(d.Printer, apiErr, "normatik groups members remove")
			}
			if command.PrintURL(d, cmd, weburl.AdminGroup(gid)) {
				return nil
			}
			writeResult(d, body, "Member removed.")
			return nil
		},
	}
	addSoftConfirm(remM)
	command.URLFlag(remM)
	members.AddCommand(addM, remM)
	addWriteCommands(c, create, update, activate, deactivate, members)
}

// ---- page-types ----

// pageTypesScopeHelp explains which page types a page type may use as parent or allowed child type.
// It must not promise that a global type can refer to a local one directly.
const pageTypesScopeHelp = "A global page type can only use global page types as parent and in allowedChildTypeIds; a page type local to a space can also use those of its own space (else DEFINITION_OUT_OF_SCOPE). To allow a page type of one space under a global type, give it a global parent type that is allowed."

// pageTypesCreateFileHelp is the per-command -f usage for page-types create.
const pageTypesCreateFileHelp = "JSON file with PageTypeForm (required). " + pageTypesScopeHelp

// pageTypesUpdateFileHelp is the per-command -f usage for page-types update.
// It must not be copied onto the shared idFormFileWriteURL string.
const pageTypesUpdateFileHelp = "JSON file with PageTypeForm; full replace via PUT — omitted templateContent, titleTemplate, allowedChildTypeIds and abstractType are cleared; omitted publishingWorkflowEnabled is unchanged (keeps the existing own opt-in; exception to omit=clear); parentId must be the current parent — change via page-types move. Templates do not inherit (set them on each concrete type). allowedChildTypes order is not a contract. titleTemplate supports only {{currentday}}. " + pageTypesScopeHelp

func addPageTypesWrites(c *cobra.Command) {
	var createSpace string
	create := formFileWriteURL[api.PageTypeForm]("create", "Create a page type (-f form.json; --space for one local to a space)", "normatik page-types create", "Page type created.",
		func(d *command.Deps, ctx context.Context, f api.PageTypeForm) ([]byte, *client.APIError) {
			if createSpace == "" {
				return d.Client.CreatePageType(ctx, f)
			}
			sp, apiErr := spaceByKey(ctx, d, createSpace)
			if apiErr != nil {
				return nil, apiErr
			}
			return d.Client.CreateSpacePageType(ctx, sp.Id, f)
		}, func(body []byte) string { return pageTypeURL(responseID(body), body) })
	if f := create.Flags().Lookup("file"); f != nil {
		f.Usage = pageTypesCreateFileHelp
	}
	create.Flags().StringVar(&createSpace, "space", "", "create the definition local to this space (key): the space is its origin and the only space that may use it; without --space it is global")
	update := idFormFileWriteURL[api.PageTypeForm]("update <id>", "Update a page type (-f form.json)", "normatik page-types update", "Page type updated.",
		func(d *command.Deps, ctx context.Context, id int64, f api.PageTypeForm) ([]byte, *client.APIError) {
			return d.Client.UpdatePageType(ctx, id, f)
		}, func(id int64, body []byte) string { return pageTypeURL(id, body) })
	// Per-command override: do not rewrite the shared idFormFileWriteURL
	// string (domain-enums update keeps the generic form-file help).
	if f := update.Flags().Lookup("file"); f != nil {
		f.Usage = pageTypesUpdateFileHelp
	}
	// Delete points at the bare list route (mapping table): the detail page
	// is gone after the delete.
	del := idWriteURL("delete <id>", "Delete a page type", "normatik page-types delete", "Page type deleted.", "soft",
		func(d *command.Deps, ctx context.Context, id int64) ([]byte, *client.APIError) {
			return d.Client.DeletePageType(ctx, id)
		}, func(int64) string { return weburl.PageTypes() })

	var newParent int64
	var keepWf bool
	var preview bool
	move := &cobra.Command{
		Use: "move <id>", Short: "Move a page type (--new-parent-id or --root; omit = root)", Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			id, perr := command.ParseID(args[0])
			if perr != nil {
				return command.Handled(2)
			}
			if preview {
				return runPageTypeMovePreview(cmd, id, newParent)
			}
			f := api.PageTypeMoveForm{}
			if cmd.Flags().Changed("new-parent-id") {
				f.NewParentId = i64Ptr(newParent)
			}
			if cmd.Flags().Changed("keep-workflow") {
				f.KeepWorkflowOnViaOwnFlag = boolPtr(keepWf)
			}
			return runWriteURL(cmd, "normatik page-types move", "Page type moved.", func(d *command.Deps) ([]byte, *client.APIError) {
				return d.Client.MovePageType(cmd.Context(), id, f)
			}, func(body []byte) string { return pageTypeURL(id, body) })
		},
	}
	move.Flags().Int64Var(&newParent, "new-parent-id", 0, "new parent page type id (omit = root)")
	move.Flags().Bool("root", false, "move to root (exclusive with --new-parent-id)")
	move.MarkFlagsMutuallyExclusive("root", "new-parent-id")
	move.Flags().BoolVar(&keepWf, "keep-workflow", false, "keep workflow via own flag")
	move.Flags().BoolVar(&preview, "preview", false, "show move impact without writing")
	command.URLFlag(move)

	addWriteCommands(c, create, update, del, move)
}

// runPageTypeMovePreview calls POST /page-types/{id}/move/preview only.
// It never POSTs /move and does not print a write success or --url.
func runPageTypeMovePreview(cmd *cobra.Command, id, newParent int64) error {
	d, err := command.Build(cmd)
	if err != nil {
		return err
	}
	if err := command.CheckURLDryRun(d, cmd); err != nil {
		return err
	}
	req := api.PageTypeMovePreviewRequest{}
	if cmd.Flags().Changed("new-parent-id") {
		req.NewParentId = i64Ptr(newParent)
	}
	body, apiErr := d.Client.PreviewMovePageType(cmd.Context(), id, req)
	if apiErr != nil {
		return command.RenderError(d.Printer, apiErr, "normatik page-types move --preview")
	}
	d.Printer.PageTypeMoveImpact(body)
	return nil
}

// ---- domain-enums ----

func addDomainEnumsWrites(c *cobra.Command) {
	var createFile, createSpace string
	var autoSort bool
	create := &cobra.Command{
		Use:   "create",
		Short: "Create a domain enum (-f form.json with values[]; --auto-sort-order; --space for one local to a space)",
		RunE: func(cmd *cobra.Command, _ []string) error {
			return runDomainEnumFormWrite(cmd, createFile, autoSort, "normatik domain-enums create", "Domain enum created.",
				func(d *command.Deps, f api.DomainEnumForm) ([]byte, *client.APIError) {
					if createSpace == "" {
						return d.Client.CreateDomainEnum(cmd.Context(), f)
					}
					sp, apiErr := spaceByKey(cmd.Context(), d, createSpace)
					if apiErr != nil {
						return nil, apiErr
					}
					return d.Client.CreateSpaceEnum(cmd.Context(), sp.Id, f)
				}, func(body []byte) string { return domainEnumURL(responseID(body), body) })
		},
	}
	create.Flags().StringVar(&createSpace, "space", "", "create the definition local to this space (key): the space is its origin and the only space that may use it; without --space it is global")
	create.Flags().StringVarP(&createFile, "file", "f", "", "JSON file containing the form (required)")
	_ = create.MarkFlagRequired("file")
	create.Flags().BoolVar(&autoSort, "auto-sort-order", false, "assign values[].sortOrder 0..n-1 in file order")
	command.URLFlag(create)

	var updateFile string
	update := &cobra.Command{
		Use:   "update <id>",
		Short: "Update a domain enum (-f form.json)",
		Long: "Update a domain enum (-f form.json).\n" +
			"Values without inactive keep their flag. Include version (from get -o json) to reject the update if the enumeration changed since.",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			id, perr := command.ParseID(args[0])
			if perr != nil {
				return command.Handled(2)
			}
			return runDomainEnumFormWrite(cmd, updateFile, false, "normatik domain-enums update", "Domain enum updated.",
				func(d *command.Deps, f api.DomainEnumForm) ([]byte, *client.APIError) {
					return d.Client.UpdateDomainEnum(cmd.Context(), id, f)
				}, func(body []byte) string { return domainEnumURL(id, body) })
		},
	}
	// P12: keep the generic -f usage; do not copy page-types full-replace help.
	update.Flags().StringVarP(&updateFile, "file", "f", "", "JSON file containing the form (required)")
	_ = update.MarkFlagRequired("file")
	command.URLFlag(update)
	// Delete points at the bare list route (mapping table): the detail page
	// is gone after the delete.
	del := idWriteURL("delete <id>", "Delete a domain enum", "normatik domain-enums delete", "Domain enum deleted.", "soft",
		func(d *command.Deps, ctx context.Context, id int64) ([]byte, *client.APIError) {
			return d.Client.DeleteDomainEnum(ctx, id)
		}, func(int64) string { return weburl.AdminDomainEnums() })
	addWriteCommands(c, create, update, del)
}

// ---- workflow-roles ----

func addWorkflowRolesWrites(c *cobra.Command) {
	var roles []string
	var space string
	mk := func(use, short, invocation, success string, fn func(*command.Deps, context.Context, int64, string, api.WorkflowRoleForm) ([]byte, *client.APIError)) *cobra.Command {
		cmd := &cobra.Command{Use: use, Short: short, Args: cobra.ExactArgs(1), RunE: func(cmd *cobra.Command, args []string) error {
			id, perr := command.ParseID(args[0])
			if perr != nil {
				return command.Handled(2)
			}
			// WorkflowRoleForm.roles is the complete set of the subject in this space; an
			// empty array removes all roles, so the field is always sent (never null).
			f := api.WorkflowRoleForm{Roles: []api.WorkflowRoleFormRoles{}}
			for _, role := range roles {
				if role = strings.ToUpper(strings.TrimSpace(role)); role != "" {
					f.Roles = append(f.Roles, api.WorkflowRoleFormRoles(role))
				}
			}
			return runWriteURL(cmd, invocation, success, func(d *command.Deps) ([]byte, *client.APIError) { return fn(d, cmd.Context(), id, space, f) },
				func([]byte) string { return weburl.AdminWorkflowRoles() })
		}}
		cmd.Flags().StringSliceVar(&roles, "roles", nil, "complete list of direct roles in the space: REVIEWER,PUBLISHER,SPACE_ADMIN; --roles '' removes all direct roles (roles via groups stay)")
		cmd.Flags().StringVar(&space, "space", "", "space key the role applies to (required while Spaces is enabled; otherwise the default space)")
		command.URLFlag(cmd)
		return cmd
	}
	setUser := mk("set-user <userId>", "Set the roles of a user in a space (replaces the complete set)", "normatik workflow-roles set-user", "Roles set.",
		func(d *command.Deps, ctx context.Context, id int64, space string, f api.WorkflowRoleForm) ([]byte, *client.APIError) {
			return d.Client.SetUserWorkflowRole(ctx, id, space, f)
		})
	setGroup := mk("set-group <groupId>", "Set the roles of a group in a space (replaces the complete set)", "normatik workflow-roles set-group", "Roles set.",
		func(d *command.Deps, ctx context.Context, id int64, space string, f api.WorkflowRoleForm) ([]byte, *client.APIError) {
			return d.Client.SetGroupWorkflowRole(ctx, id, space, f)
		})
	addWriteCommands(c, setUser, setGroup)
}

// ---- landing-settings ----

func addLandingSettingsWrites(c *cobra.Command) {
	var active bool
	var content string
	update := &cobra.Command{
		Use: "update", Short: "Update the landing settings (--active, --content; an omitted flag keeps its current value)",
		RunE: func(cmd *cobra.Command, _ []string) error {
			if !cmd.Flags().Changed("active") && !cmd.Flags().Changed("content") {
				return cmdUsageError(cmd, "nothing to update: pass --active and/or --content")
			}
			return runWriteURL(cmd, "normatik landing-settings update", "Landing settings updated.", func(d *command.Deps) ([]byte, *client.APIError) {
				return updateLandingSettings(cmd, active, content,
					func() (client.SettingsSnapshot, *client.APIError) {
						return d.Client.GetLandingSettingsSnapshot(cmd.Context(), spaceOf(cmd))
					},
					func(form api.LandingSettingsForm, token string) ([]byte, *client.APIError) {
						return d.Client.UpdateLandingSettings(cmd.Context(), form, spaceOf(cmd), token)
					})
			}, func([]byte) string { return weburl.AdminLanding() })
		},
	}
	update.Flags().BoolVar(&active, "active", false, "landing page active (omitted: keep the current value)")
	update.Flags().StringVar(&content, "content", "", "markdown content of the landing page (omitted: keep the current content; '' clears it)")
	command.URLFlag(update)
	addWriteCommands(c, update)
}
