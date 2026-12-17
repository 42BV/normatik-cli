package cli

import (
	"context"

	"github.com/42BV/normatik-cli/internal/api"
	"github.com/42BV/normatik-cli/internal/client"
	"github.com/42BV/normatik-cli/internal/command"
	"github.com/42BV/normatik-cli/internal/weburl"
	"github.com/spf13/cobra"
)

// variadicIDs parses positional args after the first into a []int64.
func variadicIDs(args []string) ([]int64, bool) {
	ids := make([]int64, 0, len(args))
	for _, a := range args {
		id, err := command.ParseID(a)
		if err != nil {
			return nil, false
		}
		ids = append(ids, id)
	}
	return ids, true
}

// ---- property descriptors writes ----

func addPropertyDescriptorWrites(c *cobra.Command) {
	const createPagesAllowedHelp = "allow creating new pages from this reference property (true/false); overrides the form; omit to keep the form's value"
	const requiredHelp = "pages must have a value for this property (true/false); overrides the form; omit to keep the form's value"
	var pageTypeID int64
	var createCreatePagesAllowed, createRequired bool
	create := &cobra.Command{
		Use: "create -f form.json", Short: "Add a property descriptor (--page-type-id, -f form.json, --create-pages-allowed, --required)",
		RunE: func(cmd *cobra.Command, _ []string) error {
			d, err := command.Build(cmd)
			if err != nil {
				return err
			}
			file, _ := cmd.Flags().GetString("file")
			form, lerr := loadForm[api.PropertyDescriptorForm](file)
			if lerr != nil {
				d.Printer.Message("Error [FORM]: could not read -f %q: %v", file, lerr)
				return command.Handled(2)
			}
			if v := changedBool(cmd, "create-pages-allowed", createCreatePagesAllowed); v != nil {
				form.CreatePagesAllowed = v
			}
			if v := changedBool(cmd, "required", createRequired); v != nil {
				form.Required = v
			}
			return runWriteURL(cmd, "normatik property-descriptors create", "Property descriptor created.", func(d *command.Deps) ([]byte, *client.APIError) {
				return d.Client.CreatePropertyDescriptor(cmd.Context(), pageTypeID, form)
			}, func([]byte) string { return lookupPageTypeURL(cmd, d, pageTypeID) }, "id", "name", "dataType")
		},
	}
	create.Flags().Int64Var(&pageTypeID, "page-type-id", 0, "page type id (required)")
	create.Flags().StringP("file", "f", "", "JSON file with the form (required)")
	create.Flags().BoolVar(&createCreatePagesAllowed, "create-pages-allowed", false, createPagesAllowedHelp)
	create.Flags().BoolVar(&createRequired, "required", false, requiredHelp)
	_ = create.MarkFlagRequired("page-type-id")
	_ = create.MarkFlagRequired("file")
	command.URLFlag(create)

	var updateCreatePagesAllowed, updateRequired bool
	update := &cobra.Command{
		Use: "update <id>", Short: "Update a property descriptor (-f form.json, --create-pages-allowed, --required)", Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			id, perr := command.ParseID(args[0])
			if perr != nil {
				return command.Handled(2)
			}
			d, err := command.Build(cmd)
			if err != nil {
				return err
			}
			file, _ := cmd.Flags().GetString("file")
			form, lerr := loadForm[api.PropertyDescriptorForm](file)
			if lerr != nil {
				d.Printer.Message("Error [FORM]: could not read -f %q: %v", file, lerr)
				return command.Handled(2)
			}
			if v := changedBool(cmd, "create-pages-allowed", updateCreatePagesAllowed); v != nil {
				form.CreatePagesAllowed = v
			}
			if v := changedBool(cmd, "required", updateRequired); v != nil {
				form.Required = v
			}
			body, apiErr := d.Client.UpdatePropertyDescriptor(cmd.Context(), id, form)
			if apiErr != nil {
				return command.RenderError(d.Printer, apiErr, "normatik property-descriptors update")
			}
			writeResult(d, body, "Property descriptor updated.")
			return nil
		},
	}
	update.Flags().StringP("file", "f", "", "JSON file containing the form (required)")
	update.Flags().BoolVar(&updateCreatePagesAllowed, "create-pages-allowed", false, createPagesAllowedHelp)
	update.Flags().BoolVar(&updateRequired, "required", false, requiredHelp)
	_ = update.MarkFlagRequired("file")
	del := idWrite("delete <id>", "Delete a property descriptor", "normatik property-descriptors delete", "Property descriptor deleted.", "soft",
		func(d *command.Deps, ctx context.Context, id int64) ([]byte, *client.APIError) {
			return d.Client.DeletePropertyDescriptor(ctx, id)
		})

	swap := &cobra.Command{
		Use: "swap <fromId> <toId>", Short: "Swap two property descriptors", Args: cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			from, e1 := command.ParseID(args[0])
			to, e2 := command.ParseID(args[1])
			if e1 != nil || e2 != nil {
				return command.Handled(2)
			}
			return runWrite(cmd, "normatik property-descriptors swap", "Descriptors swapped.", func(d *command.Deps) ([]byte, *client.APIError) {
				return d.Client.SwapPropertyDescriptors(cmd.Context(), from, to)
			})
		},
	}
	var sortPageTypeID int64
	sort := &cobra.Command{
		Use: "sort --page-type-id <id> <descriptorId...>", Short: "Sort property descriptors of a page type", Args: cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ids, ok := variadicIDs(args)
			if !ok {
				return command.Handled(2)
			}
			return runWriteURLFor(cmd, "normatik property-descriptors sort", "Descriptors sorted.", func(d *command.Deps) ([]byte, *client.APIError) {
				return d.Client.SortPropertyDescriptors(cmd.Context(), sortPageTypeID, ids)
			}, func(d *command.Deps, _ []byte) string { return lookupPageTypeURL(cmd, d, sortPageTypeID) })
		},
	}
	sort.Flags().Int64Var(&sortPageTypeID, "page-type-id", 0, "page type id (required)")
	_ = sort.MarkFlagRequired("page-type-id")
	command.URLFlag(sort)
	dcSort := &cobra.Command{
		Use: "display-columns-sort <descriptorId> <id...>", Short: "Sort display-columns of a descriptor", Args: cobra.MinimumNArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			descID, perr := command.ParseID(args[0])
			if perr != nil {
				return command.Handled(2)
			}
			ids, ok := variadicIDs(args[1:])
			if !ok {
				return command.Handled(2)
			}
			return runWrite(cmd, "normatik property-descriptors display-columns-sort", "Display-columns sorted.", func(d *command.Deps) ([]byte, *client.APIError) {
				return d.Client.SortDisplayColumns(cmd.Context(), descID, ids)
			})
		},
	}
	defaultGroup := &cobra.Command{
		Use: "default", Short: "Local default-value row for a page type and descriptor (tri-state: get, set, clear)",
		RunE: command.UnknownSub,
	}
	var defaultGetPageTypeID int64
	defaultGet := &cobra.Command{
		Use: "get <descriptorId>", Short: "Get the local default-value row (state INHERIT/VALUE/EMPTY)", Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			descID, perr := command.ParseID(args[0])
			if perr != nil {
				return command.Handled(2)
			}
			return runObject(cmd, "normatik property-descriptors default get", func(d *command.Deps) ([]byte, *client.APIError) {
				return d.Client.GetPropertyDescriptorDefault(cmd.Context(), defaultGetPageTypeID, descID)
			}, "state", "payload")
		},
	}
	defaultGet.Flags().Int64Var(&defaultGetPageTypeID, "page-type-id", 0, "page type id (required)")
	_ = defaultGet.MarkFlagRequired("page-type-id")

	var defaultSetPageTypeID int64
	var defaultSetFile string
	var defaultSetEmpty bool
	defaultSet := &cobra.Command{
		Use: "set <descriptorId> -f payload.json", Short: "Set the default value (-f payload.json), or set \"Explicitly no default\" (--empty, state EMPTY)", Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			descID, perr := command.ParseID(args[0])
			if perr != nil {
				return command.Handled(2)
			}
			d, err := command.Build(cmd)
			if err != nil {
				return err
			}
			var form api.DefaultValueSetForm
			if !defaultSetEmpty {
				if defaultSetFile == "" {
					d.Printer.Message("Error [FORM]: -f is required unless --empty is set")
					return command.Handled(2)
				}
				f, lerr := loadForm[api.DefaultValueSetForm](defaultSetFile)
				if lerr != nil {
					d.Printer.Message("Error [FORM]: could not read -f %q: %v", defaultSetFile, lerr)
					return command.Handled(2)
				}
				form = f
			}
			return runWrite(cmd, "normatik property-descriptors default set", "Default value set.", func(d *command.Deps) ([]byte, *client.APIError) {
				return d.Client.SetPropertyDescriptorDefault(cmd.Context(), defaultSetPageTypeID, descID, form)
			})
		},
	}
	defaultSet.Flags().Int64Var(&defaultSetPageTypeID, "page-type-id", 0, "page type id (required)")
	_ = defaultSet.MarkFlagRequired("page-type-id")
	defaultSet.Flags().StringVarP(&defaultSetFile, "file", "f", "", "JSON file with the payload (required unless --empty)")
	defaultSet.Flags().BoolVar(&defaultSetEmpty, "empty", false, "set \"Explicitly no default\" (state EMPTY) instead of a value: new pages of this page type start empty")

	var defaultClearPageTypeID int64
	defaultClear := &cobra.Command{
		Use: "clear <descriptorId>", Short: "Remove this page type's own default so it inherits (state INHERIT, not allowed on the declaring page type)", Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			descID, perr := command.ParseID(args[0])
			if perr != nil {
				return command.Handled(2)
			}
			return runWrite(cmd, "normatik property-descriptors default clear", "Default value reverted to inherit.", func(d *command.Deps) ([]byte, *client.APIError) {
				return d.Client.ClearPropertyDescriptorDefault(cmd.Context(), defaultClearPageTypeID, descID)
			})
		},
	}
	defaultClear.Flags().Int64Var(&defaultClearPageTypeID, "page-type-id", 0, "page type id (required)")
	_ = defaultClear.MarkFlagRequired("page-type-id")
	// default get is a plain GET (state INHERIT/VALUE/EMPTY on an existing pair is
	// always readable) — only set/clear mutate, so they alone are write-marked
	// individually; markWriteTree on the group itself would over-mark get too (RO2,
	// see commandtree.go).
	markWriteTree(defaultSet)
	markWriteTree(defaultClear)
	defaultGroup.AddCommand(defaultGet, defaultSet, defaultClear)

	visibilityGroup := &cobra.Command{
		Use: "visibility-override", Short: "Local visibility-override row for a page type and descriptor (get, set)",
		RunE: command.UnknownSub,
	}
	var voGetPageTypeID int64
	voGet := &cobra.Command{
		Use: "get <descriptorId>", Short: "Get the local visibility-override row", Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			descID, perr := command.ParseID(args[0])
			if perr != nil {
				return command.Handled(2)
			}
			return runObject(cmd, "normatik property-descriptors visibility-override get", func(d *command.Deps) ([]byte, *client.APIError) {
				return d.Client.GetPropertyDescriptorVisibilityOverride(cmd.Context(), voGetPageTypeID, descID)
			}, "overridden", "hidden")
		},
	}
	voGet.Flags().Int64Var(&voGetPageTypeID, "page-type-id", 0, "page type id (required)")
	_ = voGet.MarkFlagRequired("page-type-id")

	var voSetPageTypeID int64
	var voHidden bool
	voSet := &cobra.Command{
		Use: "set <descriptorId> --hidden", Short: "Hide or unhide an inherited descriptor on a page type (--hidden=true|false)", Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			descID, perr := command.ParseID(args[0])
			if perr != nil {
				return command.Handled(2)
			}
			return runWrite(cmd, "normatik property-descriptors visibility-override set", "Visibility override set.", func(d *command.Deps) ([]byte, *client.APIError) {
				return d.Client.SetPropertyDescriptorVisibilityOverride(
					cmd.Context(), voSetPageTypeID, descID, api.PropertyDescriptorVisibilityForm{Hidden: voHidden})
			})
		},
	}
	voSet.Flags().Int64Var(&voSetPageTypeID, "page-type-id", 0, "page type id (required)")
	_ = voSet.MarkFlagRequired("page-type-id")
	voSet.Flags().BoolVar(&voHidden, "hidden", false, "hide (true) or unhide (false) the descriptor on this page type (required)")
	_ = voSet.MarkFlagRequired("hidden")
	// visibility-override get is a plain GET; only set mutates — same RO2 reasoning
	// as defaultGroup above.
	markWriteTree(voSet)
	visibilityGroup.AddCommand(voGet, voSet)

	addWriteCommands(c, create, update, del, swap, sort, dcSort)
	c.AddCommand(defaultGroup, visibilityGroup)
}

