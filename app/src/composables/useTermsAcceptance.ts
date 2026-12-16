import { useQuery } from "@tanstack/vue-query";
import { computed, ref, watch } from "vue";
import { orpc } from "@/lib/orpc";

/** localStorage key holding the terms version the user accepted in this browser. */
const TERMS_KEY = "ctxflow-terms-accepted";

/**
 * The terms and privacy settings of the instance and the acceptance state of the form that shows
 * them. Fail closed: when the settings cannot be read, `legalFailed` is true.
 */
export function useTermsAcceptance() {
  const {
    data: legal,
    error: legalError,
    isPending: legalPending,
  } = useQuery(orpc.instance.legal.get.queryOptions());
  const legalFailed = computed(() => legalError.value != null);
  const termsUrl = computed(() => legal.value?.termsUrl ?? "");
  const privacyUrl = computed(() => legal.value?.privacyUrl ?? "");
  const termsVersion = computed(() => legal.value?.termsVersion ?? "");
  const accepted = ref(false);

  // Ticked iff the stored version is the configured one; read once the terms settings are there.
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

  /** Remembers the accepted version; a storage failure never blocks the flow. */
  function rememberTerms(): void {
    if (termsUrl.value === "" || !accepted.value) return;
    try {
      localStorage.setItem(TERMS_KEY, termsVersion.value);
    } catch {
      // Ignore: the box is just unticked on the next visit.
    }
  }

  return {
    legalPending,
    legalFailed,
    termsUrl,
    privacyUrl,
    accepted,
    rememberTerms,
  };
}
