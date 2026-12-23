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

/** Only addresses that open a page or a mail; anything else stays as its text. */
const SAFE_HREF = /^(https?:\/\/|mailto:)/i;

/** The inline marks, and the node each match stands for. */
const MARKS: readonly [RegExp, (match: RegExpExecArray) => Inline][] = [
  [/`([^`\n]+)`/, (m) => ({ type: "code", text: m[1] ?? "" })],
  [/!\[([^\]\n]*)\]\([^)\n]*\)/, (m) => ({ type: "text", text: m[1] ?? "" })],
  [/\[([^[\]\n]+)\]\(([^()\n]+)\)/, link],
  [/\*\*([^*\n]+)\*\*/, (m) => marked("strong", m[1])],
  [/__([^_\n]+)__/, (m) => marked("strong", m[1])],
  [/\*([^*\s][^*\n]*)\*/, (m) => marked("em", m[1])],
];

function marked(type: "strong" | "em", text = ""): Inline {
  return { type, children: parseInline(text) };
}

function link(match: RegExpExecArray): Inline {
  const [all, label = "", target = ""] = match;
  const href = target.trim().split(" ")[0] ?? "";
  return SAFE_HREF.test(href)
    ? { type: "link", href, children: parseInline(label) }
    : { type: "text", text: all };
}

/** Text as its marks: the one that starts first wins. */
function parseInline(text: string): Inline[] {
  let first: { match: RegExpExecArray; node: Inline } | null = null;
  for (const [pattern, make] of MARKS) {
    const match = pattern.exec(text);
    if (match !== null && (first === null || match.index < first.match.index))
      first = { match, node: make(match) };
  }
  if (first === null) return text === "" ? [] : [{ type: "text", text }];
  const { match, node } = first;
  return [
    ...parseInline(text.slice(0, match.index)),
    node,
    ...parseInline(text.slice(match.index + match[0].length)),
  ];
}

const FENCE = /^\s*```/;
const HEADING = /^\s*#{1,6}\s(.*)$/;
const BULLET = /^\s*[-*+]\s(.*)$/;
const NUMBERED = /^\s*\d{1,9}[.)]\s(.*)$/;
const QUOTE = /^\s*>(.*)$/;
/** What the line under the head of a table is made of. */
const RULE = /^[\s:|-]+$/;

const isRow = (line: string): boolean => {
  const trimmed = line.trim();
  return trimmed.startsWith("|") && trimmed.endsWith("|");
};

const cells = (line: string): Inline[][] =>
  line
    .trim()
    .slice(1, -1)
    .split("|")
    .map((c) => parseInline(c.trim()));

const startsBlock = (line: string): boolean =>
  isRow(line) ||
  [FENCE, HEADING, BULLET, NUMBERED, QUOTE].some((r) => r.test(line));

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
      .map((l) => parseInline((pattern.exec(l)?.[1] ?? "").trim()));
    return [{ type: "list", ordered, items }, end];
  }
  if (QUOTE.test(first)) {
    const end = run((l) => QUOTE.test(l));
    const text = lines
      .slice(0, end)
      .map((l) => (QUOTE.exec(l)?.[1] ?? "").trimStart());
    return [{ type: "quote", children: parseInline(text.join("\n")) }, end];
  }
  if (isRow(first) && isRow(lines[1] ?? "") && RULE.test(lines[1] ?? "")) {
    const end = run(isRow, 2);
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

/** The blocks of a text, in order. */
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
