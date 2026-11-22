/**
 * Aggregate entities (agent, principal, conversation, signal): one row per natural key, built
 * from the span events that are NEW in a batch (seq after the cursor), never from the rebuilt
 * traces. Drafts must come in `seq` order. Folding is associative and the SQL upserts in
 * `store.ts` apply the same rule to the stored row, so folding batch by batch gives the same row
 * as folding the whole chain at once (P6):
 *
 * - provenance: the first non-stub sighting's, or the first stub's if every sighting is a stub
 *   (`STUB_METHOD`); the stored row keeps it unless it is a stub and the new one is not;
 * - evidence: union of every sighting, sorted;
 * - times: min of the first and max of the last time seen;
 * - attributes: the latest value that is not null wins (also `principal.kind`; a stub has none).
 */
import { mergeByKey } from "./dedup";
import type {
  AgentDraft,
  ConversationDraft,
  PrincipalDraft,
  SignalDraft,
} from "./types";

export function aggregateAgents(drafts: readonly AgentDraft[]): AgentDraft[] {
  return mergeByKey(
    drafts,
    (d) => d.serviceName,
    (kept, next) => ({
      ...kept,
      ...(next.name !== undefined || kept.name !== undefined
        ? { name: next.name ?? kept.name }
        : {}),
      ...(next.runtime !== undefined || kept.runtime !== undefined
        ? { runtime: next.runtime ?? kept.runtime }
        : {}),
    }),
  );
}

export function aggregatePrincipals(
  drafts: readonly PrincipalDraft[],
): PrincipalDraft[] {
  return mergeByKey(
    drafts,
    (d) => d.userRef,
    (kept, next) => {
      const { kind: _old, ...rest } = kept;
      const kind = next.kind ?? kept.kind;
      return kind === undefined ? rest : { ...rest, kind };
    },
  );
}

export function aggregateConversations(
  drafts: readonly ConversationDraft[],
): ConversationDraft[] {
  return mergeByKey(
    drafts,
    (d) => d.conversationKey,
    (kept, next) => {
      const serviceName = next.serviceName ?? kept.serviceName;
      const userRef = next.userRef ?? kept.userRef;
      return {
        ...kept,
        ...(serviceName === undefined ? {} : { serviceName }),
        ...(userRef === undefined ? {} : { userRef }),
        firstSeen:
          next.firstSeen < kept.firstSeen ? next.firstSeen : kept.firstSeen,
        lastSeen: next.lastSeen > kept.lastSeen ? next.lastSeen : kept.lastSeen,
      };
    },
  );
}

/** A signal with the first and last time it was seen. */
export interface SignalAggregate {
  draft: SignalDraft;
  firstSeen: Date;
  lastSeen: Date;
}

export function aggregateSignals(
  drafts: readonly SignalDraft[],
): SignalAggregate[] {
  const range = new Map<string, { first: Date; last: Date }>();
  for (const d of drafts) {
    const r = range.get(d.signal);
    range.set(
      d.signal,
      r === undefined
        ? { first: d.seenAt, last: d.seenAt }
        : {
            first: d.seenAt < r.first ? d.seenAt : r.first,
            last: d.seenAt > r.last ? d.seenAt : r.last,
          },
    );
  }
  return mergeByKey(
    drafts,
    (d) => d.signal,
    (kept, next) => {
      const coverage = next.coverage ?? kept.coverage;
      const { coverage: _old, ...rest } = kept;
      return coverage === undefined ? rest : { ...rest, coverage };
    },
  ).map((draft) => {
    const r = range.get(draft.signal);
    return {
      draft,
      firstSeen: r?.first ?? draft.seenAt,
      lastSeen: r?.last ?? draft.seenAt,
    };
  });
}
