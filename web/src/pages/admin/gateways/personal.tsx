import { useInfiniteQuery, useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { useState } from "react";
import { api, ifMatch, type Schemas, unwrap } from "@/api/client";
import { PageSkeleton } from "@/components/page-skeleton";
import { sensitivities, sensitivityLabels } from "@/components/servers/governance";
import { isRevisionConflict, useRevisionForm } from "@/components/templates/revision-form";
import { SettingsPage, SettingsSection } from "@/components/templates/settings-page";
import { Alert, ErrorAlert } from "@/components/ui/alert/alert";
import { Button } from "@/components/ui/button/button";
import { Card } from "@/components/ui/card/card";
import { EnabledBadge } from "@/components/servers/badges";
import { ListPage, useListFilters } from "@/components/templates/list-page";
import { Badge } from "@/components/ui/badge/badge";
import { CellText } from "@/components/ui/data-table/data-table";
import { Dialog, DialogClose } from "@/components/ui/dialog/dialog";
import { Field } from "@/components/ui/field/field";
import { Input, NativeSelect, Textarea } from "@/components/ui/input/input";
import { Stack } from "@/components/ui/layout/layout";
import { NumberInput } from "@/components/ui/number-input/number-input";
import { PageHeader } from "@/components/ui/page-header/page-header";
import { Switch } from "@/components/ui/switch/switch";
import { TextLink } from "@/components/ui/text-link/text-link";
import { toast } from "@/components/ui/toast/toast";
import s from "../../shared.module.css";
import { useDebounced, useIsPlatformAdmin } from "../hooks";

type Settings = Schemas["PersonalGatewaySettings"];
type Inspection = Schemas["PersonalInspection"];
type Action = Schemas["PersonalModeration"]["action"];
const settingsKey = ["admin", "personal-gateways", "settings"];

export function AdminPersonalGatewaysPage() {
  const canEdit = useIsPlatformAdmin();
  const query = useQuery({
    queryKey: settingsKey,
    queryFn: async () => unwrap(await api.GET("/v1/admin/settings/personal-gateways")),
  });
  return (
    <Stack gap={6} className={s.page}>
      <PageHeader title="Personal gateways" description="Set creation limits and control which catalog servers people can use in their own gateways." />
      {query.isLoading ? <PageSkeleton /> : query.data ? <Defaults saved={query.data} canEdit={canEdit} /> :
        <ErrorAlert error={query.error} title="Couldn't load gateway settings" onRetry={() => void query.refetch()} />}
      {canEdit && <Inspections />}
    </Stack>
  );
}

function Defaults({ saved, canEdit }: { saved: Settings; canEdit: boolean }) {
  const qc = useQueryClient();
  const { revision: version, ...defaults } = saved;
  const [form, setForm, revision] = useRevisionForm({ ...defaults, perUserLimit: String(defaults.perUserLimit) }, version);
  const edit = (patch: Partial<typeof form>) => setForm({ ...form, ...patch });
  const perUserLimit = Number(form.perUserLimit);
  const invalid = !Number.isInteger(perUserLimit) || perUserLimit < 1 || perUserLimit > 1000;
  const badPrefix = !/^[a-z][a-z0-9]{0,15}$/.test(form.namespace);
  const save = useMutation({
    mutationFn: async () => unwrap(await api.PUT("/v1/admin/settings/personal-gateways", { params: { header: ifMatch(version) }, body: { ...form, perUserLimit, revision: version } })),
    onError: (err) => { if (isRevisionConflict(err)) void qc.invalidateQueries({ queryKey: settingsKey }); },
    onSuccess: (value) => {
      qc.setQueryData(settingsKey, value);
      void qc.invalidateQueries();
      toast.success("Gateway settings saved");
    },
  });
  return (
    <SettingsPage revision={revision} dirty={revision.edited} saving={save.isPending} canEdit={canEdit} error={save.error} onDiscard={revision.discardMine}
      onSave={() => save.mutate()} saveDisabled={invalid || badPrefix}>
      <SettingsSection title="Creation" description="Turning off creation or lowering the quota leaves existing gateways intact.">
        <Switch label="Allow personal gateway creation" disabled={!canEdit} checked={form.creationEnabled} onCheckedChange={(creationEnabled) => edit({ creationEnabled })} />
        <Field label="Gateways per user" description="Disabled and suspended gateways count toward this limit." error={invalid ? "Enter a whole number from 1 to 1,000." : undefined}>
          <NumberInput disabled={!canEdit} value={form.perUserLimit} maximumFractionDigits={0} onValueChange={(v) => edit({ perUserLimit: v })} />
        </Field>
        <Field label="URL namespace" description={`New endpoints use /mcp/${form.namespace}/<owner>/<slug>. Existing URLs stay the same.`}
          error={badPrefix ? "Start with a lowercase letter and use up to 16 lowercase letters or digits." : undefined}>
          <Input disabled={!canEdit} maxLength={16} value={form.namespace} onChange={(e) => edit({ namespace: e.target.value })} />
        </Field>
      </SettingsSection>
      <SettingsSection title="Catalog access" description="Changes take effect for existing selections. Review individual overrides in MCP servers under Publishing & access.">
        <Field label="Maximum personal sensitivity" description="Applies even when a server has an explicit override.">
          <NativeSelect disabled={!canEdit} value={form.personalCeiling} onChange={(e) => edit({ personalCeiling: e.target.value as Settings["personalCeiling"] })}>
            {sensitivities.map((v) => <option key={v} value={v}>{sensitivityLabels[v]}</option>)}
          </NativeSelect>
        </Field>
        <Field label="Default catalog audience" description="Personal and team use of confidential and restricted catalog servers requires explicit approval.">
          <NativeSelect disabled={!canEdit} value={form.defaultAudience} onChange={(e) => edit({ defaultAudience: e.target.value as Settings["defaultAudience"] })}>
            <option value="everyone">Everyone</option>
            <option value="managed">Managed gateways only</option>
          </NativeSelect>
        </Field>
      </SettingsSection>
    </SettingsPage>
  );
}

function Inspections() {
  const [selected, setSelected] = useState<Inspection>();
  const { query: search } = useListFilters();
  const q = useDebounced(search.trim());
  const list = useInfiniteQuery({
    queryKey: ["admin", "personal-gateways", "list", q],
    queryFn: async ({ pageParam }) => unwrap(await api.GET("/v1/admin/personal-gateways", { params: { query: { q: q || undefined, limit: 50, cursor: pageParam } } })),
    initialPageParam: undefined as string | undefined,
    getNextPageParam: (last) => last.nextCursor ?? undefined,
  });
  return (
    <Card title="Gateway oversight" description="Inspect selections and recent calls. Only the owner can connect or edit capabilities.">
      <ListPage<Inspection> id="admin-personal-gateways" caption="Personal gateway oversight"
        search={{ label: "Search personal gateways", placeholder: "Name, slug or owner email" }} manual
        data={list.data?.pages.flatMap((p) => p.items) ?? []} getRowId={(g) => g.id} rowLabel={(g) => g.name}
        loading={list.isLoading} error={list.error} onRetry={() => void list.refetch()}
        tableProps={{ loadMore: { hasMore: Boolean(list.hasNextPage), loading: list.isFetchingNextPage, onLoadMore: () => void list.fetchNextPage() } }}
        empty={{ title: q ? "No matching personal gateways." : "No personal gateways yet." }}
        columns={[
            { id: "name", header: "Gateway", rowHeader: true, cell: (g) => <CellText primary={g.name} secondary={g.ownerEmail} wrap="anywhere" /> },
            { id: "status", header: "Status", cell: (g) => g.suspensionReason ? <Badge tone="warning">Suspended</Badge> : <EnabledBadge enabled={g.enabled} /> },
            { id: "selections", header: "Selected", cell: (g) => g.selections.length },
            { id: "actions", header: "Actions", cell: (g) => <Button variant="secondary" onClick={() => setSelected(g)}>Inspect</Button> },
          ]} />
      {selected && <Moderation gateway={selected} close={() => setSelected(undefined)} />}
    </Card>
  );
}

function Moderation({ gateway: g, close }: { gateway: Inspection; close: () => void }) {
  const qc = useQueryClient();
  const [action, setAction] = useState<Action>(g.suspensionReason ? "release" : "suspend");
  const [reason, setReason] = useState("");
  const save = useMutation({
    mutationFn: async () => unwrap(await api.PUT("/v1/admin/personal-gateways/{gatewayId}/moderation", {
      params: { path: { gatewayId: g.id }, header: ifMatch(g.revision) }, body: { action, reason: reason.trim() },
    })),
    onSuccess: () => {
      close();
      void qc.invalidateQueries();
      toast.success(action === "delete" ? "Gateway deleted" : action === "release" ? "Suspension lifted" : "Gateway suspended");
    },
  });
  return (
    <Dialog open onOpenChange={(open) => { if (!open) close(); }} title={g.name} description={g.ownerEmail} footer={<>
      <DialogClose>Cancel</DialogClose>
      <Button variant={action === "delete" ? "danger" : "primary"} disabled={!reason.trim() || isRevisionConflict(save.error)} loading={save.isPending} onClick={() => save.mutate()}>
        {action === "delete" ? "Permanently delete gateway" : action === "release" ? "Lift suspension" : "Suspend gateway"}
      </Button>
    </>}>
      <Stack gap={4}>
        <TextLink render={<Link to="/admin/calls" search={{ gateway: g.id }} />}>View calls</TextLink>
        <Card title="Selected capabilities">{g.selections.length ? <ul>{g.selections.map((name, i) => <li key={i}>{name}</li>)}</ul> : "None selected"}</Card>
        {g.suspensionReason && <Alert tone="warning" title="Suspended">{g.suspensionReason}</Alert>}
        <Field label="Administrative action">
          <NativeSelect value={action} onChange={(e) => { setAction(e.target.value as Action); setReason(""); }}>
            {g.suspensionReason ? <option value="release">Lift suspension</option> : <option value="suspend">Suspend</option>}
            <option value="delete">Delete permanently</option>
          </NativeSelect>
        </Field>
        <Alert tone="warning">{action === "delete" ? "This immediately removes the gateway and its selections. This cannot be undone." :
          action === "release" ? "The gateway stays off until the owner enables it." : "Clients lose access immediately. The owner cannot turn the gateway back on."}</Alert>
        <Field label="Reason" description="Recorded in the audit log. The owner sees the suspension reason.">
          <Textarea maxLength={500} value={reason} onChange={(e) => setReason(e.target.value)} />
        </Field>
        {isRevisionConflict(save.error) ? (
          <Alert tone="warning">This gateway changed. Close this dialog and inspect it again before applying an action.</Alert>
        ) : save.error && <ErrorAlert error={save.error} title="Couldn't apply this action" />}
      </Stack>
    </Dialog>
  );
}
