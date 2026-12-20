import type { BrowserContext, Page } from "@playwright/test";
import type postgres from "postgres";
import { shiftFixtureToNow } from "./support/harness.ts";
import { seedSession, type Tenant } from "./support/seed.ts";
import { E2E_ENV } from "./global-setup.ts";
import { expect, test } from "./fixtures.ts";

/** What the page reads, as the public API returns it (`listLedgerEvents`, `getLedgerEvent`). */
interface LedgerSummary {
  seq: number;
  kind: "span" | "resource" | "scope";
  hash: string;
  prevHash: string | null;
  contentHash: string;
  redacted: boolean;
}
interface LedgerPage {
  events: LedgerSummary[];
  olderCursor: string | null;
  newerCursor: string | null;
  head: { seq: number; hash: string | null };
  floor: { seq: number; hash: string } | null;
  retentionFrom: string | null;
}
interface LedgerDetail extends LedgerSummary {
  nextHash: string | null;
  resourceHash: string | null;
  scopeHash: string | null;
  traceId: string | null;
  spanId: string | null;
  traceRef: string | null;
  spanRef: string | null;
  payload: Record<string, unknown>;
}

const PAGE_SIZE = 50;
const first8 = (hash: string) => hash.slice(0, 8);

const ledgerPath = (tenant: Tenant) =>
  `/projects/${tenant.projectId}/environments/${tenant.environmentId}/ledger`;
const apiPath = (tenant: Tenant) =>
  `/api/v1/environments/${tenant.environmentId}/ledger`;

/** The seq the URL selects (`?seq=`), or null. */
function seqOfUrl(page: Page): string | null {
  return new URL(page.url()).searchParams.get("seq");
}

async function getJson<T>(page: Page, url: string): Promise<T> {
  const res = await page.request.get(url);
  expect(res.status(), url).toBe(200);
  return (await res.json()) as T;
}

/** Every readable event of the environment, newest first, by walking `olderCursor` through the public API. */
async function readChain(page: Page, tenant: Tenant) {
  const events: LedgerSummary[] = [];
  let head: LedgerPage["head"] | undefined;
  let cursor: string | null = null;
  do {
    const query: string =
      cursor === null ? "" : `&cursor=${encodeURIComponent(cursor)}`;
    const body: LedgerPage = await getJson<LedgerPage>(
      page,
      `${apiPath(tenant)}/events?limit=100${query}`,
    );
    head ??= body.head;
    events.push(...body.events);
    cursor = body.olderCursor;
  } while (cursor !== null);
  if (head === undefined) throw new Error("no page read");
  return { events, head };
}

const getEvent = (page: Page, tenant: Tenant, seq: number) =>
  getJson<LedgerDetail>(page, `${apiPath(tenant)}/events/${seq}`);

const row = (page: Page, seq: number) =>
  page.locator(`[data-testid="ledger-row"][data-seq="${seq}"]`);

const rowSeqs = async (page: Page): Promise<number[]> =>
  (
    await page
      .getByTestId("ledger-row")
      .evaluateAll((rows) => rows.map((r) => r.getAttribute("data-seq")))
  ).map(Number);

/** Opens the ledger of an ingested tenant at its desktop size and waits for the table. */
async function openLedger(page: Page, tenant: Tenant, query = "") {
  await page.goto(`${ledgerPath(tenant)}${query}`);
  await expect(page.getByTestId("ledger-page")).toBeVisible();
  await expect(page.getByTestId("ledger-row").first()).toBeVisible();
}

const documentFits = (page: Page) =>
  page.evaluate(
    () => document.documentElement.scrollWidth <= window.innerWidth,
  );

async function noHorizontalOverflow(page: Page) {
  expect(await documentFits(page)).toBe(true);
}

