import { inject, provide, reactive, type InjectionKey } from "vue";
import type { Filled } from "@/lib/annotation";

/** What a person filled of one answer or conversation and has not saved, by field. */
export interface AnnotationDraft extends Filled {
  /** Fields whose comment box is open with no comment yet. */
  commenting: Record<string, boolean>;
  /** A save or a removal of this target is on its way. */
  saving: boolean;
  /** False once its form found that what it holds is what is saved. */
  dirty?: boolean;
}

/** The drafts of a page, by trace id or conversation ref. */
export interface Drafts {
  of: (key: string) => AnnotationDraft;
  /** The keys that hold something typed or chosen and not saved. */
  touched: () => string[];
  /** Forgets what a person accepted to lose. */
  discard: (key: string) => void;
}

const DRAFTS: InjectionKey<Drafts> = Symbol("annotation-drafts");

function holds(draft: AnnotationDraft): boolean {
  return (
    draft.dirty !== false &&
    (Object.keys(draft.values).length > 0 ||
      Object.values(draft.comments).some((c) => c.trim() !== ""))
  );
}

function createDrafts(): Drafts {
  const byKey = reactive(new Map<string, AnnotationDraft>());
  return {
    of: (key) => {
      const found = byKey.get(key);
      if (found !== undefined) return found;
      byKey.set(key, {
        values: {},
        comments: {},
        commenting: {},
        saving: false,
      });
      return byKey.get(key) ?? createDrafts().of(key);
    },
    touched: () => [...byKey].filter(([, d]) => holds(d)).map(([key]) => key),
    discard: (key) => {
      byKey.delete(key);
    },
  };
}

/** A page keeps the drafts of its annotation forms while it is shown: a form that comes back finds them. */
export function provideAnnotationDrafts(): Drafts {
  const drafts = createDrafts();
  provide(DRAFTS, drafts);
  return drafts;
}

/** The drafts of the page this component is on. */
export function useAnnotationDrafts(): Drafts {
  return inject(DRAFTS, createDrafts, true);
}

/** The draft of a target, kept by the page; a form with no such page keeps its own. */
export function useAnnotationDraft(key: string): AnnotationDraft {
  return useAnnotationDrafts().of(key);
}
