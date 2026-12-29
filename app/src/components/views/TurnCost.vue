<script setup lang="ts">
/**
 * The cost of a turn in its answer line: the amount, or that there is none, and the button that opens the
 * calculation. `?cost=1` in the address opens it on arrival, as a link from Chat does.
 */
import { Info } from "@lucide/vue";
import { nextTick, onMounted, ref, useTemplateRef } from "vue";
import { useRoute, useRouter } from "vue-router";
import CostAmount from "@/components/views/CostAmount.vue";
import CostCalculation from "@/components/views/CostCalculation.vue";
import {
  Popover,
  PopoverContent,
  PopoverTrigger,
} from "@/components/ui/popover";
import type { AnalyticsCostDetail } from "@/generated/api/types.gen";

defineProps<{ cost: AnalyticsCostDetail }>();

const route = useRoute();
const router = useRouter();
const open = ref(false);
const root = useTemplateRef<HTMLElement>("root");

onMounted(async () => {
  if (route.query.cost === undefined) return;
  await nextTick();
  root.value?.scrollIntoView({ block: "center" });
  open.value = true;
});
/** Once closed, the address no longer asks for it: going back to the turn does not reopen it. */
function changed(now: boolean): void {
  if (now || route.query.cost === undefined) return;
  const rest = Object.entries(route.query).filter(([key]) => key !== "cost");
  void router.replace({ query: Object.fromEntries(rest) });
}
</script>

<template>
  <span ref="root" class="inline-flex items-center gap-1.5">
    <span
      class="text-sm text-muted-foreground tabular-nums"
      data-testid="turn-cost"
      ><CostAmount v-if="cost.amount !== null" :cost="cost" /><template v-else
        >Cost not available</template
      ></span
    >
    <Popover v-model:open="open" @update:open="changed">
      <PopoverTrigger
        class="inline-flex size-6 shrink-0 items-center justify-center rounded-full text-muted-foreground outline-none hover:text-foreground focus-visible:ring-[3px] focus-visible:ring-ring/50"
        aria-label="About the cost"
        data-testid="turn-cost-about"
      >
        <Info class="size-3.5" aria-hidden="true" />
      </PopoverTrigger>
      <PopoverContent
        class="flex max-h-(--reka-popover-content-available-height) w-[min(22.5rem,calc(100vw-1rem))] flex-col gap-2.5 overflow-y-auto text-[13px]"
        align="start"
        :collision-padding="8"
        aria-label="About the cost"
        data-testid="turn-cost-panel"
      >
        <CostCalculation :cost="cost" />
      </PopoverContent>
    </Popover>
  </span>
</template>
