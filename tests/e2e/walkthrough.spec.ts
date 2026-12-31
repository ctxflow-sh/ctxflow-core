import { NO_VERSION } from "../../shared/version-key.ts";
import { postTraces, shiftFixtureToNow, WINDOW } from "./support/harness.ts";
import { environmentPath } from "./support/turns.ts";
import { expect, receivedWindowQuery, test } from "./fixtures.ts";

/** What a version label must never show: a date, microseconds or the start of a hash (5.1 O3). */
const NOT_A_VERSION_LABEL = /\d{4}-\d{2}-\d{2}|\.\d{6}|[0-9a-f]{8}/;

/** Conversation of the `ctxobs` fixture: turn 1 retrieves 3 chunks, turn 2 calls `write_note`. */
const CONVERSATION_KEY = "fb2f01c6-52f2-422d-9fe3-ec88c544abfa";

test("a user walks from the app entry to the timeline of a turn", async ({
  page,
  context,
  seed,
  admin,
  baseURL,
}) => {
  test.setTimeout(240_000);
  // Shifted to now: the page opens on its default window (the last 30 days).
  const tenant = await seed.ingestedTenant("ctxobs", {
    transform: shiftFixtureToNow,
  });
  await seed.signIn(context, tenant);

  // Links use the stable `ref` of the conversation and the turns, not the row ids (a replay
  // gives the rows new ids): the SQL reads the refs, and the ids only find the chunks.
  const { conversation, first, second, refs } =
    await test.step("refs of the conversation and its turns", async () => {
      const [conversation] = await admin<{ ref: string }[]>`
      select conversation_ref as ref from span
      where environment_id = ${tenant.environmentId} and conversation_key = ${CONVERSATION_KEY} limit 1`;
      // A turn is the agent span of a trace of the conversation; its ref is `<trace>-<span>`.
      const turns = await admin<{ trace: string; ref: string }[]>`
      select trace, ref from (
        select distinct on (a.trace_id, a.span_id) a.trace_id as trace,
          a.trace_id || '-' || a.span_id as ref, a.started_at
        from span a
        where a.environment_id = ${tenant.environmentId} and a.turn_kind = 'agent'
          and a.trace_id in (select trace_id from span
            where environment_id = ${tenant.environmentId} and conversation_key = ${CONVERSATION_KEY})
        order by a.trace_id, a.span_id, a.seq desc) x
      order by started_at, ref`;
      const [first, second] = turns;
      expect(turns).toHaveLength(2);
      const refs = (
        await admin<{ item_ref: string }[]>`
        select distinct d.item_ref, d.rank from span_document d join span s on s.id = d.span_id
        where s.environment_id = ${tenant.environmentId} and s.trace_id = ${first?.trace ?? ""}
        order by d.rank`
      ).map((r) => r.item_ref);
      expect(refs).toHaveLength(3);
      return { conversation, first, second, refs };
    });

  // Entry, as a new user would find it: the sidebar, then the project, then the environment.
  await page.goto("/");
  await page.getByTestId("org-switcher").click();
  await page.getByTestId("nav-projects").click();
  // The whole row opens the project: click the slug cell, away from the name link.
  await page
    .getByTestId("project-row-ctxobs")
    .getByRole("cell")
    .nth(1)
    .click({ force: true });
  // The project lists its environments; Open goes to the environment, the sidebar to its views.
  await page.getByTestId("env-open-prod").click();
  await page.getByTestId("nav-conversations").click();

  // The 12 conversations of the fixture, newest first; open the one with a retrieval and a tool.
  await expect(page.getByTestId("conversation-list")).toBeVisible();
  await expect(page.getByTestId("conversation-row")).toHaveCount(12);
  const row = page.locator(
    `[data-testid="conversation-row"][data-conversation-ref="${conversation?.ref}"]`,
  );

  // The row is named by its first document (the turns that retrieved it, first
  // retrieval, `source_id`), never by the conversation key.
  await test.step("derived name of the conversation", async () => {
    const [firstDocument] = await admin<{ source_id: string }[]>`
      select nullif(d.declared ->> 'ctxflow.source_id', '') as source_id
      from span_document d
      join span s on s.id = d.span_id
      where s.environment_id = ${tenant.environmentId}
        and s.trace_id in (select trace_id from span
          where environment_id = ${tenant.environmentId} and conversation_key = ${CONVERSATION_KEY})
        and nullif(d.declared ->> 'ctxflow.source_id', '') is not null
      group by 1
      order by count(distinct s.trace_id) desc, min(s.started_at) asc nulls last, 1 asc
      limit 1`;
    expect(firstDocument?.source_id).toBeTruthy();
    const name = row.getByTestId("conversation-name");
    await expect(name).toContainText(firstDocument?.source_id ?? "");
    await expect(name).not.toContainText(CONVERSATION_KEY);
  });
  // The turn opens with reduced motion on, so the graph must show its final state at once.
  await page.emulateMedia({ reducedMotion: "reduce" });
  await row.getByTestId("conversation-link").click();

  // The conversation opens in Chat; its tab Detail is on the first turn: one retrieval step with
  // its 3 chunks.
  await expect(page).toHaveURL(
    new RegExp(`/conversations/${conversation?.ref}$`),
  );
  await expect(page.getByTestId("chat-turn")).toHaveCount(2);
  await page.getByTestId("conversation-tab-detail").click();
  /** The URL of the conversation with that turn open in Detail. */
  const turnUrlOf = (ref: string | undefined) =>
    new RegExp(
      `/conversations/${conversation?.ref}\\?(view=detail&)?turn=${ref}$`,
    );
  await expect(page).toHaveURL(turnUrlOf(first?.ref));
  await expect(page.getByTestId(`turn-tab-${first?.ref}`)).toHaveAttribute(
    "aria-current",
    "step",
  );
  await page.getByTestId("answer-info").click();
  await expect(page.getByRole("dialog")).toContainText("82,207 tokens in");
  await page.keyboard.press("Escape");
  await expect(page.getByTestId("answer-tokens")).toHaveText("196 tokens");
  const context_ = page.getByTestId("turn-context");
  await expect(context_).toContainText("search_docs");
  await expect(context_.getByTestId("chunk-row")).toHaveCount(3);
  for (const ref of refs) {
    await expect(
      context_.locator(`[data-testid="chunk-row"][data-ref="${ref}"]`),
    ).toBeVisible();
  }

  // The lineage graph says what the list says: one chunk node per row, in the same state.
  await test.step("lineage graph and reduced motion", async () => {
    const rowOf = (ref: string) =>
      context_.locator(`[data-testid="chunk-row"][data-ref="${ref}"]`);
    const states = new Map<string, string>();
    for (const ref of refs) {
      const state = await rowOf(ref).getAttribute("data-state");
      expect(state).toBeTruthy();
      states.set(ref, state ?? "");
    }
    // The graph is the Lineage tab of the panel under the turn, drawn without a pick.
    await page.getByTestId("panel-tab-lineage").click();
    const graph = page.getByTestId("lineage-graph");
    await expect(graph).toBeVisible();
    await expect(page.getByTestId("panel-lineage-item")).toHaveCount(0);
    const chunkNodes = graph.locator(
      '[data-testid="graph-node"][data-kind="chunk"]',
    );
    // Reduced motion: the entrance is on (the graph is inside its 1.3 s window) yet nothing
    // animates and the node is fully drawn. One read, no retry: a retry would pass once the
    // window is over, with or without the media rule.
    const probe = await chunkNodes.first().evaluate((el) => {
      const style = getComputedStyle(el);
      return {
        entrance: el.closest(".lg-animating") !== null,
        animation: style.animationName,
        opacity: style.opacity,
      };
    });
    expect(probe).toEqual({ entrance: true, animation: "none", opacity: "1" });
    await expect(chunkNodes).toHaveCount(3);
    for (const ref of refs) {
      await expect(
        graph.locator(
          `[data-testid="graph-node"][data-kind="chunk"][data-ref="${ref}"]`,
        ),
      ).toHaveAttribute("data-state", states.get(ref) ?? "");
    }
    await page.emulateMedia({ reducedMotion: null });
    // The tab is part of the URL: Back returns to the default one for the steps that follow.
    await page.goBack();
    await expect(page.getByTestId("panel-timeline")).toBeVisible();
  });

  // Two chunks of one document are told apart by their number in the document.
  await test.step("chunks are distinguishable", async () => {
    const rows = await context_.getByTestId("chunk-row").all();
    const pairs = new Set<string>();
    for (const chunk of rows) {
      const document = await chunk.getByTestId("chunk-document").innerText();
      const ordinal = await chunk.getByTestId("chunk-ordinal").innerText();
      expect(ordinal).toMatch(/^chunk \d+$/i);
      pairs.add(`${document}|${ordinal}`);
    }
    expect(pairs.size).toBe(3);
  });

  // The version of a chunk is a label, never a timestamp or a hash; the rows that show one are
  // the rows whose span declared a version.
  await test.step("readable version", async () => {
    const [{ versioned }] = await admin<{ versioned: number }[]>`
      select count(distinct d.item_ref)::int as versioned
      from span_document d join span s on s.id = d.span_id
      where s.environment_id = ${tenant.environmentId} and s.trace_id = ${first?.trace ?? ""}
        and nullif(nullif(d.declared ->> 'ctxflow.source_version', ''), ${NO_VERSION}) is not null`;
    expect(versioned).toBeGreaterThan(0);
    const labels = context_.getByTestId("chunk-version");
    await expect(labels).toHaveCount(versioned);
    for (const label of await labels.all()) {
      await expect(label).toHaveText(/^v\d+/);
      await expect(label).not.toHaveText(NOT_A_VERSION_LABEL);
    }
  });

  // The next turn, through the tabs: a tool call and no chunks.
  await page.getByTestId(`turn-tab-${second?.ref}`).click();
  await expect(page).toHaveURL(turnUrlOf(second?.ref));
  const tools = page.getByTestId("turn-tools");
  await expect(tools.getByTestId("call-row")).toHaveCount(1);
  await expect(tools).toContainText("write_note");
  // A call that went well carries no status mark: only a failed one does.
  await expect(tools.getByTestId("call-row")).toHaveAttribute(
    "data-status",
    "ok",
  );
  await expect(tools.getByTestId("call-status")).toHaveText("");
  await expect(page.getByTestId("chunk-row")).toHaveCount(0);
  await expect(page.getByTestId("lineage-graph")).toHaveCount(0);

  // The panel under the turn (Timeline, Lineage, Detail) and the turn itself follow the URL.
  await test.step("the panel under the turn follows the URL", async () => {
    const envBase = page.url().split("/conversations/")[0] ?? "";
    const conversationUrl = `${envBase}/conversations/${conversation?.ref}`;
    const panelIs = (name: string) => (url: URL) =>
      url.searchParams.get("panel") === name;
    // The timeline is the default tab: one gantt row per span of the turn.
    await expect(page.getByTestId("panel-timeline")).toBeVisible();
    await expect(page.getByTestId("gantt-row").first()).toBeVisible();
    // A gantt row selects its span and opens the Detail tab.
    await page.getByTestId("gantt-row").first().click();
    await expect(page).toHaveURL(
      (url) => panelIs("detail")(url) && url.searchParams.has("span"),
    );
    await expect(page.getByTestId("panel-detail")).toBeVisible();
    await expect(page.getByTestId("turn-span-name")).not.toBeEmpty();
    // A chip of what the turn called does the same for its tool call.
    await page.getByTestId("panel-tab-timeline").click();
    await expect(page).toHaveURL(panelIs("timeline"));
    await page.getByTestId("chip-tool").first().click();
    await expect(page.getByTestId("panel-detail")).toBeVisible();
    // This turn delivered no chunks: the Lineage tab says so; Back restores the previous tab.
    await page.getByTestId("panel-tab-lineage").click();
    await expect(page.getByTestId("panel-lineage-empty")).toBeVisible();
    await page.goBack();
    await expect(page.getByTestId("panel-detail")).toBeVisible();
    // A collapsed panel opens again when the selection changes.
    await page.getByTestId("run-panel-toggle").click();
    await expect(page.getByTestId("run-panel")).toHaveAttribute(
      "data-collapsed",
      "true",
    );
    await page.getByTestId("panel-tab-timeline").click();
    await expect(page.getByTestId("run-panel")).toHaveAttribute(
      "data-collapsed",
      "false",
    );

    // A deep link opens a turn on its Lineage tab, the whole turn lit; "Show chain" of a chunk picks the item.
    await page.goto(`${conversationUrl}?turn=${first?.ref}&panel=lineage`);
    await expect(page.getByTestId("lineage-graph")).toBeVisible();
    await expect(
      page.locator('[data-testid="graph-node"][data-highlighted="true"]'),
    ).toHaveCount(0);
    await expect(page.getByTestId(`turn-tab-${first?.ref}`)).toHaveAttribute(
      "aria-current",
      "step",
    );
    await page.getByTestId("chunk-toggle").first().click();
    await page.getByTestId("chunk-chain-open").first().click();
    await expect(page).toHaveURL(
      (url) => panelIs("lineage")(url) && url.searchParams.has("item"),
    );
    await expect(page.getByTestId("panel-lineage-title")).toBeVisible();
    // The path of the picked item is lit and the rest dimmed; letting go returns to the whole turn.
    await expect(
      page.locator(
        '[data-testid="graph-node"][data-kind="chunk"][aria-pressed="true"]',
      ),
    ).toHaveCount(1);
    await expect(
      page.locator('[data-testid="graph-node"][data-highlighted="true"]'),
    ).not.toHaveCount(0);
    await expect(
      page.locator('[data-testid="graph-node"][data-dim="true"]'),
    ).not.toHaveCount(0);
    await page.keyboard.press("Escape");
    await expect(page.getByTestId("panel-lineage-item")).toHaveCount(0);
    await expect(
      page.locator('[data-testid="graph-node"][data-highlighted="true"]'),
    ).toHaveCount(0);

    // The old turn URL redirects to the conversation with that turn selected.
    await page.goto(`${envBase}/turns/${second?.ref}`);
    await expect(page).toHaveURL(turnUrlOf(second?.ref));
    await expect(page.getByTestId(`turn-tab-${second?.ref}`)).toHaveAttribute(
      "aria-current",
      "step",
    );
  });

  // Cross-view links: turn -> root span in the trace explorer -> turn, and call -> its span. The
  // expected refs are read from SQL (`span` holds the hashed refs).
  await test.step("turn and tool call link to their spans in the trace explorer", async () => {
    const [rootSpan] = await admin<
      { trace_ref: string; span_ref: string; name: string }[]
    >`
      select trace_ref, span_ref, name from span
      where environment_id = ${tenant.environmentId} and trace_id = ${second?.trace ?? ""}
        and span_id = ${second?.ref.slice((second?.trace.length ?? 0) + 1) ?? ""}
      order by seq desc limit 1`;
    expect(rootSpan?.span_ref).toBeTruthy();
    // The call is a client and server pair: one span per side.
    const toolSpans = await admin<{ span_ref: string; name: string }[]>`
      select span_ref, name from (
        select distinct on (span_id) span_ref, name from span
        where environment_id = ${tenant.environmentId} and trace_id = ${second?.trace ?? ""}
          and tool_name = 'write_note'
        order by span_id, seq desc) x order by span_ref`;
    expect(toolSpans.length).toBeGreaterThan(0);
    const turnUrl = turnUrlOf(second?.ref);
    const selectedRow = page.locator(
      '[data-testid="trace-timeline-row"][aria-current="true"]',
    );

    await page.getByTestId("conversation-ids").click();
    await page.getByTestId("turn-trace-link").click();
    await expect(page).toHaveURL(
      (url) =>
        url.pathname.endsWith("/traces") &&
        url.searchParams.get("trace") === rootSpan?.trace_ref &&
        url.searchParams.get("span") === rootSpan?.span_ref,
    );
    await expect(selectedRow).toHaveAttribute(
      "data-span-ref",
      rootSpan?.span_ref ?? "",
    );
    await expect(page.getByTestId("span-detail")).toContainText(
      rootSpan?.name ?? "",
    );
    // Back to the same turn, from the turn list of the trace.
    const turnLink = page.locator(
      `[data-testid="trace-turn-link"][href$="/turns/${second?.ref}"]`,
    );
    await expect(turnLink).toHaveCount(1);
    await expect(page.getByTestId("span-turn-link")).toHaveAttribute(
      "href",
      new RegExp(`/turns/${second?.ref}$`),
    );
    await turnLink.click();
    await expect(page).toHaveURL(turnUrl);

    // A call row opens its own span.
    const call = page.getByTestId("turn-tools").getByTestId("call-row");
    await expect(call).toHaveCount(1);
    await call.getByTestId("call-toggle").click();
    const spanLinks = call.getByTestId("call-span-link");
    await expect(spanLinks).toHaveCount(toolSpans.length);
    for (const sp of toolSpans) {
      await expect(
        call.locator(
          `[data-testid="call-span-link"][href$="&span=${sp.span_ref}"]`,
        ),
      ).toHaveCount(1);
    }
    const toolSpan = toolSpans[0];
    await call
      .locator(
        `[data-testid="call-span-link"][href$="&span=${toolSpan?.span_ref}"]`,
      )
      .click();
    await expect(page).toHaveURL(
      (url) => url.searchParams.get("span") === toolSpan?.span_ref,
    );
    await expect(selectedRow).toHaveAttribute(
      "data-span-ref",
      toolSpan?.span_ref ?? "",
    );
    await expect(page.getByTestId("span-detail")).toContainText(
      toolSpan?.name ?? "",
    );
    await page.goBack();
    await expect(page).toHaveURL(turnUrl);
  });

  // The way back keeps the list.
  await page.getByTestId("chat-conversations").click();
  await expect(page.getByTestId("conversation-row")).toHaveCount(12);

  // Documents: the versions column carries the label, not the declared value. The step relies on
  // the default range (the whole fixture) and on the first page of 50 rows holding every document.
  // A cell shows `versions[0]`, the version of the document's latest retrieval; it has a version
  // when that value is neither empty nor `NO_VERSION`, the same rule as the UI (`declaredVersion`).
  await test.step("documents versions", async () => {
    const [{ documents, versioned }] = await admin<
      { documents: number; versioned: number }[]
    >`
      select count(*)::int as documents,
        count(*) filter (where top is not null and top <> ${NO_VERSION})::int as versioned
      from (
        select d.source_id,
          (array_agg(v.version order by v.last_at desc, v.version) filter (where v.version is not null))[1] as top
        from (
          select distinct coalesce(nullif(i.declared ->> 'ctxflow.source_id', ''), '') as source_id
          from span_document i where i.environment_id = ${tenant.environmentId}) d
        left join (
          select coalesce(nullif(x.declared ->> 'ctxflow.source_id', ''), '') as source_id,
            x.declared ->> 'ctxflow.source_version' as version,
            max(s.started_at) as last_at
          from span_document x join span s on s.id = x.span_id
          where x.environment_id = ${tenant.environmentId}
            and nullif(x.declared ->> 'ctxflow.source_version', '') is not null
          group by 1, 2) v using (source_id)
        group by d.source_id) docs`;
    expect(documents).toBeGreaterThan(0);
    // Knowledge is open by default.
    await expect(page.getByTestId("nav-group-knowledge")).toHaveAttribute(
      "aria-expanded",
      "true",
    );
    await page.getByTestId("nav-documents").click();
    await expect(page.getByTestId("catalog-doc-row")).toHaveCount(documents);
    const cells = page.getByTestId("cell-versions");
    await expect(cells).toHaveCount(documents);
    await expect(cells.filter({ hasText: /^v\d+/ })).toHaveCount(versioned);
    for (const cell of await cells.all()) {
      await expect(cell).not.toHaveText(NOT_A_VERSION_LABEL);
    }
  });

  // A turn with stale chunks: the graph counts them like the list and opens one from the keyboard.
  // It needs a source that changed after it was retrieved, so it runs on its own tenant (the
  // fixture has no such change) and signs in last.
  let observedEnvironmentId = "";
  await test.step("stale chunks in the graph", async () => {
    const observed = await seed.ingestedTenant("ctxobs", {
      transform: shiftFixtureToNow,
    });
    observedEnvironmentId = observed.environmentId;
    // The pipeline that ingested the source deletes it one second before the latest retrieval
    // from it: the state of a source is read at the time of the retrieval, so the chunks that
    // turn retrieved from it are stale (source deleted).
    const [retrieved] = await admin<
      { source_id: string; service: string; at: string; after_parse: boolean }[]
    >`
      select d.declared ->> 'ctxflow.source_id' as source_id, p.service_name as service,
        to_char(s.started_at - interval '1 second', 'YYYY-MM-DD"T"HH24:MI:SS"Z"') as at,
        s.started_at - interval '1 second' > p.ended_at as after_parse
      from span_document d
      join span s on s.id = d.span_id
      join span p on p.environment_id = s.environment_id and p.step_kind = 'parse'
        and p.step_source_id = d.declared ->> 'ctxflow.source_id'
        and p.ended_at < s.started_at - interval '2 seconds'
      where s.environment_id = ${observed.environmentId}
      order by s.started_at desc, 1 limit 1`;
    expect(retrieved?.source_id).toBeTruthy();
    // The second is truncated, so the delete is strictly between the parse and the retrieval.
    expect(retrieved?.after_parse).toBe(true);
    const deletedAt = String(
      BigInt(Date.parse(retrieved?.at ?? "")) * 1_000_000n,
    );
    const deleted = await postTraces({ baseUrl: baseURL! }, observed.secret, {
      resourceSpans: [
        {
          resource: {
            attributes: [
              {
                key: "service.name",
                value: { stringValue: retrieved?.service ?? "" },
              },
            ],
          },
          scopeSpans: [
            {
              spans: [
                {
                  traceId: "5d".repeat(16),
                  spanId: "5d".repeat(8),
                  name: "ingest.delete",
                  kind: 1,
                  startTimeUnixNano: deletedAt,
                  endTimeUnixNano: deletedAt,
                  attributes: [
                    {
                      key: "ctxflow.ingest.operation",
                      value: { stringValue: "delete" },
                    },
                    {
                      key: "ctxflow.source_id",
                      value: { stringValue: retrieved?.source_id ?? "" },
                    },
                  ],
                  status: { code: 0 },
                },
              ],
            },
          ],
        },
      ],
    });
    expect(deleted.status).toBe(200);
    await seed.signIn(context, observed);
    const omissions = (await (
      await page.request.get(
        `/api/v1/environments/${observed.environmentId}/omissions?${WINDOW}&limit=100`,
      )
    ).json()) as {
      items: { turnRef: string; kind: string; occurredAt: string }[];
    };
    const [stale] = omissions.items
      .filter((o) => o.kind === "stale_context")
      .sort(
        (x, y) =>
          x.occurredAt.localeCompare(y.occurredAt) ||
          x.turnRef.localeCompare(y.turnRef),
      )
      .map((o) => ({ ref: o.turnRef }));
    expect(stale?.ref).toBeTruthy();
    await page.goto(
      `/projects/${observed.projectId}/environments/${observed.environmentId}/turns/${stale?.ref}`,
    );
    await page.getByTestId("panel-tab-lineage").click();
    const graph = page.getByTestId("lineage-graph");
    await expect(graph).toBeVisible();
    const staleRows = page.locator(
      '[data-testid="chunk-row"][data-state="stale"]',
    );
    const staleNodes = graph.locator(
      '[data-testid="graph-node"][data-kind="chunk"][data-state="stale"]',
    );
    await expect(staleRows.first()).toBeVisible();
    const staleCount = await staleRows.count();
    expect(staleCount).toBeGreaterThan(0);
    await expect(staleNodes).toHaveCount(staleCount);
    const node = staleNodes.first();
    const ref = await node.getAttribute("data-ref");
    await node.focus();
    await page.keyboard.press("Enter");
    // Enter on a node picks the item: its path is lit and its chain shows under the graph.
    await expect(page).toHaveURL(/[?&]item=/);
    await expect(
      graph.locator(`[data-testid="graph-node"][data-ref="${ref}"]`),
    ).toHaveAttribute("aria-pressed", "true");
    await expect(page.getByTestId("panel-lineage-title")).toBeVisible();
  });

  // Sources: the level of a source is an (i) of the Index column, never a column or a pill.
  await test.step("sources without level", async () => {
    // A source shows `vN` when the value of its latest read (the version, else the hash) is in
    // the series the ingestion read (the `source_event` rows of the lineage rule).
    const freshness = (await (
      await page.request.get(
        `/api/v1/environments/${observedEnvironmentId}/data/sources?${WINDOW}&limit=100`,
      )
    ).json()) as {
      items: { versionFacts: unknown; version: string | null }[];
    };
    const sources = freshness.items.length;
    const versioned = freshness.items.filter(
      (i) => i.versionFacts !== null,
    ).length;
    expect(versioned).toBeGreaterThan(0);
    // Knowledge is open by default.
    await expect(page.getByTestId("nav-group-knowledge")).toHaveAttribute(
      "aria-expanded",
      "true",
    );
    await page.getByTestId("nav-sources").click();
    await expect(page.getByTestId("source-row")).toHaveCount(sources);
    const cells = page.getByTestId("cell-version");
    await expect(cells.filter({ hasText: /^v\d+/ })).toHaveCount(versioned);
    for (const cell of await cells.all()) {
      await expect(cell).not.toHaveText(NOT_A_VERSION_LABEL);
    }
    await expect(page.getByTestId("sources-table")).not.toContainText(
      /\bN[12]\b|Level/,
    );
  });

  await test.step("phone width, no page scroll", async () => {
    await page.setViewportSize({ width: 390, height: 844 });
    const env = page.url().replace(/\/(sources|documents)(\?.*)?$/, "");
    // Each view, and the rows it must show: an empty page cannot pass.
    const views: { path: string; rows: string | null }[] = [
      { path: "", rows: null },
      { path: "/conversations", rows: "conversation-row" },
      { path: `/turns/${first?.ref}`, rows: "chunk-row" },
      // Windows are on the time of receipt: the range is the hour around the ingest of the fixture.
      {
        path: `/tools?${await receivedWindowQuery(admin, tenant)}`,
        rows: "action-row",
      },
      { path: "/documents", rows: "catalog-doc-row" },
      { path: "/documents?tab=never-retrieved", rows: "never-doc-row" },
      { path: "/sources", rows: "source-row" },
      { path: "/index-health", rows: null },
      { path: "/data-received", rows: null },
      { path: "/keys", rows: null },
    ];
    for (const { path, rows } of views) {
      await page.goto(`${env}${path}`);
      if (rows !== null) {
        await expect(page.getByTestId(rows).first(), path).toBeVisible();
      } else {
        await expect(page.getByTestId("view-title"), path).toBeVisible();
      }
      const width = await page.evaluate(
        () => document.documentElement.scrollWidth,
      );
      expect(width, path).toBeLessThanOrEqual(390);
    }
    await page.goto(`${env}/conversations`);
    await expect(page.getByTestId("filters-open")).toBeVisible();
    // The toolbar keeps the filters out of the page until the sheet opens: one copy at a time.
    await expect(page.getByTestId("issue-filter")).toHaveCount(0);
    await page.getByTestId("filters-open").click();
    await expect(page.getByTestId("filters-sheet")).toBeVisible();
    await expect(page.getByTestId("issue-filter")).toHaveCount(1);
    await expect(page.getByTestId("issue-filter")).toBeVisible();
  });
  // A declared title wins over the derived name, in the conversation row and in the chunk rows.
  // The SQL runs last: before, it would break the derived-name assertions above.
  await test.step("declared titles win over derived names", async () => {
    const conversationTitle = "Declared conversation title";
    const documentTitle = "Declared document title";
    await admin`
      update span set conversation_title = ${conversationTitle}
      where environment_id = ${tenant.environmentId} and conversation_key = ${CONVERSATION_KEY}`;
    const items = await admin<{ item_ref: string; source_id: string | null }[]>`
      select distinct d.item_ref, d.rank, nullif(d.declared ->> 'ctxflow.source_id', '') as source_id
      from span_document d join span s on s.id = d.span_id
      where s.environment_id = ${tenant.environmentId} and s.trace_id = ${first?.trace ?? ""}
      order by d.rank`;
    const sources = items.flatMap((i) =>
      i.source_id === null ? [] : [i.source_id],
    );
    expect(sources.length).toBeGreaterThan(0);
    await admin`
      update span_document
      set declared = declared || jsonb_build_object('ctxflow.source_title', ${documentTitle}::text)
      where environment_id = ${tenant.environmentId}
        and declared ->> 'ctxflow.source_id' in ${admin(sources)}`;

    // The "stale chunks in the graph" step signed in to the observed tenant: come back to the one the SQL changed.
    await seed.signIn(context, tenant);
    const env = `/projects/${tenant.projectId}/environments/${tenant.environmentId}`;
    await page.goto(`${env}/conversations`);
    const name = page
      .locator(
        `[data-testid="conversation-row"][data-conversation-ref="${conversation?.ref}"]`,
      )
      .getByTestId("conversation-name");
    await expect(name).toContainText(conversationTitle);
    await expect(name).not.toContainText(CONVERSATION_KEY);
    for (const source of sources) await expect(name).not.toContainText(source);

    await page.goto(`${env}/turns/${first?.ref}`);
    for (const item of items) {
      if (item.source_id === null) continue;
      const document = page
        .getByTestId("turn-context")
        .locator(`[data-testid="chunk-row"][data-ref="${item.item_ref}"]`)
        .getByTestId("chunk-document");
      await expect(document).toContainText(documentTitle);
      await expect(document).not.toContainText(item.source_id);
    }
  });

  // A tool that read two records of a data source (C7), on a tenant whose only retrieval is that
  // read (retrieval ids comes from records): the turn names them `<source> · <id>`, the graph draws their
  // nodes, and the turn is no `no_retrieval` omission. The same agent's turn with no read is one.
  await test.step("records of a tool in the turn and the graph", async () => {
    const source = "orders";
    const ids = ["A-1", "A-2"];
    const records = await seed.emptyTenant("records");
    const str = (key: string, value: string) => ({
      key,
      value: { stringValue: value },
    });
    const list = (key: string, values: string[]) => ({
      key,
      value: {
        arrayValue: { values: values.map((stringValue) => ({ stringValue })) },
      },
    });
    const identity = (conversation: string) => [
      str("user.id", "carol"),
      str("session.id", conversation),
    ];
    // Standard OpenTelemetry GenAI keys: the core maps them with its compatibility table.
    const agent = [
      str("gen_ai.operation.name", "invoke_agent"),
      str("gen_ai.agent.name", "records-agent"),
    ];
    // Ten minutes ago: Data received says "receiving" only for a recent signal.
    const base = Date.now() - 10 * 60_000;
    const nano = (ms: number) => String(BigInt(base + ms) * 1_000_000n);
    const span = (
      id: string,
      parent: string,
      name: string,
      from: number,
      to: number,
      attributes: (ReturnType<typeof str> | ReturnType<typeof list>)[],
      trace = "6a",
    ) => ({
      traceId: trace.repeat(16),
      spanId: id,
      parentSpanId: parent,
      name,
      kind: 1,
      startTimeUnixNano: nano(from),
      endTimeUnixNano: nano(to),
      attributes,
      status: { code: 0 },
    });
    const res = await postTraces({ baseUrl: baseURL ?? "" }, records.secret, {
      resourceSpans: [
        {
          resource: { attributes: [str("service.name", "records-agent")] },
          scopeSpans: [
            {
              scope: { name: "ctxflow-otel" },
              spans: [
                span("6a00000000000001", "", "agent.turn", 0, 9_000, [
                  ...identity("conv-rec"),
                  ...agent,
                ]),
                span(
                  "6a00000000000002",
                  "6a00000000000001",
                  "agent.tool_call",
                  1_000,
                  2_000,
                  [
                    ...identity("conv-rec"),
                    str("gen_ai.operation.name", "execute_tool"),
                    str("gen_ai.tool.name", "lookup_orders"),
                    str("ctxflow.data.kind", "sql"),
                    str("ctxflow.data.source", source),
                    list("ctxflow.data.record_ids", ids),
                    list("ctxflow.data.record_versions", ["3", "4"]),
                  ],
                ),
              ],
            },
          ],
        },
      ],
    });
    expect(res.status).toBe(200);
    // The same agent, later, answers without reading anything.
    const none = await postTraces({ baseUrl: baseURL ?? "" }, records.secret, {
      resourceSpans: [
        {
          resource: { attributes: [str("service.name", "records-agent")] },
          scopeSpans: [
            {
              scope: { name: "ctxflow-otel" },
              spans: [
                span(
                  "6b00000000000001",
                  "",
                  "agent.turn",
                  20_000,
                  29_000,
                  [...identity("conv-none"), ...agent],
                  "6b",
                ),
              ],
            },
          ],
        },
      ],
    });
    expect(none.status).toBe(200);

    const turnOfConversation = async (key: string) => {
      const [turn] = await admin<{ ref: string }[]>`
        select distinct a.trace_id || '-' || a.span_id as ref from span a
        where a.environment_id = ${records.environmentId} and a.turn_kind = 'agent'
          and a.trace_id in (select trace_id from span
            where environment_id = ${records.environmentId} and conversation_key = ${key})`;
      return turn;
    };
    const recordTurn = await turnOfConversation("conv-rec");
    expect(recordTurn?.ref).toBeTruthy();
    const bareTurn = await turnOfConversation("conv-none");
    expect(bareTurn?.ref).toBeTruthy();
    // The omission of a turn comes from the API: a read of records is a retrieval, a bare turn is not.
    await seed.signIn(context, records);
    const noRetrievalOf = async (turnRef: string | undefined) => {
      const page_ = (await (
        await page.request.get(
          `/api/v1/environments/${records.environmentId}/omissions?${WINDOW}&limit=100`,
        )
      ).json()) as { items: { turnRef: string; kind: string }[] };
      return page_.items.filter(
        (o) => o.turnRef === turnRef && o.kind === "no_retrieval",
      ).length;
    };
    expect(await noRetrievalOf(recordTurn?.ref)).toBe(0);
    expect(await noRetrievalOf(bareTurn?.ref)).toBe(1);

    // The phone step above left the page narrow, where the graph groups a source's items.
    await page.setViewportSize({ width: 1280, height: 720 });
    await page.goto(
      `/projects/${records.projectId}/environments/${records.environmentId}/turns/${recordTurn?.ref}`,
    );
    const rows = page.getByTestId("turn-context").getByTestId("chunk-row");
    await expect(rows).toHaveCount(ids.length);
    for (const id of ids) {
      const row = page.locator(
        `[data-testid="chunk-row"][data-kind="record"][data-ref="${source}/${id}"]`,
      );
      await expect(row.getByTestId("chunk-document")).toHaveText(
        `${source} · ${id}`,
      );
    }
    // No `no_retrieval` mark in the turn: the summary has no "No retrieval" part.
    await expect(page.getByTestId("turn-summary")).not.toContainText(
      /No retrieval/,
    );

    await page.getByTestId("panel-tab-lineage").click();
    const graph = page.getByTestId("lineage-graph");
    await expect(graph).toBeVisible();
    await expect(
      graph.locator('[data-testid="graph-node"][data-kind="record"]'),
    ).toHaveCount(ids.length);
    for (const id of ids) {
      await expect(
        graph.locator(
          `[data-testid="graph-node"][data-kind="record"][data-ref="${source}/${id}"]`,
        ),
      ).toHaveCount(1);
    }

    // Data received: the records the tool read are "Record reads", received, with a date.
    const envPath = `/projects/${records.projectId}/environments/${records.environmentId}`;
    await page.goto(`${envPath}/data-received`);
    const recordReads = page.getByTestId("received-row-record_reads");
    await expect(recordReads).toHaveAttribute("data-state", "active");
    await expect(recordReads.getByTestId("received-state")).toHaveText(
      "receiving",
    );
    await expect(recordReads.getByTestId("received-last-seen")).not.toHaveText(
      "—",
    );
    // The figure counts every item, so Usage names it so.
    await page.goto(`${envPath}/usage`);
    await expect(
      page.getByTestId("card-delivered").getByTestId("card-title"),
    ).toHaveText("Items delivered");
  });
  // A tool that POSTs to an API and wrote a record: the turn lists its call under the tool with the
  // "write" mark, and Records says the last version written and by whom. Records reads a window
  // that ends now (30 days at most), so the spans are dated minutes ago, not in a fixed year.
  await test.step("operations in the turn and the writer in Records", async () => {
    const calls = await seed.emptyTenant("calls");
    const str = (key: string, value: string) => ({
      key,
      value: { stringValue: value },
    });
    const list = (key: string, values: string[]) => ({
      key,
      value: {
        arrayValue: { values: values.map((stringValue) => ({ stringValue })) },
      },
    });
    const base = BigInt(Date.now() - 10 * 60_000);
    const nano = (ms: number) => String((base + BigInt(ms)) * 1_000_000n);
    const trace = "7c".repeat(16);
    const span = (
      id: string,
      parent: string,
      name: string,
      kind: number,
      from: number,
      to: number,
      attributes: (ReturnType<typeof str> | ReturnType<typeof list>)[],
    ) => ({
      traceId: trace,
      spanId: id,
      parentSpanId: parent,
      name,
      kind,
      startTimeUnixNano: nano(from),
      endTimeUnixNano: nano(to),
      attributes,
      status: { code: 0 },
    });
    const identity = [str("user.id", "dave"), str("session.id", "conv-calls")];
    const res = await postTraces({ baseUrl: baseURL ?? "" }, calls.secret, {
      resourceSpans: [
        {
          resource: { attributes: [str("service.name", "orders-pipeline")] },
          scopeSpans: [
            {
              scope: { name: "ctxflow-otel" },
              spans: [
                span("7c00000000000001", "", "agent.turn", 1, 0, 9_000, [
                  ...identity,
                  str("gen_ai.operation.name", "invoke_agent"),
                  str("gen_ai.agent.name", "orders-pipeline"),
                ]),
                span(
                  "7c00000000000002",
                  "7c00000000000001",
                  "agent.tool_call",
                  1,
                  1_000,
                  3_000,
                  [
                    ...identity,
                    str("gen_ai.operation.name", "execute_tool"),
                    str("gen_ai.tool.name", "update_customer"),
                  ],
                ),
                span(
                  "7c00000000000003",
                  "7c00000000000002",
                  "POST",
                  3,
                  1_100,
                  1_220,
                  [
                    str("http.request.method", "POST"),
                    str("url.template", "/customers/{id}"),
                    str("server.address", "api.example.com"),
                  ],
                ),
                span(
                  "7c00000000000004",
                  "7c00000000000002",
                  "data.write",
                  1,
                  2_000,
                  2_050,
                  [
                    str("ctxflow.data.source", "customers"),
                    str("ctxflow.data.operation", "write"),
                    list("ctxflow.data.record_ids", ["1003"]),
                    list("ctxflow.data.record_versions", ["8"]),
                  ],
                ),
              ],
            },
          ],
        },
      ],
    });
    expect(res.status).toBe(200);
    const [callTurn] = await admin<{ ref: string }[]>`
      select distinct trace_id || '-' || span_id as ref from span
      where environment_id = ${calls.environmentId} and turn_kind = 'agent'`;
    expect(callTurn?.ref).toBeTruthy();
    const [callConversation] = await admin<{ ref: string | null }[]>`
      select conversation_ref as ref from span
      where environment_id = ${calls.environmentId} and turn_kind = 'agent'
        and trace_id || '-' || span_id = ${callTurn?.ref ?? ""}
      limit 1`;

    await seed.signIn(context, calls);
    await page.goto(
      `/projects/${calls.projectId}/environments/${calls.environmentId}/turns/${callTurn?.ref}`,
    );
    const post = page
      .getByTestId("operation")
      .and(page.locator('[data-protocol="http"][data-method="POST"]'));
    await expect(post).toHaveCount(1);
    await expect(post.getByTestId("operation-access")).toHaveAttribute(
      "data-access",
      "write",
    );
    await expect(post.getByTestId("operation-access")).toContainText("write");

    await page.goto(
      `/projects/${calls.projectId}/environments/${calls.environmentId}/records`,
    );
    const record = page.locator(
      '[data-testid="record-version-row"][data-record="customers/1003"]',
    );
    await expect(record).toHaveCount(1);
    await expect(record.getByTestId("record-last-written")).toHaveText("v8");
    await expect(record.getByTestId("record-writer")).toHaveText(
      "orders-pipeline",
    );

    // Data received: the POST is a call and the data.write a record write, both received with a
    // date; nothing read a record, so Record reads says never received.
    const envPath = `/projects/${calls.projectId}/environments/${calls.environmentId}`;
    await page.goto(`${envPath}/data-received`);
    for (const id of ["calls", "record_writes"]) {
      const row = page.getByTestId(`received-row-${id}`);
      await expect(row, id).toHaveAttribute("data-state", "active");
      await expect(row.getByTestId("received-last-seen"), id).not.toHaveText(
        "—",
      );
    }
    await expect(
      page
        .getByTestId("received-ingestion")
        .getByTestId("received-row-record_writes"),
    ).toHaveCount(1);
    await expect(
      page.getByTestId("received-agent").getByTestId("received-row-calls"),
    ).toHaveCount(1);
    await expect(page.getByTestId("received-row-record_reads")).toHaveAttribute(
      "data-state",
      "never_seen",
    );

    // Health and Usage name the delivered figure "items" (chunks and records).
    await page.goto(`${envPath}?tab=context`);
    await expect(
      page.getByTestId("context-items-per-turn").getByTestId("card-title"),
    ).toHaveText("Items per turn");

    // The trace id of the turn opens the turn: the URL becomes the conversation with the turn
    // selected.
    expect(callConversation?.ref).toBeTruthy();
    await page.goto(`${envPath}/turns/${trace}`);
    await expect(page).toHaveURL(
      `${envPath}/conversations/${callConversation?.ref}?view=detail&turn=${callTurn?.ref}`,
    );
    await expect(
      page
        .getByTestId("operation")
        .and(page.locator('[data-protocol="http"][data-method="POST"]')),
    ).toHaveCount(1);
    // A trace with no turn in the environment is still a 404.
    const missing = await page.goto(`${envPath}/turns/${"00".repeat(16)}`);
    expect(missing?.status()).toBe(404);
  });
});

