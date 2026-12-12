import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { gatewayId, mcpServer, page, serverId, teamSummary, user } from "./fixtures";
import { Reply, mockApi, shellRoutes } from "./harness";
import { renderApp } from "./render-app";

const settings = { revision: 4, perUserLimit: 10, namespace: "p", creationEnabled: true, personalCeiling: "restricted", defaultAudience: "everyone" };
const settingsPath = "/v1/admin/settings/personal-gateways";
const access = { revision: 3, inherited: true, sensitivity: "restricted", visible: true, audience: "everyone", userIds: [], teamIds: [], groupNames: [], personal: false, team: false, platform: true };
const serverPath = `/v1/admin/mcp-servers/${serverId}`;

it("approves a restricted catalog server for a selected personal audience", async () => {
  const u = userEvent.setup();
  const calls = mockApi({
    ...shellRoutes("platform_admin", null),
    [`GET ${serverPath}`]: () => mcpServer(),
    [`GET ${serverPath}/catalog-access`]: () => access,
    [`PUT ${serverPath}/catalog-access`]: (body) => body,
    "GET /v1/admin/teams": () => page([teamSummary()]),
    "GET /v1/admin/users": () => page([user()]),
  });
  renderApp(`/admin/servers/${serverId}?tab=catalog-access`);
  await u.click(await screen.findByRole("switch", { name: "Use platform defaults" }));
  await u.selectOptions(screen.getByLabelText("Who can use this server"), "selected");
  await u.type(screen.getByLabelText("SSO groups"), "engineers");
  await u.click(screen.getByRole("switch", { name: "Personal gateways" }));
  await u.click(screen.getByRole("button", { name: "Save catalog access" }));
  await waitFor(() => expect(calls.find((c) => c.method === "PUT")?.body).toMatchObject({ inherited: false, personal: true, team: false, audience: "selected", groupNames: ["engineers"] }));
  expect(calls.find((c) => c.method === "PUT")?.headers.get("If-Match")).toBe('"3"');
});

it("keeps settings separate from owner access and requires a reason for suspension", async () => {
  const u = userEvent.setup();
  const calls = mockApi({
    ...shellRoutes("platform_admin", null),
    [`GET ${settingsPath}`]: () => settings,
    [`PUT ${settingsPath}`]: (body) => body,
    "GET /v1/admin/personal-gateways": () => page([{ id: gatewayId, name: "Research", ownerEmail: "owner@example.org", selections: ["docs__find"], revision: 7, enabled: true }]),
    [`PUT /v1/admin/personal-gateways/${gatewayId}/moderation`]: () => ({ ok: true }),
  });
  renderApp("/admin/personal-gateways");
  await u.click(await screen.findByRole("switch", { name: "Allow personal gateway creation" }));
  await u.click(screen.getByRole("button", { name: "Save settings" }));
  await waitFor(() => expect(calls.find((c) => c.method === "PUT")?.body).toMatchObject({ creationEnabled: false }));
  await u.click(await screen.findByRole("button", { name: "Inspect" }));
  const dialog = within(await screen.findByRole("dialog", { name: "Research" }));
  expect(dialog.getByText("docs__find")).toBeInTheDocument();
  expect(dialog.getByRole("link", { name: "View calls" })).toHaveAttribute("href", `/admin/calls?gateway=${gatewayId}`);
  const suspend = dialog.getByRole("button", { name: "Suspend gateway" });
  expect(suspend).toBeDisabled();
  await u.type(dialog.getByLabelText("Reason"), "Pending review");
  await u.click(suspend);
  await waitFor(() => expect(calls.find((c) => c.url.endsWith("/moderation"))?.body).toEqual({ action: "suspend", reason: "Pending review" }));
  expect(calls.some((c) => c.url.startsWith("/v1/me/personal-gateways"))).toBe(false);
});

it("shows auditors read-only defaults without loading the personal inventory", async () => {
  const calls = mockApi({ ...shellRoutes("platform_auditor", null), [`GET ${settingsPath}`]: () => settings });
  renderApp("/admin/personal-gateways");
  expect(await screen.findByRole("switch", { name: "Allow personal gateway creation" })).toHaveAttribute("aria-disabled", "true");
  expect(calls.some((c) => c.url === "/v1/admin/personal-gateways")).toBe(false);
});

it("retains edits and requires review when sensitivity changes without a policy revision", async () => {
  const u = userEvent.setup();
  let sensitivity = "internal";
  const calls = mockApi({
    ...shellRoutes("platform_admin", null),
    [`GET ${serverPath}`]: () => mcpServer(),
    [`GET ${serverPath}/catalog-access`]: () => ({ ...access, inherited: false, approvedSensitivity: "confidential", sensitivity }),
    [`PUT ${serverPath}/catalog-access`]: (body) => {
      if (sensitivity === "restricted") return body;
      sensitivity = "restricted";
      return Reply.error(412, "revision_conflict", "Changed");
    },
  });
  renderApp(`/admin/servers/${serverId}?tab=catalog-access`);
  await u.click(await screen.findByRole("switch", { name: "Team gateways" }));
  expect(screen.queryByText("Review at current sensitivity")).toBeNull();
  await u.click(screen.getByRole("button", { name: "Save catalog access" }));
  await screen.findByRole("list", { name: "Changed elsewhere" });
  await u.click(await screen.findByRole("button", { name: "Overwrite with mine" }));
  await waitFor(() => expect(calls.filter((c) => c.method === "PUT")[1]?.body).toMatchObject({ sensitivity: "restricted", team: true }));
});

it("rejects invalid quotas and rebases valid edits on the latest settings", async () => {
  const u = userEvent.setup();
  let current = settings;
  const calls = mockApi({
    ...shellRoutes("platform_admin", null),
    "GET /v1/admin/personal-gateways": () => page([]),
    [`GET ${settingsPath}`]: () => current,
    [`PUT ${settingsPath}`]: (body) => {
      if (current !== settings) return body;
      current = { ...settings, revision: 5, namespace: "private" };
      return Reply.error(412, "revision_conflict", "Changed");
    },
  });
  renderApp("/admin/personal-gateways");
  const input = await screen.findByLabelText("Gateways per user");
  for (const value of ["bad", "1.5", "1001"]) {
    await u.clear(input);
    await u.type(input, value);
    await u.tab();
    expect(screen.getByRole("button", { name: "Save settings" })).toBeDisabled();
  }
  await u.clear(input);
  await u.type(input, "12");
  await u.click(screen.getByRole("button", { name: "Save settings" }));
  await screen.findByRole("list", { name: "Changed elsewhere" });
  await u.click(await screen.findByRole("button", { name: "Overwrite with mine" }));
  await waitFor(() => expect(calls.filter((c) => c.method === "PUT")).toHaveLength(2));
  const puts = calls.filter((c) => c.method === "PUT");
  expect(puts[1]?.headers.get("If-Match")).toBe('"5"');
  expect(puts[1]?.body).toMatchObject({ perUserLimit: 12, namespace: "private" });
});
