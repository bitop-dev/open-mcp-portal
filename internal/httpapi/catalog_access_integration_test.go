package httpapi_test

import (
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/ncecere/open-mcp-portal/internal/httpapi/apitypes"
	"github.com/ncecere/open-mcp-portal/internal/testutil"
)

const personalSettingsPath = "/v1/admin/settings/personal-gateways"

func setPersonalLimit(t *testing.T, e *gwEnv, n int32) apitypes.PersonalGatewaySettings {
	t.Helper()
	var v apitypes.PersonalGatewaySettings
	if e.admin.get(personalSettingsPath, &v) != 200 {
		t.Fatal("settings")
	}
	v.PerUserLimit = n
	code, ec := e.admin.call("PUT", personalSettingsPath, v, &v, ifMatch(v.Revision))
	mustCode(t, "personal settings", code, ec, 200, "")
	return v
}

func TestPersonalGatewayPolicyAndModeration(t *testing.T) {
	e := newGwEnv(t, nil)
	const base = "/v1/me/personal-gateways"
	settings := setPersonalLimit(t, e, 1)
	g := e.createGateway(e.member, base, "finance")
	other := e.createGateway(e.outsider, base, "finance")
	shared := e.createGateway(e.admin, "/v1/admin/gateways", "finance")
	if g.Url == other.Url || shared.Slug != "finance" {
		t.Fatal("namespace collision")
	}
	path := base + "/" + g.Id.String()
	mod := "/v1/admin/personal-gateways/" + g.Id.String() + "/moderation"
	moderate := func(action, reason string, rev int64) int {
		code, _ := e.admin.call("PUT", mod, map[string]any{"action": action, "reason": reason}, nil, ifMatch(rev))
		return code
	}
	if moderate("suspend", " ", g.Revision) != 400 || moderate("suspend", "Under review", g.Revision) != 200 {
		t.Fatal("suspension")
	}
	g = e.gateway(e.member, path)
	if g.Enabled || g.SuspensionReason == nil || *g.SuspensionReason != "Under review" {
		t.Fatal("owner notice")
	}
	if code, _ := e.member.call("PATCH", path, map[string]any{"enabled": true}, nil, ifMatch(g.Revision)); code != 403 {
		t.Fatalf("owner bypass: %d", code)
	}
	if code, _ := e.member.call("DELETE", path, nil, nil, nil); code != 403 {
		t.Fatalf("owner deleted suspended endpoint: %d", code)
	}
	code, ec := e.member.call("POST", base, map[string]any{"slug": "second", "name": "Second"}, nil, nil)
	mustCode(t, "disabled counts", code, ec, 409, "personal_gateway_limit")
	var quota apitypes.GatewayPage
	if e.member.get(base+"?q=nomatch", &quota) != 200 || quota.Allowance == nil || quota.Allowance.Used != 1 || quota.Allowance.PerUserLimit != 1 {
		t.Fatal("unfiltered quota")
	}

	var page apitypes.PersonalInspectionPage
	if e.admin.get("/v1/admin/personal-gateways?q=blair", &page) != 200 || len(page.Items) != 1 || page.Items[0].OwnerId != e.member.me.User.Id {
		t.Fatal("inspection")
	}
	if moderate("release", "Cleared", g.Revision) != 200 || moderate("delete", "Stale", g.Revision) != 412 {
		t.Fatal("moderation revision")
	}
	g = e.gateway(e.member, path)
	if g.Enabled || g.SuspensionReason != nil || moderate("delete", "Inactive", g.Revision) != 200 {
		t.Fatal("release should leave the gateway off")
	}
	settings.Namespace = "me"
	settings.PersonalCeiling = "internal"
	code, ec = e.admin.call("PUT", personalSettingsPath, settings, &settings, ifMatch(settings.Revision))
	mustCode(t, "namespace", code, ec, 200, "")
	g = e.createGateway(e.member, base, "finance")
	if !strings.HasPrefix(g.Slug, "me/") || *g.MaxSensitivity != "internal" {
		t.Fatal("creation defaults")
	}
	settings.CreationEnabled = false
	code, ec = e.admin.call("PUT", personalSettingsPath, settings, nil, ifMatch(settings.Revision))
	mustCode(t, "disable creation", code, ec, 200, "")
	if code, _ := e.owner.call("POST", base, map[string]any{"slug": "other", "name": "Other"}, nil, nil); code != 403 {
		t.Fatal("creation disabled")
	}
}

