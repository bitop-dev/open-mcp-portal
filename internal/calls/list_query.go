package calls

import (
	"context"
	"fmt"
	"strings"

	"github.com/ncecere/open-mcp-portal/internal/store/dbgen"
)

const listCallsSelectPrefix = `
SELECT c.id, c.occurred_at, c.request_id, c.method, c.exposed_name, c.gateway_id, c.server_id,
       c.principal_kind, c.user_id, c.client_name, c.outcome, c.error_class, c.latency_ms,
       c.request_bytes, c.response_bytes, c.service_account_id, c.oauth_client_name, c.provider_slug, c.identity_sent,
       c.agent_id, c.agent_name, c.via_platform_id, c.via_platform_name, c.person_present, c.trace_id, c.tool_class,
       (g.id IS NOT NULL)::bool AS gateway_exists,
       (g.owner_user_id IS NOT NULL)::bool AS gateway_personal,
       COALESCE(g.slug, c.gateway_slug)::text AS gateway_slug, COALESCE(g.name, c.gateway_name)::text AS gateway_name,
       (s.id IS NOT NULL)::bool AS server_exists,
       COALESCE(s.slug, c.server_slug, '')::text AS server_slug, COALESCE(s.name, c.server_name, '')::text AS server_name,
       COALESCE(u.email::text, '')::text AS user_email,
       (CASE WHEN c.principal_kind = 'service_account' THEN COALESCE(sa.name, c.service_account_name, '')
             ELSE COALESCE(u.display_name, '') END)::text AS user_display_name,
       COALESCE(u.display_name, '')::text AS person_display_name,
       COALESCE(k.name, sk.name, c.key_name, '')::text AS api_key_name,
       COALESCE(st.slug, '')::text AS service_account_team_slug,
       (sa.id IS NOT NULL)::bool AS service_account_exists,
       (COALESCE(c.oauth_client_kind, og.client_kind, '') = 'metadata')::bool AS oauth_client_verified,
       c.gateway_team_id, c.server_team_id,
       COALESCE(p.by_gateway, false)::bool AS payload_by_gateway, COALESCE(p.by_server, false)::bool AS payload_by_server
FROM (
    SELECT c.*
    FROM mcp_calls c`

const listCallsSelectSuffix = `
    ORDER BY c.id DESC
    LIMIT $%d
) c
LEFT JOIN mcp_call_payloads p ON p.call_id = c.id
LEFT JOIN gateways g ON g.id = c.gateway_id
LEFT JOIN mcp_servers s ON s.id = c.server_id
LEFT JOIN users u ON u.id = c.user_id
LEFT JOIN api_keys k ON k.id = c.api_key_id AND c.principal_kind = 'api_key'
LEFT JOIN service_account_keys sk ON sk.id = c.api_key_id AND c.principal_kind = 'service_account'
LEFT JOIN service_accounts sa ON sa.id = c.service_account_id
LEFT JOIN teams st ON st.id = c.service_account_team_id
LEFT JOIN oauth_grants og ON og.id = c.oauth_grant_id AND c.principal_kind = 'oauth' AND c.oauth_client_kind IS NULL
ORDER BY c.id DESC`

// listCalls builds a query with only the active WHERE predicates so PostgreSQL
// can pick partial/filtered indexes (e.g. mcp_calls_outcome_idx WHERE outcome <> 'ok',
// mcp_calls_pkey for call_id, gateway/team indexes) without generic-plan degradation (#137).
func (s *Service) listCalls(ctx context.Context, p dbgen.ListMCPCallsParams) ([]dbgen.ListMCPCallsRow, error) {
	var conds []string
	var args []any
	add := func(v any) int {
		args = append(args, v)
		return len(args)
	}
	if p.TeamID.Valid {
		n := add(p.TeamID.UUID)
		conds = append(conds, fmt.Sprintf("(c.gateway_team_id = $%d OR c.server_team_id = $%d OR c.service_account_team_id = $%d)", n, n, n))
	}
	if p.GatewayID.Valid {
		conds = append(conds, fmt.Sprintf("c.gateway_id = $%d", add(p.GatewayID.UUID)))
	}
	if p.ServerID.Valid {
		conds = append(conds, fmt.Sprintf("c.server_id = $%d", add(p.ServerID.UUID)))
	}
	if p.UserID.Valid {
		conds = append(conds, fmt.Sprintf("c.user_id = $%d", add(p.UserID.UUID)))
	}
	if p.ServiceAccountID.Valid {
		conds = append(conds, fmt.Sprintf("c.service_account_id = $%d", add(p.ServiceAccountID.UUID)))
	}
	if p.Outcome != nil {
		n := add(*p.Outcome)
		if *p.Outcome != OutcomeOK {
			conds = append(conds, fmt.Sprintf("c.outcome <> 'ok' AND c.outcome = $%d", n))
		} else {
			conds = append(conds, fmt.Sprintf("c.outcome = $%d", n))
		}
	}
	if p.IdentitySent.Valid {
		conds = append(conds, fmt.Sprintf("c.identity_sent = $%d", add(p.IdentitySent.Bool)))
	}
	if p.OccurredFrom != nil {
		conds = append(conds, fmt.Sprintf("c.occurred_at >= $%d", add(*p.OccurredFrom)))
	}
	if p.OccurredTo != nil {
		conds = append(conds, fmt.Sprintf("c.occurred_at < $%d", add(*p.OccurredTo)))
	}
	if p.BeforeID != nil {
		conds = append(conds, fmt.Sprintf("c.id < $%d", add(*p.BeforeID)))
	}
	if p.CallID != nil {
		conds = append(conds, fmt.Sprintf("c.id = $%d", add(*p.CallID)))
	}
	var b strings.Builder
	b.WriteString(listCallsSelectPrefix)
	if len(conds) > 0 {
		b.WriteString("\n    WHERE ")
		b.WriteString(strings.Join(conds, " AND "))
	}
	limitPos := add(p.PageSize)
	b.WriteString(fmt.Sprintf(listCallsSelectSuffix, limitPos))
	rows, err := s.pool.Query(ctx, b.String(), args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []dbgen.ListMCPCallsRow{}
	for rows.Next() {
		var i dbgen.ListMCPCallsRow
		if err := rows.Scan(
			&i.ID, &i.OccurredAt, &i.RequestID, &i.Method, &i.ExposedName, &i.GatewayID, &i.ServerID,
			&i.PrincipalKind, &i.UserID, &i.ClientName, &i.Outcome, &i.ErrorClass, &i.LatencyMs,
			&i.RequestBytes, &i.ResponseBytes, &i.ServiceAccountID, &i.OauthClientName, &i.ProviderSlug, &i.IdentitySent,
			&i.AgentID, &i.AgentName, &i.ViaPlatformID, &i.ViaPlatformName, &i.PersonPresent, &i.TraceID, &i.ToolClass,
			&i.GatewayExists, &i.GatewayPersonal, &i.GatewaySlug, &i.GatewayName, &i.ServerExists, &i.ServerSlug, &i.ServerName,
			&i.UserEmail, &i.UserDisplayName, &i.PersonDisplayName, &i.ApiKeyName, &i.ServiceAccountTeamSlug,
			&i.ServiceAccountExists, &i.OauthClientVerified, &i.GatewayTeamID, &i.ServerTeamID,
			&i.PayloadByGateway, &i.PayloadByServer,
		); err != nil {
			return nil, err
		}
		items = append(items, i)
	}
	return items, rows.Err()
}
