package httpapi_test

import (
	"fmt"
	"strings"
	"testing"

	"github.com/ncecere/open-mcp-portal/internal/httpapi/apitypes"
	"github.com/ncecere/open-mcp-portal/internal/testutil"
)

func TestPersonalGatewayCatalogAndIsolation(t *testing.T) {
	const base = "/v1/me/personal-gateways"
	docs := newDocServer(t)
	e := newGwEnvHook(t, nil, trustDocs(docs))
	e.fake.SetProtocol(testutil.ProtocolModern)
	// A normal user with no team membership can manage their own endpoints.
	code, ec := e.owner.call("DELETE", toolsTeam+"/members/"+e.member.me.User.Id.String(), nil, nil, nil)
	mustCode(t, "leave team", code, ec, 200, "")
	g := e.createGateway(e.member, base, "personal-dev")
	e.createGateway(e.member, base, "personal-research")
	if g.OwnerKind != "personal" || g.TeamId != nil || g.Url != e.app.URL+"/mcp/p/"+strings.ReplaceAll(e.member.me.User.Id.String(), "-", "")+"/personal-dev" {
		t.Fatalf("unexpected personal gateway: %+v", g)
	}
	path := base + "/" + g.Id.String()
	admin := "/v1/admin/gateways/" + g.Id.String()
	echo := e.capID(e.owner, e.server, "tool", "echo")
	set := func(s *session, rev int64, id string) (int, string) {
		return s.call("PUT", path+"/capabilities", sel(id), nil, ifMatch(rev))
	}
	code, ec = set(e.member, g.Revision, echo)
	mustCode(t, "private server", code, ec, 422, "capability_not_selectable")
	e.publish(e.owner, e.server)
	var opts apitypes.GatewayOptionPage
	if code := e.member.get("/v1/me/personal-gateway-options", &opts); code != 200 || len(opts.Items) == 0 {
		t.Fatalf("options: %d %+v", code, opts)
	}
	for _, o := range opts.Items {
		if o.ServerId != e.server.Id || o.Source != "catalog" {
			t.Fatalf("non-catalog option: %+v", o)
		}
	}
	code, ec = set(e.member, g.Revision, echo)
	mustCode(t, "select", code, ec, 200, "")
	if code, _ := set(e.member, g.Revision, echo); code != 412 {
		t.Fatalf("stale selection: %d", code)
	}
	g = e.gateway(e.member, path)
	if g.CapabilityCount != 1 || access(myGateways(t, e.member)[g.Slug]) != "personal_owner" {
		t.Fatal("missing owner access")
	}
	for _, other := range []*session{e.admin, e.owner, e.editor, e.outsider} {
		if other.get(path, nil) != 404 || other.get(path+"/capabilities", nil) != 404 || other.get("/v1/me/gateways/"+g.Id.String(), nil) != 404 {
			t.Fatal("another account can read the personal gateway")
		}
		if code, _ := set(other, g.Revision, echo); code != 404 {
			t.Fatalf("foreign selection: %d", code)
		}
		if code, _ := other.call("DELETE", path, nil, nil, nil); code != 404 {
			t.Fatalf("foreign delete: %d", code)
		}
		var page apitypes.GatewayPage
		if other.get(base, &page) != 200 || len(page.Items) != 0 {
			t.Fatal("foreign list leaked a gateway")
		}
	}
	var managed apitypes.GatewayPage
	if e.admin.get("/v1/admin/gateways", &managed) != 200 {
		t.Fatal("admin list unavailable")
	}
	for _, item := range managed.Items {
		if item.OwnerKind == "personal" {
			t.Fatal("private record in admin list")
		}
	}
	if e.admin.get(admin, nil) != 404 || e.admin.get(admin+"/capabilities", nil) != 404 || e.admin.get(admin+"/grants", nil) != 404 {
		t.Fatal("admin management bypass")
	}
	if code, _ := e.admin.call("PATCH", admin, map[string]any{"name": "changed"}, nil, ifMatch(g.Revision)); code != 404 {
		t.Fatalf("admin write: %d", code)
	}
	if code, _ := e.member.call("PATCH", path, map[string]any{"capturePayloads": true}, nil, ifMatch(g.Revision)); code != 400 {
		t.Fatalf("capture: %d", code)
	}
	scope := map[string]any{"name": "agent", "gatewayIds": []string{g.Id.String()}}
	if code, _, _ := createKey(t, e.admin, scope); code != 422 {
		t.Fatalf("foreign key scope: %d", code)
	}
	code, _, scoped := createKey(t, e.member, scope)
	if code != 201 {
		t.Fatalf("personal key scope: %d", code)
	}
	key := scoped.Secret
	foreign := newKey(t, e.admin, "other").Secret
	list := func(key string) int {
		code, _, out := rawModern(t, e.app, g.Slug, key, "tools/list", map[string]any{}, nil, nil)
		if code != 200 {
			return -1
		}
		return len(resultOf(t, out)["tools"].([]any))
	}
	oauth, _ := connectApp(t, e.app, e.member, docs.client("/assistant.json", "Personal client", testRedirect), g.Slug)
	if list(key) != 1 || list(oauth) != 1 || list(foreign) != -1 {
		t.Fatal("incorrect MCP access")
	}
	code, _, out := rawModern(t, e.app, g.Slug, key, "tools/call", map[string]any{"name": "status__echo", "arguments": map[string]any{"text": "hello"}}, nil, nil)
	if code != 200 || out["error"] != nil || resultOf(t, out)["isError"] == true {
		t.Fatalf("tool call: %d %v", code, out)
	}
	code, ec = e.owner.call("POST", toolsTeam+"/mcp-servers/"+e.server.Id.String()+"/unpublish", nil, nil, nil)
	mustCode(t, "unpublish", code, ec, 200, "")
	if list(key) != 0 {
		t.Fatal("unpublished capability still served")
	}
	var withdrawn apitypes.GatewayCapabilities
	if e.member.get(path+"/capabilities", &withdrawn) != 200 || len(withdrawn.Items) != 1 ||
		withdrawn.Items[0].Available || withdrawn.Items[0].OriginalDefinition != nil || withdrawn.Items[0].Fingerprint != nil {
		t.Fatal("withdrawn selection must be removable without exposing the upstream definition")
	}
	code, ec = e.member.call("PATCH", path, map[string]any{"enabled": false}, nil, ifMatch(g.Revision))
	mustCode(t, "disable", code, ec, 200, "")
	var page apitypes.GatewayPage
	if e.member.get(base, &page) != 200 || len(page.Items) != 2 || e.gateway(e.member, path).Enabled || list(key) != -1 {
		t.Fatal("disabled gateway visibility")
	}
	code, ec = e.member.call("DELETE", path, nil, nil, nil)
	mustCode(t, "delete", code, ec, 200, "")
	if e.member.get(path, nil) != 404 {
		t.Fatal("gateway still present")
	}
}

