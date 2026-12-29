import { ref, type Ref } from "vue";

/** The keys of the rows that are open, and the switch of one of them. */
export function useToggleSet(initial: Iterable<string> = []): {
  open: Ref<Set<string>>;
  toggle: (key: string) => void;
} {
  const open = ref(new Set<string>(initial));
  function toggle(key: string): void {
    const next = new Set(open.value);
    if (next.has(key)) next.delete(key);
    else next.add(key);
    open.value = next;
  }
  return { open, toggle };
}
