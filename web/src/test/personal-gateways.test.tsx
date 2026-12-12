import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { axe } from "vitest-axe";
import { gateway, gatewayCapability, gatewayCapabilities, gatewayId, gatewayOptions, myGateway, optionsPage, page } from "./fixtures";
import { mockApi, shellRoutes } from "./harness";
import { renderApp } from "./render-app";

const base = "/v1/me/personal-gateways";
const record = `${base}/${gatewayId}`;
const personal = gateway({ ownerKind: "personal", teamId: undefined, teamSlug: undefined, teamName: undefined, capabilityCount: 0 });

it("lets someone without a team create a private gateway and select a catalog tool", async () => {
  const u = userEvent.setup();
  const options = gatewayOptions.filter((x) => x.source === "catalog");
  const calls = mockApi({
    ...shellRoutes("none", null),
    [`GET ${base}`]: () => page([]),
    [`POST ${base}`]: () => personal,
    [`GET ${record}`]: () => personal,
    [`GET ${record}/capabilities`]: () => gatewayCapabilities([]),
    [`PUT ${record}/capabilities`]: () => gatewayCapabilities([], 8),
    "GET /v1/me/personal-gateway-options": (_, call) => optionsPage(options, call.search),
  });
  const { router } = renderApp("/gateways/personal?form=new");
  await u.type(await screen.findByRole("textbox", { name: "Name" }), personal.name);
  await u.click(screen.getByRole("button", { name: "Create gateway" }));
  await u.click(await screen.findByRole("button", { name: "Choose capabilities" }));
  expect(screen.getByRole("link", { name: "Connect" })).toHaveAttribute("href", `/gateways/${gatewayId}`);
  expect(router.state.location.pathname).toBe(`/gateways/personal/${gatewayId}`);
  expect(screen.queryByRole("tab", { name: /Access|Requests|Activity/ })).toBeNull();
  await u.click(await screen.findByRole("checkbox", { name: "wiki__search" }));
  await u.click(screen.getByRole("button", { name: "Save selection" }));
  await waitFor(() => expect(calls.find((c) => c.method === "PUT")?.body).toEqual({ items: [{ capabilityId: options.find((x) => x.name === "search")!.capabilityId }] }));
  expect(calls.some((c) => c.url.startsWith("/v1/admin/"))).toBe(false);
});

it("keeps disabled personal gateways manageable from My gateways", async () => {
  const u = userEvent.setup();
  mockApi({
    ...shellRoutes("none", null),
    "GET /v1/me/gateways": () => [],
    [`GET ${base}`]: () => page([{ ...personal, enabled: false }]),
  });
  const { container } = renderApp("/gateways");
  await u.click(await screen.findByRole("link", { name: "Personal gateways" }));
  const table = await screen.findByRole("table", { name: "Personal gateways" });
  expect(await within(table).findByRole("link", { name: personal.name })).toHaveAttribute("href", `/gateways/personal/${gatewayId}`);
  expect(await axe(container)).toHaveNoViolations();
});

it("links from the connection page back to personal settings", async () => {
  mockApi({
    ...shellRoutes("none", null),
    [`GET /v1/me/gateways/${gatewayId}`]: () => ({ gateway: myGateway({ ...personal, access: ["personal_owner"] }), capabilities: [] }),
  });
  const u = userEvent.setup();
  renderApp(`/gateways/${gatewayId}`);
  await u.click(await screen.findByRole("switch", { name: "Use an API key instead" }));
  expect(screen.queryByText(/team service account|Team › Service accounts/i)).toBeNull();
  expect(screen.getByText(/personal API key limited to this gateway/)).toBeInTheDocument();
  expect(await screen.findByRole("link", { name: "Manage gateway" })).toHaveAttribute("href", `/gateways/personal/${gatewayId}`);
});

