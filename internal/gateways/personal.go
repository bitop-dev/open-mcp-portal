package gateways

import (
	"context"
	"errors"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/ncecere/open-mcp-portal/internal/apperr"
	"github.com/ncecere/open-mcp-portal/internal/authz"
	"github.com/ncecere/open-mcp-portal/internal/registry"
	"github.com/ncecere/open-mcp-portal/internal/store"
	"github.com/ncecere/open-mcp-portal/internal/store/dbgen"
)

func personalOwner(g dbgen.Gateway, user uuid.UUID) bool {
	return g.OwnerKind == OwnerPersonal && user != uuid.Nil && g.OwnerUserID.Valid && g.OwnerUserID.UUID == user
}

func personalGateway(ctx context.Context, q *dbgen.Queries, a authz.Actor, id uuid.UUID, lock bool) (dbgen.Gateway, error) {
	if err := accessBrowser(a); err != nil {
		return dbgen.Gateway{}, err
	}
	var g dbgen.Gateway
	var err error
	if lock {
		g, err = q.LockPersonalGateway(ctx, dbgen.LockPersonalGatewayParams{ID: id, OwnerUserID: by(a)})
	} else {
		g, err = q.GetPersonalGateway(ctx, dbgen.GetPersonalGatewayParams{ID: id, OwnerUserID: by(a)})
	}
	if errors.Is(err, pgx.ErrNoRows) {
		return dbgen.Gateway{}, errNoGateway
	}
	if err != nil {
		return dbgen.Gateway{}, err
	}
	if !personalOwner(g, a.UserID) {
		return dbgen.Gateway{}, errNoGateway
	}
	return g, nil
}

// PersonalAllowance reports unfiltered quota use even on a search page.
func (s *Service) PersonalAllowance(ctx context.Context, a authz.Actor) (dbgen.PersonalGatewayAllowanceRow, error) {
	if err := accessBrowser(a); err != nil {
		return dbgen.PersonalGatewayAllowanceRow{}, err
	}
	return s.q.PersonalGatewayAllowance(ctx, by(a))
}

// ListPersonal includes disabled gateways so the owner can manage them.
func (s *Service) ListPersonal(ctx context.Context, a authz.Actor, p ListParams) ([]View, error) {
	if err := accessBrowser(a); err != nil {
		return nil, err
	}
	arg := p.query()
	arg.OwnerUserID = by(a)
	rows, err := s.q.ListGateways(ctx, arg)
	if err != nil {
		return nil, err
	}
	return views(ctx, s.q, rows)
}

func (s *Service) GetPersonal(ctx context.Context, a authz.Actor, id uuid.UUID) (View, error) {
	g, err := personalGateway(ctx, s.q, a, id, false)
	if err != nil {
		return View{}, err
	}
	rows, err := views(ctx, s.q, []dbgen.ListGatewaysRow{{Gateway: g}})
	if err != nil {
		return View{}, err
	}
	return rows[0], nil
}

var errPersonalCeiling = apperr.Invalid("personal_gateway_ceiling", "Choose a sensitivity within the platform limit")

var errPersonalSettings = apperr.Invalid("personal_gateway_settings", "Personal gateways inherit rate limits and cannot enable payload capture")

func (s *Service) CreatePersonal(ctx context.Context, a authz.Actor, in CreateInput) (View, error) {
	if err := accessBrowser(a); err != nil {
		return View{}, err
	}
	if in.CapturePayloads || in.RateLimit != nil {
		return View{}, errPersonalSettings
	}
	var id uuid.UUID
	err := store.InTx(ctx, s.pool, func(q *dbgen.Queries, _ pgx.Tx) error {
		// Serialize the count and insert per owner, including disabled endpoints.
		u, err := q.GetUserForUpdate(ctx, a.UserID)
		if err != nil {
			return err
		}
		if u.Status != "active" {
			return apperr.Forbidden("This account is suspended")
		}
		if a.RequestEpoch <= 0 || u.RequestEpoch != a.RequestEpoch {
			return apperr.Conflict("request_authority_changed", "Your access changed. Start a new request.")
		}
		settings, err := q.GetCatalogSettings(ctx)
		if err != nil {
			return err
		}
		if !settings.CreationEnabled {
			return apperr.Forbidden("Personal gateway creation is disabled")
		}
		n, err := q.CountPersonalGateways(ctx, by(a))
		if err != nil {
			return err
		}
		if n >= int64(settings.PerUserLimit) {
			return apperr.Conflict("personal_gateway_limit", "Delete a personal gateway before creating another. Disabled gateways count toward your limit.")
		}
		if in.MaxSensitivity == nil {
			in.MaxSensitivity = &settings.PersonalCeiling
		}
		if registry.ExceedsCeiling(*in.MaxSensitivity, settings.PersonalCeiling) {
			return errPersonalCeiling
		}
		in.personalNamespace = settings.Namespace
		id, err = s.create(ctx, q, a, OwnerPersonal, uuid.NullUUID{}, in)
		return err
	})
	if err != nil {
		return View{}, err
	}
	return s.GetPersonal(ctx, a, id)
}