test("a user reads the ledger: navigation, ends line, table, pages and detail on desktop", async ({
  page,
  context,
  seed,
}) => {
  test.setTimeout(240_000);
  await page.setViewportSize({ width: 1280, height: 800 });
  const tenant = await seed.ingestedTenant("ctxobs", {
    transform: shiftFixtureToNow,
  });
  await seed.signIn(context, tenant);
  const { events: chain, head } = await readChain(page, tenant);
  expect(chain.length).toBeGreaterThan(PAGE_SIZE * 2);
  expect(head.hash).toBe(chain[0]?.hash);

  // UI-T3-1: the sidebar entry sits after Traces and leads to the page.
  await page.goto(
    `/projects/${tenant.projectId}/environments/${tenant.environmentId}`,
  );
  await expect(page.getByTestId("nav-traces")).toBeVisible();
  const ledgerLink = page.getByRole("link", { name: "Ledger", exact: true });
  const tracesBox = await page.getByTestId("nav-traces").boundingBox();
  const ledgerBox = await ledgerLink.boundingBox();
  expect(ledgerBox!.y).toBeGreaterThan(tracesBox!.y);
  const toolsLink = page.getByRole("link", { name: "Tools", exact: true });
  if ((await toolsLink.count()) > 0) {
    expect((await toolsLink.boundingBox())!.y).toBeGreaterThan(ledgerBox!.y);
  }
  await ledgerLink.click();
  await expect(page).toHaveURL(new RegExp(`/ledger(\\?|$)`));
  await expect(page.getByTestId("ledger-page")).toBeVisible();
  await expect(ledgerLink).toHaveAttribute("aria-current", "page");
  await expect(
    page.getByRole("heading", { level: 1, name: "Ledger" }),
  ).toBeVisible();

  // UI-T3-11: on a wide viewport the head opens and `?seq=` is written.
  await expect(page.getByTestId("ledger-row").first()).toBeVisible();
  await expect(page.getByTestId("ledger-detail")).toBeVisible();
  await expect.poll(() => seqOfUrl(page)).toBe(String(head.seq));

  // UI-T3-2 / UI-T3-3: ends line with the head and no floor.
  const ends = page.getByTestId("ledger-ends");
  await expect(ends).toContainText(`seq ${head.seq}`);
  await expect(ends).toContainText(first8(head.hash!));
  await expect(page.getByTestId("ledger-floor")).toContainText(
    "No floor: this environment keeps every event",
  );
  await expect(page.getByTestId("ledger-retention-note")).toHaveCount(0);

  // UI-T3-5 / 6 / 7 / 13: one row per event of the page, newest first, hash <- previous hash.
  await expect(page.getByTestId("ledger-table")).toHaveAttribute(
    "aria-label",
    "Ledger events",
  );
  const firstPage = chain.slice(0, PAGE_SIZE);
  await expect(page.getByTestId("ledger-row")).toHaveCount(PAGE_SIZE);
  expect(await rowSeqs(page)).toEqual(firstPage.map((e) => e.seq));
  for (const event of firstPage.slice(0, 5)) {
    const r = row(page, event.seq);
    await expect(r).toHaveAttribute("data-kind", event.kind);
    await expect(r).toHaveAttribute("data-redacted", "false");
    await expect(r).toContainText(
      new RegExp(`${first8(event.hash)}\\s*←\\s*${first8(event.prevHash!)}`),
    );
  }
  // The chain link: the previous hash of a row is the hash of the row below it.
  for (let i = 0; i < 5; i += 1) {
    expect(firstPage[i].prevHash).toBe(firstPage[i + 1].hash);
  }
  await expect(page.getByTestId("pagination")).toContainText(
    `${PAGE_SIZE} events · newest first`,
  );
  await expect(page.getByTestId("ledger-page-newer")).toBeDisabled();
  await expect(page.getByTestId("ledger-page-older")).toBeEnabled();
  // UI-T3-10 / 19: only the open row is current; the head carries the Head badge.
  await expect(
    page.locator('[data-testid="ledger-row"][aria-current="true"]'),
  ).toHaveCount(1);
  await expect(row(page, head.seq)).toHaveAttribute("aria-current", "true");
  const headDetail = await getEvent(page, tenant, head.seq);
  const detail = page.getByTestId("ledger-detail");
  await expect(detail).toHaveAttribute("aria-label", "Ledger event detail");
  await expect(detail).toContainText("Head");
  // UI-T3-17 / 18: the head has no next hash and no next link.
  await expect(page.getByTestId("ledger-fact-next-hash")).toHaveText("—");
  await expect(page.getByTestId("ledger-detail-next")).toHaveCount(0);
  await expect(detail).toContainText(
    "None: this event is the head of the chain.",
  );
  await expect(page.getByTestId("ledger-fact-hash")).toContainText(
    headDetail.hash,
  );

  // UI-T3-10: a click opens that row, updates the URL and adds no history entry.
  const historyBefore = await page.evaluate(() => history.length);
  const target = firstPage[3];
  await row(page, target.seq).click();
  await expect.poll(() => seqOfUrl(page)).toBe(String(target.seq));
  await expect(row(page, target.seq)).toHaveAttribute("aria-current", "true");
  await expect(
    page.locator('[data-testid="ledger-row"][aria-current="true"]'),
  ).toHaveCount(1);
  expect(await page.evaluate(() => history.length)).toBe(historyBefore);

  // UI-T3-16 / 17 / 20 / 23: a span event with every fact, links and the payload.
  const span = firstPage.find((e) => e.kind === "span" && e.seq !== head.seq)!;
  await row(page, span.seq).click();
  const spanDetail = await getEvent(page, tenant, span.seq);
  await expect(page.getByTestId("ledger-fact-seq")).toHaveText(
    String(span.seq),
  );
  await expect(page.getByTestId("ledger-fact-kind")).toContainText("span");
  await expect(page.getByTestId("ledger-fact-hash")).toContainText(span.hash);
  await expect(page.getByTestId("ledger-fact-prev-hash")).toContainText(
    span.prevHash!,
  );
  await expect(page.getByTestId("ledger-fact-next-hash")).toContainText(
    spanDetail.nextHash!,
  );
  await expect(page.getByTestId("ledger-fact-content-hash")).toContainText(
    span.contentHash,
  );
  await expect(page.getByTestId("ledger-fact-trace-id")).toContainText(
    spanDetail.traceId!,
  );
  await expect(page.getByTestId("ledger-fact-span-id")).toContainText(
    spanDetail.spanId!,
  );
  await expect(page.getByTestId("ledger-fact-resource-hash")).toContainText(
    spanDetail.resourceHash!,
  );
  await expect(page.getByTestId("ledger-fact-scope-hash")).toContainText(
    spanDetail.scopeHash!,
  );
  await expect(page.getByTestId("ledger-fact-received")).toBeVisible();
  await expect(page.getByTestId("ledger-fact-event-time")).toBeVisible();
  await expect(page.getByTestId("ledger-payload")).toBeVisible();
  await expect(page.getByTestId("ledger-payload-erased")).toHaveCount(0);
  await expect(page.getByTestId("ledger-erased")).toHaveCount(0);
  await expect(page.getByTestId("ledger-open-span")).toBeVisible();

  // UI-T3-21: every copy button copies the raw value; the link copies origin, path and `?seq=`.
  await context.grantPermissions(["clipboard-read", "clipboard-write"]);
  const clipboard = () => page.evaluate(() => navigator.clipboard.readText());
  const copies: [string, string][] = [
    ["ledger-copy-hash", span.hash],
    ["ledger-copy-prev-hash", span.prevHash!],
    ["ledger-copy-next-hash", spanDetail.nextHash!],
    ["ledger-copy-content-hash", span.contentHash],
    ["ledger-copy-resource-hash", spanDetail.resourceHash!],
    ["ledger-copy-scope-hash", spanDetail.scopeHash!],
    ["ledger-copy-trace-id", spanDetail.traceId!],
    ["ledger-copy-span-id", spanDetail.spanId!],
  ];
  for (const [testId, value] of copies) {
    await page.getByTestId(testId).click();
    await expect.poll(clipboard, testId).toBe(value);
  }
  await page.getByTestId("ledger-copy-payload").click();
  await expect
    .poll(async () => JSON.parse(await clipboard()) as unknown)
    .toEqual(spanDetail.payload);
  await page.getByTestId("ledger-copy-link").click();
  await expect
    .poll(clipboard)
    .toBe(`${new URL(page.url()).origin}${ledgerPath(tenant)}?seq=${span.seq}`);

  // UI-T3-16: a resource or a scope event shows no trace, span, resource or scope hash.
  const resource = chain.find((e) => e.kind === "resource")!;
  const scope = chain.find((e) => e.kind === "scope")!;
  for (const other of [resource, scope]) {
    await page.goto(`${ledgerPath(tenant)}?seq=${other.seq}`);
    await expect(page.getByTestId("ledger-fact-seq")).toHaveText(
      String(other.seq),
    );
    for (const fact of ["trace-id", "span-id", "resource-hash", "scope-hash"]) {
      await expect(page.getByTestId(`ledger-fact-${fact}`)).toHaveCount(0);
    }
    // UI-T3-20: no link to Traces.
    await expect(page.getByTestId("ledger-open-span")).toHaveCount(0);
  }

  // UI-T3-18 / 22 (prev, next): neighbours of an inner event.
  const inner = chain[10];
  await page.goto(`${ledgerPath(tenant)}?seq=${inner.seq}`);
  await expect(page.getByTestId("ledger-fact-seq")).toHaveText(
    String(inner.seq),
  );
  await page.getByTestId("ledger-detail-prev").click();
  await expect.poll(() => seqOfUrl(page)).toBe(String(chain[11].seq));
  await expect(page.getByTestId("ledger-fact-seq")).toHaveText(
    String(chain[11].seq),
  );
  await page.getByTestId("ledger-detail-next").click();
  await expect.poll(() => seqOfUrl(page)).toBe(String(inner.seq));
  await expect(page.getByTestId("ledger-fact-seq")).toHaveText(
    String(inner.seq),
  );

  // UI-T3-2: "Open" in the ends line opens the head.
  await page.getByTestId("ledger-head-open").click();
  await expect.poll(() => seqOfUrl(page)).toBe(String(head.seq));

  // UI-T3-13: Older and Newer follow the cursors of the API; the last page has Older disabled.
  const seen: number[] = [...(await rowSeqs(page))];
  let pages = 1;
  while (await page.getByTestId("ledger-page-older").isEnabled()) {
    const before = (await rowSeqs(page))[0];
    await page.getByTestId("ledger-page-older").click();
    await expect.poll(async () => (await rowSeqs(page))[0]).not.toBe(before);
    await expect(page.getByTestId("ledger-page-newer")).toBeEnabled();
    seen.push(...(await rowSeqs(page)));
    pages += 1;
    expect(pages).toBeLessThan(100);
  }
  expect(seen).toEqual(chain.map((e) => e.seq));
  const lastCount = chain.length - PAGE_SIZE * (pages - 1);
  await expect(page.getByTestId("pagination")).toContainText(
    `${lastCount} events · newest first`,
  );
  // UI-T3-14 / 18: no retention here, so no end note; the first event of the chain has no previous hash.
  await expect(page.getByTestId("ledger-retention-note")).toHaveCount(0);
  const oldest = chain.at(-1)!;
  expect(oldest.prevHash).toBeNull();
  await expect(row(page, oldest.seq)).toContainText("none");
  await row(page, oldest.seq).click();
  await expect(page.getByTestId("ledger-first-event")).toBeVisible();
  await expect(page.getByTestId("ledger-fact-prev-hash")).toHaveText("—");
  await expect(page.getByTestId("ledger-detail-prev")).toHaveCount(0);
  // And back to the newest page.
  while (await page.getByTestId("ledger-page-newer").isEnabled()) {
    const before = (await rowSeqs(page))[0];
    await page.getByTestId("ledger-page-newer").click();
    await expect.poll(async () => (await rowSeqs(page))[0]).not.toBe(before);
  }
  expect(await rowSeqs(page)).toEqual(firstPage.map((e) => e.seq));
});

