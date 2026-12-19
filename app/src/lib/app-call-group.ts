import type { AnalyticsAppCallGroup as AppCallGroup } from "@/generated/api/types.gen";

/** The keys that are the identity of a group; the `group` query value of the App calls page. */
export function groupKey(g: AppCallGroup): string {
  return JSON.stringify([
    g.serviceName,
    g.protocol,
    g.host,
    g.targetTemplate,
    g.transport,
  ]);
}

const PROTOCOL_LABEL: Record<AppCallGroup["protocol"], string> = {
  http: "HTTP",
  db: "Database",
  mcp: "MCP",
};

const TRANSPORT_LABEL = {
  model: "Model transport",
  mcp: "MCP transport",
} as const;

/** What the group is: its protocol, or the transport that no listed call carries. */
export function groupKind(g: AppCallGroup): string {
  return g.transport === null
    ? PROTOCOL_LABEL[g.protocol]
    : `${TRANSPORT_LABEL[g.transport]} · ${PROTOCOL_LABEL[g.protocol]}`;
}

/** Host and template of a group: `/customers/{id} · api.example.com`; an MCP call names its server first. */
export function groupDestination(g: AppCallGroup): string {
  const parts =
    g.protocol === "mcp"
      ? [g.host, g.targetTemplate]
      : [g.targetTemplate, g.host];
  return parts.filter((p) => p !== null && p !== "").join(" · ");
}

/** A read, write or unknown count; a transport group has none (not applicable). */
export function countText(n: number | null): string {
  return n === null ? "n/a" : String(n);
}
