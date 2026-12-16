// Rebuilds the `span` table (and its child tables) from the ledger, batch by batch. Run it when a release
// changes the projection (`PROJECTION_TAG`), or for chains that were written before `span` existed. Reads never do this work.
// Usage: pnpm span:rebuild [--environment <id>] [--project <id>] [--all] [--dry-run] [--batch-size <n>]
// Connects as the app role (CTXFLOW_DATABASE_URL), so row-level security applies to every query.
import { parseArgs } from "node:util";
import {
  DEFAULT_BATCH_SIZE,
  describeError,
  rebuildSpans,
  type RebuildOptions,
  type RebuildSummary,
} from "../trace/rebuild.service";

const USAGE = `usage: span:rebuild [options]   (from the repository: pnpm span:rebuild; in the image: rebuild)
  projects the ledger into span and its child tables.

  --environment <id>  only this environment
  --project <id>      only this project
  --all               project every chain again from its first event (default: chains behind their ledger head,
                      or written by another projection version, or with an unfinished run)
  --dry-run           list what would be rebuilt and write nothing
  --batch-size <n>    ledger events per transaction (default ${DEFAULT_BATCH_SIZE})

  exit code: 0 nothing is pending; 1 a chain failed; 2 no failure, but chains are still pending (another
             run handles them, or they keep being reset): run it again later; 130 stopped by a signal.
             A dry run exits 0.`;

/** Exit code of a run stopped by a signal (128 + SIGINT). */
const EXIT_SIGNAL = 130;
/** Exit code of a run with no failure that ends with chains still pending: run it again later. */
const EXIT_PENDING = 2;

/** Parses the command line; `string` is the message of a bad one. */
function parse(): { help: boolean; options: RebuildOptions } | string {
  let values;
  try {
    values = parseArgs({
      options: {
        environment: { type: "string" },
        project: { type: "string" },
        all: { type: "boolean", default: false },
        "dry-run": { type: "boolean", default: false },
        "batch-size": { type: "string", default: String(DEFAULT_BATCH_SIZE) },
        help: { type: "boolean", default: false },
      },
    }).values;
  } catch (error) {
    return describeError(error);
  }
  const batchSize = Number(values["batch-size"]);
  if (!Number.isInteger(batchSize) || batchSize < 1 || batchSize > 10000)
    return "--batch-size must be an integer from 1 to 10000.";
  return {
    help: values.help === true,
    options: {
      environment: values.environment ?? null,
      project: values.project ?? null,
      all: values.all === true,
      dry: values["dry-run"] === true,
      batchSize,
    },
  };
}

/** Prints the totals of a run and the chains it left pending. */
function report(summary: RebuildSummary, dry: boolean, seconds: number): void {
  const rate =
    seconds > 0 && !dry
      ? ` (${Math.round(summary.events / seconds)} events/s)`
      : "";
  const written = dry ? "" : `, ${summary.spans} span rows written`;
  console.log(
    `span:rebuild: ${dry ? "would rebuild" : "rebuilt"} ${summary.chains} chain(s), ${summary.events} events${written}` +
      ` in ${seconds.toFixed(1)} s${rate}.${summary.stopped ? " Stopped early." : ""}`,
  );
  if (summary.failed > 0)
    console.error(`span:rebuild: ${summary.failed} chain(s) failed.`);
  if (summary.unsettled > 0)
    console.log(
      `span:rebuild: ${summary.unsettled} chain(s) pending again after being rebuilt, left alone (something else resets them).`,
    );
  if (summary.pending > 0 && !dry)
    console.log(
      `span:rebuild: ${summary.pending} chain(s) still pending (${summary.failed} failed, ${summary.unsettled} left alone, the rest handled by another run).`,
    );
}

async function main(): Promise<number> {
  const parsed = parse();
  if (typeof parsed === "string") {
    console.error(`span:rebuild: ${parsed}\n${USAGE}`);
    return 1;
  }
  if (parsed.help) {
    console.log(USAGE);
    return 0;
  }
  const { options } = parsed;
  const url = process.env.CTXFLOW_DATABASE_URL?.trim();
  if (!url) {
    console.error(
      "span:rebuild: CTXFLOW_DATABASE_URL is not set (Postgres URL of the ctxflow_app role).",
    );
    return 1;
  }
  const controller = new AbortController();
  for (const signal of ["SIGINT", "SIGTERM"] as const)
    process.once(signal, () => {
      controller.abort();
      console.error(
        `span:rebuild: ${signal}, stopping after the current batch (run it again to continue).`,
      );
    });
  const started = Date.now();
  let summary;
  try {
    // Every call of the session is one transaction with row-level security set to the chain.
    summary = await rebuildSpans(url, options, {
      info: (line) => console.log(line),
      error: (line) => console.error(`span:rebuild: ${line}`),
      signal: controller.signal,
    });
  } catch (error) {
    console.error(`span:rebuild: ${describeError(error)}`);
    return 1;
  }
  report(summary, options.dry, (Date.now() - started) / 1000);
  if (summary.stopped) return EXIT_SIGNAL;
  if (summary.failed > 0) return 1;
  return summary.pending > 0 && !options.dry ? EXIT_PENDING : 0;
}

process.exitCode = await main();
