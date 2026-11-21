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

const COMPOSE_PROJECT = "ctxflow-it";
const PG_PORT = "55987";
const compose = (...args: string[]): void => {
  execFileSync("docker", ["compose", "-p", COMPOSE_PROJECT, ...args], {
    stdio: "inherit",
    env: { ...process.env, CTXFLOW_PG_PORT: PG_PORT },
  });
};

/**
 * Real Postgres. With `CTXFLOW_IT_ADMIN_URL` and `CTXFLOW_IT_APP_URL` set (CI), the roles already
 * exist (docker/initdb/01-roles.sh). Otherwise starts the compose postgres under its own project
 * name and port, and removes it with its volume at the end. Migrates as the owner and builds the app once (`pnpm build`) either way.
 */
export default function setup(project: TestProject): () => void {
  const external = process.env.CTXFLOW_IT_ADMIN_URL !== undefined;
  const adminUrl =
    process.env.CTXFLOW_IT_ADMIN_URL ??
    `postgres://postgres:postgres@localhost:${PG_PORT}/ctxflow`;
  const appUrl =
    process.env.CTXFLOW_IT_APP_URL ??
    `postgres://ctxflow_app:ctxflow_app@localhost:${PG_PORT}/ctxflow`;
  const ownerUrl =
    process.env.CTXFLOW_IT_OWNER_URL ??
    `postgres://ctxflow:ctxflow@localhost:${PG_PORT}/ctxflow`;
  if (!external) compose("up", "-d", "--wait", "postgres");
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
  return () => {
    if (!external) compose("down", "-v");
  };
}
