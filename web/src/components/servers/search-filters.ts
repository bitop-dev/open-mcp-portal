import type { Schemas } from "@/api/client";

type AuthMode = Schemas["McpServerAuthMode"];

const authModeOptions: { value: AuthMode; label: string }[] = [
  { value: "oauth", label: "OAuth sign-in" },
  { value: "static_header", label: "Static credential" },
  { value: "person_secret", label: "Own key per person" },
  { value: "machine_oauth", label: "Portal's OAuth client" },
  { value: "none", label: "None" },
];

export const authenticationFilter = {
  id: "authMode",
  label: "Authentication",
  type: "select" as const,
  placeholder: "Any method",
  options: authModeOptions,
};
