import { useQuery } from "@tanstack/vue-query";
import { computed, toValue, type MaybeRefOrGetter } from "vue";
import { getEnvironmentStatusOptions } from "@/generated/api/@tanstack/vue-query.gen";
import type { EnvironmentsStatusBody as EnvironmentStatus } from "@/generated/api/types.gen";

/**
 * Ingest status of an environment. It starts from `seed` (the environment's row of the project
 * list, which already carries its status), so no request is made on load; `refresh` asks the
 * server and the answer replaces the seed. The shell and the views share one query per
 * environment. A null id makes no request.
 */
export function useEnvironmentStatus(
  environmentId: MaybeRefOrGetter<string | null>,
  seed: MaybeRefOrGetter<EnvironmentStatus | null>,
) {
  const query = useQuery(
    computed(() => ({
      ...getEnvironmentStatusOptions({
        path: { environmentId: toValue(environmentId) ?? "" },
      }),
      enabled: false,
    })),
  );
  /** The live answer once there is one, else the seed. */
  const status = computed(() =>
    toValue(environmentId) === null
      ? toValue(seed)
      : (query.data.value ?? toValue(seed)),
  );
  async function refresh(): Promise<void> {
    if (toValue(environmentId) !== null) await query.refetch();
  }
  return { status, refresh };
}
