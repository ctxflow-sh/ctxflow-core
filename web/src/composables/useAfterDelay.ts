import {
  ref,
  watch,
  onScopeDispose,
  toValue,
  type Ref,
  type MaybeRefOrGetter,
} from "vue";

/** A wait shorter than this shows nothing: a fast answer must not flash a loading state. */
export const INDICATOR_AFTER_MS = 300;

/**
 * True once `flag` has been true for `ms` without a break (false again as soon as it is false).
 * Use it for every loading part (spinner, skeleton) so an answer under the wait shows none.
 */
export function useAfterDelay(
  flag: MaybeRefOrGetter<boolean>,
  ms: number = INDICATOR_AFTER_MS,
): Ref<boolean> {
  const late = ref(false);
  let timer: ReturnType<typeof setTimeout> | undefined;
  watch(
    () => toValue(flag),
    (on) => {
      clearTimeout(timer);
      if (!on) {
        late.value = false;
        return;
      }

      timer = setTimeout(() => (late.value = true), ms);
    },
    { immediate: true },
  );
  onScopeDispose(() => clearTimeout(timer));
  return late;
}
