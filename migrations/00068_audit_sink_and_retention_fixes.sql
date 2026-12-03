-- +goose Up
-- Wave 1 audit-sink and retention fixes:
-- 1. omp_audit_ext.finish_attempt no longer bumps omp_audit.retention_floor.consumer_revision
--    on every sink delivery attempt (#134), so background deliveries do not break
--    If-Match concurrency on /v1/admin/settings/audit-consumers. Lock order
--    (retention_floor -> sinks) and sink_holds bookkeeping are unchanged.
-- 2. public.omp_purge_audit_log orders the age-only unsealed branch by
--    (occurred_at, id) to avoid generic-plan primary-key scans (#117), loops over
--    interspersed checkpoint/epoch rows so a batch does not abort early (#135),
--    and updates retention_floor.purged_seq once per call instead of once per row.
-- Both restatements keep exact signatures, owners, SECURITY DEFINER, grants and settings.

-- +goose StatementBegin
CREATE OR REPLACE FUNCTION omp_audit_ext.finish_attempt(p_id uuid,p_token uuid,p_outcome text,p_error_class text,p_notify_intent boolean) RETURNS omp_audit_ext.sinks
LANGUAGE plpgsql SECURITY DEFINER SET search_path = pg_catalog, pg_temp SET TimeZone = 'UTC' AS $$
DECLARE f omp_audit.retention_floor%ROWTYPE; s omp_audit_ext.sinks%ROWTYPE; hold boolean:=false;
BEGIN
 SELECT * INTO STRICT f FROM omp_audit.retention_floor WHERE singleton FOR UPDATE;
 SELECT * INTO STRICT s FROM omp_audit_ext.sinks WHERE id=p_id FOR UPDATE;
 IF NOT (SELECT enabled FROM omp_audit_ext.sink_settings WHERE singleton) THEN RAISE EXCEPTION 'sinks disabled'; END IF;
 IF p_token IS NULL OR s.inflight_token IS DISTINCT FROM p_token OR s.inflight_revision IS DISTINCT FROM s.revision THEN RAISE EXCEPTION 'stale sink token' USING ERRCODE='40001'; END IF;
 IF p_outcome IS NULL OR p_outcome NOT IN ('ok','held','failed') OR p_notify_intent IS NULL THEN RAISE EXCEPTION 'invalid outcome'; END IF;
 IF (s.inflight_kind='data' AND (s.inflight_first<>s.cursor_seq+1 OR s.gap_first IS NOT NULL))
 OR (s.inflight_kind='gap' AND (s.inflight_first IS DISTINCT FROM s.gap_first OR s.inflight_last IS DISTINCT FROM s.gap_last)) THEN RAISE EXCEPTION 'attempt endpoints changed'; END IF;
 IF s.inflight_kind='data' AND s.inflight_first=s.inflight_last AND s.required AND s.profile='full' THEN
  hold:=EXISTS(SELECT 1 FROM omp_audit.chain WHERE seq=s.inflight_first AND kind='entry' AND flags&2<>0);
 END IF;
 IF p_outcome='held' AND NOT hold THEN RAISE EXCEPTION 'invalid oversized hold'; END IF;
 IF p_outcome='ok' AND s.inflight_kind='data' AND s.required AND s.profile='full' AND EXISTS(SELECT 1 FROM omp_audit.chain WHERE seq BETWEEN s.inflight_first AND s.inflight_last AND flags&2<>0) THEN RAISE EXCEPTION 'oversized acknowledgement required'; END IF;
 IF p_outcome='failed' THEN
  IF p_error_class IS NULL OR p_error_class NOT IN ('dns','connect','tls','timeout','http_3xx','http_4xx','http_5xx','too_large','policy_denied','integrity') THEN RAISE EXCEPTION 'invalid error class'; END IF;
  IF p_notify_intent IS DISTINCT FROM (s.consecutive_failures>=2 AND NOT s.streak_notified) THEN RAISE EXCEPTION 'failure notification intent mismatch'; END IF;
  IF hold THEN
   INSERT INTO omp_audit_ext.sink_holds(sink_id,held_seq,sink_revision,failed_at,failure_class) VALUES(p_id,s.inflight_first,s.revision,clock_timestamp(),p_error_class)
   ON CONFLICT (sink_id) DO UPDATE SET held_seq=EXCLUDED.held_seq,sink_revision=EXCLUDED.sink_revision,delivered_at=NULL,failed_at=EXCLUDED.failed_at,failure_class=EXCLUDED.failure_class;
  END IF;
  UPDATE omp_audit_ext.sinks SET consecutive_failures=consecutive_failures+1,last_error_class=p_error_class,
   streak_id=coalesce(streak_id,gen_random_uuid()),streak_notified=streak_notified OR p_notify_intent,
   next_attempt_at=clock_timestamp()+make_interval(secs=>least(300,power(2,least(s.consecutive_failures,9)))::double precision),inflight_token=NULL WHERE id=p_id RETURNING * INTO s;
 ELSE
  IF p_error_class IS NOT NULL OR p_notify_intent IS DISTINCT FROM s.streak_notified THEN RAISE EXCEPTION 'recovery notification intent mismatch'; END IF;
  IF p_outcome='held' THEN
   INSERT INTO omp_audit_ext.sink_holds(sink_id,held_seq,sink_revision,delivered_at) VALUES(p_id,s.inflight_first,s.revision,clock_timestamp())
   ON CONFLICT (sink_id) DO UPDATE SET held_seq=EXCLUDED.held_seq,sink_revision=EXCLUDED.sink_revision,delivered_at=EXCLUDED.delivered_at,failed_at=NULL,failure_class=NULL;
  ELSE
   DELETE FROM omp_audit_ext.sink_holds WHERE sink_id=p_id;
  END IF;
  UPDATE omp_audit_ext.sinks SET cursor_seq=CASE WHEN p_outcome='held' THEN s.inflight_first-1 ELSE s.inflight_last END,
   gap_first=NULL,gap_last=NULL,consecutive_failures=0,last_error_class=NULL,last_ok_at=clock_timestamp(),
   streak_id=NULL,streak_notified=false,next_attempt_at=clock_timestamp(),inflight_kind=NULL,inflight_first=NULL,inflight_last=NULL,inflight_revision=NULL,inflight_token=NULL WHERE id=p_id RETURNING * INTO s;
 END IF;
 RETURN s;
END $$;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE OR REPLACE FUNCTION public.omp_purge_audit_log(days integer, batch_size integer) RETURNS bigint
LANGUAGE plpgsql SECURITY DEFINER SET search_path = pg_catalog, pg_temp SET TimeZone = 'UTC' AS $$
DECLARE previous_flag text:=current_setting('omp.audit_purge',true); settings jsonb; floor_days integer; calls integer; team_calls integer; tip bigint; stop_seq bigint; prefix bigint; old_prefix bigint; cur_seq bigint; cutoff timestamptz; r record; deleted bigint:=0; scanned bigint:=0; scan_limit bigint; chunk_rows integer; hit_lock boolean:=false; locked_id bigint;
BEGIN
 IF days IS NULL OR days>3650 OR batch_size IS NULL OR batch_size NOT BETWEEN 1 AND 100000 THEN RAISE EXCEPTION 'invalid purge arguments' USING ERRCODE='22023'; END IF;
 SELECT periods INTO STRICT settings FROM public.retention_settings WHERE id=1;
 -- Serializes purges, consumer configuration and the first-ever seal (seal_batch takes this
 -- lock while last_seq=0), avoiding ack/configuration and mode-switch races. Read the
 -- stream state only after taking it.
 SELECT min_days,purged_seq INTO STRICT floor_days,old_prefix FROM omp_audit.retention_floor WHERE singleton FOR UPDATE;
 SELECT last_seq INTO STRICT tip FROM omp_audit.state WHERE singleton;
 calls:=omp_audit.call_days(settings,90);
 SELECT max(omp_audit.call_days(retention_overrides,NULL)) INTO team_calls FROM public.teams;
 calls:=greatest(calls,team_calls);
 cutoff:=now()-make_interval(days=>greatest(days,floor_days,calls));
 -- Until the stream has ever sealed anything or a consumer/sink exists, there is nothing to
 -- protect: purge by age (with the floor and call-metadata minimum) as before. Once
 -- anything is sealed or a consumer or sink is registered, the interlock below applies.
 IF tip=0 AND NOT EXISTS(SELECT 1 FROM omp_audit.consumers) AND NOT EXISTS(SELECT 1 FROM omp_audit_ext.sinks) THEN
  PERFORM set_config('omp.audit_purge','on',true);
  WITH doomed AS (
   SELECT id FROM public.audit_log WHERE occurred_at<cutoff ORDER BY occurred_at, id LIMIT batch_size FOR UPDATE SKIP LOCKED
  ), removed AS (
   DELETE FROM public.audit_log WHERE id IN (SELECT id FROM doomed) RETURNING id
  ) SELECT count(*) INTO deleted FROM removed;
  PERFORM set_config('omp.audit_purge',coalesce(previous_flag,''),true);
  RETURN deleted;
 END IF;
 SELECT least(tip,
  coalesce((SELECT min(acked_seq) FROM omp_audit.consumers WHERE required),tip),
  coalesce((SELECT min(cursor_seq) FROM omp_audit_ext.sinks WHERE required),tip)) INTO prefix;
 SELECT min(ch.seq) INTO stop_seq FROM omp_audit.chain ch WHERE ch.seq>old_prefix AND ch.seq<=prefix AND ch.kind='entry' AND
 (ch.occurred_at>=cutoff OR (ch.flags&2<>0 AND EXISTS(SELECT 1 FROM omp_audit.consumers c WHERE c.required AND c.profile='full' AND NOT EXISTS(SELECT 1 FROM omp_audit.oversized_fetches f WHERE f.consumer=c.name AND f.seq=ch.seq))));
 prefix:=least(prefix,coalesce(stop_seq-1,prefix));
 cur_seq:=old_prefix;
 scan_limit:=least(batch_size::bigint * 4, 100000);
 PERFORM set_config('omp.audit_purge','on',true);
 -- Advance through interspersed checkpoint/epoch rows without cutting the entry
 -- batch short, stopping at the FIRST locked entry (never creating an interior gap).
 WHILE deleted < batch_size AND cur_seq < prefix AND scanned < scan_limit AND NOT hit_lock LOOP
  chunk_rows:=0;
  FOR r IN SELECT * FROM omp_audit.chain WHERE seq>cur_seq AND seq<=prefix ORDER BY seq LIMIT batch_size LOOP
   chunk_rows:=chunk_rows+1;
   scanned:=scanned+1;
   IF r.kind='entry' THEN
    SELECT a.id INTO locked_id FROM public.audit_log a WHERE a.id=r.audit_id AND (a.row_uid=r.row_uid OR (a.txid IS NULL AND a.id=r.legacy_id)) FOR UPDATE SKIP LOCKED;
    IF NOT FOUND THEN
     IF EXISTS(SELECT 1 FROM public.audit_log a WHERE a.id=r.audit_id AND (a.row_uid=r.row_uid OR (a.txid IS NULL AND a.id=r.legacy_id))) THEN
      hit_lock:=true;
      EXIT;
     END IF;
     RAISE EXCEPTION 'audit_row_missing at %',r.seq;
    END IF;
    DELETE FROM public.audit_log WHERE id=locked_id;
    deleted:=deleted+1;
   END IF;
   cur_seq:=r.seq;
   IF deleted >= batch_size OR scanned >= scan_limit THEN
    EXIT;
   END IF;
  END LOOP;
  IF chunk_rows = 0 THEN
   EXIT;
  END IF;
 END LOOP;
 IF cur_seq > old_prefix THEN
  UPDATE omp_audit.retention_floor SET purged_seq=cur_seq WHERE singleton;
 END IF;
 PERFORM set_config('omp.audit_purge',coalesce(previous_flag,''),true);
 RETURN deleted;
EXCEPTION WHEN OTHERS THEN
 PERFORM set_config('omp.audit_purge',coalesce(previous_flag,''),true);
 RAISE;
END $$;
-- +goose StatementEnd

-- +goose StatementBegin
DO $$ DECLARE owner_name text; p record; BEGIN
 SELECT pg_get_userbyid(relowner) INTO STRICT owner_name FROM pg_class WHERE oid='public.audit_log'::regclass;
 FOR p IN SELECT * FROM pg_proc WHERE oid IN (
  'omp_audit_ext.finish_attempt(uuid,uuid,text,text,boolean)'::regprocedure,
  'public.omp_purge_audit_log(integer,integer)'::regprocedure) LOOP
  IF NOT p.prosecdef OR pg_get_userbyid(p.proowner)<>owner_name
  OR NOT p.proconfig @> ARRAY['search_path=pg_catalog, pg_temp','TimeZone=UTC']
  OR EXISTS(SELECT 1 FROM aclexplode(coalesce(p.proacl,acldefault('f',p.proowner))) WHERE grantee=0) THEN
   RAISE EXCEPTION 'migration 00068 function restatement assertion failed for %', p.proname;
  END IF;
 END LOOP;
END $$;
-- +goose StatementEnd
-- +goose Down
SELECT 1;