// ---- work items writes (--page-id from the parent persistent flag) ----

func addWorkItemsWrites(c *cobra.Command) {
	pageID := func(cmd *cobra.Command) int64 { v, _ := cmd.Flags().GetInt64("page-id"); return v }

	var typeSlug, desc, identifier string
	create := &cobra.Command{
		Use: "create", Short: "Create a work item (--type-slug, --description, --identifier)",
		RunE: func(cmd *cobra.Command, _ []string) error {
			f := api.WorkItemCreateForm{TypeSlug: typeSlug}
			if cmd.Flags().Changed("description") {
				f.Description = strPtr(desc)
			}
			if cmd.Flags().Changed("identifier") {
				f.Identifier = strPtr(identifier)
			}
			return runWriteURL(cmd, "normatik work-items create", "Work item created.", func(d *command.Deps) ([]byte, *client.APIError) {
				return d.Client.CreateWorkItem(cmd.Context(), pageID(cmd), f)
			}, func([]byte) string { return weburl.Page(pageID(cmd)) }, "id", "typeSlug")
		},
	}
	create.Flags().StringVar(&typeSlug, "type-slug", "", "work-item-type slug (required)")
	create.Flags().StringVar(&desc, "description", "", "description")
	create.Flags().StringVar(&identifier, "identifier", "", "task ID (optional, unique across all tasks)")
	_ = create.MarkFlagRequired("type-slug")
	command.URLFlag(create)

	var edesc, eidentifier string
	edit := &cobra.Command{
		Use: "edit <workItemId>", Short: "Update a work item (--description, --identifier)", Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			wid, perr := command.ParseID(args[0])
			if perr != nil {
				return command.Handled(2)
			}
			f := api.WorkItemEditForm{}
			if cmd.Flags().Changed("description") {
				f.Description = strPtr(edesc)
			}
			if cmd.Flags().Changed("identifier") {
				f.Identifier = strPtr(eidentifier)
			}
			return runWriteURL(cmd, "normatik work-items edit", "Work item updated.", func(d *command.Deps) ([]byte, *client.APIError) {
				return d.Client.EditWorkItem(cmd.Context(), pageID(cmd), wid, f)
			}, func([]byte) string { return weburl.Page(pageID(cmd)) })
		},
	}
	edit.Flags().StringVar(&edesc, "description", "", "new description")
	edit.Flags().StringVar(&eidentifier, "identifier", "", "task ID (optional, unique across all tasks; empty removes it)")
	command.URLFlag(edit)

	del := &cobra.Command{
		Use: "delete <workItemId>", Short: "Delete a work item", Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			wid, perr := command.ParseID(args[0])
			if perr != nil {
				return command.Handled(2)
			}
			d, err := command.Build(cmd)
			if err != nil {
				return err
			}
			if e := confirmSoft(cmd, d); e != nil {
				return e
			}
			body, apiErr := d.Client.DeleteWorkItem(cmd.Context(), pageID(cmd), wid)
			if apiErr != nil {
				return command.RenderError(d.Printer, apiErr, "normatik work-items delete")
			}
			if command.PrintURL(d, cmd, weburl.Page(pageID(cmd))) {
				return nil
			}
			writeResult(d, body, "Work item deleted.")
			return nil
		},
	}
	addSoftConfirm(del)
	command.URLFlag(del)

	var text string
	comment := &cobra.Command{
		Use: "comment <workItemId>", Short: "Post a comment (--text)", Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			wid, perr := command.ParseID(args[0])
			if perr != nil {
				return command.Handled(2)
			}
			return runWriteURL(cmd, "normatik work-items comment", "Comment posted.", func(d *command.Deps) ([]byte, *client.APIError) {
				return d.Client.CommentWorkItem(cmd.Context(), pageID(cmd), wid, api.WorkItemCommentForm{Text: text})
			}, func([]byte) string { return weburl.Page(pageID(cmd)) })
		},
	}
	comment.Flags().StringVar(&text, "text", "", "comment text (required)")
	_ = comment.MarkFlagRequired("text")
	command.URLFlag(comment)

	var toValueID int64
	var tcomment string
	transition := &cobra.Command{
		Use: "transition <workItemId>", Short: "Perform a transition (--to-value-id)", Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			wid, perr := command.ParseID(args[0])
			if perr != nil {
				return command.Handled(2)
			}
			f := api.WorkItemTransitionForm{ToValueId: toValueID}
			if cmd.Flags().Changed("comment") {
				f.Comment = strPtr(tcomment)
			}
			return runWriteURL(cmd, "normatik work-items transition", "Transition performed.", func(d *command.Deps) ([]byte, *client.APIError) {
				return d.Client.TransitionWorkItem(cmd.Context(), pageID(cmd), wid, f)
			}, func([]byte) string { return weburl.Page(pageID(cmd)) })
		},
	}
	transition.Flags().Int64Var(&toValueID, "to-value-id", 0, "target status value id (required, see work-items transitions)")
	transition.Flags().StringVar(&tcomment, "comment", "", "optional note")
	_ = transition.MarkFlagRequired("to-value-id")
	command.URLFlag(transition)

	addWriteCommands(c, create, edit, del, comment, transition)
}