func (s *Service) UpdatePersonal(ctx context.Context, a authz.Actor, id uuid.UUID, in UpdateInput, revision int64) (View, error) {
	err := store.InTx(ctx, s.pool, func(q *dbgen.Queries, _ pgx.Tx) error {
		g, err := personalGateway(ctx, q, a, id, true)
		if err != nil {
			return err
		}
		if (in.CapturePayloads != nil && *in.CapturePayloads) || in.RateLimit != nil {
			return errPersonalSettings
		}
		if g.SuspensionReason != nil && in.Enabled != nil && *in.Enabled {
			return apperr.Forbidden("A platform administrator has suspended this gateway")
		}
		if in.MaxSensitivity != nil && *in.MaxSensitivity != g.MaxSensitivity {
			settings, err := q.GetCatalogSettings(ctx)
			if err != nil {
				return err
			}
			if registry.ExceedsCeiling(*in.MaxSensitivity, settings.PersonalCeiling) {
				return errPersonalCeiling
			}
		}
		return s.update(ctx, q, a, g, in, revision)
	})
	if err != nil {
		return View{}, err
	}
	return s.GetPersonal(ctx, a, id)
}

func (s *Service) DeletePersonal(ctx context.Context, a authz.Actor, id uuid.UUID) error {
	return store.InTx(ctx, s.pool, func(q *dbgen.Queries, _ pgx.Tx) error {
		g, err := personalGateway(ctx, q, a, id, true)
		if err != nil {
			return err
		}
		if g.SuspensionReason != nil {
			return apperr.Forbidden("A platform administrator must lift the suspension before you can delete this gateway")
		}
		return remove(ctx, q, a, g)
	})
}

func (s *Service) PersonalOptions(ctx context.Context, a authz.Actor, p OptionParams) ([]Option, error) {
	if err := accessBrowser(a); err != nil {
		return nil, err
	}
	if err := checkKind(p.Kind); err != nil {
		return nil, err
	}
	// No team context, even for owners of the publishing team.
	return options(ctx, s.q, uuid.Nil, by(a), p, nil)
}

func (s *Service) PersonalSelection(ctx context.Context, a authz.Actor, id uuid.UUID) (Selection, error) {
	g, err := personalGateway(ctx, s.q, a, id, false)
	if err != nil {
		return Selection{}, err
	}
	items, err := selection(ctx, s.q, g)
	return Selection{Revision: g.Revision, Items: items}, err
}

func (s *Service) SetPersonalSelection(ctx context.Context, a authz.Actor, id uuid.UUID, items []SelectionInput, revision int64) (Selection, error) {
	var out Selection
	err := store.InTx(ctx, s.pool, func(q *dbgen.Queries, _ pgx.Tx) error {
		g, err := personalGateway(ctx, q, a, id, true)
		if err != nil {
			return err
		}
		out, err = setSelection(ctx, q, a, g, items, revision)
		return err
	})
	return out, err
}

// managedGateway excludes private records from shared management and access requests.
func managedGateway(ctx context.Context, q *dbgen.Queries, id uuid.UUID, lock bool) (dbgen.Gateway, error) {
	g, err := getGateway(ctx, q, id, lock)
	if err == nil && g.OwnerKind == OwnerPersonal {
		return dbgen.Gateway{}, errNoGateway
	}
	return g, err
}

// personalSelections loads selections and provider requirements once per batch.
// Apply each gateway's own ceiling and curation, including on repeated tools.
func (s *Service) personalSelections(ctx context.Context, user uuid.UUID, batch []dbgen.ListGatewaysForUserRow) (map[uuid.UUID][]Selected, error) {
	var ids []uuid.UUID
	byID := make(map[uuid.UUID]dbgen.Gateway)
	for _, r := range batch {
		if personalOwner(r.Gateway, user) {
			ids = append(ids, r.Gateway.ID)
			byID[r.Gateway.ID] = r.Gateway
		}
	}
	if len(ids) == 0 {
		return nil, nil
	}
	rows, err := s.q.ListGatewaySelection(ctx, dbgen.ListGatewaySelectionParams{GatewayIds: ids, Viewer: uuid.NullUUID{UUID: user, Valid: true}})
	if err != nil {
		return nil, err
	}
	var ps registry.Providers
	if needsProviders(rows) {
		ps, err = registry.LoadProviders(ctx, s.q)
		if err != nil {
			return nil, err
		}
	}
	out := make(map[uuid.UUID][]Selected, len(ids))
	for len(rows) > 0 {
		id := rows[0].GatewayCapability.GatewayID
		end := 1
		for end < len(rows) && rows[end].GatewayCapability.GatewayID == id {
			end++
		}
		out[id] = selectedWithProviders(byID[id], false, rows[:end], ps)
		rows = rows[end:]
	}
	return out, nil
}
