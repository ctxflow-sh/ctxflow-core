<script setup lang="ts">
/** The frame of a form about a prompt: title, fields (the default slot), the failure and the two buttons. */
import { Button } from "@/components/ui/button";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";

defineProps<{
  title: string;
  description: string;
  submitLabel: string;
  blocked: boolean;
  error: string;
  /** Something is written: a press outside must not throw it away. */
  dirty: boolean;
  testid: string;
}>();
defineEmits<{ submit: [] }>();
const open = defineModel<boolean>("open", { required: true });
</script>

<template>
  <Dialog v-model:open="open">
    <DialogContent
      class="max-h-[90dvh] overflow-y-auto sm:max-w-2xl"
      :data-testid="`${testid}-dialog`"
      @interact-outside="(e: Event) => dirty && e.preventDefault()"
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
          <Button type="button" variant="outline" @click="open = false"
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
</template>
