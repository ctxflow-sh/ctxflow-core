import { onBeforeUnmount, onMounted, ref, type Ref } from "vue";

/**
 * The current time in ms, ticking every `intervalMs`, or null until the component has mounted
 * (as `formatDateTime` expects).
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
