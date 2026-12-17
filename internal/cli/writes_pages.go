package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"strings"

	"github.com/42BV/normatik-cli/internal/api"
	"github.com/42BV/normatik-cli/internal/client"
	"github.com/42BV/normatik-cli/internal/command"
	"github.com/42BV/normatik-cli/internal/localfile"
	"github.com/42BV/normatik-cli/internal/render"
	"github.com/42BV/normatik-cli/internal/weburl"
	"github.com/spf13/cobra"
)

// ---- pages writes ----

func addPagesWrites(parent *cobra.Command) {
	var name, content, file, timezone string
	var version int64
	var dryRun bool
	var props, unsets []string
	update := &cobra.Command{
		Use:   "update <id>",
		Short: "Update a page (--name/--content, --property, -f for propertyValues, --dry-run)",
		Example: "  normatik pages update 7 --name \"New title\"\n" +
			"  normatik pages update 7 --property \"Status=Approved\" --property \"Owner=email:a@b.nl\"\n" +
			"      # Owner is a USER_LIST property: pass email:<addr> for an account or ext:<name> for an external user (there is no separate 'user' type)\n" +
			"  normatik pages update 7 --unset-property \"Affected assets\"   # removes every asset link, including frozen ones\n" +
			"  normatik pages update 7 -f page.json --property X=1  # flags layer over the form",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			id, perr := command.ParseID(args[0])
			if perr != nil {
				return command.Handled(2)
			}
			d, err := command.Build(cmd)
			if err != nil {
				return err
			}
			if err := command.CheckURLDryRun(d, cmd); err != nil {
				return err
			}
			var f api.PageEditForm
			if file != "" {
				loaded, lerr := loadForm[api.PageEditForm](file)
				if lerr != nil {
					d.Printer.Message("Error [FORM]: could not read -f %q: %v", file, lerr)
					return command.Handled(2)
				}
				f = loaded
			}
			if cmd.Flags().Changed("name") {
				f.Name = strPtr(name)
			}
			if cmd.Flags().Changed("content") {
				f.Content = strPtr(content)
			}
			// The optimistic-lock token is mandatory for a real write (backend: 428
			// UPDATE_PRECONDITION_REQUIRED). Presence is tracked explicitly: version 0
			// is a legitimate token, so the decoded int64 cannot tell "absent" apart.
			hasVersion := cmd.Flags().Changed("version") || (file != "" && formHasKey(file, "version"))
			if cmd.Flags().Changed("version") {
				f.Version = version
			}
			hasProps := len(props) > 0 || len(unsets) > 0
			hasFormProps := len(derefEditValues(f.PropertyValues)) > 0
			if dryRun {
				// Combination rule: with --content we validate the markdown first
				// (unchanged /content/validate behaviour); when there are property
				// values — from --property flags OR from a -f form — we print the
				// payload that would be sent. Never a write. A -f preview is the
				// PageEditForm as sent (PUT merge: omitted/null fields are kept).
				if f.Content == nil && !hasProps && !hasFormProps {
					d.Printer.Message("Error [USAGE]: --dry-run needs --content/-f content and/or --property/-f propertyValues to preview")
					return command.Handled(2)
				}
				if f.Content != nil {
					if err := validateContent(cmd, d, *f.Content, i64Ptr(id), nil, "", false); err != nil {
						return err
					}
				}
				if hasProps {
					// Property flags route via PATCH — preview the resolved PagePatchForm.
					return previewPageProperties(cmd, d, id, f, hasVersion, props, unsets, timezone)
				}
				if hasFormProps {
					// A -f form (no flags) routes via PUT merge: preview the PageEditForm
					// itself. Omitted fields are kept by the backend. A dry run needs no
					// version; when none was given the preview omits it rather than
					// showing a misleading 0.
					d.Printer.DryRun(previewPayload(f, hasVersion))
				}
				return nil
			}
			// A real update must change something: a --name/--content flag, property
			// flags, or a -f form. Without any, the PATCH reroute would send an empty
			// delta that the backend still materializes as a no-op carry-forward
			// revision (version churn) — refuse it up front. (Before the PATCH reroute
			// this hit a null-version PUT and 409'd by accident.)
			if !cmd.Flags().Changed("name") && !cmd.Flags().Changed("content") && !hasProps && file == "" {
				d.Printer.Message("Error [USAGE]: nothing to update — pass --name/--content, --property/--unset-property, or -f <form>")
				return command.Handled(2)
			}
			// Fail closed BEFORE any write: the token must come from an earlier read
			// (tree or page get) — the CLI never fetches or fills it in (CR verplichte
			// lockversie: no force path, no fallback to a freshly fetched token).
			if !hasVersion {
				d.Printer.LocalError("VERSION_REQUIRED",
					"a real update requires the optimistic-lock token: pass --version (or \"version\" in the -f form)",
					fmt.Sprintf("read lockVersion from `normatik pages tree` or `normatik pages get %d` and pass it unchanged as --version; --dry-run needs no version", id),
					2)
				return command.Handled(2)
			}
			// Route selection: a -f form without property flags is a PUT with merge
			// semantics (omitted/null name, content and propertyValues are kept).
			// Property flags route via PATCH and fetch page metadata only to resolve
			// descriptor names — never to replace the caller's version. A plain
			// --name/--content change is a PATCH without any page GET.
			if file != "" && !hasProps {
				return updatePagePut(cmd, d, id, f)
			}
			if hasProps {
				return updatePageProperties(cmd, d, id, f, props, unsets, timezone)
			}
			return updatePageSimplePatch(cmd, d, id, f)
		},
	}
	update.Flags().StringVar(&name, "name", "", "new name")
	update.Flags().StringVar(&content, "content", "", "new markdown content")
	update.Flags().Int64Var(&version, "version", 0, "required for a real update: the lockVersion read from `pages tree` or `pages get` (optimistic locking; missing → 428, stale → 409)")
	update.Flags().StringVarP(&file, "file", "f", "", "JSON file with PageEditForm (incl. propertyValues); PUT merge — omitted/null fields are kept, empty string is an explicit write. Use --property/--unset-property for PATCH (unset removes a property)")
	update.Flags().StringArrayVar(&props, "property", nil, "set a property: \"name=value\" (repeatable; ENUM_LIST is comma-separated names or id:<n>; routes via PATCH; see `pages describe-properties`)")
	update.Flags().StringArrayVar(&unsets, "unset-property", nil, "clear a property by name (repeatable; routes via PATCH). For an asset property this removes every link, including frozen ones")
	update.Flags().StringVar(&timezone, "timezone", "", "IANA zone for DATE_TIME properties (default: host local zone)")
	update.Flags().BoolVar(&dryRun, "dry-run", false, "preview without saving: validate --content via /content/validate and/or print the resolved --property PATCH payload")
	command.URLFlag(update)

	del := idWrite("delete <id>", "Delete a page (move to trash)", "normatik pages delete", "Page deleted (moved to trash).", "soft",
		func(d *command.Deps, ctx context.Context, id int64) ([]byte, *client.APIError) {
			return d.Client.DeletePage(ctx, id)
		})

	var reason string
	archive := &cobra.Command{
		Use: "archive <id>", Short: "Archive a page (--reason required)", Args: cobra.ExactArgs(1),
		Example: "  normatik pages archive 42 --reason \"Retentie verlopen\"",
		RunE: func(cmd *cobra.Command, args []string) error {
			id, perr := command.ParseID(args[0])
			if perr != nil {
				return command.Handled(2)
			}
			// MarkFlagRequired only rejects an ABSENT --reason; a blank or
			// whitespace-only value must fail here, before any request is sent
			// (ArchivePageForm.reason has minLength 1). Rendered via render.New
			// rather than command.Build so a missing base-URL/credential cannot
			// turn this usage error into an exit-78 auth error.
			if strings.TrimSpace(reason) == "" {
				output, _ := cmd.Flags().GetString("output")
				render.New(output).Message("Error [USAGE]: --reason must not be empty; archiving a page requires a reason.")
				return command.Handled(2)
			}
			f := api.ArchivePageForm{Reason: reason}
			return runWrite(cmd, "normatik pages archive", "Page archived.", func(d *command.Deps) ([]byte, *client.APIError) {
				return d.Client.ArchivePage(cmd.Context(), id, f)
			})
		},
	}
	archive.Flags().StringVar(&reason, "reason", "", "reason for archiving (required, non-empty)")
	_ = archive.MarkFlagRequired("reason")

	var parentID int64
	move := &cobra.Command{
		Use: "move <id>", Short: "Move a page (--parent or --root; omit = root)", Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			id, perr := command.ParseID(args[0])
			if perr != nil {
				return command.Handled(2)
			}
			f := api.PageMoveForm{}
			if cmd.Flags().Changed("parent") {
				f.ParentId = i64Ptr(parentID)
			}
			d, err := command.Build(cmd)
			if err != nil {
				return err
			}
			body, apiErr := d.Client.MovePage(cmd.Context(), id, f)
			if apiErr != nil {
				return command.RenderError(d.Printer, apiErr, "normatik pages move")
			}
			if command.PrintURL(d, cmd, weburl.Page(id)) {
				return nil
			}
			writeResult(d, body, "Page moved.")
			return nil
		},
	}
	move.Flags().Int64Var(&parentID, "parent", 0, "new parent page id (omit for root)")
	move.Flags().Bool("root", false, "move to root (exclusive with --parent)")
	move.MarkFlagsMutuallyExclusive("root", "parent")
	command.URLFlag(move)

	sortCh := &cobra.Command{
		Use: "sort-children <parentId> <childId...>", Short: "Sort the children of a page", Args: cobra.MinimumNArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			pid, perr := command.ParseID(args[0])
			if perr != nil {
				return command.Handled(2)
			}
			ids, ok := variadicIDs(args[1:])
			if !ok {
				return command.Handled(2)
			}
			d, err := command.Build(cmd)
			if err != nil {
				return err
			}
			body, apiErr := d.Client.SortChildren(cmd.Context(), pid, ids)
			if apiErr != nil {
				return command.RenderError(d.Printer, apiErr, "normatik pages sort-children")
			}
			if command.PrintURL(d, cmd, weburl.PageSortChildren(pid)) {
				return nil
			}
			writeResult(d, body, "Children sorted.")
			return nil
		},
	}
	command.URLFlag(sortCh)

	migrateSortRoot := &cobra.Command{
		Use: "migrate-sort-root <pageId...>", Short: "Set the order of root pages, bypassing sortableChildPages validation (migration)", Args: cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ids, ok := variadicIDs(args)
			if !ok {
				return command.Handled(2)
			}
			d, err := command.Build(cmd)
			if err != nil {
				return err
			}
			body, apiErr := d.Client.MigrateSortRootPages(cmd.Context(), ids)
			if apiErr != nil {
				return command.RenderError(d.Printer, apiErr, "normatik pages migrate-sort-root")
			}
			if command.PrintURL(d, cmd, weburl.Pages()) {
				return nil
			}
			writeResult(d, body, "Root pages sorted.")
			return nil
		},
	}
	command.URLFlag(migrateSortRoot)

	migrateSortChildren := &cobra.Command{
		Use: "migrate-sort-children <parentId> <childId...>", Short: "Set the order of a page's children, bypassing sortableChildPages validation (migration)", Args: cobra.MinimumNArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			pid, perr := command.ParseID(args[0])
			if perr != nil {
				return command.Handled(2)
			}
			ids, ok := variadicIDs(args[1:])
			if !ok {
				return command.Handled(2)
			}
			d, err := command.Build(cmd)
			if err != nil {
				return err
			}
			body, apiErr := d.Client.MigrateSortChildren(cmd.Context(), pid, ids)
			if apiErr != nil {
				return command.RenderError(d.Printer, apiErr, "normatik pages migrate-sort-children")
			}
			if command.PrintURL(d, cmd, weburl.PageSortChildren(pid)) {
				return nil
			}
			writeResult(d, body, "Children sorted.")
			return nil
		},
	}
	command.URLFlag(migrateSortChildren)

	addWriteCommands(parent, update, del, archive, move, newPagesMoveToSpaceCmd(), sortCh, migrateSortRoot, migrateSortChildren)
}

