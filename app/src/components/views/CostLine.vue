<script setup lang="ts">
/**
 * One line of the calculation of a turn: the calls of one model at one price, or the calls that have no cost and why.
 * A priced line shows tokens × price for each kind, and whose price it is.
 */
import { computed } from "vue";
import { RouterLink, useRoute } from "vue-router";
import type { AnalyticsCostLine } from "@/generated/api/types.gen";
import { DOCS } from "#shared/docs";
import { plural } from "@/lib/format";
import {
  modelPricesLink,
  priceDay,
  providerLabel,
  type ModelPricesIntent,
} from "@/lib/model-prices";
import { formatAmount, formatPrice, formatTokensCost } from "@/lib/usd";

const props = defineProps<{
  line: AnalyticsCostLine;
  /** Another line has the same model: the provider tells them apart. */
  named: boolean;
  /** Owner or admin; null while the role is not known. */
  canConfigure: boolean | null;
}>();

const fmt = new Intl.NumberFormat("en-GB");
const route = useRoute();

const heading = computed(() => {
  const model = props.line.model ?? "Unknown model";
  const provider =
    props.named && props.line.provider !== null
      ? ` (${providerLabel(props.line.provider)})`
      : "";
  return `${model}${provider}, ${plural(props.line.calls, "call")}`;
});

interface Row {
  kind: string;
  tokens: number;
  price: string;
  /** The price has none of its own for cache tokens. */
  asInput: boolean;
}

const rows = computed<Row[]>(() => {
  const { line } = props;
  const price = line.price;
  if (price === null) return [];
  const cache = (kind: string, tokens: number, own: string | null): Row[] =>
    tokens === 0
      ? []
      : [{ kind, tokens, price: own ?? price.inputUsd, asInput: own === null }];
  return [
    {
      kind: "Input",
      tokens: line.tokensIn - line.tokensCacheRead - line.tokensCacheWrite,
      price: price.inputUsd,
      asInput: false,
    },
    ...cache("Cache read", line.tokensCacheRead, price.cacheReadUsd),
    ...cache("Cache write", line.tokensCacheWrite, price.cacheWriteUsd),
    {
      kind: "Output",
      tokens: line.tokensOut,
      price: price.outputUsd,
      asInput: false,
    },
  ];
});

/** Whose price it is: the one of the project, or one of the list with its date and its tier. */
const source = computed(() => {
  const price = props.line.price;
  if (price === null) return "";
  if (price.source === "project_price")
    return price.validFrom === null
      ? "Your price"
      : `Your price, since ${priceDay(price.validFrom)}`;
  const of =
    price.provider === null ? "List" : `${providerLabel(price.provider)} list`;
  const tier =
    price.aboveInputTokens === null
      ? ""
      : ` for calls above ${fmt.format(price.aboveInputTokens)} input tokens`;
  const checked =
    price.checkedAt === null ? "" : `, checked ${priceDay(price.checkedAt)}`;
  return `${of} price${tier}${checked}`;
});

/** What the label and the sentence of a line without cost say. */
const unpriced = computed(() => {
  const { reason, tokensIn, tokensOut, tokensCacheRead, tokensCacheWrite } =
    props.line;
  switch (reason) {
    case "price_list_unavailable":
      return {
        label: "No price",
        text: "ctxflow could not download the list prices yet. It tries again on its own.",
      };
    case "no_price":
      return {
        label: "No price",
        text: `${fmt.format(tokensIn)} input and ${fmt.format(tokensOut)} output tokens.`,
      };
    case "no_tokens":
      return {
        label: "No tokens",
        text: "No tokens reported, so there is nothing to price.",
      };
    case "no_model":
      return {
        label: "No model",
        text: "No model name reported, so there is no price to use.",
      };
    case "inconsistent_tokens":
      return {
        label: "Tokens do not add up",
        text: `${fmt.format(tokensCacheRead + tokensCacheWrite)} cached tokens are more than ${fmt.format(tokensIn)} input tokens.`,
      };
    case "several_models":
      return {
        label: "Several models",
        text: "The calls used more than one model, and only the whole turn reports tokens.",
      };
  }
  return null;
});

/** The calls have no price that the project could give them. */
const missing = computed(
  () =>
    props.line.reason === "no_price" ||
    props.line.reason === "price_list_unavailable",
);

/** Where the settings page starts: on the price of the project, or on a new one of its own. */
const intent = computed<ModelPricesIntent | null>(() => {
  const { model, provider, price } = props.line;
  if (price !== null && price.id !== null) return { edit: price.id };
  if (model === null || (price === null && !missing.value)) return null;
  if (price === null) return { add: { model } };
  const { inputUsd, outputUsd, cacheReadUsd, cacheWriteUsd } = price;
  // The provider of the call, not of the list: a price limited to a provider only prices its calls.
  return {
    add: {
      model,
      provider,
      inputUsd,
      outputUsd,
      cacheReadUsd,
      cacheWriteUsd,
    },
  };
});
const action = computed(() => {
  if (props.line.price === null) return "Add a price";
  return props.line.price.id === null ? "Use my own price" : "Edit price";
});
const to = computed(() =>
  intent.value === null
    ? null
    : modelPricesLink(String(route.params.id), intent.value, route.fullPath),
);

const LINK =
  "w-fit rounded-sm text-primary underline underline-offset-2 outline-none focus-visible:ring-3 focus-visible:ring-ring/50";
</script>

<template>
  <section class="flex w-full flex-col gap-1" data-testid="turn-cost-line">
    <p class="flex justify-between gap-3 font-semibold">
      <span class="min-w-0 break-all">{{ heading }}</span>
      <span v-if="line.amount !== null" class="shrink-0">{{
        formatAmount(line.amount)
      }}</span>
      <span v-else class="shrink-0 font-normal text-warning">{{
        unpriced?.label
      }}</span>
    </p>
    <template v-if="line.price !== null">
      <table class="w-full">
        <thead class="sr-only">
          <tr>
            <th>Kind</th>
            <th>Tokens</th>
            <th>Price per 1M</th>
            <th>Cost</th>
          </tr>
        </thead>
        <tbody class="text-right">
          <tr v-for="row in rows" :key="row.kind" class="align-top">
            <td class="text-left text-muted-foreground">{{ row.kind }}</td>
            <td class="pl-2 text-muted-foreground">
              {{ fmt.format(row.tokens) }}
            </td>
            <td class="pl-2 text-muted-foreground">
              × {{ formatPrice(row.price) }}
              <span v-if="row.asInput" class="block text-xs"
                >(input price)</span
              >
            </td>
            <td class="pl-2">
              {{ formatTokensCost(row.tokens, row.price) }}
            </td>
          </tr>
        </tbody>
      </table>
      <p class="text-muted-foreground" data-testid="turn-cost-source">
        {{ source }}
      </p>
    </template>
    <p v-else class="text-muted-foreground">
      {{ unpriced?.text }}
    </p>
    <a
      v-if="line.reason === 'no_tokens'"
      :href="DOCS.tokens"
      target="_blank"
      rel="noopener noreferrer"
      :class="LINK"
      >How to send tokens</a
    >
    <RouterLink
      v-if="to !== null && canConfigure"
      :to="to"
      :class="LINK"
      data-testid="turn-cost-price-link"
      >{{ action }}</RouterLink
    >
    <p
      v-else-if="missing && canConfigure === false"
      class="text-muted-foreground"
    >
      Ask an owner or an admin of the project to add one.
    </p>
  </section>
</template>
