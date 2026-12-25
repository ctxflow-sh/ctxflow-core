<script setup lang="ts">
/** Instance license: state, cert details, activation (key, env or pasted cert) and renewal. */
import { ExternalLink, KeyRound, Lock, RefreshCw } from "@lucide/vue";
import { computed, ref, watch } from "vue";
import CopyId from "@/components/app/CopyId.vue";
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import SettingsRow from "@/components/views/SettingsRow.vue";
import SettingsSection from "@/components/views/SettingsSection.vue";
import { Textarea } from "@/components/ui/textarea";
import {
  STATE_DOT,
  STATE_LABEL,
  featureOf,
  formatEpochDay,
} from "@/lib/license-view";
import { GRACE_SECONDS } from "#shared/license";
import type { LicenseStatusBody as LicenseStatus } from "@/generated/api/types.gen";

const props = defineProps<{
  status: LicenseStatus;
  /** Display labels of features by name; a name without a label is shown as is. */
  featureLabels: Readonly<Record<string, string>>;
  /** A request is running. */
  busy?: boolean;
  /** Message of the last failed action. */
  error?: string | null;
  /** Count of pasted certificates that were applied: each one empties and closes the paste form. */
  certApplied?: number;
  /** A pasted certificate of another license that waits for a confirmation; asked while the field still holds it. */
  certToReplace?: string | null;
}>();

const emit = defineEmits<{
  activate: [key: string];
  applyCert: [cert: string, replace: boolean];
  keepLicense: [];
  renew: [];
}>();

/** Label of the `exp` date, by state. Only shown with a cert. */
const EXP_LABEL = {
  unlicensed: "",
  active: "Renews by",
  grace: "Paid features stop",
  expired: "Paid features stopped",
} as const;

const key = ref("");
const cert = ref("");
const hasCert = computed(() => props.status.state !== "unlicensed");
/** A pasted certificate has no renewal date and no renewal token: it never renews online. */
const pasted = computed(
  () => hasCert.value && props.status.lastRenewedAt === null,
);
watch(
  () => props.certApplied,
  () => (cert.value = ""),
);
const showActivation = computed(
  () => props.status.state === "unlicensed" || props.status.state === "expired",
);
/** A pasted certificate that is active is not renewed by itself: its date is the end of its validity. */
const expLabel = computed(() =>
  pasted.value && props.status.state === "active"
    ? "Valid until"
    : EXP_LABEL[props.status.state],
);
const features = computed(() =>
  props.status.features.map((n) => featureOf(n, props.featureLabels)),
);
/** The date under the `exp` label: in grace the paid features stop 14 days after `exp`. */
const expDate = computed(() => {
  const { exp, state } = props.status;
  if (exp === null) return "-";
  return formatEpochDay(state === "grace" ? exp + GRACE_SECONDS : exp);
});
const asksReplace = computed(() => props.certToReplace === cert.value.trim());
const expired = computed(() => props.status.state === "expired");
/** Buy when there is no live license; manage when there is one. */
const buying = computed(() => showActivation.value);
/** A key that comes from the environment leaves no field to enter one. */
const buyHint = computed(
  () =>
    `Covers every organization of this instance. Opens the ctxflow hub in a new tab. After the purchase, open the activation link from the email, or paste its certificate below if this instance has no internet.${props.status.keyFromEnv ? "" : " If you have a license key, enter it below."}`,
);
const planUrl = computed(() =>
  buying.value ? props.status.purchaseUrl : props.status.accountUrl,
);
</script>

