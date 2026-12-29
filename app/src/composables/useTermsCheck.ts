import { ref, watch, type Ref } from "vue";

/** The "accept the terms" warning of an account form; it clears once `accepted`. */
export function useTermsWarning(accepted: Ref<boolean>): Ref<boolean> {
  const warning = ref(false);
  watch(accepted, (value) => {
    if (value) warning.value = false;
  });
  return warning;
}

/**
 * The terms warning of a form and its check: `ensureTerms` is true when the terms are accepted or not `required`,
 * else it shows the warning and focuses the checkbox with `id`.
 */
export function useTermsCheck(
  accepted: Ref<boolean>,
  required: () => boolean,
  id: string,
): { termsWarning: Ref<boolean>; ensureTerms: () => boolean } {
  const termsWarning = useTermsWarning(accepted);
  function ensureTerms(): boolean {
    if (!required() || accepted.value) return true;
    termsWarning.value = true;
    document.getElementById(id)?.focus();
    return false;
  }
  return { termsWarning, ensureTerms };
}
