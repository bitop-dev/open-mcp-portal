package providers

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/ncecere/open-mcp-portal/internal/audit"
	"github.com/ncecere/open-mcp-portal/internal/registry"
	"github.com/ncecere/open-mcp-portal/internal/store"
	"github.com/ncecere/open-mcp-portal/internal/store/dbgen"
)

const (
	ServiceConnectionMissing        = "service_connection_missing"
	ServiceConnectionNotAllowed     = "service_connection_not_allowed"
	ServiceConnectionNeedsReconsent = "service_connection_needs_reconsent"
	ServiceConnectionLapsed         = "service_connection_lapsed"
)

// ServiceCredentialError is a link-free refusal. It never creates consent state.
type ServiceCredentialError struct{ Reason string }

func (e *ServiceCredentialError) Error() string { return "providers: " + e.Reason }
func serviceRefused(reason string) error        { return &ServiceCredentialError{Reason: reason} }

// ServiceCallContext names the genuine account and exact destination, not a
// relayed person. The account/team are reloaded, never trusted as authorization.
type ServiceCallContext struct {
	Account      dbgen.ServiceAccount
	Team         dbgen.Team
	ServerID     uuid.UUID
	ServerOrigin string
	ServerURL    string
}

// Policy refusals may commit a completed refresh rotation while withholding
// the credential. Database failures must instead abort the transaction.
func servicePolicyRefusal(err error) bool {
	var refused *ServiceCredentialError
	return errors.Is(err, ErrProviderDisabled) || errors.Is(err, ErrProviderNotAllowed) || errors.As(err, &refused)
}

func serviceNarrowKey(c dbgen.ServiceConnection, scopes []string) narrowKey {
	sorted := slices.Clone(scopes)
	slices.Sort(sorted)
	return narrowKey{owner: "service", conn: c.ID, connected: c.Generation, scopes: strings.Join(sorted, " ")}
}
func (s *Service) serviceReconsent(ctx context.Context, q *dbgen.Queries, p dbgen.AuthProvider, c dbgen.ServiceConnection, reason string) error {
	if e := q.MarkServiceConnectionReconsent(ctx, dbgen.MarkServiceConnectionReconsentParams{ID: c.ID, LastErrorClass: &reason}); e != nil {
		return e
	}
	if n, ok := s.Notify.(interface {
		ServiceConnectionReconsent(context.Context, *dbgen.Queries, uuid.UUID, uuid.UUID, string, string, int64)
	}); ok {
		n.ServiceConnectionReconsent(ctx, q, c.ID, c.TeamID, p.Slug, p.Name, c.Generation)
	}
	return audit.Record(ctx, q, audit.Entry{ActorKind: audit.ActorSystem, TeamID: c.TeamID, Action: "service_connection.refresh_failed", TargetType: "service_connection", TargetID: c.ID.String(), Metadata: map[string]any{"reason": reason, "provider": p.Slug}})
}

// ServiceCredential authorizes before every decryption/cache hit, after waiting
// for the cross-replica lock, and after refresh (including shrunken scopes).
func (s *Service) ServiceCredential(ctx context.Context, req *registry.Requirement, cc ServiceCallContext) (Credential, error) {
	return s.serviceCredential(ctx, req, cc, nil, false)
}

// ServiceUpstreamRejected pins retry to the original connection and generation.
func (s *Service) ServiceUpstreamRejected(ctx context.Context, req *registry.Requirement, cc ServiceCallContext, used Credential, mayRefresh bool) (Credential, error) {
	return s.serviceCredential(ctx, req, cc, &used, mayRefresh)
}

// serviceIssue is one serviceCredential call: what was asked, and what the
// transaction holding the connection's row lock decided. A step that sets
// outcome ends the transaction body: the transaction still commits (a completed
// refresh rotation, a reconsent mark) and the credential is withheld.
type serviceIssue struct {
	req        *registry.Requirement
	cc         ServiceCallContext
	used       *Credential // the credential the upstream rejected (nil: a first call)
	mayRefresh bool

	out     Credential
	outcome error
	pending *narrowEntry // a narrowed token to cache once the transaction commits
	key     narrowKey
}

