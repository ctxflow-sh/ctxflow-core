import { randomBytes } from "node:crypto";
import { once } from "node:events";
import { createServer } from "node:http";
import type { Page } from "@playwright/test";
import { postTraces } from "./support/harness.ts";
import { openAllScores } from "./support/turns.ts";
import { expect, test } from "./fixtures.ts";

const VALID_REASON = "The retrieved text supports the answer";

/** Six turns, each with a question that only it has, an answer and the text it retrieved. */
const TURNS = [
  "refund",
  "shipping",
  "warranty",
  "payment",
  "privacy",
  "support",
].map((topic) => ({
  question: `What is the ${topic} policy of the store?`,
  answer: `The ${topic} policy lasts thirty days.`,
  context: `Policy document: the ${topic} policy lasts thirty days.`,
}));
/** The turn whose verdict is outside the schema. */
const BAD_QUESTION = TURNS[1].question;

/** The second of the two models the provider offers, so that a default cannot pass for a pick. */
const PICKED_MODEL = "picked-model";

/**
 * A model server that speaks the OpenAI chat completions format. It keeps every request, answers
 * those of the first group of turns of a run (a run judges them in groups of four) and holds the
 * others until the test lets them go. With `verdictOf` it gives that verdict and holds nothing.
 */
async function startFakeModel(verdictOf?: (body: string) => object) {
  const requests: string[] = [];
  const held: (() => void)[] = [];
  const firstGroup = new Set<string>();
  let open = verdictOf !== undefined;
  const server = createServer((req, res) => {
    let body = "";
    req.setEncoding("utf8");
    req.on("data", (chunk: string) => (body += chunk));
    req.on("end", () => {
      if (req.method === "GET" && req.url?.endsWith("/models")) {
        res.writeHead(200, { "content-type": "application/json" }).end(
          JSON.stringify({
            object: "list",
            data: ["first-model", PICKED_MODEL].map((id) => ({
              id,
              object: "model",
            })),
          }),
        );
        return;
      }
      if (!req.url?.endsWith("/chat/completions")) {
        res.writeHead(404).end();
        return;
      }
      requests.push(body);
      const content = JSON.stringify(
        verdictOf?.(body) ??
          (body.includes(BAD_QUESTION)
            ? { reason: "outside the schema", value: "perhaps" }
            : { reason: VALID_REASON, value: 0.75 }),
      );
      const answer = () => {
        res.writeHead(200, { "content-type": "application/json" }).end(
          JSON.stringify({
            id: "chatcmpl-fake",
            object: "chat.completion",
            created: 1,
            model: PICKED_MODEL,
            choices: [
              {
                index: 0,
                finish_reason: "stop",
                message: { role: "assistant", content },
              },
            ],
            usage: {
              prompt_tokens: 100,
              completion_tokens: 10,
              total_tokens: 110,
            },
          }),
        );
      };
      const question =
        TURNS.find((turn) => body.includes(turn.question))?.question ?? "";
      if (firstGroup.size < 4) firstGroup.add(question);
      if (open || firstGroup.has(question)) answer();
      else held.push(answer);
    });
  });
  server.listen(0, "127.0.0.1");
  await once(server, "listening");
  const address = server.address();
  const port = typeof address === "object" && address ? address.port : 0;
  return {
    address: `127.0.0.1:${port}`,
    baseUrl: `http://127.0.0.1:${port}/v1`,
    requests,
    /** Answers every held request and stops holding. */
    releaseAll: () => {
      open = true;
      held.splice(0).forEach((answer) => answer());
    },
    close: () => {
      server.closeAllConnections();
      server.close();
    },
  };
}

/**
 * One trace per turn: an agent span and, under it, the retrieval that returned its context. With
 * `session` the turns are one conversation, in their order.
 */
