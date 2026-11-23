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
