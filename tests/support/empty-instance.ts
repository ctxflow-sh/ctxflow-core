import { randomUUID } from "node:crypto";
import postgres from "postgres";

/** The same server URL on another database. */
function onDatabase(url: string, name: string): string {
  const parsed = new URL(url);
  parsed.pathname = `/${name}`;
  return parsed.toString();
}

/** Waits `ms` milliseconds. */
const sleep = (ms: number) => new Promise((resolve) => setTimeout(resolve, ms));

/** A database with no user in it, as a fresh instance has: the URLs of the app role and of the superuser, and its removal. */
export interface EmptyInstance {
  appUrl: string;
  adminUrl: string;
  drop: () => Promise<void>;
}

/**
 * A copy of the test database with no user in it, as a fresh instance is. The copy cannot be made
 * while anyone is connected to the template, so the caller makes it before it starts a server on the
 * template (or between servers); the servers of an earlier file may still be closing their
 * connections, so it waits for them (no connection is ever terminated).
 */
export async function createEmptyInstance(urls: {
  adminUrl: string;
  appUrl: string;
}): Promise<EmptyInstance> {
  const template = new URL(urls.adminUrl).pathname.slice(1);
  const name = `it_pw_${randomUUID().replaceAll("-", "").slice(0, 12)}`;
  const maintenance = postgres(onDatabase(urls.adminUrl, "postgres"));
  try {
    for (let attempt = 1; ; attempt++) {
      try {
        await maintenance.unsafe(
          `create database ${name} template ${template}`,
        );
        break;
      } catch (error) {
        const busy =
          error instanceof postgres.PostgresError && error.code === "55006";
        if (!busy || attempt >= 40) throw error;
        await sleep(500);
      }
    }
  } finally {
    await maintenance.end();
  }
  // The template can hold what other files seeded: the copy starts without users.
  const copy = postgres(onDatabase(urls.adminUrl, name));
  try {
    // Only in the copy: the owner rule would refuse to remove the members of organizations that earlier files seeded.
    await copy`alter table member disable trigger member_keep_owner`;
    await copy`delete from "user"`;
  } finally {
    await copy.end();
  }
  return {
    appUrl: onDatabase(urls.appUrl, name),
    adminUrl: onDatabase(urls.adminUrl, name),
    drop: async () => {
      const again = postgres(onDatabase(urls.adminUrl, "postgres"));
      try {
        await again.unsafe(`drop database if exists ${name} with (force)`);
      } finally {
        await again.end();
      }
    },
  };
}
