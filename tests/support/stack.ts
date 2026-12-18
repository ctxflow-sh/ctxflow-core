import { execFileSync } from "node:child_process";
import { mkdirSync } from "node:fs";
import { homedir } from "node:os";
import { join } from "node:path";
import { GO_DIR, goBinaryPath, itServer } from "./server.ts";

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
 * Real Postgres, migrated as the owner, and the app built once (`pnpm build`). With all three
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
    execFileSync("pnpm", ["db:migrate"], {
      stdio: "inherit",
      env: { ...process.env, CTXFLOW_DATABASE_MIGRATION_URL: ownerUrl },
    });
    if (kind === "IT" && itServer() === "go") {
      // The test-only routes are compiled in with the `testbuild` tag. Go does not create its scratch
      // dir, and /tmp may be a small tmpfs: default both dirs under ~/.cache and create them.
      const cache = join(homedir(), ".cache");
      const goTmp = process.env.GOTMPDIR ?? join(cache, "go-tmp");
      const goCache = process.env.GOCACHE ?? join(cache, "go-build");
      mkdirSync(goTmp, { recursive: true });
      execFileSync(
        "go",
        ["build", "-tags", "testbuild", "-o", goBinaryPath(), "./cmd/ctxflow"],
        {
          stdio: "inherit",
          cwd: GO_DIR,
          env: { ...process.env, GOTMPDIR: goTmp, GOCACHE: goCache },
        },
      );
      // The TS migrator above leaves a drizzle database; `serve` refuses it until it is adopted.
      execFileSync(goBinaryPath(), ["migrate", "adopt"], {
        stdio: "inherit",
        env: { ...process.env, CTXFLOW_DATABASE_MIGRATION_URL: ownerUrl },
      });
    } else {
      execFileSync("pnpm", ["build"], {
        stdio: "inherit",
        // The test-only paid feature and routes are compiled in for test builds only.
        env: {
          ...process.env,
          NODE_ENV: "production",
          CTXFLOW_TEST_BUILD: "1",
        },
      });
    }
    return { adminUrl, appUrl, down };
  } catch (error) {
    down();
    throw error;
  }
}
