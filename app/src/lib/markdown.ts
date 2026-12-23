/**
 * The part of Markdown an answer uses, as a tree the chat draws with real elements. Nothing is ever read as
 * HTML, and an image is only its alternative text: no address in an answer is loaded.
 */

export type Inline =
  | { type: "text"; text: string }
  | { type: "code"; text: string }
  | { type: "strong" | "em"; children: Inline[] }
  | { type: "link"; href: string; children: Inline[] };

export type Block =
  | { type: "paragraph"; children: Inline[] }
  | { type: "heading"; children: Inline[] }
  | { type: "code"; text: string }
  | { type: "quote"; children: Inline[] }
  | { type: "list"; ordered: boolean; items: Inline[][] }
  | { type: "table"; head: Inline[][]; rows: Inline[][][] };

/** Code, image, link, strong, emphasis: the first that starts earliest wins. */
const INLINE =
  /`([^`\n]+)`|!\[([^\]\n]*)\]\([^)\n]*\)|\[([^\]\n]+)\]\(([^)\s]+)(?:\s+"[^"\n]*")?\)|\*\*([^\n]+?)\*\*|__([^\n]+?)__|\*([^*\s][^*\n]*?)\*/;

/** Only addresses that open a page or a mail; anything else stays as its text. */
const SAFE_HREF = /^(https?:\/\/|mailto:)/i;

export function parseInline(text: string): Inline[] {
  const found = INLINE.exec(text);
  if (found === null) return text === "" ? [] : [{ type: "text", text }];
  const [all, code, alt, label, href, strong, under, em] = found;
  const before = parseInline(text.slice(0, found.index));
  const after = parseInline(text.slice(found.index + all.length));
  let node: Inline;
  if (code !== undefined) node = { type: "code", text: code };
  else if (alt !== undefined) node = { type: "text", text: alt };
  else if (label !== undefined && href !== undefined)
    node = SAFE_HREF.test(href)
      ? { type: "link", href, children: parseInline(label) }
      : { type: "text", text: all };
  else
    node = {
      type: em === undefined ? "strong" : "em",
      children: parseInline(strong ?? under ?? em ?? ""),
    };
  return [...before, node, ...after];
}

const FENCE = /^\s*```/;
const HEADING = /^\s*#{1,6}\s+(.*)$/;
const BULLET = /^\s*[-*+]\s+(.*)$/;
const NUMBERED = /^\s*\d+[.)]\s+(.*)$/;
const QUOTE = /^\s*>\s?(.*)$/;
const ROW = /^\s*\|(.*)\|\s*$/;
const RULE = /^\s*\|[\s:|-]+\|\s*$/;

const cells = (line: string): Inline[][] =>
  (ROW.exec(line)?.[1] ?? "").split("|").map((c) => parseInline(c.trim()));

const startsBlock = (line: string): boolean =>
  [FENCE, HEADING, BULLET, NUMBERED, QUOTE, ROW].some((r) => r.test(line));

/** One block from the start of `lines`, and how many lines it took. */
function blockAt(lines: readonly string[]): [Block, number] {
  const first = lines[0] ?? "";
  const run = (matches: (line: string) => boolean, from = 0): number => {
    let end = from;
    while (end < lines.length && matches(lines[end] ?? "")) end++;
    return end;
  };
  if (FENCE.test(first)) {
    const end = run((l) => !FENCE.test(l), 1);
    return [{ type: "code", text: lines.slice(1, end).join("\n") }, end + 1];
  }
  const heading = HEADING.exec(first);
  if (heading !== null)
    return [{ type: "heading", children: parseInline(heading[1] ?? "") }, 1];
  for (const [pattern, ordered] of [
    [BULLET, false],
    [NUMBERED, true],
  ] as const) {
    if (!pattern.test(first)) continue;
    const end = run((l) => pattern.test(l));
    const items = lines
      .slice(0, end)
      .map((l) => parseInline(pattern.exec(l)?.[1] ?? ""));
    return [{ type: "list", ordered, items }, end];
  }
  if (QUOTE.test(first)) {
    const end = run((l) => QUOTE.test(l));
    const text = lines.slice(0, end).map((l) => QUOTE.exec(l)?.[1] ?? "");
    return [{ type: "quote", children: parseInline(text.join("\n")) }, end];
  }
  if (ROW.test(first) && RULE.test(lines[1] ?? "")) {
    const end = run((l) => ROW.test(l), 2);
    return [
      {
        type: "table",
        head: cells(first),
        rows: lines.slice(2, end).map(cells),
      },
      end,
    ];
  }
  const end = run((l) => l.trim() !== "" && !startsBlock(l), 1);
  const text = lines.slice(0, end).join("\n");
  return [{ type: "paragraph", children: parseInline(text) }, end];
}

export function parseMarkdown(text: string): Block[] {
  let lines = text.replace(/\r\n?/g, "\n").split("\n");
  const blocks: Block[] = [];
  while (lines.length > 0) {
    if ((lines[0] ?? "").trim() === "") {
      lines = lines.slice(1);
      continue;
    }
    const [block, taken] = blockAt(lines);
    blocks.push(block);
    lines = lines.slice(taken);
  }
  return blocks;
}
