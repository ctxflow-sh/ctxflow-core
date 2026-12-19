import type { InstanceUsageBody } from "@/generated/api/types.gen";

/** A usage with a quota set: the volume banner has nothing to show without one. */
export type QuotaUsage = InstanceUsageBody & { quota: number };
