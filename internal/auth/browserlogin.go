package auth

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"sync"
	"time"

	"github.com/42BV/normatik-cli/internal/httpx"
)

// maxAuthResponseBytes caps how much of a (trusted-but-possibly-hostile) auth
// endpoint response body is read before decoding (NORMATIK-18).
const maxAuthResponseBytes = 1 << 20

// decodeAuthResponse decodes a bounded prefix of an auth-endpoint response body.
func decodeAuthResponse(r io.Reader, v any) error {
	return json.NewDecoder(io.LimitReader(r, maxAuthResponseBytes)).Decode(v)
}

// The /cli-auth endpoints live below the fixed /api context path, next to
// /public/v1. The generated transport does not cover this loopback contract.

var browserLoginRandom = io.Reader(rand.Reader)

// ErrBrowserLoginUnsupported signals a backend without the /cli-auth endpoints
// (404/405 on authorize or token).
var ErrBrowserLoginUnsupported = errors.New("server does not support browser login (no /cli-auth endpoints)")

// ErrRateLimited signals a 429 on authorize or token.
var ErrRateLimited = errors.New("rate limited (429)")

// ErrNonceInvalid signals a 410 for a code that is unknown, expired, or was
// never approved. The backend reports errorCode CLI_AUTH_NONCE_INVALID.
var ErrNonceInvalid = errors.New("approval expired, denied or already used (410)")

// ErrKeyAlreadyDelivered signals a 410 whose body carries errorCode
// CLI_AUTH_KEY_ALREADY_DELIVERED: the code was already exchanged once.
var ErrKeyAlreadyDelivered = errors.New("approval succeeded but the key was already delivered (410)")

// ErrKeyDeliveredUnreadable signals a 200 whose body could not be decoded into
// a usable key. The backend consumes the code in the same transaction as the
// 200, so the key cannot be fetched again.
var ErrKeyDeliveredUnreadable = errors.New("approval succeeded but the key response could not be read (200)")

// UnexpectedStatusError signals a status the login endpoint does not define,
// so the caller can name it (and the server version) without matching text.
type UnexpectedStatusError struct {
	Status   int
	Endpoint string
}

func (e *UnexpectedStatusError) Error() string {
	return fmt.Sprintf("unexpected status %d from %s", e.Status, e.Endpoint)
}

// ErrTokenTransport signals that POST /cli-auth/token failed in transit. The
// server may already have consumed the code.
var ErrTokenTransport = errors.New("token request failed in transit")

const callbackCompleteHTML = "<!doctype html><p>Login complete. You can close this tab.</p>"
const callbackFailedMessage = "Login failed. Run `normatik login` again."

var handoffNoncePattern = regexp.MustCompile("^[A-Za-z0-9_-]{43}$")

// BrowserLogin is an in-flight loopback login: the CLI listens on 127.0.0.1
// and exchanges the one-time code when the browser hits /callback.
type BrowserLogin struct {
	BaseURL        string
	BrowserURL     string
	clientVersion  string
	deviceVerifier string
	state          string
	hc             *http.Client
	server         *http.Server
	done           chan tokenResult
	mu             sync.Mutex
	exchanged      bool
}

type tokenResult struct {
	key string
	err error
}

// StartBrowserLogin listens on 127.0.0.1:0, then GETs /cli-auth/authorize
// without following the redirect. The Location header is the page to open.
// The callback server is already serving before that GET returns.
func StartBrowserLogin(ctx context.Context, site string, hc *http.Client, clientVersion string) (*BrowserLogin, error) {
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
	stateBytes := make([]byte, 32)
	if _, err := io.ReadFull(browserLoginRandom, stateBytes); err != nil {
		return nil, fmt.Errorf("generate login state: %w", err)
	}
	deviceVerifier := base64.RawURLEncoding.EncodeToString(verifierBytes)
	state := base64.RawURLEncoding.EncodeToString(stateBytes)
	challengeDigest := sha256.Sum256([]byte(deviceVerifier))
	codeChallenge := base64.RawURLEncoding.EncodeToString(challengeDigest[:])

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	port := ln.Addr().(*net.TCPAddr).Port
	flow := &BrowserLogin{
		BaseURL:        site,
		clientVersion:  clientVersion,
		deviceVerifier: deviceVerifier,
		state:          state,
		hc:             hc,
		done:           make(chan tokenResult, 1),
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/ready", flow.serveReady)
	mux.HandleFunc("/callback", flow.serveCallback)
	flow.server = &http.Server{Handler: mux, ReadHeaderTimeout: 10 * time.Second}
	go func() { _ = flow.server.Serve(ln) }()

	fail := func(err error) (*BrowserLogin, error) {
		_ = flow.server.Close()
		return nil, err
	}

	noFollow := *hc
	noFollow.CheckRedirect = func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}
	query := url.Values{}
	query.Set("port", strconv.Itoa(port))
	query.Set("state", state)
	query.Set("challenge", codeChallenge)
	query.Set("handoff", "1")
	endpoint := httpx.APIBaseURL(site) + "/cli-auth/authorize?" + query.Encode()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return fail(err)
	}
	resp, err := noFollow.Do(req)
	if err != nil {
		return fail(err)
	}
	defer func() { _ = resp.Body.Close() }()
	switch resp.StatusCode {
	case http.StatusFound:
		location := resp.Header.Get("Location")
		if location == "" {
			return fail(fmt.Errorf("unexpected /cli-auth/authorize response from %s", site))
		}
		flow.mu.Lock()
		flow.BrowserURL = location
		flow.mu.Unlock()
		return flow, nil
	case http.StatusNotFound, http.StatusMethodNotAllowed:
		return fail(ErrBrowserLoginUnsupported)
	case http.StatusTooManyRequests:
		return fail(ErrRateLimited)
	default:
		return fail(&UnexpectedStatusError{Status: resp.StatusCode, Endpoint: endpoint})
	}
}

