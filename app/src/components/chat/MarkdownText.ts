/** The text of an answer, drawn from its Markdown (see `parseMarkdown`): elements only, never HTML. */
import {
  computed,
  createTextVNode,
  defineComponent,
  h,
  type VNodeChild,
} from "vue";
import {
  asWritten,
  parseMarkdown,
  type Block,
  type Inline,
} from "@/lib/markdown";

const CODE = "rounded-[5px] bg-secondary px-1 py-px font-mono text-[13px]";

function inline(nodes: readonly Inline[]): VNodeChild[] {
  return nodes.map((node) => {
    switch (node.type) {
      case "text":
        return createTextVNode(node.text);
      case "code":
        return h("code", { class: CODE }, node.text);
      case "link":
        return h(
          "a",
          {
            href: node.href,
            target: "_blank",
            rel: "noopener noreferrer nofollow",
            class: "text-primary underline underline-offset-2",
          },
          inline(node.children),
        );
      default:
        return h(node.type, inline(node.children));
    }
  });
}

function cellRow(tag: "th" | "td", row: readonly Inline[][]): VNodeChild {
  return h(
    "tr",
    row.map((c) =>
      h(
        tag,
        { class: "border-b border-border px-2.5 py-1.5 text-left text-sm" },
        inline(c),
      ),
    ),
  );
}

function block(b: Block): VNodeChild {
  switch (b.type) {
    case "paragraph":
      return h("p", { class: "whitespace-pre-wrap" }, inline(b.children));
    case "plain":
      return h("span", { class: "whitespace-pre-wrap" }, inline(b.children));
    case "heading":
      return h("p", { class: "font-semibold" }, inline(b.children));
    case "code":
      return h(
        "pre",
        {
          class:
            "overflow-x-auto rounded-md border border-border bg-background p-2.5 font-mono text-xs",
        },
        b.text,
      );
    case "quote":
      return h(
        "blockquote",
        {
          class:
            "flex flex-col gap-2 border-l-2 border-border pl-3 text-muted-foreground",
        },
        b.children.map(block),
      );
    case "list":
      return h(
        b.start === null ? "ul" : "ol",
        {
          class: b.start === null ? "list-disc pl-6" : "list-decimal pl-6",
          ...(b.start === null ? {} : { start: b.start }),
        },
        b.items.map((item) =>
          h("li", h("div", { class: "flex flex-col gap-1" }, item.map(block))),
        ),
      );
    case "table":
      return h("div", { class: "overflow-x-auto" }, [
        h("table", { class: "border-collapse" }, [
          h("thead", [cellRow("th", b.head)]),
          h(
            "tbody",
            b.rows.map((row) => cellRow("td", row)),
          ),
        ]),
      ]);
  }
}

/** The elements of a text; a fault in drawing them leaves the text as written, never the page without it. */
function drawn(text: string): VNodeChild[] {
  try {
    return parseMarkdown(text).map(block);
  } catch {
    return asWritten(text).map(block);
  }
}

export default defineComponent({
  props: { text: { type: String, required: true } },
  setup(props) {
    const nodes = computed(() => drawn(props.text));
    return () =>
      h(
        "div",
        { class: "flex min-w-0 flex-col gap-2 break-words" },
        nodes.value,
      );
  },
});
