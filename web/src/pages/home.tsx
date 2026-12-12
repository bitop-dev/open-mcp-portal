/*
 * Home: your teams as compact rows with quick links, and, for platform
 * staff, the way into the admin portal. Someone without a team gets a
 * friendly explanation of what teams are and how to get onto one, with
 * "Request a new team" only when the instance has a request address.
 */
import { useQuery } from "@tanstack/react-query";
import { api, unwrap } from "../api/client";
import { ErrorAlert } from "@/components/ui/alert/alert";
import { EnabledBadge } from "../components/servers/badges";
import { personalGatewaysKey } from "../api/queries";
import { personalConnections } from "../components/layout/nav";
import { Link } from "@tanstack/react-router";
import { ArrowRight, Network, Shield, Users } from "lucide-react";
import { roleLabels } from "../components/roles";
import { useJoinTeamHelp } from "../components/layout/join-team";
import { terms } from "../lib/terms";
import { type Me, useCurrentUser, useInstance } from "../session";
import { Avatar } from "@/components/ui/avatar/avatar";
import { Badge } from "@/components/ui/badge/badge";
import { Button } from "@/components/ui/button/button";
import { Card } from "@/components/ui/card/card";
import { EmptyState } from "@/components/ui/empty-state/empty-state";
import { Item, ItemActions, ItemContent, ItemGroup, ItemMedia, ItemTitle } from "@/components/ui/item/item";
import { Stack } from "@/components/ui/layout/layout";
import { PageHeader } from "@/components/ui/page-header/page-header";
import s from "./shared.module.css";
import styles from "./home.module.css";

export function HomePage() {
  const me = useCurrentUser();
  const instance = useInstance();
  const firstName = me.user.displayName.split(" ")[0] || me.user.displayName || me.user.email;
  const hasTeam = me.teams.length > 0;
  const staff = me.capabilities.platformAdmin || me.capabilities.platformAuditor;

  return (
    <Stack gap={6} className={s.page}>
      <PageHeader
        title={`Welcome, ${firstName}`}
        description={
          hasTeam
            ? `${instance.name} is where your teams register their MCP servers and give people governed access to them.`
            : `${instance.name} lets you build a personal gateway from approved MCP servers. You can get started without a team.`
        }
      />
      <Card title="Personal" description="Build private gateways from approved catalog tools and connect your own clients.">
        <div className={styles.quickActions}>
          <Button render={<Link to="/personal" />}>My workspace <ArrowRight aria-hidden /></Button>
          <Button variant="secondary" render={<Link to="/gateways/personal" search={{ form: "new" }} />}>Create personal gateway</Button>
          <Button variant="secondary" render={<Link to="/catalog" />}>Browse the catalog</Button>
        </div>
      </Card>
      <YourTeams me={me} />
      {staff && <PlatformCard platformAdmin={me.capabilities.platformAdmin} />}
    </Stack>
  );
}

export function PersonalOverview() {
  const gateways = useQuery({
    queryKey: [...personalGatewaysKey, "overview"],
    queryFn: async () => unwrap(await api.GET("/v1/me/personal-gateways", { params: { query: { limit: 3 } } })),
  });
  const quota = gateways.data?.allowance;
  const canCreate = gateways.isSuccess && (!quota || (quota.creationEnabled && quota.used < quota.perUserLimit));
  const usage = quota ? `${quota.used} of ${quota.perUserLimit} gateways used. ${quota.creationEnabled ? "" : "Your administrator has disabled creation."}` : undefined;
  return (
    <Stack gap={6} className={s.page}>
      <PageHeader title="My workspace" description="Only you can connect to your personal gateways. You can also connect to shared gateways under My gateways." />
      <Card
        title="Personal gateways"
        description={usage ?? "Choose approved tools, prompts and resources from the catalog."}
        actions={canCreate && <Button render={<Link to="/gateways/personal" search={{ form: "new" }} />}>Create personal gateway</Button>}
      >
        <Stack gap={4}>
          {quota && <meter className={styles.quota} min={0} max={quota.perUserLimit} value={quota.used} aria-label="Personal gateways used" aria-valuetext={usage} />}
          {gateways.data?.items.length === 0 && (
            <EmptyState size="compact" icon={<Network />} title="No personal gateways yet." description="Browse the catalog to see which tools you can connect." />
          )}
          <ErrorAlert error={gateways.error} title="Couldn't load personal gateways" onRetry={() => void gateways.refetch()} />
          {gateways.data && gateways.data.items.length > 0 && (
            <ItemGroup aria-label="Personal gateways">
              {gateways.data.items.map((g) => (
                <Item key={g.id} variant="outline" size="sm" className={styles.teamRow}>
                  <ItemContent className={styles.teamContent}>
                    <ItemTitle>
                      <Link className={styles.teamLink} to="/gateways/personal/$gatewayId" params={{ gatewayId: g.id }}>{g.name}</Link>
                    </ItemTitle>
                  </ItemContent>
                  {g.suspensionReason ? <Badge tone="warning">Suspended</Badge> : <EnabledBadge enabled={g.enabled} />}
                </Item>
              ))}
            </ItemGroup>
          )}
          <div className={styles.quickActions}>
            <Button variant="secondary" render={<Link to="/gateways/personal" />}>Manage gateways</Button>
            <Button variant="secondary" render={<Link to="/catalog" />}>Browse the catalog</Button>
          </div>
        </Stack>
      </Card>
      <Card title="Connections" description="Use a personal API key for clients that need one. Connect provider accounts for tools that require sign-in.">
        <div className={styles.quickActions}>
          {personalConnections.map((item) => (
            <Button key={item.to} variant="secondary" render={<Link to={item.to} />}>{item.icon} {item.label}</Button>
          ))}
        </div>
      </Card>
    </Stack>
  );
}

