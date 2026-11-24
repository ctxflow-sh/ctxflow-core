import type { SignalId } from "./capabilities";

/** Customer guides served by the app at `/docs/<slug>`; the Markdown files live in `docs/`. */
export interface DocPage {
  slug: string;
  /** File under `docs/`. */
  file: string;
  title: string;
  description: string;
}

export const DOC_PAGES: readonly DocPage[] = [
  {
    slug: "onboarding",
    file: "onboarding.md",
    title: "Getting started",
    description:
      "Sign in, create a project and an API key, send traces and read the results in the web app and the API. Operator settings.",
  },
  {
    slug: "quickstart",
    file: "edge-quickstart.md",
    title: "Instrumentation quickstart",
    description:
      "Install the SDK, run the collector and the edge worker, and send your first trace.",
  },
] as const;

/** Rendered page of `GET /api/docs/:slug`. */
export interface RenderedDoc {
  slug: string;
  title: string;
  /** HTML made from the Markdown with raw HTML disabled. */
  html: string;
}

/** Slug of a heading, the id of its anchor. */
export function headingId(text: string): string {
  return text
    .toLowerCase()
    .replace(/[^a-z0-9]+/g, "-")
    .replace(/^-|-$/g, "");
}

/** Section of the instrumentation quickstart (`/docs/quickstart`) that explains each signal; none for the ones with no section. */
export const SIGNAL_GUIDE_ANCHOR: Partial<Record<SignalId, string>> = {
  S1: "3-the-minimal-agent",
  S2: "identity",
  S3: "instrument-retrieval-tools-and-the-answer-rag",
  S4: "instrument-retrieval-tools-and-the-answer-rag",
  S5: "source-hash",
  S6: "source-hash",
  S7: "usage",
  S9: "observer-index",
  S10: "observer-source",
};

/** Guide path (`/docs/quickstart#...`) of a signal; null when the guide has no section for it. */
export function signalGuidePath(signal: SignalId): string | null {
  const anchor = SIGNAL_GUIDE_ANCHOR[signal];
  return anchor === undefined ? null : `/docs/quickstart#${anchor}`;
}

/** Section of the quickstart that explains `CTXFLOW_CUSTODY=collector` (text removed before the worker). */
export const CUSTODY_GUIDE_PATH = "/docs/quickstart#custody";