// buildPropertyPatch resolves --property / --unset-property against the page's
// live metadata (a GET page response — availablePropertyDescriptors + version —
// never a write) into a PagePatchForm ready to send. Shared by the real PATCH
// path and the --dry-run preview. On a client-side validation failure it renders
// the error and returns the carried exit code.
func buildPropertyPatch(cmd *cobra.Command, d *command.Deps, id int64, f api.PageEditForm, props, unsets []string, timezone string) (api.PagePatchForm, *api.PublicPageCompositeResult, error) {
	page, apiErr := fetchPage(cmd.Context(), d.Client, id)
	if apiErr != nil {
		return api.PagePatchForm{}, nil, command.RenderError(d.Printer, apiErr, updateInvocation(id))
	}
	tz := timezone
	if tz == "" {
		tz = localZoneName()
	}
	pd := propertyDispatcher{lookup: newCachingLookup(newClientLookup(d.Client, spaceOf(cmd))), timezone: tz}
	values, unsetIDs, pferr := applyPropertyFlagsPatch(
		cmd.Context(), derefEditValues(f.PropertyValues), props, unsets,
		page.AvailablePropertyDescriptors, pd)
	if pferr != nil {
		return api.PagePatchForm{}, nil, renderPropError(d, pferr, updateInvocation(id))
	}

	patch := api.PagePatchForm{Name: f.Name, Content: f.Content}
	if len(values) > 0 {
		patch.PropertyValues = &values
	}
	if len(unsetIDs) > 0 {
		patch.UnsetPropertyDescriptorIds = &unsetIDs
	}
	// The metadata GET above may report a newer page version; it never replaces
	// the caller's token — a stale token must surface as a 409, not be papered over.
	patch.Version = f.Version
	return patch, page, nil
}

