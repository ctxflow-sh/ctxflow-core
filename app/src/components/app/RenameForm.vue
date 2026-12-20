<script setup lang="ts">
/**
 * Name of a project, environment or organization, as a settings section. Saving an empty
 * name shows the reason next to the field. Presentational: the parent sends the request and sets `renaming`.
 */
import { computed, nextTick, ref, useId, watch } from "vue";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import SettingsRow from "@/components/views/SettingsRow.vue";
import SettingsSection from "@/components/views/SettingsSection.vue";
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
  }>(),
  { canManage: true, renaming: false },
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
    const el: unknown = renameInput.value?.$el;
    if (
      el instanceof HTMLElement &&
      (document.activeElement === null ||
        document.activeElement === document.body)
    )
      el.focus();
  },
);
const inputId = useId();
const errorId = useId();
</script>

<template>
  <SettingsSection title="Name" :data-testid="`rename-section-${scope}`">
    <SettingsRow label="Name" :for="inputId">
      <form
        class="flex flex-col gap-1.5"
        novalidate
        :data-testid="`rename-form-${scope}`"
        @submit.prevent="submit"
      >
        <div class="flex items-center gap-2">
          <Input
            :id="inputId"
            ref="renameInput"
            v-model="draft"
            size="sm"
            class="flex-1"
            :disabled="!canManage || renaming"
            :aria-invalid="invalid"
            :aria-describedby="invalid ? errorId : undefined"
            :data-testid="`rename-input-${scope}`"
          />
          <Button
            v-if="canManage"
            type="submit"
            variant="outline"
            size="sm"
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
    </SettingsRow>
  </SettingsSection>
</template>
