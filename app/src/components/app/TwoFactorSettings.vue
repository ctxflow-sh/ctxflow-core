<script setup lang="ts">
/**
 * Two-factor authentication (TOTP + backup codes) section of the account page. The parent drives
 * the state: `enabled`, `setup` (otpauth URI and secret while enrolling), `backupCodes` (shown once).
 * The QR code is drawn from the otpauth URI. Presentational: events out, no requests here.
 */
import { ShieldCheckIcon } from "@lucide/vue";
import { encode } from "uqr";
import { computed, ref } from "vue";
import BackupCodes from "@/components/app/BackupCodes.vue";
import ConfirmDialog from "@/components/app/ConfirmDialog.vue";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";

const props = withDefaults(
  defineProps<{
    enabled: boolean;
    /** Present while the user enrols: the manual secret to show next to the QR code. */
    setup?: { secret: string; otpauthUri: string } | null;
    /** Present once, right after enrolling or regenerating. */
    backupCodes?: string[] | null;
    /** Backup codes left, shown in the on state. */
    backupRemaining?: number;
    busy?: boolean;
    /** The 6-digit code was wrong. */
    codeError?: boolean;
  }>(),
  {
    setup: null,
    backupCodes: null,
    backupRemaining: undefined,
    busy: false,
    codeError: false,
  },
);
const emit = defineEmits<{
  enable: [];
  verify: [code: string];
  cancel: [];
  disable: [];
  regenerate: [];
  download: [];
  saved: [];
}>();

const code = ref("");
/** The otpauth URI as one SVG path: a unit square per dark module. */
const qrPath = computed(() => {
  if (props.setup === null) return null;
  const { data, size } = encode(props.setup.otpauthUri, { border: 1 });
  const cells = data.flatMap((row, y) =>
    row.flatMap((dark, x) => (dark ? [`M${x} ${y}h1v1h-1z`] : [])),
  );
  return { size, d: cells.join("") };
});
const confirm = ref<"disable" | "regenerate" | null>(null);
/** `confirm` is kept after close so the dialog text does not flicker during the close animation. */
const confirmOpen = ref(false);
function ask(kind: "disable" | "regenerate"): void {
  confirm.value = kind;
  confirmOpen.value = true;
}
function digits(v: string | number): void {
  code.value = String(v).replace(/\D/g, "").slice(0, 6);
}
function accept(): void {
  const action = confirm.value;
  confirmOpen.value = false;
  if (action === "disable") emit("disable");
  else if (action === "regenerate") emit("regenerate");
}
</script>

