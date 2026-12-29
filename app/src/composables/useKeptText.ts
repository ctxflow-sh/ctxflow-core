/** What was typed on a queue and has no form on screen to hold it, as text a person can read and copy. */
import { useQuery } from "@tanstack/vue-query";
import { computed, reactive, watch } from "vue";
import type { Drafts } from "@/composables/useAnnotationDrafts";
import type { Chat } from "@/composables/useChat";
import { questionName } from "@/lib/turn-text";
import { listScoreConfigsOptions } from "@/generated/api/@tanstack/vue-query.gen";

/** `text` is what has no form on screen; `nameOf` says how a target is called. */
export function useKeptText(options: {
  projectId: string;
  drafts: Drafts;
  chat: Chat;
  /** The targets whose form is on screen. */
  inForm: () => readonly string[];
  /** The targets of the conversation on screen. */
  current: () => readonly string[];
}) {
  const configs = useQuery(
    listScoreConfigsOptions({ path: { projectId: options.projectId } }),
  );
  /** The names of the targets seen so far: they outlive the chat that showed them. */
  const names = reactive(new Map<string, string>());
  watch(
    () => options.chat.turns.value,
    (turns) => {
      for (const t of turns)
        names.set(
          t.traceId,
          `Answer ${t.seq}, to: ${questionName(t.question)}`,
        );
      const ref = options.chat.head.value?.conversationRef;
      if (ref != null) names.set(ref, "Whole conversation");
    },
    { immediate: true },
  );
  const fieldName = (id: string): string =>
    configs.data.value?.find((f) => f.id === id)?.name ?? "A field";

  /** How a target is called where a person reads of it. */
  const nameOf = (key: string): string =>
    names.get(key) ?? "An answer of another conversation";

  const keys = computed(() => {
    const shown = options.inForm();
    return options.drafts.touched().filter((key) => !shown.includes(key));
  });
  /** Some of it was written on a conversation the person has left. */
  const left = computed(() => {
    const here = options.current();
    return keys.value.some((key) => !here.includes(key));
  });
  const text = computed(() =>
    keys.value
      .map((key) => {
        const { values, comments } = options.drafts.of(key);
        const lines = Object.entries(values).map(([id, v]) => {
          let value = String(v);
          if (typeof v === "boolean") value = v ? "like" : "dislike";
          return `${fieldName(id)}: ${value}`;
        });
        for (const [id, comment] of Object.entries(comments))
          if (comment.trim() !== "")
            lines.push(`${fieldName(id)}, comment: ${comment}`);
        return [nameOf(key), ...lines].join("\n");
      })
      .join("\n\n"),
  );

  return { text, left, nameOf };
}
