package providers

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/ncecere/open-mcp-portal/internal/store/dbgen"
	"github.com/ncecere/open-mcp-portal/internal/testutil"
	"github.com/ncecere/open-mcp-portal/internal/upstream"
)

// TestRefreshReleasesPoolDuringOutboundHTTP proves that a provider token refresh
// does not hold a pooled PostgreSQL connection during the outbound HTTP exchange (#107).
func TestRefreshReleasesPoolDuringOutboundHTTP(t *testing.T) {
	pool, dsn := testutil.NewDB(t)
	cfg, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		t.Fatal(err)
	}
	cfg.MaxConns = 1
	tiny, err := pgxpool.NewWithConfig(context.Background(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer tiny.Close()

	inHTTP := make(chan struct{})
	releaseHTTP := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(inHTTP)
		<-releaseHTTP
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"access_token":"fresh-access","refresh_token":"fresh-refresh","expires_in":3600}`))
	}))
	defer srv.Close()

	s := testService(t, &upstream.Client{AllowPrivate: true})
	s.pool, s.q = tiny, dbgen.New(tiny)
	defer s.tr.CloseIdleConnections()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	providerID, userID, connID := uuid.New(), uuid.New(), uuid.New()
	secret, err := s.box.Seal([]byte("client-secret"), SecretAAD(providerID))
	if err != nil {
		t.Fatal(err)
	}
	_, err = pool.Exec(ctx, `INSERT INTO auth_providers(id,slug,name,client_id,client_secret_cipher,authorization_url,token_url)
		VALUES ($1,'slow-idp','Slow IdP','client-id',$2,$3,$3)`, providerID, secret, srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	_, err = pool.Exec(ctx, `INSERT INTO users(id,email,display_name,oidc_issuer,oidc_subject) VALUES ($1,'lease@example.test','Lease','test','lease')`, userID)
	if err != nil {
		t.Fatal(err)
	}
	access, _ := s.seal(connID, "access", "old-access")
	rt, _ := s.seal(connID, "refresh", "old-refresh")
	_, err = pool.Exec(ctx, `INSERT INTO provider_connections(id,user_id,provider_id,status,access_token_cipher,refresh_token_cipher,expires_at)
		VALUES ($1,$2,$3,'active',$4,$5,now()-interval '1 minute')`, connID, userID, providerID, access, rt)
	if err != nil {
		t.Fatal(err)
	}
	p, err := s.q.GetAuthProvider(ctx, providerID)
	if err != nil {
		t.Fatal(err)
	}
	c, err := s.q.GetProviderConnection(ctx, dbgen.GetProviderConnectionParams{UserID: userID, ProviderID: providerID})
	if err != nil {
		t.Fatal(err)
	}

	done := make(chan error, 1)
	go func() {
		_, err := s.refreshConnection(ctx, p, c)
		done <- err
	}()

	select {
	case <-inHTTP:
	case <-ctx.Done():
		t.Fatal("timed out waiting for outbound HTTP refresh")
	}

	// While the outbound refresh HTTP request is still in-flight, the sole
	// connection of the 1-connection pool must be completely free.
	probeCtx, probeCancel := context.WithTimeout(ctx, 500*time.Millisecond)
	defer probeCancel()
	var one int
	if err := tiny.QueryRow(probeCtx, `SELECT 1`).Scan(&one); err != nil || one != 1 {
		close(releaseHTTP)
		t.Fatalf("pool was blocked during outbound provider HTTP refresh: %v", err)
	}
	close(releaseHTTP)
	if err := <-done; err != nil {
		t.Fatalf("refreshConnection failed: %v", err)
	}
}
