<script setup lang="ts">
/** Form of a model price: adds one, or replaces the whole of an existing one. */
import { useMutation } from "@tanstack/vue-query";
import { computed, reactive, watch } from "vue";
import ModelPriceField from "@/components/app/ModelPriceField.vue";
import { Button } from "@/components/ui/button";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import { Label } from "@/components/ui/label";
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select";
import { useDialogSubmit } from "@/composables/useDialogSubmit";
import {
  createModelPriceMutation,
  updateModelPriceMutation,
} from "@/generated/api/@tanstack/vue-query.gen";
import type {
  ModelpricesModelPriceBody as Price,
  ModelpricesModelPriceInputBody as PriceInput,
} from "@/generated/api/types.gen";
import { errorMessage, errorStatus, limitMax } from "@/lib/errors";
import {
  PRICE_PROVIDERS,
  priceDay,
  providerLabel,
  startDayProblem,
  type PriceStart,
} from "@/lib/model-prices";

const props = defineProps<{
  projectId: string;
  /** The price that is edited; null to add one. */
  price: Price | null;
  /** What a new price starts with, if anything. */
  start: PriceStart | null;
}>();
const emit = defineEmits<{
  saved: [message: string];
  closeAutoFocus: [event: Event];
  /** The edited price is not there any more. */
  gone: [];
}>();
const open = defineModel<boolean>("open", { required: true });

/** The select cannot hold an empty value. */
const ANY = "any";
const PRICE_HINT =
  "Write a number such as 2.50, up to 1000000, with at most 6 decimals.";

const form = reactive({
  model: "",
  provider: ANY,
  validFrom: "",
  input: "",
  output: "",
  cacheRead: "",
  cacheWrite: "",
});
/** The day of a stored start, as a date field writes it. */
const dayOf = (iso: string | null | undefined): string =>
  iso ? new Date(iso).toISOString().slice(0, 10) : "";

/** The known providers, and the one the form starts with when it is another. */
const providers = computed(() => {
  const own = props.price?.provider ?? props.start?.provider;
  return own && !PRICE_PROVIDERS.includes(own)
    ? [...PRICE_PROVIDERS, own]
    : PRICE_PROVIDERS;
});

/** Why a price field cannot be sent; empty for a good one and for an empty one. */
function problem(value: string): string {
  const text = value.trim();
  if (text === "") return "";
  // Zeros after the sixth decimal are accepted, as the server does.
  const extra = [...(text.split(".")[1] ?? "").slice(6)];
  return /^\d+(\.\d+)?$/.test(text) &&
    extra.every((digit) => digit === "0") &&
    Number(text) <= 1_000_000
    ? ""
    : PRICE_HINT;
}

/** A stored day stays as it is, however old: only a day that was written is judged. */
const dayProblem = computed(() =>
  form.validFrom === dayOf(props.price?.validFrom)
    ? ""
    : startDayProblem(form.validFrom),
);

const create = useMutation(createModelPriceMutation());
const update = useMutation(updateModelPriceMutation());
const saving = computed(() => create.isPending.value || update.isPending.value);
const blocked = computed(
  () =>
    saving.value ||
    form.model.trim() === "" ||
    form.input.trim() === "" ||
    form.output.trim() === "" ||
    dayProblem.value !== "" ||
    [form.input, form.output, form.cacheRead, form.cacheWrite].some(
      (v) => problem(v) !== "",
    ),
);

/** The start that is sent: a day that was not touched keeps its time of day. */
function startOfPrice(): string | null {
  const stored = props.price?.validFrom ?? null;
  if (form.validFrom === dayOf(stored)) return stored;
  return form.validFrom === "" ? null : `${form.validFrom}T00:00:00Z`;
}

function body(): PriceInput {
  return {
    model: form.model.trim(),
    provider: form.provider === ANY ? null : form.provider,
    validFrom: startOfPrice(),
    inputUsd: form.input.trim(),
    outputUsd: form.output.trim(),
    cacheReadUsd: form.cacheRead.trim() || null,
    cacheWriteUsd: form.cacheWrite.trim() || null,
  };
}

async function save(): Promise<string> {
  const target = props.price;
  const path = { projectId: props.projectId };
  const written =
    target === null
      ? await create.mutateAsync({ path, body: body() })
      : await update
          .mutateAsync({
            path: { ...path, priceId: target.id },
            body: body(),
          })
          .catch((e: unknown) => {
            if (errorStatus(e) === 404) emit("gone");
            throw e;
          });
  const what =
    target === null
      ? `Price added for ${written.model}.`
      : `Price of ${written.model} updated.`;
  return written.validFrom === null
    ? `${what} Past calls now use it.`
    : `${what} Calls from ${priceDay(written.validFrom)} use it.`;
}

