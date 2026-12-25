<script setup lang="ts">
/**
 * How the cost of a turn comes out. Two cases read as one sentence: the only call has no price (its model has none, or
 * there is no list), and no call reports tokens. Otherwise one line per model and price.
 */
import { computed } from "vue";
import { RouterLink, useRoute } from "vue-router";
import CostLine from "@/components/views/CostLine.vue";
import { Button } from "@/components/ui/button";
import { useOrgRole } from "@/composables/useOrgRole";
import type { AnalyticsCostDetail } from "@/generated/api/types.gen";
import TokensGuideLink from "@/components/views/TokensGuideLink.vue";
import { NO_LIST_YET, lacksPrice, modelPricesLink } from "@/lib/model-prices";

const props = defineProps<{ cost: AnalyticsCostDetail }>();

const route = useRoute();
const { role, can } = useOrgRole();
const canConfigure = computed(() =>
  role.value === null ? null : can({ modelPrice: ["configure"] }),
);

/** The one line, when all there is to say is that it has no price. */
const unpriced = computed(() => {
  const [only, ...rest] = props.cost.lines;
  return rest.length === 0 &&
    lacksPrice(only?.reason) &&
    only &&
    only.model !== null
    ? { model: only.model, noList: only.reason === "price_list_unavailable" }
    : null;
});
const noTokens = computed(() =>
  props.cost.lines.every((l) => l.reason === "no_tokens"),
);
const addPrice = computed(() =>
  unpriced.value === null
    ? null
    : modelPricesLink(
        String(route.params.id),
        { add: { model: unpriced.value.model } },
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
    <template v-if="unpriced !== null">
      <div class="flex flex-col gap-2.5" data-testid="turn-cost-line">
        <template v-if="unpriced.noList">
          <p>{{ NO_LIST_YET }}</p>
          <p v-if="canConfigure">
            You can add your own price for
            <b class="break-all">{{ unpriced.model }}</b> now.
          </p>
          <p v-else-if="canConfigure === false">
            Ask an owner or an admin of the project to add a price for
            <b class="break-all">{{ unpriced.model }}</b>.
          </p>
        </template>
        <p v-else>
          There is no price for
          <b class="break-all">{{ unpriced.model }}</b>.<template
            v-if="canConfigure === false"
          >
            Ask an owner or an admin of the project to add one.</template
          >
        </p>
      </div>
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
      <TokensGuideLink />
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