// policyOutcome records a policy refusal as the outcome and lets the
// transaction commit; any other error is returned to abort it.
func (r *serviceIssue) policyOutcome(e error) error {
	if !servicePolicyRefusal(e) {
		return e
	}
	r.outcome = e
	return nil
}

func (s *Service) serviceCredential(ctx context.Context, req *registry.Requirement, cc ServiceCallContext, used *Credential, mayRefresh bool) (Credential, error) {
	id, e := s.serviceAssignment(ctx, req, cc, used)
	if e != nil {
		return Credential{}, e
	}
	// Fast read-only path for fresh/cached tokens: avoids opening a transaction
	// and taking SELECT ... FOR UPDATE on every concurrent service call (#136).
	if used == nil {
		if cred, handled, err := s.serviceCredentialFast(ctx, id, req, cc); handled {
			return cred, err
		}
	}
	r := &serviceIssue{req: req, cc: cc, used: used, mayRefresh: mayRefresh}
	for {
		claim, err := s.serviceClaimRefresh(ctx, id, r)
		if err != nil {
			return Credential{}, err
		}
		if claim.waiting {
			if err := sleepCtx(ctx, refreshLeasePoll); err != nil {
				return Credential{}, err
			}
			continue
		}
		if !claim.needRefresh {
			if r.outcome != nil {
				return Credential{}, r.outcome
			}
			return r.out, nil
		}
		// Outbound refresh runs outside any Postgres transaction (#107).
		var scopes []string
		if claim.narrowed {
			scopes = r.req.Scopes
		}
		tok, ee := s.refreshOutsideTx(ctx, claim.prov, claim.rt, scopes)
		observeRefresh(claim.prov.Slug, endpointOutcome(ee))
		err = store.InTx(ctx, s.pool, func(q *dbgen.Queries, _ pgx.Tx) error {
			return s.serviceCommitRefresh(ctx, q, id, claim.leaseToken, claim.narrowed, tok, ee, r)
		})
		if err != nil {
			s.releaseServiceLease(ctx, id, claim.leaseToken)
			return Credential{}, err
		}
		if r.outcome != nil {
			return Credential{}, r.outcome
		}
		// Never publish a token whose rotated refresh token failed to commit.
		if r.pending != nil {
			s.narrow.put(r.key, r.pending.token, r.pending.expires, s.now())
		}
		return r.out, nil
	}
}

type serviceRefreshClaim struct {
	rt          string
	leaseToken  uuid.UUID
	prov        dbgen.AuthProvider
	narrowed    bool
	waiting     bool
	needRefresh bool
}