function turnTraces(turns = TURNS, session?: string) {
  const now = BigInt(Date.now() - 60_000) * 1_000_000n;
  const text = (key: string, value: string) => ({
    key,
    value: { stringValue: value },
  });
  const spans = turns.flatMap((turn, position) => {
    const traceId = randomBytes(16).toString("hex");
    const rootId = randomBytes(8).toString("hex");
    const times = {
      startTimeUnixNano: String(now + BigInt(position) * 1_000_000_000n),
      endTimeUnixNano: String(
        now + BigInt(position) * 1_000_000_000n + 500_000_000n,
      ),
    };
    return [
      {
        traceId,
        spanId: rootId,
        name: "agent",
        ...times,
        status: { code: 1 },
        attributes: [
          text("openinference.span.kind", "AGENT"),
          text("input.value", turn.question),
          text("output.value", turn.answer),
          ...(session === undefined ? [] : [text("session.id", session)]),
        ],
      },
      {
        traceId,
        spanId: randomBytes(8).toString("hex"),
        parentSpanId: rootId,
        name: "retrieve",
        ...times,
        status: { code: 1 },
        attributes: [
          text("openinference.span.kind", "RETRIEVER"),
          text("input.value", turn.question),
          text("retrieval.documents.0.document.id", "policy"),
          text("retrieval.documents.0.document.content", turn.context),
        ],
      },
    ];
  });
  return {
    resourceSpans: [
      {
        resource: { attributes: [text("service.name", "judged")] },
        scopeSpans: [{ scope: { name: "e2e.judge" }, spans }],
      },
    ],
  };
}

/** Sends a request of the web app's API as the signed-in person and returns its body. */
async function post<T>(
  page: Page,
  baseUrl: string,
  path: string,
  data: unknown,
): Promise<T> {
  const res = await page.request.post(`/api/v1${path}`, {
    data,
    headers: { origin: baseUrl },
  });
  expect(res.ok(), `POST ${path} -> ${await res.text()}`).toBe(true);
  return (await res.json()) as T;
}

test("a person launches a judge, sees the run end and reads the score of a turn", async ({
  page,
  context,
  seed,
  baseURL,
}) => {
  const server = baseURL ?? "";
  const tenant = await seed.emptyTenant("judge-run");
  await seed.signIn(context, tenant);
  // A project created through the API has the built-in judges.
  const project = await post<{ id: string }>(page, server, "/projects", {
    name: "judged",
  });
  const environments = (await (
    await page.request.get(`/api/v1/projects/${project.id}/environments`)
  ).json()) as { id: string }[];
  const projectPath = `/projects/${project.id}`;
  const environmentPath = `${projectPath}/environments/${environments[0].id}`;
  const key = await post<{ secret: string }>(
    page,
    server,
    `${environmentPath}/api-keys`,
    { name: "e2e" },
  );
  expect(
    (await postTraces({ baseUrl: server }, key.secret, turnTraces())).status,
  ).toBe(200);

  const model = await startFakeModel();
  try {
    await post(page, server, `${projectPath}/llm-connections`, {
      name: "local model",
      provider: "openai_compatible",
      baseUrl: model.baseUrl,
      apiKey: "any-key",
    });

    await page.goto(`${environmentPath}/evals`);
    await page.getByTestId("evals-tab-evaluators").click();
    await page
      .locator('[data-testid="judge-row"][data-judge="groundedness"]')
      .getByTestId("judge-row-run")
      .click();
    const dialog = page.getByTestId("judge-run-dialog");
    // The model is picked in the list of the models of the connection.
    await dialog.getByTestId("judge-run-model").click();
    await page
      .getByTestId("judge-run-model-option")
      .filter({ hasText: PICKED_MODEL })
      .click();

    // Before the launch: how many turns, where they go and what leaves; nothing has left yet.
    await expect(dialog.getByTestId("judge-run-turns")).toContainText("6");
    await expect(dialog).toContainText(
      new RegExp(`${model.address}|OpenAI.compatible`, "i"),
    );
    await expect(dialog.getByTestId("judge-run-disclosure")).toContainText(
      /question|text/i,
    );
    expect(model.requests).toHaveLength(0);
    await dialog.getByTestId("judge-run-launch").click();

    // The run advances and ends on the open page, with no reload.
    const status = page.getByTestId("judge-run-status");
    const progress = page.getByTestId("judge-run-progress");
    await expect(progress).toContainText("4 of 6 turns", { timeout: 30_000 });
    await expect(status).toHaveAttribute("data-status", "running");
    model.releaseAll();
    await expect(status).toHaveAttribute("data-status", "completed", {
      timeout: 30_000,
    });
    await expect(progress).toContainText("6 of 6 turns");
    await expect(page.getByTestId("judge-run-scored")).toHaveText(/^\D*5\D*$/);
    await expect(page.getByTestId("judge-run-failed")).toHaveText(/^\D*1\D*$/);
    // The reason of the failure is in words, not the code of the API.
    const reasons = page.getByTestId("judge-run-reasons");
    await expect(reasons).toContainText(/answer/i);
    await expect(reasons).not.toContainText("invalid_answer");

    // Every request asked for the picked model.
    const asked = model.requests.map(
      (body) => (JSON.parse(body) as { model: string }).model,
    );
    expect(new Set(asked)).toEqual(new Set([PICKED_MODEL]));

    // Every turn's question reached the model in the prompt.
    for (const turn of TURNS) {
      expect(model.requests.some((body) => body.includes(turn.question))).toBe(
        true,
      );
    }

    // One scored turn shows the value, the source judge and the reason: the value in the tab
    // Scores of its conversation, the reason in the side panel of Chat.
    await page
      .locator('[data-testid="judge-run-turn"][data-status="scored"]')
      .first()
      .getByTestId("judge-run-turn-link")
      .click();
    await page.getByTestId("conversation-tab-scores").click();
    const judged = page.locator(
      '[data-testid="score-by-author"][data-source="judge"]',
    );
    await expect(judged.first().getByTestId("score-value")).toContainText(
      "0.75",
    );
    await page
      .getByTestId("scores-answer")
      .filter({ has: judged })
      .first()
      .getByTestId("scores-answer-link")
      .click();
    const score = (await openAllScores(page)).locator(
      '[data-testid="score-row"][data-source="judge"]',
    );
    await expect(score).toHaveCount(1);
    await expect(score.getByTestId("score-value")).toContainText("0.75");
    await expect(score.getByTestId("score-comment")).toContainText(
      VALID_REASON,
    );
  } finally {
    model.releaseAll();
    model.close();
  }
});

