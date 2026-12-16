const MODE_ENV = "CTXFLOW_UPGRADE_MODE";
const MODES = ["auto", "schema-manual", "manual"] as const;

export type UpgradeMode = (typeof MODES)[number];

/**
 * Value of `CTXFLOW_UPGRADE_MODE`: `auto` (the image entrypoint migrates before the server starts),
 * `schema-manual` (the operator runs `migrate`) or `manual` (nothing automatic). `manual` when
 * unset; the image sets `auto`. Throws on any other value, so a typo fails at boot.
 */
export function upgradeMode(env: NodeJS.ProcessEnv = process.env): UpgradeMode {
  const raw = env[MODE_ENV]?.trim();
  if (raw === undefined || raw === "") return "manual";
  const mode = MODES.find((m) => m === raw);
  if (mode === undefined) {
    throw new Error(`${MODE_ENV} must be one of: ${MODES.join(", ")}`);
  }
  return mode;
}