// updatePagePut performs a -f form page update via PUT with the caller's version.
// Plain --name/--content flag updates route via PATCH. PUT merges omitted/null
// name, content and propertyValues; an empty string is an explicit write.
// Removing a property is PATCH --unset-property only.
func updatePagePut(cmd *cobra.Command, d *command.Deps, id int64, f api.PageEditForm) error {
	body, apiErr := d.Client.UpdatePage(cmd.Context(), id, f)
	if apiErr != nil {
		return command.RenderError(d.Printer, apiErr, updateInvocation(id))
	}
	if command.PrintURL(d, cmd, weburl.Page(id)) {
		return nil
	}
	writeResult(d, body, "Page updated.", "id", "name")
	return nil
}

// updateInvocation is the failing-invocation string for `pages update <id>`
// errors. It carries the id so the CONCURRENT_UPDATE recovery synth can emit a
// runnable `pages get <id>` next step (see internal/problem).
func updateInvocation(id int64) string {
	return fmt.Sprintf("normatik pages update %d", id)
}

// updatePageProperties performs a property-aware page update via PATCH, using the
// shared resolver.
func updatePageProperties(cmd *cobra.Command, d *command.Deps, id int64, f api.PageEditForm, props, unsets []string, timezone string) error {
	patch, _, err := buildPropertyPatch(cmd, d, id, f, props, unsets, timezone)
	if err != nil {
		return err
	}
	return sendPagePatch(cmd, d, id, patch)
}

// updatePageSimplePatch performs a plain --name/--content update via PATCH with
// the caller's version and WITHOUT any page GET: there are no property names to
// resolve, and the token comes from the caller's earlier read (tree or page get).
func updatePageSimplePatch(cmd *cobra.Command, d *command.Deps, id int64, f api.PageEditForm) error {
	patch := api.PagePatchForm{Name: f.Name, Content: f.Content, Version: f.Version}
	return sendPagePatch(cmd, d, id, patch)
}

// sendPagePatch sends the PATCH and renders the result plus the read-back hint.
func sendPagePatch(cmd *cobra.Command, d *command.Deps, id int64, patch api.PagePatchForm) error {
	body, apiErr := d.Client.PatchPage(cmd.Context(), id, patch)
	if apiErr != nil {
		return command.RenderError(d.Printer, apiErr, updateInvocation(id))
	}
	if command.PrintURL(d, cmd, weburl.Page(id)) {
		return nil
	}
	writeResult(d, body, "Page updated.", "id", "name")
	// On a workflow page the PATCH lands on the working revision, so the default
	// (published) `pages get` read-back does NOT show it yet — point the caller at
	// the working-revision view. A non-workflow page shows the value immediately,
	// so we confirm symmetrically that the change is already live. The flag is read
	// from the PATCH response itself, so no extra GET is needed.
	if workflowEnabledFromBody(body) {
		d.Printer.Message("Saved to the working revision (not yet published). View: normatik pages get %d --working", id)
	} else {
		d.Printer.Message("Saved. The change is live (this page type has no publishing workflow). View: normatik pages get %d", id)
	}
	return nil
}

// workflowEnabledFromBody reads workflowEnabled from a PageResult response body.
func workflowEnabledFromBody(body []byte) bool {
	var res struct {
		WorkflowEnabled *bool `json:"workflowEnabled"`
	}
	if json.Unmarshal(body, &res) != nil || res.WorkflowEnabled == nil {
		return false
	}
	return *res.WorkflowEnabled
}

// previewPayload returns the payload as printed by --dry-run: the form itself
// when the caller supplied a version, otherwise a copy without the required
// version field (its int64 zero value would read as a real token).
func previewPayload(v any, hasVersion bool) any {
	if hasVersion {
		return v
	}
	raw, err := json.Marshal(v)
	if err != nil {
		return v
	}
	var m map[string]any
	if json.Unmarshal(raw, &m) != nil {
		return v
	}
	delete(m, "version")
	return m
}

