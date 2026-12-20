import { useQuery } from "@tanstack/vue-query";
import { computed, ref, watch } from "vue";
import { getLegalLinksOptions } from "@/generated/api/@tanstack/vue-query.gen";

/** localStorage key holding the terms version the user accepted in this browser. */
const TERMS_KEY = "ctxflow-terms-accepted";

/**
 * The terms settings of the instance and whether this browser accepted their configured version.
 * `failed` is true when the settings could not be loaded: the page fails closed, because without
 * them it cannot tell whether acceptance is required.
 */
export function useTerms() {
  const {
    data: legal,
    error,
    isPending: pending,
  } = useQuery(getLegalLinksOptions());
  const failed = computed(() => error.value != null);
  const termsUrl = computed(() => legal.value?.termsUrl ?? "");
  const privacyUrl = computed(() => legal.value?.privacyUrl ?? "");
  const termsVersion = computed(() => legal.value?.termsVersion ?? "");
  const accepted = ref(false);

  // Ticked iff the stored version is the configured one; read once the settings are there.
  watch(
    legal,
    () => {
      try {
        accepted.value =
          termsUrl.value !== "" &&
          localStorage.getItem(TERMS_KEY) === termsVersion.value;
      } catch {
        // Storage unavailable (privacy mode): the box starts unticked.
      }
    },
    { immediate: true },
  );

  /** Remembers the accepted version; a storage failure never blocks the submit. */
  function remember(): void {
    if (termsUrl.value === "" || !accepted.value) return;
    try {
      localStorage.setItem(TERMS_KEY, termsVersion.value);
    } catch {
      // Ignore: the box is just unticked on the next visit.
    }
  }

  return { pending, failed, termsUrl, privacyUrl, accepted, remember };
}
