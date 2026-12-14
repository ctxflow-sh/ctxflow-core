import { useQueryParam } from "@/composables/useQueryParam";
import { computed } from "vue";
import { useRoute, useRouter } from "vue-router";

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
    const rest = Object.fromEntries(
      Object.entries(route.query).filter(
        ([key]) => key !== name && key !== trailName,
      ),
    );
    return {
      ...rest,
      ...(next === undefined ? {} : { [name]: next }),
      ...(trail.length === 0 ? {} : { [trailName]: trail.join(",") }),
    };
  }
  const trail = (): string[] => {
    const raw = param(trailName);
    return raw === "" ? [] : raw.split(",");
  };

  async function older(next: string): Promise<void> {
    await router.push({
      query: queryWith(next, [...trail(), cursor.value ?? ""]),
    });
  }
  async function newer(): Promise<void> {
    const before = trail();
    const previous = before.pop();
    await router.push({ query: queryWith(previous || undefined, before) });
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
