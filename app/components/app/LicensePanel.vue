<script setup lang="ts">
/** License page of a self-hosted instance: state, cert details, activation and renewal. */
import { KeyRound, RefreshCw } from "@lucide/vue";
import CopyId from "@/components/app/CopyId.vue";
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
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import type { LicenseState, LicenseView } from "@/lib/license-view";

defineProps<{ license: LicenseView; instanceId: string }>();

const STATE_LABEL: Record<LicenseState, string> = {
  community: "Community",
  active: "Active",
  grace: "Grace period",
  expired: "Expired",
};
/** Label of the `exp` date, by state. Only shown with a cert. */
const EXP_LABEL: Record<LicenseState, string> = {
  community: "",
  active: "Renews by",
  grace: "Paid features stop",
  expired: "Paid features stopped",
};
const STATE_DOT: Record<LicenseState, string> = {
  community: "bg-muted-foreground",
  active: "bg-success",
  grace: "bg-warning",
  expired: "bg-destructive",
};
</script>

<template>
  <section
    class="mx-auto flex w-full max-w-3xl flex-col gap-6"
    :data-testid="`license-${license.state}`"
  >
    <div class="flex flex-wrap items-end justify-between gap-3">
      <div>
        <h1 class="text-2xl font-semibold tracking-[-0.02em]">License</h1>
        <p class="text-sm text-muted-foreground">
          Applies to the whole instance, on every node.
        </p>
      </div>
      <Badge variant="outline" class="gap-2" data-testid="license-state">
        <span class="size-2 rounded-full" :class="STATE_DOT[license.state]" />
        {{ STATE_LABEL[license.state] }}
      </Badge>
    </div>

    <Alert
      v-if="license.state === 'grace'"
      status="warning"
      data-testid="license-notice"
    >
      <AlertTitle>License not renewed</AlertTitle>
      <AlertDescription
        >Paid features stop on {{ license.exp }}. Check that this instance can
        reach the license server, or renew now.</AlertDescription
      >
    </Alert>
    <Alert
      v-else-if="license.state === 'expired'"
      status="destructive"
      data-testid="license-notice"
    >
      <AlertTitle>License expired</AlertTitle>
      <AlertDescription
        >This instance is back to Community. Your data and ingest are not
        affected.</AlertDescription
      >
    </Alert>
    <Alert
      v-else-if="license.state === 'active' && license.subEndSoon"
      status="warning"
      data-testid="license-notice"
    >
      <AlertTitle>Your subscription ends on {{ license.subEnd }}</AlertTitle>
      <AlertDescription
        >Renew it before then to keep paid features.</AlertDescription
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
          :value="instanceId"
          label="instance id"
          testid="license-instance"
        />
      </CardContent>
    </Card>

    <Card v-if="license.state !== 'community'">
      <CardHeader>
        <CardTitle data-testid="license-plan">{{ license.plan }}</CardTitle>
        <CardDescription>
          {{
            license.state === "expired"
              ? "Last certificate of this instance."
              : "Certificate of this instance."
          }}
        </CardDescription>
      </CardHeader>
      <CardContent class="flex flex-col gap-5">
        <dl class="grid grid-cols-1 gap-4 text-sm sm:grid-cols-3">
          <div>
            <dt class="text-muted-foreground">
              {{ EXP_LABEL[license.state] }}
            </dt>
            <dd class="font-mono" data-testid="license-exp">
              {{ license.exp }}
            </dd>
          </div>
          <div>
            <dt class="text-muted-foreground">Subscription ends</dt>
            <dd class="font-mono" data-testid="license-sub-end">
              {{ license.subEnd }}
            </dd>
          </div>
          <div>
            <dt class="text-muted-foreground">Last renewal</dt>
            <dd class="font-mono" data-testid="license-last-renewal">
              {{ license.lastRenewal }}
            </dd>
          </div>
        </dl>

        <div>
          <p class="mb-2 text-sm text-muted-foreground">
            {{
              license.state === "expired"
                ? "Features (off)"
                : "Features in this license"
            }}
          </p>
          <ul class="flex flex-wrap gap-1.5" data-testid="license-features">
            <li v-for="f in license.features" :key="f.name">
              <Badge
                :variant="license.state === 'expired' ? 'outline' : 'soft'"
                :class="
                  license.state === 'expired' ? 'gap-2 opacity-50' : 'gap-2'
                "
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
      <CardFooter class="gap-3">
        <Button data-testid="license-renew"> <RefreshCw /> Renew now </Button>
        <p class="text-xs text-muted-foreground">
          Other nodes pick up the change within a minute.
        </p>
      </CardFooter>
    </Card>

    <Card v-if="license.state === 'community' || license.state === 'expired'">
      <CardHeader>
        <CardTitle>Activate a license</CardTitle>
        <CardDescription
          >Enter the key from your purchase email. This instance sends its id
          and domain to the license server.</CardDescription
        >
      </CardHeader>
      <CardContent class="flex flex-col gap-5">
        <form class="flex items-end gap-3" @submit.prevent>
          <div class="flex flex-1 flex-col gap-1.75">
            <Label for="license-key">License key</Label>
            <Input
              id="license-key"
              placeholder="XXXX-XXXX-XXXX"
              class="font-mono"
              data-testid="license-key"
            />
          </div>
          <Button type="submit" data-testid="license-activate">
            <KeyRound /> Activate
          </Button>
        </form>
        <details class="group text-sm" data-testid="license-offline">
          <summary
            class="cursor-pointer text-muted-foreground hover:text-foreground"
          >
            No internet on this instance? Paste a certificate
          </summary>
          <div class="mt-3 flex flex-col gap-2">
            <Label for="license-cert">Certificate</Label>
            <Textarea
              id="license-cert"
              rows="4"
              class="font-mono text-xs"
              placeholder="Paste the signed certificate (JSON)"
            />
            <div>
              <Button variant="outline" size="sm">Apply certificate</Button>
            </div>
          </div>
        </details>
      </CardContent>
    </Card>
  </section>
</template>