test("a retrieved chunk in the chat opens its document, its provenance and its retrieval call", async ({
  page,
  context,
  seed,
  admin,
}) => {
  const tenant = await seed.ingestedTenant("ctxobs", {
    transform: shiftFixtureToNow,
  });
  await seed.signIn(context, tenant);

  // A third chunk of an answer that is not the first of its conversation (so not the one selected
  // on open), from another document than the chunks before it.
  const [picked] = await admin<{ trace: string; ref: string }[]>`
    with chunk as (
      select s.trace_id, s.conversation_key, s.started_at, d.rank,
        d.declared ->> 'ctxflow.source_id' as source
      from span_document d join span s on s.id = d.span_id
      where s.environment_id = ${tenant.environmentId})
    select c.trace_id as trace,
      (select a.trace_id || '-' || a.span_id from span a
        where a.environment_id = ${tenant.environmentId} and a.trace_id = c.trace_id
          and a.turn_kind = 'agent' limit 1) as ref
    from chunk c
    where c.rank = 2
      and c.source is distinct from (select f.source from chunk f
        where f.trace_id = c.trace_id and f.rank = 0 limit 1)
      and exists (select 1 from chunk e
        where e.conversation_key = c.conversation_key and e.started_at < c.started_at)
    order by c.trace_id limit 1`;
  const turn = picked;
  const chunks = await admin<
    {
      item: string;
      source: string;
      span_ref: string;
      span_name: string;
      conversation: string;
    }[]
  >`
    select distinct d.rank, d.item_ref as item, d.declared ->> 'ctxflow.source_id' as source,
      s.span_ref, s.name as span_name, s.conversation_ref as conversation
    from span_document d join span s on s.id = d.span_id
    where s.environment_id = ${tenant.environmentId} and s.trace_id = ${turn?.trace ?? ""}
    order by d.rank`;
  expect(chunks).toHaveLength(3);
  const chunk = chunks[2];
  expect(chunk?.source).not.toBe(chunks[0]?.source);

  const conversationUrl = `${environmentPath(tenant)}/conversations/${chunk?.conversation}`;
  /** Opens the chunk in the side panel of the chat and follows one of its links. */
  const follow = async (link: string) => {
    await page.goto(conversationUrl);
    await page
      .locator(`[data-testid="chat-turn"][data-turn="${turn?.ref}"]`)
      .getByTestId("chat-chunk")
      .nth(2)
      .click();
    await page.getByTestId("chat-opened").getByTestId(link).click();
  };

  await follow("chat-link-document");
  await expect(page.getByTestId("catalog-panel-title")).toHaveText(
    chunk?.source ?? "",
  );
  await expect(
    page.getByTestId("catalog-chunk-row").filter({ hasText: chunk?.item }),
  ).toHaveCount(1);

  await follow("chat-link-provenance");
  await expect(page.getByTestId(`turn-tab-${turn?.ref}`)).toHaveAttribute(
    "aria-current",
    "step",
  );
  await expect(
    page.locator(
      '[data-testid="graph-node"][data-kind="chunk"][aria-pressed="true"]',
    ),
  ).toHaveAttribute("data-ref", chunk?.item ?? "");

  await follow("chat-link-trace");
  await expect(
    page.locator('[data-testid="trace-timeline-row"][aria-current="true"]'),
  ).toHaveAttribute("data-span-ref", chunk?.span_ref ?? "");
  await expect(page.getByTestId("span-detail")).toContainText(
    chunk?.span_name ?? "",
  );
});

