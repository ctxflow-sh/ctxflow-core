<script setup lang="ts">
/**
 * Generic confirmation, destructive unless `confirmVariant` says otherwise. The consequences go in the
 * default slot. With `expected` the user must type that text before the confirm button turns on.
 * Presentational: the parent owns the request and sets `loading`; the dialog closes only when the parent
 * sets `open` to false.
 */
import { Loader2Icon } from "@lucide/vue";
import { computed, ref, watch } from "vue";
import { Button } from "@/components/ui/button";
import {
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogOverlay,
  AlertDialogPortal,
  AlertDialogRoot,
  AlertDialogTitle,
} from "reka-ui";
import { DialogFooter, DialogHeader } from "@/components/ui/dialog";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";

const props = withDefaults(
  defineProps<{
    title: string;
    description?: string;
    /** Text to type to confirm (a name, an id). Omit to confirm with the button alone. */
    expected?: string;
    confirmLabel?: string;
    /** `default` for a confirmation that removes nothing. */
    confirmVariant?: "destructive" | "default";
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
    confirmVariant: "destructive",
    loadingLabel: "Working…",
    loading: false,
    confirmDisabled: false,
    testid: "confirm",
  },
);
const open = defineModel<boolean>("open", { required: true });
const emit = defineEmits<{
  confirm: [];
  /** The dialog has closed and focus is about to return: `preventDefault` to place it elsewhere. */
  closeAutoFocus: [event: Event];
}>();

const typed = ref("");
watch(open, (isOpen) => {
  if (!isOpen) typed.value = "";
});
const matches = computed(
  () => props.expected === undefined || typed.value === props.expected,
);

const nameInput = ref<InstanceType<typeof Input> | null>(null);
/** A typed-name dialog opens on its field; the others keep the alert dialog default (Cancel). */
function focusName(event: Event): void {
  const el: unknown = nameInput.value?.$el;
  if (props.expected === undefined || !(el instanceof HTMLElement)) return;
  event.preventDefault();
  // After the primitive's own move to Cancel (next tick).
  setTimeout(() => el.focus(), 0);
}

function submit(): void {
  if (matches.value && !props.loading && !props.confirmDisabled)
    emit("confirm");
}
</script>

<template>
  <AlertDialogRoot v-model:open="open">
    <AlertDialogPortal>
      <AlertDialogOverlay
        class="data-[state=open]:animate-in data-[state=closed]:animate-out data-[state=closed]:fade-out-0 data-[state=open]:fade-in-0 fixed inset-0 z-50 bg-black/80"
      />
      <AlertDialogContent
        :data-testid="`${testid}-dialog`"
        class="bg-background data-[state=open]:animate-in data-[state=closed]:animate-out data-[state=closed]:fade-out-0 data-[state=open]:fade-in-0 data-[state=closed]:zoom-out-95 data-[state=open]:zoom-in-95 fixed top-[50%] left-[50%] z-50 grid w-full max-w-[calc(100%-2rem)] translate-x-[-50%] translate-y-[-50%] gap-4 rounded-lg border p-6 shadow-lg duration-200 sm:max-w-lg"
        @open-auto-focus="focusName"
        @close-auto-focus="emit('closeAutoFocus', $event)"
      >
        <form class="flex flex-col gap-4" @submit.prevent="submit">
          <DialogHeader>
            <AlertDialogTitle class="text-lg leading-none font-semibold">{{
              title
            }}</AlertDialogTitle>
          </DialogHeader>

          <AlertDialogDescription
            as="div"
            class="flex flex-col gap-3 text-sm"
            data-testid="confirm-description"
          >
            <p v-if="description" class="text-muted-foreground">
              {{ description }}
            </p>
            <slot />
          </AlertDialogDescription>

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
              ref="nameInput"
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
            <AlertDialogCancel as-child>
              <Button
                type="button"
                variant="outline"
                :disabled="loading"
                :data-testid="`${testid}-cancel`"
              >
                Cancel
              </Button>
            </AlertDialogCancel>
            <Button
              type="submit"
              :variant="confirmVariant"
              :disabled="!matches || loading || confirmDisabled"
              :data-testid="`${testid}-submit`"
            >
              <Loader2Icon v-if="loading" class="animate-spin" />
              {{ loading ? loadingLabel : confirmLabel }}
            </Button>
          </DialogFooter>
        </form>
      </AlertDialogContent>
    </AlertDialogPortal>
  </AlertDialogRoot>
</template>
