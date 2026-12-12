package gateways

import (
	"testing"

	"github.com/google/uuid"

	"github.com/ncecere/open-mcp-portal/internal/apperr"
	"github.com/ncecere/open-mcp-portal/internal/authz"
	"github.com/ncecere/open-mcp-portal/internal/store/dbgen"
	"github.com/ncecere/open-mcp-portal/internal/testutil"
)

func TestPersonalConcurrentQuota(t *testing.T) {
	ctx := t.Context()
	pool, _ := testutil.NewDB(t)
	a := authz.Actor{UserID: uuid.New(), RequestEpoch: 1}
	if _, err := pool.Exec(ctx, "INSERT INTO users(id,oidc_issuer,oidc_subject,email) VALUES ($1,'test','owner','owner@example.org')", a.UserID); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, "UPDATE catalog_settings SET per_user_limit=1"); err != nil {
		t.Fatal(err)
	}
	svc := New(pool, "https://portal.example", nil)
	start := make(chan struct{})
	results := make(chan error, 2)
	for _, slug := range []string{"one", "two"} {
		go func() {
			<-start
			_, err := svc.CreatePersonal(ctx, a, CreateInput{Slug: slug, Name: slug})
			results <- err
		}()
	}
	close(start)
	first, second := <-results, <-results
	if first == nil {
		first, second = second, first
	}
	if e, ok := apperr.As(first); !ok || e.Code != "personal_gateway_limit" || second != nil {
		t.Fatalf("expected one creation and one quota conflict, got %v, %v", first, second)
	}
}

func TestCatalogAdminWritesRecheckRole(t *testing.T) {
	ctx := t.Context()
	pool, _ := testutil.NewDB(t)
	a := authz.Actor{UserID: uuid.New(), PlatformRole: authz.PlatformAdmin, RequestEpoch: 1}
	if _, err := pool.Exec(ctx, "INSERT INTO users(id,oidc_issuer,oidc_subject,email) VALUES ($1,'test','former-admin','former@example.org')", a.UserID); err != nil {
		t.Fatal(err)
	}
	svc := New(pool, "https://portal.example", nil)
	_, settingsErr := svc.SaveCatalogSettings(ctx, a, dbgen.SaveCatalogSettingsParams{Namespace: "p", PerUserLimit: 20, DefaultAudience: "everyone", PersonalCeiling: "internal", Revision: 1})
	_, policyErr := svc.SaveCatalogAccess(ctx, a, dbgen.SaveCatalogPolicyParams{ServerID: uuid.New()}, 1)
	moderationErr := svc.ModeratePersonal(ctx, a, uuid.New(), 1, "delete", "Review")
	for _, err := range []error{settingsErr, policyErr, moderationErr} {
		if err != errAdminOnly {
			t.Errorf("expected stale admin role rejected before target lookup, got %v", err)
		}
	}

	if _, err := pool.Exec(ctx, "UPDATE users SET platform_role='platform_admin' WHERE id=$1", a.UserID); err != nil {
		t.Fatal(err)
	}
	err := svc.ModeratePersonal(ctx, a, uuid.New(), 1, "delete", "Review")
	if e, ok := apperr.As(err); !ok || e.Code != "request_authority_changed" {
		t.Fatalf("stale request after role restoration: %v", err)
	}
}
