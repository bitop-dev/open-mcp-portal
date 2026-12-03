package upstream

import (
	"bytes"
	"context"
	"crypto/tls"
	"io"
	"net/http"
	"net/http/httptrace"
	"strings"
)

// headerTransport adds the server's credential parts, records error statuses
// and caps response bodies.
type headerTransport struct {
	next            http.RoundTripper
	creds           []Credential
	identity        string
	identityValue   string
	provider        string
	providerToken   string
	bearer          string
	params          map[string]string
	maxResponse     int64
	ex              *exchange
	beforeTransport func(context.Context, bool) error
	noReplay        bool
	forwarding      bool
}

func (t *headerTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	orig := req
	if t.needsClone() {
		req = req.Clone(req.Context())
	}
	toolCall, dispatch, method := false, false, ""
	guarded := len(t.params) > 0 || t.beforeTransport != nil || t.noReplay
	if guarded || t.forwarding {
		var err error
		getBody := req.GetBody
		method, err = outboundMethod(req)
		toolCall = method == MethodToolsCall
		// A task lifecycle request is a single-dispatch operation exactly like a
		// tool call: it can change upstream state, so it is never replayable and
		// it consumes the exchange's one attempt. Parameter headers stay tools/call
		// only (toolCall).
		dispatch = toolCall || isTaskMethod(method)
		if !guarded {
			req.GetBody = getBody
		} // Inspection alone must not add net/http replay authority.
		if err != nil {
			// An uninspectable POST is not a non-tool request: never let it
			// bypass the tool authorization or single-dispatch boundary.
			if req.Body != nil {
				_ = req.Body.Close()
			}
			return nil, t.ex.refuse(err)
		}
	}
	t.applyHeaders(req, toolCall)
	if t.noReplay && dispatch {
		// Do this after body inspection, which can install GetBody. A tool
		// POST has a nonempty body: without GetBody net/http cannot replay it,
		// even with idempotency headers. Preserve configured headers: they may
		// be required credentials or the server's own duplicate-effect guard.
		req.GetBody = nil
	}
	if t.beforeTransport != nil {
		if err := t.beforeTransport(req.Context(), dispatch); err != nil {
			if req.Body != nil {
				_ = req.Body.Close()
			}
			return nil, t.ex.refuse(err)
		}
	}
	if t.forwarding {
		req = t.attachForwardTrace(req, method)
	}
	res, err := t.next.RoundTrip(req)
	if err != nil {
		return nil, err
	}
	return t.finishResponse(res, orig, method), nil
}

func (t *headerTransport) needsClone() bool {
	return len(t.creds) > 0 || t.identity != "" || t.providerToken != "" || t.bearer != "" || len(t.params) > 0 || t.beforeTransport != nil || t.noReplay || t.forwarding
}

func (t *headerTransport) applyHeaders(req *http.Request, toolCall bool) {
	if toolCall {
		for k, v := range t.params {
			req.Header.Set(k, v)
		}
	}
	applyCredentials(req, t.creds)
	if t.bearer != "" {
		req.Header.Set("Authorization", "Bearer "+t.bearer)
	}
	if t.identity != "" && !t.occupied(t.identity) {
		req.Header.Set(t.identity, t.identityValue)
	}
	if t.providerToken != "" {
		req.Header.Set("MCP-Gateway-Provider", t.provider)
		req.Header.Set("MCP-Gateway-Provider-Token", t.providerToken)
	}
}

func isForwardOp(method string) bool {
	return method == MethodToolsCall || method == MethodPromptsGet || method == MethodResourcesRead || isTaskMethod(method)
}

func (t *headerTransport) attachForwardTrace(req *http.Request, method string) *http.Request {
	operation := isForwardOp(method)
	wrote := func() {
		if operation {
			t.ex.mu.Lock()
			t.ex.operationWritten = true
			t.ex.mu.Unlock()
		}
	}
	trace := &httptrace.ClientTrace{
		ConnectDone: func(_, _ string, err error) {
			if err != nil {
				t.ex.mu.Lock()
				t.ex.dialFailed = true
				t.ex.mu.Unlock()
			}
		},
		TLSHandshakeDone: func(_ tls.ConnectionState, err error) {
			if err != nil {
				t.ex.mu.Lock()
				t.ex.handshakeFailed = true
				t.ex.mu.Unlock()
			}
		},
		WroteHeaders: wrote,
		WroteRequest: func(httptrace.WroteRequestInfo) { wrote() },
	}
	return req.WithContext(httptrace.WithClientTrace(req.Context(), trace))
}

func (t *headerTransport) finishResponse(res *http.Response, orig *http.Request, method string) *http.Response {
	// The response keeps the request as the caller made it: a query part
	// exists only on the copy that went out, so nothing that prints
	// res.Request.URL (the SDK's errors included) can show it.
	res.Request = orig
	t.ex.setStatus(res.StatusCode, res.Header)
	if t.forwarding && isForwardOp(method) && strings.HasPrefix(strings.ToLower(strings.TrimSpace(res.Header.Get("Content-Type"))), "text/event-stream") {
		t.ex.mu.Lock()
		t.ex.streaming = true
		t.ex.mu.Unlock()
	}
	if res.StatusCode >= 400 && res.Body != nil {
		head := make([]byte, errorPeek)
		n, _ := io.ReadFull(res.Body, head)
		head = head[:n]
		t.ex.setDetail(string(head))
		res.Body = struct {
			io.Reader
			io.Closer
		}{io.MultiReader(bytes.NewReader(head), res.Body), res.Body}
	}
	res.Body = &cappedBody{ReadCloser: res.Body, left: t.maxResponse}
	return res
}

// occupied reports whether a credential part sets the header.
func (t *headerTransport) occupied(header string) bool {
	for _, c := range t.creds {
		if c.occupies(header) {
			return true
		}
	}
	return false
}
