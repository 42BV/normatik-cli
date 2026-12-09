package auth

// Legacy browser login (POST /cli-auth/start + /poll) for Normatik servers before
// 1.17.0, restored from 930a8718f^ for CR
// normatik-plans/change-requests/2026-12-09-cr-norm-hclvwscv-cli-login-terugval-oudere-servers.html.
// Remove this file and its tests with NORM-unzmhipd, once every known
// environment runs 1.17.0 or later.

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"time"

	"github.com/42BV/normatik-cli/internal/httpx"
)

// LegacyBrowserLoginStart is the decoded /cli-auth/start response plus the
// canonical site URL used by start and poll.
type LegacyBrowserLoginStart struct {
	BaseURL         string
	UserCode        string
	BrowserURL      string
	IntervalSeconds int
	deviceVerifier  string
}

// StartLegacyBrowserLogin POSTs to the fixed /api/cli-auth/start endpoint. It
// always asks for read-only access (D3): the approval page starts read-only,
// as on a server from 1.17.0.
func StartLegacyBrowserLogin(ctx context.Context, site, keyNameSuggestion string, hc *http.Client) (*LegacyBrowserLoginStart, error) {
	site = httpx.CanonicalSiteURL(site)
	if err := httpx.ValidateBaseURL(site); err != nil {
		return nil, err
	}
	if hc == nil {
		hc = httpx.NewClient(10 * time.Second)
	}
	verifierBytes := make([]byte, 32)
	if _, err := io.ReadFull(browserLoginRandom, verifierBytes); err != nil {
		return nil, fmt.Errorf("generate device verifier: %w", err)
	}
	deviceVerifier := base64.RawURLEncoding.EncodeToString(verifierBytes)
	challengeDigest := sha256.Sum256([]byte(deviceVerifier))
	codeChallenge := base64.RawURLEncoding.EncodeToString(challengeDigest[:])
	body, err := json.Marshal(map[string]any{
		"codeChallenge":     codeChallenge,
		"keyNameSuggestion": keyNameSuggestion,
		"readOnly":          true,
	})
	if err != nil {
		return nil, err
	}
	endpoint := httpx.APIBaseURL(site) + "/cli-auth/start"
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := hc.Do(req)
	if err != nil {
		return nil, err
	}
	switch resp.StatusCode {
	case http.StatusOK:
		var out struct {
			UserCode        string `json:"userCode"`
			BrowserURL      string `json:"browserUrl"`
			IntervalSeconds int    `json:"intervalSeconds"`
		}
		decodeErr := decodeAuthResponse(resp.Body, &out)
		_ = resp.Body.Close()
		if decodeErr != nil || out.UserCode == "" || out.BrowserURL == "" {
			return nil, fmt.Errorf("unexpected /cli-auth/start response from %s", site)
		}
		return &LegacyBrowserLoginStart{
			BaseURL:         site,
			UserCode:        out.UserCode,
			BrowserURL:      out.BrowserURL,
			IntervalSeconds: out.IntervalSeconds,
			deviceVerifier:  deviceVerifier,
		}, nil
	case http.StatusNotFound, http.StatusMethodNotAllowed:
		_ = resp.Body.Close()
		return nil, ErrBrowserLoginUnsupported
	case http.StatusTooManyRequests:
		_ = resp.Body.Close()
		return nil, ErrRateLimited
	default:
		_ = resp.Body.Close()
		return nil, &UnexpectedStatusError{Status: resp.StatusCode, Endpoint: endpoint}
	}
}

// PollLegacyBrowserLogin POSTs the public user-code and private verifier to the
// base that start resolved.
// Returns ("", nil) while pending (202), the API key exactly once when approved
// (200) and ErrRateLimited on 429. A 410 maps by its errorCode:
// CLI_AUTH_KEY_ALREADY_DELIVERED -> ErrKeyAlreadyDelivered (a dangling key
// exists), anything else (or an absent/unparseable body) -> ErrNonceInvalid.
func PollLegacyBrowserLogin(ctx context.Context, start *LegacyBrowserLoginStart, hc *http.Client) (string, error) {
	if err := httpx.ValidateBaseURL(start.BaseURL); err != nil {
		return "", err
	}
	if hc == nil {
		hc = httpx.NewClient(10 * time.Second)
	}
	body, err := json.Marshal(map[string]string{
		"userCode":       start.UserCode,
		"deviceVerifier": start.deviceVerifier,
	})
	if err != nil {
		return "", err
	}
	endpoint := httpx.APIBaseURL(start.BaseURL) + "/cli-auth/poll"
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := hc.Do(req)
	if err != nil {
		return "", err
	}
	defer func() { _ = resp.Body.Close() }()
	switch resp.StatusCode {
	case http.StatusOK:
		var out struct {
			Status string `json:"status"`
			APIKey string `json:"apiKey"`
		}
		// A 200 means the backend already consumed the flow and handed out the
		// key. Anything other than a clean APPROVED body with a key means that
		// key is lost. Terminal, not transient (see ErrKeyDeliveredUnreadable).
		if err := decodeAuthResponse(resp.Body, &out); err != nil || out.Status != "APPROVED" || out.APIKey == "" {
			return "", ErrKeyDeliveredUnreadable
		}
		return out.APIKey, nil
	case http.StatusAccepted:
		return "", nil
	case http.StatusGone:
		// CLI_AUTH_KEY_ALREADY_DELIVERED: approved and delivered once, a dangling
		// key exists. Anything else, or an absent or unparseable body, is the safe
		// ErrNonceInvalid: never raise a false dangling-key warning.
		var out struct {
			ErrorCode string `json:"errorCode"`
		}
		if err := decodeAuthResponse(resp.Body, &out); err == nil && out.ErrorCode == "CLI_AUTH_KEY_ALREADY_DELIVERED" {
			return "", ErrKeyAlreadyDelivered
		}
		return "", ErrNonceInvalid
	case http.StatusTooManyRequests:
		return "", ErrRateLimited
	default:
		return "", fmt.Errorf("unexpected status %d from %s", resp.StatusCode, endpoint)
	}
}
