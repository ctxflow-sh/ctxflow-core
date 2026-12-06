<script setup lang="ts">
/**
 * Name of a project, environment or organization, in its own card with its own heading. Saving an empty
 * name shows the reason next to the field. Presentational: the parent sends the request and sets `renaming`.
 */
import { computed, nextTick, ref, useId, watch } from "vue";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { requiredError } from "@/lib/validation";

const props = withDefaults(
  defineProps<{
    /** Test id suffix: `project`, `environment`, `organization`. */
    scope: string;
    /** Current name. */
    name: string;
    /** Owner or admin may rename; without it the name is read-only. */
    canManage?: boolean;
    renaming?: boolean;
    /** Heading of the card. */
    heading?: string;
  }>(),
  { canManage: true, renaming: false, heading: "Name" },
);
const emit = defineEmits<{ rename: [name: string] }>();

const draft = ref(props.name);
watch(
  () => props.name,
  (name) => (draft.value = name),
);
const invalid = ref(false);
watch(draft, () => (invalid.value = false));
const error = computed(() => requiredError(draft.value.trim(), "a name"));
const unchanged = computed(
  () => draft.value.trim() !== "" && draft.value.trim() === props.name,
);

function submit(): void {
  if (props.renaming) return;
  if (error.value !== null) {
    invalid.value = true;
    return;
  }
  if (!unchanged.value) emit("rename", draft.value.trim());
}

const renameInput = ref<InstanceType<typeof Input> | null>(null);
// The input is disabled while saving, which drops focus to <body>: give it back when the save ends.
watch(
  () => props.renaming,
  async (now, before) => {
    if (!before || now) return;
    await nextTick();
    const el = renameInput.value?.$el;
    if (
      el instanceof HTMLElement &&
      (document.activeElement === null ||
        document.activeElement === document.body)
    )
      el.focus();
  },
);
const headingId = useId();
const inputId = useId();
const errorId = useId();
</script>

<template>
  <section
    class="flex flex-col gap-3 rounded-xl border border-border bg-card p-5"
    :aria-labelledby="headingId"
    :data-testid="`rename-section-${scope}`"
  >
    <h2 :id="headingId" class="text-lg font-semibold tracking-[-0.01em]">
      {{ heading }}
    </h2>
    <form
      class="flex flex-col gap-1.5"
      novalidate
      :data-testid="`rename-form-${scope}`"
      @submit.prevent="submit"
    >
      <div class="flex items-end gap-3">
        <div class="flex flex-1 flex-col gap-1.75">
          <Label :for="inputId">Name</Label>
          <Input
            :id="inputId"
            ref="renameInput"
            v-model="draft"
            :disabled="!canManage || renaming"
            :aria-invalid="invalid"
            :aria-describedby="invalid ? errorId : undefined"
            :data-testid="`rename-input-${scope}`"
          />
        </div>
        <Button
          v-if="canManage"
          type="submit"
          variant="outline"
          :disabled="unchanged || renaming"
          :aria-label="`Save ${scope} name`"
          :data-testid="`rename-save-${scope}`"
        >
          Save
        </Button>
      </div>
      <p
        v-if="invalid"
        :id="errorId"
        role="alert"
        class="text-sm text-destructive"
        :data-testid="`rename-error-${scope}`"
      >
        {{ error }}
      </p>
    </form>
  </section>
</template>