test("the detail links to the span in Traces", async ({
  page,
  context,
  seed,
}) => {
  await page.setViewportSize({ width: 1280, height: 800 });
  const tenant = await seed.ingestedTenant("ctxobs_sql", {
    transform: shiftFixtureToNow,
  });
  await seed.signIn(context, tenant);
  const { events } = await readChain(page, tenant);
  const span = events.find((e) => e.kind === "span")!;
  const detail = await getEvent(page, tenant, span.seq);
  await openLedger(page, tenant, `?seq=${span.seq}`);
  await page.getByTestId("ledger-open-span").click();
  await expect(page).toHaveURL(/\/traces/);
  const url = decodeURIComponent(page.url());
  expect(url).toContain(detail.traceRef!);
  expect(url).toContain(detail.spanRef!);
});

test("a user follows a span from Traces to its ledger event and back", async ({
  page,
  context,
  seed,
}) => {
  await page.setViewportSize({ width: 1280, height: 800 });
  const tenant = await seed.ingestedTenant("ctxobs_sql", {
    transform: shiftFixtureToNow,
  });
  await seed.signIn(context, tenant);

  // Open a span in Traces: the spans tab, the first row's link.
  await page.goto(
    `/projects/${tenant.projectId}/environments/${tenant.environmentId}/traces?tab=spans`,
  );
  await expect(page.getByTestId("span-row").first()).toBeVisible();
  await page.getByTestId("span-link").first().click();
  await expect(page.getByTestId("span-detail")).toBeVisible();
  const opened = new URL(page.url()).searchParams;
  const traceRef = opened.get("trace");
  const spanRef = opened.get("span");
  expect(traceRef).toBeTruthy();
  expect(spanRef).toBeTruthy();

  // "View in ledger" opens that event: the same trace and span ids as its detail in the API.
  await page.getByTestId("span-ledger-link").click();
  await expect(page).toHaveURL(
    (url) => url.pathname.endsWith("/ledger") && url.searchParams.has("seq"),
  );
  const seq = Number(seqOfUrl(page));
  expect(seq).toBeGreaterThanOrEqual(1);
  await expect(page.getByTestId("ledger-fact-seq")).toHaveText(String(seq));
  const event = await getEvent(page, tenant, seq);
  expect(event.kind).toBe("span");
  expect(event.traceRef).toBe(traceRef);
  expect(event.spanRef).toBe(spanRef);
  await expect(page.getByTestId("ledger-fact-trace-id")).toContainText(
    event.traceId!,
  );
  await expect(page.getByTestId("ledger-fact-span-id")).toContainText(
    event.spanId!,
  );

  // "Open span in Traces" leads back to the same span.
  await page.getByTestId("ledger-open-span").click();
  await expect(page).toHaveURL(
    (url) =>
      url.pathname.endsWith("/traces") &&
      url.searchParams.get("trace") === traceRef &&
      url.searchParams.get("span") === spanRef,
  );
  await expect(page.getByTestId("span-detail")).toBeVisible();
});