test("Show original opens the complete stored value of a text the chat took out of it", async ({
  page,
  context,
  seed,
  baseURL,
}) => {
  const tenant = await seed.emptyTenant("original");
  await seed.signIn(context, tenant);
  const question =
    '{"messages":[{"role":"user","content":"How long are VPN keys valid?"}]}';
  const answer =
    '[{"role":"assistant","parts":[{"type":"text","content":"Sixty days."}],"finish_reason":"stop"}]';
  const at = BigInt(Date.now() - 60_000) * 1_000_000n;
  const text = (key: string, value: string) => ({
    key,
    value: { stringValue: value },
  });
  const res = await postTraces({ baseUrl: baseURL ?? "" }, tenant.secret, {
    resourceSpans: [
      {
        resource: { attributes: [text("service.name", "original")] },
        scopeSpans: [
          {
            scope: { name: "e2e.original" },
            spans: [
              {
                traceId: "ab".repeat(16),
                spanId: "cd".repeat(8),
                name: "agent",
                startTimeUnixNano: String(at),
                endTimeUnixNano: String(at + 1_000_000n),
                attributes: [
                  text("openinference.span.kind", "AGENT"),
                  text("session.id", "original-session"),
                  text("input.value", question),
                  text("gen_ai.output.messages", answer),
                ],
              },
            ],
          },
        ],
      },
    ],
  });
  expect(res.status).toBe(200);

  await page.goto(`${environmentPath(tenant)}/conversations`);
  await page.getByTestId("conversation-link").click();
  // The chat has the text alone.
  const asked = page.getByTestId("chat-question");
  const answered = page.getByTestId("chat-answer");
  await expect(asked).toContainText("How long are VPN keys valid?");
  await expect(asked).not.toContainText("messages");
  await expect(answered).toContainText("Sixty days.");
  await expect(answered).not.toContainText("finish_reason");

  // The panel has the whole value: the same characters in the same order. Only the layout of the
  // JSON may differ, so white space is left out of the comparison.
  const bare = (value: string) => value.replace(/\s/g, "");
  const original = page.getByTestId("chat-opened-original").locator("pre");
  for (const [side, stored] of [
    [asked, question],
    [answered, answer],
  ] as const) {
    await side.getByTestId("chat-original").click();
    await expect
      .poll(async () => bare((await original.allTextContents()).join("")))
      .toBe(bare(stored));
    await page.getByTestId("chat-back").click();
  }
});

