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
  whereToSend: docsUrl("/instrument/python-sdk/#where-to-send"),
  identity: docsUrl("/instrument/identity/"),
  ragTurn: docsUrl("/instrument/retrieval/#a-complete-rag-turn"),
  sourceIdentity: docsUrl("/instrument/retrieval/#source-identity"),
  ingestion: docsUrl("/instrument/ingestion/"),
  contextUsage: docsUrl("/concepts/context-usage/"),
  custody: docsUrl("/data-and-privacy/custody/"),
  collectorDeploy: docsUrl("/collector/deploy/"),
} as const;

/**
 * Old app-served guide paths (`/docs`, `/docs/<slug>`) and where they live now; the server
 * redirects them (301), so links from before the docs site keep working.
 */
export const LEGACY_DOCS_REDIRECTS: Readonly<Record<string, string>> = {
  "/docs": DOCS.home,
  "/docs/onboarding": DOCS.quickstart,
  "/docs/quickstart": DOCS.pythonSdk,
};

/** Guide of the integration that brings each signal; none for the ones with no guide. */
const SIGNAL_GUIDE: Partial<Record<SignalId, string>> = {
  S1: DOCS.pythonSdk,
  S2: DOCS.identity,
  S3: DOCS.ragTurn,
  S4: DOCS.ragTurn,
  S5: DOCS.sourceIdentity,
  S6: DOCS.sourceIdentity,
  S7: DOCS.contextUsage,
  S9: DOCS.ingestion,
  S10: DOCS.ingestion,
};

/** Guide URL of a signal; null when the guide has no page for it. */
export function signalGuidePath(signal: SignalId): string | null {
  return SIGNAL_GUIDE[signal] ?? null;
}

/** Guide that explains the custody modes (`CTXFLOW_CUSTODY`). */
export const CUSTODY_GUIDE_PATH = DOCS.custody;
