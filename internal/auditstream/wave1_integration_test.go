package auditstream

import (
	"bytes"
	"testing"
	"time"

	"github.com/ncecere/open-mcp-portal/internal/secrets"
	"github.com/ncecere/open-mcp-portal/internal/testutil"
)

func TestFinishAttemptPreservesConsumerRevision(t *testing.T) {
	p, o, id := sinkFixture(t, false)
	exec(t, p, insert)
	drain(t, p)
	exec(t, o, `SELECT omp_audit_ext.set_sinks_enabled(true,'0.15.0')`)

	before := count(t, p, `SELECT consumer_revision FROM omp_audit.retention_floor`)
	tok := sinkBegin(t, p, id, 1, 0, "data", 1, 1)
	exec(t, p, `SELECT omp_audit_ext.finish_attempt($1,$2,'ok',NULL,false)`, id, tok)
	after := count(t, p, `SELECT consumer_revision FROM omp_audit.retention_floor`)
	if after != before {
		t.Fatalf("finish_attempt bumped consumer_revision from %d to %d", before, after)
	}
}

func TestPurgeAuditLogAdvancesPastInterspersedCheckpoints(t *testing.T) {
	p, _ := testutil.NewDB(t)
	cleanAuditFixture(t, p)
	o := testutil.OwnerPool(t, p)
	box, err := secrets.New(bytes.Repeat([]byte{9}, 32))
	if err != nil {
		t.Fatal(err)
	}
	exec(t, o, `SELECT omp_audit_ext.enable_checkpoints('0.15.0')`)
	s := Sealer{Pool: p}

	// Insert 3 old audit entries separated by checkpoints so a batch of 2
	// entries must advance past interspersed checkpoint rows instead of
	// aborting early with < batch_size deleted (#135).
	now := time.Now().Add(time.Hour)
	for i := range 3 {
		exec(t, p, `INSERT INTO public.audit_log(actor_kind,action,target_type,occurred_at) VALUES('system','old.entry','fixture',now()-interval '4000 days')`)
		drain(t, p)
		if err := s.checkpointIfDue(ctx, box, now.Add(time.Duration(i)*time.Hour), 1, time.Minute); err != nil {
			t.Fatal(err)
		}
	}
	deleted := count(t, p, `SELECT public.omp_purge_audit_log(30, 2)`)
	if deleted != 2 {
		t.Fatalf("expected full entry batch of 2 despite checkpoints, got %d", deleted)
	}
}

func TestConsumerBeforeSealHoldsAuditPurge(t *testing.T) {
	p, _ := testutil.NewDB(t)
	cleanAuditFixture(t, p)
	exec(t, p, `SELECT omp_audit.register_consumer('siem','summary',true,gen_random_uuid())`)
	exec(t, p, `INSERT INTO public.audit_log(actor_kind,action,target_type,occurred_at) VALUES('system','old.before.seal','fixture',now()-interval '4000 days')`)
	deleted := count(t, p, `SELECT public.omp_purge_audit_log(30, 100)`)
	if deleted != 0 {
		t.Fatalf("expected 0 deleted when consumer exists before sealing, got %d", deleted)
	}
	if count(t, p, `SELECT count(*) FROM public.audit_log WHERE action='old.before.seal'`) != 1 {
		t.Fatal("row was unexpectedly purged")
	}
}
