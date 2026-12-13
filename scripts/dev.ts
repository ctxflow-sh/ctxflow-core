// `pnpm dev`: the Nitro dev server (API on :3000) and the Vite dev server (SPA with HMR on :5173,
// proxying /api and /v1 to Nitro) side by side. Open http://localhost:5173.
// A small script instead of a process-runner dependency: two children, one exit path.
import { spawn } from "node:child_process";

const commands: readonly (readonly string[])[] = [
  ["nitropack", "dev"],
  ["vite"],
];
/** How long a child may take to stop before it is killed. */
const STOP_TIMEOUT_MS = 5000;

const children = commands.map((args) =>
  // eslint-disable-next-line sonarjs/no-os-command-from-path -- developer-run dev script: it uses the pnpm of the developer's own PATH
  spawn("pnpm", ["exec", ...args], { stdio: "inherit" }),
);
const exited = children.map(
  (child) =>
    new Promise<void>((resolve) => {
      child.on("exit", () => resolve());
    }),
);

let stopping = false;
/** Stops every child, waits for them (SIGKILL after a timeout), then exits with `code`. */
async function shutdown(code: number): Promise<void> {
  if (stopping) return;
  stopping = true;
  for (const child of children) child.kill("SIGTERM");
  const timer = setTimeout(() => {
    for (const child of children) child.kill("SIGKILL");
  }, STOP_TIMEOUT_MS);
  await Promise.all(exited);
  clearTimeout(timer);
  process.exit(code);
}

// One child ending (a crash or Ctrl+C reaching it) ends the whole dev session.
for (const child of children) {
  child.on("exit", (code) => void shutdown(code ?? 1));
}
for (const signal of ["SIGINT", "SIGTERM"] as const) {
  process.on(signal, () => void shutdown(0));
}
