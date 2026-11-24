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

/**
 * `<a id="name"></a>` alone in a paragraph is an explicit anchor (guides use it for stable link
 * targets). It is the only HTML let through, and only in this exact shape with a plain id.
 */
const ANCHOR = /^<a id="([a-z0-9-]+)"><\/a>$/;

md.core.ruler.push("explicit_anchor", (state) => {
  const tokens = state.tokens;
  for (let i = 0; i + 2 < tokens.length; i++) {
    const [open, inline, close] = [tokens[i], tokens[i + 1], tokens[i + 2]];
    const id = ANCHOR.exec(inline?.content ?? "")?.[1];
    if (
      open?.type !== "paragraph_open" ||
      close?.type !== "paragraph_close" ||
      id === undefined
    ) {
      continue;
    }
    const html = new state.Token("html_block", "", 0);
    html.content = `<a id="${id}"></a>\n`;
    tokens.splice(i, 3, html);
  }
});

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