it("saves personal settings with a revision and returns to the private list after deletion", async () => {
  const u = userEvent.setup();
  let current = personal;
  const calls = mockApi({
    ...shellRoutes("none", null),
    [`GET ${base}`]: () => page([]),
    [`GET ${record}`]: () => current,
    [`PATCH ${record}`]: () => (current = { ...personal, name: "Research", revision: 8 }),
    [`DELETE ${record}`]: () => ({ ok: true }),
  });
  renderApp(`/gateways/personal/${gatewayId}?tab=settings`);
  const name = await screen.findByRole("textbox", { name: "Name" });
  expect(screen.queryByRole("switch", { name: "Record call contents" })).toBeNull();
  expect(screen.queryByText("Rate limit")).toBeNull();
  await u.clear(name);
  await u.type(name, "Research");
  await u.click(screen.getByRole("button", { name: "Save settings" }));
  await waitFor(() => expect(calls.find((call) => call.method === "PATCH")?.headers.get("If-Match")).toBe('"7"'));
  await u.click(screen.getByRole("button", { name: "Delete gateway" }));
  const dialog = await screen.findByRole("alertdialog", { name: /Delete Research/ });
  await u.click(within(dialog).getByRole("button", { name: "Delete gateway" }));
  expect(await screen.findByRole("heading", { level: 1, name: "Personal gateways" })).toBeInTheDocument();
});

it("keeps a withdrawn tool removable and a reapproved policy editable in both views", async () => {
  const u = userEvent.setup();
  const withdrawn = gatewayCapability({
    available: false, unavailableReason: "not_published", serverName: "withdrawn", serverSlug: "withdrawn", teamSlug: "", exposedName: "withdrawn__status",
  });
  const pending = gatewayCapability({
    available: false, unavailableReason: "changed", capabilityId: "waiting", serverId: "other", serverName: "wiki", serverSlug: "wiki", teamSlug: "", exposedName: "wiki__pending",
  });
  const stale = gatewayCapability({
    available: false, stale: true, unavailableReason: "curation_stale", originalDefinition: {}, fingerprint: "new-definition",
    capabilityId: "second", serverId: "other", serverSlug: "wiki", serverName: "Wiki", exposedName: "wiki__search",
  });
  mockApi({
    ...shellRoutes("none", null),
    [`GET ${record}`]: () => personal,
    [`GET ${record}/capabilities`]: () => gatewayCapabilities([withdrawn, pending, stale]),
    "GET /v1/me/personal-gateway-options": () => page([]),
    "GET /v1/catalog/servers": () => page([]),
  });
  renderApp(`/gateways/personal/${gatewayId}?tab=capabilities`);
  expect(await screen.findByRole("button", { name: "Curate wiki__search" })).toBeEnabled();
  expect(screen.getByRole("heading", { name: /Wiki/ })).toHaveTextContent("Wiki");
  expect(screen.queryByRole("button", { name: "Curate withdrawn__status" })).toBeNull();
  await u.click(screen.getByRole("button", { name: "Edit selection" }));
  const policies = await screen.findByRole("region", { name: "Selected tool policies" });
  expect(within(policies).getByRole("button", { name: "Curate wiki__search" })).toBeEnabled();
  expect(within(policies).queryByRole("button", { name: "Curate withdrawn__status" })).toBeNull();
  expect(screen.queryByRole("option", { name: "withdrawn" })).toBeNull();
  await u.click(screen.getByRole("button", { name: "Remove withdrawn__status" }));
  expect(screen.getByRole("button", { name: "Save selection" })).toBeEnabled();
});

it("counts disabled gateways toward the quota and does not offer a blocked create form", async () => {
  mockApi({
    ...shellRoutes("none", null),
    [`GET ${base}`]: () => ({
      items: [{ ...personal, enabled: false }],
      allowance: { used: 1, perUserLimit: 1, creationEnabled: true, personalCeiling: "internal" },
    }),
  });
  renderApp("/gateways/personal?form=new");
  expect(await screen.findByText(/1 of 1 gateways used/)).toHaveTextContent("Delete a gateway to free a slot");
  expect(screen.queryByRole("button", { name: "Create gateway" })).toBeNull();
  expect(screen.getByRole("link", { name: personal.name })).toBeInTheDocument();
});

it("shows the owner why the gateway is suspended and disables reactivation", async () => {
  mockApi({
    ...shellRoutes("none", null),
    [`GET ${record}`]: () => ({ ...personal, enabled: false, suspensionReason: "Pending review" }),
  });
  renderApp(`/gateways/personal/${gatewayId}?tab=settings`);
  expect(await screen.findByText("Pending review")).toBeInTheDocument();
  expect(await screen.findByRole("switch", { name: "Enabled" })).toHaveAttribute("aria-disabled", "true");
  expect(screen.queryByRole("button", { name: "Delete gateway" })).toBeNull();
});
