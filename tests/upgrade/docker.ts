import { execFileSync, spawnSync } from "node:child_process";

const sleep = (ms: number) => new Promise((r) => setTimeout(r, ms));

/** Fixed passwords of the throwaway database; the roles are created by `bootstrap-roles`. */
const ADMIN_PASSWORD = "postgres";
export const OWNER_PASSWORD = "ctxflow";
export const APP_PASSWORD = "ctxflow_app";

/** Result of a finished docker command. */
export interface Run {
  status: number;
  output: string;
}

/** Runs `docker` with `args` (killed after `timeoutMs` when it is not zero); returns the exit status and the merged stdout and stderr. Never throws on a non-zero exit. */
export function docker(args: string[], timeoutMs = 0): Run {
  const res = spawnSync("docker", args, {
    encoding: "utf8",
    timeout: timeoutMs,
    maxBuffer: 64 * 1024 * 1024,
  });
  const timedOut =
    timeoutMs > 0 &&
    res.error !== undefined &&
    "code" in res.error &&
    res.error.code === "ETIMEDOUT";
  if (res.error && !timedOut) throw res.error;
  return { status: res.status ?? 1, output: `${res.stdout}${res.stderr}` };
}

/** Like {@link docker}, but throws with the output on a non-zero exit. */
function dockerOk(args: string[]): string {
  const run = docker(args);
  if (run.status !== 0) {
    throw new Error(`docker ${args.join(" ")} -> ${run.status}\n${run.output}`);
  }
  return run.output;
}

/** A container that runs the core image: started detached, with its logs kept when it stops. */
export interface CoreContainer {
  name: string;
  baseUrl: string;
  /** Stops the container and returns its log; the log stays in {@link UpgradeStack.logs}. */
  stop: () => string;
}

/**
 * A throwaway Postgres 17 and a network for one test run, with names unique to this process.
 * Everything it starts is removed by {@link UpgradeStack.down}, also after a failure.
 */
export class UpgradeStack {
  /** Prefix of every name of this run. CI sets `CTXFLOW_UPGRADE_RUN_ID`, so a step can remove what a killed run left. */
  readonly id = `ctxflow-upgrade-${process.env["CTXFLOW_UPGRADE_RUN_ID"] ?? `${process.pid}-${Date.now().toString(36)}`}`;
  readonly network = `${this.id}-net`;
  readonly db = `${this.id}-db`;
  /** Logs of every container this stack ran (kept after the container is removed), by name. */
  readonly logs = new Map<string, string>();
  private readonly names: string[] = [];

  /** Database URL of `user` as the containers on the stack network see it. */
  url(user: string, password: string): string {
    return `postgres://${user}:${password}@${this.db}:5432/ctxflow`;
  }

  /** Creates the network and the database, and waits until the database accepts connections. */
  async up(): Promise<void> {
    dockerOk(["network", "create", this.network]);
    dockerOk([
      "run",
      "-d",
      "--name",
      this.db,
      "--network",
      this.network,
      "-e",
      `POSTGRES_PASSWORD=${ADMIN_PASSWORD}`,
      "-e",
      "POSTGRES_DB=ctxflow",
      "postgres:17",
    ]);
    for (let i = 0; i < 60; i++) {
      // `pg_isready` is true during the first-start init too, so ask a real query over TCP.
      const ready = docker([
        "exec",
        this.db,
        "psql",
        "-h",
        "127.0.0.1",
        "-U",
        "postgres",
        "-d",
        "ctxflow",
        "-Atc",
        "select 1",
      ]);
      if (ready.status === 0) return;
      await sleep(1000);
    }
    throw new Error("the database did not accept connections");
  }

  /** Runs a one-shot command of `image` (`migrate`, `rebuild`, `bootstrap-roles`) on the stack network. */
  run(
    image: string,
    command: string[],
    env: Readonly<Record<string, string>>,
    timeoutMs = 0,
  ): Run {
    const name = `${this.id}-run-${this.names.length}`;
    this.names.push(name);
    const run = docker(
      [
        "run",
        "--rm",
        "--name",
        name,
        "--network",
        this.network,
        ...Object.entries(env).flatMap(([k, v]) => ["-e", `${k}=${v}`]),
        image,
        ...command,
      ],
      timeoutMs,
    );
    this.logs.set(name, `$ ${command.join(" ")} (${image})\n${run.output}`);
    return run;
  }