test("a user opens events by ?seq=, keyboard and hash search", async ({
  page,
  context,
  seed,
}) => {
  test.setTimeout(180_000);
  await page.setViewportSize({ width: 1280, height: 800 });
  const tenant = await seed.ingestedTenant("ctxobs_sql", {
    transform: shiftFixtureToNow,
  });
  await seed.signIn(context, tenant);
  const { events: chain, head } = await readChain(page, tenant);
  const chosen = chain[Math.floor(chain.length / 2)];

  // UI-T3-11: `?seq=` opens the event and the table shows a page that holds its row.
  await openLedger(page, tenant, `?seq=${chosen.seq}`);
  await expect(page.getByTestId("ledger-fact-seq")).toHaveText(
    String(chosen.seq),
  );
  await expect(row(page, chosen.seq)).toHaveAttribute("aria-current", "true");

  // UI-T3-33: keyboard open (Enter, Space) and Esc returns the focus to the open row.
  const other = chain[chain.findIndex((e) => e.seq === chosen.seq) + 2];
  await row(page, other.seq).focus();
  await page.keyboard.press("Enter");
  await expect.poll(() => seqOfUrl(page)).toBe(String(other.seq));
  const another = chain[chain.findIndex((e) => e.seq === chosen.seq) + 1];
  await row(page, another.seq).focus();
  await page.keyboard.press("Space");
  await expect.poll(() => seqOfUrl(page)).toBe(String(another.seq));

  // UI-T3-12 / 33: Esc closes the detail, removes `?seq=` and focuses the row that was open.
  await row(page, another.seq).focus();
  await page.keyboard.press("Escape");
  await expect(page.getByTestId("ledger-detail")).toBeHidden();
  await expect.poll(() => seqOfUrl(page)).toBeNull();
  await expect(row(page, another.seq)).toBeFocused();
  await expect(
    page.locator('[data-testid="ledger-row"][aria-current="true"]'),
  ).toHaveCount(0);
  // Open again, close with the button.
  await row(page, another.seq).click();
  await expect(page.getByTestId("ledger-detail")).toBeVisible();
  await expect(page.getByTestId("ledger-detail-close")).toHaveAttribute(
    "aria-label",
    "Close the detail",
  );
  await page.getByTestId("ledger-detail-close").click();
  await expect(page.getByTestId("ledger-detail")).toBeHidden();
  await expect.poll(() => seqOfUrl(page)).toBeNull();

  // UI-T3-25 / 27: a valid hash (typed in upper case, with spaces) opens its event and clears the field.
  const search = page.getByTestId("ledger-hash-search");
  await expect(search).toHaveAttribute(
    "aria-label",
    "Find an event by its hash",
  );
  const wanted = chain.at(-3)!;
  await search.fill(`  ${wanted.hash.toUpperCase()}  `);
  await search.press("Enter");
  await expect.poll(() => seqOfUrl(page)).toBe(String(wanted.seq));
  await expect(page.getByTestId("ledger-fact-hash")).toContainText(wanted.hash);
  await expect(search).toHaveValue("");
  await expect(row(page, wanted.seq)).toHaveAttribute("aria-current", "true");

  // UI-T3-26: malformed, no request, message, aria-invalid and focus kept.
  const lookups: string[] = [];
  page.on("request", (request) => {
    if (request.url().includes("/ledger/hashes/")) lookups.push(request.url());
  });
  await search.fill("abc123");
  await search.press("Enter");
  const message = page.getByTestId("ledger-search-message");
  await expect(message).toHaveAttribute("data-state", "invalid");
  await expect(message).toHaveAttribute("role", "status");
  await expect(search).toHaveAttribute("aria-invalid", "true");
  await expect(search).toBeFocused();
  expect(lookups).toEqual([]);

  // UI-T3-28: not found; the value and the focus stay.
  const missing = "0".repeat(64);
  await search.fill(missing);
  await search.press("Enter");
  await expect(message).toHaveAttribute("data-state", "notfound");
  await expect(search).toHaveAttribute("aria-invalid", "true");
  await expect(search).toHaveValue(missing);
  await expect(search).toBeFocused();
  expect(lookups).toHaveLength(1);
  // The open event did not change.
  await expect(page.getByTestId("ledger-fact-seq")).toHaveText(
    String(wanted.seq),
  );

  // UI-T3-25: Esc clears the field and the message, and the detail stays open.
  await search.press("Escape");
  await expect(search).toHaveValue("");
  await expect(message).toHaveCount(0);
  await expect(page.getByTestId("ledger-detail")).toBeVisible();

  // UI-T3-27: while the lookup runs, the message and the shared loading bar show.
  await page.route("**/ledger/hashes/*", async (route) => {
    await new Promise((resolve) => setTimeout(resolve, 800));
    await route.continue();
  });
  await search.fill(chain[0].hash);
  await search.press("Enter");
  await expect(message).toHaveAttribute("data-state", "loading");
  await expect(page.getByTestId("loading-bar")).toBeVisible();
  await expect.poll(() => seqOfUrl(page)).toBe(String(head.seq));
  await page.unroute("**/ledger/hashes/*");
});

test("an unreadable seq shows its own state with a way back to the head", async ({
  page,
  context,
  seed,
}) => {
  await page.setViewportSize({ width: 1280, height: 800 });
  const tenant = await seed.ingestedTenant("ctxobs_sql", {
    transform: shiftFixtureToNow,
  });
  await seed.signIn(context, tenant);
  const { head } = await readChain(page, tenant);
  // Decision 3 of the owner: a seq that does not exist.
  await openLedger(page, tenant, `?seq=${head.seq + 1000}`);
  await expect(page.getByTestId("ledger-detail-unreadable")).toBeVisible();
  await page.getByTestId("ledger-detail-head").click();
  await expect.poll(() => seqOfUrl(page)).toBe(String(head.seq));
  await expect(page.getByTestId("ledger-detail-unreadable")).toHaveCount(0);
  await expect(page.getByTestId("ledger-fact-seq")).toHaveText(
    String(head.seq),
  );
});

