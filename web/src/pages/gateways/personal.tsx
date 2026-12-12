import { useInfiniteQuery, useQuery } from "@tanstack/react-query";
import { Link, useParams } from "@tanstack/react-router";
import { Network, Plus } from "lucide-react";
import { api, unwrap } from "../../api/client";
import { personalGatewaysKey, personalGatewayQuery } from "../../api/queries";
import { CreateGatewayForm } from "../../components/gateways/create-gateway-form";
import { gatewayColumns } from "../../components/gateways/gateway-columns";
import { type Gateway, whatIsAPersonalGateway } from "../../components/gateways/labels";
import { useFormParam } from "../../components/templates/form-page";
import { ListPage, useListFilters } from "../../components/templates/list-page";
import { Button } from "@/components/ui/button/button";
import { NARROW_QUERY, useMediaQuery } from "@/lib/bitop-utils";
import { useDebounced } from "../admin/hooks";
import { GatewayRecord } from "../../components/gateways/gateway-record";
import { readOnly } from "../../components/gateways/scope";
import { isNotFound, NotFoundState } from "../../components/not-found";
import { PageSkeleton } from "../../components/page-skeleton";
import { ErrorAlert } from "@/components/ui/alert/alert";

export function PersonalGatewaysPage() {
  const form = useFormParam();
  const { query } = useListFilters();
  const narrow = useMediaQuery(NARROW_QUERY);
  const q = useDebounced(query.trim());
  const gateways = useInfiniteQuery({
    queryKey: [...personalGatewaysKey, "list", q],
    queryFn: async ({ pageParam }) =>
      unwrap(await api.GET("/v1/me/personal-gateways", { params: { query: { q: q || undefined, cursor: pageParam, limit: 50 } } })),
    initialPageParam: undefined as string | undefined,
    getNextPageParam: (last) => last.nextCursor ?? undefined,
  });
  const items = gateways.data?.pages.flatMap((p) => p.items) ?? [];
  const link = (x: Gateway) => <Link to="/gateways/personal/$gatewayId" params={{ gatewayId: x.id }} />;
  const quota = gateways.data?.pages[0]?.allowance;
  const blocked = quota && (!quota.creationEnabled || quota.used >= quota.perUserLimit);
  const canCreate = gateways.isSuccess && !blocked;
  const description = quota
    ? `${quota.used} of ${quota.perUserLimit} gateways used, including disabled and suspended gateways. Maximum sensitivity: ${quota.personalCeiling}. ${!quota.creationEnabled
      ? "Your administrator has disabled creation." : blocked ? "Delete a gateway to free a slot. An administrator must release a suspended gateway before you can delete it." : ""}`
    : whatIsAPersonalGateway;
  const create = !canCreate ? undefined : (
    <Button onClick={() => form.open("new")}>
      <Plus aria-hidden /> Create personal gateway
    </Button>
  );
  return (
    <>
      <ListPage<Gateway>
        id="personal-gateways"
        title="Personal gateways"
        description={description}
        primaryAction={create}
        caption="Personal gateways"
        columns={gatewayColumns(link, { narrow })}
        data={items}
        getRowId={(x) => x.id}
        rowLabel={(x) => x.name}
        search={{ label: "Search gateways", placeholder: "Name or slug" }}
        manual
        loading={gateways.isLoading}
        error={gateways.error}
        onRetry={() => void gateways.refetch()}
        rowActions={(x) => [
          { label: "Open", render: link(x) },
          { label: "Capabilities", render: <Link to="/gateways/personal/$gatewayId" params={{ gatewayId: x.id }} search={{ tab: "capabilities" }} /> },
          { label: "Settings", render: <Link to="/gateways/personal/$gatewayId" params={{ gatewayId: x.id }} search={{ tab: "settings" }} /> },
        ]}
        empty={q ? { icon: <Network />, title: "No gateways match." } : { icon: <Network />, title: "No gateways yet.", description: quota ? whatIsAPersonalGateway : undefined, action: create }}
        tableProps={{ loadMore: { hasMore: Boolean(gateways.hasNextPage), loading: gateways.isFetchingNextPage, onLoadMore: () => void gateways.fetchNextPage() } }}
      />
      {form.id === "new" && canCreate && <CreateGatewayForm scope={{ kind: "personal" }} onClose={form.close} />}
    </>
  );
}

export function PersonalGatewayPage() {
  const { gatewayId } = useParams({ from: "/app/gateways/personal/$gatewayId" });
  const gateway = useQuery(personalGatewayQuery(gatewayId));
  if (gateway.isLoading) return <PageSkeleton />;
  if (isNotFound(gateway.error)) return <NotFoundState what="gateway" />;
  if (!gateway.data) return <ErrorAlert error={gateway.error} title="Couldn't load this gateway" onRetry={() => void gateway.refetch()} />;
  return <GatewayRecord gateway={gateway.data} scope={{ kind: "personal" }} abilities={{ ...readOnly, canEdit: true }} />;
}
