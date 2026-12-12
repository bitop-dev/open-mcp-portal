import { useQuery } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { ClipboardCheck } from "lucide-react";
import { approvalTabs } from "@/lib/tabs";
import { PageTabs, useUrlTab } from "@/components/page-tabs";
import { EmptyState } from "@/components/ui/empty-state/empty-state";
import { StatusBadge } from "@/components/ui/badge/badge";
import { Time } from "@/components/ui/time/time";
import { approvalsQuery } from "../../api/approvals";
import { PagerBar, useCursorPager } from "../../components/pager";
import { PageSkeleton } from "../../components/page-skeleton";
import { ErrorAlert } from "@/components/ui/alert/alert";
import { Card } from "@/components/ui/card/card";
import { Stack } from "@/components/ui/layout/layout";
import { PageHeader } from "@/components/ui/page-header/page-header";
import s from "../shared.module.css";
import a from "./approvals.module.css";

export function ApprovalsPage() {
  const [view, setView] = useUrlTab(approvalTabs);
  return <Stack gap={6} className={s.page}>
    <PageHeader title="Approvals" description="Review exact tool-call requests, or follow requests you control. Approval never grants access to a tool." />
    <PageTabs label="Approval queues" value={view} onValueChange={setView} crumb="none" tabs={[
      { value: "actionable", label: "Actionable", content: <Queue view="actionable" /> },
      { value: "requested", label: "Requested", content: <Queue view="requested" /> },
    ]} />
  </Stack>;
}
function Queue({ view }: { view: "actionable" | "requested" }) {
  const pager = useCursorPager();
  const query = useQuery(approvalsQuery(view, pager.cursor));
  if (query.isLoading) return <PageSkeleton />;
  if (query.error) return <ErrorAlert error={query.error} title="Couldn't load approvals" onRetry={() => void query.refetch()} />;
  const page = query.data;
  return <Stack gap={4}>
    {page?.items.length ? <p className={s.note}>
      {view === "actionable"
        ? "Requests you can act on now. Eligibility is checked again when you decide."
        : "Requests made by you or service accounts you control."}{" "}
      Open a request to review its receipt; previews are never shown in this queue.
    </p> : null}
    {page?.items.length === 0 && <EmptyState className={s.emptyPanel} icon={<ClipboardCheck />} title={`No ${view} approvals.`}
      description={view === "actionable" ? "Tool calls waiting for your review will appear here." : "Track calls requested by you or your service accounts here."} />}
    {page?.items.map((r) => <Card key={r.id} title={<Link to="/approvals/$approvalId" params={{ approvalId: r.id }} search={{ tab: view === "actionable" ? undefined : view }}>{r.exposedName}</Link>}>
      <div className={a.summary}>
        <StatusBadge tone={r.stale || r.status === "pending" ? "warning" : "neutral"}>{r.status === "used" ? "Authorization spent" : r.status}{r.stale ? " · Stale" : ""}</StatusBadge>
        <span>{r.toolClass ?? "Unclassified"}</span>
        <span>Expires <Time value={r.expiresAt} /></span>
      </div>
      <p className={s.secondary}>{r.requesterKind === "user" ? "User" : "Service account"}: {r.requesterId}</p>
    </Card>)}
    <PagerBar pager={pager} pageSize={25} shown={page?.items.length ?? 0} nextCursor={page?.nextCursor} label="Approval pages" />
  </Stack>;
}
