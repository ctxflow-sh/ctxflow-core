/**
 * The current time in ms, ticking every `intervalMs`, or null on the server and until the page has
 * mounted (so the server render and the first client render agree, as in `formatDateTime`).
 */
export function useClientNow(intervalMs = 30_000): Ref<number | null> {
  const now = ref<number | null>(null);
  let timer: ReturnType<typeof setInterval> | undefined;
  onMounted(() => {
    now.value = Date.now();
    timer = setInterval(() => (now.value = Date.now()), intervalMs);
  });
  onBeforeUnmount(() => clearInterval(timer));
  return now;
}
