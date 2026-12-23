import { readonly, ref } from "vue";

/** A success notice: a bar at the top of the page, or a block in the login card (see `SuccessNotice`). */
export interface Notice {
  title: string;
  /** An optional second line. */
  detail?: string;
  testid: string;
  /** The email of the account the notice is about; the login page fills its field with it. */
  email?: string;
}

interface Held extends Notice {
  /** The path the notice was shown on; unknown (undefined) until the navigation that carries it ends. */
  path: string | undefined;
}

const current = ref<Held | null>(null);

/** The notice on screen (one at a time); null when there is none. */
export const currentNotice = readonly(current);

/** Shows a notice, replacing the one on screen; leave `path` out inside a navigation (`settleNotice` sets it). */
export function showNotice(notice: Notice, path?: string): void {
  current.value = { ...notice, path };
}

/** Closes the notice on screen. */
export function dismissNotice(): void {
  current.value = null;
}

/**
 * Called after every navigation: the first one after a notice fixes its page; a later one on another path closes it,
 * unless the page itself moved on (a `replace`, as the home page does to open an environment).
 */
export function settleNotice(path: string, replaced: boolean): void {
  const held = current.value;
  if (held === null) return;
  if (held.path === undefined || replaced) held.path = path;
  else if (held.path !== path) current.value = null;
}