/** Chunks the search of {@link selectionTurn} returns. */
const RETRIEVED = [1, 2, 3, 4, 5, 6, 7, 8].map((i) => `doc-chunk-${i}`);

/** Span ids of the search and of the two selection steps of {@link selectionTurn}. */
const SEARCH_STEP = "0000000000000002";
const RERANK_STEP = "0000000000000003";
const DECIDE_STEP = "0000000000000004";

/**
 * One OTLP/JSON request: a turn whose search returns the 8 chunks of {@link RETRIEVED}, whose
 * reranker receives them all and keeps 3, and whose decision step receives those 3 and keeps 2.
 */
function selectionTurn(): unknown {
  const start = BigInt(Date.now() - 60_000) * 1_000_000n;
  const second = 1_000_000_000n;
  const text = (value: string) => ({ stringValue: value });
  const list = (values: string[]) => ({
    arrayValue: { values: values.map(text) },
  });
  const span = (
    spanId: string,
    name: string,
    fromSecond: bigint,
    seconds: bigint,
    attributes: Record<string, unknown>,
    parentSpanId?: string,
  ) => ({
    traceId: "7a".repeat(16),
    spanId,
    parentSpanId,
    name,
    kind: 1,
    startTimeUnixNano: String(start + fromSecond * second),
    endTimeUnixNano: String(start + (fromSecond + seconds) * second),
    attributes: Object.entries(attributes).map(([key, value]) => ({
      key,
      value,
    })),
    status: { code: 0 },
  });
  const agent = "0000000000000001";
  return {
    resourceSpans: [
      {
        resource: {
          attributes: [{ key: "service.name", value: text("selection-agent") }],
        },
        scopeSpans: [
          {
            spans: [
              span(agent, "agent.turn", 0n, 9n, {
                "openinference.span.kind": text("AGENT"),
                "gen_ai.conversation.id": text("conv-selection"),
              }),
              span(
                SEARCH_STEP,
                "search_docs",
                1n,
                1n,
                {
                  "openinference.span.kind": text("RETRIEVER"),
                  "ctxflow.retrieval.item_ids": list(RETRIEVED),
                },
                agent,
              ),
              span(
                RERANK_STEP,
                "rerank",
                3n,
                1n,
                {
                  "ctxflow.tool.kind": text("rerank"),
                  "ctxflow.selection.name": text("cross-encoder"),
                  "ctxflow.selection.reason": text("low relevance score"),
                  "ctxflow.selection.input_ids": list(RETRIEVED),
                  "ctxflow.retrieval.item_ids": list(RETRIEVED.slice(0, 3)),
                },
                agent,
              ),
              span(
                DECIDE_STEP,
                "decide",
                5n,
                1n,
                {
                  "ctxflow.tool.kind": text("select"),
                  "ctxflow.selection.name": text("policy-filter"),
                  "ctxflow.selection.reason": text("outside the asked policy"),
                  "ctxflow.selection.input_ids": list(RETRIEVED.slice(0, 3)),
                  "ctxflow.retrieval.item_ids": list(RETRIEVED.slice(0, 2)),
                },
                agent,
              ),
            ],
          },
        ],
      },
    ],
  };
}

