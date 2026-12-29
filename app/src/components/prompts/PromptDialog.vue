<script setup lang="ts">
/**
 * The frame of a form about a prompt: title, fields (the default slot), the failure and the two buttons. Closing it or
 * leaving the page with something written asks first, and it does not close while its request runs.
 */
import { watch } from "vue";
import ConfirmDialog from "@/components/app/ConfirmDialog.vue";
import { Button } from "@/components/ui/button";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import { useUnsavedChanges } from "@/composables/useUnsavedChanges";

const props = defineProps<{
  title: string;
  description: string;
  submitLabel: string;
  blocked: boolean;
  error: string;
  /** Something is written that is not saved. */
  dirty: boolean;
  /** The request of the form is running. */
  busy: boolean;
  testid: string;
}>();
defineEmits<{ submit: [] }>();
const open = defineModel<boolean>("open", { required: true });

const { dirty: unsaved, asking, confirm, answer } = useUnsavedChanges();
watch(
  () => open.value && props.dirty,
  (now) => (unsaved.value = now),
);
/** Escape, a press outside, the close button and Cancel all come here. */
async function setOpen(next: boolean): Promise<void> {
  if (!next && (props.busy || !(await confirm()))) return;
  open.value = next;
}
</script>

<template>
  <div class="contents">
    <Dialog :open="open" @update:open="setOpen">
      <DialogContent
        class="max-h-[90dvh] overflow-y-auto sm:max-w-2xl"
        :data-testid="`${testid}-dialog`"
      >
        <form
          class="flex min-w-0 flex-col gap-4"
          @submit.prevent="$emit('submit')"
        >
          <DialogHeader>
            <DialogTitle>{{ title }}</DialogTitle>
            <DialogDescription>{{ description }}</DialogDescription>
          </DialogHeader>
          <slot />
          <p
            v-if="error"
            role="alert"
            class="text-sm text-destructive"
            :data-testid="`${testid}-error`"
          >
            {{ error }}
          </p>
          <DialogFooter>
            <Button
              type="button"
              variant="outline"
              :disabled="busy"
              :data-testid="`${testid}-cancel`"
              @click="setOpen(false)"
              >Cancel</Button
            >
            <Button
              type="submit"
              :disabled="blocked"
              :data-testid="`${testid}-submit`"
              >{{ submitLabel }}</Button
            >
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
    <ConfirmDialog
      :open="asking"
      title="Discard what you wrote?"
      description="It is not saved."
      confirm-label="Discard"
      :testid="`${testid}-discard`"
      @update:open="$event || answer(false)"
      @confirm="answer(true)"
    />
  </div>
</template>