/**
 * A conversation of five answers. `judge` is the verdict the model gives to each (none for the
 * last, whose verdict is outside the schema); `people`, `api` and `endUser` are what the others
 * give. People and judge are 0.5 or more apart on the first, third and fourth answer only: on the
 * second one person is, but not the average of the two.
 */
const SCORED = [
  {
    judge: 1,
    people: [{ groundedness: 0.25, like: true }],
    api: 0.9,
    endUser: true,
  },
  {
    judge: 0.75,
    people: [{ groundedness: 0 }, { groundedness: 1 }],
    endUser: false,
  },
  { judge: 1, people: [{ groundedness: 0.5, like: true }], api: 0.5 },
  { judge: 0.25, people: [{ groundedness: 0.75, like: false }] },
  { people: [] },
].map((scores, position) => ({
  ...scores,
  question: `Question number ${position + 1} about the store?`,
  answer: `Answer number ${position + 1}.`,
  context: `Policy document marked M${position + 1}M.`,
}));

test("the tab Scores sums up each kind of author and can list only the answers with scores", async ({
  page,
  context,
  seed,
  baseURL,
}) => {
  const server = baseURL ?? "";
  const tenant = await seed.emptyTenant("score-figures");
  await seed.signIn(context, tenant);
  const project = await post<{ id: string }>(page, server, "/projects", {
    name: "figures",
  });
  const get = async <T>(path: string) =>
    (await (await page.request.get(`/api/v1${path}`)).json()) as T;
  const projectPath = `/projects/${project.id}`;
  const environments = await get<{ id: string }[]>(
    `${projectPath}/environments`,
  );
  const environmentPath = `${projectPath}/environments/${environments[0].id}`;
  const key = await post<{ secret: string }>(
    page,
    server,
    `${environmentPath}/api-keys`,
    { name: "e2e" },
  );
  const body = turnTraces(SCORED, "figures-session");
  const traceIds = body.resourceSpans[0].scopeSpans[0].spans
    .filter((span) => span.name === "agent")
    .map((span) => span.traceId);
  expect((await postTraces({ baseUrl: server }, key.secret, body)).status).toBe(
    200,
  );

  // The judge scores the five answers.
  const model = await startFakeModel((request) => {
    const scored = SCORED.find((turn) => request.includes(turn.context));
    return { reason: VALID_REASON, value: scored?.judge ?? "perhaps" };
  });
  try {
    const connection = await post<{ id: string }>(
      page,
      server,
      `${projectPath}/llm-connections`,
      {
        name: "local model",
        provider: "openai_compatible",
        baseUrl: model.baseUrl,
        apiKey: "any-key",
      },
    );
    const evaluators = await get<{ id: string; name: string }[]>(
      `${projectPath}/evaluators`,
    );
    const run = await post<{ id: string }>(
      page,
      server,
      `${environmentPath}/evaluator-runs`,
      {
        evaluatorId: evaluators.find((e) => e.name === "groundedness")?.id,
        connectionId: connection.id,
        model: PICKED_MODEL,
        filter: {},
      },
    );
    await expect
      .poll(
        async () =>
          (
            await get<{ status: string }>(
              `${environmentPath}/evaluator-runs/${run.id}`,
            )
          ).status,
        { timeout: 30_000 },
      )
      .toBe("completed");
  } finally {
    model.close();
  }

  // The application and the end user send theirs with the ingest key.
  const sent = SCORED.flatMap((turn, position) => [
    ...(turn.api === undefined
      ? []
      : [
          {
            traceId: traceIds[position],
            field: "groundedness",
            number: turn.api,
            source: "api",
          },
        ]),
    ...(turn.endUser === undefined
      ? []
      : [
          {
            traceId: traceIds[position],
            field: "rating",
            like: turn.endUser,
            source: "end_user",
          },
        ]),
  ]);
  const accepted = await fetch(`${server}/v1/scores`, {
    method: "POST",
    headers: {
      "content-type": "application/json",
      authorization: `Bearer ${key.secret}`,
    },
    body: JSON.stringify({ scores: sent }),
  });
  expect(await accepted.json()).toEqual({ accepted: sent.length, errors: [] });

  // Two people annotate.
  for (const [person, name] of ["first", "second"].entries()) {
    await context.clearCookies();
    await seed.signIn(
      context,
      tenant,
      `${name}-${tenant.tenantId}@example.test`,
      "member",
    );
    for (const [position, turn] of SCORED.entries()) {
      const given = turn.people[person];
      if (given === undefined) continue;
      await post(page, server, `${environmentPath}/scores`, {
        traceId: traceIds[position],
        scores: [
          { field: "groundedness", number: given.groundedness },
          ...("like" in given ? [{ field: "rating", like: given.like }] : []),
        ],
      });
    }
  }

  await page.goto(`${environmentPath}/conversations`);
  await page.getByTestId("conversation-link").click();
  await page.getByTestId("conversation-tab-scores").click();

  const row = (field: string) =>
    page.locator(`[data-testid="scores-summary-row"][data-field="${field}"]`);
  const cell = (field: string, source: string) =>
    row(field).locator(
      `[data-testid="scores-summary-cell"][data-source="${source}"]`,
    );
  await expect(page.getByTestId("scores-answered")).toContainText(
    "4 of 5 answers have a score",
  );
  // People: (0.25 + 0 + 1 + 0.5 + 0.75) / 5. Judge: (1 + 0.75 + 1 + 0.25) / 4.
  await expect(cell("groundedness", "human")).toHaveText(
    /^\s*0\.50\s*4 answers\s*$/,
  );
  await expect(cell("groundedness", "judge")).toHaveText(
    /^\s*0\.75\s*4 answers\s*$/,
  );
  await expect(cell("groundedness", "api")).toHaveText(
    /^\s*0\.70\s*2 answers\s*$/,
  );
  await expect(cell("groundedness", "end_user")).toHaveText(/^\s*None\s*$/);
  await expect(row("groundedness")).toContainText(
    "People and judge differ on 3 answers",
  );
  await expect(cell("rating", "human")).toHaveText(
    /^\s*2 likes, 1 dislike\s*3 answers\s*$/,
  );
  await expect(cell("rating", "end_user")).toHaveText(
    /^\s*1 like, 1 dislike\s*2 answers\s*$/,
  );
  await expect(cell("rating", "judge")).toHaveText(/^\s*None\s*$/);
  await expect(cell("rating", "api")).toHaveText(/^\s*None\s*$/);
  await expect(row("rating")).not.toContainText("differ");

  // Every answer is listed; with "Only answers with scores", the one with none leaves.
  const answers = page.getByTestId("scores-answer");
  const unscored = answers.and(page.locator(`[data-turn^="${traceIds[4]}-"]`));
  await expect(answers).toHaveCount(5);
  await expect(unscored).toHaveCount(1);
  await page.getByTestId("scores-only").click();
  await expect(answers).toHaveCount(4);
  await expect(unscored).toHaveCount(0);
  await page.getByTestId("scores-only").click();
  await expect(answers).toHaveCount(5);
});
