import { ref, type Ref } from "vue";
import { errorStatus } from "@/lib/errors";

/** The state of the auth requests of a sign-in or sign-up page: one in flight, and the code of the last failure. */
export function useAuthRequest(): {
  pending: Ref<boolean>;
  failure: Ref<string | undefined>;
  run: (
    request: () => Promise<{ error?: unknown }>,
    fallback: string,
    byStatus?: Readonly<Record<number, string>>,
  ) => Promise<boolean>;
} {
  const pending = ref(false);
  const failure = ref<string | undefined>(undefined);

  /** Runs an auth request, mapping a failed result to an error code; true when it went through. */
  async function run(
    request: () => Promise<{ error?: unknown }>,
    fallback: string,
    byStatus: Readonly<Record<number, string>> = {},
  ): Promise<boolean> {
    pending.value = true;
    failure.value = undefined;
    try {
      const result = await request();
      if (result.error === undefined || result.error === null) return true;
      const status = errorStatus(result.error) ?? 0;
      failure.value =
        status === 429 ? "rate_limited" : (byStatus[status] ?? fallback);
    } catch {
      failure.value = fallback;
    } finally {
      pending.value = false;
    }
    return false;
  }

  return { pending, failure, run };
}

/** `page` with the return target `next` as its query; the root needs none. */
export function returnPath(page: "/login" | "/register", next: string): string {
  return next === "/" ? page : `${page}?next=${encodeURIComponent(next)}`;
}
