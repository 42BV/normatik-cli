package cli

import (
	"context"
	"errors"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"runtime"
	"strings"
	"syscall"
	"time"

	"github.com/42BV/normatik-cli/internal/auth"
	"github.com/42BV/normatik-cli/internal/command"
	"github.com/42BV/normatik-cli/internal/httpx"
	"github.com/42BV/normatik-cli/internal/render"
	"github.com/spf13/cobra"
)

// browserLoginTimeout is how long the CLI waits for the browser to hit the
// loopback callback. Package var so tests can shorten it.
var browserLoginTimeout = 10 * time.Minute

// danglingKeyNote warns that a key may exist server-side after an ambiguous
// failure (a 200 lost in transit, or a transport drop before a 410). "may have
// been" also covers a misbehaving proxy returning a spurious 200.
const danglingKeyNote = "  Note: if you approved this login, a new API key may have been created on the server. Check your Profile and revoke it if you did not expect it."

// openBrowser launches the OS default browser. Package var so tests can record
// the call instead of opening a real browser (same pattern as
// confirmProfileOverwrite).
var openBrowser = func(u string) error {
	if err := validateBrowserURL(u); err != nil {
		return err
	}
	switch runtime.GOOS {
	case "darwin":
		// #nosec G204 -- fixed executable; u is a validated absolute HTTP(S) URL passed without a shell.
		return exec.Command("open", u).Start()
	case "windows":
		// #nosec G204 -- fixed executable; u is a validated absolute HTTP(S) URL passed without a shell.
		return exec.Command("rundll32", "url.dll,FileProtocolHandler", u).Start()
	default:
		// #nosec G204 -- fixed executable; u is a validated absolute HTTP(S) URL passed without a shell.
		return exec.Command("xdg-open", u).Start()
	}
}

func validateBrowserURL(raw string) error {
	if err := httpx.ValidateBaseURL(raw); err != nil {
		return errors.New("refusing to open invalid browser URL")
	}
	return nil
}

// browserCapable reports whether opening a browser makes sense: an interactive
// stdout without SSH/CI markers. Browserless runs do not start a login and do
// not print a URL. Package var so tests can pin it.
var browserCapable = func() bool {
	if !stdoutIsTTY() {
		return false
	}
	if os.Getenv("SSH_CONNECTION") != "" || os.Getenv("SSH_TTY") != "" {
		return false
	}
	if os.Getenv("CI") == "true" {
		return false
	}
	return true
}

