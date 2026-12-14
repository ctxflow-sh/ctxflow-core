import {
  partialMatchKey,
  useQueryClient,
  type Query,
  type QueryKey,
} from "@tanstack/vue-query";
import { useActiveEnvironment } from "@/composables/useActiveEnvironment";
import { loadSession } from "@/composables/useSession";
import { abortWindowReads } from "@/composables/useWindowRead";

/** Tells which cached queries an organization change leaves as they are. */
export type KeepQuery = (query: Query) => boolean;

/** Spares the queries whose key starts with one of `keys`. */
export function keepQueries(...keys: QueryKey[]): KeepQuery {
  return (query) => keys.some((key) => partialMatchKey(query.queryKey, key));
}

/**
 * What to run right after the active organization changed (switch, create, accept an invitation,
 * restore): query keys do not hold the organization, so every cached answer belongs to the old one
 * and goes before any page of the new one reads. Call it BEFORE navigating. `keep` spares the
 * queries a page still needs until it navigates away (the invitation being answered), whose
 * reset would make it flash an error state.
 */
export function useOrganizationChange() {
  const queryClient = useQueryClient();
  const { clear: forgetEnvironment } = useActiveEnvironment();
  return async function afterOrganizationChange(
    keep?: KeepQuery,
  ): Promise<void> {
    forgetEnvironment();
    abortWindowReads();
    const dropped =
      keep === undefined ? undefined : { predicate: (q: Query) => !keep(q) };
    await queryClient.cancelQueries(dropped);
    // The session first: readers that fetch again after the reset then key on the new organization.
    await loadSession();
    // Reset (not remove): mounted readers drop the old data and fetch again at once.
    await queryClient.resetQueries(dropped);
  };
}
