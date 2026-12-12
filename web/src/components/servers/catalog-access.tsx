import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useState } from "react";
import { api, ifMatch, type Schemas, unwrap } from "@/api/client";
import { PageSkeleton } from "@/components/page-skeleton";
import { SettingsPage, SettingsSection } from "@/components/templates/settings-page";
import { Alert, ErrorAlert } from "@/components/ui/alert/alert";
import { Button } from "@/components/ui/button/button";
import { Combobox } from "@/components/ui/combobox/combobox";
import { Field } from "@/components/ui/field/field";
import { NativeSelect, Textarea } from "@/components/ui/input/input";
import { Switch } from "@/components/ui/switch/switch";
import { toast } from "@/components/ui/toast/toast";
import { useDebounced } from "@/pages/admin/hooks";
import { sensitivityLabels } from "./governance";

type Access = Schemas["CatalogAccess"];
const accessKey = (serverId: string) => ["admin", "catalog-access", serverId];

export function CatalogAccessTab({ serverId, canEdit }: { serverId: string; canEdit: boolean }) {
  const query = useQuery({
    queryKey: accessKey(serverId),
    queryFn: async () => unwrap(await api.GET("/v1/admin/mcp-servers/{serverId}/catalog-access", { params: { path: { serverId } } })),
  });
  if (query.isLoading) return <PageSkeleton />;
  if (!query.data) return <ErrorAlert error={query.error} title="Couldn't load catalog access" onRetry={() => void query.refetch()} />;
  return <AccessForm key={serverId} serverId={serverId} saved={query.data} canEdit={canEdit} />;
}

function AccessForm({ serverId, saved, canEdit }: { serverId: string; saved: Access; canEdit: boolean }) {
  const qc = useQueryClient();
  const [draft, setDraft] = useState<Access>();
  const [groups, setGroups] = useState<string>();
  const form = draft ?? saved;
  const edit = (change: Partial<Access>) => setDraft({ ...form, ...change });
  const selected = form.audience === "selected";
  const disabled = !canEdit || form.inherited;
  const names = groups === undefined ? form.groupNames : groups.split("\n").map((g) => g.trim()).filter(Boolean);
  const reset = () => { setDraft(undefined); setGroups(undefined); };
  const save = useMutation({
    mutationFn: async () => {
      const body = selected ? { ...form, groupNames: names } : { ...form, groupNames: [], userIds: [], teamIds: [] };
      return unwrap(await api.PUT("/v1/admin/mcp-servers/{serverId}/catalog-access", { params: { path: { serverId }, header: ifMatch(form.revision) }, body }));
    },
    onSuccess: (value) => {
      qc.setQueryData(accessKey(serverId), value);
      reset();
      void qc.invalidateQueries();
      toast.success("Catalog access saved");
    },
  });
  return (
    <SettingsPage guard={{ samePath: true }} dirty={Boolean(draft)} saving={save.isPending} canEdit={canEdit} error={save.error} onDiscard={reset} onSave={() => save.mutate()}
      saveDisabled={!form.inherited && selected && !names.length && !form.userIds.length && !form.teamIds.length} saveLabel="Save catalog access">
      <SettingsSection title="Publishing and access" description="Publishing still requires the usual review. Changes here apply to existing gateways and future calls.">
        <Switch label="Use platform defaults" checked={form.inherited} disabled={!canEdit} onCheckedChange={(inherited) => edit({ inherited })}
          description="By default, confidential and restricted catalog servers require an administrator to approve personal or team use here." />
        {form.inherited && !saved.inherited ? <Alert tone="warning">Saving removes the custom audience and restores the platform defaults.</Alert> : <>
          <Switch label="Show in the catalog" checked={form.visible} disabled={disabled} onCheckedChange={(visible) => edit({ visible })}
            description="Hiding a server removes its catalog listing. Authorized gateways can still select and use it." />
          <Field label="Who can use this server" description="Callers also need access to their gateway. A selected audience can match any of the listed users, active teams or SSO groups.">
            <NativeSelect disabled={disabled} value={form.audience} onChange={(e) => {
              const audience = e.target.value as Access["audience"];
              edit({ audience, personal: audience !== "managed" && form.personal });
            }}>
              <option value="everyone">Everyone</option>
              <option value="selected">Selected users, teams or groups</option>
              <option value="managed">Managed gateways only</option>
            </NativeSelect>
          </Field>
          {selected && <>
            <Recipients teams={false} value={form.userIds} disabled={disabled} change={(userIds) => edit({ userIds })} />
            <Recipients teams value={form.teamIds} disabled={disabled} change={(teamIds) => edit({ teamIds })} />
            <Field label="SSO groups" description="One exact group name per line. Service accounts qualify only through their team.">
              <Textarea value={groups ?? form.groupNames.join("\n")} disabled={disabled} onChange={(e) => { setGroups(e.target.value); edit({}); }} />
            </Field>
          </>}
        </>}
      </SettingsSection>
      {(!form.inherited || saved.inherited) && <SettingsSection title="Permitted gateways"
        description={`Current sensitivity is ${sensitivityLabels[form.sensitivity]}. Saving an override approves these gateway types at this sensitivity. Platform and gateway ceilings still apply.`}>
        {form.approvedSensitivity && form.approvedSensitivity !== form.sensitivity && <Alert tone="warning">The last approval was for {form.approvedSensitivity}. A higher sensitivity requires fresh approval.</Alert>}
        {canEdit && form.approvedSensitivity && form.approvedSensitivity !== form.sensitivity && <Button onClick={() => edit({})}>Review at current sensitivity</Button>}
        <Switch label="Personal gateways" checked={form.personal} disabled={disabled || form.audience === "managed"} onCheckedChange={(personal) => edit({ personal })} />
        <Switch label="Team gateways" checked={form.team} disabled={disabled} onCheckedChange={(team) => edit({ team })} />
        <Switch label="Platform gateways" checked={form.platform} disabled={disabled} onCheckedChange={(platform) => edit({ platform })} />
      </SettingsSection>}
    </SettingsPage>
  );
}

function Recipients({ teams, value, disabled, change }: { teams: boolean; value: string[]; disabled: boolean; change: (v: string[]) => void }) {
  const [search, setSearch] = useState("");
  const q = useDebounced(search.trim());
  const query = useQuery({
    queryKey: ["admin", "catalog-recipients", teams, q],
    queryFn: async () => {
      const params = { query: { q: q || undefined, limit: 100, status: "active" as const } };
      return teams
        ? unwrap(await api.GET("/v1/admin/teams", { params })).items.map(({ team }) => ({ value: team.id, label: team.name }))
        : unwrap(await api.GET("/v1/admin/users", { params })).items.map((u) => ({ value: u.id, label: u.email }));
    },
  });
  const options = query.data ?? [];
  const missing = value.filter((v) => !options.some((o) => o.value === v)).map((v) => ({ value: v, label: v }));
  return (
    <Field label={teams ? "Teams" : "Users"} error={query.error ? "Search failed. Try again." : undefined}>
      <Combobox multiple filter={null} items={[...options, ...missing]} value={value} disabled={disabled} onValueChange={change} onInputValueChange={setSearch} placeholder="Search by name" />
    </Field>
  );
}
