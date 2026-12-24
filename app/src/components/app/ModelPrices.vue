<script setup lang="ts">
/**
 * The prices of models set in a project, in US dollars per 1M tokens. Every role reads them; an owner or an admin
 * adds, edits and deletes them. The address can open a form: `?add=<model>` or `?edit=<priceId>`, with `back` as the
 * page to return to once it is saved.
 */
import { Plus } from "@lucide/vue";
import { useMutation, useQuery, useQueryClient } from "@tanstack/vue-query";
import { computed, ref, useTemplateRef, watch } from "vue";
import { RouterLink, useRoute, useRouter } from "vue-router";
import ConfirmDialog from "@/components/app/ConfirmDialog.vue";
import ModelPriceDialog from "@/components/app/ModelPriceDialog.vue";
import ModelPriceRow from "@/components/app/ModelPriceRow.vue";
import QueryState from "@/components/app/QueryState.vue";
import SuccessNotice from "@/components/app/SuccessNotice.vue";
import { Button } from "@/components/ui/button";
import { Skeleton } from "@/components/ui/skeleton";
import {
  Table,
  TableBody,
  TableHead,
  TableHeader,
  TableRow,
} from "@/components/ui/table";
import SettingsSection from "@/components/views/SettingsSection.vue";
import { useOrgRole } from "@/composables/useOrgRole";
import { useRereadCosts } from "@/composables/useRereadCosts";
import { OWNER_OR_ADMIN_ONLY } from "@/lib/account-data";
import { errorMessage } from "@/lib/errors";
import { priceDay } from "@/lib/model-prices";
import { safeNext } from "@/lib/safe-next";
import { CARDS_LG } from "@/lib/table-cards";
import {
  deleteModelPriceMutation,
  listModelPricesOptions,
} from "@/generated/api/@tanstack/vue-query.gen";
import type { ModelpricesModelPriceBody as Price } from "@/generated/api/types.gen";

const props = defineProps<{ projectId: string }>();

const route = useRoute();
const router = useRouter();
const { can } = useOrgRole();
const canConfigure = computed(() => can({ modelPrice: ["configure"] }));
const queryClient = useQueryClient();
const rereadCosts = useRereadCosts();
const options = listModelPricesOptions({
  path: { projectId: props.projectId },
});
const prices = useQuery(options);

const { add, edit, back: from, ...query } = route.query;
/** The page that opened a form here; null when the person came on their own. */
const back = typeof from === "string" ? safeNext(from) : null;

/** What the last action did, shown above the list until the next one. */
const notice = ref<{ text: string; back: string | null } | null>(null);
async function done(text: string, way: string | null): Promise<void> {
  notice.value = { text, back: way };
  await Promise.all([
    queryClient.invalidateQueries({ queryKey: options.queryKey }),
    rereadCosts(),
  ]);
}

const dialogOpen = ref(false);
/** The price in the form; null to add one. */
const editing = ref<Price | null>(null);
const addedModel = ref("");
/** The open form came from the address: what it saves has a way back. */
const fromAddress = ref(false);
function openDialog(price: Price | null, model = ""): void {
  notice.value = null;
  editing.value = price;
  addedModel.value = model;
  fromAddress.value = false;
  dialogOpen.value = true;
}

/** Opens what the address asks for, once the role and, for an edit, the price are known. */
const asked = ref(typeof add === "string" || typeof edit === "string");
watch(
  [asked, canConfigure, () => prices.data.value],
  ([pending, allowed, list]) => {
    if (!pending || !allowed) return;
    const target =
      typeof edit === "string" ? list?.find((p) => p.id === edit) : undefined;
    if (typeof edit === "string" && list === undefined) return;
    asked.value = false;
    // Reloading the page must not open the form again.
    void router.replace({ query });
    if (typeof edit === "string" && target === undefined) return;
    openDialog(target ?? null, typeof add === "string" ? add : "");
    fromAddress.value = true;
  },
  { immediate: true },
);

function saved(text: string): Promise<void> {
  return done(text, fromAddress.value ? back : null);
}

const removePrice = useMutation(deleteModelPriceMutation());
const deleteTarget = ref<Price | null>(null);
const deleteError = ref("");
/** Keeps the last target in the confirmation while it closes. */
const deleting = ref<Price | null>(null);
const deleteOpen = computed({
  get: () => deleteTarget.value !== null,
  set: (open) => {
    if (!open) deleteTarget.value = null;
  },
});
function askDelete(price: Price): void {
  notice.value = null;
  deleteError.value = "";
  deleting.value = price;
  deleteTarget.value = price;
}
async function confirmDelete(): Promise<void> {
  const target = deleteTarget.value;
  if (target === null) return;
  deleteError.value = "";
  try {
    await removePrice.mutateAsync({
      path: { projectId: props.projectId, priceId: target.id },
    });
    deleteTarget.value = null;
    await done(`Price of ${target.model} deleted.`, null);
  } catch (e) {
    deleteError.value = errorMessage(e, "Could not delete the price.");
  }
}

