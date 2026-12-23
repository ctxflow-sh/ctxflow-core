<script setup lang="ts">
/**
 * A prompt as the person writes it, with the legend of the codes beside it: each one says what ctxflow puts in its
 * place, and a press inserts it at the cursor.
 */
import { ref, useId } from "vue";
import { Label } from "@/components/ui/label";
import { Textarea } from "@/components/ui/textarea";
import { PROMPT_CODES } from "@/lib/judges";

defineProps<{ readonly?: boolean; disabled?: boolean; invalid?: boolean }>();
const model = defineModel<string>({ required: true });

const id = useId();
const root = ref<HTMLElement | null>(null);

/** Puts a code where the cursor is, over the selection, and leaves the cursor after it. */
function insert(code: string): void {
  const area = root.value?.querySelector("textarea");
  if (!area) return;
  area.setRangeText(code, area.selectionStart, area.selectionEnd, "end");
  model.value = area.value;
  area.focus();
}
</script>

<template>
  <div ref="root" class="grid min-w-0 gap-4 lg:grid-cols-[minmax(0,1fr)_18rem]">
    <div class="flex min-w-0 flex-col gap-1.75">
      <Label :for="id">Prompt</Label>
      <p :id="`${id}-hint`" class="text-[13px] text-muted-foreground">
        Write what the judge must check. ctxflow replaces each code with the
        data of the turn before it calls the model.
        <slot name="hint" />
      </p>
      <Textarea
        :id="id"
        v-model="model"
        class="max-h-[28rem] min-h-64 font-mono text-[13px] md:text-[13px]"
        spellcheck="false"
        :readonly="readonly"
        :disabled="disabled"
        :aria-invalid="invalid"
        :aria-describedby="`${id}-hint`"
        data-testid="judge-prompt-text"
      />
      <slot />
    </div>
    <aside
      aria-label="Codes you can use"
      class="min-w-0"
      data-testid="judge-prompt-codes"
    >
      <h4 class="text-sm font-semibold">Codes you can use</h4>
      <p v-if="!readonly" class="text-[13px] text-muted-foreground">
        Select one to insert it at the cursor.
      </p>
      <ul class="mt-2 flex flex-col gap-3">
        <li v-for="c in PROMPT_CODES" :key="c.code" class="text-[13px]">
          <code v-if="readonly" class="font-mono">{{ c.code }}</code>
          <button
            v-else
            type="button"
            class="rounded-md border border-input px-2 py-0.5 font-mono outline-none hover:bg-accent focus-visible:ring-[3px] focus-visible:ring-ring/50"
            :disabled="disabled"
            :aria-label="`Insert ${c.code}`"
            data-testid="judge-prompt-code"
            :data-code="c.code"
            @click="insert(c.code)"
          >
            {{ c.code }}
          </button>
          <p class="mt-1">{{ c.inserts }}</p>
          <p class="[overflow-wrap:anywhere] text-muted-foreground">
            Example: {{ c.example }}
          </p>
        </li>
      </ul>
    </aside>
  </div>
</template>
