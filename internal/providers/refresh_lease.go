package providers

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/ncecere/open-mcp-portal/internal/registry"
	"github.com/ncecere/open-mcp-portal/internal/store"
	"github.com/ncecere/open-mcp-portal/internal/store/dbgen"
)

// refreshLeaseDuration bounds a single in-flight OAuth token refresh across
// replicas so no PostgreSQL connection or FOR UPDATE row lock is held during
// the outbound HTTP exchange (issue #107). It exceeds endpointTimeout (10s)
// so a healthy refresh never loses its lease mid-flight; if a replica dies,
// the lease expires automatically.
const (
	refreshLeaseDuration = 15 * time.Second
	refreshLeasePoll     = 50 * time.Millisecond
)

func (s *Service) leaseActive(until *time.Time) bool {
	return until != nil && until.After(s.now())
}

func sleepCtx(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

func (s *Service) releaseProviderLease(ctx context.Context, id, token uuid.UUID) {
	rctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	_ = s.q.ReleaseProviderRefreshLease(rctx, dbgen.ReleaseProviderRefreshLeaseParams{
		ID:    id,
		Token: uuid.NullUUID{UUID: token, Valid: true},
	})
}

func (s *Service) releaseServiceLease(ctx context.Context, id, token uuid.UUID) {
	rctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	_ = s.q.ReleaseServiceRefreshLease(rctx, dbgen.ReleaseServiceRefreshLeaseParams{
		ID:    id,
		Token: uuid.NullUUID{UUID: token, Valid: true},
	})
}

// refreshOutsideTx executes the outbound OAuth refresh with no open database
// transaction so the pool stays free during slow IdP calls (issue #107).
func (s *Service) refreshOutsideTx(ctx context.Context, p dbgen.AuthProvider, rt string, scopes []string) (tokenSet, *endpointError) {
	rctx, cancel := context.WithTimeout(ctx, endpointTimeout)
	defer cancel()
	return s.refreshScoped(rctx, p, rt, scopes)
}

func (s *Service) UpstreamRejected(ctx context.Context, req *registry.Requirement, cc CallContext, used Credential, mayRefresh bool) (Credential, error) {
	p, err := s.q.GetAuthProvider(ctx, req.Provider.ID)
	if errors.Is(store.NotFound(err), store.ErrNotFound) {
		return Credential{}, ErrProviderDisabled
	} else if err != nil {
		return Credential{}, err
	}
	prov := registry.ProviderOf(p)
	for {
		out, outcome, rt, connID, leaseToken, waiting, err := s.claimRejectedRefresh(ctx, p, prov, req, cc, used, mayRefresh)
		if err != nil {
			return Credential{}, err
		}
		if waiting {
			if err := sleepCtx(ctx, refreshLeasePoll); err != nil {
				return Credential{}, err
			}
			continue
		}
		if outcome != nil || out.AccessToken != "" {
			if errors.Is(outcome, errReconsent) {
				return Credential{}, s.needConsent(ctx, prov, req.Scopes, cc, ReasonNeedsReconsent)
			}
			return out, outcome
		}
		tok, ee := s.refreshOutsideTx(ctx, p, rt, nil)
		observeRefresh(p.Slug, endpointOutcome(ee))
		if ee != nil && ee.Unavailable {
			s.releaseProviderLease(ctx, connID, leaseToken)
			return Credential{}, &UnavailableError{Provider: prov, Code: ee.Code}
		}
		out, outcome, err = s.commitRejectedRefresh(ctx, p, prov, connID, leaseToken, tok, ee)
		if err != nil {
			return Credential{}, err
		}
		if errors.Is(outcome, errReconsent) {
			return Credential{}, s.needConsent(ctx, prov, req.Scopes, cc, ReasonNeedsReconsent)
		}
		return out, outcome
	}
}

func (s *Service) claimRejectedRefresh(ctx context.Context, p dbgen.AuthProvider, prov registry.Provider, req *registry.Requirement, cc CallContext, used Credential, mayRefresh bool) (Credential, error, string, uuid.UUID, uuid.UUID, bool, error) {
	var out Credential
	var outcome error
	var rt string
	var connID, leaseToken uuid.UUID
	waiting := false
	err := store.InTx(ctx, s.pool, func(q *dbgen.Queries, _ pgx.Tx) error {
		c, err := q.LockProviderConnection(ctx, dbgen.LockProviderConnectionParams{UserID: cc.User.ID, ProviderID: p.ID})
		if errors.Is(store.NotFound(err), store.ErrNotFound) || (err == nil && c.Status != StatusActive) {
			outcome = errReconsent
			return nil
		} else if err != nil {
			return err
		}
		if used.Narrowed || narrows(p, c, req.Scopes) {
			// Fail closed: never return or overwrite with the stored broader
			// token when retrying a narrowed credential (#116).
			outcome = &UnavailableError{Provider: prov, Code: "refresh_failed"}
			return nil
		}
		current, err := s.open(c.ID, "access", c.AccessTokenCipher)
		if err == nil && mayRefresh && current != "" && current != used.AccessToken {
			out = Credential{Provider: prov, AccessToken: current, Resource: deref(p.Resource), Refreshable: c.RefreshTokenCipher != nil}
			return nil
		}
		refreshToken, err := s.open(c.ID, "refresh", c.RefreshTokenCipher)
		if !mayRefresh || err != nil || refreshToken == "" {
			outcome = errReconsent
			return s.markReconsent(ctx, q, p, c, "upstream_rejected")
		}
		if s.leaseActive(c.RefreshLeaseUntil) {
			waiting = true
			return nil
		}
		connID, leaseToken, rt = c.ID, uuid.New(), refreshToken
		until := s.now().Add(refreshLeaseDuration)
		return q.ClaimProviderRefreshLease(ctx, dbgen.ClaimProviderRefreshLeaseParams{
			ID: c.ID, Token: uuid.NullUUID{UUID: leaseToken, Valid: true}, Until: &until,
		})
	})
	return out, outcome, rt, connID, leaseToken, waiting, err
}

func (s *Service) commitRejectedRefresh(ctx context.Context, p dbgen.AuthProvider, prov registry.Provider, connID, leaseToken uuid.UUID, tok tokenSet, ee *endpointError) (Credential, error, error) {
	var out Credential
	var outcome error
	err := store.InTx(ctx, s.pool, func(q *dbgen.Queries, _ pgx.Tx) error {
		c, err := q.LockProviderConnectionByID(ctx, connID)
		if errors.Is(store.NotFound(err), store.ErrNotFound) || (err == nil && c.Status != StatusActive) {
			outcome = errReconsent
			return nil
		} else if err != nil {
			return err
		}
		if ee != nil {
			outcome = errReconsent
			return s.markReconsent(ctx, q, p, c, "upstream_rejected")
		}
		row, err := s.storeRefreshed(ctx, q, c, tok)
		if err != nil {
			return err
		}
		access, err := s.open(row.ID, "access", row.AccessTokenCipher)
		if err != nil {
			return err
		}
		out = Credential{Provider: prov, AccessToken: access, Resource: deref(p.Resource), Refreshable: row.RefreshTokenCipher != nil}
		return nil
	})
	if err != nil {
		s.releaseProviderLease(ctx, connID, leaseToken)
	}
	return out, outcome, err
}

// refreshConnectionAhead refreshes a token expiring within ahead using a
// short-lived DB lease so no Postgres connection or FOR UPDATE lock is held
// during the outbound HTTP refresh (#107).
func (s *Service) refreshConnectionAhead(ctx context.Context, p dbgen.AuthProvider, conn dbgen.ProviderConnection, ahead time.Duration) (dbgen.ProviderConnection, error) {
	for {
		out, outcome, rt, leaseToken, waiting, done, err := s.claimAheadRefresh(ctx, p, conn.ID, ahead)
		if err != nil {
			return out, err
		}
		if waiting {
			if err := sleepCtx(ctx, refreshLeasePoll); err != nil {
				return out, err
			}
			continue
		}
		if done {
			return out, outcome
		}
		tok, ee := s.refreshOutsideTx(ctx, p, rt, nil)
		if ee != nil && ee.Unavailable {
			s.releaseProviderLease(ctx, conn.ID, leaseToken)
			s.Log.InfoContext(ctx, "auth provider refresh failed", "provider", p.Slug, "error", ee.Code, "status", ee.Status)
			return out, &UnavailableError{Provider: registry.ProviderOf(p), Code: ee.Code}
		}
		return s.commitAheadRefresh(ctx, p, conn.ID, leaseToken, tok, ee)
	}
}

func (s *Service) claimAheadRefresh(ctx context.Context, p dbgen.AuthProvider, connID uuid.UUID, ahead time.Duration) (dbgen.ProviderConnection, error, string, uuid.UUID, bool, bool, error) {
	var out dbgen.ProviderConnection
	var outcome error
	var rt string
	var leaseToken uuid.UUID
	waiting, done := false, false
	err := store.InTx(ctx, s.pool, func(q *dbgen.Queries, _ pgx.Tx) error {
		c, err := q.LockProviderConnectionByID(ctx, connID)
		if errors.Is(store.NotFound(err), store.ErrNotFound) || (err == nil && c.Status != StatusActive) {
			outcome, done = errReconsent, true
			return nil
		} else if err != nil {
			return err
		}
		if c.ExpiresAt == nil || !c.ExpiresAt.Before(s.now().Add(ahead)) {
			out, done = c, true
			return nil
		}
		if s.leaseActive(c.RefreshLeaseUntil) {
			waiting = true
			return nil
		}
		refreshToken, err := s.open(c.ID, "refresh", c.RefreshTokenCipher)
		if err != nil || refreshToken == "" {
			outcome, done = errReconsent, true
			return s.markReconsent(ctx, q, p, c, "expired")
		}
		rt, leaseToken = refreshToken, uuid.New()
		until := s.now().Add(refreshLeaseDuration)
		return q.ClaimProviderRefreshLease(ctx, dbgen.ClaimProviderRefreshLeaseParams{
			ID: c.ID, Token: uuid.NullUUID{UUID: leaseToken, Valid: true}, Until: &until,
		})
	})
	return out, outcome, rt, leaseToken, waiting, done, err
}

func (s *Service) commitAheadRefresh(ctx context.Context, p dbgen.AuthProvider, connID, leaseToken uuid.UUID, tok tokenSet, ee *endpointError) (dbgen.ProviderConnection, error) {
	var out dbgen.ProviderConnection
	var outcome error
	err := store.InTx(ctx, s.pool, func(q *dbgen.Queries, _ pgx.Tx) error {
		c, err := q.LockProviderConnectionByID(ctx, connID)
		if errors.Is(store.NotFound(err), store.ErrNotFound) || (err == nil && c.Status != StatusActive) {
			outcome = errReconsent
			return nil
		} else if err != nil {
			return err
		}
		if ee != nil {
			outcome = errReconsent
			return s.markReconsent(ctx, q, p, c, ee.Code)
		}
		out, err = s.storeRefreshed(ctx, q, c, tok)
		return err
	})
	if err != nil {
		s.releaseProviderLease(ctx, connID, leaseToken)
		return out, err
	}
	return out, outcome
}
