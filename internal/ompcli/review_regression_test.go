package ompcli

import (
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/ncecere/open-mcp-portal/pkg/ompclient"
)

func TestMalformedTrailingYAMLIsRefused(t *testing.T) {
	if _, err := ParseFile([]byte("schema: omp/v1\n---\nservers: [\n")); err == nil {
		t.Fatal("accepted a valid first document followed by malformed YAML")
	}
}

func TestMissingSecretNameRefusesBeforeAnyImportWrite(t *testing.T) {
	f := newFakePortal(t)
	h := newHarness(t)
	h.connect(f, f.publisher("bravo"))
	// The first step can succeed, but the later static server has no env name.
	// Check the complete plan before applying either step.
	path := writeTempFile(t, "omp.yaml", `schema: omp/v1
servers:
- team: bravo
  slug: a-public
  name: Public
  url: https://public.example.com/mcp
- team: bravo
  slug: z-private
  name: Private
  url: https://private.example.com/mcp
  authMode: static_header
  authHeaderName: X-API-Key
`, 0o600)
	before := countWrites(f)
	code, _, errOut := h.run("import", "-f", path)
	if code != ExitUsage || !strings.Contains(errOut, "authValueEnv") {
		t.Fatalf("exit %d: %s", code, errOut)
	}
	if after := countWrites(f); after != before {
		t.Fatalf("incomplete secret declaration allowed partial apply: %d -> %d", before, after)
	}
}

func TestRegisterTimeoutValidatedBeforeNarrowing(t *testing.T) {
	for _, value := range []string{"-1", "601", "4294967297"} {
		if _, err := strconv.Atoi(value); err != nil {
			continue
		}
		t.Run(value, func(t *testing.T) {
			f := newFakePortal(t)
			h := newHarness(t)
			h.connect(f, f.publisher("bravo"))
			code, _, errOut := h.run("servers", "register", "--slug", "status", "--url", "https://status.example.com/mcp", "--timeout-seconds", value)
			if code != ExitUsage || countWrites(f) != 0 {
				t.Fatalf("timeout %s: exit %d, writes %d: %s", value, code, countWrites(f), errOut)
			}
		})
	}
}

func TestCapabilityIDsStopsWhenAllRequestedOptionsAreFound(t *testing.T) {
	id := uuid.New()
	next := "second"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Query().Get("cursor") {
		case "":
			writeData(w, 200, ompclient.GatewayOptionPage{NextCursor: &next})
		case next:
			unneeded := "third"
			writeData(w, 200, ompclient.GatewayOptionPage{
				Items:      []ompclient.GatewayOption{{Kind: "tool", ServerSlug: "demo", Name: "list", CapabilityId: id}},
				NextCursor: &unneeded,
			})
		default:
			t.Error("fetched another page after resolving the selection")
			w.WriteHeader(http.StatusInternalServerError)
		}
	}))
	defer srv.Close()
	client, err := ompclient.NewClientWithResponses(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	key := CapabilityRef{Kind: "tool", Server: "demo", Name: "list"}.key()
	got, err := capabilityIDs(t.Context(), &api{ClientWithResponses: client}, map[string]bool{key: true})
	if err != nil || got[key] != id {
		t.Fatalf("resolved %v, error %v", got, err)
	}
}

func TestPlatformLimitErrorsInFieldOrder(t *testing.T) {
	zero := int64(0)
	file := File{Schema: SchemaID, Limits: map[string]PlatformLimit{"person_per_minute": {Default: &zero, Ceiling: &zero}}}
	want := []string{
		"limits.person_per_minute.default must be between 1 and 1000000, or null",
		"limits.person_per_minute.ceiling must be between 1 and 1000000, or null",
	}
	if got := file.Validate(); !slices.Equal(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}
