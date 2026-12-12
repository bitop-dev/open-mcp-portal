-- name: GetCatalogSettings :one
SELECT * FROM catalog_settings WHERE id=1;

-- name: SaveCatalogSettings :one
UPDATE catalog_settings SET creation_enabled = @creation_enabled, per_user_limit = @per_user_limit,
 personal_ceiling = @personal_ceiling, default_audience = @default_audience, namespace = @namespace,
 revision=revision+1 WHERE id=1 AND revision = @revision RETURNING *;

-- name: CountPersonalGateways :one
SELECT count(*) FROM gateways WHERE owner_user_id=$1;

-- name: GetCatalogPolicy :one
SELECT * FROM catalog_policies WHERE server_id=$1;

-- name: SaveCatalogPolicy :one
INSERT INTO catalog_policies(revision,inherited,server_id,visible,audience,user_ids,team_ids,group_names,personal,team,platform,approved_sensitivity)
VALUES (2,@inherited,@server_id,@visible,@audience,@user_ids,@team_ids,@group_names,@personal,@team,@platform,@approved_sensitivity)
ON CONFLICT (server_id) DO UPDATE SET inherited=excluded.inherited,visible=excluded.visible, audience=excluded.audience,
 user_ids=excluded.user_ids, team_ids=excluded.team_ids, group_names=excluded.group_names,
 personal=excluded.personal,team=excluded.team,platform=excluded.platform,
 approved_sensitivity=excluded.approved_sensitivity, revision=catalog_policies.revision+1 RETURNING *;

-- name: ValidCatalogAudience :one
SELECT ((SELECT count(*) FROM users WHERE id=ANY(@user_ids::uuid[]) AND status='active')=cardinality(@user_ids::uuid[])
 AND (SELECT count(*) FROM teams WHERE id=ANY(@team_ids::uuid[]) AND status='active')=cardinality(@team_ids::uuid[]))::boolean AS valid;

-- name: InspectPersonalGateways :many
SELECT sqlc.embed(g), u.email::text AS owner_email,
 ARRAY(SELECT s.slug || '__' || c.name FROM gateway_capabilities gc JOIN mcp_capabilities c ON c.id=gc.capability_id
 JOIN mcp_servers s ON s.id=c.server_id WHERE gc.gateway_id=g.id ORDER BY s.slug,c.name)::text[] AS selections
FROM gateways g JOIN users u ON u.id=g.owner_user_id
WHERE g.owner_kind='personal'
 AND (sqlc.narg(after_name)::text IS NULL OR (g.name,g.id)>(sqlc.narg(after_name),sqlc.narg(after_id)::uuid))
 AND (sqlc.narg(search)::text IS NULL OR g.name ILIKE '%' || sqlc.narg(search) || '%'
 OR g.slug ILIKE '%' || sqlc.narg(search) || '%' OR u.email::text ILIKE '%' || sqlc.narg(search) || '%')
ORDER BY g.name,g.id LIMIT @page_size;

-- name: ModeratePersonalGateway :exec
UPDATE gateways SET enabled=false,suspension_reason=sqlc.narg(reason)::text,revision=revision+1,updated_by = @updated_by,updated_at=now()
WHERE id = @id AND owner_kind='personal';

-- name: PersonalGatewayAllowance :one
SELECT d.creation_enabled,d.per_user_limit,d.personal_ceiling,
 (SELECT count(*) FROM gateways g WHERE g.owner_user_id = @owner_user_id)::bigint AS used
FROM catalog_settings d WHERE d.id=1;

-- name: CatalogPersonalEligibility :one
SELECT public.catalog_allowed(s.id,s.sensitivity,true,'personal',@viewer::uuid,NULL,true)::boolean AS eligible
FROM mcp_servers s WHERE s.id = @server_id AND s.publish_state='published' AND s.enabled
 AND NOT EXISTS(SELECT 1 FROM catalog_policies p WHERE p.server_id=s.id AND NOT p.inherited AND NOT p.visible);