test("a pending end-user erasure hides events behind a gap row that prev and next cross", async ({
  page,
  context,
  seed,
  baseURL,
}) => {
  test.setTimeout(240_000);
  await page.setViewportSize({ width: 1280, height: 800 });
  const tenant = await seed.ingestedTenant("ctxobs", {
    transform: shiftFixtureToNow,
  });
  await seed.signIn(context, tenant);
  const before = await readChain(page, tenant);

  const erase = await page.request.post(
    `/api/v1/projects/${tenant.projectId}/end-users/erase`,
    { data: { userId: "ana" }, headers: { origin: baseURL ?? "" } },
  );
  expect(erase.status()).toBe(200);
  const after = await readChain(page, tenant);
  const visible = new Set(after.events.map((e) => e.seq));
  const hidden = before.events.filter((e) => !visible.has(e.seq));
  expect(hidden.length).toBeGreaterThan(0);
  expect(after.events.length).toBeGreaterThan(PAGE_SIZE);

  await openLedger(page, tenant);
  // UI-T3-9: hidden events are not rows (the page still fills) and carry no marker of their own.
  const rows = await rowSeqs(page);
  expect(rows).toEqual(after.events.slice(0, PAGE_SIZE).map((e) => e.seq));
  expect(rows.filter((seq) => hidden.some((h) => h.seq === seq))).toEqual([]);
  // Decision 2: a row for the hidden run of events.
  const gaps = page.getByTestId("ledger-gap");
  await expect(gaps.first()).toBeVisible();

  // Prev and next go to the nearest readable event across a gap.
  const readable = after.events;
  const crossing = readable.findIndex(
    (event, i) =>
      i + 1 < readable.length && event.seq - readable[i + 1].seq > 1,
  );
  expect(crossing).toBeGreaterThanOrEqual(0);
  const upper = readable[crossing];
  const lower = readable[crossing + 1];
  await openLedger(page, tenant, `?seq=${upper.seq}`);
  await expect(page.getByTestId("ledger-fact-seq")).toHaveText(
    String(upper.seq),
  );
  await page.getByTestId("ledger-detail-prev").click();
  await expect.poll(() => seqOfUrl(page)).toBe(String(lower.seq));
  await expect(page.getByTestId("ledger-fact-seq")).toHaveText(
    String(lower.seq),
  );
  await page.getByTestId("ledger-detail-next").click();
  await expect.poll(() => seqOfUrl(page)).toBe(String(upper.seq));

  // A hidden event opened by `?seq=` is unreadable.
  await page.goto(`${ledgerPath(tenant)}?seq=${hidden[0].seq}`);
  await expect(page.getByTestId("ledger-detail-unreadable")).toBeVisible();
});

test("a failed read shows a retry, a slow read shows the loading states", async ({
  page,
  context,
  seed,
}) => {
  test.setTimeout(60_000);
  await page.setViewportSize({ width: 1280, height: 800 });
  const tenant = await seed.ingestedTenant("ctxobs", {
    transform: shiftFixtureToNow,
  });
  await seed.signIn(context, tenant);
  await readChain(page, tenant);
  const events = /\/ledger\/events(\?|$)/;

  // UI-T3-29: page error, Retry reloads.
  await page.route(events, (route) =>
    route.fulfill({ status: 500, body: "{}" }),
  );
  await page.goto(ledgerPath(tenant));
  await expect(page.getByTestId("ledger-page-error")).toBeVisible();
  await expect(page.getByRole("alert").first()).toBeVisible();
  await page.unroute(events);
  await page.getByTestId("ledger-page-retry").click();
  await expect(page.getByTestId("ledger-row").first()).toBeVisible();
  await expect(page.getByTestId("ledger-page-error")).toHaveCount(0);

  // UI-T3-15: a page change shows skeleton rows and the loading bar, the buttons stay.
  await page.route(events, async (route) => {
    await new Promise((resolve) => setTimeout(resolve, 2500));
    await route.continue();
  });
  await page.getByTestId("ledger-page-older").click();
  await expect(page.getByTestId("ledger-table-loading")).toBeVisible();
  await expect(page.getByTestId("loading-bar")).toBeVisible();
  await expect(page.getByTestId("ledger-page-older")).toBeVisible();
  await expect(page.getByTestId("ledger-table-loading")).toHaveCount(0);
  await expect(page.getByTestId("ledger-row").first()).toBeVisible();
  await page.unroute(events);
});

test("opening an event shows the detail skeleton, a failed read shows its error", async ({
  page,
  context,
  seed,
}) => {
  test.setTimeout(90_000);
  await page.setViewportSize({ width: 1280, height: 800 });
  const tenant = await seed.ingestedTenant("ctxobs_sql", {
    transform: shiftFixtureToNow,
  });
  await seed.signIn(context, tenant);
  const { events: chain } = await readChain(page, tenant);
  const target = chain[2];
  const detailRead = /\/ledger\/events\/\d+$/;
  await openLedger(page, tenant);

  // UI-T3-24: the panel keeps its title with the seq at once and its body is a skeleton until the event arrives.
  await page.route(detailRead, async (route) => {
    await new Promise((resolve) => setTimeout(resolve, 2500));
    await route.continue();
  });
  await row(page, target.seq).click();
  await expect(page.getByTestId("ledger-detail-loading")).toHaveAttribute(
    "aria-busy",
    "true",
  );
  await expect(page.getByTestId("ledger-detail")).toContainText(
    String(target.seq),
  );
  await expect(page.getByTestId("loading-bar")).toBeVisible();
  await expect(page.getByTestId("ledger-detail-loading")).toHaveCount(0);
  await expect(page.getByTestId("ledger-fact-seq")).toHaveText(
    String(target.seq),
  );
  await page.unroute(detailRead);

  // Decision 14: a failed detail read shows its own error.
  await page.route(detailRead, (route) =>
    route.fulfill({ status: 500, body: "{}" }),
  );
  await page.goto(`${ledgerPath(tenant)}?seq=${chain[3].seq}`);
  await expect(page.getByTestId("ledger-detail-error")).toBeVisible({
    timeout: 10_000,
  });
  await page.unroute(detailRead);
});

