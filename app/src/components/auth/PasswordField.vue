<script setup lang="ts">
/** Password input with its show/hide toggle. The toggle's test id is `<testid>-toggle`. */
import { EyeIcon, EyeOffIcon } from "@lucide/vue";
import { ref } from "vue";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";

withDefaults(
  defineProps<{
    id: string;
    testid: string;
    autocomplete: "current-password" | "new-password";
    placeholder?: string;
    invalid?: boolean;
    describedby?: string;
    disabled?: boolean;
  }>(),
  {
    placeholder: undefined,
    invalid: false,
    describedby: undefined,
    disabled: false,
  },
);

const password = defineModel<string>({ required: true });
const shown = ref(false);
</script>

<template>
  <div class="relative">
    <Input
      :id="id"
      v-model="password"
      :type="shown ? 'text' : 'password'"
      name="password"
      :placeholder="placeholder"
      :autocomplete="autocomplete"
      class="pr-10"
      :data-testid="testid"
      :aria-invalid="invalid"
      :aria-describedby="describedby"
      :disabled="disabled"
    />
    <Button
      type="button"
      variant="ghost"
      size="icon"
      class="absolute right-0 top-0 size-9 text-muted-foreground"
      :data-testid="`${testid}-toggle`"
      :aria-label="shown ? 'Hide password' : 'Show password'"
      :aria-pressed="shown"
      :disabled="disabled"
      @click="shown = !shown"
    >
      <EyeOffIcon v-if="shown" class="size-4" />
      <EyeIcon v-else class="size-4" />
    </Button>
  </div>
</template>
