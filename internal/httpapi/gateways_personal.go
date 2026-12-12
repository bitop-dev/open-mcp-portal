package httpapi

import (
	"net/http"

	"github.com/ncecere/open-mcp-portal/internal/gateways"
	"github.com/ncecere/open-mcp-portal/internal/httpapi/apitypes"
	"github.com/ncecere/open-mcp-portal/internal/httpx"
)

func (a *api) listPersonalGateways(w http.ResponseWriter, r *http.Request) {
	p, limit, ok := gatewayListParams(w, r)
	if !ok {
		return
	}
	limitInfo, err := a.Gateways.PersonalAllowance(r.Context(), a.actor(r))
	if failed(w, r, err) {
		return
	}
	rows, err := a.Gateways.ListPersonal(r.Context(), a.actor(r), p)
	a.writeGatewayPage(w, r, rows, err, limit, &apitypes.PersonalGatewayAllowance{
		CreationEnabled: limitInfo.CreationEnabled, PerUserLimit: limitInfo.PerUserLimit, Used: limitInfo.Used,
		PersonalCeiling: apitypes.Sensitivity(limitInfo.PersonalCeiling),
	})
}

func (a *api) createPersonalGateway(w http.ResponseWriter, r *http.Request) {
	var in apitypes.GatewayCreate
	if !httpx.Decode(w, r, &in) {
		return
	}
	v, err := a.Gateways.CreatePersonal(r.Context(), a.actor(r), createInput(in))
	a.writeGateway(w, r, http.StatusCreated, v, err)
}

func (a *api) getPersonalGateway(w http.ResponseWriter, r *http.Request) {
	id, ok := pathUUID(w, r, "gatewayId")
	if !ok {
		return
	}
	v, err := a.Gateways.GetPersonal(r.Context(), a.actor(r), id)
	a.writeGateway(w, r, http.StatusOK, v, err)
}

func (a *api) updatePersonalGateway(w http.ResponseWriter, r *http.Request) {
	id, ok := pathUUID(w, r, "gatewayId")
	if !ok {
		return
	}
	in, rev, ok := decodeGatewayUpdate(w, r)
	if !ok {
		return
	}
	v, err := a.Gateways.UpdatePersonal(r.Context(), a.actor(r), id, in, rev)
	a.writeGateway(w, r, http.StatusOK, v, err)
}

func (a *api) deletePersonalGateway(w http.ResponseWriter, r *http.Request) {
	id, ok := pathUUID(w, r, "gatewayId")
	if !ok {
		return
	}
	writeOK(w, r, a.Gateways.DeletePersonal(r.Context(), a.actor(r), id))
}

func (a *api) listPersonalGatewayCapabilities(w http.ResponseWriter, r *http.Request) {
	id, ok := pathUUID(w, r, "gatewayId")
	if !ok {
		return
	}
	s, err := a.Gateways.PersonalSelection(r.Context(), a.actor(r), id)
	writePersonalSelection(w, r, s, err)
}

func (a *api) setPersonalGatewayCapabilities(w http.ResponseWriter, r *http.Request) {
	id, ok := pathUUID(w, r, "gatewayId")
	if !ok {
		return
	}
	in, rev, ok := decodeRevised[apitypes.GatewayCapabilitiesUpdate](w, r)
	if !ok {
		return
	}
	s, err := a.Gateways.SetPersonalSelection(r.Context(), a.actor(r), id, selectionInput(in), rev)
	writePersonalSelection(w, r, s, err)
}

func (a *api) listPersonalGatewayOptions(w http.ResponseWriter, r *http.Request) {
	p, limit, ok := optionParams(w, r)
	if !ok {
		return
	}
	opts, err := a.Gateways.PersonalOptions(r.Context(), a.actor(r), p)
	writeOptionPage(w, r, opts, err, limit)
}

// Keep withdrawn items removable without disclosing newer, unpublished
// definitions or upstream credential requirements on either GET or PUT.
func writePersonalSelection(w http.ResponseWriter, r *http.Request, s gateways.Selection, err error) {
	if failed(w, r, err) {
		return
	}
	out := toAPISelection(s)
	for i, item := range out.Items {
		if !s.Items[i].BaseAvailable {
			out.Items[i] = apitypes.GatewayCapability{
				CapabilityId: item.CapabilityId, ServerId: item.ServerId, ServerSlug: item.ServerSlug, ServerName: item.ServerSlug,
				Kind: item.Kind, Name: item.Name, ExposedName: item.ExposedName, UnavailableReason: item.UnavailableReason,
			}
		}
	}
	writeRevised(w, http.StatusOK, s.Revision, out)
}