test("a turn with a reranker shows what each step kept and left out", async ({
  page,
  context,
  seed,
  baseURL,
}) => {
  const tenant = await seed.emptyTenant("selection");
  const sent = await postTraces(
    { baseUrl: baseURL! },
    tenant.secret,
    selectionTurn(),
  );
  expect(sent.status).toBe(200);
  await seed.signIn(context, tenant);
  await page.goto(
    `/projects/${tenant.projectId}/environments/${tenant.environmentId}/conversations`,
  );
  await page.getByTestId("conversation-link").click();
  await page.getByTestId("conversation-tab-detail").click();
  const delivered = page.getByTestId("delivered-list");
  const chunk = (ref: string) =>
    page.locator(`[data-testid="chunk-row"][data-ref="${ref}"]`);
  const group = (step: string) =>
    page.locator(`[data-testid="selection-group"][data-step="${step}"]`);

  await test.step("trail: search, steps in the order applied, delivered (rule 1)", async () => {
    const stops = page.getByTestId("selection-trail").locator("[data-step]");
    await expect(stops).toHaveCount(4);
    const expected = [
      { testId: "search-stop", step: SEARCH_STEP, figure: "8" },
      { testId: "selection-step", step: RERANK_STEP, figure: "\u22125" },
      { testId: "selection-step", step: DECIDE_STEP, figure: "\u22121" },
      { testId: "delivered-stop", step: "delivered", figure: "2" },
    ];
    for (const [index, { testId, step, figure }] of expected.entries()) {
      const stop = stops.nth(index);
      await expect(stop).toHaveAttribute("data-testid", testId);
      await expect(stop).toHaveAttribute("data-step", step);
      await expect(stop.getByTestId("stop-figure")).toHaveText(figure);
    }
    await expect(stops.nth(1)).toContainText("cross-encoder");
    await expect(stops.nth(2)).toContainText("policy-filter");
  });

  await test.step("summary counts each item once (rule 2)", async () => {
    await expect(page.getByTestId("turn-summary")).toHaveText(
      "8 retrieved, 2 delivered",
    );
  });

  await test.step("delivered chunks (rule 3)", async () => {
    await expect(delivered.getByTestId("chunk-row")).toHaveCount(2);
    for (const ref of RETRIEVED.slice(0, 2)) {
      await expect(delivered.locator(`[data-ref="${ref}"]`)).toBeVisible();
      await expect(chunk(ref)).toHaveAttribute("data-delivery", "delivered");
      await expect(chunk(ref).getByTestId("chunk-not-delivered")).toHaveCount(
        0,
      );
      await expect(
        chunk(ref).getByTestId("chunk-toggle"),
      ).not.toHaveAccessibleName(/not delivered/i);
    }
  });

  /** A discarded chunk says so on screen and in the accessible name of its row (rule 3). */
  const expectDiscarded = async (step: string, refs: string[]) => {
    const rows = group(step).getByTestId("chunk-row");
    await expect(rows).toHaveCount(refs.length);
    for (const ref of refs) {
      await expect(chunk(ref)).toHaveAttribute("data-delivery", "discarded");
      await expect(chunk(ref).getByTestId("chunk-not-delivered")).toBeVisible();
      await expect(chunk(ref).getByTestId("chunk-toggle")).toHaveAccessibleName(
        /not delivered/i,
      );
    }
  };

  await test.step("one group per step, with what it left out and why (rule 3)", async () => {
    await expect(page.getByTestId("selection-group")).toHaveCount(2);
    await expect(group(RERANK_STEP)).toContainText("cross-encoder");
    await expect(
      group(RERANK_STEP).getByTestId("selection-detail"),
    ).toContainText("5 chunks, low relevance score");
    await expect(group(DECIDE_STEP)).toContainText("policy-filter");
    await expect(
      group(DECIDE_STEP).getByTestId("selection-detail"),
    ).toContainText("1 chunk, outside the asked policy");
  });

  await test.step("a closed group opens and closes (rule 3)", async () => {
    const toggle = group(RERANK_STEP).getByTestId("discarded-toggle");
    const rows = group(RERANK_STEP).getByTestId("chunk-row");
    await expect(toggle).toHaveAttribute("aria-expanded", "false");
    await expect(rows).toHaveCount(0);
    await toggle.click();
    await expect(toggle).toHaveAttribute("aria-expanded", "true");
    await expectDiscarded(RERANK_STEP, RETRIEVED.slice(3));
    await toggle.click();
    await expect(toggle).toHaveAttribute("aria-expanded", "false");
    await expect(rows).toHaveCount(0);
  });

  // Which groups start open is not part of the spec: open this one only if it is closed.
  await test.step("what the decision step left out (rule 3)", async () => {
    const toggle = group(DECIDE_STEP).getByTestId("discarded-toggle");
    if ((await toggle.getAttribute("aria-expanded")) === "false") {
      await toggle.click();
    }
    await expectDiscarded(DECIDE_STEP, RETRIEVED.slice(2, 3));
  });
});

