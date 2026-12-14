import type { Router } from "vue-router";

const MARKER_KEY = "ctxflow:chunk-reload";
/** A second reload of the same target inside this window means the chunk is still missing. */
const LOOP_WINDOW_MS = 30_000;

const CHUNK_ERROR =
  /failed to fetch dynamically imported module|error loading dynamically imported module|importing a module script failed|unable to preload css/i;

/** True when the error is a lazy chunk that could not load (typically a deploy removed its hashed file). */
export function isChunkLoadError(error: unknown): boolean {
  return error instanceof Error && CHUNK_ERROR.test(error.message);
}

function recentlyReloaded(target: string): boolean {
  try {
    const raw = sessionStorage.getItem(MARKER_KEY);
    if (raw === null) return false;
    const marker: unknown = JSON.parse(raw);
    return (
      typeof marker === "object" &&
      marker !== null &&
      "path" in marker &&
      "at" in marker &&
      marker.path === target &&
      typeof marker.at === "number" &&
      Date.now() - marker.at < LOOP_WINDOW_MS
    );
  } catch {
    return false;
  }
}

function clearMarker(): void {
  try {
    sessionStorage.removeItem(MARKER_KEY);
  } catch {
    // Storage unavailable: there is no marker to clear.
  }
}

let reloading = false;

/** True once a reload was started: the failures that follow are its cause, not news. */
export function isReloading(): boolean {
  return reloading;
}

/**
 * Reloads the page at `target` once. Returns false when it already did so recently (no reload
 * loop) or when the target leaves this origin (a router path like `//host/x` resolves there).
 */
function reloadOnce(target: string): boolean {
  const url = new URL(target, window.location.origin);
  if (url.origin !== window.location.origin) return false;
  if (recentlyReloaded(target)) return false;
  try {
    sessionStorage.setItem(
      MARKER_KEY,
      JSON.stringify({ path: target, at: Date.now() }),
    );
  } catch {
    // Without storage the loop guard cannot work: do not reload.
    return false;
  }
  reloading = true;
  // Assigning the current address with a fragment only scrolls: it takes a real reload.
  if (url.href === window.location.href) window.location.reload();
  else window.location.assign(url.href);
  return true;
}

/**
 * A tab that stays open across a deploy still points at hashed chunks that no longer exist. When a
 * lazy route chunk fails to load, one full reload to the page the user was going to fetches the new
 * build. A sessionStorage marker stops a second reload of the same target, so a chunk that stays
 * missing ends as a plain navigation error instead of a loop. Install it before the router starts.
 */
export function installChunkReload(router: Router): void {
  // The target of the navigation in flight: Vite reports a failed preload before the router does.
  let pending: string | null = null;
  router.beforeEach((to) => {
    pending = to.fullPath;
  });
  router.afterEach((_to, _from, failure) => {
    pending = null;
    if (failure === undefined) clearMarker();
  });
  router.onError((error, to) => {
    pending = null;
    if (isChunkLoadError(error)) reloadOnce(to.fullPath);
  });
  window.addEventListener("vite:preloadError", (event) => {
    const target =
      pending ??
      window.location.pathname + window.location.search + window.location.hash;
    if (reloadOnce(target)) event.preventDefault();
  });
}

/**
 * Last resort when the first page still cannot load after the one reload: a plain message in place
 * of the blank page the app would leave. Later navigations keep the current page and need no help.
 */
export function showLoadError(root: HTMLElement): void {
  const message = document.createElement("p");
  message.setAttribute("data-testid", "chunk-load-error");
  message.textContent =
    "This page could not be loaded. A new version may have been released. ";
  const retry = document.createElement("button");
  retry.type = "button";
  retry.addEventListener("click", () => {
    window.location.reload();
  });
  retry.textContent = "Try again";
  message.append(retry);
  root.replaceChildren(message);
}
