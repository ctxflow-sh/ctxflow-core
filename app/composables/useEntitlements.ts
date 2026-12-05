import type { EntitlementsResponse } from "#shared/entitlements";

/**
 * What the active organization may use, from `GET /api/entitlements`. It only hides what the server
 * would refuse anyway: the server enforces every paid feature. A limit that is absent has no limit.
 * In Cloud with no active organization the API answers 409, and `entitlements` stays empty.
 */
export function useEntitlements() {
  const fetcher = useRequestFetch();
  const { data, refresh } = useAsyncData<EntitlementsResponse>(
    "entitlements",
    () => fetcher<EntitlementsResponse>("/api/entitlements"),
  );

  function hasFeature(name: string): boolean {
    return data.value?.features.some((f) => f.name === name) ?? false;
  }

  function getLimit(name: string): number | null {
    return data.value?.limits[name] ?? null;
  }

  return { entitlements: data, hasFeature, getLimit, refresh };
}