<template>
  <div class="flex flex-col" :data-testid="`license-${status.state}`">
    <SettingsSection title="Instance license">
      <template #actions>
        <Badge variant="outline" class="gap-2" data-testid="license-state">
          <span class="size-2 rounded-full" :class="STATE_DOT[status.state]" />
          {{ STATE_LABEL[status.state] }}
        </Badge>
      </template>
      <p
        class="border-b border-border px-3.5 py-2 text-sm text-muted-foreground"
      >
        Applies to the whole instance, on every node.
      </p>

      <div
        v-if="status.state === 'grace' && status.exp !== null"
        class="border-b border-border px-3.5 py-2"
      >
        <Alert status="warning" data-testid="license-notice">
          <AlertTitle>License not renewed</AlertTitle>
          <AlertDescription
            >Paid features stop on
            {{ formatEpochDay(status.exp + GRACE_SECONDS) }}.
            {{
              pasted
                ? "Paste a new certificate below."
                : "Check that this instance can reach the ctxflow hub and renew now, or paste a new certificate below."
            }}</AlertDescription
          >
        </Alert>
      </div>
      <div v-else-if="expired" class="border-b border-border px-3.5 py-2">
        <Alert status="destructive" data-testid="license-notice">
          <AlertTitle>License expired</AlertTitle>
          <AlertDescription
            >Paid features are off. Your data and ingest are not
            affected.</AlertDescription
          >
        </Alert>
      </div>
      <div
        v-else-if="
          status.state === 'active' && status.subEndWarning && status.subEnd
        "
        class="border-b border-border px-3.5 py-2"
      >
        <Alert status="warning" data-testid="license-notice">
          <AlertTitle>{{
            pasted
              ? `Your certificate ends on ${formatEpochDay(status.exp ?? status.subEnd)}`
              : `Your paid period ends on ${formatEpochDay(status.subEnd)}`
          }}</AlertTitle>
          <AlertDescription>{{
            pasted
              ? "Paid features stop after the grace period. Paste the new certificate from the email, or get it on the license page of the ctxflow hub."
              : "An active subscription renews by itself. If you cancelled it, paid features stop after the grace period."
          }}</AlertDescription>
        </Alert>
      </div>
      <div
        v-if="status.clockSkewWarning"
        class="border-b border-border px-3.5 py-2"
      >
        <Alert status="warning" data-testid="license-clock-skew">
          <AlertTitle>Clock out of sync</AlertTitle>
          <AlertDescription
            >The clock of this instance differs from the ctxflow hub by
            {{ Math.abs(status.clockSkewSeconds ?? 0) }}
            seconds.</AlertDescription
          >
        </Alert>
      </div>

      <SettingsRow
        label="Instance"
        description="The id a license is bound to. Share it with support if asked."
      >
        <CopyId
          :value="status.instanceId"
          label="instance id"
          testid="license-instance"
        />
      </SettingsRow>
      <SettingsRow
        v-if="planUrl"
        :label="buying ? 'Buy a license' : 'Manage plan'"
        :description="
          buying
            ? buyHint
            : 'Opens your account on the ctxflow hub in a new tab.'
        "
      >
        <Button
          as-child
          size="sm"
          :variant="buying ? 'default' : 'outline'"
          :data-testid="buying ? 'license-buy' : 'license-manage'"
        >
          <a :href="planUrl" target="_blank" rel="noopener noreferrer"
            >{{ buying ? "Buy a license" : "Manage plan" }} <ExternalLink
          /></a>
        </Button>
      </SettingsRow>
    </SettingsSection>

    <SettingsSection v-if="hasCert" title="Certificate">
      <SettingsRow
        label="Plan"
        :description="
          expired
            ? 'Last certificate of this instance.'
            : 'Certificate of this instance.'
        "
      >
        <span class="font-mono text-sm" data-testid="license-plan">{{
          status.plan
        }}</span>
      </SettingsRow>
      <SettingsRow :label="expLabel">
        <span class="font-mono text-sm" data-testid="license-exp">{{
          expDate
        }}</span>
      </SettingsRow>
      <SettingsRow label="Subscription ends">
        <span class="font-mono text-sm" data-testid="license-sub-end">{{
          status.subEnd !== null ? formatEpochDay(status.subEnd) : "-"
        }}</span>
      </SettingsRow>
      <SettingsRow label="Last renewal">
        <span class="font-mono text-sm" data-testid="license-last-renewal">{{
          status.lastRenewedAt !== null
            ? formatEpochDay(status.lastRenewedAt)
            : "Pasted certificate"
        }}</span>
      </SettingsRow>
      <SettingsRow
        :label="expired ? 'Features (off)' : 'Features in this license'"
      >
        <p
          v-if="features.length === 0"
          class="text-sm text-muted-foreground"
          data-testid="license-no-features"
        >
          None.
        </p>
        <ul
          v-else
          class="flex flex-wrap gap-1.5"
          data-testid="license-features"
        >
          <li
            v-for="f in features"
            :key="f.name"
            :data-testid="`license-feature-${f.name}`"
          >
            <Badge
              :variant="expired ? 'outline' : 'soft'"
              :class="expired ? 'gap-2 opacity-50' : 'gap-2'"
              :title="f.name"
              >{{ f.label
              }}<span class="font-mono text-[10px] opacity-60">{{
                f.name
              }}</span></Badge
            >
          </li>
        </ul>
      </SettingsRow>
      <SettingsRow
        v-if="pasted"
        label="Renewal"
        description="This certificate does not renew by itself. With an active subscription, a new one comes by email with each paid period. Paste it below."
      />
      <SettingsRow
        v-else
        label="Renewal"
        description="Other nodes pick up the change within a minute."
      >
        <Button
          size="sm"
          :disabled="busy"
          data-testid="license-renew"
          @click="emit('renew')"
        >
          <RefreshCw /> Renew now
        </Button>
      </SettingsRow>
    </SettingsSection>

    <div v-if="error" class="border-b border-border px-3.5 py-2">
      <Alert status="destructive" role="alert" data-testid="license-error">
        <AlertTitle>The request failed</AlertTitle>
        <AlertDescription>{{ error }}</AlertDescription>
      </Alert>
    </div>

    <SettingsSection
      v-if="status.keyFromEnv"
      title="License key"
      data-testid="license-env"
    >
      <SettingsRow
        label="CTXFLOW_LICENSE_KEY"
        description="This instance reads its key from the environment. Change it there, then restart."
      >
        <div
          role="textbox"
          aria-label="CTXFLOW_LICENSE_KEY"
          aria-readonly="true"
          aria-disabled="true"
          class="flex h-8 items-center gap-2 rounded-md border border-input bg-muted/30 px-3 font-mono text-sm text-muted-foreground"
          data-testid="license-key-env"
        >
          <Lock class="size-4" />
          <span aria-hidden="true">••••••••••••</span>
        </div>
      </SettingsRow>
    </SettingsSection>

    <SettingsSection
      v-else-if="showActivation"
      title="Activate a license"
      data-testid="license-activation"
    >
      <form @submit.prevent="key.trim() !== '' && emit('activate', key.trim())">
        <SettingsRow
          label="License key"
          for="license-key"
          description="Enter a license key if you have one. This instance sends its id and domain to the ctxflow hub."
        >
          <div class="flex items-center gap-2">
            <Input
              id="license-key"
              v-model="key"
              size="sm"
              placeholder="XXXX-XXXX-XXXX"
              autocomplete="off"
              class="font-mono"
              data-testid="license-key"
            />
            <Button
              type="submit"
              size="sm"
              :disabled="busy || key.trim() === ''"
              data-testid="license-activate"
            >
              <KeyRound /> Activate
            </Button>
          </div>
        </SettingsRow>
      </form>
    </SettingsSection>
    <!-- Also with a live license: a renewal certificate is pasted before the old one ends. -->
    <details
      :key="certApplied ?? 0"
      class="group border-b border-border px-3.5 py-3 text-sm"
      data-testid="license-offline"
    >
      <summary
        class="cursor-pointer text-muted-foreground hover:text-foreground"
        data-testid="license-offline-toggle"
      >
        No internet on this instance? Paste a certificate
      </summary>
      <form
        class="mt-3 flex max-w-xl flex-col gap-2"
        @submit.prevent="
          cert.trim() !== '' && emit('applyCert', cert.trim(), false)
        "
      >
        <p class="text-muted-foreground">
          Copy it from the email of your purchase or renewal, or get it on the
          license page of the ctxflow hub.
        </p>
        <Label for="license-cert">Certificate</Label>
        <Textarea
          id="license-cert"
          v-model="cert"
          rows="4"
          class="font-mono text-xs"
          placeholder="Paste the signed certificate (JSON)"
          data-testid="license-cert"
        />
        <template v-if="asksReplace">
          <p
            class="rounded-md border border-warning p-3"
            role="alert"
            data-testid="license-cert-replaces"
          >
            This instance already has a license: plan
            <strong>{{ status.plan ?? "unknown" }}</strong>
            ({{ STATE_LABEL[status.state].toLowerCase()
            }}<template v-if="status.exp !== null"
              >, valid until {{ formatEpochDay(status.exp) }}</template
            >). This certificate belongs to another license and replaces
            it.<template v-if="status.keyFromEnv">
              CTXFLOW_LICENSE_KEY is set, so this instance goes back to the
              license of that key when it reaches the ctxflow hub. To keep this
              certificate, remove that variable and restart first.</template
            ><template v-else-if="!pasted">
              This instance then stops renewing by itself.</template
            >
          </p>
          <div class="flex gap-2">
            <Button
              type="button"
              variant="outline"
              size="sm"
              data-testid="license-cert-keep"
              @click="emit('keepLicense')"
              >Cancel</Button
            >
            <Button
              type="button"
              size="sm"
              :disabled="busy"
              data-testid="license-cert-replace"
              @click="emit('applyCert', cert.trim(), true)"
              >Replace license</Button
            >
          </div>
        </template>
        <div v-else>
          <Button
            type="submit"
            variant="outline"
            size="sm"
            :disabled="busy || cert.trim() === ''"
            data-testid="license-apply-cert"
            >Apply certificate</Button
          >
        </div>
      </form>
    </details>
  </div>
</template>