test("the Tools section of a turn with no tool call says so, in an environment that has tool spans", async ({
  page,
  context,
  seed,
  admin,
}) => {
  const tenant = await seed.ingestedTenant("ctxobs", {
    transform: shiftFixtureToNow,
  });
  // The turns of the environment and whether a span of their trace is a tool call.
  const turns = await admin<{ ref: string; called: boolean }[]>`
    select ref, bool_or(called) as called from (
      select distinct on (a.trace_id, a.span_id) a.trace_id || '-' || a.span_id as ref,
        exists (select 1 from span t where t.environment_id = a.environment_id
          and t.trace_id = a.trace_id and t.tool_name is not null) as called
      from span a
      where a.environment_id = ${tenant.environmentId} and a.turn_kind = 'agent'
      order by a.trace_id, a.span_id, a.seq desc) x
    group by ref order by ref`;
  const withCall = turns.find((t) => t.called);
  const withoutCall = turns.find((t) => !t.called);
  expect(withCall).toBeDefined();
  expect(withoutCall).toBeDefined();
  await seed.signIn(context, tenant);
  const turnPath = (ref: string | undefined) =>
    `/projects/${tenant.projectId}/environments/${tenant.environmentId}/turns/${ref}`;

  // State C (AC-1): the environment has tool spans and this turn has no call.
  await page.goto(turnPath(withoutCall?.ref));
  const none = page.getByTestId("turn-tools-none");
  await expect(none).toBeVisible();
  await expect(none).toContainText("No tool spans in this turn.");
  await expect(none).toContainText(
    "If the agent called a tool, its library did not send a span for it.",
  );
  const link = none.getByRole("link", { name: /How to instrument tools/ });
  await expect(link).toHaveAttribute(
    "href",
    "https://docs.ctxflow.sh/instrument/agent-turns/#tool-calls-signal-s3",
  );
  await expect(page.getByTestId("unavailable-tools")).toHaveCount(0);

  // State B (AC-2): a turn with a call still lists it, with no notice.
  await page.goto(turnPath(withCall?.ref));
  const tools = page.getByTestId("turn-tools");
  await expect(tools.getByTestId("call-row").first()).toBeVisible();
  await expect(page.getByTestId("turn-tools-none")).toHaveCount(0);
  await expect(page.getByTestId("unavailable-tools")).toHaveCount(0);
});

