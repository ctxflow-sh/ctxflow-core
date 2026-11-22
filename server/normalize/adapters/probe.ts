import { emptyEntities, type Adapter, type Provenance } from "../types";

/**
 * Probe adapter (M06 T2): proves the normalizer loop end to end. It reads only `ctxflow.agent.id`
 * (an agent) and turns a parentless span that carries it into a turn, with the S1 signal. A span
 * with `session.id` and `user.id` also gives its conversation and user, and a root span with
 * `session.id` puts its turn in that conversation, so the conversation rules can be exercised. The real `ctxflow.*` adapter (T3) replaces it.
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
    const startMs = Number(BigInt(span.startTimeUnixNano) / 1_000_000n);
    const endMs = Number(BigInt(span.endTimeUnixNano) / 1_000_000n);
    const sessionId = spanAttributes.string("session.id");
    const userId = spanAttributes.string("user.id");
    // The conversation is emitted only with a user; a turn with `session.id` alone just names it
    // (the runner adds the parent stub, see `keys.ts`).
    if (sessionId !== undefined && userId !== undefined) {
      out.conversations.push({
        conversationKey: sessionId,
        serviceName: agentId,
        userRef: userId,
        firstSeen: new Date(startMs),
        lastSeen: new Date(endMs),
        prov,
      });
    }
    if (span.parentSpanId === "") {
      out.turns.push({
        traceId: span.traceId,
        rootSpanId: span.spanId,
        parentSpanId: "",
        serviceName: agentId,
        ...(sessionId === undefined ? {} : { conversationKey: sessionId }),
        startedAt: new Date(startMs),
        endedAt: new Date(endMs),
        prov,
      });
      out.signals.push({ signal: "S1", seenAt: new Date(startMs), prov });
    }
    return out;
  },
};
