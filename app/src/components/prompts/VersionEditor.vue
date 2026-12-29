<script setup lang="ts">
/** The text of the next version: what it started from, the variables found in it, its note and the save. */
import { computed, useId } from "vue";
import PanelHeader from "@/components/views/PanelHeader.vue";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { Textarea } from "@/components/ui/textarea";
import {
  PROMPT_LABEL_MAX,
  textLengthProblem,
  variablesOf,
} from "@/lib/prompts";

const props = defineProps<{
  base: number | undefined;
  next: number;
  /** The text is not the one it started from. */
  changed: boolean;
  saving: boolean;
  error: string;
  /** Nothing can be saved: the page says why, in the element `prompt-reason`. */
  blocked: boolean;
}>();
defineEmits<{ save: [] }>();
const text = defineModel<string>("text", { required: true });
const note = defineModel<string>("note", { required: true });

const NO_VARIABLES = "No variables. Write {{name}} to add one.";
const id = useId();
const variables = computed(() => variablesOf(text.value));
const tooLong = computed(() => textLengthProblem(text.value));
const cannotSave = computed(
  () =>
    props.blocked ||
    props.saving ||
    !props.changed ||
    text.value === "" ||
    tooLong.value !== "",
);
</script>

<template>
  <section aria-label="New version" data-testid="prompt-editor">
    <PanelHeader
      :title="base === undefined ? 'New version' : `New version, from v${base}`"
    />
    <p
      :id="`${id}-variables`"
      class="border-b border-border px-4 py-2 text-[13px] [overflow-wrap:anywhere] text-muted-foreground"
      data-testid="prompt-variables"
    >
      <template v-if="variables.length > 0"
        >Variables: {{ variables.join(", ") }}</template
      >
      <template v-else>{{ NO_VARIABLES }}</template>
    </p>
    <form @submit.prevent="$emit('save')">
      <Textarea
        v-model="text"
        class="max-h-[60vh] min-h-52 rounded-none border-0 border-b border-border px-4 py-3 font-mono text-[13px] leading-relaxed md:text-[13px]"
        aria-label="Prompt text"
        :aria-describedby="`${id}-variables`"
        :aria-invalid="tooLong !== ''"
        :readonly="blocked"
        spellcheck="false"
        data-testid="prompt-text"
      />
      <div class="flex flex-col gap-3 border-b border-border px-4 py-3">
        <div class="flex flex-wrap items-end gap-3">
          <div class="min-w-0 flex-1 basis-56 space-y-1">
            <Label :for="`${id}-note`">Note (optional)</Label>
            <Input
              :id="`${id}-note`"
              v-model="note"
              :maxlength="PROMPT_LABEL_MAX"
              placeholder="What changed"
              autocomplete="off"
              :disabled="blocked"
              data-testid="prompt-note"
            />
          </div>
          <Button
            type="submit"
            :disabled="cannotSave"
            :aria-describedby="blocked ? 'prompt-reason' : undefined"
            data-testid="prompt-save"
            >{{ saving ? "Saving…" : `Save as v${next}` }}</Button
          >
        </div>
        <p class="text-[13px] text-muted-foreground">
          Saving does not publish.
        </p>
        <p
          v-if="tooLong || error"
          role="alert"
          class="text-sm text-destructive"
          data-testid="prompt-save-error"
        >
          {{ tooLong || error }}
        </p>
      </div>
    </form>
  </section>
</template>
