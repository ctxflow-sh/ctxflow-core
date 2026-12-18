import { execFileSync } from "node:child_process";
import { mkdirSync } from "node:fs";
import { homedir } from "node:os";
import { join } from "node:path";
import { GO_DIR, goBinaryPath } from "./server.ts";

/** Fixed passwords of the test stack, set explicitly so a developer `.env` cannot change them. */
const OWNER_PASSWORD = "ctxflow";
const APP_PASSWORD = "ctxflow_app";
const ADMIN_PASSWORD = "postgres";

/** A migrated test database and the built app. */
export interface Stack {
  /** Superuser URL: seeds data (a superuser bypasses RLS). */
  adminUrl: string;
  /** `ctxflow_app` URL: the role the app runs as, subject to RLS. */
  appUrl: string;
  /** Removes the compose stack (no-op for an external database). */
  down: () => void;
}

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
 * Builds the Go server once: the web app (vite) is bundled into the binary (`make spa`), and the
 * test-only routes are compiled in with the `testbuild` tag. Go does not create its scratch dir, and
 * /tmp may be a small tmpfs: default both dirs under ~/.cache and create them.
 */
function buildGoBinary(out: string): void {
  const run = (command: string, args: string[], cwd?: string): void => {
    execFileSync(command, args, { stdio: "inherit", cwd, env: goEnv });
  };
  const cache = join(homedir(), ".cache");
  const goTmp = process.env.GOTMPDIR ?? join(cache, "go-tmp");
  const goEnv = {
    ...process.env,
    GOTMPDIR: goTmp,
    GOCACHE: process.env.GOCACHE ?? join(cache, "go-build"),
  };
  mkdirSync(goTmp, { recursive: true });
  run("node", ["scripts/client-contract.ts"]);
  run("pnpm", ["exec", "vite", "build"]);
  run("make", ["-C", GO_DIR, "spa"]);
  run(
    "go",
    ["build", "-tags", "testbuild", "-o", out, "./cmd/ctxflow"],
    GO_DIR,
  );
}

/**
 * Real Postgres, migrated as the owner by `ctxflow migrate`, and the Go server built once (or the
 * prebuilt binary of `CTXFLOW_IT_GO_BIN`). With all three
 * `CTXFLOW_<kind>_{ADMIN,OWNER,APP}_URL` variables set (CI) the roles already exist
 * (docker/initdb/01-roles.sh) and that database is used; with only some of them set it is an
 * error. With none, starts the compose postgres under a project name unique to this run
 * (`ctxflow-<kind>-<pid>`) on a free port, and removes it with its volume at the end or on any
 * setup failure. `kind` is `IT` (integration) or `E2E`.
 */
export function setupStack(kind: "IT" | "E2E"): Stack {
  const vars = (["ADMIN", "OWNER", "APP"] as const).map(
    (role) => `CTXFLOW_${kind}_${role}_URL`,
  );
  const given = vars.filter((name) => process.env[name] !== undefined);
  if (given.length !== 0 && given.length !== vars.length) {
    throw new Error(
      `set all of ${vars.join(", ")} or none; got only ${given.join(", ")}`,
    );
  }
  const project = `ctxflow-${kind.toLowerCase()}-${process.pid}`;
  const external = given.length === vars.length;
  const down = (): void => {
    if (!external) compose(project, "down", "-v");
  };
  try {
    let [adminUrl = "", ownerUrl = "", appUrl = ""] = vars.map(
      (name) => process.env[name],
    );
    if (!external) {
      compose(project, "up", "-d", "--wait", "postgres");
      const port = compose(project, "port", "postgres", "5432")
        .trim()
        .split(":")
        .pop();
      const at = `localhost:${port}/ctxflow`;
      adminUrl = `postgres://postgres:${ADMIN_PASSWORD}@${at}`;
      ownerUrl = `postgres://ctxflow:${OWNER_PASSWORD}@${at}`;
      appUrl = `postgres://ctxflow_app:${APP_PASSWORD}@${at}`;
    }
    const bin = goBinaryPath();
    if (
      process.env.CTXFLOW_IT_GO_BIN === undefined ||
      process.env.CTXFLOW_IT_GO_BIN === ""
    ) {
      buildGoBinary(bin);
    }
    // The schema is owned by the Go migrations (goose); the database starts empty.
    execFileSync(bin, ["migrate"], {
      stdio: "inherit",
      env: { ...process.env, CTXFLOW_DATABASE_MIGRATION_URL: ownerUrl },
    });
    return { adminUrl, appUrl, down };
  } catch (error) {
    down();
    throw error;
  }
}