const { error, submit } = useDialogSubmit({
  open,
  blocked: () => blocked.value,
  save,
  saved: (message) => emit("saved", message),
  fallback: "Could not save the price.",
  explain: (e, fallback) => {
    const max = limitMax(e);
    return max === null
      ? errorMessage(e, fallback)
      : `This project has the maximum number of prices (${max}). Delete one to add another.`;
  },
});

watch(
  open,
  (isOpen) => {
    if (!isOpen) return;
    const p = props.price ?? props.start;
    Object.assign(form, {
      model: p?.model ?? "",
      provider: p?.provider ?? ANY,
      validFrom: dayOf(p?.validFrom),
      input: p?.inputUsd ?? "",
      output: p?.outputUsd ?? "",
      cacheRead: p?.cacheReadUsd ?? "",
      cacheWrite: p?.cacheWriteUsd ?? "",
    });
    error.value = "";
    create.reset();
    update.reset();
  },
  { immediate: true },
);
</script>

<template>
  <Dialog v-model:open="open">
    <DialogContent
      class="max-h-[90vh] overflow-y-auto"
      data-testid="model-price-dialog"
      @close-auto-focus="emit('closeAutoFocus', $event)"
    >
      <form class="flex min-w-0 flex-col gap-4" @submit.prevent="submit">
        <DialogHeader>
          <DialogTitle>{{
            price === null ? "Add a price" : "Edit price"
          }}</DialogTitle>
          <DialogDescription
            >In US dollars per 1M tokens. It is used instead of the list
            price.</DialogDescription
          >
          <p
            v-if="price === null && start?.tiered"
            class="text-sm text-warning"
          >
            The list has a higher price for long context, but your own price
            applies to every call.
          </p>
        </DialogHeader>
        <div class="grid grid-cols-2 items-start gap-3">
          <ModelPriceField
            id="model-price-model"
            v-model="form.model"
            class="col-span-2"
            label="Model"
            hint="Write the name as your app sends it."
            maxlength="200"
            required
            :disabled="saving"
          />
          <div class="flex min-w-0 flex-col gap-1.75">
            <Label for="model-price-provider">Provider</Label>
            <Select v-model="form.provider" :disabled="saving">
              <SelectTrigger
                id="model-price-provider"
                class="w-full"
                data-testid="model-price-provider"
              >
                <SelectValue />
              </SelectTrigger>
              <SelectContent>
                <SelectItem :value="ANY">Any provider</SelectItem>
                <SelectItem v-for="p in providers" :key="p" :value="p">{{
                  providerLabel(p)
                }}</SelectItem>
              </SelectContent>
            </Select>
          </div>
          <ModelPriceField
            id="model-price-valid-from"
            v-model="form.validFrom"
            type="date"
            label="Valid from"
            hint="Leave empty to use it for all past calls."
            :error="dayProblem"
            :disabled="saving"
          />
          <ModelPriceField
            id="model-price-input"
            v-model="form.input"
            label="Input"
            inputmode="decimal"
            required
            :error="problem(form.input)"
            :disabled="saving"
          />
          <ModelPriceField
            id="model-price-output"
            v-model="form.output"
            label="Output"
            inputmode="decimal"
            required
            :error="problem(form.output)"
            :disabled="saving"
          />
          <ModelPriceField
            id="model-price-cache-read"
            v-model="form.cacheRead"
            label="Cache read"
            inputmode="decimal"
            hint="Leave empty to use the input price."
            :error="problem(form.cacheRead)"
            :disabled="saving"
          />
          <ModelPriceField
            id="model-price-cache-write"
            v-model="form.cacheWrite"
            label="Cache write"
            inputmode="decimal"
            hint="Leave empty to use the input price."
            :error="problem(form.cacheWrite)"
            :disabled="saving"
          />
        </div>
        <p v-if="error" role="alert" class="text-sm text-destructive">
          {{ error }}
        </p>
        <DialogFooter>
          <Button type="button" variant="outline" @click="open = false"
            >Cancel</Button
          >
          <Button
            type="submit"
            :disabled="blocked"
            data-testid="model-price-submit"
            >{{ price === null ? "Add price" : "Save price" }}</Button
          >
        </DialogFooter>
      </form>
    </DialogContent>
  </Dialog>
</template>