// previewPageProperties resolves the same PATCH as updatePageProperties but prints
// it instead of sending it (--dry-run). No write ever happens. In table mode it
// prefixes a human-readable "name: old -> new" diff; JSON mode stays byte-identical
// (only the DryRun payload on stdout, no diff), so `--dry-run -o json | jq` is clean.
func previewPageProperties(cmd *cobra.Command, d *command.Deps, id int64, f api.PageEditForm, hasVersion bool, props, unsets []string, timezone string) error {
	patch, page, err := buildPropertyPatch(cmd, d, id, f, props, unsets, timezone)
	if err != nil {
		return err
	}
	if d.Printer.Mode != render.JSON {
		printDryRunDiff(d, page, props, unsets)
	}
	d.Printer.DryRun(previewPayload(patch, hasVersion))
	return nil
}

// printDryRunDiff prints a human-readable "name: old -> new" preview of the
// --property / --unset-property changes (table mode only). "old" is the current
// display value read from the page; a PATCH layers onto the working revision, so
// working-revision values are preferred when present, else the published values.
func printDryRunDiff(d *command.Deps, page *api.PublicPageCompositeResult, props, unsets []string) {
	source := dryRunPropertySource(page)
	d.Printer.Message("Dry-run - would change:")
	for _, p := range props {
		name, value, _ := strings.Cut(p, "=")
		d.Printer.Message("  %s: %s -> %s", name, currentPropertyDisplayByName(source, name), value)
	}
	for _, name := range unsets {
		d.Printer.Message("  %s: %s -> (unset)", name, currentPropertyDisplayByName(source, name))
	}
}

// dryRunPropertySource picks the property values a PATCH would layer onto: the
// working revision when it carries values (a PATCH edits the working revision),
// else the published top-level values. Only used for the --dry-run diff.
func dryRunPropertySource(page *api.PublicPageCompositeResult) []api.PropertyValueResult {
	if page == nil {
		return nil
	}
	// A present working revision is the source the PATCH layers onto, even when its
	// property list is empty (e.g. after unsetting everything): falling back to the
	// published values there would show a stale "old" the PATCH does not touch. Only
	// an ABSENT working revision falls back to the published values.
	// Id is required on a present revision. oapi-codegen renders a required
	// nullable $ref as a value, so a JSON null arrives as the zero revision.
	if wr := page.WorkingRevision; wr.Id != 0 {
		return wr.PropertyValues
	}
	return page.PropertyValues
}

// currentPropertyDisplayByName finds the property value with the given name
// (case-insensitive) in source and renders its current display, or "-" when absent.
func currentPropertyDisplayByName(source []api.PropertyValueResult, name string) string {
	for _, pv := range source {
		if strings.EqualFold(pv.PropertyDescriptorName, name) {
			return currentPropertyDisplay(pv)
		}
	}
	return "-"
}

// currentPropertyDisplay renders a property value's current human display for the
// --dry-run diff: the first non-empty text-ish field, then numeric, then linked
// page/user names or ENUM_LIST values, else "-".
func currentPropertyDisplay(pv api.PropertyValueResult) string {
	for _, s := range []*string{pv.TextValue, pv.EnumValueDisplay, pv.SelectedPageTypeName, pv.DateTimeValue} {
		if s != nil && *s != "" {
			return *s
		}
	}
	if pv.DateValue != nil {
		return pv.DateValue.String()
	}
	if pv.NumericValue != nil {
		return fmt.Sprintf("%v", *pv.NumericValue)
	}
	if names := linkedRefNames(pv); len(names) > 0 {
		return render.JoinNames(names)
	}
	return "-"
}

// linkedRefNames collects the display names of a property's linked pages, users
// or ENUM_LIST values (whichever is populated) for the --dry-run diff. ENUM_LIST
// keeps enumValues order and joins the same way nameList does.
func linkedRefNames(pv api.PropertyValueResult) []string {
	var names []string
	for _, ref := range pv.PageReferences {
		if ref.Name != "" {
			names = append(names, ref.Name)
		}
	}
	for _, ul := range pv.UserLinks {
		if ul.DisplayName != "" {
			names = append(names, ul.DisplayName)
		}
	}
	for _, ev := range pv.EnumValues {
		if ev.Value != "" {
			names = append(names, ev.Value)
		}
	}
	return names
}

