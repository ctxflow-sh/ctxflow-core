<script setup lang="ts">
/**
 * Generic destructive confirmation. The consequences go in the default slot. With `expected` the
 * user must type that text before the confirm button turns on. Presentational: the parent owns
 * the request and sets `loading`; the dialog closes only when the parent sets `open` to false.
 */
import { Loader2Icon } from "@lucide/vue";
import { Button } from "@/components/ui/button";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";

const props = withDefaults(
  defineProps<{
    title: string;
    description?: string;
    /** Text to type to confirm (a name, an id). Omit to confirm with the button alone. */
    expected?: string;
    confirmLabel?: string;
    /** Label of the confirm button while `loading`. */
    loadingLabel?: string;
    loading?: boolean;
    /** Blocks the confirm button without a spinner (something it depends on has not loaded). */
    confirmDisabled?: boolean;
    /** Prefix of the test ids. */
    testid?: string;
  }>(),
  {
    description: undefined,
    expected: undefined,
    confirmLabel: "Delete",
    loadingLabel: "Working…",
    loading: false,
    confirmDisabled: false,
    testid: "confirm",
  },
);
const open = defineModel<boolean>("open", { required: true });
const emit = defineEmits<{ confirm: [] }>();

const typed = ref("");
watch(open, (isOpen) => {
  if (!isOpen) typed.value = "";
});
const matches = computed(
  () => props.expected === undefined || typed.value === props.expected,
);

function submit(): void {
  if (matches.value && !props.loading && !props.confirmDisabled)
    emit("confirm");
}
</script>

<template>
  <Dialog v-model:open="open">
    <DialogContent :data-testid="`${testid}-dialog`" class="sm:max-w-lg">
      <form class="flex flex-col gap-4" @submit.prevent="submit">
        <DialogHeader>
          <DialogTitle>{{ title }}</DialogTitle>
          <DialogDescription v-if="description">{{
            description
          }}</DialogDescription>
        </DialogHeader>

        <div class="flex flex-col gap-3 text-sm">
          <slot />
        </div>

        <div v-if="expected !== undefined" class="flex flex-col gap-1.75">
          <Label :for="`${testid}-input`">
            Type
            <span
              class="rounded-[6px] border border-border bg-muted px-1.5 py-px font-mono text-[13px]"
              >{{ expected }}</span
            >
            to confirm
          </Label>
          <Input
            :id="`${testid}-input`"
            v-model="typed"
            autocomplete="off"
            spellcheck="false"
            class="font-mono"
            :aria-invalid="typed !== '' && !matches"
            :data-testid="`${testid}-input`"
            :disabled="loading"
          />
        </div>

        <DialogFooter>
          <Button
            type="button"
            variant="outline"
            :disabled="loading"
            :data-testid="`${testid}-cancel`"
            @click="open = false"
          >
            Cancel
          </Button>
          <Button
            type="submit"
            variant="destructive"
            :disabled="!matches || loading || confirmDisabled"
            :data-testid="`${testid}-submit`"
          >
            <Loader2Icon v-if="loading" class="animate-spin" />
            {{ loading ? loadingLabel : confirmLabel }}
          </Button>
        </DialogFooter>
      </form>
    </DialogContent>
  </Dialog>
</template>
