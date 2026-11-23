import MarkdownIt from "markdown-it";
import { DOC_PAGES, headingId } from "#shared/docs";

/** Link to a sibling guide (`onboarding.md`, `docs/onboarding.md#anchor`), by file name. */
const DOC_LINK = /^(?:\.\/|(?:\.\.\/)?docs\/)?([\w.-]+\.md)(#.*)?$/;

/**
 * Markdown renderer for the customer guides. Raw HTML in the source is not passed through
 * (`html: false` escapes it) and markdown-it refuses `javascript:`-style links, so the output is
 * safe to inject. Links between guides point to `/docs/<slug>`; other links open in a new tab.
 */
const md = new MarkdownIt({ html: false, linkify: true });

md.renderer.rules.heading_open = (tokens, i, options, _env, self) => {
  const text = tokens[i + 1]?.content ?? "";
  tokens[i]?.attrSet("id", headingId(text));
  return self.renderToken(tokens, i, options);
};

md.renderer.rules.link_open = (tokens, i, options, _env, self) => {
  const token = tokens[i];
  const href = String(token?.attrGet("href") ?? "");
  const doc = DOC_LINK.exec(href);
  const page = DOC_PAGES.find((p) => p.file === doc?.[1]);
  if (page !== undefined) {
    token?.attrSet("href", `/docs/${page.slug}${doc?.[2] ?? ""}`);
  } else if (!href.startsWith("#") && !href.startsWith("/")) {
    token?.attrSet("target", "_blank");
    token?.attrSet("rel", "noopener");
  }
  return self.renderToken(tokens, i, options);
};

/** HTML of `source`; leading comments (the vendoring note) are dropped first. */
export function renderMarkdown(source: string): string {
  return md.render(source.replace(/<!--[\s\S]*?-->\s*/g, ""));
}