func TestPersonalGatewayCurationReapproval(t *testing.T) {
	e := newGwEnv(t, nil)
	e.fake.EnableSchemaTools()
	e.refresh(e.owner, e.server)
	e.publish(e.owner, e.server)
	const base = "/v1/me/personal-gateways"
	g := e.createGateway(e.member, base, "personal-curated")
	path := base + "/" + g.Id.String()
	id := e.capID(e.owner, e.server, "tool", "lookup")
	e.mustSetCaps(e.member, path, sel(id))
	setCuration(t, e, e.member, path, "lookup", lookupPolicy("us"))
	e.fake.SetDescription("lookup", "New definition")
	e.refresh(e.owner, e.server)
	if item := selectedTool(t, e.member, path, "lookup"); item.Available || item.UnavailableReason == nil || *item.UnavailableReason != "changed" || item.Fingerprint != nil || item.OriginalDefinition != nil {
		t.Fatal("unapproved change disclosed through stale policy")
	}
	approval := "/v1/admin/mcp-servers/" + e.server.Id.String() + "/capabilities/" + id + "/approval"
	code, ec := e.admin.call("PUT", approval, approvalBody(t, e.admin, approval), nil, nil)
	mustCode(t, "approve upstream change", code, ec, 200, "")
	item := selectedTool(t, e.member, path, "lookup")
	if item.Available || item.UnavailableReason == nil || *item.UnavailableReason != "curation_stale" || item.Fingerprint == nil || item.OriginalDefinition == nil || item.Curation == nil || item.Stale == nil || !*item.Stale {
		t.Fatal("reapproved tool must be reviewable but unavailable until policy resave")
	}
	if !setCuration(t, e, e.member, path, "lookup", lookupPolicy("us")).Items[0].Available {
		t.Fatal("resaved tool still unavailable")
	}
}

func TestPersonalGatewaySelectionBudget(t *testing.T) {
	e := newGwEnv(t, nil)
	e.publish(e.owner, e.server)
	const base = "/v1/me/personal-gateways"
	echo := e.capID(e.owner, e.server, "tool", "echo")
	setPersonalLimit(t, e, 17)
	prefix := "p/" + strings.ReplaceAll(e.member.me.User.Id.String(), "-", "") + "/"
	for i := range 17 {
		slug := fmt.Sprintf("gateway-%02d", i)
		g := e.createGateway(e.member, base, slug)
		if i == 16 {
			code, ec := e.member.call("PATCH", base+"/"+g.Id.String(), map[string]any{"maxSensitivity": "public"}, nil, ifMatch(g.Revision))
			mustCode(t, "lower ceiling", code, ec, 200, "")
		}
		if i != 5 {
			e.mustSetCaps(e.member, base+"/"+g.Id.String(), sel(echo))
		}
	}
	log := testutil.QueryLogOf(t, e.app.Pool)
	queries := log.Record(func() {
		got := myGateways(t, e.member)
		if len(got) != 17 || got[prefix+"gateway-05"].CapabilityCount != 0 || got[prefix+"gateway-03"].CapabilityCount != 1 || got[prefix+"gateway-16"].CapabilityCount != 0 {
			t.Fatalf("personal selections mixed up: %+v", got)
		}
	})
	count := 0
	for _, name := range queries {
		if name == "ListGatewaySelection" {
			count++
		}
	}
	if count != 2 {
		t.Fatalf("want two selection queries, got %d: %v", count, queries)
	}
}
