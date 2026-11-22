/**
 * Draft hygiene the runner applies to every adapter output (adapters stay pure and simple):
 * bounded natural keys, and parent stubs so a row never depends on which batch saw its parent.
 */
import { createHash } from "node:crypto";
import {
  STUB_METHOD,
  type AgentDraft,
  type ConversationDraft,
  type Entities,
  type PrincipalDraft,
  type Provenance,
  type SpanPayload,
} from "./types";

/**
 * Longest natural key stored as is. A longer value (`agent.service_name`, `principal.user_ref`,
 * `conversation_key`, and the references to them), or any value that starts with `sha256:`, is
 * stored as `sha256:<hex of its UTF-8>`:
 * deterministic, so the same value always maps to the same row, and it keeps the unique indexes
 * far below the btree row limit, so one hostile value cannot poison a chain.
 */
export const MAX_KEY_LENGTH = 256;

const HASHED_PREFIX = "sha256:";

/** Also hashes a value that starts with `sha256:`, so a literal never collides with a hashed key. */
export function boundKey(value: string): string {
  return value.length <= MAX_KEY_LENGTH && !value.startsWith(HASHED_PREFIX)
    ? value
    : `${HASHED_PREFIX}${createHash("sha256").update(value, "utf8").digest("hex")}`;
}

/** Same drafts with every natural key (and reference to one) bounded. */
function boundKeys(out: Entities): Entities {
  return {
    ...out,
    agents: out.agents.map((d) => ({
      ...d,
      serviceName: boundKey(d.serviceName),
    })),
    principals: out.principals.map((d) => ({
      ...d,
      userRef: boundKey(d.userRef),
    })),
    conversations: out.conversations.map((d) => {
      const { serviceName, userRef, ...rest } = d;
      return {
        ...rest,
        conversationKey: boundKey(d.conversationKey),
        ...(serviceName === undefined
          ? {}
          : { serviceName: boundKey(serviceName) }),
        ...(userRef === undefined ? {} : { userRef: boundKey(userRef) }),
      };
    }),
    turns: out.turns.map((d) => {
      const { serviceName, conversationKey, ...rest } = d;
      return {
        ...rest,
        ...(serviceName === undefined
          ? {}
          : { serviceName: boundKey(serviceName) }),
        ...(conversationKey === undefined
          ? {}
          : { conversationKey: boundKey(conversationKey) }),
      };
    }),
  };
}

const nanoToDate = (nano: string): Date =>
  new Date(Number(BigInt(nano) / 1_000_000n));

/** A stub cites only the span that referenced it, so the evidence count is batch independent. */
function stubProv(by: Provenance, seq: number): Provenance {
  return {
    confidence: "observed",
    method: STUB_METHOD,
    adapter: by.adapter,
    adapterVersion: by.adapterVersion,
    evidenceSeqs: [seq],
  };
}

/**
 * "Who references emits the parent": a turn or conversation that names an agent, principal or
 * conversation the span's output does not contain gets a stub of it, written in the same batch.
 * Without it the child would point at nothing when the parent is first seen in a later batch,
 * and a rebuild (one big batch) would not match the incremental run. A stub carries only the
 * key and the provenance of the reference (`observed`, method `referenced`); the stub of a
 * conversation takes its times from the turn, or from the span.
 */
function withParentStubs(
  out: Entities,
  seq: number,
  span: SpanPayload,
): Entities {
  const conversations: ConversationDraft[] = [...out.conversations];
  const known = new Set(conversations.map((c) => c.conversationKey));
  for (const t of out.turns) {
    if (t.conversationKey === undefined || known.has(t.conversationKey))
      continue;
    known.add(t.conversationKey);
    conversations.push({
      conversationKey: t.conversationKey,
      ...(t.serviceName === undefined ? {} : { serviceName: t.serviceName }),
      firstSeen: t.startedAt ?? nanoToDate(span.startTimeUnixNano),
      lastSeen: t.endedAt ?? nanoToDate(span.endTimeUnixNano),
      prov: stubProv(t.prov, seq),
    });
  }
  const agents: AgentDraft[] = [...out.agents];
  const principals: PrincipalDraft[] = [...out.principals];
  const agentKeys = new Set(agents.map((a) => a.serviceName));
  const principalKeys = new Set(principals.map((p) => p.userRef));
  const refs = [...conversations, ...out.turns];
  for (const r of refs) {
    if (r.serviceName !== undefined && !agentKeys.has(r.serviceName)) {
      agentKeys.add(r.serviceName);
      agents.push({ serviceName: r.serviceName, prov: stubProv(r.prov, seq) });
    }
  }
  for (const c of conversations) {
    if (c.userRef !== undefined && !principalKeys.has(c.userRef)) {
      principalKeys.add(c.userRef);
      principals.push({ userRef: c.userRef, prov: stubProv(c.prov, seq) });
    }
  }
  return { ...out, agents, principals, conversations };
}

/**
 * Output of one adapter for one span, ready for the aggregates: keys bounded, aggregate drafts
 * citing at least their span, parent stubs added. Pure, so incremental and rebuild agree.
 */
export function prepareDrafts(
  out: Entities,
  seq: number,
  span: SpanPayload,
): Entities {
  const cited = (p: Provenance): Provenance =>
    p.evidenceSeqs.length === 0 ? { ...p, evidenceSeqs: [seq] } : p;
  const bounded = boundKeys(out);
  return withParentStubs(
    {
      ...bounded,
      agents: bounded.agents.map((d) => ({ ...d, prov: cited(d.prov) })),
      principals: bounded.principals.map((d) => ({
        ...d,
        prov: cited(d.prov),
      })),
      conversations: bounded.conversations.map((d) => ({
        ...d,
        prov: cited(d.prov),
      })),
      signals: bounded.signals.map((d) => ({ ...d, prov: cited(d.prov) })),
    },
    seq,
    span,
  );
}
