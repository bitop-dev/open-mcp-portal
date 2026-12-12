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
import { isRevisionConflict, useRevisionForm } from "@/components/templates/revision-form";
import { raises, sensitivityLabels } from "./governance";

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
  // Sensitivity belongs to the server and can change independently of the policy.
  const { revision: version, ...policy } = saved;
  const [form, setForm, revision] = useRevisionForm(
    { ...policy, groupNames: policy.groupNames.join("\n") },
    `${version}:${saved.sensitivity}`,
    { choices: { sensitivity: sensitivityLabels, approvedSensitivity: sensitivityLabels } },
  );
  const edit = (change: Partial<typeof form>) => setForm({ ...form, ...change });
  const selected = form.audience === "selected";
  const disabled = !canEdit || form.inherited;
  const names = form.groupNames.split("\n").map((g) => g.trim()).filter(Boolean);
  const save = useMutation({
    mutationFn: async () => {
      const body = selected ? { ...form, groupNames: names } : { ...form, groupNames: [], userIds: [], teamIds: [] };
      return unwrap(await api.PUT("/v1/admin/mcp-servers/{serverId}/catalog-access", { params: { path: { serverId }, header: ifMatch(version) }, body: { ...body, revision: version } }));
    },
    onError: (err) => { if (isRevisionConflict(err)) void qc.invalidateQueries({ queryKey: accessKey(serverId) }); },
    onSuccess: (value) => {
      qc.setQueryData(accessKey(serverId), value);
      void qc.invalidateQueries();
      toast.success("Catalog access saved");
    },
  });
  return (
    <SettingsPage guard={{ samePath: true }} revision={revision} dirty={revision.edited} saving={save.isPending} canEdit={canEdit} error={save.error} onDiscard={revision.discardMine} onSave={() => save.mutate()}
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
              <Textarea value={form.groupNames} disabled={disabled} onChange={(e) => edit({ groupNames: e.target.value })} />
            </Field>
          </>}
        </>}
      </SettingsSection>
      {(!form.inherited || saved.inherited) && <SettingsSection title="Permitted gateways"
        description={`Current sensitivity is ${sensitivityLabels[form.sensitivity]}. Saving an override approves these gateway types at this sensitivity. Platform and gateway ceilings still apply.`}>
        {form.approvedSensitivity && raises(form.approvedSensitivity, form.sensitivity) && (
          <Alert tone="warning">The last approval was for {sensitivityLabels[form.approvedSensitivity]}. A higher sensitivity requires fresh approval.</Alert>
        )}
        {canEdit && form.approvedSensitivity && raises(form.approvedSensitivity, form.sensitivity) && <Button onClick={() => edit({ approvedSensitivity: form.sensitivity })}>Review at current sensitivity</Button>}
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
  const [labels, setLabels] = useState(new Map<string, string>());
  const selectedLabels = new Map(labels);
  for (const option of options) if (value.includes(option.value)) selectedLabels.set(option.value, option.label);
  if (value.some((id) => labels.get(id) !== selectedLabels.get(id))) setLabels(selectedLabels);
  return (
    <Field label={teams ? "Teams" : "Users"} error={query.error ? "Search failed. Try again." : undefined}>
      <Combobox multiple filter={null} items={options} chipLabels={selectedLabels} value={value} disabled={disabled} onValueChange={change} onInputValueChange={setSearch} placeholder="Search by name" />
    </Field>
  );
}