  /** The `bootstrap-roles` command of `image`, as the admin. */
  bootstrapRoles(image: string): Run {
    return this.run(image, ["bootstrap-roles"], {
      CTXFLOW_ADMIN_URL: this.url("postgres", ADMIN_PASSWORD),
      CTXFLOW_OWNER_PASSWORD: OWNER_PASSWORD,
      CTXFLOW_APP_PASSWORD: APP_PASSWORD,
    });
  }

  /** Runs `sql` as the database admin. */
  psql(sql: string): string {
    return dockerOk([
      "exec",
      this.db,
      "psql",
      "-h",
      "127.0.0.1",
      "-U",
      "postgres",
      "-d",
      "ctxflow",
      "-v",
      "ON_ERROR_STOP=1",
      "-Atc",
      sql,
    ]);
  }

  /**
   * Starts `image` as the server (`serve`) on a host port Docker picks, with the environment `env`. Waits
   * until `/api/v1/health` is ok; fails at once when the container exits, with its log.
   */
  async serve(
    label: string,
    image: string,
    env: Readonly<Record<string, string>>,
    timeoutMs = 300_000,
  ): Promise<CoreContainer> {
    const name = `${this.id}-${label}`;
    this.names.push(name);
    dockerOk([
      "run",
      "-d",
      "--name",
      name,
      "--network",
      this.network,
      "-p",
      "127.0.0.1::3000",
      ...Object.entries(env).flatMap(([k, v]) => ["-e", `${k}=${v}`]),
      image,
      "serve",
    ]);
    // `docker port` prints `127.0.0.1:<port>` (and a second line for IPv6 when published there).
    const mapped = dockerOk(["port", name, "3000/tcp"]).trim().split("\n")[0];
    const baseUrl = `http://127.0.0.1:${mapped?.split(":").pop()}`;
    const container: CoreContainer = {
      name,
      baseUrl,
      stop: () => this.stop(name),
    };
    const deadline = Date.now() + timeoutMs;
    while (Date.now() < deadline) {
      const state = docker(["inspect", "-f", "{{.State.Running}}", name]);
      if (state.output.trim() !== "true") {
        const log = this.stop(name);
        throw new Error(`${label} exited before it was healthy:\n${log}`);
      }
      const ok = await fetch(`${baseUrl}/api/v1/health`)
        .then(
          async (r) =>
            ((await r.json()) as { status?: string }).status === "ok",
        )
        .catch(() => false);
      if (ok) return container;
      await sleep(1000);
    }
    const log = this.stop(name);
    throw new Error(`${label} was not healthy in ${timeoutMs} ms:\n${log}`);
  }

  /** Copies the log of every container that still exists into {@link logs}. */
  snapshotLogs(): void {
    for (const name of this.names) {
      const log = docker(["logs", name]);
      if (log.status === 0) this.logs.set(name, log.output);
    }
  }

  /** Current log of a container that still runs. */
  logOf(name: string): string {
    return docker(["logs", name]).output;
  }

  /** Stops and removes a container, keeping its log. Safe to call twice. */
  stop(name: string): string {
    // A graceful stop first, as an operator does; `rm -f` then removes it even when that failed.
    docker(["stop", "-t", "20", name]);
    const log = docker(["logs", name]);
    if (log.status === 0) this.logs.set(name, log.output);
    docker(["rm", "-f", "-v", name]);
    return this.logs.get(name) ?? "";
  }

  /** Removes every container, the database and the network of this stack. */
  down(): void {
    for (const name of [...this.names, this.db]) this.stop(name);
    docker(["network", "rm", this.network]);
  }
}

/** Fails with a clear message when `image` is not in the local Docker image store. */
export function requireImage(variable: string, image: string): void {
  try {
    execFileSync("docker", ["image", "inspect", image], { stdio: "ignore" });
  } catch {
    throw new Error(
      `${variable}=${image} is not a local image: build it or \`docker pull\` it first.`,
    );
  }
}
