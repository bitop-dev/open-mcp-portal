-- +goose Up
CREATE TABLE catalog_settings (
    id smallint PRIMARY KEY DEFAULT 1 CHECK (id=1),
    creation_enabled boolean NOT NULL DEFAULT true,
    per_user_limit integer NOT NULL DEFAULT 10 CHECK (per_user_limit BETWEEN 1 AND 1000),
    personal_ceiling text NOT NULL DEFAULT 'restricted' CHECK (personal_ceiling IN ('public','internal','confidential','restricted')),
    default_audience text NOT NULL DEFAULT 'everyone' CHECK (default_audience IN ('everyone','managed')),
    namespace text NOT NULL DEFAULT 'p' CHECK (namespace ~ '^[a-z][a-z0-9]{0,15}$'),
    revision bigint NOT NULL DEFAULT 1
);
INSERT INTO catalog_settings DEFAULT VALUES;

CREATE TABLE catalog_policies (
    server_id uuid PRIMARY KEY REFERENCES mcp_servers(id) ON DELETE CASCADE,
    visible boolean NOT NULL,
    inherited boolean NOT NULL DEFAULT false,
    audience text NOT NULL CHECK (audience IN ('everyone','selected','managed')),
    user_ids uuid[] NOT NULL,
    team_ids uuid[] NOT NULL,
    group_names text[] NOT NULL,
    personal boolean NOT NULL,
    team boolean NOT NULL,
    platform boolean NOT NULL,
    approved_sensitivity text NOT NULL,
    revision bigint NOT NULL DEFAULT 1,
    CHECK (audience <> 'managed' OR NOT personal)
);

ALTER TABLE gateways ADD COLUMN suspension_reason text,
    ADD CONSTRAINT personal_suspension CHECK (suspension_reason IS NULL OR
        (owner_kind='personal' AND NOT enabled AND length(suspension_reason) BETWEEN 1 AND 500)),
    DROP CONSTRAINT gateways_slug_check,
    ADD CONSTRAINT gateways_slug_check CHECK (
        slug ~ '^[a-z0-9](?:[a-z0-9-]{0,46}[a-z0-9])?$' OR
        (owner_kind='personal' AND slug ~ '^[a-z][a-z0-9]{0,15}/[0-9a-f]{32}/[a-z0-9](?:[a-z0-9-]{0,46}[a-z0-9])?$'));
CREATE UNIQUE INDEX personal_local_slug ON gateways(owner_user_id, reverse(split_part(reverse(slug),'/',1)))
    WHERE owner_kind='personal';

-- Shared gateway management has no runtime principal. Personal selections
-- always pass the owner. At call time use live membership and SSO groups.
-- +goose StatementBegin
CREATE FUNCTION public.catalog_allowed(sid uuid, label text, published boolean, kind text, person uuid, service_team uuid, managing boolean)
RETURNS boolean LANGUAGE sql STABLE SET search_path = pg_catalog, pg_temp AS $$
 SELECT COALESCE((
 SELECT
    (kind <> 'personal' OR (
       COALESCE(p.audience,d.default_audience) <> 'managed'
       AND array_position(ARRAY['public','internal','confidential','restricted'], label)
           <= array_position(ARRAY['public','internal','confidential','restricted'], d.personal_ceiling)))
    AND CASE WHEN p.server_id IS NULL THEN kind='platform' OR (kind='team' AND NOT published) OR label IN ('public','internal')
             ELSE CASE kind WHEN 'personal' THEN p.personal WHEN 'team' THEN p.team WHEN 'platform' THEN p.platform ELSE false END
                  AND array_position(ARRAY['public','internal','confidential','restricted'], label)
                      <= array_position(ARRAY['public','internal','confidential','restricted'], p.approved_sensitivity)
        END
    AND (p.audience IS DISTINCT FROM 'selected' OR (managing AND kind='platform')
        OR (service_team = ANY(p.team_ids) AND EXISTS(SELECT FROM public.teams t WHERE t.id=service_team AND t.status='active'))
        -- Team managers can configure a selection for an eligible member.
        -- Calls never take this branch and always check the actual caller.
        OR EXISTS(SELECT FROM public.users u WHERE u.status='active'
             AND (u.id=person OR (managing AND kind='team' AND EXISTS(
                  SELECT FROM public.team_members recipient WHERE recipient.team_id=service_team AND recipient.user_id=u.id)))
             AND (u.id=ANY(p.user_ids) OR u.groups && p.group_names OR EXISTS(
                 SELECT FROM public.team_members m JOIN public.teams t ON t.id=m.team_id
                 WHERE m.user_id=u.id AND t.status='active' AND m.team_id=ANY(p.team_ids)))))
 FROM public.catalog_settings d LEFT JOIN public.catalog_policies p ON p.server_id=sid AND NOT p.inherited WHERE d.id=1
 ),false)
