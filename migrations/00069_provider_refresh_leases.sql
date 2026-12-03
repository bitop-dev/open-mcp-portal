-- +goose Up
-- #107: short-lived refresh lease columns so provider token refreshes release
-- the PostgreSQL connection and row lock during the up-to-10s outbound HTTP
-- call to the identity provider. Expand-only: v0.15.3 replicas ignore these
-- nullable columns.
ALTER TABLE provider_connections
    ADD COLUMN IF NOT EXISTS refresh_lease_token uuid,
    ADD COLUMN IF NOT EXISTS refresh_lease_until timestamptz;

ALTER TABLE service_connections
    ADD COLUMN IF NOT EXISTS refresh_lease_token uuid,
    ADD COLUMN IF NOT EXISTS refresh_lease_until timestamptz;

-- +goose Down
ALTER TABLE service_connections
    DROP COLUMN IF EXISTS refresh_lease_until,
    DROP COLUMN IF EXISTS refresh_lease_token;

ALTER TABLE provider_connections
    DROP COLUMN IF EXISTS refresh_lease_until,
    DROP COLUMN IF EXISTS refresh_lease_token;
