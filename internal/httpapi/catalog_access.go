package httpapi

import (
	"net/http"

	"github.com/ncecere/open-mcp-portal/internal/gateways"
	"github.com/ncecere/open-mcp-portal/internal/httpapi/apitypes"
	"github.com/ncecere/open-mcp-portal/internal/httpx"
	"github.com/ncecere/open-mcp-portal/internal/store/dbgen"
)

func (a *api) personalSettings(w http.ResponseWriter, r *http.Request) {
	var v dbgen.CatalogSetting
	var err error
	if r.Method == http.MethodPut {
		in, rev, ok := decodeRevised[apitypes.PersonalGatewaySettings](w, r)
		if !ok {
			return
		}
		v, err = a.Gateways.SaveCatalogSettings(r.Context(), a.actor(r), dbgen.SaveCatalogSettingsParams{
			CreationEnabled: in.CreationEnabled, PerUserLimit: in.PerUserLimit, Namespace: in.Namespace,
			PersonalCeiling: string(in.PersonalCeiling), DefaultAudience: string(in.DefaultAudience), Revision: rev,
		})
	} else {
		v, err = a.Gateways.CatalogSettings(r.Context(), a.actor(r))
	}
	if failed(w, r, err) {
		return
	}
	writeRevised(w, 200, v.Revision, apitypes.PersonalGatewaySettings{
		CreationEnabled: v.CreationEnabled, PerUserLimit: v.PerUserLimit, Namespace: v.Namespace,
		PersonalCeiling: apitypes.Sensitivity(v.PersonalCeiling), DefaultAudience: apitypes.PersonalGatewaySettingsDefaultAudience(v.DefaultAudience), Revision: v.Revision,
	})
}

func (a *api) catalogAccess(w http.ResponseWriter, r *http.Request) {
	id, ok := pathUUID(w, r, "serverId")
	if !ok {
		return
	}
	var v gateways.CatalogAccess
	var err error
	if r.Method == http.MethodPut {
		in, rev, ok := decodeRevised[apitypes.CatalogAccess](w, r)
		if !ok {
			return
		}
		v, err = a.Gateways.SaveCatalogAccess(r.Context(), a.actor(r), dbgen.SaveCatalogPolicyParams{
			ServerID: id, Visible: in.Visible, Audience: string(in.Audience),
			Personal: in.Personal, Team: in.Team, Platform: in.Platform,
			UserIds: in.UserIds, TeamIds: in.TeamIds, GroupNames: in.GroupNames,
			Inherited: in.Inherited, ApprovedSensitivity: string(in.Sensitivity),
		}, rev)
	} else {
		v, err = a.Gateways.CatalogAccess(r.Context(), a.actor(r), id)
	}
	if failed(w, r, err) {
		return
	}
	writeRevised(w, 200, v.Revision, apitypes.CatalogAccess{
		Revision: v.Revision, Visible: v.Visible, Audience: apitypes.CatalogAccessAudience(v.Audience),
		Personal: v.Personal, Team: v.Team, Platform: v.Platform,
		UserIds: v.UserIds, TeamIds: v.TeamIds, GroupNames: v.GroupNames,
		Inherited: v.Inherited, Sensitivity: apitypes.Sensitivity(v.Sensitivity), ApprovedSensitivity: sensitivityPtr(v.ApprovedSensitivity),
	})
}

func (a *api) inspectPersonal(w http.ResponseWriter, r *http.Request) {
	p, limit, ok := gatewayListParams(w, r)
	if !ok {
		return
	}
	rows, err := a.Gateways.InspectPersonal(r.Context(), a.actor(r), p)
	if failed(w, r, err) {
		return
	}
	page := apitypes.PersonalInspectionPage{Items: []apitypes.PersonalInspection{}}
	if len(rows) > int(limit) {
		rows = rows[:limit]
		last := rows[len(rows)-1].Gateway
		page.NextCursor = encodeCursor(last.Name, last.ID.String())
	}
	for _, v := range rows {
		g := v.Gateway
		page.Items = append(page.Items, apitypes.PersonalInspection{
			Id: g.ID, OwnerId: g.OwnerUserID.UUID, OwnerEmail: v.OwnerEmail,
			Slug: g.Slug, Name: g.Name, Enabled: g.Enabled,
			SuspensionReason: g.SuspensionReason, Selections: v.Selections, Revision: g.Revision,
		})
	}
	httpx.JSON(w, 200, page)
}

func (a *api) moderatePersonal(w http.ResponseWriter, r *http.Request) {
	id, ok := pathUUID(w, r, "gatewayId")
	if !ok {
		return
	}
	in, rev, ok := decodeRevised[apitypes.PersonalModeration](w, r)
	if !ok {
		return
	}
	writeOK(w, r, a.Gateways.ModeratePersonal(r.Context(), a.actor(r), id, rev, string(in.Action), in.Reason))
}
