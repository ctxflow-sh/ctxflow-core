<script setup lang="ts">
/** Draft editor: JSON text with a line gutter, and the errors of the last check per path and line. */
import { CircleAlert, CircleCheck } from "@lucide/vue";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Textarea } from "@/components/ui/textarea";
import type { PathError } from "@/lib/adapters";

const props = defineProps<{
  modelValue: string;
  /** Name, kind and draft id of the adapter; null while the adapter is not created yet. */
  adapter: { name: string; kind: string; draftId: string | null } | null;
  errors: PathError[];
  /** Title of the error panel: what refused the document. */
  errorTitle: string;
  /** `configVersion` the last check gave to a valid document; null otherwise. */
  validVersion: string | null;
  busy: boolean;
}>();
defineEmits<{
  "update:modelValue": [text: string];
  save: [];
  validate: [];
  review: [];
}>();

const lines = computed(() => props.modelValue.split("\n"));
const errorLines = computed(
  () => new Set(props.errors.flatMap((e) => (e.line === null ? [] : [e.line]))),
);
</script>

<template>
  <div data-testid="adapter-editor">
    <div class="mb-3 flex flex-wrap items-center gap-2 text-sm">
      <template v-if="adapter">
        <code class="font-mono font-medium" data-testid="editor-name">{{
          adapter.name
        }}</code>
        <Badge variant="outline">{{ adapter.kind }}</Badge>
        <Badge v-if="adapter.draftId" variant="soft"
          >draft <span class="font-mono">{{ adapter.draftId }}</span></Badge
        >
        <span class="text-xs text-muted-foreground"
          >Name and kind are fixed after creation. Saving does not validate;
          Validate and publishing do.</span
        >
      </template>
      <template v-else>
        <span class="font-medium">New adapter</span>
        <span class="text-xs text-muted-foreground"
          >Name and kind come from the document. Create the draft first; then
          you can validate it.</span
        >
      </template>
    </div>
    <div class="grid gap-6 lg:grid-cols-[minmax(0,1fr)_22rem]">
      <div
        class="grid grid-cols-[auto_minmax(0,1fr)] overflow-hidden rounded-lg border border-border bg-card"
      >
        <div
          class="select-none border-r border-border bg-muted/40 py-2 pr-2 pl-3 text-right font-mono text-xs leading-5 text-muted-foreground"
          aria-hidden="true"
          data-testid="editor-gutter"
        >
          <div
            v-for="(_, i) in lines"
            :key="i"
            :class="
              errorLines.has(i + 1)
                ? 'font-semibold text-destructive'
                : undefined
            "
            :data-error-line="errorLines.has(i + 1) ? i + 1 : undefined"
          >
            {{ i + 1 }}
          </div>
        </div>
        <div class="relative">
          <div
            class="pointer-events-none absolute inset-x-0 top-2"
            aria-hidden="true"
          >
            <div
              v-for="(_, i) in lines"
              :key="i"
              :class="['h-5', errorLines.has(i + 1) ? 'bg-destructive/10' : '']"
            />
          </div>
          <Textarea
            :model-value="modelValue"
            class="relative min-h-[26rem] resize-none rounded-none border-0 bg-transparent font-mono text-xs leading-5 whitespace-pre shadow-none md:text-xs"
            spellcheck="false"
            aria-label="Adapter document (JSON)"
            data-testid="editor-textarea"
            :aria-invalid="errors.length > 0"
            @update:model-value="
              (v: string | number) => $emit('update:modelValue', String(v))
            "
          />
        </div>
      </div>

      <aside data-testid="editor-errors">
        <div
          v-if="errors.length > 0"
          class="rounded-lg border border-destructive/40 bg-destructive/5 p-4"
        >
          <p
            class="flex items-center gap-2 text-sm font-medium text-destructive"
            data-testid="editor-error-title"
          >
            <CircleAlert class="size-4" aria-hidden="true" />
            {{ errorTitle }}: {{ errors.length }}
            {{ errors.length === 1 ? "error" : "errors" }}
          </p>
          <p class="mt-1 text-xs text-muted-foreground">
            Nothing was signed. The draft is saved as you typed it.
          </p>
          <ul class="mt-3 flex flex-col gap-3">
            <li
              v-for="e in errors"
              :key="e.path + e.message"
              data-testid="editor-error"
              :data-path="e.path"
              :data-line="e.line ?? undefined"
              class="text-[13px]"
            >
              <div class="flex items-center gap-2">
                <code class="font-mono text-xs break-all">{{ e.path }}</code>
                <Badge
                  v-if="e.line !== null"
                  variant="outline"
                  class="px-1.5 py-0 font-mono text-[10px]"
                  >line {{ e.line }}</Badge
                >
              </div>
              <p class="mt-0.5 text-muted-foreground">{{ e.message }}</p>
            </li>
          </ul>
        </div>
        <div
          v-else-if="validVersion"
          class="rounded-lg border border-success/40 bg-success/5 p-4"
          data-testid="editor-valid"
        >
          <p class="flex items-center gap-2 text-sm font-medium">
            <CircleCheck class="size-4 text-success" aria-hidden="true" />
            Valid: it would publish as
          </p>
          <code class="mt-1 block font-mono text-xs break-all">{{
            validVersion
          }}</code>
        </div>
        <p class="mt-3 text-xs text-muted-foreground">
          A regular expression is checked with JS
          <code class="font-mono">RegExp</code> only as a pre-check. The edge
          stays the authority at run time, so
          <code class="font-mono">(?P&lt;n&gt;...)</code> is refused here too.
        </p>
      </aside>
    </div>
    <div class="mt-4 flex flex-wrap gap-2">
      <Button
        variant="outline"
        type="button"
        data-testid="save-draft"
        :disabled="busy"
        @click="$emit('save')"
        >{{ adapter ? "Save draft" : "Create draft" }}</Button
      >
      <Button
        variant="outline"
        type="button"
        data-testid="validate"
        :disabled="busy || adapter === null"
        @click="$emit('validate')"
        >Validate</Button
      >
      <Button
        type="button"
        data-testid="go-review"
        :disabled="busy || adapter === null"
        @click="$emit('review')"
        >Review and publish</Button
      >
    </div>
  </div>
</template>
