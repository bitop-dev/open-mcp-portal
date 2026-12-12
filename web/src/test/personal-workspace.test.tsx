import { screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { axe } from "vitest-axe";
import { gateway, gatewayId, meFor, myTeam, page, team } from "./fixtures";
import { mockApi, shellRoutes } from "./harness";
import { renderApp } from "./render-app";

const personal = "GET /v1/me/personal-gateways";
const allowance = { used: 2, perUserLimit: 10, creationEnabled: true, personalCeiling: "internal" };
const switcher = /Current workspace:\s*My workspace/;

it("switches from a team to Personal, remembers it on shared pages and switches back", async () => {
  const u = userEvent.setup();
  const mine = gateway({ ownerKind: "personal", enabled: false });
  mockApi({ ...shellRoutes(), [personal]: () => ({ ...page([mine]), allowance }) });
  const { container, router } = renderApp(`/teams/${team.slug}`);
  await screen.findByRole("heading", { level: 1, name: team.name });
  await u.click(screen.getByRole("button", { name: /Current workspace:\s*Platform Tools/ }));
  await u.click(await screen.findByRole("menuitem", { name: "My workspace" }));
  await screen.findByText(/2 of 10 gateways used/);
  expect(screen.getByRole("link", { name: "Create personal gateway" })).toHaveAttribute("href", "/gateways/personal?form=new");
  expect(screen.getByRole("link", { name: mine.name })).toHaveAttribute("href", `/gateways/personal/${gatewayId}`);
  const nav = within(screen.getByRole("navigation", { name: "Main" }));
  expect(nav.getByRole("link", { name: "Overview" })).toHaveAttribute("aria-current", "page");
  expect(nav.getByRole("link", { name: "Catalog" })).toHaveAttribute("href", "/catalog");
  expect(nav.getByRole("link", { name: "API keys" })).toHaveAttribute("href", "/settings/api-keys");
  expect(nav.getByRole("link", { name: "Connected accounts" })).toHaveAttribute("href", "/settings/connections");
  expect(nav.queryByRole("link", { name: "Team settings" })).toBeNull();
  expect(await axe(container)).toHaveNoViolations();
  await u.click(nav.getByRole("link", { name: "Gateways" }));
  await screen.findByRole("heading", { level: 1, name: "Personal gateways" });
  expect(nav.getByRole("link", { name: "Gateways" })).toHaveAttribute("aria-current", "page");
  expect(nav.getByRole("link", { name: "My gateways" })).not.toHaveAttribute("aria-current");
  await router.navigate({ to: "/" });
  await screen.findByRole("heading", { level: 1, name: "Welcome, Una" });
  expect(localStorage.getItem(`omp.lastTeam.${meFor().user.id}`)).toBeNull();
  await u.click(screen.getByRole("button", { name: switcher }));
  await u.click(await screen.findByRole("menuitem", { name: /Platform Tools/ }));
  await screen.findByRole("heading", { level: 1, name: team.name });
  expect(nav.getByRole("link", { name: "Gateways" })).toHaveAttribute("href", `/teams/${team.slug}/gateways`);
});

it("does not inherit another user's workspace on the same browser", async () => {
  localStorage.setItem("omp.lastTeam.someone-else", team.slug);
  localStorage.setItem("omp.lastTeam", team.slug);
  mockApi(shellRoutes());
  renderApp("/");
  expect(await screen.findByRole("button", { name: switcher })).toBeInTheDocument();
});

it("keeps Personal visible to an admin whose only remembered team is archived", async () => {
  const u = userEvent.setup();
  localStorage.setItem(`omp.lastTeam.${meFor().user.id}`, team.slug);
  mockApi({
    ...shellRoutes("platform_admin"),
    "GET /v1/me": () => ({ ...meFor("platform_admin"), teams: [myTeam("owner", { status: "archived" })] }),
    [personal]: () => ({ ...page([]), allowance: { ...allowance, creationEnabled: false } }),
  });
  renderApp("/");
  await u.click(await screen.findByRole("button", { name: switcher }));
  expect(await screen.findByRole("menuitem", { name: /Platform Tools.*Archived/ })).toBeInTheDocument();
  await u.keyboard("{Escape}");
  await u.click(screen.getByRole("link", { name: "My workspace" }));
  await screen.findByText(/administrator has disabled creation/);
  expect(screen.queryByRole("link", { name: "Create personal gateway" })).toBeNull();
  expect(screen.getByRole("link", { name: "Manage gateways" })).toHaveAttribute("href", "/gateways/personal");
});

it("opens My workspace from the palette without a team and respects a full quota", async () => {
  const u = userEvent.setup();
  mockApi({ ...shellRoutes("none", null), [personal]: () => ({ ...page([]), allowance: { ...allowance, used: 10 } }) });
  renderApp("/");
  await screen.findByRole("heading", { level: 1, name: "Welcome, Una" });
  await u.keyboard("{Control>}k{/Control}");
  await u.type(await screen.findByRole("combobox", { name: "Command palette" }), "My workspace{Enter}");
  await screen.findByText(/10 of 10 gateways used/);
  expect(screen.queryByRole("link", { name: "Create personal gateway" })).toBeNull();
});
