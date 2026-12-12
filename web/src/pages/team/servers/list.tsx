/*
 * A team's MCP servers: a ListPage (search in ?q=, filtered by the server)
 * with each server's host, health, catalog state and what it offers. Editors
 * and above add servers on a form page (?form=new); members and platform
 * staff read. Owners and admins can ask again for a rejected server's
 * review, or make it private, from its row menu.
 */
import { useInfiniteQuery } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { Plus, Server } from "lucide-react";
import { useState } from "react";
import { api, type Schemas, unwrap } from "../../../api/client";
import { teamServersKey } from "../../../api/queries";
import { AddServerForm } from "../../../components/servers/add-server-form";
import { type McpServer, publishStateLabels } from "../../../components/servers/labels";
import { PublishDialog, publishBlocked, UnpublishDialog } from "../../../components/servers/publish-dialogs";
import { TransfersCard } from "../../../components/servers/transfers-card";
import { authenticationFilter } from "@/components/servers/search-filters";
import { serverColumns } from "../../../components/servers/server-columns";
import { useFormParam } from "../../../components/templates/form-page";
import { ListPage, useListFilters } from "../../../components/templates/list-page";
import { terms } from "../../../lib/terms";
import { Button } from "@/components/ui/button/button";
import type { Facet } from "@/components/ui/filter-bar/filter-bar";
import { one, useDebounced } from "../../admin/hooks";
import { ReadOnlyNotice } from "../access";
import { useTeam } from "../common";
import { ArchivedNotice } from "../layout";

/** What an MCP server is, for the empty list. */
export const whatIsAServer =
  "An MCP server offers tools, resources and prompts to AI clients. Register one to check its health and discover what it offers.";

type PublishState = McpServer["publishState"];

/** Catalog state (?publishState=pending, the link of "servers waiting for review"). */
const facets: Facet<McpServer>[] = [
  {
    id: "publishState",
    label: "Catalog",
    type: "toggle",
    allLabel: "All",
    options: (["pending", "published", "rejected", "private"] as PublishState[]).map((v) => ({ value: v, label: publishStateLabels[v] })),
  },
  authenticationFilter,
];

export function TeamServersPage() {
  const { slug, team, role, canEdit, isManager, archived } = useTeam();
  const form = useFormParam();
  const [dialog, setDialog] = useState<{ server: McpServer; kind: "publish" | "unpublish" } | null>(null);
  const manage = isManager && !archived;
  const { query, values } = useListFilters(facets);
  const publishState = one(values, "publishState") as PublishState | "";
  const authMode = one(values, "authMode") as Schemas["McpServerAuthMode"] | "";
  const q = useDebounced(query.trim());
  const servers = useInfiniteQuery({
    queryKey: [...teamServersKey(slug), "list", q, publishState, authMode],
    queryFn: async ({ pageParam }) =>
      unwrap(await api.GET("/v1/teams/{team}/mcp-servers", { params: {
        path: { team: slug },
        query: { q: q || undefined, publishState: publishState || undefined, authMode: authMode || undefined, cursor: pageParam, limit: 50 },
      } })),
    initialPageParam: undefined as string | undefined,
    getNextPageParam: (last) => last.nextCursor ?? undefined,
  });
  const items = servers.data?.pages.flatMap((p) => p.items) ?? [];
  const link = (x: McpServer) => <Link to="/teams/$team/servers/$serverId" params={{ team: slug, serverId: x.id }} />;
  const add = canEdit && (
    <Button onClick={() => form.open("new")}>
      <Plus aria-hidden /> Add server
    </Button>
  );
  return (
    <>
      <ListPage<McpServer>
        id="team-servers"
        title={terms.mcpServers}
        description={`Servers run by ${team.name} stay private until published to the catalog.`}
        primaryAction={add}
        notices={
          <>
            <ArchivedNotice />
            <ReadOnlyNotice what="the team's servers" change="add and change them" />
            <TransfersCard team={slug} owner={role === "owner" && !archived} manager={isManager} />
          </>
        }
        caption={terms.mcpServers}
        columns={serverColumns(link)}
        data={items}
        getRowId={(x) => x.id}
        rowLabel={(x) => x.name}
        facets={facets}
        search={{ label: "Search servers", placeholder: "Name, slug or URL" }}
        manual
        loading={servers.isLoading}
        error={servers.error}
        onRetry={() => void servers.refetch()}
        rowActions={(x) => [
          { label: "Open", render: link(x) },
          { label: "Capabilities", render: <Link to="/teams/$team/servers/$serverId" params={{ team: slug, serverId: x.id }} search={{ tab: "capabilities" }} /> },
          { label: "Settings", hidden: !canEdit, render: <Link to="/teams/$team/servers/$serverId" params={{ team: slug, serverId: x.id }} search={{ tab: "settings" }} /> },
          ...rejectedActions(x, manage, (kind) => setDialog({ server: x, kind })),
        ]}
        empty={
          q || publishState || authMode
            ? { icon: <Server />, title: "No servers match." }
            : { icon: <Server />, title: "No MCP servers yet.", description: whatIsAServer, action: add || undefined }
        }
        tableProps={{
          loadMore: { hasMore: Boolean(servers.hasNextPage), loading: servers.isFetchingNextPage, onLoadMore: () => void servers.fetchNextPage() } }}
      />
      {canEdit && form.id === "new" && <AddServerForm team={slug} onClose={form.close} />}
      {dialog?.kind === "publish" && <PublishDialog server={dialog.server} onClose={() => setDialog(null)} />}
      {dialog && <UnpublishDialog server={dialog.server} open={dialog.kind === "unpublish"} onClose={() => setDialog(null)} />}
    </>
  );
}

/** A rejected server's way on (owners and admins): ask for a review again, or make it private. */
function rejectedActions(x: McpServer, manage: boolean, open: (kind: "publish" | "unpublish") => void) {
  if (!manage || x.publishState !== "rejected") return [];
  const blocked = publishBlocked(x);
  return [
    {
      label: x.effectivePublishPolicy === "self_publish" ? "Publish\u2026" : "Request review again\u2026",
      disabled: Boolean(blocked),
      disabledReason: blocked,
      onSelect: () => open("publish"),
    },
    { label: "Make private\u2026", onSelect: () => open("unpublish") },
  ];
}