// addRevisionsWrites extends the pages revisions subtree with workflow writes.
func addRevisionsWrites(rc *cobra.Command) {
	start := idWriteURL("start <id>", "Start a new STORED working revision", "normatik pages revisions start", "Revision started.", "none",
		func(d *command.Deps, ctx context.Context, id int64) ([]byte, *client.APIError) {
			return d.Client.StartRevision(ctx, id)
		}, weburl.Page)

	var to, comment string
	transition := &cobra.Command{
		Use: "transition <id>", Short: "Perform a workflow transition (--to STORED|IN_REVIEW|...)", Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			id, perr := command.ParseID(args[0])
			if perr != nil {
				return command.Handled(2)
			}
			f := api.TransitionForm{TargetStatus: api.TransitionFormTargetStatus(to)}
			if cmd.Flags().Changed("comment") {
				f.Comment = strPtr(comment)
			}
			d, err := command.Build(cmd)
			if err != nil {
				return err
			}
			body, apiErr := d.Client.PerformTransition(cmd.Context(), id, f)
			if apiErr != nil {
				return command.RenderError(d.Printer, apiErr, "normatik pages revisions transition")
			}
			if command.PrintURL(d, cmd, weburl.Page(id)) {
				return nil
			}
			writeResult(d, body, "Transition performed.")
			return nil
		},
	}
	transition.Flags().StringVar(&to, "to", "", "target status (required): STORED|IN_REVIEW|APPROVED|PUBLISHED")
	transition.Flags().StringVar(&comment, "comment", "", "optional comment")
	_ = transition.MarkFlagRequired("to")
	command.URLFlag(transition)

	restoreAsDraft := versionRestoreCmd("restore-as-draft <id> <revisionNumber>",
		"Restore an earlier version as a new draft (does not publish)",
		"Opens an editable draft with the content of an earlier version. Nothing is published: submit the draft through the normal workflow.\n"+
			"Needs Read & write access. An existing draft is replaced only with --confirm-replace-draft.",
		"normatik pages revisions restore-as-draft", "Version restored as draft.",
		func(d *command.Deps, ctx context.Context, id int64, rev int32, confirm bool) ([]byte, *client.APIError) {
			return d.Client.RestoreVersionAsDraft(ctx, id, rev, confirm)
		})
	republish := versionRestoreCmd("republish <id> <revisionNumber>",
		"Republish an earlier published version",
		"Publishes the content of a version that was published before as a new publication, without approval. Any other version is refused: use restore-as-draft.\n"+
			"Needs the Publisher role and Read access. The content must pass the current validation. An existing draft is replaced only with --confirm-replace-draft.",
		"normatik pages revisions republish", "Version republished.",
		func(d *command.Deps, ctx context.Context, id int64, rev int32, confirm bool) ([]byte, *client.APIError) {
			return d.Client.RepublishVersion(ctx, id, rev, confirm)
		})

	discard := idWriteURL("discard <id>", "Discard the working revision (reverts to published, or PERMANENTLY deletes a draft-only page)", "normatik pages revisions discard", "Working revision discarded.", "hard",
		func(d *command.Deps, ctx context.Context, id int64) ([]byte, *client.APIError) {
			return d.Client.DiscardWorkingRevision(ctx, id)
		}, weburl.Page)

	migratePublish := idWriteURL("migrate-publish <id>", "Publish the STORED working revision of a page that was never published (one-time migration operation, PUBLISHER)", "normatik pages revisions migrate-publish", "Revision published.", "none",
		func(d *command.Deps, ctx context.Context, id int64) ([]byte, *client.APIError) {
			return d.Client.MigratePublish(ctx, id)
		}, weburl.Page)

	addWriteCommands(rc, start, transition, restoreAsDraft, republish, discard, migratePublish)
}

// versionRestoreCmd builds `pages revisions restore-as-draft|republish <id> <revisionNumber>`: the
// two S20 operations differ only in the client call, so they share argument validation and the
// explicit --confirm-replace-draft (a draft is never replaced silently).
func versionRestoreCmd(use, short, long, invocation, success string,
	call func(*command.Deps, context.Context, int64, int32, bool) ([]byte, *client.APIError)) *cobra.Command {
	var confirmReplaceDraft bool
	cmd := &cobra.Command{
		Use: use, Short: short, Long: long, Args: cobra.ExactArgs(2),
		Example: "  normatik pages revisions " + strings.Fields(use)[0] + " 42 3\n" +
			"  normatik pages revisions " + strings.Fields(use)[0] + " --confirm-replace-draft 42 3   # flags go before the page id",
		RunE: func(cmd *cobra.Command, args []string) error {
			id, e1 := command.ParseID(args[0])
			rev, e2 := command.ParseID(args[1])
			if e1 != nil || e2 != nil {
				return command.Handled(2)
			}
			if rev < 1 || rev > math.MaxInt32 {
				output, _ := cmd.Flags().GetString("output")
				render.New(output).Message(
					"Error [USAGE]: invalid revisionNumber %q; expected range 1..%d.",
					args[1], math.MaxInt32,
				)
				return command.Handled(2)
			}
			revisionNumber := int32(rev)
			d, err := command.Build(cmd)
			if err != nil {
				return err
			}
			body, apiErr := call(d, cmd.Context(), id, revisionNumber, confirmReplaceDraft)
			if apiErr != nil {
				return command.RenderError(d.Printer, apiErr, invocation)
			}
			if command.PrintURL(d, cmd, weburl.Page(id)) {
				return nil
			}
			writeResult(d, body, success)
			return nil
		},
	}
	cmd.Flags().BoolVar(&confirmReplaceDraft, "confirm-replace-draft", false, "confirm that an existing draft of the page is replaced")
	// No positional flags: stop parsing after the page id so a negative revision reaches the
	// explicit range guard instead of being read as an unknown shorthand flag by pflag.
	cmd.Flags().SetInterspersed(false)
	command.URLFlag(cmd)
	return cmd
}

// newPagesRestrictionCmd builds the `pages restriction` subtree.
func newPagesRestrictionCmd() *cobra.Command {
	rc := &cobra.Command{Use: "restriction", Short: "Page restrictions (create, remove, access, group-access)", RunE: command.UnknownSub}
	create := idWriteURL("create <pageId>", "Create a restriction on a page", "normatik pages restriction create", "Restriction created.", "none",
		func(d *command.Deps, ctx context.Context, id int64) ([]byte, *client.APIError) {
			return d.Client.CreateRestriction(ctx, id)
		}, weburl.Page)
	remove := idWriteURL("remove <pageId>", "Remove the restriction from a page", "normatik pages restriction remove", "Restriction removed.", "soft",
		func(d *command.Deps, ctx context.Context, id int64) ([]byte, *client.APIError) {
			return d.Client.RemoveRestriction(ctx, id)
		}, weburl.Page)
	addWriteCommands(rc, create, remove, newRestrictionAccessCmd(false), newRestrictionAccessCmd(true))
	return rc
}

