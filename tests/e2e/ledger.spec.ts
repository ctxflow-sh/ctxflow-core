import type { BrowserContext, Page, Request } from "@playwright/test";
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

  // The sidebar entry sits after Traces and leads to the page.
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

  // On a wide viewport the head opens and `?seq=` is written.
  await expect(page.getByTestId("ledger-row").first()).toBeVisible();
  await expect(page.getByTestId("ledger-detail")).toBeVisible();
  await expect.poll(() => seqOfUrl(page)).toBe(String(head.seq));

  // Ends line with the head and no floor.
  const ends = page.getByTestId("ledger-ends");
  await expect(ends).toContainText(`seq ${head.seq}`);
  await expect(ends).toContainText(first8(head.hash!));
  await expect(page.getByTestId("ledger-floor")).toContainText(
    "No floor: this environment keeps every event",
  );
  await expect(page.getByTestId("ledger-retention-note")).toHaveCount(0);

  // One row per event of the page, newest first, hash <- previous hash.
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
  // Only the open row is current; the head carries the Head badge.
  await expect(
    page.locator('[data-testid="ledger-row"][aria-current="true"]'),
  ).toHaveCount(1);
  await expect(row(page, head.seq)).toHaveAttribute("aria-current", "true");
  const headDetail = await getEvent(page, tenant, head.seq);
  const detail = page.getByTestId("ledger-detail");
  await expect(detail).toHaveAttribute("aria-label", "Ledger event detail");
  await expect(detail).toContainText("Head");
  // The head has no next hash and no next link.
  await expect(page.getByTestId("ledger-fact-next-hash")).toHaveText("—");
  await expect(page.getByTestId("ledger-detail-next")).toHaveCount(0);
  await expect(detail).toContainText(
    "None: this event is the head of the chain.",
  );
  await expect(page.getByTestId("ledger-fact-hash")).toContainText(
    headDetail.hash,
  );

  // A click opens that row, updates the URL and adds no history entry.
  const historyBefore = await page.evaluate(() => history.length);
  const target = firstPage[3];
  await row(page, target.seq).click();
  await expect.poll(() => seqOfUrl(page)).toBe(String(target.seq));
  await expect(row(page, target.seq)).toHaveAttribute("aria-current", "true");
  await expect(
    page.locator('[data-testid="ledger-row"][aria-current="true"]'),
  ).toHaveCount(1);
  expect(await page.evaluate(() => history.length)).toBe(historyBefore);

  // A span event with every fact, links and the payload.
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

  // Every copy button copies the raw value; the link copies origin, path and `?seq=`.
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

  // A resource or a scope event shows no trace, span, resource or scope hash.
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
    // No link to Traces.
    await expect(page.getByTestId("ledger-open-span")).toHaveCount(0);
  }

  // Neighbours of an inner event.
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

  // "Open" in the ends line opens the head.
  await page.getByTestId("ledger-head-open").click();
  await expect.poll(() => seqOfUrl(page)).toBe(String(head.seq));
  // Opening an event moves the table to it: wait for that read before paging.
  await expect(row(page, head.seq)).toHaveAttribute("aria-current", "true");
  await expect(page.getByTestId("ledger-table-loading")).toHaveCount(0);

  // Older and Newer follow the cursors of the API; the last page has Older disabled.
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
  // No retention here, so no end note; the first event of the chain has no previous hash.
  await expect(page.getByTestId("ledger-retention-note")).toHaveCount(0);
  const oldest = chain.at(-1)!;
  expect(oldest.prevHash).toBeNull();
  await expect(row(page, oldest.seq)).toContainText("none");
  await row(page, oldest.seq).click();
  await expect(page.getByTestId("ledger-first-event")).toBeVisible();
  // Opening an event moves the table to it: wait for that read before paging back.
  await expect(row(page, oldest.seq)).toHaveAttribute("aria-current", "true");
  await expect(page.getByTestId("ledger-table-loading")).toHaveCount(0);
  await expect(page.getByTestId("ledger-page-newer")).toBeEnabled();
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

  // `?seq=` opens the event and the table shows a page that holds its row.
  await openLedger(page, tenant, `?seq=${chosen.seq}`);
  await expect(page.getByTestId("ledger-fact-seq")).toHaveText(
    String(chosen.seq),
  );
  await expect(row(page, chosen.seq)).toHaveAttribute("aria-current", "true");

  // Keyboard open (Enter, Space) and Esc returns the focus to the open row.
  const other = chain[chain.findIndex((e) => e.seq === chosen.seq) + 2];
  await row(page, other.seq).focus();
  await page.keyboard.press("Enter");
  await expect.poll(() => seqOfUrl(page)).toBe(String(other.seq));
  const another = chain[chain.findIndex((e) => e.seq === chosen.seq) + 1];
  await row(page, another.seq).focus();
  await page.keyboard.press("Space");
  await expect.poll(() => seqOfUrl(page)).toBe(String(another.seq));

  // Esc closes the detail, removes `?seq=` and focuses the row that was open.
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

  // A valid hash (typed in upper case, with spaces) opens its event and clears the field.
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

  // Malformed, no request, message, aria-invalid and focus kept.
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

  // Not found; the value and the focus stay.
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

  // Esc clears the field and the message, and the detail stays open.
  await search.press("Escape");
  await expect(search).toHaveValue("");
  await expect(message).toHaveCount(0);
  await expect(page.getByTestId("ledger-detail")).toBeVisible();

  // While the lookup runs, the message and the shared loading bar show.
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
  // Hidden events are not rows (the page still fills) and carry no marker of their own.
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

  // Page error, Retry reloads.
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

  // A page change shows skeleton rows and the loading bar, the buttons stay.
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

  // The panel keeps its title with the seq at once and its body is a skeleton until the event arrives.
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

  // Below 768 px nothing opens until a tap.
  await expect(page.getByTestId("ledger-detail")).toBeHidden();
  expect(seqOfUrl(page)).toBeNull();
  // The Received column is hidden.
  await expect(
    page.getByRole("columnheader", { name: "Received" }),
  ).toBeHidden();
  await expect(page.getByTestId("ledger-hash-search")).toBeVisible();
  await noHorizontalOverflow(page);

  // A tap opens the detail as a sheet with Back instead of Close.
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
  // Back closes it and removes `?seq=`.
  await page.getByTestId("ledger-detail-back").click();
  await expect(page.getByTestId("ledger-detail")).toBeHidden();
  await expect.poll(() => seqOfUrl(page)).toBeNull();
});

// ---------------------------------------------------------------------------
// T4: the timeline card (overview, brush, zoom, lanes, marks, thread).
// ---------------------------------------------------------------------------