test("an empty environment shows the empty state and no table", async ({
  page,
  context,
  seed,
}) => {
  await page.setViewportSize({ width: 1280, height: 800 });
  const tenant = await seed.emptyTenant("ledger-empty");
  await seed.signIn(context, tenant);
  await page.goto(ledgerPath(tenant));
  await expect(page.getByTestId("ledger-empty")).toBeVisible();
  await expect(page.getByTestId("ledger-ends")).toContainText("none");
  await expect(page.getByTestId("ledger-ends")).toContainText(
    "No floor: nothing was removed",
  );
  await expect(page.getByTestId("ledger-table")).toHaveCount(0);
  await expect(page.getByTestId("ledger-verify-status")).toHaveCount(0);
  await expect(page.getByTestId("ledger-timeline")).toHaveCount(0);
  await expect(page.getByTestId("ledger-detail")).toBeHidden();
  expect(seqOfUrl(page)).toBeNull();
  await expect(
    page
      .getByRole("button", { name: "Set up an ingest key" })
      .or(page.getByRole("link", { name: "Set up an ingest key" })),
  ).toBeVisible();
});

test("a retention set through the product keeps the page working", async ({
  page,
  context,
  seed,
  baseURL,
}) => {
  await page.setViewportSize({ width: 1280, height: 800 });
  const tenant = await seed.ingestedTenant("ctxobs_sql", {
    transform: shiftFixtureToNow,
  });
  await seed.signIn(context, tenant);
  const patched = await page.request.patch(
    `/api/v1/projects/${tenant.projectId}/environments/${tenant.environmentId}/settings`,
    { data: { ledgerRetentionDays: 30 }, headers: { origin: baseURL ?? "" } },
  );
  expect(patched.status()).toBe(200);
  const body = await getJson<LedgerPage>(page, `${apiPath(tenant)}/events`);
  expect(body.retentionFrom).not.toBeNull();
  await openLedger(page, tenant);
  // Everything is newer than the retention start: nothing was cut and the table is whole.
  expect(await rowSeqs(page)).toEqual(body.events.map((e) => e.seq));
  await expect(page.getByTestId("ledger-ends")).toContainText(
    `seq ${body.head.seq}`,
  );
});

test("the ledger works on a narrow viewport", async ({
  page,
  context,
  seed,
}) => {
  test.setTimeout(120_000);
  await page.setViewportSize({ width: 390, height: 844 });
  const tenant = await seed.ingestedTenant("ctxobs_sql", {
    transform: shiftFixtureToNow,
  });
  await seed.signIn(context, tenant);
  const { events: chain } = await readChain(page, tenant);
  await page.goto(ledgerPath(tenant));
  await expect(page.getByTestId("ledger-row").first()).toBeVisible();

  // UI-T3-11: below 768 px nothing opens until a tap.
  await expect(page.getByTestId("ledger-detail")).toBeHidden();
  expect(seqOfUrl(page)).toBeNull();
  // UI-T3-5: the Received column is hidden.
  await expect(
    page.getByRole("columnheader", { name: "Received" }),
  ).toBeHidden();
  await expect(page.getByTestId("ledger-hash-search")).toBeVisible();
  await noHorizontalOverflow(page);

  // UI-T3-30: a tap opens the detail as a sheet with Back instead of Close.
  const target = chain[1];
  await row(page, target.seq).click();
  await expect(page.getByTestId("ledger-detail")).toBeVisible();
  await expect.poll(() => seqOfUrl(page)).toBe(String(target.seq));
  await expect(page.getByTestId("ledger-fact-seq")).toHaveText(
    String(target.seq),
  );
  await expect(page.getByTestId("ledger-detail-back")).toBeVisible();
  await expect(page.getByTestId("ledger-detail-close")).toBeHidden();
  await expect.poll(() => documentFits(page)).toBe(true);
  // UI-T3-12: Back closes it and removes `?seq=`.
  await page.getByTestId("ledger-detail-back").click();
  await expect(page.getByTestId("ledger-detail")).toBeHidden();
  await expect.poll(() => seqOfUrl(page)).toBeNull();
});

/** The verification the public API returns (`listLedgerVerifications`): the part these tests read. */
interface Verification {
  id: string;
  status: "queued" | "running" | "succeeded" | "failed";
  result: {
    ok: boolean;
    checked: number;
    upTo: number;
    error: { seq: number; reason: string } | null;
  } | null;
}

/**
 * Holds an ACCESS EXCLUSIVE lock on the ledger table, as the superuser, until the returned function runs: a
 * verification started meanwhile stays running (phase 1) because its step waits on the lock, so the states of an
 * active run can be read. The suite runs one worker, so nothing else reads the ledger meanwhile; open the page before
 * taking it (the table of the page reads the ledger too) and always release it.
 */
async function holdLedger(admin: postgres.Sql): Promise<() => Promise<void>> {
  let release!: () => void;
  const held = new Promise<void>((resolve) => (release = resolve));
  let locked!: () => void;
  const ready = new Promise<void>((resolve) => (locked = resolve));
  const transaction = admin.begin(async (sql) => {
    await sql`lock table evidence_event in access exclusive mode`;
    locked();
    await held;
  });
  await Promise.race([ready, transaction]);
  return async () => {
    release();
    await transaction;
  };
}

/** Signs in a member of `tenant` with `role` in `context` (a fresh user). */
async function signInAs(
  context: BrowserContext,
  admin: postgres.Sql,
  tenant: Tenant,
  role: "member" | "viewer" | "admin",
  baseURL: string,
) {
  const cookie = await seedSession(
    admin,
    tenant,
    process.env[E2E_ENV.authSecret] ?? "",
    role,
  );
  const [name = "", value = ""] = cookie.split(/=(.*)/s);
  await context.addCookies([{ name, value, url: baseURL }]);
}

const verifyStatus = (page: Page) => page.getByTestId("ledger-verify-status");
const verifyButton = (page: Page) => page.getByTestId("ledger-verify");

