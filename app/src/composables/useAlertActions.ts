/**
 * The actions on one rule, and on what they change: the rules, the episodes and the side menu are read again. Each
 * answers the notice to show; the caller shows it where its person looks.
 */
import {
  useMutation,
  useQueryClient,
  type QueryClient,
} from "@tanstack/vue-query";
import { computed } from "vue";
import {
  deleteAlertRuleMutation,
  updateAlertRuleMutation,
} from "@/generated/api/@tanstack/vue-query.gen";
import type {
  AlertsRuleBody as Rule,
  AlertsRulePatchBody as RulePatch,
} from "@/generated/api/types.gen";
import { formatAlertClock } from "@/lib/alerts";
import type { Notice } from "@/lib/notice";

export type Silence = NonNullable<RulePatch["silence"]>;

/** The testid of the success notice of an action on a rule. */
export const RULE_NOTICE = "alert-rule-notice";

/** The silences that end by themselves. */
const TIMED: ReadonlySet<Silence> = new Set(["1h", "8h", "24h", "7d"]);

/** The queries that a change of a rule makes stale, in every project and environment. */
const RULE_QUERIES = ["listAlertRules", "getAlertRule", "listAlertEpisodes"];

/** Reads again the queries of these operations, in every project and environment. */
export function invalidateOperations(
  queryClient: QueryClient,
  operations: readonly string[],
): Promise<void> {
  return queryClient.invalidateQueries({
    predicate: (q) => {
      const [key] = q.queryKey;
      return (
        typeof key === "object" &&
        key !== null &&
        "_id" in key &&
        operations.includes(String(key._id))
      );
    },
  });
}

/** Silence, enable or delete the rules of a project. */
export function useAlertActions(projectId: string) {
  const queryClient = useQueryClient();
  const update = useMutation(updateAlertRuleMutation());
  const remove = useMutation(deleteAlertRuleMutation());

  const refresh = (): Promise<void> =>
    invalidateOperations(queryClient, RULE_QUERIES);

  async function patch(rule: Rule, body: RulePatch): Promise<Rule> {
    const changed = await update.mutateAsync({
      path: { projectId, ruleId: rule.id },
      body,
    });
    await refresh();
    return changed;
  }

  async function silence(rule: Rule, value: Silence): Promise<Notice> {
    const { silencedUntil } = await patch(rule, { silence: value });
    if (value === "off")
      return {
        testid: RULE_NOTICE,
        title: `“${rule.name}” is no longer silenced`,
        detail: "It sends notices again from the next check.",
      };
    const until =
      TIMED.has(value) && silencedUntil !== null
        ? `until ${formatAlertClock(silencedUntil, Date.now())}`
        : "until you turn it back on";
    return {
      testid: RULE_NOTICE,
      title: `“${rule.name}” is silenced ${until}`,
      detail:
        "It keeps checking and records episodes. It sends no notice until then.",
    };
  }

  async function toggle(rule: Rule): Promise<Notice> {
    await patch(rule, { enabled: !rule.enabled });
    return {
      testid: RULE_NOTICE,
      title: `“${rule.name}” is ${rule.enabled ? "disabled" : "enabled"}`,
      detail: rule.enabled
        ? "It is not checked until you enable it again."
        : "It is checked again from now.",
    };
  }

  async function destroy(rule: Rule): Promise<Notice> {
    await remove.mutateAsync({ path: { projectId, ruleId: rule.id } });
    await refresh();
    return { testid: RULE_NOTICE, title: `“${rule.name}” is deleted` };
  }

  return {
    silence,
    toggle,
    destroy,
    refresh,
    busy: computed(() => update.isPending.value || remove.isPending.value),
  };
}