/** The part of a ledger event the timeline tests need on top of {@link LedgerSummary}. */
interface TimedEvent extends LedgerSummary {
  receivedAt: string;
}

interface Window {
  from: number;
  to: number;
}

/** The ledger chain with receive times, newest first, read through the public API. */
async function readTimed(page: Page, tenant: Tenant): Promise<TimedEvent[]> {
  const events: TimedEvent[] = [];
  let cursor: string | null = null;
  do {
    const query: string =
      cursor === null ? "" : `&cursor=${encodeURIComponent(cursor)}`;
    const body = await getJson<LedgerPage & { events: TimedEvent[] }>(
      page,
      `${apiPath(tenant)}/events?limit=100${query}`,
    );
    events.push(...body.events);
    cursor = body.olderCursor;
  } while (cursor !== null);
  return events;
}

const lanesOf = (page: Page) => page.getByTestId("ledger-lanes");
const timelineOf = (page: Page) => page.getByTestId("ledger-timeline");

/** The window of the lanes, from `data-from` and `data-to`. */
async function windowOf(page: Page): Promise<Window> {
  const lanes = lanesOf(page);
  const from = await lanes.getAttribute("data-from");
  const to = await lanes.getAttribute("data-to");
  if (from === null || to === null) throw new Error("window not exposed");
  return { from: Date.parse(from), to: Date.parse(to) };
}

const spanOf = (w: Window) => w.to - w.from;

/** Waits until the window differs from `before` (the lanes refetch after every change). */
async function windowChangedFrom(page: Page, before: Window) {
  await expect
    .poll(async () => {
      const now = await windowOf(page);
      return now.from !== before.from || now.to !== before.to;
    })
    .toBe(true);
  return windowOf(page);
}

/** Opens the ledger and waits for the timeline to settle (no busy state, overview drawn). */
async function openTimeline(page: Page, tenant: Tenant, query = "") {
  await openLedger(page, tenant, query);
  await expect(timelineOf(page)).toBeVisible();
  await expect(timelineOf(page)).not.toHaveAttribute("aria-busy", "true");
  await expect(lanesOf(page)).not.toHaveAttribute("aria-busy", "true");
  await expect(page.getByTestId("ledger-overview-bar").first()).toBeVisible();
}

const marks = (page: Page) => page.getByTestId("ledger-mark");
const mark = (page: Page, seq: number) =>
  page.locator(`[data-testid="ledger-mark"][data-seq="${seq}"]`);

/** Zooms to the open event and out until every event of the chain is drawn as its own mark. */
async function zoomUntilEveryMark(page: Page, expected: number) {
  await page.getByTestId("ledger-zoom-event").click();
  for (let i = 0; i < 10; i += 1) {
    await expect(lanesOf(page)).not.toHaveAttribute("aria-busy", "true");
    if ((await marks(page).count()) === expected) return;
    const scale = await page.getByTestId("ledger-scale").textContent();
    await page.getByTestId("ledger-zoom-out").click();
    await expect(page.getByTestId("ledger-scale")).not.toHaveText(scale!);
  }
  await expect(marks(page)).toHaveCount(expected);
}

/** Narrows the window to seconds at the start of the range, where the events of a fresh ingest are. */
async function windowOfSeconds(page: Page): Promise<Window> {
  await page.getByTestId("ledger-zoom-all").click();
  await page.getByTestId("ledger-zoom-in").click();
  await page.getByTestId("ledger-brush").focus();
  for (let i = 0; i < 8; i += 1) await page.keyboard.press("ArrowLeft");
  await expect(lanesOf(page)).not.toHaveAttribute("aria-busy", "true");
  await expect(marks(page).first()).toBeVisible();
  return windowOf(page);
}

/** Drags from (x, y) 120 px to the left, as a pointer does. */
async function dragLeft(page: Page, x: number, y: number) {
  await page.mouse.move(x, y);
  await page.mouse.down();
  await page.mouse.move(x - 120, y, { steps: 10 });
  await page.mouse.up();
}

const TOLERANCE_MS = 5;