function YourTeams({ me }: { me: Me }) {
  const help = useJoinTeamHelp();
  if (me.teams.length === 0) {
    return (
      <Card title="Your teams">
        <EmptyState
          size="compact"
          icon={<Users />}
          title="You aren't on a team yet."
          description={`Teams manage shared gateways and publish MCP servers to the catalog. ${help.text}`}
          action={help.link && (
            <Button variant="secondary" render={<a href={help.link.href} target="_blank" rel="noreferrer" />}>
              {help.link.label}
            </Button>
          )}
        />
      </Card>
    );
  }
  return (
    <Card title="Your teams" description={me.teams.length === 1 ? "1 team" : `${me.teams.length} teams`}>
      <ItemGroup aria-label="Your teams">
        {me.teams.map((t) => (
          <Item key={t.id} variant="outline" size="sm" className={styles.teamRow}>
            <ItemMedia>
              <Avatar name={t.name} shape="square" size="md" decorative />
            </ItemMedia>
            <ItemContent className={styles.teamContent}>
              <ItemTitle>
                <Link to="/teams/$team" params={{ team: t.slug }} className={styles.teamLink}>
                  {t.name}
                </Link>
              </ItemTitle>
              {/* Not an ItemDescription: that clamps its lines and cut the badge off on a phone. */}
              <div className={styles.teamBadges}>
                <Badge tone="info" size="sm">
                  {roleLabels[t.role]}
                </Badge>
                {t.status === "archived" && (
                  <Badge tone="warning" size="sm">
                    Archived
                  </Badge>
                )}
              </div>
            </ItemContent>
            <ItemActions className={styles.quickLinks}>
              <Button size="sm" variant="ghost" render={<Link to="/teams/$team" params={{ team: t.slug }} aria-label={`${t.name}: overview`} />}>
                Overview
              </Button>
              <Button size="sm" variant="ghost" render={<Link to="/teams/$team/settings" params={{ team: t.slug }} aria-label={`${t.name}: ${terms.teamSettings.toLowerCase()}`} />}>
                {terms.teamSettings}
              </Button>
            </ItemActions>
          </Item>
        ))}
      </ItemGroup>
    </Card>
  );
}

/** Platform admins and auditors: where the platform is managed. */
function PlatformCard({ platformAdmin }: { platformAdmin: boolean }) {
  return (
    <Card
      title="Platform administration"
      description={
        platformAdmin
          ? "Manage users, teams and their owners, review MCP servers for the catalog, and read the audit log."
          : "See users, teams, MCP servers and the audit log, read-only."
      }
      actions={
        <Button size="sm" variant="ghost" render={<Link to="/admin" />}>
          <Shield aria-hidden /> Open Admin <ArrowRight aria-hidden />
        </Button>
      }
    >
      <div className={styles.quickActions}>
        <Button size="sm" variant="secondary" render={<Link to="/admin/users" />}>
          Users
        </Button>
        <Button size="sm" variant="secondary" render={<Link to="/admin/teams" />}>
          Teams
        </Button>
        <Button size="sm" variant="secondary" render={<Link to="/admin/servers" />}>
          {terms.mcpServers}
        </Button>
        <Button size="sm" variant="secondary" render={<Link to="/admin/audit" />}>
          {terms.auditLog}
        </Button>
      </div>
    </Card>
  );
}
