package auditstream

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"net/http"
	"strconv"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/ncecere/open-mcp-portal/internal/notify"
	"github.com/ncecere/open-mcp-portal/internal/observability"
	"github.com/ncecere/open-mcp-portal/internal/secrets"
	"github.com/ncecere/open-mcp-portal/internal/store/dbgen"
	"github.com/ncecere/open-mcp-portal/internal/upstream"
)

// Sender is started only under AUDIT_STREAM_ENABLED. Database rollout gating is
// checked independently on every pass and again by begin/finish_attempt.
type Sender struct {
	Pool   *pgxpool.Pool
	Box    *secrets.Box
	Client *upstream.Client
	// afterSend models a crash after acknowledgement but before durable finish.
	afterSend    func() error
	lastObserved time.Time
	httpClient   *http.Client
}

func (s *Sender) sinkHTTPClient() *http.Client {
	if s.httpClient == nil {
		s.httpClient = SinkHTTPClient(s.Client)
	}
	return s.httpClient
}

func SinkAAD(id uuid.UUID, field string) []byte {
	return []byte("audit_sink:" + id.String() + ":" + field)
}

func closeConn(ctx context.Context, c *pgx.Conn) {
	if c == nil {
		return
	}
	cctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	_ = c.Close(cctx)
}

func (s *Sender) Loop(ctx context.Context, log *slog.Logger) {
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	var leader *pgx.Conn
	defer func() { closeConn(ctx, leader) }()
	for {
		if leader == nil {
			c, err := pgx.ConnectConfig(ctx, s.Pool.Config().ConnConfig.Copy())
			if err == nil {
				var got bool
				err = c.QueryRow(ctx, `SELECT pg_try_advisory_lock(hashtextextended('omp.auditsinks',0))`).Scan(&got)
				if err == nil && got {
					leader = c
				} else {
					closeConn(ctx, c)
				}
			}
		}
		if leader != nil {
			enabled, err := s.passWithLog(ctx, leader, log)
			if err != nil {
				// Never log database or URL-bearing errors from this engine.
				if ctx.Err() == nil {
					log.Warn("audit sink pass failed")
				}
				closeConn(ctx, leader)
				leader = nil
			} else if enabled || time.Since(s.lastObserved) >= 15*time.Second {
				s.observe(ctx)
				s.lastObserved = time.Now()
			}
		} else if time.Since(s.lastObserved) >= 15*time.Second {
			s.observe(ctx)
			s.lastObserved = time.Now()
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func (s *Sender) pass(ctx context.Context, leader *pgx.Conn) error {
	_, err := s.passWithLog(ctx, leader, nil)
	return err
}

func (s *Sender) passWithLog(ctx context.Context, leader *pgx.Conn, log *slog.Logger) (bool, error) {
	var enabled bool
	if err := leader.QueryRow(ctx, `SELECT enabled FROM omp_audit_ext.sink_settings WHERE singleton`).Scan(&enabled); err != nil {
		return false, err
	}
	if !enabled {
		return false, nil
	}
	rows, err := s.Pool.Query(ctx, `SELECT id FROM omp_audit_ext.sinks WHERE enabled AND state='active' AND next_attempt_at<=clock_timestamp()+interval '60 seconds' ORDER BY next_attempt_at,id LIMIT 100`)
	if err != nil {
		return true, err
	}
	var sinks []uuid.UUID
	for rows.Next() {
		var id uuid.UUID
		if err = rows.Scan(&id); err != nil {
			break
		}
		sinks = append(sinks, id)
	}

	rows.Close()
	if err == nil {
		err = rows.Err()
	}
	if err != nil {
		return true, err
	}
	for _, id := range sinks {
		candidate, e := loadSink(ctx, s.Pool, id)
		if errors.Is(e, pgx.ErrNoRows) {
			continue
		}
		if e != nil {
			return true, e
		}
		if time.Now().Before(sinkDue(candidate)) {
			continue
		}
		sent, e := heldNoticeSent(ctx, s.Pool, candidate)
		if e != nil {
			return true, e
		}
		if sent {
			continue
		}
		if e = s.deliverSink(ctx, leader, candidate); e != nil {
			if leader.IsClosed() {
				return true, e
			}
			// Per-sink errors (stale revision, unflagged overflow, etc.) do not
			// mean leadership was lost: keep the leader session alive (#134).
			if ctx.Err() == nil && log != nil {
				log.Warn("audit sink delivery error")
			}
		}
	}
	return true, nil
}
func loadSink(ctx context.Context, q interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}, id uuid.UUID) (dbgen.OmpAuditExtSink, error) {
	var s dbgen.OmpAuditExtSink
	err := q.QueryRow(ctx, `SELECT id,kind,profile,required,enabled,batch_max_records,revision,url_cipher,secret_cipher,secret_previous_cipher,secret_previous_until,cursor_seq,inflight_kind,inflight_first,inflight_last,consecutive_failures,streak_id,streak_notified,gap_first,gap_last,next_attempt_at FROM omp_audit_ext.sinks WHERE id=$1`, id).Scan(&s.ID, &s.Kind, &s.Profile, &s.Required, &s.Enabled, &s.BatchMaxRecords, &s.Revision, &s.UrlCipher, &s.SecretCipher, &s.SecretPreviousCipher, &s.SecretPreviousUntil, &s.CursorSeq, &s.InflightKind, &s.InflightFirst, &s.InflightLast, &s.ConsecutiveFailures, &s.StreakID, &s.StreakNotified, &s.GapFirst, &s.GapLast, &s.NextAttemptAt)
	return s, err
}
func (s *Sender) deliver(ctx context.Context, leader *pgx.Conn, id uuid.UUID) error {
	sink, err := loadSink(ctx, s.Pool, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	return s.deliverSink(ctx, leader, sink)
}

type preparedDelivery struct {
	kind              string
	first             int64
	last              int64
	stream            uuid.UUID
	body              []byte
	held              bool
	unflaggedOverflow bool
}

func (s *Sender) prepareDelivery(ctx context.Context, leader *pgx.Conn, sink dbgen.OmpAuditExtSink) (preparedDelivery, bool, error) {
	if sink.GapFirst != nil {
		var stream uuid.UUID
		if err := s.Pool.QueryRow(ctx, `SELECT stream_id FROM omp_audit.state WHERE singleton`).Scan(&stream); err != nil {
			return preparedDelivery{}, false, err
		}
		first, last := *sink.GapFirst, *sink.GapLast
		body, _ := json.Marshal(struct {
			Stream uuid.UUID `json:"stream_id"`
			First  int64     `json:"gap_first"`
			Last   int64     `json:"gap_last"`
		}{stream, first, last})
		return preparedDelivery{kind: "gap", first: first, last: last, stream: stream, body: append(body, '\n')}, true, nil
	}
	var last int64
	if sink.InflightLast != nil {
		last = *sink.InflightLast
	}
	var batch Range
	err := pgx.BeginTxFunc(ctx, s.Pool, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		var e error
		batch, e = readRange(ctx, tx, sink.CursorSeq, int(sink.BatchMaxRecords), sink.Profile == "full", last, 4<<20)
		return e
	})
	if err != nil {
		if (errors.Is(err, ErrRangeExpired) || err.Error() == "range_expired") && !sink.Required {
			_, err = leader.Exec(ctx, `SELECT omp_audit_ext.expire_sink($1,$2,$3)`, sink.ID, sink.Revision, sink.CursorSeq)
		}
		return preparedDelivery{}, false, err
	}
	if len(batch.Envelopes) == 0 {
		return preparedDelivery{}, false, nil
	}
	return assembleDataBatch(sink, batch, last)
}

func assembleDataBatch(sink dbgen.OmpAuditExtSink, batch Range, last int64) (preparedDelivery, bool, error) {
	p := preparedDelivery{kind: "data", first: sink.CursorSeq + 1, last: last}
	for i, e := range batch.Envelopes {
		line := batch.Lines[i]
		if p.last == 0 && len(p.body) > 0 && (e.Oversized || len(p.body)+len(line) > 4<<20) {
			break
		}
		p.body = append(p.body, line...)
		p.stream = e.Stream
		if !e.Oversized {
			continue
		}
		if p.last == 0 {
			p.last = e.Seq
		}
		if e.Flags&2 == 0 && sink.Required && sink.Profile == "full" {
			// Sealed before summary fields counted toward the oversized flag:
			// the database cannot hold or acknowledge it. Record an integrity
			// failure so backoff and audit.sink_failing notifications fire
			// instead of spinning every second (#134).
			p.unflaggedOverflow = true
			return p, true, nil
		}
		p.held = sink.Required && sink.Profile == "full"
		break
	}
	// Count buffered lines to determine the endpoint without assuming seq adjacency.
	n := bytes.Count(p.body, []byte{'\n'})
	if sink.InflightLast == nil {
		p.last = batch.Envelopes[n-1].Seq
	} else if batch.Envelopes[n-1].Seq != p.last {
		return preparedDelivery{}, false, ErrIntegrity
	}
	return p, true, nil
}

func (s *Sender) deliverSink(ctx context.Context, leader *pgx.Conn, sink dbgen.OmpAuditExtSink) error {
	id := sink.ID
	p, ok, err := s.prepareDelivery(ctx, leader, sink)
	if err != nil || !ok {
		return err
	}
	var token uuid.UUID
	if err = leader.QueryRow(ctx, `SELECT omp_audit_ext.begin_attempt($1,$2,$3,$4,$5,$6)`, id, sink.Revision, sink.CursorSeq, p.kind, p.first, p.last).Scan(&token); err != nil {
		return err
	}
	if p.unflaggedOverflow {
		if err = s.finishDelivery(ctx, leader, id, token, "failed", "integrity"); err != nil {
			return err
		}
		return errUnflaggedOverflow
	}
	class := s.post(ctx, sink, p.kind, p.first, p.last, p.stream, p.body)
	if s.afterSend != nil {
		if err = s.afterSend(); err != nil {
			return err
		}
	}
	outcome := "ok"
	if class != "" {
		outcome = "failed"
	} else if p.held {
		outcome = "held"
	}
	return s.finishDelivery(ctx, leader, id, token, outcome, class)
}

func (s *Sender) finishDelivery(ctx context.Context, leader *pgx.Conn, id, token uuid.UUID, outcome, class string) error {
	// Finish uses the leadership session itself: a lost session cannot commit a
	// late HTTP result, even before the next leader has installed its token.
	err := pgx.BeginFunc(ctx, leader, func(tx pgx.Tx) error {
		current, e := loadSink(ctx, tx, id)
		if e != nil {
			return e
		}
		intent := current.StreakNotified
		if outcome == "failed" {
			intent = current.ConsecutiveFailures >= 2 && !current.StreakNotified
		}
		var streak uuid.NullUUID
		var ec any
		if class != "" {
			ec = class
		}
		e = tx.QueryRow(ctx, `SELECT streak_id FROM omp_audit_ext.finish_attempt($1,$2,$3,$4,$5)`, id, token, outcome, ec, intent).Scan(&streak)
		if e != nil {
			return e
		}
		if intent {
			event := notify.AuditSinkFailing
			suffix := "failing"
			if outcome != "failed" {
				event = notify.AuditSinkRecovered
				suffix = "recovered"
				streak = current.StreakID
			}
			_, e = notify.InsertStrict(ctx, dbgen.New(tx), notify.Event{Type: event, DedupKey: fmt.Sprintf("audit-sink:%s:%s:%s", id, streak.UUID, suffix), SubjectType: "audit_sink", SubjectID: id.String(), Data: map[string]string{"sink_id": id.String(), "streak_id": streak.UUID.String()}})
		}
		return e
	})
	if err == nil {
		result := outcome
		if class != "" {
			result = class
		}
		observability.AuditStreamSinkDeliveries.WithLabelValues("webhook", result).Inc()
	}
	return err
}

// heldNoticeSent reports whether this sink is held at an oversized row whose
// envelope finish_attempt already recorded as delivered under the current
// revision (#93). Skipping keeps the hold and the cursor exactly as they are:
// only the duplicate POST and its begin/finish are avoided. A recorded failure,
// an acknowledgement (cursor moves) or a settings edit (revision moves) makes
// the marker not match, and the envelope is attempted as before.
func heldNoticeSent(ctx context.Context, q interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}, sink dbgen.OmpAuditExtSink) (bool, error) {
	if sink.GapFirst != nil || !sink.Required || sink.Profile != "full" {
		return false, nil
	}
	var sent bool
	err := q.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM omp_audit_ext.sink_holds WHERE sink_id=$1 AND held_seq=$2 AND sink_revision=$3 AND delivered_at IS NOT NULL)`, sink.ID, sink.CursorSeq+1, sink.Revision).Scan(&sent)
	return sent, err
}
func (s *Sender) post(ctx context.Context, sink dbgen.OmpAuditExtSink, kind string, first, last int64, stream uuid.UUID, body []byte) string {
	raw, err := s.Box.Open(sink.UrlCipher, SinkAAD(sink.ID, "url"))
	if err != nil {
		return "integrity"
	}
	defer clear(raw)
	if err = notify.CheckWebhookURL(ctx, s.Client, string(raw), 2048, false); err != nil {
		return "policy_denied"
	}
	secret, err := s.Box.Open(sink.SecretCipher, SinkAAD(sink.ID, "secret"))
	if err != nil {
		return "integrity"
	}
	defer clear(secret)
	keys := []string{string(secret)}
	if len(sink.SecretPreviousCipher) > 0 && sink.SecretPreviousUntil != nil && sink.SecretPreviousUntil.After(time.Now()) {
		prev, e := s.Box.Open(sink.SecretPreviousCipher, SinkAAD(sink.ID, "secret_previous"))
		if e != nil {
			return "integrity"
		}
		defer clear(prev)
		keys = append(keys, string(prev))
	}
	req, err := http.NewRequestWithContext(ctx, "POST", string(raw), bytes.NewReader(body))
	if err != nil {
		return "policy_denied"
	}
	delivery := fmt.Sprintf("%s:%d-%d:%d", kind, first, last, sink.Revision)
	event := "audit.batch"
	if kind == "gap" {
		event = "audit.gap"
	}
	for k, v := range map[string]string{"Content-Type": "application/x-ndjson", notify.HeaderEvent: event, "X-OMP-Audit-Stream": stream.String(), "X-OMP-Audit-First-Seq": strconv.FormatInt(first, 10), "X-OMP-Audit-Last-Seq": strconv.FormatInt(last, 10), notify.HeaderDelivery: delivery, "Idempotency-Key": delivery, notify.HeaderAttempt: strconv.Itoa(int(sink.ConsecutiveFailures) + 1)} {
		req.Header.Set(k, v)
	}
	ts := time.Now().Unix()
	req.Header.Set(notify.HeaderTimestamp, strconv.FormatInt(ts, 10))
	req.Header.Set(notify.HeaderSignature, notify.SignatureHeader(ts, body, keys...))
	return Send(s.sinkHTTPClient(), req)
}
func (s *Sender) observe(ctx context.Context) {
	var failing float64
	if s.Pool.QueryRow(ctx, `SELECT count(*)::float8 FROM omp_audit_ext.sinks WHERE consecutive_failures>0`).Scan(&failing) == nil {
		observability.AuditStreamSinkFailing.Set(failing)
	}

	rows, err := s.Pool.Query(ctx, `SELECT required,max(greatest(0,(SELECT last_seq FROM omp_audit.state WHERE singleton)-cursor_seq))::float8 FROM omp_audit_ext.sinks GROUP BY required`)
	if err != nil {
		return
	}
	defer rows.Close()
	for _, required := range []string{"true", "false"} {
		observability.AuditStreamSinkLag.WithLabelValues("webhook", required).Set(0)
	}
	for rows.Next() {
		var required bool
		var lag float64
		if rows.Scan(&required, &lag) == nil {
			observability.AuditStreamSinkLag.WithLabelValues("webhook", strconv.FormatBool(required)).Set(lag)
		}
	}
}

// Jitter is derived from the persisted attempt timestamp and sink identity, so
// failover does not redraw eligibility on every tick. SQL owns the base delay.
func sinkDue(s dbgen.OmpAuditExtSink) time.Time {
	if s.ConsecutiveFailures == 0 {
		return s.NextAttemptAt
	}
	base := math.Min(300, math.Pow(2, math.Min(float64(s.ConsecutiveFailures-1), 9)))
	sum := sha256.Sum256([]byte(s.ID.String() + s.NextAttemptAt.UTC().Format(time.RFC3339Nano)))
	fraction := float64(binary.BigEndian.Uint64(sum[:8])>>11) / float64(uint64(1)<<53)
	delay := math.Min(300, base*(0.8+0.4*fraction))
	return s.NextAttemptAt.Add(time.Duration((delay - base) * float64(time.Second)))
}

// errUnflaggedOverflow: a full-profile line exceeds the cap although the row was
// not sealed as oversized (only rows sealed before the summary-aware rule). A
// required full sink cannot pass it; an admin switches the sink to the summary
// profile or unrequires it. Logged with a fixed class, never the content.
var errUnflaggedOverflow = errors.New("audit sink: unflagged oversized envelope")
