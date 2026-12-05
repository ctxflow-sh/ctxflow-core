// Internal: writes the resolved plan of one organization (`org_subscription`), Cloud only.
// Runs as the owner role; the table forces RLS, so the tenant is set for the transaction.
// Usage: DATABASE_MIGRATION_URL=postgres://... node scripts/set-org-plan.ts --org <id> --plan <name>
//          [--features a,b] [--limits max_members=5,max_projects=2] [--period-end 2027-01-31T00:00:00Z]
import { parseArgs } from "node:util";
import postgres from "postgres";
import { FEATURES, LIMIT_NAMES } from "../shared/entitlements.ts";

const { values } = parseArgs({
  options: {
    org: { type: "string" },
    plan: { type: "string" },
    features: { type: "string", default: "" },
    limits: { type: "string", default: "" },
    "period-end": { type: "string" },
  },
});
const url = process.env.DATABASE_MIGRATION_URL;
if (!url || !values.org || !values.plan) {
  console.error(
    "set-org-plan: DATABASE_MIGRATION_URL, --org and --plan are required.",
  );
  process.exit(1);
}

const features = values.features.split(",").filter((name) => name !== "");
const known = FEATURES.map((feature) => feature.name);
for (const name of features) {
  if (!known.includes(name)) {
    console.warn(`set-org-plan: "${name}" is not a feature of this build.`);
  }
}
const limits: Record<string, number> = {};
for (const pair of values.limits.split(",").filter((p) => p !== "")) {
  const [name = "", value = ""] = pair.split("=");
  const number = Number(value);
  if (!(LIMIT_NAMES as readonly string[]).includes(name)) {
    console.error(`set-org-plan: "${name}" is not a limit name.`);
    process.exit(1);
  }
  if (!Number.isSafeInteger(number) || number < 0) {
    console.error(`set-org-plan: limit "${name}" must be a whole number.`);
    process.exit(1);
  }
  limits[name] = number;
}
const periodEnd =
  values["period-end"] === undefined ? null : new Date(values["period-end"]);
if (periodEnd !== null && Number.isNaN(periodEnd.getTime())) {
  console.error("set-org-plan: --period-end is not a date.");
  process.exit(1);
}

const org = values.org;
const plan = values.plan;
const client = postgres(url, { max: 1, onnotice: () => undefined });
try {
  await client.begin(async (tx) => {
    await tx`select set_config('app.tenant_id', ${org}, true)`;
    await tx`
      insert into org_subscription (tenant_id, plan, features, limits, period_end, updated_at)
      values (${org}, ${plan}, ${tx.json(features)}, ${tx.json(limits)}, ${periodEnd}, now())
      on conflict (tenant_id) do update set plan = excluded.plan, features = excluded.features,
        limits = excluded.limits, period_end = excluded.period_end, updated_at = now()`;
  });
  console.log(`set-org-plan: ${org} is now on plan "${plan}".`);
} catch (error) {
  console.error(
    "set-org-plan:",
    error instanceof Error ? error.message : String(error),
  );
  process.exitCode = 1;
} finally {
  await client.end();
}
