import { computed, ref } from "vue";
import { forgetConversationsQuery } from "@/composables/useConversationsListQuery";
import { readCookie, writeCookie } from "@/lib/cookie";

/** The environment the user looked at last: the sidebar links its views from any page. */
export interface ActiveEnvironment {
  projectId: string;
  environmentId: string;
}

const COOKIE = "ctxflow-env";
const MAX_AGE_SECONDS = 60 * 60 * 24 * 30;

/** The cookie value when it is an `ActiveEnvironment`, else null. */
function parse(value: unknown): ActiveEnvironment | null {
  if (typeof value !== "object" || value === null) return null;
  const { projectId, environmentId } = Object.fromEntries(
    Object.entries(value),
  );
  return typeof projectId === "string" &&
    projectId !== "" &&
    typeof environmentId === "string" &&
    environmentId !== ""
    ? { projectId, environmentId }
    : null;
}

const stored = ref<ActiveEnvironment | null>(parse(readCookie(COOKIE)));

/** Last environment viewed, kept in a cookie (30 days). */
export function useActiveEnvironment() {
  const active = computed(() => stored.value);
  /** Remembers `env` as the active one. */
  function set(env: ActiveEnvironment): void {
    stored.value = env;
    writeCookie(COOKIE, env, MAX_AGE_SECONDS);
  }
  /** Forgets it, and the remembered conversations query (sign-out, organization switch). */
  function clear(): void {
    stored.value = null;
    forgetConversationsQuery();
    writeCookie(COOKIE, null, MAX_AGE_SECONDS);
  }
  return { active, set, clear };
}