// runBrowserLogin starts a loopback login, lets the user approve in the
// browser, and stores the key via the same tail as the paste path (finishLogin).
// The received key is never printed or logged. readOnly is unused: the approve
// page always starts read-only. The signature stays because auth.go is unchanged.
func runBrowserLogin(cmd *cobra.Command, p *render.Printer, profile, site string, readOnly, noBrowser bool) error {
	site = strings.TrimSpace(site)
	_ = readOnly

	if !browserCapable() {
		p.Message("Browser login needs a browser on this machine. Create an API key in Normatik and run `normatik login --paste`, or pipe it in with `--key-stdin`.")
		return command.Handled(4)
	}

	// Ctrl-C before the callback must abort cleanly: nothing is stored until
	// finishLogin, so cancelling here leaves no half state behind.
	ctx, stop := signal.NotifyContext(cmd.Context(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	// The server version picks the method: a recognized version before 1.17.0
	// uses the legacy start/poll login, everything else (also an unknown
	// version) only the loopback login.
	serverVersion := auth.ServerVersion(ctx, site, nil)
	if ctx.Err() != nil {
		p.Message("Login cancelled — nothing was stored.")
		return command.Handled(130)
	}
	if auth.UsesLegacyBrowserLogin(serverVersion) {
		return runLegacyBrowserLogin(ctx, cmd, p, profile, site, serverVersion, noBrowser)
	}

	start, err := auth.StartBrowserLogin(ctx, site, nil, version)
	if err != nil {
		if errors.Is(err, context.Canceled) {
			p.Message("Login cancelled — nothing was stored.")
			return command.Handled(130)
		}
		var statusErr *auth.UnexpectedStatusError
		unauthorized := errors.As(err, &statusErr) && statusErr.Status == http.StatusUnauthorized
		if serverVersion == "" && (unauthorized || errors.Is(err, auth.ErrBrowserLoginUnsupported)) {
			p.Message("Error [LOGIN_FAILED]: could not determine the version of this Normatik server, and it does not accept this browser login. Browser login needs Normatik 1.17.0 or later; an older server needs its version readable at /api/actuator/info.")
			p.Message("  Try:  normatik login --url %s --paste  (paste an existing API key securely)", site)
			return command.Handled(4)
		}
		return browserLoginStartError(p, site, serverVersion, err)
	}

	waitCtx, cancel := context.WithTimeout(ctx, browserLoginTimeout)
	defer cancel()

	if noBrowser {
		p.Message("Open this link in a browser on this machine.")
		p.Message("  %s", start.BrowserURL)
	} else if openErr := openBrowser(start.BrowserURL); openErr != nil {
		p.Message("Could not open a browser (%v).", openErr)
		p.Message("Open this link in a browser on this machine.")
		p.Message("  %s", start.BrowserURL)
	} else {
		p.Message("Your browser opens to approve this login.")
		p.Message("Open this link if the browser does not open: %s", start.BrowserURL)
	}
	p.Message("The approval page starts with read-only access. Choose Full access there if you need to write.")
	p.Message("Waiting for approval (Ctrl-C to cancel)...")

	key, err := start.Wait(waitCtx)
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
	case errors.Is(err, auth.ErrBrowserLoginUnsupported):
		return browserLoginStartError(p, site, serverVersion, err)
	case errors.Is(err, auth.ErrRateLimited):
		return browserLoginStartError(p, site, serverVersion, err)
	case errors.Is(err, auth.ErrTokenTransport):
		p.Message("Error [LOGIN_FAILED]: the connection dropped while confirming the login.")
		p.Message("%s", danglingKeyNote)
		return command.Handled(4)
	case errors.Is(err, context.Canceled):
		p.Message("Login cancelled — nothing was stored.")
		return command.Handled(130)
	case errors.Is(err, context.DeadlineExceeded):
		p.Message("Error [LOGIN_FAILED]: no approval within %s — start again with `normatik login`.", browserLoginTimeout)
		return command.Handled(4)
	default:
		p.Message("Error [LOGIN_FAILED]: %v", err)
		p.Message("  Hint: use an https:// environment URL and check whether the backend is reachable.")
		return command.Handled(4)
	}
}

// browserLoginStartError renders a failed start. version is the recognized
// server version, or "" when unknown.
func browserLoginStartError(p *render.Printer, site, version string, err error) error {
	switch {
	case errors.Is(err, auth.ErrBrowserLoginUnsupported):
		p.Message("Error [LOGIN_FAILED]: this server does not support browser login yet.")
		p.Message("  Try:  normatik login --url %s --paste  (paste an existing API key securely)", site)
		return command.Handled(4)
	case errors.Is(err, auth.ErrRateLimited):
		p.Message("Error [RATE_LIMIT_EXCEEDED]: too many login attempts — wait a moment and try again.")
		return command.Handled(75)
	case version != "" && errors.As(err, new(*auth.UnexpectedStatusError)):
		p.Message("Error [LOGIN_FAILED]: %v (server %s)", err, version)
		p.Message("  Hint: use an https:// environment URL and check whether the backend is reachable.")
		return command.Handled(4)
	default:
		p.Message("Error [LOGIN_FAILED]: %v", err)
		p.Message("  Hint: use an https:// environment URL and check whether the backend is reachable.")
		return command.Handled(4)
	}
}
