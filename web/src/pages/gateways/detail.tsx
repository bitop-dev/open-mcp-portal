/*
 * A gateway the person can use (/gateways/$gatewayId): why they have
 * access, the capabilities it offers them right now (their role and each
 * capability's availability already applied), the accounts some of them
 * need (connected or not, with Connect), and how to connect a client.
 */
import { useQuery } from "@tanstack/react-query";
import { Link, useParams } from "@tanstack/react-router";
import { ListTree, Network } from "lucide-react";
import { myGatewayQuery } from "../../api/queries";
import { CapabilityList } from "../../components/gateways/capability-list";
import { ConnectSection } from "../../components/gateways/connect";
import { capabilityCount, isResourceKind } from "../../components/gateways/labels";
import { isNotFound, NotFoundState } from "../../components/not-found";
import { PageSkeleton } from "../../components/page-skeleton";
import { NeededAccountsCard } from "../../components/providers/needed-accounts";
import { untrustedText } from "../../components/servers/labels";
import { PageActions } from "../../components/templates/page-actions";
import { useCurrentUser } from "../../session";
import { CaptureBadge, capturedNotice } from "../../components/capture";
import { Alert, ErrorAlert } from "@/components/ui/alert/alert";
import { Card } from "@/components/ui/card/card";
import { FactsLine } from "@/components/ui/description-list/description-list";
import { EmptyState } from "@/components/ui/empty-state/empty-state";
import { Stack } from "@/components/ui/layout/layout";
import { PageHeader } from "@/components/ui/page-header/page-header";
import s from "../shared.module.css";
import { AccessBadges } from "./list";

export function MyGatewayPage() {
  const { gatewayId } = useParams({ from: "/app/gateways/$gatewayId" });
  const me = useCurrentUser();
  const detail = useQuery(myGatewayQuery(gatewayId));
  if (detail.isLoading) return <PageSkeleton />;
  if (isNotFound(detail.error)) return <NotFoundState what="gateway" />;
  if (!detail.data) return <ErrorAlert error={detail.error} title="Couldn't load this gateway" onRetry={() => void detail.refetch()} />;
  const { gateway, capabilities } = detail.data;
  const mine = gateway.teamSlug && me.teams.some((t) => t.slug === gateway.teamSlug);
  return (
    <Stack gap={6} className={s.page}>
      <PageHeader
        title={gateway.name}
        meta={
          <span className={s.badges}>
            <AccessBadges gateway={gateway} />
            {gateway.capturesPayloads && <CaptureBadge label="Records what you send" />}
          </span>
        }
        description={gateway.description || undefined}
        facts={
          <FactsLine
            items={[
              { label: "From", value: gateway.ownerKind === "team" ? (gateway.teamName ?? "Team") : gateway.ownerKind === "personal" ? "Personal" : "Platform" },
              { label: "Offers you", value: capabilityCount(capabilities.length) },
            ]}
          />
        }
        actions={
          gateway.ownerKind === "personal" ? (
            <PageActions secondary={[{ label: "Manage gateway", render: <Link to="/gateways/personal/$gatewayId" params={{ gatewayId: gateway.id }} /> }]} />
          ) : mine && gateway.teamSlug ? (
            <PageActions
              secondary={[{ label: "Open in your team", icon: <Network aria-hidden />, render: <Link to="/teams/$team/gateways/$gatewayId" params={{ team: gateway.teamSlug, gatewayId: gateway.id }} /> }]}
            />
          ) : undefined
        }
      />
      {gateway.capturesPayloads && (
        <Alert tone="warning" title="This gateway records what you send">
          {capturedNotice}
        </Alert>
      )}
      <ConnectSection personal={gateway.ownerKind === "personal"} slug={gateway.slug} url={gateway.url} />
      <NeededAccountsCard caps={capabilities} returnTo={`/gateways/${gateway.id}`} />
      <Card
        title="What it offers you"
        description={
          capabilities.some((c) => isResourceKind(c.kind))
            ? "Clients see tools and prompts as server__name, and resources as omp://server/uri (a template's {variables} are filled in by the client). Only what you may use right now is listed."
            : "Clients see each one as server__name. Only what you may use right now is listed."
        }
      >
        {capabilities.length === 0 ? (
          <EmptyState
            size="compact"
            icon={<ListTree />}
            title="Nothing for you right now."
            description={
              gateway.ownerKind === "personal"
                ? "Check your selection in Manage gateway. Only approved, available capabilities appear here."
                : "The gateway offers you no capabilities at the moment: none are selected, they need a higher team role, or their servers are unavailable."
            }
          />
        ) : (
          <Stack gap={4}>
            <Alert tone="info">{untrustedText}</Alert>
            <CapabilityList items={capabilities} availability={false} connections />
          </Stack>
        )}
      </Card>
    </Stack>
  );
}
