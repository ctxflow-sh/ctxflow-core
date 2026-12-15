<script setup lang="ts">
/** Plan of the active organization, from `GET /api/v1/entitlements`: plan, state, dates, features, limits. */
import { RefreshCw } from "@lucide/vue";
import { computed } from "vue";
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
import { STATE_DOT, STATE_LABEL, formatEpochDay } from "@/lib/license-view";
import type { EntitlementsResponse } from "#shared/entitlements";

const props = defineProps<{
  entitlements: EntitlementsResponse;
  /** Organization owner: may ask the license server for the current cert. */
  canRefresh: boolean;
  busy?: boolean;
  /** Message of the last failed refresh. */
  error?: string | null;
}>();

const emit = defineEmits<{ refresh: [] }>();

const license = computed(() => props.entitlements.license);
const limits = computed(() => Object.entries(props.entitlements.limits));
const state = computed(() => license.value?.state ?? "unlicensed");
</script>

<template>
  <section
    class="mx-auto flex w-full max-w-3xl flex-col gap-6"
    :data-testid="`org-plan-${state}`"
  >
    <div class="flex flex-wrap items-end justify-between gap-3">
      <div>
        <h2 class="text-2xl font-semibold tracking-[-0.02em]">
          Organization plan
        </h2>
        <p class="text-sm text-muted-foreground">
          What the active organization may use.
        </p>
      </div>
      <Badge variant="outline" class="gap-2" data-testid="org-plan-state">
        <span class="size-2 rounded-full" :class="STATE_DOT[state]" />
        {{ STATE_LABEL[state] }}
      </Badge>
    </div>

    <Alert
      v-if="license?.state === 'grace'"
      status="warning"
      data-testid="org-plan-notice"
    >
      <AlertTitle>Plan not renewed</AlertTitle>
      <AlertDescription
        >The paid period ended on {{ formatEpochDay(license.exp) }}. Paid
        features stop soon.</AlertDescription
      >
    </Alert>
    <Alert
      v-else-if="license?.state === 'expired'"
      status="destructive"
      data-testid="org-plan-notice"
    >
      <AlertTitle>Plan expired</AlertTitle>
      <AlertDescription
        >Paid features are off. Your data and ingest are not
        affected.</AlertDescription
      >
    </Alert>

    <Card>
      <CardHeader>
        <CardTitle class="flex items-center gap-2">
          <span data-testid="org-plan-name">{{ entitlements.plan }}</span>
          <Badge v-if="license" variant="soft" data-testid="org-plan-scope">{{
            license.scope === "instance"
              ? "Instance license"
              : "This organization"
          }}</Badge>
        </CardTitle>
        <CardDescription v-if="license?.scope === 'instance'">
          Covered by the license of this instance.
        </CardDescription>
        <CardDescription v-else-if="license">
          Certificate of this organization.
        </CardDescription>
        <CardDescription v-else>
          No certificate for this organization.
        </CardDescription>
      </CardHeader>
      <CardContent class="flex flex-col gap-5">
        <dl
          v-if="license"
          class="grid grid-cols-1 gap-4 text-sm sm:grid-cols-2"
        >
          <div>
            <dt class="text-muted-foreground">
              {{
                license.state === "active"
                  ? "Current period ends"
                  : "Period ended"
              }}
            </dt>
            <dd class="font-mono" data-testid="org-plan-exp">
              {{ formatEpochDay(license.exp) }}
            </dd>
          </div>
          <div>
            <dt class="text-muted-foreground">Subscription ends</dt>
            <dd class="font-mono" data-testid="org-plan-sub-end">
              {{ formatEpochDay(license.subEnd) }}
            </dd>
          </div>
        </dl>

        <div>
          <p class="mb-2 text-sm text-muted-foreground">Features</p>
          <p
            v-if="entitlements.features.length === 0"
            class="text-sm text-muted-foreground"
            data-testid="org-plan-no-features"
          >
            None.
          </p>
          <ul
            v-else
            class="flex flex-wrap gap-1.5"
            data-testid="org-plan-features"
          >
            <li
              v-for="f in entitlements.features"
              :key="f.name"
              :data-testid="`org-plan-feature-${f.name}`"
            >
              <Badge variant="soft" class="gap-2" :title="f.name"
                >{{ f.label
                }}<span class="font-mono text-[10px] opacity-60">{{
                  f.name
                }}</span></Badge
              >
            </li>
          </ul>
        </div>

        <div v-if="limits.length > 0">
          <p class="mb-2 text-sm text-muted-foreground">Limits</p>
          <dl
            class="flex flex-col gap-1.5 text-sm"
            data-testid="org-plan-limits"
          >
            <div
              v-for="[name, value] in limits"
              :key="name"
              class="flex justify-between"
              :data-testid="`org-plan-limit-${name}`"
            >
              <dt class="font-mono text-[13px]">{{ name }}</dt>
              <dd class="font-mono text-muted-foreground">{{ value }}</dd>
            </div>
          </dl>
          <p class="mt-3 text-xs text-muted-foreground">
            Over a limit, existing data stays. You cannot create more until you
            are under it.
          </p>
        </div>
      </CardContent>
      <CardFooter v-if="canRefresh" class="gap-3">
        <Button
          variant="outline"
          :disabled="busy"
          data-testid="org-plan-refresh"
          @click="emit('refresh')"
        >
          <RefreshCw /> Refresh
        </Button>
        <p class="text-xs text-muted-foreground">
          Asks the license server for the current certificate of this
          organization.
        </p>
      </CardFooter>
    </Card>

    <Alert
      v-if="error"
      status="destructive"
      role="alert"
      data-testid="org-plan-error"
    >
      <AlertTitle>The refresh failed</AlertTitle>
      <AlertDescription>{{ error }}</AlertDescription>
    </Alert>
  </section>
</template>
