/**
 * The actions on one rule, and on what they change: the rules, the episodes and the side menu are read again. Each
 * answers the notice to show; the caller shows it where its person looks.
 */
import { useMutation, useQueryClient } from "@tanstack/vue-query";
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

const SILENCE_MS: Partial<Record<Silence, number>> = {
  "1h": 3_600_000,
  "8h": 8 * 3_600_000,
  "24h": 86_400_000,
  "7d": 7 * 86_400_000,
};

/** The queries that a change of a rule makes stale, in every project and environment. */
const CHANGED = ["listAlertRules", "getAlertRule", "listAlertEpisodes"];

/** Silence, enable or delete the rules of a project. */
export function useAlertActions(projectId: string) {
  const queryClient = useQueryClient();
  const update = useMutation(updateAlertRuleMutation());
  const remove = useMutation(deleteAlertRuleMutation());

  function refresh(): Promise<void> {
    return queryClient.invalidateQueries({
      predicate: (q) => {
        const [key] = q.queryKey;
        return (
          typeof key === "object" &&
          key !== null &&
          "_id" in key &&
          CHANGED.includes(String(key._id))
        );
      },
    });
  }

  async function patch(rule: Rule, body: RulePatch): Promise<void> {
    await update.mutateAsync({
      path: { projectId, ruleId: rule.id },
      body,
    });
    await refresh();
  }

  async function silence(rule: Rule, value: Silence): Promise<Notice> {
    await patch(rule, { silence: value });
    if (value === "off")
      return {
        testid: RULE_NOTICE,
        title: `“${rule.name}” is no longer silenced`,
        detail: "It sends notices again from the next check.",
      };
    const ms = SILENCE_MS[value];
    const until =
      ms === undefined
        ? "until you turn it back on"
        : `until ${formatAlertClock(new Date(Date.now() + ms).toISOString(), Date.now())}`;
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