func (b *BrowserLogin) serveReady(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, http.StatusText(http.StatusMethodNotAllowed), http.StatusMethodNotAllowed)
		return
	}
	n := r.PostFormValue("n")
	if r.PostFormValue("state") != b.state || !handoffNoncePattern.MatchString(n) {
		http.Error(w, callbackFailedMessage, http.StatusBadRequest)
		return
	}
	b.mu.Lock()
	browserURL := b.BrowserURL
	b.mu.Unlock()
	host, err := os.Hostname()
	if err != nil || host == "" {
		host = "unknown"
	}
	params := url.Values{}
	params.Set("n", n)
	params.Set("cli", b.clientVersion)
	params.Set("host", host)
	http.Redirect(w, r, browserURL+"&"+params.Encode(), http.StatusSeeOther)
}

func (b *BrowserLogin) serveCallback(w http.ResponseWriter, r *http.Request) {
	if r.FormValue("state") != b.state {
		http.Error(w, callbackFailedMessage, http.StatusBadRequest)
		return
	}
	b.mu.Lock()
	if b.exchanged {
		b.mu.Unlock()
		http.Error(w, callbackFailedMessage, http.StatusBadRequest)
		return
	}
	b.exchanged = true
	b.mu.Unlock()

	key, err := b.exchange(r.Context(), r.FormValue("code"))
	if err != nil {
		http.Error(w, callbackFailedMessage, http.StatusBadRequest)
	} else {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = io.WriteString(w, callbackCompleteHTML)
	}
	if flusher, ok := w.(http.Flusher); ok {
		flusher.Flush()
	}
	select {
	case b.done <- tokenResult{key: key, err: err}:
	default:
	}
}

func (b *BrowserLogin) exchange(ctx context.Context, code string) (string, error) {
	body, err := json.Marshal(map[string]string{
		"code":     code,
		"verifier": b.deviceVerifier,
	})
	if err != nil {
		return "", err
	}
	endpoint := httpx.APIBaseURL(b.BaseURL) + "/cli-auth/token"
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := b.hc.Do(req)
	if err != nil {
		return "", fmt.Errorf("%w: %w", ErrTokenTransport, err)
	}
	defer func() { _ = resp.Body.Close() }()
	switch resp.StatusCode {
	case http.StatusOK:
		var out struct {
			APIKey string `json:"apiKey"`
		}
		if err := decodeAuthResponse(resp.Body, &out); err != nil || out.APIKey == "" {
			return "", ErrKeyDeliveredUnreadable
		}
		return out.APIKey, nil
	case http.StatusGone:
		var out struct {
			ErrorCode string `json:"errorCode"`
		}
		if err := decodeAuthResponse(resp.Body, &out); err == nil && out.ErrorCode == "CLI_AUTH_KEY_ALREADY_DELIVERED" {
			return "", ErrKeyAlreadyDelivered
		}
		return "", ErrNonceInvalid
	case http.StatusNotFound, http.StatusMethodNotAllowed:
		return "", ErrBrowserLoginUnsupported
	case http.StatusTooManyRequests:
		return "", ErrRateLimited
	default:
		return "", fmt.Errorf("unexpected status %d from %s", resp.StatusCode, endpoint)
	}
}

// Wait blocks until the browser callback exchanges the code, or until ctx ends.
// A completed callback shuts the loopback server down after the response is
// written. Cancel and timeout close it immediately.
func (b *BrowserLogin) Wait(ctx context.Context) (string, error) {
	select {
	case <-ctx.Done():
		_ = b.server.Close()
		return "", ctx.Err()
	case res := <-b.done:
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		if err := b.server.Shutdown(shutdownCtx); err != nil {
			_ = b.server.Close()
		}
		return res.key, res.err
	}
}
