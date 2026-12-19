import { SIGNAL_CATALOG, type SignalId } from "./capabilities";

/** What a signal enables: the integration that unlocks it. */
const unlock = (id: SignalId): string =>
  `${SIGNAL_CATALOG[id].name}: ${SIGNAL_CATALOG[id].unlockedBy}`;
/** The reason a figure gives while retrieval ids are not received. */
export const RETRIEVAL_IDS_UNLOCK = unlock("retrieval-ids");