test("the turn header of a turn with no agent shows Unknown agent", async ({
  page,
  context,
  seed,
  baseURL,
}) => {
  const tenant = await seed.emptyTenant("no-agent");
  const traceId = "5b".repeat(16);
  const spanId = "5b00000000000001";
  const now = BigInt(Date.now());
  // No agent id or name, but a service name: the service is never the agent.
  const sent = await postTraces({ baseUrl: baseURL! }, tenant.secret, {
    resourceSpans: [
      {
        resource: {
          attributes: [
            { key: "service.name", value: { stringValue: "billing-api" } },
          ],
        },
        scopeSpans: [
          {
            spans: [
              {
                traceId,
                spanId,
                name: "agent.turn",
                kind: 1,
                startTimeUnixNano: String((now - 60_000n) * 1_000_000n),
                endTimeUnixNano: String((now - 50_000n) * 1_000_000n),
                attributes: [
                  {
                    key: "openinference.span.kind",
                    value: { stringValue: "AGENT" },
                  },
                  {
                    key: "gen_ai.conversation.id",
                    value: { stringValue: "conv-no-agent" },
                  },
                ],
                status: { code: 0 },
              },
            ],
          },
        ],
      },
    ],
  });
  expect(sent.status).toBe(200);
  await seed.signIn(context, tenant);
  await page.goto(
    `/projects/${tenant.projectId}/environments/${tenant.environmentId}/turns/${traceId}-${spanId}`,
  );
  // AC-4: turn header
  const meta = page.getByTestId("conversation-meta");
  await expect(meta).toContainText("Unknown agent");
  await expect(meta).not.toContainText("billing-api");
  // AC-4: Conversations list row
  await page.goto(
    `/projects/${tenant.projectId}/environments/${tenant.environmentId}/conversations`,
  );
  const row = page.getByTestId("conversation-row").first();
  await expect(row).toBeVisible();
  await expect(row.getByTestId("conversation-secondary")).toContainText(
    "Unknown agent",
  );
  await expect(row).not.toContainText("billing-api");
  // AC-4: agent filter lists no agent (only "All agents"), never the service
  await page.getByTestId("filter-agent").click();
  await expect(page.getByTestId("filter-agent-all")).toBeVisible();
  await expect(page.locator('[data-testid^="filter-agent-"]')).toHaveCount(1);
  await expect(page.getByText("billing-api")).toHaveCount(0);
});
