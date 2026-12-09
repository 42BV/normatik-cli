package cli

// Legacy browser login (POST /cli-auth/start + /poll) for Normatik servers before
// 1.17.0, restored from 930a8718f^ for CR
// normatik-plans/change-requests/2026-12-09-cr-norm-hclvwscv-cli-login-terugval-oudere-servers.html.
// Remove this file and its tests with NORM-unzmhipd, once every known
// environment runs 1.17.0 or later.

import (
	"context"
	"errors"
	"os"
	"strings"
	"time"

	"github.com/42BV/normatik-cli/internal/auth"
	"github.com/42BV/normatik-cli/internal/command"
	"github.com/42BV/normatik-cli/internal/render"
	"github.com/spf13/cobra"
)

// browserPollMinInterval is the lower bound on the server-advised poll cadence.
// Package var so tests can poll fast.
var browserPollMinInterval = time.Second

// loginHostname reads the hostname for the key-name suggestion. Package var so
// tests can pin an empty or unreadable hostname.
var loginHostname = os.Hostname

// loginKeyNameSuggestion builds the prefill key-name for the approval page.
func loginKeyNameSuggestion() string {
	host, err := loginHostname()
	if err != nil || strings.TrimSpace(host) == "" {
		return "CLI"
	}
	return "CLI — " + host
}

// runLegacyBrowserLogin starts a server-side flow on a server before 1.17.0,
// warns that this method is weaker (M1), lets the user approve in the browser,
// polls for the key and stores it via finishLogin. The caller already checked
// browserCapable and owns the Ctrl-C context.
func runLegacyBrowserLogin(ctx context.Context, cmd *cobra.Command, p *render.Printer, profile, site, version string, noBrowser bool) error {
	start, err := auth.StartLegacyBrowserLogin(ctx, site, loginKeyNameSuggestion(), nil)
	if err != nil {
		if ctx.Err() != nil {
			p.Message("Login cancelled — nothing was stored.")
			return command.Handled(130)
		}
		return browserLoginStartError(p, site, version, err)
	}

	p.Message("This Normatik server runs %s. Browser login on servers before 1.17.0 uses an older, weaker method: approve only a login you just started in this terminal. Upgrade the server to 1.17.0 or later for the secure method.", version)
	if noBrowser {
		p.Message("Open this link in a browser to approve the login:")
		p.Message("  %s", start.BrowserURL)
	} else if openErr := openBrowser(start.BrowserURL); openErr != nil {
		p.Message("Could not open a browser (%v).", openErr)
		p.Message("Open this link to approve the login: %s", start.BrowserURL)
	} else {
		p.Message("Your browser opens to approve this login.")
		p.Message("Open this link if the browser does not open: %s", start.BrowserURL)
	}
	p.Message("The approval page starts with read-only access. Choose Full access there if you need to write.")

	interval := time.Duration(start.IntervalSeconds) * time.Second
	if interval < browserPollMinInterval {
		interval = browserPollMinInterval
	}
	deadline := time.Now().Add(browserLoginTimeout)
	p.Message("Waiting for approval (Ctrl-C to cancel)...")

	// Transient poll failures do not abort the flow; a bounded number of
	// CONSECUTIVE ones does, so a broken endpoint still exits. A 202 or 429
	// resets the count.
	const maxTransientPollErrors = 5
	transientErrors := 0
	for {
		key, err := auth.PollLegacyBrowserLogin(ctx, start, nil)
		switch {
		case err == nil && key != "":
			return finishLogin(cmd, p, profile, start.BaseURL, key, true)
		case errors.Is(err, auth.ErrKeyAlreadyDelivered):
			p.Message("Error [LOGIN_FAILED]: approval succeeded but the key was already delivered and cannot be retrieved.")
			p.Message("%s", danglingKeyNote)
			return command.Handled(4)
		case errors.Is(err, auth.ErrNonceInvalid):
			p.Message("Error [LOGIN_FAILED]: the approval expired or was denied — start again with `normatik login`.")
			return command.Handled(4)
		case errors.Is(err, auth.ErrKeyDeliveredUnreadable):
			p.Message("Error [LOGIN_FAILED]: approval succeeded but the key could not be retrieved.")
			p.Message("%s", danglingKeyNote)
			return command.Handled(4)
		case ctx.Err() != nil:
			p.Message("Login cancelled — nothing was stored.")
			return command.Handled(130)
		case errors.Is(err, auth.ErrRateLimited):
			// Polling faster than the server allows: skip this round, keep waiting.
			transientErrors = 0
		case err != nil:
			transientErrors++
			if transientErrors > maxTransientPollErrors {
				p.Message("Error [LOGIN_FAILED]: %v", err)
				p.Message("  Hint: repeated errors while polling — check connectivity and run `normatik login` again.")
				p.Message("%s", danglingKeyNote)
				return command.Handled(4)
			}
		default:
			// Still pending (202): reset the transient budget.
			transientErrors = 0
		}
		if time.Now().After(deadline) {
			p.Message("Error [LOGIN_FAILED]: no approval within %s — start again with `normatik login`.", browserLoginTimeout)
			return command.Handled(4)
		}
		// Never wait past the deadline.
		wait := interval
		if rem := time.Until(deadline); rem < wait {
			wait = rem
		}
		select {
		case <-ctx.Done():
			p.Message("Login cancelled — nothing was stored.")
			return command.Handled(130)
		case <-time.After(wait):
		}
	}
}
