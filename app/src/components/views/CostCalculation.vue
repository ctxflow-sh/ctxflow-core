<script setup lang="ts">
/**
 * How the cost of a turn comes out. Two cases read as one sentence: the only call has no price, and no call reports
 * tokens. Otherwise one line per model and price.
 */
import { computed } from "vue";
import { RouterLink, useRoute } from "vue-router";
import CostLine from "@/components/views/CostLine.vue";
import { Button } from "@/components/ui/button";
import { useOrgRole } from "@/composables/useOrgRole";
import type { AnalyticsCostDetail } from "@/generated/api/types.gen";
import { DOCS } from "#shared/docs";
import { modelPricesLink } from "@/lib/model-prices";

const props = defineProps<{ cost: AnalyticsCostDetail }>();

const route = useRoute();
const { role, can } = useOrgRole();
const canConfigure = computed(() =>
  role.value === null ? null : can({ modelPrice: ["configure"] }),
);

/** The model of the one line, when all there is to say is that it has no price. */
const unpricedModel = computed(() => {
  const [only, ...rest] = props.cost.lines;
  return rest.length === 0 && only?.reason === "no_price" ? only.model : null;
});
const noTokens = computed(() =>
  props.cost.lines.every((l) => l.reason === "no_tokens"),
);
const addPrice = computed(() =>
  unpricedModel.value === null
    ? null
    : modelPricesLink(
        String(route.params.id),
        { add: unpricedModel.value },
        route.fullPath,
      ),
);
const repeated = computed(() => {
  const models = props.cost.lines.map((l) => l.model);
  return new Set(models.filter((m, i) => models.indexOf(m) !== i));
});
</script>

<template>
  <div class="flex w-full flex-col gap-2.5">
    <template v-if="unpricedModel !== null">
      <p data-testid="turn-cost-line">
        There is no price for
        <b class="break-all">{{ unpricedModel }}</b>.<template
          v-if="canConfigure === false"
        >
          Ask an owner or an admin of the project to add one.</template
        >
      </p>
      <Button v-if="addPrice && canConfigure" as-child size="sm" class="w-fit">
        <RouterLink :to="addPrice" data-testid="turn-cost-price-link"
          >Add a price</RouterLink
        >
      </Button>
    </template>
    <template v-else-if="noTokens">
      <p data-testid="turn-cost-line">
        The model calls of this turn report no tokens, so there is nothing to
        price.
      </p>
      <a
        :href="DOCS.tokens"
        target="_blank"
        rel="noopener noreferrer"
        class="w-fit rounded-sm text-primary underline underline-offset-2 outline-none focus-visible:ring-3 focus-visible:ring-ring/50"
        >How to send tokens</a
      >
    </template>
    <template v-else>
      <p v-if="cost.status === 'partial'">
        {{ cost.pricedCalls }} of {{ cost.totalCalls }} calls have a cost. The
        real cost is higher.
      </p>
      <div
        class="flex flex-col gap-2.5 divide-y divide-border [&>*+*]:pt-2.5 tabular-nums"
      >
        <CostLine
          v-for="(line, i) in cost.lines"
          :key="i"
          :line="line"
          :named="repeated.has(line.model)"
          :can-configure="canConfigure"
        />
      </div>
      <p
        v-if="cost.pricedCalls > 0"
        class="border-t border-border pt-2.5 text-muted-foreground"
      >
        Prices are per 1M tokens. This is an estimate, not your invoice.
      </p>
    </template>
  </div>
</template>
