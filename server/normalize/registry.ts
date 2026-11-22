import type { Adapter, AdapterInput, DialectId } from "./types";

/** A dialect found in a span and the version of its convention, when the producer declares one. */
export interface Detection {
  dialect: DialectId;
  conventionVersion: string | null;
}

/**
 * Version of the convention from an OTel schema URL (`.../schemas/1.37.0`) of the scope or the
 * resource; null when neither declares one.
 */
function conventionVersion(input: AdapterInput): string | null {
  for (const url of [input.scope.schemaUrl, input.resource.schemaUrl]) {
    const found = /\/(\d+\.\d+\.\d+)\/?$/.exec(url);
    if (found?.[1] !== undefined) return found[1];
  }
  return null;
}

/** Span names of the edge registry (`spans.yaml`) that mark a ctxflow span even without a `ctxflow.*` attribute. */
function isCtxflowSpanName(name: string): boolean {
  return (
    name === "agent.turn" ||
    name === "agent.tool_call" ||
    name === "ctxflow.usage" ||
    name.startsWith("mcp.tool ")
  );
}

/**
 * Dialects present in a span, by its attribute names and its span name (ctxflow). A span can match more than one (two
 * instrumentations writing on the same span); every match is reported and the `dedup` stage
 * unites what they say.
 */
export function detectDialects(input: AdapterInput): Detection[] {
  const version = conventionVersion(input);
  const found = new Set<DialectId>();
  if (isCtxflowSpanName(input.span.name)) found.add("ctxflow");
  for (const key of input.spanAttributes.keys()) {
    if (key === "openinference.span.kind") found.add("openinference");
    else if (key.startsWith("gen_ai.")) found.add("otel-genai");
    else if (key.startsWith("ctxflow.")) found.add("ctxflow");
  }
  return [...found].map((dialect) => ({ dialect, conventionVersion: version }));
}

/** Adapters by dialect and convention version. Immutable once built. */
export class AdapterRegistry {
  constructor(private readonly adapters: readonly Adapter[]) {}

  /** `name@version` of every adapter, sorted and comma-joined: what a skipped event records. */
  versionTag(): string {
    return this.adapters
      .map((a) => `${a.name}@${a.version}`)
      .sort()
      .join(",");
  }

  /** Adapters that apply to a span: for each detected dialect, those that support its version. */
  select(input: AdapterInput): Adapter[] {
    const detections = detectDialects(input);
    return this.adapters.filter((adapter) =>
      detections.some(
        (d) =>
          d.dialect === adapter.dialect &&
          adapter.supports(d.conventionVersion),
      ),
    );
  }
}
