-- +goose Up
-- Audit attribution and ownership are separate. Neither prior kind changes.
ALTER TABLE gateways
    ADD COLUMN owner_user_id uuid REFERENCES users(id) ON DELETE CASCADE,
    DROP CONSTRAINT gateways_owner_kind_check,
    ADD CONSTRAINT gateways_owner_kind_check CHECK (owner_kind IN ('team', 'platform', 'personal')),
    ADD CONSTRAINT gateways_personal_owner CHECK ((owner_kind = 'personal') = (owner_user_id IS NOT NULL));

CREATE INDEX gateways_personal_idx ON gateways (owner_user_id, name, id) WHERE owner_user_id IS NOT NULL;

-- Personal ownership is an authority input even if the revision stays fixed.
DROP TRIGGER approval_authority_changed ON public.gateways;
CREATE TRIGGER approval_authority_changed AFTER INSERT OR UPDATE OR DELETE ON public.gateways
    FOR EACH ROW EXECUTE FUNCTION omp_private.approval_authority_changed(
        'id','slug','owner_kind','team_id','owner_user_id','enabled','revision','max_sensitivity');
