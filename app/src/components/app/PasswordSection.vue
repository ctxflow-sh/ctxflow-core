<script setup lang="ts">
/**
 * Change of the account password: the current one, the new one and the button, with the reason of a
 * refusal under the fields. Presentational: the parent sends the request and sets `changing` and `error`.
 */
import { computed, ref, useId, watch } from "vue";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import SettingsRow from "@/components/views/SettingsRow.vue";
import SettingsSection from "@/components/views/SettingsSection.vue";
import { PASSWORD_MAX_LENGTH, PASSWORD_MIN_LENGTH } from "#shared/instance";

const props = defineProps<{
  /** The request is in flight. */
  changing?: boolean;
  /** Why the last change was refused; shown under the fields. */
  error?: string;
}>();
const emit = defineEmits<{ change: [current: string, next: string] }>();

const current = ref("");
const next = ref("");
const localError = ref<string | undefined>(undefined);
watch([current, next], () => (localError.value = undefined));
const message = computed(() => localError.value ?? props.error);

const currentId = useId();
const nextId = useId();
const helpId = useId();
const errorId = useId();

function submit(): void {
  if (props.changing) return;
  if (current.value === "") {
    localError.value = "Enter your current password.";
    return;
  }
  if (
    next.value.length < PASSWORD_MIN_LENGTH ||
    next.value.length > PASSWORD_MAX_LENGTH
  ) {
    localError.value = `Choose a new password of ${PASSWORD_MIN_LENGTH} to ${PASSWORD_MAX_LENGTH} characters.`;
    return;
  }
  emit("change", current.value, next.value);
}
</script>

<template>
  <SettingsSection title="Password" data-testid="account-password">
    <form novalidate @submit.prevent="submit">
      <SettingsRow label="Current password" :for="currentId">
        <Input
          :id="currentId"
          v-model="current"
          type="password"
          autocomplete="current-password"
          class="h-8"
          :disabled="changing"
          data-testid="password-current"
        />
      </SettingsRow>
      <SettingsRow label="New password" :for="nextId">
        <Input
          :id="nextId"
          v-model="next"
          type="password"
          autocomplete="new-password"
          class="h-8"
          :disabled="changing"
          :aria-describedby="message ? `${helpId} ${errorId}` : helpId"
          data-testid="password-new"
        />
        <p :id="helpId" class="mt-1 text-xs text-muted-foreground">
          At least {{ PASSWORD_MIN_LENGTH }} characters.
        </p>
      </SettingsRow>
      <div
        class="flex flex-wrap items-center gap-x-3 gap-y-1 border-b border-border px-3.5 py-2"
      >
        <Button
          type="submit"
          variant="outline"
          size="sm"
          :disabled="changing"
          data-testid="password-submit"
        >
          Change password
        </Button>
        <p
          v-if="message"
          :id="errorId"
          role="alert"
          class="text-sm text-destructive"
          data-testid="password-error"
        >
          {{ message }}
        </p>
      </div>
    </form>
  </SettingsSection>
</template>
