/**
 * The part of Markdown an answer uses, as a tree the chat draws with real elements. `marked` only cuts the
 * text into tokens; its HTML output is never used. Nothing is read as HTML, and an image is only its
 * alternative text: no address in an answer is loaded.
 */
import { marked, type Token, type Tokens } from "marked";

export type Inline =
  | { type: "text"; text: string }
  | { type: "code"; text: string }
  | { type: "strong" | "em" | "del"; children: Inline[] }
  | { type: "link"; href: string; children: Inline[] };

export type Block =
  | { type: "paragraph"; children: Inline[] }
  | { type: "plain"; children: Inline[] }
  | { type: "heading"; children: Inline[] }
  | { type: "code"; text: string }
  | { type: "quote"; children: Block[] }
  | { type: "list"; start: number | null; items: Block[][] }
  | { type: "table"; head: Inline[][]; rows: Inline[][][] };

/** Over these, a text (or what is nested past them) is shown as it was written. */
// The lexer is slower than linear: with these, the worst text stays near a fifth of a second.
const MAX_CHARS = 24_000;
/** Marks of emphasis and links, whose pairing is what costs the most. */
const MAX_MARKS = 3_000;
const MAX_DEPTH = 8;

const FENCE = /^ {0,3}(`{3,})([^`]*)$/;
/** A run of backticks up to the next run of the same length, on one line. */
const CODE_SPAN = /(?<![\\`])(`+)[^`]+\1(?!`)/g;

/** The fence of the code block that is open after `line`; empty outside one. */
function fenceAfter(open: string, line: string): string {
  const match = FENCE.exec(line);
  const run = match?.[1];
  if (run === undefined) return open;
  if (open === "") return run;
  return run.startsWith(open) && match?.[2]?.trim() === "" ? "" : open;
}

/** The marks the lexer has to pair: what is in a code block or inline code costs it nothing. */
function marks(text: string): number {
  let fence = "";
  let count = 0;
  for (const line of text.split("\n")) {
    const after = fenceAfter(fence, line);
    if (fence === "" && after === "")
      count += line.replace(CODE_SPAN, "").match(/[*_[]/g)?.length ?? 0;
    fence = after;
  }
  return count;
}

const tooMuch = (text: string): boolean =>
  text.length > MAX_CHARS || marks(text) > MAX_MARKS;

/** Only addresses that open a page or a mail; anything else stays as its text. */
const SAFE_HREF = /^(https?:\/\/|mailto:)/i;

const ENTITIES: Record<string, string> = {
  "&amp;": "&",
  "&lt;": "<",
  "&gt;": ">",
  "&quot;": '"',
  "&#39;": "'",
};
const decoded = (text: string): string =>
  text.replace(/&(amp|lt|gt|quot|#39);/g, (e) => ENTITIES[e] ?? e);

const written = (text: string): Inline => ({ type: "text", text });

function inlineOf(token: Token, depth: number): Inline[] {
  const inner = (): Inline[] =>
    "tokens" in token && token.tokens !== undefined
      ? inlines(token.tokens, depth + 1)
      : [];
  switch (token.type) {
    case "strong":
    case "em":
    case "del":
      return [{ type: token.type, children: inner() }];
    case "codespan":
      return [{ type: "code", text: String(token.text) }];
    case "br":
      return [written("\n")];
    case "image":
      return [written(decoded(String(token.text)))];
    case "link": {
      const href = String(token.href);
      return SAFE_HREF.test(href)
        ? [{ type: "link", href, children: inner() }]
        : [written(token.raw)];
    }
    case "text":
      return "tokens" in token && token.tokens !== undefined
        ? inner()
        : [written(decoded(String(token.text)))];
    case "escape":
      return [written(String(token.text))];
    default:
      return [written(token.raw)];
  }
}

function inlines(tokens: readonly Token[], depth: number): Inline[] {
  if (depth > MAX_DEPTH) return [written(tokens.map((t) => t.raw).join(""))];
  return tokens.flatMap((t) => inlineOf(t, depth));
}

const isList = (token: Token): token is Tokens.List => token.type === "list";
const isTable = (token: Token): token is Tokens.Table => token.type === "table";

function blockOf(token: Token, depth: number): Block[] {
  const inner = (): Inline[] =>
    "tokens" in token && token.tokens !== undefined
      ? inlines(token.tokens, depth)
      : [written(token.raw)];
  if (isList(token))
    return [
      {
        type: "list",
        start: token.ordered ? Number(token.start) : null,
        items: token.items.map((item) => blocks(item.tokens, depth + 1)),
      },
    ];
  if (isTable(token))
    return [
      {
        type: "table",
        head: token.header.map((c) => inlines(c.tokens, depth)),
        rows: token.rows.map((r) => r.map((c) => inlines(c.tokens, depth))),
      },
    ];
  switch (token.type) {
    case "space":
    case "def":
      return [];
    case "paragraph":
      return [{ type: "paragraph", children: inner() }];
    case "heading":
      return [{ type: "heading", children: inner() }];
    case "text":
      return [{ type: "plain", children: inner() }];
    case "code":
      return [{ type: "code", text: String(token.text) }];
    case "blockquote":
      return [
        {
          type: "quote",
          children: blocks(
            "tokens" in token ? (token.tokens ?? []) : [],
            depth + 1,
          ),
        },
      ];
    default:
      return [{ type: "paragraph", children: [written(token.raw.trimEnd())] }];
  }
}

function blocks(tokens: readonly Token[], depth: number): Block[] {
  if (depth > MAX_DEPTH)
    return [
      {
        type: "paragraph",
        children: [written(tokens.map((t) => t.raw).join(""))],
      },
    ];
  return tokens.flatMap((t) => blockOf(t, depth));
}

/** The whole text as one paragraph, as it was written. */
export const asWritten = (text: string): Block[] => [
  { type: "paragraph", children: [written(text)] },
];

/** The blocks of a text, in order. A text too long, or one the lexer cannot take, stays as it was written. */
export function parseMarkdown(text: string): Block[] {
  if (tooMuch(text)) return asWritten(text);
  try {
    return blocks(marked.lexer(text), 0);
  } catch {
    return asWritten(text);
  }
}
