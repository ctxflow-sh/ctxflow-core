// `pnpm dev`: the Nitro dev server (API on :3000) and the Vite dev server (SPA with HMR on :5173,
// proxying /api and /v1 to Nitro) side by side. Open http://localhost:5173.
// A small script instead of a process-runner dependency: two children, one exit path.
import { spawn } from "node:child_process";

const commands: readonly (readonly string[])[] = [
  ["nitropack", "dev"],
  ["vite"],
];

const children = commands.map((args) =>
  // eslint-disable-next-line sonarjs/no-os-command-from-path -- developer-run dev script: it uses the pnpm of the developer's own PATH
  spawn("pnpm", ["exec", ...args], { stdio: "inherit" }),
);

/** Stops every child, then exits with `code`. */
function shutdown(code: number): void {
  for (const child of children) child.kill("SIGTERM");
  process.exit(code);
}

for (const child of children) {
  // One child ending (a crash or Ctrl+C reaching it) ends the whole dev session.
  child.on("exit", (code) => shutdown(code ?? 1));
}
for (const signal of ["SIGINT", "SIGTERM"] as const) {
  process.on(signal, () => shutdown(0));
}
