import { inject, provide, reactive, type InjectionKey } from "vue";

/** What a person filled of one trace and has not saved, by field. */
interface AnnotationDraft {
  values: Record<string, number | boolean | string>;
  comments: Record<string, string>;
  /** Fields whose comment box is open with no comment yet. */
  commenting: Record<string, boolean>;
  /** A save or a removal of this trace is on its way. */
  saving: boolean;
}

type Drafts = (traceId: string) => AnnotationDraft;

const DRAFTS: InjectionKey<Drafts> = Symbol("annotation-drafts");

function createDrafts(): Drafts {
  const byTrace = new Map<string, AnnotationDraft>();
  return (traceId) => {
    const found = byTrace.get(traceId);
    if (found !== undefined) return found;
    const draft = reactive<AnnotationDraft>({
      values: {},
      comments: {},
      commenting: {},
      saving: false,
    });
    byTrace.set(traceId, draft);
    return draft;
  };
}

/** A page keeps the drafts of its annotation forms while it is shown: a form that comes back finds them. */
export function provideAnnotationDrafts(): void {
  provide(DRAFTS, createDrafts());
}

/** The draft of a trace, kept by the page; a form with no such page keeps its own. */
export function useAnnotationDraft(traceId: string): AnnotationDraft {
  return inject(DRAFTS, createDrafts, true)(traceId);
}
