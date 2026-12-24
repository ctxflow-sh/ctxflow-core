<script setup lang="ts">
/** A labelled field of the price form, with its hint or what is wrong with it. `id` is also its test id. */
import { computed } from "vue";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";

defineOptions({ inheritAttrs: false });
const props = defineProps<{
  id: string;
  label: string;
  hint?: string;
  error?: string;
  class?: string;
}>();
const value = defineModel<string>({ required: true });
const note = computed(() => props.error || props.hint);
</script>

<template>
  <div :class="['flex min-w-0 flex-col gap-1.75', props.class]">
    <Label :for="id">{{ label }}</Label>
    <Input
      v-bind="$attrs"
      :id="id"
      v-model="value"
      autocomplete="off"
      spellcheck="false"
      :aria-invalid="error ? true : undefined"
      :aria-describedby="note ? `${id}-note` : undefined"
      :data-testid="id"
    />
    <p
      v-if="note"
      :id="`${id}-note`"
      :class="[
        'text-[13px]',
        error ? 'text-destructive' : 'text-muted-foreground',
      ]"
    >
      {{ note }}
    </p>
  </div>
</template>
