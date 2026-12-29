import type { RunningServer } from "./server.ts";

/** The first URL of each logged mail to `to` whose subject starts with `subject`, oldest first. */
export function loggedLinks(
  server: Pick<RunningServer, "output">,
  to: string,
  subject: string,
): string[] {
  const want = `mail: to ${to}: ${subject}`;
  return server
    .output()
    .split("\n")
    .filter((line) => line.includes(want))
    .map((line) => /https?:\/\/[^\s"\\]+/.exec(line)?.[0])
    .filter((link): link is string => link !== undefined);
}

/** The link of the last logged mail to `to` whose subject starts with `subject`. */
export function loggedLink(
  server: Pick<RunningServer, "output">,
  to: string,
  subject: string,
): string | undefined {
  return loggedLinks(server, to, subject).at(-1);
}