func TestLiveCatalogAudience(t *testing.T) {
	e := newGwEnv(t, nil)
	e.fake.SetProtocol(testutil.ProtocolModern)
	e.publish(e.owner, e.server)
	const base = "/v1/me/personal-gateways"
	g := e.createGateway(e.member, base, "research")
	path := base + "/" + g.Id.String()
	echo := e.capID(e.owner, e.server, "tool", "echo")
	e.mustSetCaps(e.member, path, sel(echo))
	key := newKey(t, e.member, "testing").Secret
	policy := "/v1/admin/mcp-servers/" + e.server.Id.String() + "/catalog-access"
	var p apitypes.CatalogAccess
	if e.admin.get(policy, &p) != 200 || !p.Inherited || !p.Personal {
		t.Fatalf("default: %+v", p)
	}
	save := func() {
		t.Helper()
		code, ec := e.admin.call("PUT", policy, p, &p, ifMatch(p.Revision))
		mustCode(t, "policy", code, ec, 200, "")
	}
	allowed := func(want bool) {
		t.Helper()
		var opts apitypes.GatewayOptionPage
		if e.member.get("/v1/me/personal-gateway-options", &opts) != 200 || (len(opts.Items) > 0) != want {
			t.Fatalf("option audience want %v", want)
		}
		code, _, out := rawModern(t, e.app, g.Slug, key, "tools/list", map[string]any{}, nil, nil)
		if code != 200 || (len(resultOf(t, out)["tools"].([]any)) > 0) != want {
			t.Fatalf("live list: %d %v", code, out)
		}
		if (e.gateway(e.member, path).UnavailableCount == 0) != want {
			t.Fatal("stats disagree")
		}
	}
	p.Inherited = false
	p.Audience = "selected"
	p.UserIds = []uuid.UUID{e.outsider.me.User.Id}
	save()
	allowed(false)
	var detail apitypes.CatalogServerDetail
	if e.member.get("/v1/catalog/servers/"+e.server.Id.String(), &detail) != 200 || detail.PersonalEligible == nil || *detail.PersonalEligible {
		t.Fatal("discoverable but unavailable")
	}
	if code, _ := e.setCaps(e.member, path, sel(echo, e.capID(e.owner, e.server, "tool", "whoami"))); code != 422 {
		t.Fatalf("unauthorized selection %d", code)
	}
	p.TeamIds = []uuid.UUID{e.server.TeamId}
	p.Visible = false
	save()
	allowed(true)
	if e.member.get("/v1/catalog/servers/"+e.server.Id.String(), nil) != 404 {
		t.Fatal("hidden catalog detail")
	}
	code, ec := e.owner.call("DELETE", toolsTeam+"/members/"+e.member.me.User.Id.String(), nil, nil, nil)
	mustCode(t, "remove member", code, ec, 200, "")
	allowed(false)
	p.GroupNames = []string{"research"}
	save()
	if _, err := e.app.Pool.Exec(t.Context(), "UPDATE users SET groups=ARRAY['research'] WHERE id=$1", e.member.me.User.Id); err != nil {
		t.Fatal(err)
	}
	allowed(true)
	p.Personal = false
	save()
	allowed(false)
	p.Inherited = true
	save()
	allowed(true)
	if _, err := e.app.Pool.Exec(t.Context(), "UPDATE mcp_servers SET sensitivity='restricted' WHERE id=$1", e.server.Id); err != nil {
		t.Fatal(err)
	}
	allowed(false)
	if code, _ := e.admin.call("PUT", policy, p, nil, ifMatch(p.Revision)); code != 412 {
		t.Fatalf("stale label: %d", code)
	}
	if e.admin.get(policy, &p) != 200 || p.Personal || p.Team || !p.Platform {
		t.Fatal("restricted default")
	}
	p.Inherited = false
	p.Personal = true
	save()
	allowed(true)
	settings := setPersonalLimit(t, e, 10)
	settings.PersonalCeiling = "internal"
	code, ec = e.admin.call("PUT", personalSettingsPath, settings, nil, ifMatch(settings.Revision))
	mustCode(t, "lower ceiling", code, ec, 200, "")
	allowed(false)
}

func TestSharedGatewaysObeyCatalogAccess(t *testing.T) {
	e := newGwEnv(t, nil)
	e.publish(e.owner, e.server)
	tool := e.capID(e.owner, e.server, "tool", "echo")
	platform := e.createGateway(e.admin, "/v1/admin/gateways", "shared")
	team := e.createGateway(e.owner, toolsTeam+"/gateways", "team")
	platformPath := "/v1/admin/gateways/" + platform.Id.String()
	e.mustSetCaps(e.owner, toolsTeam+"/gateways/"+team.Id.String(), sel(tool))
	e.mustSetCaps(e.admin, platformPath, sel(tool))
	code, ec := e.admin.call("POST", platformPath+"/grants", map[string]any{"subjectKind": "team", "team": "tools"}, nil, nil)
	mustCode(t, "team grant", code, ec, 201, "")
	policy := "/v1/admin/mcp-servers/" + e.server.Id.String() + "/catalog-access"
	var p apitypes.CatalogAccess
	if e.admin.get(policy, &p) != 200 {
		t.Fatal("catalog access")
	}
	p.Inherited = false
	p.Audience = "selected"
	p.UserIds = []uuid.UUID{e.member.me.User.Id}
	save := func() {
		t.Helper()
		code, ec := e.admin.call("PUT", policy, p, &p, ifMatch(p.Revision))
		mustCode(t, "policy", code, ec, 200, "")
	}
	save()
	check := func(s *session, platformCount, teamCount int64) {
		t.Helper()
		mine := myGateways(t, s)
		if mine[platform.Slug].CapabilityCount != platformCount || mine[team.Slug].CapabilityCount != teamCount {
			t.Fatalf("unexpected shared offers: %+v", mine)
		}
	}
	check(e.editor, 0, 0)
	check(e.member, 1, 1)
	if e.gateway(e.owner, toolsTeam+"/gateways/"+team.Id.String()).UnavailableCount != 0 {
		t.Fatal("eligible member hidden from gateway stats")
	}
	p.TeamIds = []uuid.UUID{e.server.TeamId}
	p.Platform = false
	save()
	check(e.editor, 0, 1)
	p.Team = false
	save()
	check(e.member, 0, 0)
}
