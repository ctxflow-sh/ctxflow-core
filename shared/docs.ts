import type { SignalId } from "./capabilities";

/** Origin of the public documentation site; every guide link of the app is absolute. */
const DOCS_ORIGIN = "https://docs.ctxflow.sh";

/** Absolute URL of a page (and anchor) of the documentation site; `path` starts with `/`. */
function docsUrl(path: string): string {
  return `${DOCS_ORIGIN}${path}`;
}

/** Pages of the documentation site the app links to. */
export const DOCS = {
  home: docsUrl("/"),
  quickstart: docsUrl("/getting-started/quickstart/"),
  pythonSdk: docsUrl("/instrument/python-sdk/"),
  instrumentJavascript: docsUrl("/instrument/javascript/"),
  instrumentPhp: docsUrl("/instrument/php/"),
  whereToSend: docsUrl("/instrument/python-sdk/#where-to-send"),
  agentTurnsTools: docsUrl("/instrument/agent-turns/#tool-calls-signal-s3"),
  identity: docsUrl("/instrument/identity/"),
  ragTurn: docsUrl("/instrument/retrieval/#a-complete-rag-turn"),
  sourceIdentity: docsUrl("/instrument/retrieval/#source-identity"),
  ingestion: docsUrl("/instrument/ingestion/"),
  tokens: docsUrl("/instrument/agent-turns/#model-calls-tokens-and-model"),
  collectorDeploy: docsUrl("/collector/deploy/"),
} as const;

/** Guide of the integration that brings each signal; none for the ones with no guide. */
const SIGNAL_GUIDE: Partial<Record<SignalId, string>> = {
  "agent-turns": DOCS.pythonSdk,
  identity: DOCS.identity,
  tools: DOCS.ragTurn,
  "retrieval-ids": DOCS.ragTurn,
  "item-metadata": DOCS.sourceIdentity,
  "item-hash": DOCS.sourceIdentity,
  "index-writes": DOCS.ingestion,
  "source-reads": DOCS.ingestion,
};

/** Guide URL of a signal; null when the guide has no page for it. */
export function signalGuidePath(signal: SignalId): string | null {
  return SIGNAL_GUIDE[signal] ?? null;
}