$$;
-- +goose StatementEnd

CREATE TRIGGER approval_authority_changed AFTER INSERT OR UPDATE OR DELETE ON catalog_settings
 FOR EACH ROW EXECUTE FUNCTION omp_private.approval_authority_changed('default_audience','personal_ceiling');
CREATE TRIGGER approval_authority_changed AFTER INSERT OR UPDATE OR DELETE ON catalog_policies
 FOR EACH ROW EXECUTE FUNCTION omp_private.approval_authority_changed('server_id','inherited','visible','audience','user_ids','team_ids','group_names','personal','team','platform','approved_sensitivity');
-- Extend the existing NOWAIT approval fence to the two new authority tables.
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION omp_private.omp_lock_approval_context(exclusive boolean) RETURNS bigint
LANGUAGE plpgsql SECURITY DEFINER SET search_path = pg_catalog, pg_temp AS $$
DECLARE current_epoch bigint; event_count bigint; event_sum numeric;
BEGIN
    IF exclusive IS NULL THEN RAISE EXCEPTION 'lock mode is required' USING ERRCODE = '22023'; END IF;
    LOCK TABLE
        omp_private.approval_context_events,
        public.api_key_gateways,
        public.api_keys,
        public.approval_rule_approvers,
        public.approval_rules,
        public.auth_provider_servers,
        public.auth_provider_teams,
        public.auth_providers,
        public.capture_settings,
        public.catalog_policies,
        public.catalog_settings,
        public.gateway_capabilities,
        public.gateway_grants,
        public.gateways,
        public.mcp_capabilities,
        public.mcp_server_credentials,
        public.mcp_server_endpoints,
        public.mcp_server_machine_oauth,
        public.mcp_server_tls,
        public.mcp_servers,
        public.oauth_grants,
        public.oauth_tokens,
        public.person_secrets,
        public.provider_connections,
        public.provider_server_grants,
        public.service_account_key_gateways,
        public.service_account_keys,
        public.service_accounts,
        public.service_connection_accounts,
        public.service_connection_server_grants,
        public.service_connections,
        public.team_members,
        public.teams,
        public.users
    IN EXCLUSIVE MODE NOWAIT;
    SELECT count(*), coalesce(sum(event_id), 0) INTO event_count, event_sum FROM omp_private.approval_context_events;
    IF event_count > 1000 THEN
        UPDATE omp_private.approval_context SET epoch = (epoch::numeric + event_sum)::bigint WHERE id = 1;
        IF NOT FOUND THEN RAISE EXCEPTION 'approval context singleton missing'; END IF;
        DELETE FROM omp_private.approval_context_events;
    END IF;
    current_epoch := omp_private.omp_current_approval_context();
    RETURN current_epoch;
END
$$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION omp_private.omp_lock_approval_context(boolean) FROM PUBLIC;
INSERT INTO omp_private.approval_context_events DEFAULT VALUES;
