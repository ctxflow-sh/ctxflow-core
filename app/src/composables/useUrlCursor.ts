import { useQueryParam } from "@/composables/useQueryParam";
import { omitParams } from "@/lib/route-query";
import { computed } from "vue";
import { useRoute, useRouter } from "vue-router";

/** The trail param with the cursor being left added (`undefined`: the newest page, an empty item). */
export function pushTrail(
  trail: string | undefined,
  cursor: string | undefined,
): string[] {
  return [...(trail ? trail.split(",") : []), cursor ?? ""];
}

/** The cursor of the page before (`undefined`: the newest page) and the trail that leads to it. */
export function popTrail(trail: string | undefined): {
  previous: string | undefined;
  rest: string[];
} {
  const rest = trail ? trail.split(",") : [];
  const previous = rest.pop() || undefined;
  return { previous, rest };
}

/**
 * Keyset cursor of one list held in the URL query (`name`), so Back / Forward and reloads keep the
 * page. The cursors that led to the current page are kept in the URL too (`<name>_trail`,
 * comma-separated, oldest first, an empty item is the newest page), so Newer restores this list's
 * previous cursor and leaves every other param (and every other list on the page) as it is. It
 * never uses the browser's Back, which two lists on one page would share.
 */
export function useUrlCursor(name: string) {
  const route = useRoute();
  const router = useRouter();
  const trailName = `${name}_trail`;
  const param = useQueryParam();
  const cursor = computed(() => param(name) || undefined);

  /** The current query with this list's cursor and trail replaced (`undefined` cursor: newest page). */
  function queryWith(next: string | undefined, trail: string[]) {
    const rest = omitParams(
      route.query,
      (key) => key === name || key === trailName,
    );
    return {
      ...rest,
      ...(next === undefined ? {} : { [name]: next }),
      ...(trail.length === 0 ? {} : { [trailName]: trail.join(",") }),
    };
  }
  async function older(next: string): Promise<void> {
    await router.push({
      query: queryWith(next, pushTrail(param(trailName), cursor.value)),
    });
  }
  async function newer(): Promise<void> {
    const { previous, rest } = popTrail(param(trailName));
    await router.push({ query: queryWith(previous, rest) });
  }
  return {
    cursor,
    hasNewer: computed(() => cursor.value !== undefined),
    older,
    newer,
    /** Names of the query params of this list (to drop them when the list starts again). */
    params: [name, trailName] as const,
  };
}