func (s *Service) serviceClaimRefresh(ctx context.Context, id uuid.UUID, r *serviceIssue) (serviceRefreshClaim, error) {
	var claim serviceRefreshClaim
	err := store.InTx(ctx, s.pool, func(q *dbgen.Queries, _ pgx.Tx) error {
		c, e := q.LockServiceConnection(ctx, id)
		if errors.Is(e, pgx.ErrNoRows) {
			r.outcome = serviceRefused(ServiceConnectionMissing)
			return nil
		}
		if e != nil {
			return e
		}
		if r.used != nil && c.Generation != r.used.ServiceGeneration {
			r.outcome = serviceRefused(ServiceConnectionNeedsReconsent)
			return nil
		}
		p, e := s.serviceAuthorized(ctx, q, r.req, r.cc, c)
		if e != nil {
			return r.policyOutcome(e)
		}
		claim.prov = p
		claim.narrowed = p.NarrowOnRefresh && p.Kind != KindMCPServer && len(c.RefreshTokenCipher) > 0 && len(r.req.Scopes) > 0
		r.key = serviceNarrowKey(c, r.req.Scopes)
		if claim.narrowed && r.used == nil {
			if token, ok := s.narrow.get(r.key, s.now()); ok {
				r.out = serviceCredentialOf(p, c, token, true)
				if store.TouchDue(c.LastUsedAt) {
					return q.TouchServiceConnection(ctx, c.ID)
				}
				return nil
			}
		}
		refresh := claim.narrowed || c.ExpiresAt != nil && c.ExpiresAt.Before(s.now().Add(RefreshAhead))
		if r.used != nil {
			refresh, e = s.serviceRejectedRefresh(ctx, q, p, c, r)
			if e != nil || r.outcome != nil {
				return e
			}
		}
		if !refresh {
			return s.serviceFinalizeNoRefresh(ctx, q, p, c, claim.narrowed, r)
		}
		if s.leaseActive(c.RefreshLeaseUntil) {
			claim.waiting = true
			return nil
		}
		refreshToken, e := s.serviceOpen(c.ID, "refresh", c.RefreshTokenCipher)
		if e != nil || refreshToken == "" {
			r.outcome = serviceRefused(ServiceConnectionNeedsReconsent)
			return s.serviceReconsent(ctx, q, p, c, "expired")
		}
		claim.rt, claim.leaseToken, claim.needRefresh = refreshToken, uuid.New(), true
		until := s.now().Add(refreshLeaseDuration)
		return q.ClaimServiceRefreshLease(ctx, dbgen.ClaimServiceRefreshLeaseParams{
			ID: c.ID, Token: uuid.NullUUID{UUID: claim.leaseToken, Valid: true}, Until: &until,
		})
	})
	return claim, err
}

func (s *Service) serviceCredentialFast(ctx context.Context, id uuid.UUID, req *registry.Requirement, cc ServiceCallContext) (Credential, bool, error) {
	c, e := s.q.GetServiceConnection(ctx, id)
	if errors.Is(e, pgx.ErrNoRows) {
		return Credential{}, true, serviceRefused(ServiceConnectionMissing)
	}
	if e != nil {
		return Credential{}, true, e
	}
	p, e := s.serviceAuthorized(ctx, s.q, req, cc, c)
	if e != nil {
		if servicePolicyRefusal(e) {
			return Credential{}, true, e
		}
		return Credential{}, true, e
	}
	narrowed := p.NarrowOnRefresh && p.Kind != KindMCPServer && len(c.RefreshTokenCipher) > 0 && len(req.Scopes) > 0
	if narrowed {
		key := serviceNarrowKey(c, req.Scopes)
		if token, ok := s.narrow.get(key, s.now()); ok {
			if store.TouchDue(c.LastUsedAt) {
				_ = s.q.TouchServiceConnection(ctx, c.ID)
			}
			return serviceCredentialOf(p, c, token, true), true, nil
		}
		return Credential{}, false, nil
	}
	if c.ExpiresAt != nil && c.ExpiresAt.Before(s.now().Add(RefreshAhead)) {
		return Credential{}, false, nil
	}
	token, e := s.serviceOpen(c.ID, "access", c.AccessTokenCipher)
	if e != nil || token == "" {
		return Credential{}, false, nil
	}
	if store.TouchDue(c.LastUsedAt) {
		_ = s.q.TouchServiceConnection(ctx, c.ID)
	}
	return serviceCredentialOf(p, c, token, false), true, nil
}

func (s *Service) serviceFinalizeNoRefresh(ctx context.Context, q *dbgen.Queries, p dbgen.AuthProvider, c dbgen.ServiceConnection, narrowed bool, r *serviceIssue) error {
	if r.out.AccessToken == "" && narrowed {
		// A narrowed call is never sent the stored token, which holds every
		// scope the connection was granted (issue #107).
		r.outcome = &UnavailableError{Provider: registry.ProviderOf(p), Code: "refresh_failed"}
		return nil
	}
	if r.out.AccessToken == "" {
		token, e := s.serviceOpen(c.ID, "access", c.AccessTokenCipher)
		if e != nil || token == "" {
			r.outcome = serviceRefused(ServiceConnectionNeedsReconsent)
			return s.serviceReconsent(ctx, q, p, c, "config")
		}
		r.out = serviceCredentialOf(p, c, token, false)
	}
	if store.TouchDue(c.LastUsedAt) {
		return q.TouchServiceConnection(ctx, c.ID)
	}
	return nil
}