const latestVerification = async (page: Page, tenant: Tenant) => {
  const body = await getJson<{ verifications: Verification[] }>(
    page,
    `${apiPath(tenant)}/verifications`,
  );
  return body.verifications[0];
};

test("an owner verifies the chain from the Ledger page: status row with progress, success toast, last result", async ({
  page,
  context,
  seed,
  admin,
}) => {
  test.setTimeout(120_000);
  await page.setViewportSize({ width: 1280, height: 800 });
  const tenant = await seed.ingestedTenant("ctxobs", {
    transform: shiftFixtureToNow,
  });
  await seed.signIn(context, tenant);
  const { head } = await getJson<LedgerPage>(
    page,
    `${apiPath(tenant)}/events?limit=1`,
  );
  await openLedger(page, tenant);

  // UI-T5-1, UI-T5-4: idle for an owner: the button and "No verification yet".
  await expect(verifyStatus(page)).toHaveAttribute("data-phase", "idle");
  await expect(page.getByTestId("ledger-verify-last")).toHaveAttribute(
    "data-result",
    "none",
  );
  await expect(verifyStatus(page)).toContainText("No verification yet");
  await expect(verifyButton(page)).toBeEnabled();
  await expect(verifyButton(page)).toContainText("Verify chain");

  const release = await holdLedger(admin);
  try {
    // UI-T5-2: pressing it shows the active state at once and disables the button.
    await verifyButton(page).click();
    await expect(verifyStatus(page)).toHaveAttribute(
      "data-phase",
      /^(queued|running)$/,
    );
    await expect(verifyButton(page)).toContainText("Verifying…");
    await expect(verifyButton(page)).toBeDisabled();
    await expect(verifyStatus(page)).toContainText("Verifying…");

    // UI-T5-7: the run is in phase 1 of 3 (the lock holds its first step); the step line and the bar come from it.
    await expect(verifyStatus(page)).toHaveAttribute("data-phase", "running");
    await expect(page.getByTestId("ledger-verify-phase")).toContainText(
      "Step 1 of 3 · Reading the floor and the head",
    );
    const bar = page.getByTestId("ledger-verify-progress");
    await expect(bar).toHaveAttribute("data-phase-index", "1");
    await expect(bar).toHaveAttribute("data-phase-count", "3");
    await expect(
      page.getByRole("progressbar", {
        name: "Verify chain progress of the current step",
      }),
    ).toBeVisible();
    await expect(page.getByTestId("ledger-verify-message")).toContainText(
      "It continues if you leave this page.",
    );
    // The same run, as the API says: one verification, running, not over.
    const active = await latestVerification(page, tenant);
    expect(active?.status).toBe("running");
    expect(active?.result).toBeNull();
    // UI-T5-3: pressing again while it is active is not possible (disabled), and no second run exists.
    expect(
      (
        await getJson<{ verifications: Verification[] }>(
          page,
          `${apiPath(tenant)}/verifications`,
        )
      ).verifications,
    ).toHaveLength(1);
  } finally {
    await release();
  }

  // UI-T5-18: the success toast, then the idle row with the intact result.
  const toast = page.getByTestId("ledger-verify-toast-ok");
  await expect(toast).toBeVisible({ timeout: 30_000 });
  const shownAt = Date.now();
  await expect(toast).toContainText(`Chain verified up to event ${head.seq}`);
  await expect(page.getByTestId("ledger-verify-toast-close")).toBeVisible();
  await expect(verifyStatus(page)).toHaveAttribute("data-phase", "idle");
  const last = page.getByTestId("ledger-verify-last");
  await expect(last).toHaveAttribute("data-result", "ok");
  await expect(last).toContainText(`intact up to #${head.seq}`);
  await expect(verifyButton(page)).toBeEnabled();
  const done = await latestVerification(page, tenant);
  expect(done?.status).toBe("succeeded");
  expect(done?.result?.ok).toBe(true);
  expect(done?.result?.upTo).toBe(head.seq);

  // It closes by itself after 6 s (decision 2): not before about 5 s, and gone by 10 s.
  await expect(toast).toBeHidden({ timeout: 10_000 });
  const lived = Date.now() - shownAt;
  expect(lived).toBeGreaterThanOrEqual(5_000);
  expect(lived).toBeLessThanOrEqual(10_000);
  await expect(last).toContainText(`intact up to #${head.seq}`);
});

test("a member sees a running verification read-only: the status row and no button, limit line or toast", async ({
  page,
  context,
  seed,
  admin,
  playwright,
  baseURL,
}) => {
  test.setTimeout(120_000);
  await page.setViewportSize({ width: 1280, height: 800 });
  const tenant = await seed.ingestedTenant("ctxobs", {
    transform: shiftFixtureToNow,
  });
  await signInAs(context, admin, tenant, "member", baseURL ?? "");
  const { head } = await getJson<LedgerPage>(
    page,
    `${apiPath(tenant)}/events?limit=1`,
  );
  await openLedger(page, tenant);

  // UI-T5-1, UI-T5-16: the member sees the row ("No verification yet") and no button.
  await expect(verifyStatus(page)).toHaveAttribute("data-phase", "idle");
  await expect(verifyStatus(page)).toContainText("No verification yet");
  await expect(verifyButton(page)).toHaveCount(0);

  // An owner starts a verification (through the API) while the ledger is held, so it stays running.
  const owner = await playwright.request.newContext({
    baseURL: baseURL ?? "",
    extraHTTPHeaders: {
      cookie: await seedSession(
        admin,
        tenant,
        process.env[E2E_ENV.authSecret] ?? "",
        "owner",
      ),
      origin: baseURL ?? "",
    },
  });
  const release = await holdLedger(admin);
  try {
    const started = await owner.post(`${apiPath(tenant)}/verifications`);
    expect(started.status()).toBe(202);
    // An idle page does not poll: the member sees the run on coming back to the page (client-side navigation).
    await page.getByTestId("nav-traces").click();
    await expect(page).toHaveURL(/\/traces/);
    await page.getByRole("link", { name: "Ledger", exact: true }).click();
    await expect(verifyStatus(page)).toHaveAttribute("data-phase", "running", {
      timeout: 30_000,
    });
    await expect(page.getByTestId("ledger-verify-phase")).toContainText(
      "Step 1 of 3 · Reading the floor and the head",
    );
    await expect(page.getByTestId("ledger-verify-progress")).toHaveAttribute(
      "data-phase-count",
      "3",
    );
    await expect(verifyButton(page)).toHaveCount(0);
    await expect(page.getByTestId("ledger-verify-limit")).toHaveCount(0);
  } finally {
    await release();
  }

  // The run ends: the row turns to the last result and the member gets no toast, here or later.
  await expect(verifyStatus(page)).toHaveAttribute("data-phase", "idle", {
    timeout: 30_000,
  });
  await expect(page.getByTestId("ledger-verify-last")).toContainText(
    `intact up to #${head.seq}`,
  );
  await page.waitForTimeout(1_500);
  await expect(page.getByTestId("ledger-verify-toast-ok")).toHaveCount(0);
  await expect(page.getByTestId("ledger-verify-toast-failure")).toHaveCount(0);
  await expect(verifyButton(page)).toHaveCount(0);
  await expect(page.getByTestId("ledger-verify-limit")).toHaveCount(0);
  await owner.dispose();
});

