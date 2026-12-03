import { describe, expect, it } from "vitest";
import { ApiError } from "../api/client";
import { describeAuthError } from "../components/servers/auth-errors";

describe("describeAuthError oauth_registration_failed (#119)", () => {
  it("shows provider description and directs to manual client entry on registration_not_supported / 403", () => {
    const err = new ApiError(502, "oauth_registration_failed", "refused", {
      code: "registration_not_supported",
      status: 403,
      description: "Only pre-registered MCP trusted partners are allowed.",
    });
    const described = describeAuthError(err);
    expect(described?.title).toContain("does not accept automatic registration");
    expect(described?.message).toContain("registration_not_supported");
    expect(described?.message).toContain("Only pre-registered MCP trusted partners are allowed.");
    expect(described?.message).toContain("Enter a client ID and secret");
    expect(described?.message).not.toContain("Try again");
  });

  it("includes HTTP status when server returned a non-JSON 405", () => {
    const err = new ApiError(502, "oauth_registration_failed", "refused", {
      code: "http_error",
      status: 405,
    });
    const described = describeAuthError(err);
    expect(described?.title).toContain("does not accept automatic registration");
    expect(described?.message).toContain("HTTP 405");
  });
});
