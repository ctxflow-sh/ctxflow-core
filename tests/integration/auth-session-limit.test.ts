import postgres from "postgres";
import { afterAll, beforeAll, describe, expect, inject, it } from "vitest";
import { startServer, type RunningServer } from "./harness.ts";
import { seedSession, seedTenant } from "./seed.ts";

let admin: postgres.Sql;
let server: RunningServer;

beforeAll(async () => {
  admin = postgres(inject("adminUrl"));
  server = await startServer();
});

afterAll(async () => {
  server?.process.kill("SIGTERM");
  await admin.end();
});

describe("the rate limit of /api/auth", () => {
  it("never throttles the read of one's own session, while sign-in stays limited and every 429 says when to retry", async () => {
    const cookie = await seedSession(
      admin,
      await seedTenant(admin, "session-limit"),
    );
    // Past the 100 requests per 10 seconds of the default rule.
    for (let i = 0; i < 130; i++) {
      const res = await fetch(`${server.baseUrl}/api/v1/auth/session`, {
        headers: { cookie },
      });
      expect(res.status, `get-session #${i + 1}`).toBe(200);
    }

    const statuses: number[] = [];
    let limited: Response | undefined;
    for (let i = 0; i < 8 && limited === undefined; i++) {
      const res = await fetch(
        `${server.baseUrl}/api/v1/auth/sign-in/magic-link`,
        {
          method: "POST",
          headers: {
            origin: server.baseUrl,
            "content-type": "application/json",
          },
          body: JSON.stringify({ email: "nobody@example.test" }),
        },
      );
      statuses.push(res.status);
      if (res.status === 429) limited = res;
    }
    expect(statuses.at(-1), statuses.join(",")).toBe(429);
    expect(Number(limited?.headers.get("retry-after"))).toBeGreaterThan(0);
  }, 120_000);
});
