<script setup lang="ts">
/** Instance license: state, cert details, activation (key, env or pasted cert) and renewal. */
import { KeyRound, Lock, RefreshCw } from "@lucide/vue";
import CopyId from "@/components/app/CopyId.vue";
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import {
  Card,
  CardContent,
  CardDescription,
  CardFooter,
  CardHeader,
  CardTitle,
} from "@/components/ui/card";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { Textarea } from "@/components/ui/textarea";
import {
  STATE_DOT,
  STATE_LABEL,
  featureOf,
  formatEpochDay,
} from "@/lib/license-view";
import { GRACE_SECONDS, type LicenseStatus } from "#shared/license";

const props = defineProps<{
  status: LicenseStatus;
  /** Display labels of features by name; a name without a label is shown as is. */
  featureLabels: Readonly<Record<string, string>>;
  /** Instance admin: sees the actions. Others see the state only. */
  canManage: boolean;
  /** A request is running. */
  busy?: boolean;
  /** Message of the last failed action. */
  error?: string | null;
}>();

const emit = defineEmits<{
  activate: [key: string];
  applyCert: [cert: string];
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
const showActivation = computed(
  () =>
    props.canManage &&
    (props.status.state === "unlicensed" || props.status.state === "expired"),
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
const expired = computed(() => props.status.state === "expired");
</script>

<template>
  <section
    class="mx-auto flex w-full max-w-3xl flex-col gap-6"
    :data-testid="`license-${status.state}`"
  >
    <div class="flex flex-wrap items-end justify-between gap-3">
      <div>
        <h2 class="text-2xl font-semibold tracking-[-0.02em]">
          Instance license
        </h2>
        <p class="text-sm text-muted-foreground">
          Applies to the whole instance, on every node.
        </p>
      </div>
      <Badge variant="outline" class="gap-2" data-testid="license-state">
        <span class="size-2 rounded-full" :class="STATE_DOT[status.state]" />
        {{ STATE_LABEL[status.state] }}
      </Badge>
    </div>

    <Alert
      v-if="status.state === 'grace' && status.exp !== null"
      status="warning"
      data-testid="license-notice"
    >
      <AlertTitle>License not renewed</AlertTitle>
      <AlertDescription
        >Paid features stop on {{ formatEpochDay(status.exp + GRACE_SECONDS) }}.
        Check that this instance can reach the license server, or renew
        now.</AlertDescription
      >
    </Alert>
    <Alert
      v-else-if="expired"
      status="destructive"
      data-testid="license-notice"
    >
      <AlertTitle>License expired</AlertTitle>
      <AlertDescription
        >Paid features are off. Your data and ingest are not
        affected.</AlertDescription
      >
    </Alert>
    <Alert
      v-else-if="
        status.state === 'active' && status.subEndWarning && status.subEnd
      "
      status="warning"
      data-testid="license-notice"
    >
      <AlertTitle
        >Your subscription ends on
        {{ formatEpochDay(status.subEnd) }}</AlertTitle
      >
      <AlertDescription
        >Renew it before then to keep paid features.</AlertDescription
      >
    </Alert>
    <Alert
      v-if="status.clockSkewWarning"
      status="warning"
      data-testid="license-clock-skew"
    >
      <AlertTitle>Clock out of sync</AlertTitle>
      <AlertDescription
        >The clock of this instance differs from the license server by
        {{ Math.abs(status.clockSkewSeconds ?? 0) }} seconds.</AlertDescription
      >
    </Alert>

    <Card>
      <CardHeader>
        <CardTitle>Instance</CardTitle>
        <CardDescription
          >The id a license is bound to. Share it with support if
          asked.</CardDescription
        >
      </CardHeader>
      <CardContent>
        <CopyId
          :value="status.instanceId"
          label="instance id"
          testid="license-instance"
        />
      </CardContent>
    </Card>

    <Card v-if="hasCert">
      <CardHeader>
        <CardTitle data-testid="license-plan">{{ status.plan }}</CardTitle>
        <CardDescription>
          {{
            expired
              ? "Last certificate of this instance."
              : "Certificate of this instance."
          }}
        </CardDescription>
      </CardHeader>
      <CardContent class="flex flex-col gap-5">
        <dl class="grid grid-cols-1 gap-4 text-sm sm:grid-cols-3">
          <div>
            <dt class="text-muted-foreground">
              {{ EXP_LABEL[status.state] }}
            </dt>
            <dd class="font-mono" data-testid="license-exp">
              {{ expDate }}
            </dd>
          </div>
          <div>
            <dt class="text-muted-foreground">Subscription ends</dt>
            <dd class="font-mono" data-testid="license-sub-end">
              {{ status.subEnd !== null ? formatEpochDay(status.subEnd) : "-" }}
            </dd>
          </div>
          <div>
            <dt class="text-muted-foreground">Last renewal</dt>
            <dd class="font-mono" data-testid="license-last-renewal">
              {{
                status.lastRenewedAt !== null
                  ? formatEpochDay(status.lastRenewedAt)
                  : "Pasted certificate"
              }}
            </dd>
          </div>
        </dl>

        <div>
          <p class="mb-2 text-sm text-muted-foreground">
            {{ expired ? "Features (off)" : "Features in this license" }}
          </p>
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
        </div>
      </CardContent>
      <CardFooter v-if="canManage" class="gap-3">
        <Button
          :disabled="busy"
          data-testid="license-renew"
          @click="emit('renew')"
        >
          <RefreshCw /> Renew now
        </Button>
        <p class="text-xs text-muted-foreground">
          Other nodes pick up the change within a minute.
        </p>
      </CardFooter>
    </Card>

    <Alert
      v-if="error"
      status="destructive"
      role="alert"
      data-testid="license-error"
    >
      <AlertTitle>The request failed</AlertTitle>
      <AlertDescription>{{ error }}</AlertDescription>
    </Alert>

    <Card v-if="canManage && status.keyFromEnv" data-testid="license-env">
      <CardHeader>
        <CardTitle>License key</CardTitle>
        <CardDescription
          >This instance reads its key from the environment. Change it there,
          then restart.</CardDescription
        >
      </CardHeader>
      <CardContent class="flex flex-col gap-1.75">
        <span class="text-sm leading-none font-medium"
          >CTXFLOW_LICENSE_KEY</span
        >
        <div
          id="license-key-env"
          role="textbox"
          aria-readonly="true"
          aria-disabled="true"
          class="flex h-9 items-center gap-2 rounded-md border border-input bg-muted/30 px-3 font-mono text-sm text-muted-foreground"
          data-testid="license-key-env"
        >
          <Lock class="size-4" />
          <span aria-hidden="true">••••••••••••</span>
        </div>
      </CardContent>
    </Card>

    <Card v-else-if="showActivation" data-testid="license-activation">
      <CardHeader>
        <CardTitle>Activate a license</CardTitle>
        <CardDescription
          >Enter the key from your purchase email. This instance sends its id
          and domain to the license server.</CardDescription
        >
      </CardHeader>
      <CardContent class="flex flex-col gap-5">
        <form
          class="flex items-end gap-3"
          @submit.prevent="key.trim() !== '' && emit('activate', key.trim())"
        >
          <div class="flex flex-1 flex-col gap-1.75">
            <Label for="license-key">License key</Label>
            <Input
              id="license-key"
              v-model="key"
              placeholder="XXXX-XXXX-XXXX"
              autocomplete="off"
              class="font-mono"
              data-testid="license-key"
            />
          </div>
          <Button
            type="submit"
            :disabled="busy || key.trim() === ''"
            data-testid="license-activate"
          >
            <KeyRound /> Activate
          </Button>
        </form>
        <details class="group text-sm" data-testid="license-offline">
          <summary
            class="cursor-pointer text-muted-foreground hover:text-foreground"
            data-testid="license-offline-toggle"
          >
            No internet on this instance? Paste a certificate
          </summary>
          <form
            class="mt-3 flex flex-col gap-2"
            @submit.prevent="
              cert.trim() !== '' && emit('applyCert', cert.trim())
            "
          >
            <Label for="license-cert">Certificate</Label>
            <Textarea
              id="license-cert"
              v-model="cert"
              rows="4"
              class="font-mono text-xs"
              placeholder="Paste the signed certificate (JSON)"
              data-testid="license-cert"
            />
            <div>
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
      </CardContent>
    </Card>
  </section>
</template>
