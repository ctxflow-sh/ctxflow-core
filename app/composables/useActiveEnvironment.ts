import { z } from "zod";

const activeSchema = z.object({
  projectId: z.string().min(1),
  environmentId: z.string().min(1),
});
/** The environment the user looked at last: the sidebar links its views from any page. */
export type ActiveEnvironment = z.infer<typeof activeSchema>;

/** Last environment viewed, kept in a cookie (read on the server too, so the sidebar renders in SSR). */
export function useActiveEnvironment() {
  const remembered = useState<unknown>(CONVERSATIONS_QUERY_STATE, () => null);
  const cookie = useCookie<unknown>("ctxflow-env", {
    sameSite: "lax",
    maxAge: 60 * 60 * 24 * 30,
  });
  const active = computed<ActiveEnvironment | null>(() => {
    const parsed = activeSchema.safeParse(cookie.value);
    return parsed.success ? parsed.data : null;
  });
  /** Remembers `env` as the active one. */
  function set(env: ActiveEnvironment): void {
    cookie.value = env;
  }
  /** Forgets it (sign-out, organization switch). */
  function clear(): void {
    cookie.value = null;
    remembered.value = null;
  }
  return { active, set, clear };
}
