<script setup lang="ts">
/** The rules, one row each. A table from `md`; one card per rule below. */
import AlertsTableHeader from "@/components/alerts/AlertsTableHeader.vue";
import { computed } from "vue";
import RuleActions from "@/components/alerts/RuleActions.vue";
import RuleState from "@/components/alerts/RuleState.vue";
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableRow,
} from "@/components/ui/table";
import type { Silence } from "@/composables/useAlertActions";
import type {
  AlertsChannelBody as Channel,
  AlertsMetricBody as Metric,
  AlertsRuleBody as Rule,
} from "@/generated/api/types.gen";
import {
  breaches,
  channelTypesOf,
  conditionLine,
  formatAlertAgo,
  formatValue,
} from "@/lib/alerts";
import { CARD_BODY, CARD_CELL, CARD_ROW, CARD_TABLE } from "@/lib/table-cards";

const props = defineProps<{
  rules: Rule[];
  metrics: Metric[];
  channels: Channel[];
  /** Name of an environment; with it the list has an Environment column. */
  environmentName: ((id: string) => string) | null;
  now: number | null;
  canSilence: boolean;
  canConfigure: boolean;
  busy: boolean;
}>();
const emit = defineEmits<{
  open: [rule: Rule];
  silence: [rule: Rule, value: Silence];
  edit: [rule: Rule];
  toggle: [rule: Rule];
  delete: [rule: Rule];
}>();

const showActions = computed(() => props.canSilence || props.canConfigure);
const metricOf = (rule: Rule): Metric | undefined =>
  props.metrics.find((m) => m.id === rule.metric);

function line(rule: Rule): string {
  const metric = metricOf(rule);
  return metric === undefined
    ? ""
    : conditionLine({ ...rule, metric, threshold: rule.threshold });
}

function valueText(rule: Rule): string | null {
  if (rule.lastValue === null) return null;
  return formatValue(rule.lastValue, {
    unit: metricOf(rule)?.unit ?? "",
    stat: rule.stat,
  });
}

/** What goes under the value: a silenced rule that is past its threshold says so; else when it was checked. */
function valueNote(rule: Rule): string | null {
  if (
    rule.state === "silenced" &&
    rule.lastValue !== null &&
    breaches(rule.lastValue, rule.comparator, rule.threshold)
  )
    return rule.comparator.startsWith(">")
      ? "over the threshold"
      : "under the threshold";
  if (rule.lastEvaluatedAt === null) return "not checked yet";
  return props.now === null
    ? null
    : `checked ${formatAlertAgo(rule.lastEvaluatedAt, props.now)}`;
}
</script>

<template>
  <Table :class="['md:min-w-[720px]', CARD_TABLE]">
    <AlertsTableHeader
      :columns="[
        'State',
        'Rule',
        environmentName ? 'Environment' : '',
        'Last value',
        'Channels',
      ]"
      :actions="showActions"
    />
    <TableBody :class="CARD_BODY">
      <TableRow
        v-for="rule in rules"
        :key="rule.id"
        :class="CARD_ROW"
        :data-testid="`alert-rule-row-${rule.id}`"
      >
        <TableCell :class="['px-3.5 py-2.5', CARD_CELL, 'max-md:row-start-1']">
          <RuleState :rule="rule" :metric="metricOf(rule)" :now="now" />
        </TableCell>
        <TableHead
          scope="row"
          :class="[
            'h-auto py-2.5 font-normal whitespace-normal',
            CARD_CELL,
            'max-md:col-span-2 max-md:row-start-2',
          ]"
        >
          <div class="flex flex-col gap-0.5">
            <span class="font-medium">
              <button
                type="button"
                :class="[
                  'rounded-sm text-left outline-none hover:underline focus-visible:ring-[3px] focus-visible:ring-ring/50',
                  rule.enabled ? 'text-foreground' : 'text-muted-foreground',
                ]"
                data-testid="alert-rule-name"
                @click="emit('open', rule)"
              >
                {{ rule.name }}
              </button>
              <span
                :class="[
                  'ml-1.5 font-mono text-[11px]',
                  !rule.enabled
                    ? 'text-muted-foreground'
                    : rule.severity === 'critical'
                      ? 'text-destructive'
                      : 'text-warning',
                ]"
                >{{ rule.severity }}</span
              >
            </span>
            <span class="text-[13px] text-muted-foreground">{{
              line(rule)
            }}</span>
          </div>
        </TableHead>
        <TableCell
          v-if="environmentName"
          :class="['py-2.5', CARD_CELL, 'max-md:col-span-2 max-md:row-start-3']"
        >
          {{ environmentName(rule.environmentId) }}
        </TableCell>
        <TableCell
          :class="['py-2.5', CARD_CELL, 'max-md:row-start-1 max-md:text-right']"
          data-testid="alert-rule-value"
        >
          <div v-if="!rule.enabled" class="font-mono text-muted-foreground">
            –
          </div>
          <div v-else class="flex flex-col gap-0.5">
            <span
              v-if="rule.state === 'no_data'"
              class="font-mono text-[13px] text-muted-foreground"
              >not measured</span
            >
            <template v-else>
              <span
                v-if="valueText(rule) !== null"
                :class="[
                  'font-mono text-[13px] font-medium',
                  rule.state === 'firing' && 'text-destructive',
                ]"
                >{{ valueText(rule) }}</span
              >
              <span
                v-if="valueNote(rule)"
                class="text-xs text-muted-foreground"
              >
                <time
                  v-if="rule.lastEvaluatedAt"
                  :datetime="rule.lastEvaluatedAt"
                  :title="rule.lastEvaluatedAt"
                  >{{ valueNote(rule) }}</time
                >
                <template v-else>{{ valueNote(rule) }}</template>
              </span>
            </template>
          </div>
        </TableCell>
        <TableCell
          :class="[
            'py-2.5',
            CARD_CELL,
            'max-md:row-start-4 max-md:self-center',
          ]"
        >
          <div class="flex flex-wrap gap-1">
            <span
              v-for="c in channelTypesOf(rule.channelIds, channels)"
              :key="c.id"
              class="rounded-md border border-border px-1.5 py-px text-xs text-muted-foreground"
              :title="c.name"
              >{{ c.label }}</span
            >
            <span
              v-if="rule.channelIds.length === 0"
              class="text-[13px] text-muted-foreground"
              >None</span
            >
          </div>
        </TableCell>
        <TableCell
          v-if="showActions"
          :class="['py-2.5 pr-3.5', CARD_CELL, 'max-md:row-start-4']"
        >
          <RuleActions
            :rule="rule"
            :can-silence="canSilence"
            :can-configure="canConfigure"
            :busy="busy"
            @silence="emit('silence', rule, $event)"
            @edit="emit('edit', rule)"
            @toggle="emit('toggle', rule)"
            @delete="emit('delete', rule)"
          />
        </TableCell>
      </TableRow>
    </TableBody>
  </Table>
</template>
