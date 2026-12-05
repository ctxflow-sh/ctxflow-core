import { deleteImpactSchema, type DeleteImpact } from "#shared/purge";

/**
 * Impact of a delete (R4) for a `DangerZone`: loaded once the user may delete and again each time
 * the confirmation opens, so the counts are the ones of that moment. `impact` stays null until the
 * first answer (the zone is not shown before, so it never flashes zeros).
 */
export function useDeleteImpact(
  url: string,
  enabled: MaybeRefOrGetter<boolean>,
) {
  const open = ref(false);
  const { data: impact, refresh } = useFetch<DeleteImpact>(url, {
    key: `delete-impact:${url}`,
    immediate: false,
    server: false,
    transform: (raw) => deleteImpactSchema.parse(raw),
  });
  watch(
    () => toValue(enabled),
    (on) => {
      if (on && impact.value === undefined) void refresh();
    },
    { immediate: true },
  );
  watch(open, (isOpen) => {
    if (isOpen) void refresh();
  });
  return { impact, open, refresh };
}