test("the overview, the brush and the zoom bar show and move the window of the timeline", async ({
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
  const chain = await readTimed(page, tenant);
  const oldest = Date.parse(chain.at(-1)!.receivedAt);
  await openTimeline(page, tenant);

  // The card is labelled.
  await expect(timelineOf(page)).toHaveAttribute(
    "aria-label",
    "Ledger timeline",
  );

  // One bar per bucket, the total is the sum of the counts and the chain size.
  const bars = page.getByTestId("ledger-overview-bar");
  const barCount = await bars.count();
  expect(barCount).toBeGreaterThan(0);
  expect(barCount).toBeLessThanOrEqual(500);
  const counts = (
    await bars.evaluateAll((els) =>
      els.map((e) => e.getAttribute("data-events")),
    )
  ).map(Number);
  const sum = counts.reduce((a, b) => a + b, 0);
  expect(sum).toBe(chain.length);
  expect(counts.some((c) => c === 0)).toBe(true);
  expect(counts.some((c) => c > 0)).toBe(true);
  await expect(page.getByTestId("ledger-overview")).toContainText(
    "Whole chain",
  );
  await expect(page.getByTestId("ledger-overview-total")).toContainText(
    `${chain.length.toLocaleString("en-US")} events`,
  );
  await expect(page.getByTestId("ledger-overview-skeleton")).toHaveCount(0);
  // No retention, no failed verification: no note and no break line.
  await expect(page.getByTestId("ledger-overview-note")).toHaveCount(0);
  await expect(page.getByTestId("ledger-overview-break")).toHaveCount(0);

  // The range starts at the oldest readable event and ends a minute after now.
  const full = await windowOf(page);
  expect(Math.abs(full.from - oldest)).toBeLessThanOrEqual(TOLERANCE_MS);
  expect(full.to).toBeGreaterThan(full.from);
  expect(full.to).toBeLessThanOrEqual(Date.now() + 120_000);

  // The brush is a slider with its label and a value text.
  const brush = page.getByTestId("ledger-brush");
  await expect(brush).toHaveAttribute("role", "slider");
  await expect(brush).toHaveAttribute("tabindex", "0");
  await expect(brush).toHaveAttribute(
    "aria-label",
    "Visible range of the chain",
  );
  await expect(brush).toHaveAttribute("aria-valuetext", /^.+ to .+$/);
  await expect(
    page.getByRole("slider", { name: "Visible range of the chain" }),
  ).toHaveCount(1);
  await expect(page.getByTestId("ledger-brush-handle-left")).toBeVisible();
  await expect(page.getByTestId("ledger-brush-handle-right")).toBeVisible();

  // The zoom group, "Zoom to event" while an event is open, "−" disabled at the full range.
  const zoomGroup = page.getByRole("group", { name: "Zoom" });
  await expect(zoomGroup).toBeVisible();
  await expect(
    page.getByRole("button", { name: "Zoom in", exact: true }),
  ).toBeEnabled();
  await expect(
    page.getByRole("button", { name: "Zoom out", exact: true }),
  ).toBeDisabled();
  await expect(page.getByTestId("ledger-zoom-out")).toBeDisabled();
  await expect(page.getByTestId("ledger-zoom-all")).toHaveText(/Whole chain/);
  await expect(page.getByTestId("ledger-zoom-event")).toBeVisible();

  // Range and scale labels in their formats.
  await expect(page.getByTestId("ledger-range")).toHaveText(
    /^\d{1,2} [A-Z][a-z]{2}, \d{2}:\d{2}:\d{2}(\.\d{3})? to \d{2}:\d{2}:\d{2}(\.\d{3})? \S+$/,
  );
  await expect(page.getByTestId("ledger-scale")).toHaveText(
    /^.+ per mark, .+ shown$/,
  );
  // The ruler has ticks (grid line per tick) in the lanes region.
  await expect(lanesOf(page)).toHaveAttribute(
    "aria-label",
    "Event lanes and chain. Left and right arrows open the previous or next event; plus and minus zoom; drag to move in time.",
  );

  // "+" narrows the window and changes the scale label, "−" widens it again.
  const rangeBefore = await page.getByTestId("ledger-range").textContent();
  await page.getByTestId("ledger-zoom-in").click();
  const zoomed = await windowChangedFrom(page, full);
  expect(spanOf(zoomed)).toBeLessThan(spanOf(full));
  expect(zoomed.from).toBeGreaterThanOrEqual(full.from - TOLERANCE_MS);
  expect(zoomed.to).toBeLessThanOrEqual(full.to + TOLERANCE_MS);
  await expect(page.getByTestId("ledger-range")).not.toHaveText(rangeBefore!);
  await page.getByTestId("ledger-zoom-in").click();
  const zoomed2 = await windowChangedFrom(page, zoomed);
  expect(spanOf(zoomed2)).toBeLessThan(spanOf(zoomed));
  await page.getByTestId("ledger-zoom-out").click();
  const widened = await windowChangedFrom(page, zoomed2);
  expect(spanOf(widened)).toBeGreaterThan(spanOf(zoomed2));
  await page.getByTestId("ledger-zoom-in").click();
  const narrow = await windowChangedFrom(page, widened);

  // Right and Left pan the brush by 25 % of the span, keeping the span.
  await brush.focus();
  const k0 = await windowOf(page);
  await page.keyboard.press("ArrowRight");
  const k1 = await windowChangedFrom(page, k0);
  expect(Math.abs(spanOf(k1) - spanOf(k0))).toBeLessThanOrEqual(TOLERANCE_MS);
  expect(Math.abs(k1.from - k0.from - spanOf(k0) * 0.25)).toBeLessThanOrEqual(
    TOLERANCE_MS,
  );
  await expect(brush).toBeFocused();
  await page.keyboard.press("ArrowLeft");
  const k2 = await windowChangedFrom(page, k1);
  expect(Math.abs(k2.from - k0.from)).toBeLessThanOrEqual(TOLERANCE_MS);
  // The window never leaves the data range.
  for (let i = 0; i < 12; i += 1) await page.keyboard.press("ArrowLeft");
  await expect
    .poll(async () => Math.abs((await windowOf(page)).from - oldest))
    .toBeLessThanOrEqual(TOLERANCE_MS);
  const atStart = await windowOf(page);
  expect(Math.abs(spanOf(atStart) - spanOf(narrow))).toBeLessThanOrEqual(
    TOLERANCE_MS,
  );
  for (let i = 0; i < 24; i += 1) await page.keyboard.press("ArrowRight");
  await expect
    .poll(async () => Math.abs((await windowOf(page)).to - full.to))
    .toBeLessThanOrEqual(5_000);
  const atEnd = await windowOf(page);
  expect(atEnd.to).toBeLessThanOrEqual(full.to + 5_000);
  expect(Math.abs(spanOf(atEnd) - spanOf(narrow))).toBeLessThanOrEqual(
    TOLERANCE_MS,
  );

  // Dragging the brush body pans and keeps the span.
  const body = (await brush.boundingBox())!;
  const track = (await page.getByTestId("ledger-overview").boundingBox())!;
  await page.mouse.move(body.x + body.width / 2, body.y + body.height / 2);
  await page.mouse.down();
  await page.mouse.move(
    body.x + body.width / 2 - 80,
    body.y + body.height / 2,
    {
      steps: 8,
    },
  );
  await page.mouse.up();
  const dragged = await windowChangedFrom(page, atEnd);
  expect(dragged.from).toBeLessThan(atEnd.from);
  expect(Math.abs(spanOf(dragged) - spanOf(atEnd))).toBeLessThanOrEqual(
    TOLERANCE_MS,
  );

  // Dragging a handle moves that end only.
  const right = (await page
    .getByTestId("ledger-brush-handle-right")
    .boundingBox())!;
  await page.mouse.move(right.x + right.width / 2, right.y + right.height / 2);
  await page.mouse.down();
  await page.mouse.move(
    right.x + right.width / 2 - 20,
    right.y + right.height / 2,
    {
      steps: 6,
    },
  );
  await page.mouse.up();
  const resized = await windowChangedFrom(page, dragged);
  expect(Math.abs(resized.from - dragged.from)).toBeLessThanOrEqual(
    TOLERANCE_MS,
  );
  expect(resized.to).toBeLessThan(dragged.to);

  // Pointer-down on the track outside the brush centres the window there, keeping its span.
  const firstBar = (await bars.first().boundingBox())!;
  await page.mouse.click(firstBar.x + 1, track.y + track.height / 2);
  const recentred = await windowChangedFrom(page, resized);
  expect(Math.abs(spanOf(recentred) - spanOf(resized))).toBeLessThanOrEqual(
    TOLERANCE_MS,
  );
  expect(recentred.from).toBeLessThan(resized.from);
  expect(recentred.from).toBeGreaterThanOrEqual(oldest - TOLERANCE_MS);

  // "Whole chain" resets the window to the full range.
  await page.getByTestId("ledger-zoom-all").click();
  const all = await windowChangedFrom(page, recentred);
  expect(Math.abs(all.from - full.from)).toBeLessThanOrEqual(TOLERANCE_MS);
  await expect(page.getByTestId("ledger-zoom-out")).toBeDisabled();

  // "Zoom to event" gives a window of one millisecond around the open event, at the deepest scale.
  await page.getByTestId("ledger-zoom-event").click();
  const onEvent = await windowChangedFrom(page, all);
  const head = Date.parse(chain[0].receivedAt);
  expect(onEvent.from).toBeLessThanOrEqual(head + 1);
  expect(onEvent.to).toBeGreaterThanOrEqual(head);
  expect(spanOf(onEvent)).toBeLessThanOrEqual(60_000);
  await expect(page.getByTestId("ledger-scale")).toContainText(
    "events of one millisecond spread by seq",
  );
  await expect(page.getByTestId("ledger-range")).toHaveText(
    /^(Inside )?\d{1,2} [A-Z][a-z]{2}, \d{2}:\d{2}:\d{2}\.\d{3}/,
  );
  // "+" is disabled at the minimum span.
  for (let i = 0; i < 6; i += 1) {
    if (await page.getByTestId("ledger-zoom-in").isDisabled()) break;
    await page.getByTestId("ledger-zoom-in").click();
    await expect(lanesOf(page)).not.toHaveAttribute("aria-busy", "true");
  }
  // "Zoom to event" exists only while an event is open.
  await page.getByTestId("ledger-detail-close").click();
  await expect.poll(() => seqOfUrl(page)).toBeNull();
  await expect(page.getByTestId("ledger-zoom-event")).toHaveCount(0);
  // At the deepest zoom "+" is disabled and the label reads "Inside ...".
  await expect(
    page.getByTestId("ledger-zoom-in"),
    `scale: ${await page.getByTestId("ledger-scale").textContent()}`,
  ).toBeDisabled();
  await expect(page.getByTestId("ledger-range")).toHaveText(/^Inside /);
});

test("the lanes draw every event as a mark, open it on click, pan on drag and follow the table", async ({
  page,
  context,
  seed,
}) => {
  test.setTimeout(240_000);
  page.setDefaultTimeout(15_000);
  await page.setViewportSize({ width: 1280, height: 800 });
  const tenant = await seed.ingestedTenant("ctxobs_sql", {
    transform: shiftFixtureToNow,
  });
  await seed.signIn(context, tenant);
  const chain = await readTimed(page, tenant);
  const head = chain[0];
  await openTimeline(page, tenant);

  // Three lanes in order, each with the number of events of its kind in view.
  const kinds = ["span", "resource", "scope"] as const;
  const lanesBox = await Promise.all(
    kinds.map((k) => page.getByTestId(`ledger-lane-${k}`).boundingBox()),
  );
  expect(lanesBox[0]!.y).toBeLessThan(lanesBox[1]!.y);
  expect(lanesBox[1]!.y).toBeLessThan(lanesBox[2]!.y);
  for (const kind of kinds) {
    await expect(page.getByTestId(`ledger-lane-${kind}`)).toHaveAttribute(
      "data-count",
      String(chain.filter((e) => e.kind === kind).length),
    );
  }

  // Same-kind events of one millisecond are one mark with a count; its label names the range.
  const resources = chain.filter((e) => e.kind === "resource");
  expect(resources.length).toBeGreaterThan(1);
  const resGroup = page.locator(
    '[data-testid="ledger-mark"][data-kind="resource"]',
  );
  await expect(resGroup).toHaveCount(1);
  await expect(resGroup).toHaveAttribute(
    "data-count",
    String(resources.length),
  );
  const resMax = Math.max(...resources.map((e) => e.seq));
  const resMin = Math.min(...resources.map((e) => e.seq));
  await expect(resGroup).toHaveAttribute(
    "aria-label",
    new RegExp(
      `^${resources.length} resource events received at \\d{2}:\\d{2}:\\d{2}\\.\\d{3}, seq ${resMin} to ${resMax}\\. Opens seq ${resMax}; zoom in to separate them\\.$`,
    ),
  );
  // A click opens the newest of the group, sets `?seq=` and the window does not move.
  const beforeClick = await windowOf(page);
  await resGroup.click();
  await expect.poll(() => seqOfUrl(page)).toBe(String(resMax));
  await expect(page.getByTestId("ledger-fact-seq")).toHaveText(String(resMax));
  await expect(page.getByTestId("ledger-detail")).toBeVisible();
  expect(await windowOf(page)).toEqual(beforeClick);
  await expect(resGroup).toHaveAttribute("data-open", "true");
  await expect(page.getByTestId("ledger-playhead")).toContainText(
    String(resMax),
  );
  // Opening from the lanes moves the table to a page that holds the event.
  await expect(row(page, resMax)).toHaveAttribute("aria-current", "true");

  // At the finest scale every event is its own mark, in the lane of its kind, with the thread.
  await page.getByTestId("ledger-head-open").click();
  await expect.poll(() => seqOfUrl(page)).toBe(String(head.seq));
  await zoomUntilEveryMark(page, chain.length);
  for (const event of chain) {
    const m = mark(page, event.seq);
    await expect(m).toHaveCount(1);
    await expect(m).toHaveAttribute("data-kind", event.kind);
    await expect(m).toHaveAttribute("data-redacted", "false");
    await expect(m).toHaveAttribute(
      "aria-label",
      new RegExp(
        `^${event.kind} event seq ${event.seq}, received \\d{2}:\\d{2}:\\d{2}\\.\\d{3}$`,
      ),
    );
  }
  // The thread joins each event to the next by seq; links of the open event are hot.
  const links = page.getByTestId("ledger-thread-link");
  expect(await links.count()).toBeGreaterThanOrEqual(chain.length - 1);
  // Zoom in once so the marks are apart, then take the one in the middle of the lanes.
  await page.getByTestId("ledger-zoom-in").click();
  await expect(lanesOf(page)).not.toHaveAttribute("aria-busy", "true");
  const visible = await marks(page).count();
  expect(visible).toBeGreaterThan(4);
  const targetMark = marks(page).nth(Math.floor(visible / 2));
  const target = { seq: Number(await targetMark.getAttribute("data-seq")) };
  const fixed = await windowOf(page);
  await targetMark.click();
  await expect.poll(() => seqOfUrl(page)).toBe(String(target.seq));
  await expect(targetMark).toHaveAttribute("data-open", "true");
  await expect(page.getByTestId("ledger-playhead")).toContainText(
    String(target.seq),
  );
  expect(await windowOf(page)).toEqual(fixed);
  await expect(row(page, target.seq)).toHaveAttribute("aria-current", "true");
  const hot = await page
    .locator('[data-testid="ledger-thread-link"][data-state="hot"]')
    .evaluateAll((els) =>
      els.map((e) => [
        e.getAttribute("data-older"),
        e.getAttribute("data-newer"),
      ]),
    );
  expect(hot.length).toBeGreaterThan(0);
  for (const [older, newer] of hot) {
    expect([older, newer]).toContain(String(target.seq));
  }
  await expect(
    page.locator('[data-testid="ledger-thread-link"][data-state="broken"]'),
  ).toHaveCount(0);

  // With the lanes focused Left/Right open the previous/next seq and the focus stays.
  await lanesOf(page).focus();
  await page.keyboard.press("ArrowLeft");
  await expect.poll(() => seqOfUrl(page)).toBe(String(target.seq - 1));
  await expect(page.getByTestId("ledger-fact-seq")).toHaveText(
    String(target.seq - 1),
  );
  await expect(lanesOf(page)).toBeFocused();
  await page.keyboard.press("ArrowRight");
  await page.keyboard.press("ArrowRight");
  await expect.poll(() => seqOfUrl(page)).toBe(String(target.seq + 1));
  await expect(lanesOf(page)).toBeFocused();
  const opened = String(target.seq + 1);

  // A window of seconds, at the start of the range where the events are, to see pans and zooms in the attributes.
  const secs = await windowOfSeconds(page);
  expect(spanOf(secs)).toBeGreaterThan(1_000);
  const lanesBounds = (await lanesOf(page).boundingBox())!;
  // A drag of more than 3 px over the lanes pans the window and opens nothing.
  await dragLeft(
    page,
    lanesBounds.x + 300,
    lanesBounds.y + lanesBounds.height - 10,
  );
  const panned = await windowChangedFrom(page, secs);
  expect(panned.from).toBeGreaterThan(secs.from);
  expect(Math.abs(spanOf(panned) - spanOf(secs))).toBeLessThanOrEqual(
    TOLERANCE_MS,
  );
  expect(seqOfUrl(page)).toBe(opened);

  await windowOfSeconds(page);

  // Shift+Arrow pans 10 % and opens nothing; "+" / "=" / "-" zoom; the focus stays.
  await lanesOf(page).focus();
  const s0 = await windowOf(page);
  await page.keyboard.press("Shift+ArrowRight");
  const s1 = await windowChangedFrom(page, s0);
  expect(Math.abs(spanOf(s1) - spanOf(s0))).toBeLessThanOrEqual(TOLERANCE_MS);
  expect(Math.abs(s1.from - s0.from - spanOf(s0) * 0.1)).toBeLessThanOrEqual(
    TOLERANCE_MS,
  );
  expect(seqOfUrl(page)).toBe(opened);
  await page.keyboard.press("+");
  const s2 = await windowChangedFrom(page, s1);
  expect(spanOf(s2)).toBeLessThan(spanOf(s1));
  await page.keyboard.press("-");
  const s3 = await windowChangedFrom(page, s2);
  expect(spanOf(s3)).toBeGreaterThan(spanOf(s2));
  await page.keyboard.press("=");
  const s4 = await windowChangedFrom(page, s3);
  expect(spanOf(s4)).toBeLessThan(spanOf(s3));
  await expect(lanesOf(page)).toBeFocused();

  // The vertical wheel zooms around the pointer and the page does not scroll.
  const box = (await lanesOf(page).boundingBox())!;
  await page.mouse.move(box.x + box.width / 2, box.y + box.height / 2);
  const scrollBefore = await page.evaluate(() => window.scrollY);
  const w0 = await windowOf(page);
  await page.mouse.wheel(0, -400);
  const w1 = await windowChangedFrom(page, w0);
  expect(spanOf(w1)).toBeLessThan(spanOf(w0));
  await page.mouse.wheel(0, 800);
  const w2 = await windowChangedFrom(page, w1);
  expect(spanOf(w2)).toBeGreaterThan(spanOf(w1));
  expect(await page.evaluate(() => window.scrollY)).toBe(scrollBefore);
  // The horizontal wheel pans.
  await page.mouse.wheel(300, 0);
  const w3 = await windowChangedFrom(page, w2);
  expect(Math.abs(spanOf(w3) - spanOf(w2))).toBeLessThanOrEqual(TOLERANCE_MS);

  // Opening an event from the table moves the window to it when it is outside.
  await page.getByTestId("ledger-zoom-all").click();
  await windowChangedFrom(page, w3);
  await page.getByTestId("ledger-zoom-in").click();
  await page.getByTestId("ledger-zoom-in").click();
  await expect(lanesOf(page)).not.toHaveAttribute("aria-busy", "true");
  const away = await windowOf(page);
  const wanted = chain[30];
  const receivedAt = Date.parse(wanted.receivedAt);
  expect(receivedAt < away.from || receivedAt > away.to).toBe(true);
  // The table lists only the events of the window, so its row is not there: the hash search opens the event.
  await expect(row(page, wanted.seq)).toHaveCount(0);
  const search = page.getByTestId("ledger-hash-search");
  await search.fill(wanted.hash);
  await search.press("Enter");
  await expect.poll(() => seqOfUrl(page)).toBe(String(wanted.seq));
  await expect
    .poll(async () => {
      const w = await windowOf(page);
      return w.from <= receivedAt && receivedAt <= w.to;
    })
    .toBe(true);
  // The window recentred first, then the table follows: the row of the event is there and current.
  await expect(row(page, wanted.seq)).toHaveAttribute("aria-current", "true");
  // The head link of the ends line does the same.
  await page.getByTestId("ledger-zoom-all").click();
  await page.getByTestId("ledger-zoom-in").click();
  await page.getByTestId("ledger-zoom-in").click();
  await expect(lanesOf(page)).not.toHaveAttribute("aria-busy", "true");
  await page.getByTestId("ledger-head-open").click();
  await expect.poll(() => seqOfUrl(page)).toBe(String(head.seq));
  const headTime = Date.parse(head.receivedAt);
  await expect
    .poll(async () => {
      const w = await windowOf(page);
      return w.from <= headTime && headTime <= w.to;
    })
    .toBe(true);
  await expect(row(page, head.seq)).toHaveAttribute("aria-current", "true");
});

test("a drag that starts on a mark pans the window and does not open the mark", async ({
  page,
  context,
  seed,
}) => {
  test.setTimeout(120_000);
  await page.setViewportSize({ width: 1280, height: 800 });
  const tenant = await seed.ingestedTenant("ctxobs_sql", {
    transform: shiftFixtureToNow,
  });
  await seed.signIn(context, tenant);
  await openTimeline(page, tenant);
  const open = seqOfUrl(page);
  const before = await windowOfSeconds(page);

  // More than 3 px of pointer movement over a mark is a pan, not a click.
  const markBox = (await marks(page).first().boundingBox())!;
  await dragLeft(
    page,
    markBox.x + markBox.width / 2,
    markBox.y + markBox.height / 2,
  );
  const after = await windowChangedFrom(page, before);
  expect(after.from).toBeGreaterThan(before.from);
  expect(Math.abs(spanOf(after) - spanOf(before))).toBeLessThanOrEqual(
    TOLERANCE_MS,
  );
  expect(seqOfUrl(page)).toBe(open);
});

test("a window with more than 500 events shows the density note instead of marks", async ({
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
  const chain = await readTimed(page, tenant);
  expect(chain.length).toBeGreaterThan(500);
  await openTimeline(page, tenant);

  // The dense window shows the note with the recorded count, no marks and no thread.
  const dense = page.getByTestId("ledger-lanes-dense");
  await expect(dense).toBeVisible();
  await expect(dense).toContainText(
    `${chain.length.toLocaleString("en-US")} events recorded in this range`,
  );
  await expect(dense).toContainText("Zoom in to 500 events or fewer");
  await expect(marks(page)).toHaveCount(0);
  await expect(page.getByTestId("ledger-thread-link")).toHaveCount(0);
  await expect(page.getByTestId("ledger-overview-total")).toContainText(
    `${chain.length.toLocaleString("en-US")} events`,
  );

  // Owner decision after T4: "View in the table" opens the table at a seq of that window.
  await dense
    .getByTestId("ledger-lanes-dense-table")
    .or(page.getByTestId("ledger-lanes-dense-table"))
    .first()
    .click({ timeout: 10_000 });
  await expect.poll(() => seqOfUrl(page)).not.toBeNull();
  await expect(page.getByTestId("ledger-detail")).toBeVisible();
});

/**
 * Spreads the receive times of the ledger of `tenant` over time, one event every `stepSeconds` ending now, with the
 * triggers off (a state the API cannot reach: events are received within seconds of each other). The default window
 * of the timeline (18 minutes before the head, 2 after) then holds only the newest events of the chain.
 */
async function spreadReceiveTimes(
  admin: postgres.Sql,
  tenant: Tenant,
  stepSeconds: number,
) {
  await admin.begin(async (sql) => {
    await sql`set local session_replication_role = replica`;
    await sql`
      update evidence_event e
      set received_at = now() - ((h.max_seq - e.seq) * ${stepSeconds}) * interval '1 second'
      from (select max(seq) as max_seq from evidence_event where environment_id = ${tenant.environmentId}) h
      where e.environment_id = ${tenant.environmentId}`;
  });
}

/** The seqs of `chain` (newest first) received inside `w`, as the table of the page must list them. */
const eventsInWindow = (chain: TimedEvent[], w: Window): number[] =>
  chain
    .filter((e) => {
      const at = Date.parse(e.receivedAt);
      return w.from <= at && at <= w.to;
    })
    .map((e) => e.seq);

/** Walks Older from the open table and returns every seq it lists, newest first. */
async function walkTable(page: Page): Promise<number[]> {
  const seen: number[] = [...(await rowSeqs(page))];
  for (let i = 0; i < 100; i += 1) {
    if (!(await page.getByTestId("ledger-page-older").isEnabled())) break;
    const before = (await rowSeqs(page))[0];
    await page.getByTestId("ledger-page-older").click();
    await expect.poll(async () => (await rowSeqs(page))[0]).not.toBe(before);
    seen.push(...(await rowSeqs(page)));
  }
  return seen;
}

test("the events table lists only the events of the timeline window, follows pans and zooms, and the whole chain comes back with one button", async ({
  page,
  context,
  seed,
  admin,
}) => {
  test.setTimeout(240_000);
  page.setDefaultTimeout(15_000);
  await page.setViewportSize({ width: 1280, height: 800 });
  const tenant = await seed.ingestedTenant("ctxobs", {
    transform: shiftFixtureToNow,
  });
  await seed.signIn(context, tenant);
  await spreadReceiveTimes(admin, tenant, 7);
  const chain = await readTimed(page, tenant);
  expect(chain.length).toBeGreaterThan(500);
  await openTimeline(page, tenant);

  // The window is narrower than the chain: the line and the button show, the table holds the events of the window only.
  const windowLine = page.getByTestId("ledger-table-window");
  const showAll = page.getByTestId("ledger-table-window-all");
  await expect(windowLine).toBeVisible();
  await expect(windowLine).toContainText(
    "Showing the events of the timeline window",
  );
  await expect(showAll).toHaveText("Show the whole chain");
  const initial = await windowOf(page);
  const inWindow = eventsInWindow(chain, initial);
  expect(inWindow.length).toBeGreaterThan(PAGE_SIZE);
  expect(inWindow.length).toBeLessThan(chain.length);
  await expect.poll(() => rowSeqs(page)).toEqual(inWindow.slice(0, PAGE_SIZE));
  // Older and Newer page inside the window and stop at its oldest event.
  expect(await walkTable(page)).toEqual(inWindow);
  await expect(page.getByTestId("ledger-page-older")).toBeDisabled();
  // The ends line keeps describing the whole chain.
  await expect(page.getByTestId("ledger-ends")).toContainText(
    `seq ${chain[0].seq}`,
  );

  // A zoom re-reads the table at the newest page of the new window.
  await page.getByTestId("ledger-zoom-in").click();
  const zoomed = await windowChangedFrom(page, initial);
  expect(spanOf(zoomed)).toBeLessThan(spanOf(initial));
  const zoomedSeqs = eventsInWindow(chain, zoomed);
  expect(zoomedSeqs.length).toBeGreaterThan(0);
  expect(zoomedSeqs.length).toBeLessThan(inWindow.length);
  await expect
    .poll(async () => JSON.stringify(await rowSeqs(page)))
    .toBe(JSON.stringify(zoomedSeqs.slice(0, PAGE_SIZE)));
  await expect(windowLine).toBeVisible();

  // A pan with the keyboard moves the window to older events and the table follows.
  await page.getByTestId("ledger-brush").focus();
  await page.keyboard.press("ArrowLeft");
  const panned = await windowChangedFrom(page, zoomed);
  expect(panned.from).toBeLessThan(zoomed.from);
  const pannedSeqs = eventsInWindow(chain, panned);
  expect(pannedSeqs.length).toBeGreaterThan(0);
  expect(pannedSeqs).not.toEqual(zoomedSeqs);
  expect(Math.max(...pannedSeqs)).toBeLessThan(Math.max(...zoomedSeqs));
  await expect
    .poll(async () => JSON.stringify(await rowSeqs(page)))
    .toBe(JSON.stringify(pannedSeqs.slice(0, PAGE_SIZE)));

  // "Show the whole chain" sets the window to the whole range: the line is gone and the table pages the whole chain.
  await showAll.click();
  await expect(windowLine).toHaveCount(0);
  await expect(showAll).toHaveCount(0);
  await expect
    .poll(() => rowSeqs(page))
    .toEqual(chain.slice(0, PAGE_SIZE).map((e) => e.seq));
  expect(await walkTable(page)).toEqual(chain.map((e) => e.seq));
  await expect(page.getByTestId("ledger-table-window-empty")).toHaveCount(0);
});

test("a window with 101 to 500 events draws its marks and no density note", async ({
  page,
  context,
  seed,
  admin,
}) => {
  test.setTimeout(240_000);
  page.setDefaultTimeout(15_000);
  await page.setViewportSize({ width: 1280, height: 800 });
  const tenant = await seed.ingestedTenant("ctxobs", {
    transform: shiftFixtureToNow,
  });
  await seed.signIn(context, tenant);
  await spreadReceiveTimes(admin, tenant, 7);
  const chain = await readTimed(page, tenant);
  await openTimeline(page, tenant);

  // The default window holds more than 100 and at most 500 of the 570 recorded events.
  const inWindow = eventsInWindow(chain, await windowOf(page));
  expect(inWindow.length).toBeGreaterThan(100);
  expect(inWindow.length).toBeLessThanOrEqual(500);
  expect(inWindow.length).toBeLessThan(chain.length);

  // Marks and thread are drawn, every event of the window sits in the lane of its kind, and no density note shows.
  await expect(page.getByTestId("ledger-lanes-dense")).toHaveCount(0);
  await expect(marks(page).first()).toBeVisible();
  await expect(page.getByTestId("ledger-thread-link").first()).toBeAttached();
  const kinds = ["span", "resource", "scope"] as const;
  const counts = await Promise.all(
    kinds.map(async (kind) =>
      Number(
        await page
          .getByTestId(`ledger-lane-${kind}`)
          .getAttribute("data-count"),
      ),
    ),
  );
  expect(counts.reduce((a, b) => a + b, 0)).toBe(inWindow.length);
  await expect(page.getByTestId("ledger-overview-total")).toContainText(
    `${chain.length.toLocaleString("en-US")} events`,
  );

  // The whole chain (570 events) is above 500: the note shows there.
  await page.getByTestId("ledger-zoom-all").click();
  await expect(page.getByTestId("ledger-lanes-dense")).toContainText(
    `${chain.length.toLocaleString("en-US")} events recorded in this range`,
  );
  await expect(marks(page)).toHaveCount(0);
});

test("reloading a paged table URL keeps the page, in window mode and in whole-chain mode", async ({
  page,
  context,
  seed,
  admin,
}) => {
  test.setTimeout(240_000);
  page.setDefaultTimeout(15_000);
  await page.setViewportSize({ width: 1280, height: 800 });
  const tenant = await seed.ingestedTenant("ctxobs", {
    transform: shiftFixtureToNow,
  });
  await seed.signIn(context, tenant);
  await spreadReceiveTimes(admin, tenant, 7);
  const chain = await readTimed(page, tenant);
  await openTimeline(page, tenant);
  const windowLine = page.getByTestId("ledger-table-window");
  const query = () => new URL(page.url()).searchParams;

  // Window mode: Older writes the window bounds next to the cursor; a reload shows the same page of the same window.
  const inWindow = eventsInWindow(chain, await windowOf(page));
  expect(inWindow.length).toBeGreaterThan(PAGE_SIZE * 2);
  await expect(windowLine).toBeVisible();
  await expect.poll(() => rowSeqs(page)).toEqual(inWindow.slice(0, PAGE_SIZE));
  await page.getByTestId("ledger-page-older").click();
  const secondPage = inWindow.slice(PAGE_SIZE, PAGE_SIZE * 2);
  await expect.poll(() => rowSeqs(page)).toEqual(secondPage);
  await expect.poll(() => query().get("cursor")).not.toBeNull();
  expect(query().get("windowFrom")).not.toBeNull();
  expect(query().get("windowTo")).not.toBeNull();
  expect(query().get("window")).toBeNull();
  const windowBefore = await windowOf(page);
  await page.reload();
  await expect(page.getByTestId("ledger-page")).toBeVisible();
  await expect.poll(() => rowSeqs(page)).toEqual(secondPage);
  await expect.poll(() => windowOf(page)).toEqual(windowBefore);
  await expect(windowLine).toBeVisible();
  await expect(page.getByTestId("ledger-page-error")).toHaveCount(0);

  // Whole-chain mode: the URL says `window=all`; a reload keeps the page and the mode.
  await page.getByTestId("ledger-table-window-all").click();
  await expect(windowLine).toHaveCount(0);
  await expect
    .poll(() => rowSeqs(page))
    .toEqual(chain.slice(0, PAGE_SIZE).map((e) => e.seq));
  await page.getByTestId("ledger-page-older").click();
  const wholeSecond = chain.slice(PAGE_SIZE, PAGE_SIZE * 2).map((e) => e.seq);
  await expect.poll(() => rowSeqs(page)).toEqual(wholeSecond);
  await expect.poll(() => query().get("window")).toBe("all");
  expect(query().get("windowFrom")).toBeNull();
  expect(query().get("windowTo")).toBeNull();
  expect(query().get("cursor")).not.toBeNull();
  await page.reload();
  await expect(page.getByTestId("ledger-page")).toBeVisible();
  await expect.poll(() => rowSeqs(page)).toEqual(wholeSecond);
  await expect(windowLine).toHaveCount(0);
  await expect(page.getByTestId("ledger-table-window-all")).toHaveCount(0);
  await expect(page.getByTestId("ledger-page-error")).toHaveCount(0);
  expect(query().get("window")).toBe("all");
});

test("a slow window read shows the loading state, a failed one shows its error with a retry", async ({
  page,
  context,
  seed,
}) => {
  test.setTimeout(120_000);
  await page.setViewportSize({ width: 1280, height: 800 });
  const tenant = await seed.ingestedTenant("ctxobs_sql", {
    transform: shiftFixtureToNow,
  });
  await seed.signIn(context, tenant);
  await openTimeline(page, tenant);
  const windowRead = /\/ledger\/(events|timeline)\?[^#]*\bfrom=/;

  // A wheel zoom around the first mark: a window never read before, with the marks still inside it.
  const wheelOnMark = async (deltaY: number) => {
    const box = (await marks(page).first().boundingBox())!;
    await page.mouse.move(box.x + box.width / 2, box.y + box.height / 2);
    await page.mouse.wheel(0, deltaY);
  };

  // A window change waits for a delayed read; the loading bar runs, the lanes are busy and the marks stay.
  await windowOfSeconds(page);
  await page.route(windowRead, async (route) => {
    await new Promise((resolve) => setTimeout(resolve, 2500));
    await route.continue();
  });
  const delayed = page.waitForRequest(windowRead, { timeout: 15_000 });
  await wheelOnMark(-150);
  await delayed;
  await expect(lanesOf(page)).toHaveAttribute("aria-busy", "true");
  await expect(page.getByTestId("loading-bar")).toBeVisible();
  expect(await marks(page).count()).toBeGreaterThan(0);
  await expect(lanesOf(page)).not.toHaveAttribute("aria-busy", "true", {
    timeout: 15_000,
  });
  await page.unroute(windowRead);

  // Decision 14: a failed window read shows the Alert with Retry inside the card, the marks stay, Retry reads again.
  await windowOfSeconds(page);
  const shown = await marks(page).count();
  await page.route(windowRead, (route) =>
    route.fulfill({ status: 500, body: "{}" }),
  );
  const failed = page.waitForRequest(windowRead, { timeout: 15_000 });
  await wheelOnMark(-300);
  await failed;
  await expect(page.getByTestId("ledger-timeline-error")).toBeVisible({
    timeout: 15_000,
  });
  await expect(timelineOf(page).getByRole("alert").first()).toBeVisible();
  expect(await marks(page).count()).toBe(shown);
  await page.unroute(windowRead);
  const retried = page.waitForRequest(windowRead, { timeout: 15_000 });
  await page.getByTestId("ledger-timeline-retry").click();
  await retried;
  await expect(page.getByTestId("ledger-timeline-error")).toHaveCount(0);
  await expect(lanesOf(page)).not.toHaveAttribute("aria-busy", "true");
  await expect(marks(page).first()).toBeVisible();
});

test("the timeline works on a narrow viewport", async ({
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
  await page.goto(ledgerPath(tenant));
  await expect(timelineOf(page)).toBeVisible();
  await expect(page.getByTestId("ledger-overview-bar").first()).toBeAttached();
  await expect(lanesOf(page)).not.toHaveAttribute("aria-busy", "true");

  // The card, the brush, the zoom bar and the lanes fit; the legend and the help text are hidden.
  await expect(page.getByTestId("ledger-brush")).toBeVisible();
  await expect(page.getByTestId("ledger-zoom-in")).toBeVisible();
  await expect(page.getByTestId("ledger-zoom-all")).toBeVisible();
  await expect(lanesOf(page)).toBeVisible();
  await expect(
    timelineOf(page).getByText("Chain link", { exact: true }),
  ).toBeHidden();
  await expect(
    timelineOf(page).getByText(/The line joins each event to the next by seq/),
  ).toBeHidden();
  await noHorizontalOverflow(page);

  // The controls still work: "+" narrows the window.
  const before = await windowOf(page);
  await page.getByTestId("ledger-zoom-in").click();
  const after = await windowChangedFrom(page, before);
  expect(spanOf(after)).toBeLessThan(spanOf(before));
  await noHorizontalOverflow(page);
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

/**
 * Opens the ledger on a wide viewport and returns once the page has nothing left to read from the ledger. A read
 * that is still on its way when `holdLedger` takes the lock waits for it on a connection of the server, and enough
 * of them leave none for the verification or for the next page.
 */
async function openSettledLedger(page: Page, tenant: Tenant) {
  const pending = new Set<Request>();
  const track = (request: Request) => {
    if (new URL(request.url()).pathname.startsWith(`${apiPath(tenant)}/`))
      pending.add(request);
  };
  const done = (request: Request) => pending.delete(request);
  page.on("request", track);
  page.on("requestfinished", done);
  page.on("requestfailed", done);
  // The head opens by itself, and the timeline reads its window after its overview.
  await openTimeline(page, tenant);
  await expect(page.getByTestId("ledger-fact-seq")).toBeVisible();
  await expect.poll(() => pending.size).toBe(0);
  page.off("request", track);
  page.off("requestfinished", done);
  page.off("requestfailed", done);
}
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
  await openSettledLedger(page, tenant);

  // Idle for an owner: the button and "No verification yet".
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
    // Pressing it shows the active state at once and disables the button.
    await verifyButton(page).click();
    await expect(verifyStatus(page)).toHaveAttribute(
      "data-phase",
      /^(queued|running)$/,
    );
    await expect(verifyButton(page)).toContainText("Verifying…");
    await expect(verifyButton(page)).toBeDisabled();
    await expect(verifyStatus(page)).toContainText("Verifying…");

    // The run is in phase 1 of 3 (the lock holds its first step); the step line and the bar come from it.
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
    // Pressing again while it is active is not possible (disabled), and no second run exists.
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

  // The success toast, then the idle row with the intact result.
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

  // It closes by itself after 6 s: not before about 5 s, and gone by 10 s.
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
  await openSettledLedger(page, tenant);

  // The member sees the row ("No verification yet") and no button.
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
  await openSettledLedger(page, tenant);

  const release = await holdLedger(admin);
  try {
    await verifyButton(page).click();
    await expect(verifyStatus(page)).toHaveAttribute("data-phase", "running");
    // Away from the Ledger page (client-side navigation) there is no indicator; the toast
    // still comes there.
    await page.getByTestId("nav-traces").click();
    await expect(page).toHaveURL(/\/traces/);
    await expect(verifyStatus(page)).toHaveCount(0);
  } finally {
    await release();
  }

  // The failure toast names the event and the reason, and stays until it is closed.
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

  // "View event" closes the toast and opens the breaking event on the Ledger page.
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

  // The idle row keeps the failed result and opens the same event.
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
  await openSettledLedger(page, tenant);

  const release = await holdLedger(admin);
  try {
    await verifyButton(page).click();
    await expect(verifyStatus(page)).toHaveAttribute("data-phase", "running");
    // A full load (not a client-side navigation) of another
    // page of the environment follows the active run.
    await page.goto(
      `/projects/${tenant.projectId}/environments/${tenant.environmentId}`,
      { waitUntil: "commit" },
    );
    // The new page follows the run only when it reads it before it ends (it reads it once it knows the role of
    // the user), so the run is held until that read has its answer.
    const read = await page.waitForResponse(
      (response) =>
        new URL(response.url()).pathname === `${apiPath(tenant)}/verifications`,
    );
    const { verifications } = (await read.json()) as {
      verifications: Verification[];
    };
    expect(["queued", "running"]).toContain(verifications[0]?.status);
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