<template>
  <section
    class="flex flex-col gap-4 rounded-xl border border-border bg-card p-5"
    data-testid="two-factor"
  >
    <div class="flex items-start justify-between gap-4">
      <div class="flex flex-col gap-0.5">
        <h2 class="flex items-center gap-2 text-sm font-medium">
          <ShieldCheckIcon
            class="size-4 text-muted-foreground"
            aria-hidden="true"
          />
          Two-factor authentication
          <Badge v-if="enabled" variant="soft" data-testid="two-factor-on"
            >On</Badge
          >
        </h2>
        <p class="text-sm text-muted-foreground">
          Ask for a 6-digit code from an authenticator app when you sign in.
          Optional, and only for your account.
        </p>
      </div>
      <Button
        v-if="!enabled && !setup && !backupCodes"
        class="shrink-0"
        :disabled="busy"
        data-testid="two-factor-enable"
        @click="emit('enable')"
      >
        Enable
      </Button>
    </div>

    <!-- Enrolment: scan, verify -->
    <form
      v-if="setup"
      class="flex flex-col gap-4 border-t border-border pt-4"
      data-testid="two-factor-setup"
      @submit.prevent="code.length === 6 && emit('verify', code)"
    >
      <ol class="flex list-decimal flex-col gap-4 pl-5 text-sm">
        <li>
          <p class="mb-3">
            Scan this QR code with your authenticator app, or type the key.
          </p>
          <div class="flex flex-wrap items-center gap-4">
            <!-- White background in both themes: scanners need the contrast. -->
            <div
              class="flex size-36 items-center justify-center rounded-md bg-white p-2"
              data-testid="two-factor-qr"
            >
              <svg
                v-if="qrPath"
                :viewBox="`0 0 ${qrPath.size} ${qrPath.size}`"
                class="size-full"
                role="img"
                aria-label="QR code with the authenticator key"
                shape-rendering="crispEdges"
              >
                <path :d="qrPath.d" class="fill-brand-ink" />
              </svg>
            </div>
            <code
              class="rounded-md border border-border bg-muted/40 px-3 py-1.5 font-mono text-[13px] tracking-wider break-all"
              data-testid="two-factor-secret"
              >{{ setup.secret }}</code
            >
          </div>
        </li>
        <li>
          <Label for="two-factor-code" class="mb-1.5 block font-normal">
            Enter the 6-digit code the app shows.
          </Label>
          <Input
            id="two-factor-code"
            :model-value="code"
            inputmode="numeric"
            autocomplete="one-time-code"
            maxlength="6"
            placeholder="123456"
            class="w-40 text-center font-mono text-base tracking-[0.4em] tabular-nums"
            :aria-invalid="codeError"
            data-testid="two-factor-code"
            :disabled="busy"
            @update:model-value="digits"
          />
          <p
            v-if="codeError"
            class="mt-1.5 text-sm text-destructive"
            role="alert"
            data-testid="two-factor-code-error"
          >
            That code is not right. Check the app and try the next one.
          </p>
        </li>
      </ol>
      <div class="flex gap-3">
        <Button
          type="submit"
          :disabled="code.length !== 6 || busy"
          data-testid="two-factor-verify"
        >
          Verify and turn on
        </Button>
        <Button
          type="button"
          variant="ghost"
          :disabled="busy"
          data-testid="two-factor-cancel"
          @click="emit('cancel')"
        >
          Cancel
        </Button>
      </div>
    </form>

    <!-- Backup codes, once -->
    <div
      v-if="backupCodes"
      class="flex flex-col gap-3 border-t border-border pt-4"
      data-testid="two-factor-codes"
    >
      <div>
        <h3 class="text-sm font-medium">Save your backup codes</h3>
        <p class="text-sm text-muted-foreground">
          If you lose your phone, a backup code signs you in. Store them
          somewhere safe.
        </p>
      </div>
      <BackupCodes :codes="backupCodes" @download="emit('download')" />
      <div>
        <Button data-testid="two-factor-saved" @click="emit('saved')">
          I have saved them
        </Button>
      </div>
    </div>

    <!-- On -->
    <div
      v-if="enabled && !backupCodes"
      class="flex flex-col gap-3 border-t border-border pt-4 sm:flex-row sm:items-center sm:justify-between"
    >
      <p
        class="text-sm text-muted-foreground"
        data-testid="two-factor-remaining"
      >
        <template v-if="backupRemaining !== undefined"
          >{{ backupRemaining }} backup
          {{ backupRemaining === 1 ? "code" : "codes" }} left.</template
        >
      </p>
      <div class="flex flex-wrap gap-2">
        <Button
          variant="outline"
          :disabled="busy"
          data-testid="two-factor-regenerate"
          @click="ask('regenerate')"
        >
          Regenerate backup codes
        </Button>
        <Button
          variant="outline"
          class="border-destructive/40 text-destructive hover:text-destructive"
          :disabled="busy"
          data-testid="two-factor-disable"
          @click="ask('disable')"
        >
          Disable
        </Button>
      </div>
    </div>

    <ConfirmDialog
      v-model:open="confirmOpen"
      :title="
        confirm === 'disable'
          ? 'Turn off two-factor authentication?'
          : 'Regenerate backup codes?'
      "
      :confirm-label="confirm === 'disable' ? 'Disable' : 'Regenerate'"
      :loading="busy"
      testid="two-factor-confirm"
      @confirm="accept"
    >
      <p class="text-muted-foreground">
        <template v-if="confirm === 'disable'"
          >Sign-in no longer asks for a code. Your backup codes stop
          working.</template
        >
        <template v-else
          >The old codes stop working at once. You get ten new ones, shown
          once.</template
        >
      </p>
    </ConfirmDialog>
  </section>
</template>
