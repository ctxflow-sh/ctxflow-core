import { emptyEntities, type Adapter, type Provenance } from "../types";

/**
 * Probe adapter (M06 T2): proves the normalizer loop end to end. It reads only `ctxflow.agent.id`
 * (an agent) and turns a parentless span that carries it into a turn, with the S1 signal. The
 * real `ctxflow.*` adapter (T3) replaces it.
 */
export const probeAdapter: Adapter = {
  name: "probe",
  version: "0",
  dialect: "ctxflow",
  supports: () => true,
  normalize({ seq, span, spanAttributes }) {
    const out = emptyEntities();
    const agentId = spanAttributes.string("ctxflow.agent.id");
    if (agentId === undefined) return out;
    const prov: Provenance = {
      confidence: "declared",
      method: "attribute",
      adapter: "probe",
      adapterVersion: "0",
      evidenceSeqs: [seq],
    };
    out.agents.push({ serviceName: agentId, prov });
    if (span.parentSpanId === "") {
      const startMs = Number(BigInt(span.startTimeUnixNano) / 1_000_000n);
      const endMs = Number(BigInt(span.endTimeUnixNano) / 1_000_000n);
      out.turns.push({
        traceId: span.traceId,
        rootSpanId: span.spanId,
        parentSpanId: "",
        serviceName: agentId,
        startedAt: new Date(startMs),
        endedAt: new Date(endMs),
        prov,
      });
      out.signals.push({ signal: "S1", seenAt: new Date(startMs), prov });
    }
    return out;
  },
};
