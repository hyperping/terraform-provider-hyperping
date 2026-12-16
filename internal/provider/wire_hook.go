// Copyright (c) 2026 Hyperping
// SPDX-License-Identifier: MPL-2.0

package provider

// A wire hook lets a resource adjust the JSON body the REST client sends and
// read the raw JSON it receives, for API fields hyperping-go v0.10.0 does not
// model yet:
//
//   - healthcheck escalation_policy: sent as null to unlink, read back from
//     the escalation_policy key of GET responses (#22);
//   - the secret flag of monitor request headers ({name, value, secret}).
//
// The hook travels in the request context, so only the calls a resource
// wraps are touched; every other request goes through unchanged. It is a
// shim: once hyperping-go models these fields, the resources can drop it.

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"sync"
	"time"

	hyperping "github.com/hyperping/hyperping-go"
)

// maxCapturedBody bounds what a hook keeps of a response (the client itself
// refuses bodies over 10 MB).
const maxCapturedBody = 10 << 20

type wireHookKey struct{}

// wireHook patches request bodies and records 2xx response bodies.
type wireHook struct {
	// patch, when set, may change a request's decoded JSON object body; it
	// returns true when it did.
	patch func(method, path string, body map[string]any) bool

	mu     sync.Mutex
	bodies []capturedBody
}

type capturedBody struct {
	method string
	path   string
	body   []byte
}

// withWireHook returns ctx carrying h.
func withWireHook(ctx context.Context, h *wireHook) context.Context {
	return context.WithValue(ctx, wireHookKey{}, h)
}

func (h *wireHook) record(method, path string, body []byte) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.bodies = append(h.bodies, capturedBody{method: method, path: path, body: body})
}

// lastGET returns the last 2xx response body of a GET, or nil.
func (h *wireHook) lastGET() []byte {
	h.mu.Lock()
	defer h.mu.Unlock()
	for i := len(h.bodies) - 1; i >= 0; i-- {
		if h.bodies[i].method == http.MethodGet {
			return h.bodies[i].body
		}
	}
	return nil
}

// wireHookTransport applies the hook of a request's context, if any.
type wireHookTransport struct {
	next http.RoundTripper
}

func (t *wireHookTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	h, ok := req.Context().Value(wireHookKey{}).(*wireHook)
	if !ok || h == nil {
		return t.next.RoundTrip(req)
	}
	if h.patch != nil && req.Body != nil && req.Body != http.NoBody {
		patched, err := patchJSONBody(req, h.patch)
		if err != nil {
			return nil, err
		}
		req = patched
	}
	resp, err := t.next.RoundTrip(req)
	if err != nil || resp == nil || resp.Body == nil || resp.StatusCode < 200 || resp.StatusCode > 299 {
		return resp, err
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxCapturedBody+1))
	if err != nil {
		_ = resp.Body.Close()
		return nil, err
	}
	if len(body) > maxCapturedBody {
		// Too large to keep: hand the client the whole body, record nothing.
		resp.Body = struct {
			io.Reader
			io.Closer
		}{io.MultiReader(bytes.NewReader(body), resp.Body), resp.Body}
		return resp, nil
	}
	_ = resp.Body.Close()
	resp.Body = io.NopCloser(bytes.NewReader(body))
	h.record(req.Method, req.URL.Path, body)
	return resp, nil
}

// patchJSONBody returns a copy of req whose JSON object body went through
// patch. A body that is not a JSON object is sent as it is.
func patchJSONBody(req *http.Request, patch func(method, path string, body map[string]any) bool) (*http.Request, error) {
	raw, err := io.ReadAll(req.Body)
	_ = req.Body.Close()
	if err != nil {
		return nil, err
	}
	out := raw
	var obj map[string]any
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	if dec.Decode(&obj) == nil && obj != nil && patch(req.Method, req.URL.Path, obj) {
		if b, mErr := json.Marshal(obj); mErr == nil {
			out = b
		}
	}
	clone := req.Clone(req.Context())
	clone.Body = io.NopCloser(bytes.NewReader(out))
	clone.ContentLength = int64(len(out))
	clone.GetBody = func() (io.ReadCloser, error) { return io.NopCloser(bytes.NewReader(out)), nil }
	return clone, nil
}

// newRESTHTTPClient is the HTTP client of the REST client: the settings
// hyperping-go uses by default, with the wire hook transport.
func newRESTHTTPClient() *http.Client {
	return &http.Client{
		Timeout: hyperping.DefaultTimeout,
		Transport: &wireHookTransport{next: &http.Transport{
			MaxIdleConnsPerHost: 10,
			MaxConnsPerHost:     20,
			IdleConnTimeout:     90 * time.Second,
		}},
	}
}

// newRESTClient builds the provider's REST client.
func newRESTClient(apiKey, baseURL, version string, extra ...hyperping.Option) *hyperping.Client {
	opts := []hyperping.Option{
		hyperping.WithHTTPClient(newRESTHTTPClient()),
		hyperping.WithBaseURL(baseURL),
		hyperping.WithVersion(version),
	}
	return hyperping.NewClient(apiKey, append(opts, extra...)...)
}
