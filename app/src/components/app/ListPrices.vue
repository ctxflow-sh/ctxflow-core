<script setup lang="ts">
/**
 * The list prices ctxflow brings: the date of the list and a search over it. An owner or an admin can start a price of
 * their own from any of them.
 */
import { keepPreviousData, useQuery } from "@tanstack/vue-query";
import { refDebounced } from "@vueuse/core";
import { computed, ref } from "vue";
import ModelPriceRow from "@/components/app/ModelPriceRow.vue";
import ModelPriceTable from "@/components/app/ModelPriceTable.vue";
import QueryState from "@/components/app/QueryState.vue";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Skeleton } from "@/components/ui/skeleton";
import SettingsSection from "@/components/views/SettingsSection.vue";
import { listModelPriceDefaultsOptions } from "@/generated/api/@tanstack/vue-query.gen";
import type { ModelpricesListModelPriceBody as ListPrice } from "@/generated/api/types.gen";
import { errorMessage } from "@/lib/errors";
import {
  NO_LIST_YET,
  listSearch,
  priceDay,
  priceName,
} from "@/lib/model-prices";

const props = defineProps<{ projectId: string; canConfigure: boolean }>();
defineEmits<{ use: [price: ListPrice] }>();

const path = computed(() => ({ projectId: props.projectId }));
/** The list itself: whether there is one, its date and its first prices. The page reads it under the same key. */
const list = useQuery(
  computed(() => listModelPriceDefaultsOptions({ path: path.value })),
);

const search = ref("");
const typed = refDebounced(search, 250);
const query = computed(() => listSearch(typed.value));
const found = useQuery(
  computed(() => ({
    ...listModelPriceDefaultsOptions({
      path: path.value,
      query: { q: query.value },
    }),
    enabled: query.value !== "",
    placeholderData: keepPreviousData,
  })),
);

const fmt = new Intl.NumberFormat("en-GB");
const data = computed(() => list.data.value);
/** The prices on screen: those of the search, or the first of the list. Undefined while or when a search fails. */
const shown = computed(() =>
  query.value === "" ? data.value : found.data.value,
);
const failed = computed(() => (query.value === "" ? null : found.error.value));
const checked = computed(() =>
  data.value?.checkedAt ? priceDay(data.value.checkedAt) : null,
);
</script>

<template>
  <SettingsSection title="List prices">
    <template #actions>
      <span v-if="checked" class="text-xs text-muted-foreground"
        >Checked {{ checked }}</span
      >
    </template>

    <div data-testid="list-prices">
      <QueryState
        :pending="list.isPending.value"
        :error="list.error.value"
        @retry="list.refetch()"
      >
        <template #loading>
          <div class="flex flex-col gap-2 px-3.5 py-3" aria-busy="true">
            <span class="sr-only">Loading…</span>
            <Skeleton v-for="n in 4" :key="n" class="h-8 w-full" />
          </div>
        </template>
        <p
          v-if="data?.status === 'unavailable'"
          class="border-b border-border px-3.5 py-6 text-sm text-muted-foreground"
        >
          {{ NO_LIST_YET }}
        </p>
        <template v-else-if="data">
          <p
            v-if="data.stale && checked"
            role="status"
            class="border-b border-border px-3.5 py-2 text-sm text-warning"
          >
            ctxflow could not update this list since {{ checked }}. It still
            uses these prices.
          </p>
          <div class="border-b border-border px-3.5 py-2">
            <Input
              v-model="search"
              type="search"
              class="max-w-xs"
              placeholder="Search a model"
              aria-label="Search a model"
              autocomplete="off"
              spellcheck="false"
              data-testid="list-price-search"
            />
          </div>
          <div
            v-if="failed"
            role="alert"
            class="flex flex-wrap items-center gap-x-3 gap-y-1 border-b border-border px-3.5 py-3 text-sm text-destructive"
          >
            {{ errorMessage(failed, "Could not search the list.") }}
            <Button variant="outline" size="sm" @click="found.refetch()"
              >Try again</Button
            >
          </div>
          <p
            v-else-if="shown && shown.items.length === 0"
            role="status"
            class="border-b border-border px-3.5 py-6 text-sm text-muted-foreground"
          >
            No model matches your search.
          </p>
          <ModelPriceTable v-else-if="shown">
            <ModelPriceRow
              v-for="price in shown.items"
              :key="`${price.provider}/${price.model}/${price.validFrom}`"
              :price="price"
              testid="list-price-row"
            >
              <Button
                v-if="canConfigure"
                variant="outline"
                size="sm"
                :aria-label="`Use my own price for ${priceName(price)}`"
                @click="$emit('use', price)"
                >Use my own price</Button
              >
            </ModelPriceRow>
          </ModelPriceTable>
          <p
            v-if="shown && shown.total > shown.items.length"
            class="px-3.5 py-2 text-sm text-muted-foreground"
          >
            Showing {{ fmt.format(shown.items.length) }} of
            {{ fmt.format(shown.total) }} prices. Search to find the others.
          </p>
        </template>
      </QueryState>
    </div>
  </SettingsSection>
</template>
