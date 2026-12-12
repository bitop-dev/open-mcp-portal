package gateways

import (
	"context"
	"errors"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/ncecere/open-mcp-portal/internal/apperr"
	"github.com/ncecere/open-mcp-portal/internal/audit"
	"github.com/ncecere/open-mcp-portal/internal/authz"
	"github.com/ncecere/open-mcp-portal/internal/registry"
	"github.com/ncecere/open-mcp-portal/internal/store"
	"github.com/ncecere/open-mcp-portal/internal/store/dbgen"
)

var namespaceRE = regexp.MustCompile(`^[a-z][a-z0-9]{0,15}$`)

func catalogAdmin(a authz.Actor) error {
	if !a.IsPlatformAdmin() {
		return errAdminOnly
	}
	return accessBrowser(a)
}

// Hold the live admin role through commit, even when admission preceded a pool wait.
func (s *Service) catalogWrite(ctx context.Context, a authz.Actor, write func(*dbgen.Queries) error) error {
	return store.InTx(ctx, s.pool, func(q *dbgen.Queries, _ pgx.Tx) error {
		live, users, err := accessActors(ctx, q, a)
		if err != nil {
			return err
		}
		if !live.IsPlatformAdmin() {
			return errAdminOnly
		}
		if a.RequestEpoch != users[a.UserID].RequestEpoch {
			return apperr.Conflict("request_authority_changed", "Your access changed. Start a new request.")
		}
		return write(q)
	})
}

func (s *Service) CatalogSettings(ctx context.Context, a authz.Actor) (dbgen.CatalogSetting, error) {
	if !a.CanReadPlatform() || a.IsToken() {
		return dbgen.CatalogSetting{}, errPlatformRead
	}
	return s.q.GetCatalogSettings(ctx)
}

func (s *Service) SaveCatalogSettings(ctx context.Context, a authz.Actor, in dbgen.SaveCatalogSettingsParams) (dbgen.CatalogSetting, error) {
	var out dbgen.CatalogSetting
	if err := catalogAdmin(a); err != nil {
		return out, err
	}
	if !namespaceRE.MatchString(in.Namespace) || in.PerUserLimit < 1 || in.PerUserLimit > 1000 || !registry.ValidSensitivity(in.PersonalCeiling) || (in.DefaultAudience != "everyone" && in.DefaultAudience != "managed") {
		return out, apperr.Invalid("invalid_catalog_settings", "Check the namespace, quota, default audience and sensitivity limit")
	}
	err := s.catalogWrite(ctx, a, func(q *dbgen.Queries) error {
		old, err := q.GetCatalogSettings(ctx)
		if err != nil {
			return err
		}
		out, err = q.SaveCatalogSettings(ctx, in)
		if errors.Is(err, pgx.ErrNoRows) {
			return apperr.Stale()
		}
		if err != nil {
			return err
		}
		e := a.Audit("catalog.settings", "platform_settings", "1")
		e.Before, e.After = old, out
		return audit.Record(ctx, q, e)
	})
	return out, err
}

type CatalogAccess struct {
	dbgen.CatalogPolicy
	Sensitivity string
}

func catalogAccess(ctx context.Context, q *dbgen.Queries, id uuid.UUID, lock bool) (CatalogAccess, error) {
	read := q.GetMCPServer
	if lock {
		read = q.LockMCPServer
	}
	server, err := read(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return CatalogAccess{}, apperr.NotFound("server_not_found", "Server not found")
	}
	if err != nil {
		return CatalogAccess{}, err
	}
	p, err := q.GetCatalogPolicy(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		p = dbgen.CatalogPolicy{ServerID: id, Inherited: true, Revision: 1}
	} else if err != nil {
		return CatalogAccess{}, err
	}
	if p.Inherited {
		d, err := q.GetCatalogSettings(ctx)
		if err != nil {
			return CatalogAccess{}, err
		}
		low := !registry.ExceedsCeiling(server.Sensitivity, registry.SensitivityInternal)
		p = dbgen.CatalogPolicy{
			ServerID: id, Inherited: true, Revision: p.Revision,
			Visible: true, Audience: d.DefaultAudience, Personal: low && d.DefaultAudience != "managed",
			Team: low, Platform: true, UserIds: []uuid.UUID{},
			TeamIds: []uuid.UUID{}, GroupNames: []string{},
		}
	}
	return CatalogAccess{CatalogPolicy: p, Sensitivity: server.Sensitivity}, nil
}

func (s *Service) CatalogAccess(ctx context.Context, a authz.Actor, id uuid.UUID) (CatalogAccess, error) {
	if !a.CanReadPlatform() || a.IsToken() {
		return CatalogAccess{}, errPlatformRead
	}
	return catalogAccess(ctx, s.q, id, false)
}