func newRestrictionAccessCmd(group bool) *cobra.Command {
	use := "access"
	short := "User access on a restriction (add, update, remove)"
	if group {
		use = "group-access"
		short = "Group access on a restriction (add, update, remove)"
	}
	ac := &cobra.Command{Use: use, Short: short, RunE: command.UnknownSub}
	var subjectID int64
	var level string
	subjectFlag := "user-id"
	if group {
		subjectFlag = "group-id"
	}
	add := &cobra.Command{
		Use: "add <pageId>", Short: "Add access", Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			pid, perr := command.ParseID(args[0])
			if perr != nil {
				return command.Handled(2)
			}
			d, err := command.Build(cmd)
			if err != nil {
				return err
			}
			var body []byte
			var apiErr *client.APIError
			if group {
				body, apiErr = d.Client.AddGroupAccess(cmd.Context(), pid, api.PageRestrictionGroupAccessForm{GroupId: subjectID, AccessLevel: api.PageRestrictionGroupAccessFormAccessLevel(level)})
			} else {
				body, apiErr = d.Client.AddAccess(cmd.Context(), pid, api.PageRestrictionAccessForm{UserId: subjectID, AccessLevel: api.PageRestrictionAccessFormAccessLevel(level)})
			}
			if apiErr != nil {
				return command.RenderError(d.Printer, apiErr, "normatik pages restriction "+use+" add")
			}
			if command.PrintURL(d, cmd, weburl.Page(pid)) {
				return nil
			}
			writeResult(d, body, "Access added.")
			return nil
		},
	}
	add.Flags().Int64Var(&subjectID, subjectFlag, 0, "id of the "+map[bool]string{true: "group", false: "user"}[group]+" (required)")
	add.Flags().StringVar(&level, "level", "", "access level (required)")
	_ = add.MarkFlagRequired(subjectFlag)
	_ = add.MarkFlagRequired("level")
	command.URLFlag(add)

	upd := &cobra.Command{
		Use: "update <pageId> <accessId>", Short: "Update access level", Args: cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			pid, e1 := command.ParseID(args[0])
			aid, e2 := command.ParseID(args[1])
			if e1 != nil || e2 != nil {
				return command.Handled(2)
			}
			d, err := command.Build(cmd)
			if err != nil {
				return err
			}
			var body []byte
			var apiErr *client.APIError
			if group {
				body, apiErr = d.Client.UpdateGroupAccess(cmd.Context(), pid, aid, api.PageRestrictionGroupAccessForm{GroupId: subjectID, AccessLevel: api.PageRestrictionGroupAccessFormAccessLevel(level)})
			} else {
				body, apiErr = d.Client.UpdateAccess(cmd.Context(), pid, aid, api.PageRestrictionAccessForm{UserId: subjectID, AccessLevel: api.PageRestrictionAccessFormAccessLevel(level)})
			}
			if apiErr != nil {
				return command.RenderError(d.Printer, apiErr, "normatik pages restriction "+use+" update")
			}
			if command.PrintURL(d, cmd, weburl.Page(pid)) {
				return nil
			}
			writeResult(d, body, "Access updated.")
			return nil
		},
	}
	upd.Flags().Int64Var(&subjectID, subjectFlag, 0, "id of the subject")
	upd.Flags().StringVar(&level, "level", "", "new access level (required)")
	_ = upd.MarkFlagRequired("level")
	command.URLFlag(upd)

	rem := &cobra.Command{
		Use: "remove <pageId> <accessId>", Short: "Remove access", Args: cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			pid, e1 := command.ParseID(args[0])
			aid, e2 := command.ParseID(args[1])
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
			var body []byte
			var apiErr *client.APIError
			if group {
				body, apiErr = d.Client.RemoveGroupAccess(cmd.Context(), pid, aid)
			} else {
				body, apiErr = d.Client.RemoveAccess(cmd.Context(), pid, aid)
			}
			if apiErr != nil {
				return command.RenderError(d.Printer, apiErr, "normatik pages restriction "+use+" remove")
			}
			if command.PrintURL(d, cmd, weburl.Page(pid)) {
				return nil
			}
			writeResult(d, body, "Access removed.")
			return nil
		},
	}
	addSoftConfirm(rem)
	command.URLFlag(rem)
	addWriteCommands(ac, add, upd, rem)
	return ac
}

// addTrashWrites extends the trash subtree with restore/purge and cascade writes.
func addTrashWrites(c *cobra.Command) {
	var restoreReason string
	var target restoreTargetFlags
	restore := &cobra.Command{
		Use:   "restore <pageId>",
		Short: "Restore a page from the trash (optional --reason when parent is archived)",
		Args:  cobra.ExactArgs(1),
		Example: "  normatik trash restore 42\n" +
			"  normatik trash restore 42 --reason \"Nieuwe reden\"\n" +
			"  normatik trash restore 42 --target-space home --target-root   # only when the original space was deleted",
		RunE: func(cmd *cobra.Command, args []string) error {
			id, perr := command.ParseID(args[0])
			if perr != nil {
				return command.Handled(2)
			}
			d, err := command.Build(cmd)
			if err != nil {
				return err
			}
			to, err := resolveRestoreTarget(cmd, d, &target)
			if err != nil {
				return err
			}
			return runWriteURL(cmd, "normatik trash restore", "Page restored.",
				func(d *command.Deps) ([]byte, *client.APIError) {
					return d.Client.RestoreFromTrash(cmd.Context(), id, restoreReason, to)
				},
				func([]byte) string { return weburl.Page(id) },
			)
		},
	}
	restore.Flags().StringVar(&restoreReason, "reason", "", "reason when restoring to archive (required by server if parent is archived)")
	addRestoreTargetFlags(restore, &target)
	command.URLFlag(restore)
	// Purge points at the bare trash list route (mapping table: "trash
	// list / purge" -> /admin/trash), the same pattern as users delete.
	purge := idWriteURL("purge <pageId>", "Delete a page PERMANENTLY from the trash (irreversible)", "normatik trash purge", "Page permanently deleted.", "hard",
		func(d *command.Deps, ctx context.Context, id int64) ([]byte, *client.APIError) {
			return d.Client.PurgeFromTrash(ctx, id)
		}, func(int64) string { return weburl.AdminTrash() })
	addWriteCommands(c, restore, purge)
	addTrashCascadeWrites(c)
}

