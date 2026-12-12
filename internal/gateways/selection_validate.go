package gateways

import (
	"context"
	"strings"

	"github.com/google/uuid"
	"github.com/ncecere/open-mcp-portal/internal/apperr"
	"github.com/ncecere/open-mcp-portal/internal/authz"
	"github.com/ncecere/open-mcp-portal/internal/store/dbgen"
	"github.com/ncecere/open-mcp-portal/internal/upstream"
)

func validateSelectionItems(g dbgen.Gateway, items []SelectionInput, current map[uuid.UUID]Selected) ([]uuid.UUID, error) {
	seen := make(map[uuid.UUID]bool, len(items))
	var added []uuid.UUID
	for _, it := range items {
		if seen[it.CapabilityID] {
			return nil, apperr.Invalid("duplicate_capability", "Each capability can be selected once")
		}
		seen[it.CapabilityID] = true
		if it.MinRole != nil {
			if g.OwnerKind != OwnerTeam {
				return nil, unprocessable("min_role_not_allowed", "Only team gateways have a minimum team role",
					map[string]any{"capabilityIds": []uuid.UUID{it.CapabilityID}})
			}
			if !authz.ValidTeamRole(*it.MinRole) {
				return nil, apperr.Invalid("invalid_role", "minRole must be owner, admin, editor or member")
			}
		}
		if _, ok := current[it.CapabilityID]; !ok {
			added = append(added, it.CapabilityID)
		}
	}
	return added, nil
}

func resolveAddedSelection(ctx context.Context, q *dbgen.Queries, g dbgen.Gateway, added []uuid.UUID, names, kinds map[uuid.UUID]string) error {
	offered, err := options(ctx, q, teamOf(g), g.OwnerUserID, OptionParams{}, added)
	if err != nil {
		return err
	}
	ok := make(map[uuid.UUID]bool, len(offered))
	for _, o := range offered {
		ok[o.ID], names[o.ID], kinds[o.ID] = true, o.ExposedName, o.Kind
	}
	var refused []uuid.UUID
	for _, id := range added {
		if !ok[id] {
			refused = append(refused, id)
		}
	}
	if len(refused) > 0 {
		return notSelectable(ctx, q, refused)
	}
	return nil
}

func checkExposedClashes(items []SelectionInput, names, kinds map[uuid.UUID]string) ([]uuid.UUID, error) {
	exposed := make(map[string]string, len(items))
	keep := make([]uuid.UUID, 0, len(items))
	for _, it := range items {
		n := strings.ToLower(names[it.CapabilityID])
		if previous, clash := exposed[n]; clash {
			if previous == upstream.KindTool && kinds[it.CapabilityID] == upstream.KindTool {
				return nil, apperr.Conflict("name_taken", "Two selected tools expose the same name")
			}
			return nil, unprocessable("name_clash", "Two selected capabilities expose the same name or URI", map[string]any{"exposedName": names[it.CapabilityID]})
		}
		exposed[n] = kinds[it.CapabilityID]
		keep = append(keep, it.CapabilityID)
	}
	return keep, nil
}
