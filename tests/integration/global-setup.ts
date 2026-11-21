import { execFileSync } from "node:child_process";
import type { TestProject } from "vitest/node";

declare module "vitest" {
  export interface ProvidedContext {
    /** Superuser URL: seeds data (a superuser bypasses RLS). */
    adminUrl: string;
    /** `ctxflow_app` URL: the role the app runs as, subject to RLS. */
    appUrl: string;
  }
}

const URL_VARS = [
  "CTXFLOW_IT_ADMIN_URL",
  "CTXFLOW_IT_OWNER_URL",
  "CTXFLOW_IT_APP_URL",
] as const;
/** Fixed passwords of the test stack, set explicitly so a developer `.env` cannot change them. */
const OWNER_PASSWORD = "ctxflow";
const APP_PASSWORD = "ctxflow_app";
const ADMIN_PASSWORD = "postgres";

/** Runs docker compose for one stack; `CTXFLOW_PG_PORT=0` lets Docker pick a free host port. */
function compose(project: string, ...args: string[]): string {
  return execFileSync("docker", ["compose", "-p", project, ...args], {
    stdio: ["ignore", "pipe", "inherit"],
    encoding: "utf8",
    env: {
      ...process.env,
      CTXFLOW_PG_PORT: "0",
      CTXFLOW_OWNER_PASSWORD: OWNER_PASSWORD,
      CTXFLOW_APP_PASSWORD: APP_PASSWORD,
    },
  });
}

/**
 * Real Postgres, migrated as the owner, and the app built once (`pnpm build`). With all three
 * `CTXFLOW_IT_*_URL` variables set (CI) the roles already exist (docker/initdb/01-roles.sh) and
 * that database is used; with only some of them set it is an error. With none, starts the
 * compose postgres under a project name unique to this run (PID) on a free port, and removes it
 * with its volume at the end or on any setup failure.
 */
export default function setup(project: TestProject): () => void {
  const given = URL_VARS.filter((name) => process.env[name] !== undefined);
  if (given.length !== 0 && given.length !== URL_VARS.length) {
    throw new Error(
      `set all of ${URL_VARS.join(", ")} or none; got only ${given.join(", ")}`,
    );
  }
  const stack = `ctxflow-it-${process.pid}`;
  const external = given.length === URL_VARS.length;
  const down = (): void => {
    if (!external) compose(stack, "down", "-v");
  };
  try {
    let adminUrl = process.env.CTXFLOW_IT_ADMIN_URL ?? "";
    let ownerUrl = process.env.CTXFLOW_IT_OWNER_URL ?? "";
    let appUrl = process.env.CTXFLOW_IT_APP_URL ?? "";
    if (!external) {
      compose(stack, "up", "-d", "--wait", "postgres");
      const port = compose(stack, "port", "postgres", "5432")
        .trim()
        .split(":")
        .pop();
      const at = `localhost:${port}/ctxflow`;
      adminUrl = `postgres://postgres:${ADMIN_PASSWORD}@${at}`;
      ownerUrl = `postgres://ctxflow:${OWNER_PASSWORD}@${at}`;
      appUrl = `postgres://ctxflow_app:${APP_PASSWORD}@${at}`;
    }
    execFileSync("pnpm", ["db:migrate"], {
      stdio: "inherit",
      env: { ...process.env, DATABASE_MIGRATION_URL: ownerUrl },
    });
    execFileSync("pnpm", ["build"], {
      stdio: "inherit",
      env: { ...process.env, NODE_ENV: "production" },
    });
    project.provide("adminUrl", adminUrl);
    project.provide("appUrl", appUrl);
  } catch (error) {
    down();
    throw error;
  }
  return down;
}
