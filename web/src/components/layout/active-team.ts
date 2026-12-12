/*
 * Team and personal routes select a workspace. Shared pages retain the
 * choice, defaulting to Personal when there is no remembered membership.
 */
import { useQuery } from "@tanstack/react-query";
import { useEffect } from "react";
import { teamQuery } from "../../api/queries";
import { type Me } from "../../session";
import { isTeamRoute, type Location } from "./location";

const lastTeamKey = (userId: string) => `omp.lastTeam.${userId}`;

function readLastTeam(userId: string) {
  try {
    return globalThis.localStorage?.getItem(lastTeamKey(userId)) ?? undefined;
  } catch {
    return undefined;
  }
}

function rememberTeam(userId: string, slug: string | undefined) {
  try {
    if (slug) globalThis.localStorage?.setItem(lastTeamKey(userId), slug);
    else globalThis.localStorage?.removeItem(lastTeamKey(userId));
  } catch {
    // Storage can be unavailable (private mode).
  }
}

export type ActiveTeam = {
  slug?: string;
  name?: string;
  /** The user's membership in it (absent for platform staff viewing another team). */
  membership?: Me["teams"][number];
  /** It's the team of the current page (not the remembered one). */
  fromPage: boolean;
};

export function useActiveTeam(me: Me, loc: Location): ActiveTeam {
  const pageSlug = isTeamRoute(loc.routeId) ? loc.params.team : undefined;
  const view = useQuery({ ...teamQuery(pageSlug ?? ""), enabled: !!pageSlug });
  const pageMembership = me.teams.find((t) => t.slug === pageSlug);
  // A team page whose team doesn't exist (or can't be seen) falls back to the remembered team.
  const pageTeamOk = !!pageSlug && (!!pageMembership || !!view.data);

  const personal = loc.routeId === "/app/personal" || loc.routeId.startsWith("/app/gateways/personal")
    || loc.routeId === "/app/settings/api-keys" || loc.routeId === "/app/settings/connections";
  useEffect(() => {
    if (personal || pageMembership) rememberTeam(me.user.id, pageMembership?.slug);
  }, [me.user.id, personal, pageMembership]);

  if (personal) return { fromPage: false };

  if (pageTeamOk) {
    return { slug: pageSlug, name: pageMembership?.name ?? view.data?.team.name, membership: pageMembership, fromPage: true };
  }
  const last = readLastTeam(me.user.id);
  const fallback = me.teams.find((t) => t.slug === last && t.status === "active");
  return { slug: fallback?.slug, name: fallback?.name, membership: fallback, fromPage: false };
}
