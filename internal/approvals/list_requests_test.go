package approvals

import (
	"context"
	"encoding/base64"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/ncecere/open-mcp-portal/internal/authz"
)

func TestQueueCursorValidation(t *testing.T) {
	at := time.Now().UTC().Truncate(time.Microsecond)
	id := uuid.New()
	raw := encodeQueueCursor("requested", at, id)
	c, err := parseQueueCursor(raw, "requested")
	if err != nil || c.ID != id || !c.CreatedAt.Equal(at) {
		t.Fatalf("round trip: %+v %v", c, err)
	}
	for _, bad := range []string{"!", strings.Repeat("x", 513), raw, base64.RawURLEncoding.EncodeToString([]byte(`{"view":"actionable","createdAt":"not-a-time","id":"` + id.String() + `"}`)), encodeQueueCursor("actionable", time.Time{}, id), encodeQueueCursor("actionable", at, uuid.Nil)} {
		if _, err := parseQueueCursor(bad, "actionable"); err == nil {
			t.Fatalf("accepted %q", bad)
		}
	}
}

func TestQueueInputBoundsAndBrowserActor(t *testing.T) {
	s := &Service{} // Rejections must happen before even acquiring a connection.
	a := authz.Actor{UserID: uuid.New()}
	for _, limit := range []int32{-1, 0, 201} {
		_, _, err := s.ListRequestsPage(context.Background(), a, "requested", "", limit)
		requireCode(t, err, "invalid_pagination")
	}
	for _, bad := range []authz.Actor{{}, {Kind: authz.KindAutomationToken, UserID: a.UserID}, {Kind: "service_account", UserID: a.UserID}} {
		_, _, err := s.ListRequestsPage(context.Background(), bad, "requested", "", 1)
		requireCode(t, err, "forbidden")
	}
	_, _, err := s.ListRequestsPage(context.Background(), a, "wrong", "", 1)
	requireCode(t, err, "invalid_view")
}

func FuzzQueueCursor(f *testing.F) {
	id := uuid.MustParse("26a884db-bad2-429a-8324-376c5e273a22")
	f.Add(encodeQueueCursor("requested", time.Unix(42, 123).UTC(), id))
	f.Add(encodeQueueCursor("actionable", time.Unix(42, 123).UTC(), id))
	f.Add(base64.RawURLEncoding.EncodeToString([]byte(`{"view":"requested","createdAt":"2026-01-01T12:00:00+24:00","id":"` + id.String() + `"}`)))
	f.Add("")
	f.Add(strings.Repeat("x", 513))
	f.Fuzz(func(t *testing.T, raw string) {
		c, err := parseQueueCursor(raw, "requested")
		if err != nil || raw == "" {
			return
		}
		if _, err := parseQueueCursor(raw, "actionable"); err == nil {
			t.Fatal("cursor accepted in two different views")
		}
		canonical := encodeQueueCursor(c.View, c.CreatedAt, c.ID)
		got, err := parseQueueCursor(canonical, "requested")
		if err != nil || got.ID != c.ID || !got.CreatedAt.Equal(c.CreatedAt) {
			t.Fatalf("cursor changed after re-encoding: %+v -> %+v (%v)", c, got, err)
		}
	})
}
