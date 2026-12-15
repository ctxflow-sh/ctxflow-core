<script setup lang="ts">
/**
 * Second step of sign-in: the 6-digit code, or a backup code behind a switch. Same card as
 * `LoginForm`. Presentational: `submit` carries the code and whether it is a backup code.
 */
import { computed, ref } from "vue";
import CtxflowLockup from "@/components/brand/CtxflowLockup.vue";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { Switch } from "@/components/ui/switch";

const props = withDefaults(
  defineProps<{ pending?: boolean; error?: boolean }>(),
  { pending: false, error: false },
);
const emit = defineEmits<{
  submit: [code: string, backup: boolean];
  back: [];
}>();

const backup = ref(false);
const code = ref("");
function setCode(v: string | number): void {
  const raw = String(v);
  code.value = backup.value
    ? raw.replace(/\s/g, "").slice(0, 16)
    : raw.replace(/\D/g, "").slice(0, 6);
}
function toggle(v: boolean): void {
  backup.value = v;
  code.value = "";
}
const ready = computed(() =>
  backup.value ? code.value.length >= 8 : code.value.length === 6,
);
function submit(): void {
  if (ready.value && !props.pending) emit("submit", code.value, backup.value);
}
</script>

<template>
  <div
    data-testid="two-factor-step"
    class="w-full max-w-sm rounded-xl border border-border bg-card p-8 shadow-[0_18px_48px_rgba(0,0,0,.55)]"
  >
    <div class="mb-8 flex flex-col items-center gap-4">
      <CtxflowLockup :size="22" />
      <p class="text-sm text-muted-foreground">
        {{
          backup ? "Enter one of your backup codes" : "Enter your 6-digit code"
        }}
      </p>
    </div>

    <div
      v-if="error"
      role="alert"
      data-testid="two-factor-step-error"
      class="mb-6 rounded-lg border border-destructive/30 bg-destructive/10 px-4 py-3 text-sm text-destructive"
    >
      {{
        backup
          ? "That backup code is not valid or was already used."
          : "That code is not right. Check your app and try the next one."
      }}
    </div>

    <form class="space-y-4" @submit.prevent="submit">
      <Label for="two-factor-step-code" class="sr-only">{{
        backup ? "Backup code" : "6-digit code"
      }}</Label>
      <Input
        id="two-factor-step-code"
        :model-value="code"
        :inputmode="backup ? 'text' : 'numeric'"
        autocomplete="one-time-code"
        :placeholder="backup ? 'xxxxx-xxxxx' : '123456'"
        :class="
          backup
            ? 'text-center font-mono tracking-wider'
            : 'text-center font-mono text-lg tracking-[0.5em] tabular-nums'
        "
        :aria-invalid="error"
        data-testid="two-factor-step-code"
        :disabled="pending"
        @update:model-value="setCode"
      />
      <Button
        type="submit"
        class="w-full"
        data-testid="two-factor-step-submit"
        :disabled="!ready || pending"
      >
        {{ pending ? "Verifying…" : "Verify" }}
      </Button>
    </form>

    <div class="mt-6 flex items-center justify-between gap-3">
      <Label for="two-factor-step-backup" class="text-sm font-normal">
        Use a backup code
      </Label>
      <Switch
        id="two-factor-step-backup"
        :model-value="backup"
        :disabled="pending"
        data-testid="two-factor-step-backup"
        @update:model-value="toggle"
      />
    </div>
    <Button
      variant="link"
      class="mt-4 h-auto w-full p-0 text-xs text-muted-foreground"
      data-testid="two-factor-step-back"
      @click="emit('back')"
    >
      Back to sign in
    </Button>
  </div>
</template>