// ---- work-item-types writes (slug-keyed) ----

func addWorkItemTypesWrites(c *cobra.Command) {
	var name, slug, createSpace string
	var domainEnumID, defaultStatusID int64
	create := &cobra.Command{
		Use: "create", Short: "Create a work item type (--name, --slug; --space for one local to a space)",
		RunE: func(cmd *cobra.Command, _ []string) error {
			f := api.WorkItemTypeCreateForm{}
			if cmd.Flags().Changed("name") {
				f.Name = strPtr(name)
			}
			if cmd.Flags().Changed("slug") {
				f.Slug = strPtr(slug)
			}
			if cmd.Flags().Changed("domain-enum-id") {
				f.DomainEnumId = i64Ptr(domainEnumID)
			}
			if cmd.Flags().Changed("default-status-value-id") {
				f.DefaultStatusValueId = i64Ptr(defaultStatusID)
			}
			return runWriteURL(cmd, "normatik work-item-types create", "Work item type created.", func(d *command.Deps) ([]byte, *client.APIError) {
				if createSpace == "" {
					return d.Client.CreateWorkItemType(cmd.Context(), f)
				}
				sp, apiErr := spaceByKey(cmd.Context(), d, createSpace)
				if apiErr != nil {
					return nil, apiErr
				}
				return d.Client.CreateSpaceWorkItemType(cmd.Context(), sp.Id, f)
			}, func(body []byte) string { return workItemTypeURL(responseSlug(body), body) }, "slug", "name")
		},
	}
	create.Flags().StringVar(&name, "name", "", "name")
	create.Flags().StringVar(&slug, "slug", "", "slug")
	create.Flags().Int64Var(&domainEnumID, "domain-enum-id", 0, "linked domain enum id")
	create.Flags().Int64Var(&defaultStatusID, "default-status-value-id", 0, "default status value id")
	create.Flags().StringVar(&createSpace, "space", "", "create the definition local to this space (key): the space is its origin and the only space that may use it; without --space it is global")
	command.URLFlag(create)

	update := &cobra.Command{
		Use: "update <slug> --space <key> -f form.json", Short: "Update a work item type (-f form.json)", Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			d, err := command.Build(cmd)
			if err != nil {
				return err
			}
			space, serr := requireDefinitionSpace(cmd, d, definitionSpaceRequiredHint)
			if serr != nil {
				return serr
			}
			file, _ := cmd.Flags().GetString("file")
			f, lerr := loadForm[api.WorkItemTypeUpdateForm](file)
			if lerr != nil {
				d.Printer.Message("Error [FORM]: could not read -f %q: %v", file, lerr)
				return command.Handled(2)
			}
			return runWriteURL(cmd, "normatik work-item-types update", "Work item type updated.", func(d *command.Deps) ([]byte, *client.APIError) {
				return d.Client.UpdateWorkItemType(cmd.Context(), args[0], space, f)
			}, func(body []byte) string { return workItemTypeURL(args[0], body) })
		},
	}
	update.Flags().StringP("file", "f", "", "JSON file with the form (required)")
	_ = update.MarkFlagRequired("file")
	addDefinitionSpaceFlag(update)
	command.URLFlag(update)

	// Delete points at the bare list route (mapping table): the detail page
	// is gone after the delete.
	del := &cobra.Command{
		Use: "delete <slug> --space <key>", Short: "Delete a work item type", Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			d, err := command.Build(cmd)
			if err != nil {
				return err
			}
			space, serr := requireDefinitionSpace(cmd, d, definitionSpaceRequiredHint)
			if serr != nil {
				return serr
			}
			if e := confirmHard(cmd, d, args[0]); e != nil {
				return e
			}
			body, apiErr := d.Client.DeleteWorkItemType(cmd.Context(), args[0], space)
			if apiErr != nil {
				return command.RenderError(d.Printer, apiErr, "normatik work-item-types delete")
			}
			if command.PrintURL(d, cmd, weburl.AdminWorkItemTypes()) {
				return nil
			}
			writeResult(d, body, "Work item type deleted.")
			return nil
		},
	}
	addHardConfirm(del)
	addDefinitionSpaceFlag(del)
	command.URLFlag(del)

	transitions := &cobra.Command{Use: "transitions", Short: "Transitions of a work item type (add, update, remove)", RunE: command.UnknownSub}
	addT := &cobra.Command{
		Use: "add <typeSlug> --space <key> -f form.json", Short: "Add a transition (-f form.json)", Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			d, err := command.Build(cmd)
			if err != nil {
				return err
			}
			space, serr := requireDefinitionSpace(cmd, d, definitionSpaceRequiredHint)
			if serr != nil {
				return serr
			}
			file, _ := cmd.Flags().GetString("file")
			f, lerr := loadForm[api.WorkItemTransitionCreateForm](file)
			if lerr != nil {
				d.Printer.Message("Error [FORM]: could not read -f %q: %v", file, lerr)
				return command.Handled(2)
			}
			return runWriteURL(cmd, "normatik work-item-types transitions add", "Transition added.", func(d *command.Deps) ([]byte, *client.APIError) {
				return d.Client.AddWorkItemTransition(cmd.Context(), args[0], space, f)
			}, func([]byte) string { return lookupWorkItemTypeURL(cmd, d, args[0], space) })
		},
	}
	addT.Flags().StringP("file", "f", "", "JSON file with the form (required)")
	_ = addT.MarkFlagRequired("file")
	addDefinitionSpaceFlag(addT)
	command.URLFlag(addT)
	updT := &cobra.Command{
		Use: "update <typeSlug> <transitionId> --space <key> -f form.json", Short: "Update a transition (-f form.json)", Args: cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			tid, perr := command.ParseID(args[1])
			if perr != nil {
				return command.Handled(2)
			}
			d, err := command.Build(cmd)
			if err != nil {
				return err
			}
			space, serr := requireDefinitionSpace(cmd, d, definitionSpaceRequiredHint)
			if serr != nil {
				return serr
			}
			file, _ := cmd.Flags().GetString("file")
			f, lerr := loadForm[api.WorkItemTransitionUpdateForm](file)
			if lerr != nil {
				d.Printer.Message("Error [FORM]: could not read -f %q: %v", file, lerr)
				return command.Handled(2)
			}
			return runWriteURL(cmd, "normatik work-item-types transitions update", "Transition updated.", func(d *command.Deps) ([]byte, *client.APIError) {
				return d.Client.UpdateWorkItemTransition(cmd.Context(), args[0], space, tid, f)
			}, func([]byte) string { return lookupWorkItemTypeURL(cmd, d, args[0], space) })
		},
	}
	updT.Flags().StringP("file", "f", "", "JSON file with the form (required)")
	_ = updT.MarkFlagRequired("file")
	addDefinitionSpaceFlag(updT)
	command.URLFlag(updT)
	remT := &cobra.Command{
		Use: "remove <typeSlug> <transitionId> --space <key>", Short: "Remove a transition", Args: cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			tid, perr := command.ParseID(args[1])
			if perr != nil {
				return command.Handled(2)
			}
			d, err := command.Build(cmd)
			if err != nil {
				return err
			}
			space, serr := requireDefinitionSpace(cmd, d, definitionSpaceRequiredHint)
			if serr != nil {
				return serr
			}
			if e := confirmSoft(cmd, d); e != nil {
				return e
			}
			body, apiErr := d.Client.RemoveWorkItemTransition(cmd.Context(), args[0], space, tid)
			if apiErr != nil {
				return command.RenderError(d.Printer, apiErr, "normatik work-item-types transitions remove")
			}
			if command.PrintURL(d, cmd, lookupWorkItemTypeURL(cmd, d, args[0], space)) {
				return nil
			}
			writeResult(d, body, "Transition removed.")
			return nil
		},
	}
	addDefinitionSpaceFlag(remT)
	command.URLFlag(remT)
	addSoftConfirm(remT)
	transitions.AddCommand(addT, updT, remT)
	addWriteCommands(c, create, update, del, transitions)
}