func (s *Service) serviceCommitRefresh(ctx context.Context, q *dbgen.Queries, id, leaseToken uuid.UUID, narrowed bool, tok tokenSet, ee *endpointError, r *serviceIssue) error {
	c, e := q.LockServiceConnection(ctx, id)
	if errors.Is(e, pgx.ErrNoRows) {
		r.outcome = serviceRefused(ServiceConnectionMissing)
		return nil
	}
	if e != nil {
		return e
	}
	p, e := s.serviceAuthorized(ctx, q, r.req, r.cc, c)
	if e != nil {
		_ = q.ReleaseServiceRefreshLease(ctx, dbgen.ReleaseServiceRefreshLeaseParams{ID: c.ID, Token: uuid.NullUUID{UUID: leaseToken, Valid: true}})
		return r.policyOutcome(e)
	}
	if ee != nil {
		if ee.Unavailable || narrowed && ee.Code == "invalid_scope" {
			r.outcome = &UnavailableError{Provider: registry.ProviderOf(p), Code: "refresh_failed"}
			return q.ReleaseServiceRefreshLease(ctx, dbgen.ReleaseServiceRefreshLeaseParams{ID: c.ID, Token: uuid.NullUUID{UUID: leaseToken, Valid: true}})
		}
		r.outcome = serviceRefused(ServiceConnectionNeedsReconsent)
		return s.serviceReconsent(ctx, q, p, c, ee.Code)
	}
	access, e := s.serviceSeal(c.ID, "access", tok.Access)
	if e != nil {
		return e
	}
	rtct := c.RefreshTokenCipher
	if tok.Refresh != "" {
		rtct, e = s.serviceSeal(c.ID, "refresh", tok.Refresh)
		if e != nil {
			return e
		}
	}
	if narrowed {
		e = s.serviceKeepNarrowed(ctx, q, p, c, tok, rtct, r)
	} else {
		c, e = s.serviceStoreRefreshed(ctx, q, c, tok, access, rtct)
	}
	if e != nil || r.outcome != nil {
		return e
	}
	// Live policy is checked again after the outbound exchange, before any
	// credential can escape and even when this request waited for a lease.
	if _, e = s.serviceAuthorized(ctx, q, r.req, r.cc, c); e != nil {
		r.pending = nil
		return r.policyOutcome(e)
	}
	return s.serviceFinalizeNoRefresh(ctx, q, p, c, narrowed, r)
}

// serviceAssignment names the account's assigned connection for the provider,
// before any transaction.
func (s *Service) serviceAssignment(ctx context.Context, req *registry.Requirement, cc ServiceCallContext, used *Credential) (uuid.UUID, error) {
	// Check provider policy even when no assignment exists, preserving disabled
	// and access-list errors instead of concealing them as missing consent.
	p, e := s.q.GetAuthProvider(ctx, req.Provider.ID)
	if errors.Is(e, pgx.ErrNoRows) || e == nil && !p.Enabled {
		return uuid.Nil, ErrProviderDisabled
	}
	if e != nil {
		return uuid.Nil, e
	}
	if ok, e := s.linkOK(ctx, p); e != nil {
		return uuid.Nil, e
	} else if !ok {
		return uuid.Nil, ErrProviderDisabled
	}
	if p.Kind != KindMCPServer {
		ok, e := allowsServer(ctx, s.q, p.ID, cc.ServerID)
		if e != nil {
			return uuid.Nil, e
		}
		if !ok {
			return uuid.Nil, ErrProviderNotAllowed
		}
	}
	id, e := s.q.GetServiceConnectionAssignment(ctx, dbgen.GetServiceConnectionAssignmentParams{ServiceAccountID: cc.Account.ID, ProviderID: p.ID})
	if errors.Is(e, pgx.ErrNoRows) {
		return uuid.Nil, serviceRefused(ServiceConnectionMissing)
	}
	if e != nil {
		return uuid.Nil, e
	}
	if used != nil && id != used.ServiceConnectionID {
		return uuid.Nil, serviceRefused(ServiceConnectionNotAllowed)
	}
	return id, nil
}

