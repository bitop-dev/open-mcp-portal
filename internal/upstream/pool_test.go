package upstream

import (
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ncecere/open-mcp-portal/internal/netpolicy"
)

type revPolicy struct {
	rev atomic.Uint64
}

func (p *revPolicy) Current(context.Context) *netpolicy.Policy { return nil }
func (p *revPolicy) PolicyRevision() uint64                    { return p.rev.Load() }

func TestUpstreamConnectionPooling(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ok"))
	}))
	defer srv.Close()

	var dials atomic.Int32
	pol := &revPolicy{}
	pol.rev.Store(1)
	c := &Client{
		AllowPrivate:    true,
		Networks:        pol,
		PoolConnections: true,
		Dial: func(ctx context.Context, network, address string) (net.Conn, error) {
			dials.Add(1)
			return (&net.Dialer{Timeout: 5 * time.Second}).DialContext(ctx, network, address)
		},
	}
	defer c.CloseIdleConnections()

	doReq := func(target Target) {
		t.Helper()
		hc, done := c.httpClient(target, &exchange{})
		defer done()
		req, err := http.NewRequestWithContext(context.Background(), http.MethodGet, target.URL, nil)
		if err != nil {
			t.Fatal(err)
		}
		resp, err := hc.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = io.Copy(io.Discard, resp.Body)
		_ = resp.Body.Close()
	}

	target := Target{URL: srv.URL, Timeout: 5 * time.Second}
	doReq(target)
	doReq(target)
	if got := dials.Load(); got != 1 {
		t.Fatalf("expected 1 dial across 2 pooled calls, got %d", got)
	}

	// Target.NoReplay must always bypass the pool and dial a fresh connection.
	noReplay := target
	noReplay.NoReplay = true
	doReq(noReplay)
	if got := dials.Load(); got != 2 {
		t.Fatalf("expected NoReplay call to dial fresh connection (2 total), got %d", got)
	}

	// Changing network policy revision isolates new calls onto a fresh transport.
	pol.rev.Store(2)
	doReq(target)
	if got := dials.Load(); got != 3 {
		t.Fatalf("expected policy revision bump to dial fresh connection (3 total), got %d", got)
	}

	// Default (PoolConnections=false) dials fresh every time.
	c.PoolConnections = false
	doReq(target)
	doReq(target)
	if got := dials.Load(); got != 5 {
		t.Fatalf("expected disabled pooling to dial fresh every call (5 total), got %d", got)
	}
}