const addButton = useTemplateRef<InstanceType<typeof Button>>("addButton");
/**
 * The button that opened a form can be gone (the row of a deleted price) or never existed (a form opened by the
 * address): Add price takes the focus then.
 */
function restoreFocus(event: Event, gone: boolean): void {
  const el: unknown = addButton.value?.$el;
  if (!gone || !(el instanceof HTMLElement)) return;
  event.preventDefault();
  el.focus();
}

const HEADS = ["Input", "Output", "Cache read", "Cache write"] as const;
</script>

<template>
  <div class="flex flex-col">
    <SuccessNotice
      v-if="notice"
      :title="notice.text"
      testid="model-price-notice"
      @close="notice = null"
    >
      <RouterLink
        v-if="notice.back !== null"
        :to="notice.back"
        class="text-[13px] text-primary underline underline-offset-2"
        data-testid="model-price-back"
        >Back to the turn</RouterLink
      >
    </SuccessNotice>
    <SettingsSection title="Your prices" :count="prices.data.value?.length">
      <template #actions>
        <Button
          v-if="canConfigure"
          ref="addButton"
          size="xs"
          data-testid="model-price-add"
          @click="openDialog(null)"
          ><Plus />Add price</Button
        >
      </template>

      <p
        class="border-b border-border px-3.5 py-2 text-sm text-muted-foreground"
      >
        In US dollars per 1M tokens. A change also updates the cost of past
        calls from its date.
        <span v-if="!canConfigure">{{ OWNER_OR_ADMIN_ONLY }}</span>
      </p>

      <QueryState
        :pending="prices.isPending.value"
        :error="prices.error.value"
        @retry="prices.refetch()"
      >
        <template #loading>
          <div class="flex flex-col gap-2 px-3.5 py-3" aria-busy="true">
            <span class="sr-only">Loading…</span>
            <Skeleton v-for="n in 2" :key="n" class="h-8 w-full" />
          </div>
        </template>
        <p
          v-if="prices.data.value?.length === 0"
          class="border-b border-border px-3.5 py-6 text-sm text-muted-foreground"
          data-testid="model-prices-empty"
        >
          No prices of your own.<template v-if="canConfigure">
            Add one to see what your turns cost.</template
          >
        </p>
        <Table v-else size="dense" :class="[CARDS_LG.table, 'border-b']">
          <TableHeader class="max-lg:sr-only">
            <TableRow>
              <TableHead>Model</TableHead>
              <TableHead>Provider</TableHead>
              <TableHead>Valid from</TableHead>
              <TableHead v-for="head in HEADS" :key="head" class="text-right">{{
                head
              }}</TableHead>
              <TableHead><span class="sr-only">Actions</span></TableHead>
            </TableRow>
          </TableHeader>
          <TableBody :class="CARDS_LG.body">
            <ModelPriceRow
              v-for="price in prices.data.value"
              :key="price.id"
              :price="price"
              :can-configure="canConfigure"
              @edit="openDialog(price)"
              @delete="askDelete(price)"
            />
          </TableBody>
        </Table>
      </QueryState>

      <ModelPriceDialog
        v-model:open="dialogOpen"
        :project-id="projectId"
        :price="editing"
        :model="addedModel"
        @saved="saved"
        @close-auto-focus="restoreFocus($event, fromAddress)"
      />

      <ConfirmDialog
        v-model:open="deleteOpen"
        title="Delete this price?"
        confirm-label="Delete price"
        :loading="removePrice.isPending.value"
        testid="model-price-delete"
        @confirm="confirmDelete"
        @close-auto-focus="restoreFocus($event, notice !== null)"
      >
        <p class="text-muted-foreground">
          Your price for
          <b class="break-all text-foreground">{{
            deleting?.model
          }}</b><template v-if="deleting?.validFrom">
            from {{ priceDay(deleting.validFrom) }}</template
          >
          will be deleted. Its past calls will use your earlier price, if you
          have one. With no other price, their cost will not be available.
        </p>
        <p v-if="deleteError" role="alert" class="text-destructive">
          {{ deleteError }}
        </p>
      </ConfirmDialog>
    </SettingsSection>
  </div>
</template>