// serviceRejectedRefresh decides what follows the upstream rejecting r.used:
// a refresh only when it is allowed and the stored access token is still the
// rejected one (otherwise another call already replaced it). When a refresh is
// not allowed it refuses, marking the connection for reconsent if the rejected
// token is still the stored one.
func (s *Service) serviceRejectedRefresh(ctx context.Context, q *dbgen.Queries, p dbgen.AuthProvider, c dbgen.ServiceConnection, r *serviceIssue) (bool, error) {
	current, e := s.serviceOpen(c.ID, "access", c.AccessTokenCipher)
	if e != nil {
		return false, e
	}
	if !r.mayRefresh {
		r.outcome = serviceRefused(ServiceConnectionNeedsReconsent)
		if current == r.used.AccessToken {
			return false, s.serviceReconsent(ctx, q, p, c, "upstream_rejected")
		}
		return false, nil
	}
	return current == r.used.AccessToken, nil
}

// serviceKeepNarrowed stores only the rotated refresh token: a narrowed access
// token is never stored, it goes to r.out and (as r.pending) to the cache.
func (s *Service) serviceKeepNarrowed(ctx context.Context, q *dbgen.Queries, p dbgen.AuthProvider, c dbgen.ServiceConnection, tok tokenSet, rtct []byte, r *serviceIssue) error {
	if e := q.RotateServiceConnectionRefresh(ctx, dbgen.RotateServiceConnectionRefreshParams{ID: c.ID, RefreshTokenCipher: rtct}); e != nil {
		return e
	}
	if tok.Access == "" {
		// Fail closed: nothing to send or cache, and the stored token is
		// never sent instead (parseToken refuses this answer already).
		r.outcome = &UnavailableError{Provider: registry.ProviderOf(p), Code: "invalid_response"}
		return nil
	}
	if tok.HasScope && !Covers(tok.Scopes, r.req.Scopes) {
		r.outcome = serviceRefused(ServiceConnectionNeedsReconsent)
		return nil
	}
	ttl := narrowNoExpiry
	if tok.ExpiresIn > 0 {
		ttl = time.Duration(tok.ExpiresIn)*time.Second - RefreshAhead
	}
	if ttl > 0 {
		r.pending = &narrowEntry{token: tok.Access, expires: s.now().Add(ttl)}
	}
	r.out = serviceCredentialOf(p, c, tok.Access, true)
	return nil
}

// serviceStoreRefreshed stores the refreshed tokens, scopes and expiry as the
// connection's own and returns the updated row.
func (s *Service) serviceStoreRefreshed(ctx context.Context, q *dbgen.Queries, c dbgen.ServiceConnection, tok tokenSet, access, rtct []byte) (dbgen.ServiceConnection, error) {
	scopes := c.Scopes
	if tok.HasScope {
		scopes = tok.Scopes
	}
	var expires *time.Time
	if tok.ExpiresIn > 0 {
		t := s.now().Add(time.Duration(tok.ExpiresIn) * time.Second)
		expires = &t
	}
	return q.RefreshServiceConnectionTokens(ctx, dbgen.RefreshServiceConnectionTokensParams{ID: c.ID, Scopes: nonNil(scopes), AccessTokenCipher: access, RefreshTokenCipher: rtct, ExpiresAt: expires})
}

func serviceCredentialOf(p dbgen.AuthProvider, c dbgen.ServiceConnection, token string, narrowed bool) Credential {
	return Credential{Provider: registry.ProviderOf(p), AccessToken: token, Resource: deref(p.Resource), Refreshable: len(c.RefreshTokenCipher) > 0, Narrowed: narrowed, ServiceConnectionID: c.ID, ServiceGeneration: c.Generation}
}
