<script setup lang="ts">
// SPDX-License-Identifier: LicenseRef-ctxflow-SUL
/** License page in Cloud: the org plan and its limits instead of an instance certificate. */
import { Badge } from "@/components/ui/badge";
import {
  Card,
  CardContent,
  CardDescription,
  CardHeader,
  CardTitle,
} from "@/components/ui/card";
import { Progress } from "@/components/ui/progress";
import type { LimitUsage } from "../license-view";

defineProps<{ plan: string; periodEnd: string; limits: LimitUsage[] }>();

/** Percent of the limit used, capped at 100. Unlimited counts as 0. */
function percent(l: LimitUsage): number {
  return l.limit === null || l.limit === 0
    ? 0
    : Math.min(100, Math.round((l.used / l.limit) * 100));
}
</script>

<template>
  <section
    class="mx-auto flex w-full max-w-3xl flex-col gap-6"
    data-testid="license-cloud"
  >
    <div>
      <h1 class="text-2xl font-semibold tracking-[-0.02em]">Plan</h1>
      <p class="text-sm text-muted-foreground">
        Managed by ctxflow Cloud. There is no certificate to install.
      </p>
    </div>
    <Card>
      <CardHeader>
        <CardTitle class="flex items-center gap-2">
          {{ plan }} <Badge variant="soft">This organization</Badge>
        </CardTitle>
        <CardDescription>Current period ends {{ periodEnd }}.</CardDescription>
      </CardHeader>
      <CardContent class="flex flex-col gap-4">
        <div v-for="l in limits" :key="l.name" :data-testid="`limit-${l.name}`">
          <div class="mb-1.5 flex justify-between text-sm">
            <span class="font-mono text-[13px]">{{ l.name }}</span>
            <span class="text-muted-foreground">
              {{ l.used }} / {{ l.limit ?? "no limit" }}
            </span>
          </div>
          <Progress
            :model-value="percent(l)"
            :class="percent(l) >= 90 && '[&>div]:bg-warning bg-warning/20'"
          />
        </div>
        <p class="text-xs text-muted-foreground">
          If you go over a limit, existing data stays. You cannot create more
          until you are under it.
        </p>
      </CardContent>
    </Card>
  </section>
</template>