func validateAudience(ctx context.Context, q *dbgen.Queries, in dbgen.SaveCatalogPolicyParams) error {
	n := len(in.UserIds) + len(in.TeamIds) + len(in.GroupNames)
	if n > 500 || in.UserIds == nil || in.TeamIds == nil || in.GroupNames == nil ||
		(in.Audience != "everyone" && in.Audience != "selected" && in.Audience != "managed") ||
		(in.Audience == "selected") != (n > 0) || (in.Audience == "managed" && in.Personal) {
		return apperr.Invalid("invalid_audience", "Select up to 500 recipients for a selected audience. Managed gateways exclude personal access.")
	}
	seen := map[string]bool{}
	for _, g := range in.GroupNames {
		if g == "" || strings.TrimSpace(g) != g || utf8.RuneCountInString(g) > 255 || seen[g] {
			return apperr.Invalid("invalid_group", "Use unique, non-empty group names up to 255 characters")
		}
		seen[g] = true
	}
	ok, err := q.ValidCatalogAudience(ctx, dbgen.ValidCatalogAudienceParams{UserIds: in.UserIds, TeamIds: in.TeamIds})
	if err != nil {
		return err
	}
	if !ok {
		return apperr.Invalid("invalid_audience", "Choose distinct active users and teams")
	}
	return nil
}

func (s *Service) SaveCatalogAccess(ctx context.Context, a authz.Actor, in dbgen.SaveCatalogPolicyParams, rev int64) (CatalogAccess, error) {
	var out CatalogAccess
	if err := catalogAdmin(a); err != nil {
		return out, err
	}
	err := s.catalogWrite(ctx, a, func(q *dbgen.Queries) error {
		old, err := catalogAccess(ctx, q, in.ServerID, true)
		if err != nil {
			return err
		}
		if old.Revision != rev || old.Sensitivity != in.ApprovedSensitivity {
			return apperr.Stale()
		}
		if in.Inherited {
			in = dbgen.SaveCatalogPolicyParams{
				ServerID: in.ServerID, Inherited: true, Audience: "everyone",
				UserIds: []uuid.UUID{}, TeamIds: []uuid.UUID{}, GroupNames: []string{},
				ApprovedSensitivity: old.Sensitivity,
			}
		}
		if err := validateAudience(ctx, q, in); err != nil {
			return err
		}
		if _, err = q.SaveCatalogPolicy(ctx, in); err != nil {
			return err
		}
		out, err = catalogAccess(ctx, q, in.ServerID, false)
		if err != nil {
			return err
		}
		e := a.Audit("catalog.access", "mcp_server", in.ServerID.String())
		e.Before, e.After = old, out
		return audit.Record(ctx, q, e)
	})
	return out, err
}

func (s *Service) InspectPersonal(ctx context.Context, a authz.Actor, p ListParams) ([]dbgen.InspectPersonalGatewaysRow, error) {
	if err := catalogAdmin(a); err != nil {
		return nil, err
	}
	v := p.query()
	return s.q.InspectPersonalGateways(ctx, dbgen.InspectPersonalGatewaysParams{Search: v.Search, AfterID: v.AfterID, AfterName: v.AfterName, PageSize: v.PageSize})
}

func (s *Service) ModeratePersonal(ctx context.Context, a authz.Actor, id uuid.UUID, rev int64, action, reason string) error {
	if err := catalogAdmin(a); err != nil {
		return err
	}
	reason = strings.TrimSpace(reason)
	if reason == "" || utf8.RuneCountInString(reason) > 500 {
		return apperr.Invalid("reason_required", "Give a reason of up to 500 characters")
	}
	return s.catalogWrite(ctx, a, func(q *dbgen.Queries) error {
		g, err := q.LockGateway(ctx, id)
		if errors.Is(err, pgx.ErrNoRows) || err == nil && g.OwnerKind != OwnerPersonal {
			return errNoGateway
		}
		if err != nil {
			return err
		}
		if g.Revision != rev {
			return apperr.Stale()
		}
		switch action {
		case "delete":
			err = q.DeleteGateway(ctx, id)
		case "suspend", "release":
			var suspension *string
			if action == "suspend" {
				suspension = &reason
			} else if g.SuspensionReason == nil {
				return apperr.Conflict("not_suspended", "This gateway is not suspended")
			}
			err = q.ModeratePersonalGateway(ctx, dbgen.ModeratePersonalGatewayParams{ID: id, Reason: suspension, UpdatedBy: by(a)})
		default:
			return apperr.Invalid("invalid_action", "Choose suspend, release or delete")
		}
		if err != nil {
			return err
		}
		e := a.Audit("gateway."+action, "gateway", id.String())
		e.Before = snapshot(g)
		e.Metadata = map[string]any{"reason": reason, "ownerKind": OwnerPersonal, "ownerId": g.OwnerUserID.UUID}
		return audit.Record(ctx, q, e)
	})
}