// addArchiveWrites extends the archive subtree with restore, delete and cascade-unarchive.
// Restore maps to server unarchive; delete moves the page to trash (soft).
func addArchiveWrites(c *cobra.Command) {
	var target restoreTargetFlags
	restore := &cobra.Command{
		Use:   "restore <pageId>",
		Short: "Restore an archived page (unarchive)",
		Args:  cobra.ExactArgs(1),
		Example: "  normatik archive restore 42\n" +
			"  normatik archive restore 42 --target-space home --target-root   # only when the original space was deleted",
		RunE: func(cmd *cobra.Command, args []string) error {
			id, perr := command.ParseID(args[0])
			if perr != nil {
				return command.Handled(2)
			}
			d, err := command.Build(cmd)
			if err != nil {
				return err
			}
			to, err := resolveRestoreTarget(cmd, d, &target)
			if err != nil {
				return err
			}
			return runWriteURL(cmd, "normatik archive restore", "Page restored from the archive.",
				func(d *command.Deps) ([]byte, *client.APIError) {
					return d.Client.UnarchivePage(cmd.Context(), id, to)
				}, func([]byte) string { return weburl.Page(id) })
		},
	}
	addRestoreTargetFlags(restore, &target)
	command.URLFlag(restore)
	// No confirm flag: machine-call convention for admin archive→trash (same as
	// archive restore). Points --url at the trash list after the move.
	del := idWriteURL("delete <pageId>", "Move an archived page to the trash", "normatik archive delete", "Page moved from the archive to the trash.", "none",
		func(d *command.Deps, ctx context.Context, id int64) ([]byte, *client.APIError) {
			return d.Client.DeleteArchivedPage(ctx, id)
		}, func(int64) string { return weburl.AdminTrash() })
	addWriteCommands(c, restore, del)
	addArchiveCascadeWrites(c)
}

// newContentCmd builds the `content validate` command (READ_ONLY-safe dry-run).
func newContentCmd() *cobra.Command {
	c := &cobra.Command{Use: "content", Short: "Content tools (validate)", RunE: command.UnknownSub}
	var content, file string
	var targetPageID, targetPageTypeID int64
	var targetSpace, targetContextFlag string
	validate := &cobra.Command{
		Use: "validate", Short: "Validate markdown content (dry-run, READ_ONLY-safe)",
		Example: "  normatik content validate --content '::children{depth=1}' --target-page-type-id 199\n  normatik content validate -f landing.md --target-context landing --target-space privacy",
		RunE: func(cmd *cobra.Command, _ []string) error {
			d, err := command.Build(cmd)
			if err != nil {
				return err
			}
			body, rerr := validateBody(d, content, file)
			if rerr != nil {
				return rerr
			}
			targetContext, cerr := parseTargetContext(d, cmd.Flags().Changed("target-context"), targetContextFlag)
			if cerr != nil {
				return cerr
			}
			var tp, tpt *int64
			if cmd.Flags().Changed("target-page-id") {
				tp = i64Ptr(targetPageID)
			}
			if cmd.Flags().Changed("target-page-type-id") {
				tpt = i64Ptr(targetPageTypeID)
			}
			f := validateForm(body, tp, tpt, strings.ToLower(strings.TrimSpace(targetSpace)))
			f.TargetContext = targetContext
			return validateFormAndRender(cmd, d, f, "normatik content validate", true)
		},
	}
	validate.Flags().StringVar(&content, "content", "", "markdown content")
	validate.Flags().StringVarP(&file, "file", "f", "", "file with content")
	validate.Flags().Int64Var(&targetPageID, "target-page-id", 0, "validate in the context of an existing page")
	validate.Flags().Int64Var(&targetPageTypeID, "target-page-type-id", 0, "validate in the context of a page type")
	validate.Flags().StringVar(&targetSpace, "target-space", "", "space key the content is meant for: a page type name in a macro means the global type or the one local to that space. With --target-page-id the space of that page applies. Without a space only global definitions are recognised and a local name is reported as unknown in this context")
	validate.Flags().StringVar(&targetContextFlag, "target-context", "", "render context to validate for: page (default) or landing. landing runs the validation of saving the landing page of a space, so a context error such as ::children shows before 'spaces landing set'; pass the space with --target-space and do not combine it with --target-page-id or --target-page-type-id")
	c.AddCommand(validate)
	return c
}

// validateBody returns the markdown to validate from --content or -f <file>.
func validateBody(d *command.Deps, content, file string) (string, error) {
	body := content
	if file != "" {
		// NORMATIK-21: no-follow, regular-file-only, size-bounded read via localfile.
		data, ferr := localfile.ReadBounded(file, maxFormFileBytes)
		if ferr != nil {
			d.Printer.Message("Error [FORM]: could not read -f %q: %v", file, ferr)
			return "", command.Handled(2)
		}
		body = string(data)
	}
	if body == "" {
		d.Printer.Message("Error [USAGE]: provide --content or -f <file>")
		return "", command.Handled(2)
	}
	return body, nil
}

// parseTargetContext maps --target-context to the API value; unset keeps the default (page content).
func parseTargetContext(d *command.Deps, set bool, value string) (*api.PublicContentValidationFormTargetContext, error) {
	if !set {
		return nil, nil
	}
	var tc api.PublicContentValidationFormTargetContext
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "page", "page_content", "page-content":
		tc = api.PublicContentValidationFormTargetContextPAGECONTENT
	case "landing", "landing_page", "landing-page":
		tc = api.PublicContentValidationFormTargetContextLANDINGPAGE
	default:
		d.Printer.Message("Error [USAGE]: --target-context must be page or landing")
		return nil, command.Handled(2)
	}
	return &tc, nil
}

// validateContent calls /content/validate and renders the diagnostics. When
// announce is set (the standalone `content validate` command) it makes success
// and failure unambiguous for scripts/agents (NORM-jaoljqtl): an explicit
// "OK - 0 diagnostics" line in table mode (quiet-suppressible) and a non-zero
// exit (3) on at least one ERROR-severity diagnostic. The --dry-run reuse passes
// announce=false to keep its preview semantics (diagnostics shown, exit 0).
// JSON output stays verbatim so `... -o json | jq` is unaffected.
func validateContent(cmd *cobra.Command, d *command.Deps, content string, targetPageID, targetPageTypeID *int64, targetSpace string, announce bool) error {
	return validateFormAndRender(cmd, d, validateForm(content, targetPageID, targetPageTypeID, targetSpace), "normatik content validate", announce)
}

