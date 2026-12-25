<script setup lang="ts">
/** Static design of the version banner for the UI kit, with fake data. */
import VersionBanner from "@/components/app/VersionBanner.vue";
import { versionNotice } from "@/lib/version-view";
import type { VersioncheckStatusBody } from "@/generated/api/types.gen";

/** Example versions far from any real one: closing a notice here must not close a real one. */
const base: VersioncheckStatusBody = {
  enabled: true,
  currentVersion: "90.0.0",
  checkedAt: "2026-12-01T10:00:00.000Z",
  latest: {
    version: "90.1.0",
    publishedAt: "2026-12-01T00:00:00.000Z",
    notesUrl: "https://example.test/releases/90.1.0",
  },
  outdated: true,
  supported: true,
  advisories: [],
  upgradeUrl: "https://example.test/upgrade",
};

const advisory = (severity: "medium" | "high") => ({
  severity,
  fixedIn: "90.1.0",
  url: "https://example.test/advisory",
});

const banners = [
  { label: "Newer version · can be closed", body: base },
  { label: "No longer supported", body: { ...base, supported: false } },
  {
    label: "Security · low or medium severity",
    body: { ...base, advisories: [advisory("medium")] },
  },
  {
    label: "Security · high or critical severity, more than one",
    body: { ...base, advisories: [advisory("high"), advisory("medium")] },
  },
].flatMap(({ label, body }) => {
  const notice = versionNotice(body);
  return notice === null ? [] : [{ label, notice }];
});
</script>

<template>
  <div>
    <h3 class="mb-1 text-base font-semibold">App-wide banner</h3>
    <p class="mb-5 text-sm text-muted-foreground">
      Above the content, on every page, for instance admins only. One state at a
      time.
    </p>
    <div class="flex flex-col gap-4">
      <div v-for="b in banners" :key="b.label" class="flex flex-col gap-2">
        <p class="font-mono text-[11px] text-muted-foreground uppercase">
          {{ b.label }}
        </p>
        <VersionBanner :notice="b.notice" />
      </div>
    </div>
  </div>
</template>
