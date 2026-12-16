<script setup lang="ts">
/** Password input with a show / hide toggle. The toggle test id is `<testId>-toggle`. */
import { EyeIcon, EyeOffIcon } from "@lucide/vue";
import { ref } from "vue";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";

defineProps<{
  id: string;
  testId: string;
  autocomplete: "current-password" | "new-password";
  placeholder?: string;
  disabled?: boolean;
  invalid?: boolean;
  describedby?: string;
}>();

const model = defineModel<string>({ required: true });
const show = ref(false);
</script>

<template>
  <div class="relative">
    <Input
      :id="id"
      v-model="model"
      :type="show ? 'text' : 'password'"
      name="password"
      :placeholder="placeholder"
      :autocomplete="autocomplete"
      class="pr-10"
      :data-testid="testId"
      :aria-invalid="invalid"
      :aria-describedby="describedby"
      :disabled="disabled"
    />
    <Button
      type="button"
      variant="ghost"
      size="icon"
      class="absolute right-0 top-0 size-9 text-muted-foreground"
      :data-testid="`${testId}-toggle`"
      :aria-label="show ? 'Hide password' : 'Show password'"
      :aria-pressed="show"
      :disabled="disabled"
      @click="show = !show"
    >
      <EyeOffIcon v-if="show" class="size-4" />
      <EyeIcon v-else class="size-4" />
    </Button>
  </div>
</template>