// validateForm builds the validate request body from the page, page-type and space targets.
func validateForm(content string, targetPageID, targetPageTypeID *int64, targetSpace string) api.PublicContentValidationForm {
	f := api.PublicContentValidationForm{Content: content, TargetPageId: targetPageID, TargetPageTypeId: targetPageTypeID}
	if targetSpace != "" {
		f.TargetSpace = &targetSpace
	}
	return f
}

// validateFormAndRender posts a prepared form to /content/validate and renders the outcome as validateContent does;
// invocation names the command in error output.
func validateFormAndRender(cmd *cobra.Command, d *command.Deps, f api.PublicContentValidationForm, invocation string, announce bool) error {
	body, apiErr := d.Client.ValidateContent(cmd.Context(), f)
	if apiErr != nil {
		return command.RenderError(d.Printer, apiErr, invocation)
	}
	d.Printer.Raw(body) // JSON mode: verbatim body (diagnostics[] included, pipe-clean)
	if !announce {
		return nil
	}
	var res struct {
		Diagnostics []struct {
			Code     string `json:"code"`
			Line     int    `json:"line"`
			Column   int    `json:"column"`
			Severity string `json:"severity"`
			Message  string `json:"message"`
		} `json:"diagnostics"`
	}
	if err := json.Unmarshal(body, &res); err != nil {
		// A 2xx body we cannot parse is not a verifiable success — never claim OK.
		d.Printer.Message("Could not parse the validation response (%d bytes).", len(body))
		return command.Handled(65)
	}
	errCount := 0
	for _, dg := range res.Diagnostics {
		if strings.EqualFold(dg.Severity, string(api.ERROR)) {
			errCount++
		}
	}
	// Table mode: Raw does not render the diagnostics array, so signal the outcome
	// explicitly — an "OK - 0 diagnostics" line on a clean run (quiet-suppressible),
	// or each diagnostic (same shape as the ProblemDetail renderer) so a failing run
	// is never silent. JSON mode already carries everything verbatim above.
	if d.Printer.Mode != render.JSON {
		if len(res.Diagnostics) == 0 {
			if !d.Printer.Quiet {
				d.Printer.Message("OK - 0 diagnostics")
			}
		} else {
			for _, dg := range res.Diagnostics {
				d.Printer.Message("%d:%d %s %s: %s", dg.Line, dg.Column, dg.Severity, dg.Code, dg.Message)
			}
		}
	}
	// At least one ERROR-severity diagnostic → invalid content; exit non-zero so a
	// script/agent can branch on the exit code instead of parsing the JSON body.
	if errCount > 0 {
		return command.Handled(3)
	}
	return nil
}

// newPagesMoveToSpaceCmd is the explicit cross-space move: the page and its whole
// subtree go to another space, atomically. It keeps its own source/target
// choice (the source is the page itself, the target is --target-space) and
// is therefore not scoped by --space. It needs the Spaces module.
func newPagesMoveToSpaceCmd() *cobra.Command {
	var targetSpace string
	var targetParent int64
	var preview bool
	cmd := &cobra.Command{
		Use:   "move-to-space <id> --target-space <key>",
		Short: "Move a page and its child pages to another space (needs the Spaces module)",
		Args:  cobra.ExactArgs(1),
		Long: "Moves the whole subtree to the target space; any blocker refuses the move as a whole (PAGE_MOVE_TO_SPACE_BLOCKED).\n" +
			"A page whose parent stays behind is detached: --target-parent is the page it lands under in the target space, without it the page becomes a root page there.\n" +
			"--preview reports what would block or change, without moving anything.",
		Example: "  normatik pages move-to-space 42 --target-space privacy\n" +
			"  normatik pages move-to-space 42 --target-space privacy --target-parent 77 --preview",
		RunE: func(cmd *cobra.Command, args []string) error {
			id, perr := command.ParseID(args[0])
			if perr != nil {
				return command.Handled(2)
			}
			d, err := command.Build(cmd)
			if err != nil {
				return err
			}
			// The target must be a space the caller can see, so the visible listing is enough.
			sp, ok, apiErr := d.Client.ResolveSpace(cmd.Context(), targetSpace, false)
			if apiErr != nil {
				return command.RenderError(d.Printer, apiErr, "normatik pages move-to-space")
			}
			if !ok {
				return command.RenderError(d.Printer, spaceNotFoundErr(targetSpace), "normatik pages move-to-space")
			}
			f := api.PageMoveToSpaceForm{TargetSpaceId: sp.Id, TargetParentId: changedI64(cmd, "target-parent", targetParent)}
			if preview {
				body, apiErr := d.Client.PreviewMoveToSpace(cmd.Context(), id, f)
				if apiErr != nil {
					return command.RenderError(d.Printer, apiErr, "normatik pages move-to-space")
				}
				d.Printer.MoveToSpaceImpact(body)
				return nil
			}
			body, apiErr := d.Client.MoveToSpace(cmd.Context(), id, f)
			if apiErr != nil {
				return command.RenderError(d.Printer, apiErr, "normatik pages move-to-space")
			}
			if strings.TrimSpace(string(body)) == "" {
				d.Printer.Message("Page moved to space.")
				return nil
			}
			d.Printer.MoveToSpaceImpact(body)
			return nil
		},
	}
	cmd.Flags().StringVar(&targetSpace, "target-space", "", "key of the space the page moves to")
	cmd.Flags().Int64Var(&targetParent, "target-parent", 0, "id of the page it lands under in the target space (omit for a root page)")
	cmd.Flags().BoolVar(&preview, "preview", false, "show what the move would do or be blocked by, without moving")
	_ = cmd.MarkFlagRequired("target-space")
	return cmd
}