test("a failed verification shows a persistent toast on any page that opens the breaking event", async ({
  page,
  context,
  seed,
  admin,
}) => {
  test.setTimeout(120_000);
  await page.setViewportSize({ width: 1280, height: 800 });
  const tenant = await seed.ingestedTenant("ctxobs", {
    transform: shiftFixtureToNow,
  });
  await seed.signIn(context, tenant);
  // No product surface can change a stored event (the ledger is append-only). As the integration suite does, the
  // test edits the payload of one span event as the superuser with the triggers off: its hash no longer matches.
  const [target] = await admin<{ seq: number }[]>`
    select seq::int as seq from evidence_event
    where environment_id = ${tenant.environmentId} and kind = 'span' order by seq limit 1 offset 3`;
  if (target === undefined) throw new Error("no span event to edit");
  await admin.begin(async (sql) => {
    await sql`set local session_replication_role = replica`;
    await sql`update evidence_event set payload = jsonb_set(payload, '{span,name}', '"edited"')
      where environment_id = ${tenant.environmentId} and seq = ${target.seq}`;
  });
  await openLedger(page, tenant);

  const release = await holdLedger(admin);
  try {
    await verifyButton(page).click();
    await expect(verifyStatus(page)).toHaveAttribute("data-phase", "running");
    // UI-T5-17, UI-T5-20: away from the Ledger page (client-side navigation) there is no indicator; the toast
    // still comes there.
    await page.getByTestId("nav-traces").click();
    await expect(page).toHaveURL(/\/traces/);
    await expect(verifyStatus(page)).toHaveCount(0);
  } finally {
    await release();
  }

  // UI-T5-19: the failure toast names the event and the reason, and stays until it is closed.
  const toast = page.getByTestId("ledger-verify-toast-failure");
  await expect(toast).toBeVisible({ timeout: 30_000 });
  await expect(toast).toContainText(
    `The chain fails at event ${target.seq}: hash mismatch`,
  );
  await expect(page.getByTestId("ledger-verify-toast-close")).toBeVisible();
  await expect(page.getByTestId("ledger-verify-toast-ok")).toHaveCount(0);
  await page.waitForTimeout(8_000);
  await expect(toast).toBeVisible();
  const failed = await latestVerification(page, tenant);
  expect(failed?.status).toBe("succeeded");
  expect(failed?.result?.ok).toBe(false);
  expect(failed?.result?.error).toEqual({
    seq: target.seq,
    reason: "hash mismatch",
  });

  // UI-T5-21: "View event" closes the toast and opens the breaking event on the Ledger page.
  await page.getByTestId("ledger-verify-toast-view-event").click();
  await expect(toast).toHaveCount(0);
  await expect(page).toHaveURL(new RegExp(`/ledger\\?(.*&)?seq=${target.seq}`));
  await expect(page.getByTestId("ledger-detail")).toBeVisible();
  await expect(page.getByTestId("ledger-fact-seq")).toHaveText(
    String(target.seq),
  );
  await expect(page.getByTestId("ledger-verify-badge-break")).toContainText(
    "Chain breaks here",
  );
  // The table row of the breaking event carries the red dot.
  await expect(row(page, target.seq).getByTestId("ledger-dot")).toHaveAttribute(
    "data-broken",
    "true",
  );

  // UI-T5-4, UI-T5-5: the idle row keeps the failed result and opens the same event.
  const last = page.getByTestId("ledger-verify-last");
  await expect(verifyStatus(page)).toHaveAttribute("data-phase", "idle");
  await expect(last).toHaveAttribute("data-result", "failed");
  await expect(last).toContainText(
    `failed at event #${target.seq}: hash mismatch`,
  );
  await expect(page.getByTestId("ledger-verify-view-event")).toBeVisible();
});

test("after a full page load of another page the final toast still shows when the run ends", async ({
  page,
  context,
  seed,
  admin,
}) => {
  test.setTimeout(120_000);
  await page.setViewportSize({ width: 1280, height: 800 });
  const tenant = await seed.ingestedTenant("ctxobs", {
    transform: shiftFixtureToNow,
  });
  await seed.signIn(context, tenant);
  const { head } = await getJson<LedgerPage>(
    page,
    `${apiPath(tenant)}/events?limit=1`,
  );
  await openLedger(page, tenant);

  const release = await holdLedger(admin);
  try {
    await verifyButton(page).click();
    await expect(verifyStatus(page)).toHaveAttribute("data-phase", "running");
    // UI-T5-20 and the owner decision after the T5 review: a full load (not a client-side navigation) of another
    // page of the environment follows the active run.
    await page.goto(
      `/projects/${tenant.projectId}/environments/${tenant.environmentId}`,
    );
    await expect(page.getByTestId("nav-traces")).toBeVisible();
    await expect(verifyStatus(page)).toHaveCount(0);
  } finally {
    await release();
  }

  await expect(page.getByTestId("ledger-verify-toast-ok")).toContainText(
    `Chain verified up to event ${head.seq}`,
    { timeout: 30_000 },
  );
});
