import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { plural } from "@/lib/format";
import { KeyRound } from "lucide-react";
import { accessRequestTabs } from "@/lib/tabs";
import { PageTabs, useUrlTab } from "@/components/page-tabs";
import { EmptyState } from "@/components/ui/empty-state/empty-state";
import { StatusBadge } from "@/components/ui/badge/badge";
import { Time } from "@/components/ui/time/time";
import { useState } from "react";
import { accessRequestsKey, accessRequestsQuery, createAccessRequest, requestableQuery, type RequestableGateway } from "../../api/access-requests";
import { FormDialog } from "../../components/form-dialog";
import { PagerBar, useCursorPager } from "../../components/pager";
import { PageSkeleton } from "../../components/page-skeleton";
import { useCurrentUser } from "../../session";
import { Alert, ErrorAlert } from "@/components/ui/alert/alert";
import { Button } from "@/components/ui/button/button";
import { Card } from "@/components/ui/card/card";
import { Field } from "@/components/ui/field/field";
import { NativeSelect, Textarea } from "@/components/ui/input/input";
import { Stack } from "@/components/ui/layout/layout";
import { PageHeader } from "@/components/ui/page-header/page-header";
import s from "../shared.module.css";

export function AccessRequestsPage() {
  const [view, setView] = useUrlTab(accessRequestTabs);
  return <Stack gap={6} className={s.page}>
    <PageHeader
      title="Gateway access requests"
      description="Request a shared gateway or review requests you manage. Tool scopes, credentials and approvals still apply."
    />
    <PageTabs label="Gateway access queues" value={view} onValueChange={setView} crumb="none" tabs={[
      { value: "discover", label: "Request access", content: <Discover /> },
      { value: "requested", label: "My requests", content: <Queue view="requested" /> },
      { value: "review", label: "Review requests", content: <Queue view="review" /> },
    ]} />
  </Stack>;
}

function Discover() {
  const pager = useCursorPager();
  const query = useQuery(requestableQuery(pager.cursor));
  const [target, setTarget] = useState<RequestableGateway>();
  if (query.isLoading) return <PageSkeleton />;
  if (query.error) return <ErrorAlert error={query.error} title="Couldn't load requestable gateways" onRetry={() => void query.refetch()} />;
  return <Stack gap={4}>
    {query.data?.items.length === 0
      ? <EmptyState className={s.emptyPanel} icon={<KeyRound />} title="No gateways are accepting access requests." description="Only gateways that administrators make discoverable appear here." />
      : <p className={s.note}>Only discoverable platform gateways appear here. Listing a gateway does not grant access to it.</p>}
    {query.data?.items.map((g) => <Card key={g.id} title={g.name} description={g.description} actions={<Button aria-label={`Request access to ${g.name}`} onClick={() => setTarget(g)}>Request access</Button>} />)}
    <PagerBar pager={pager} pageSize={25} shown={query.data?.items.length ?? 0} nextCursor={query.data?.nextCursor} label="Requestable gateway pages" />
    {target && <RequestDialog key={target.id} gateway={target} onClose={() => setTarget(undefined)} />}
  </Stack>;
}

export function RequestDialog({ gateway, onClose }: { gateway: RequestableGateway; onClose: () => void }) {
  const me = useCurrentUser();
  const qc = useQueryClient();
  const [reason, setReason] = useState("");
  const [team, setTeam] = useState("");
  const [submitted, setSubmitted] = useState(false);
  const teams = me.teams.filter((t) => t.status === "active" && ["owner", "admin"].includes(t.role));
  const mutation = useMutation({
    mutationFn: createAccessRequest,
    onSuccess: () => { void qc.invalidateQueries({ queryKey: accessRequestsKey }); onClose(); },
  });
  const busy = mutation.isPending;
  return <FormDialog title={`Request access to ${gateway.name}`}
    description="Your reason is private to you and current reviewers. At most 10 requests can be pending; after a denial, wait 24 hours before requesting the same access again."
    onClose={onClose} busy={busy} closeDisabled={busy} submitLabel="Submit access request" onSubmit={() => {
    setSubmitted(true);
    if (!busy && reason.trim()) mutation.mutate({ gatewayId: gateway.id, reason: reason.trim(), ...(team ? { teamId: team } : {}) });
  }}>
    <Field label="Request for"><NativeSelect value={team} disabled={busy} onChange={(e) => setTeam(e.target.value)}>
      <option value="">Myself</option>{teams.map((t) => <option key={t.id} value={t.id}>{t.name} (whole team)</option>)}
    </NativeSelect></Field>
    {team && <Alert tone="warning">A team grant covers all current and future members and the team's service accounts, not just you.</Alert>}
    <Field label="Reason" description="Required, up to 1000 characters. Do not enter passwords, API keys or other secrets." error={submitted && !reason.trim() ? "Enter why you need access." : undefined}>
      <Textarea required maxLength={1000} value={reason} disabled={busy} onChange={(e) => setReason(e.target.value)} />
    </Field>
    <ErrorAlert error={mutation.error} title="Couldn't request access" />
    {mutation.isSuccess && <p role="status">Request submitted. Follow it under My requests.</p>}
  </FormDialog>;
}

function Queue({ view }: { view: "requested" | "review" }) {
  const pager = useCursorPager();
  const query = useQuery(accessRequestsQuery(view, pager.cursor));
  if (query.isLoading) return <PageSkeleton />;
  if (query.error) return <ErrorAlert error={query.error} title="Couldn't load access requests" onRetry={() => void query.refetch()} />;
  return <Stack gap={4}>
    {view === "review" && <p>{plural(query.data?.pendingReviewCount ?? 0, "pending request")} you can review now. Eligibility is checked again when deciding. Stewardship grants no direct gateway or administration access.</p>}
    {query.data?.items.length === 0 && <EmptyState className={s.emptyPanel} icon={<KeyRound />} title={`No ${view === "review" ? "reviewable" : "submitted"} access requests.`} />}
    {query.data?.items.map((r) => <Card key={r.id} title={<Link to="/access-requests/$requestId" params={{ requestId: r.id }} search={{ tab: view }}>{r.gatewayName}</Link>}>
      <p><StatusBadge tone={r.status === "pending" ? "warning" : "neutral"}>{r.status}</StatusBadge> · {r.subjectKind === "team" ? r.teamName : r.requesterName || "Personal access"}</p>
      <p className={s.note}>Requested <Time value={r.createdAt} />. Open the private request to read its reason and decision.</p>
    </Card>)}
    <PagerBar pager={pager} pageSize={25} shown={query.data?.items.length ?? 0} nextCursor={query.data?.nextCursor} label="Access request pages" />
  </Stack>;
}
