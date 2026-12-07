import { deleteImpactSchema, type DeleteImpact } from "#shared/purge";

/**
 * Impact of a delete for a `DangerZone`, read only when the confirmation opens (and again each
 * time it opens), so the counts are the ones of that moment and nothing is requested before. `impact`
 * stays null until the first answer: the dialog shows its loading state, never zeros.
 */
export function useDeleteImpact(url: string) {
  const open = ref(false);
  const { data: impact, refresh } = useFetch<DeleteImpact>(url, {
    key: `delete-impact:${url}`,
    immediate: false,
    server: false,
    transform: (raw) => deleteImpactSchema.parse(raw),
  });
  watch(open, (isOpen) => {
    if (isOpen) void refresh();
  });
  return { impact, open, refresh };
}
