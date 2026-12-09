package auth

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"regexp"
	"strconv"
	"time"

	"github.com/42BV/normatik-cli/internal/httpx"
)

// secureBrowserLoginSince is the first server version with the loopback browser
// login (NORM-454). Older servers only have POST /cli-auth/start + /poll.
// R1 (CR 2026-12-09-cr-norm-hclvwscv): a NORM-454 backport on 1.15.x or 1.16.x
// breaks this boundary; whoever backports adjusts it here.
const secureBrowserLoginSince = "1.17.0"

// serverVersionPattern recognizes MAJOR.MINOR.PATCH with an optional suffix that
// starts with "-" (1.18.0-SNAPSHOT); the suffix does not count.
var serverVersionPattern = regexp.MustCompile(`^(\d+)\.(\d+)\.(\d+)(-.*)?$`)

// ServerVersion reads build.version from the anonymous GET <site>/api/actuator/info.
// It returns the version only when it is recognized, and "" for everything else:
// an invalid URL, a transport error or time-out, any status other than 200 (a
// redirect is not followed), a body over 1 MiB, a body that is not exactly one
// JSON value, or a missing, non-string or unrecognized build.version. No API key
// is sent. A cancelled ctx also yields ""; the caller checks ctx.Err().
func ServerVersion(ctx context.Context, site string, hc *http.Client) string {
	site = httpx.CanonicalSiteURL(site)
	if err := httpx.ValidateBaseURL(site); err != nil {
		return ""
	}
	if hc == nil {
		hc = httpx.NewClient(10 * time.Second)
	}
	noFollow := *hc
	noFollow.CheckRedirect = func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, httpx.APIBaseURL(site)+"/actuator/info", nil)
	if err != nil {
		return ""
	}
	resp, err := noFollow.Do(req)
	if err != nil {
		return ""
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return ""
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxAuthResponseBytes+1))
	if err != nil || len(body) > maxAuthResponseBytes {
		return ""
	}
	var info struct {
		Build struct {
			Version any `json:"version"`
		} `json:"build"`
	}
	dec := json.NewDecoder(bytes.NewReader(body))
	if err := dec.Decode(&info); err != nil {
		return ""
	}
	var extra json.RawMessage
	if err := dec.Decode(&extra); !errors.Is(err, io.EOF) {
		return ""
	}
	version, ok := info.Build.Version.(string)
	if !ok {
		return ""
	}
	if _, ok := parseServerVersion(version); !ok {
		return ""
	}
	return version
}

// UsesLegacyBrowserLogin reports whether a recognized server version is before
// secureBrowserLoginSince. An unrecognized version ("") is never legacy.
func UsesLegacyBrowserLogin(version string) bool {
	return VersionBefore(version, secureBrowserLoginSince)
}

// VersionBefore reports whether version is lower than boundary, both
// MAJOR.MINOR.PATCH with an optional "-" suffix that does not count. It is
// false when either is not recognized.
func VersionBefore(version, boundary string) bool {
	v, ok := parseServerVersion(version)
	if !ok {
		return false
	}
	b, ok := parseServerVersion(boundary)
	if !ok {
		return false
	}
	for i := range v {
		if v[i] != b[i] {
			return v[i] < b[i]
		}
	}
	return false
}

func parseServerVersion(s string) ([3]int, bool) {
	var out [3]int
	m := serverVersionPattern.FindStringSubmatch(s)
	if m == nil {
		return out, false
	}
	for i := range out {
		n, err := strconv.Atoi(m[i+1])
		if err != nil {
			return out, false
		}
		out[i] = n
	}
	return out, true
}
