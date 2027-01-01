package harness

import (
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"
)

// ReadIDs are the ids a read case is built from. The cases of another organization reuse the shape with its own ids.
type ReadIDs struct {
	ProjectID string
	// Env is the environment of the chunk scenario (conversations, turns, traces, pipelines, omissions).
	Env string
	// RecordEnv is the environment of the record scenario, ActionEnv the one of the action scenario.
	RecordEnv, ActionEnv                       string
	ConversationRef, TurnRef, TraceRef, RunRef string
	// LedgerHash is the hash of the first ledger event of Env; the case falls back to a well-formed unknown hash.
	LedgerHash string
	// VerificationID is a verification of the chain of Env that has ended.
	VerificationID string
	// QueueID is an annotation queue of Env that holds one item.
	QueueID string
	// ConnectionID is a model connection of the project.
	ConnectionID string
	// EvaluatorID is an evaluator of the project, and EvalRunID a run of it over Env that has ended.
	EvaluatorID, EvalRunID string
	// PromptID is a prompt of the project, published in Env.
	PromptID string
	// AlertRuleID is an alert rule of Env, disabled, with one closed episode.
	AlertRuleID string
	// ChannelID is an alert channel of the project.
	ChannelID string
}

// ReadCase is one read procedure of the API with a request that answers 200 over the scenarios.
type ReadCase struct {
	// OperationID is the operationId of the API, and the MCP tool name when MCP is true.
	OperationID string
	Method      string
	// Template is the path under /api/v1 with {name} markers.
	Template string
	// Args are the path parameters, query parameters and body fields in one flat object (the MCP arguments).
	Args map[string]string
	// MCP is the x-mcp-expose of the operation.
	MCP bool
	// AdminOnly is true when only an owner or an admin may call it (the others get 403).
	AdminOnly bool
	// NoViewer is true when a viewer may not call it (403).
	NoViewer bool
	// Scoped is true when the case names an environment or a project of the organization (a foreign id answers 404).
	Scoped bool
}

var placeholder = regexp.MustCompile(`\{(\w+)\}`)

// Request is the path with the parameters filled in and, for a POST, the rest of the arguments as the body; for a
// GET the rest is the query.
func (c ReadCase) Request() (path string, body any) {
	used := map[string]bool{}
	path = placeholder.ReplaceAllStringFunc(c.Template, func(m string) string {
		name := m[1 : len(m)-1]
		used[name] = true
		return url.PathEscape(c.Args[name])
	})
	rest := url.Values{}
	fields := map[string]string{}
	for k, v := range c.Args {
		if !used[k] {
			rest.Set(k, v)
			fields[k] = v
		}
	}
	if c.Method == http.MethodPost {
		return "/api/v1" + path, fields
	}
	if query := rest.Encode(); query != "" {
		path += "?" + query
	}
	return "/api/v1" + path, nil
}

// adminOnly marks a case as one that only an owner or an admin may call.
func adminOnly(c ReadCase) ReadCase {
	c.AdminOnly = true
	return c
}

// noViewer marks a case as one that a viewer may not call.
func noViewer(c ReadCase) ReadCase {
	c.NoViewer = true
	return c
}

// readArgs makes the arguments of a case: the pairs name, value, with environmentId first.
func readArgs(env string, pairs ...string) map[string]string {
	args := map[string]string{}
	if env != "" {
		args["environmentId"] = env
	}
	for i := 0; i+1 < len(pairs); i += 2 {
		args[pairs[i]] = pairs[i+1]
	}
	return args
}

// ranged adds the window of both days to the arguments.
func ranged(args map[string]string) map[string]string {
	args["from"], args["to"] = rangeFrom, rangeTo
	return args
}

// scoreFrom and scoreTo are a window around the run: a score is dated by the server when it is written, and the answers
// of two calls are only equal with both ends given.
var (
	scoreFrom = time.Now().UTC().Add(-24 * time.Hour).Format(time.RFC3339)
	scoreTo   = time.Now().UTC().Add(48 * time.Hour).Format(time.RFC3339)
)

// ReadCases is every read procedure of the API under the active organization, with the ids of ids. The reads that
// other blocks own are not here: invitation preview, deleted lists and delete impacts, credential lists, license, OAuth,
// demo agent, instance reads. searchEndUser is a POST read.
func ReadCases(ids ReadIDs) []ReadCase {
	const env = "/environments/{environmentId}"
	get := func(op, template string, mcp bool, args map[string]string) ReadCase {
		return ReadCase{OperationID: op, Method: http.MethodGet, Template: template, Args: args, MCP: mcp, Scoped: true}
	}
	ledgerHash := ids.LedgerHash
	if ledgerHash == "" {
		ledgerHash = strings.Repeat("0", 64)
	}
	return []ReadCase{
		get("getEnvironmentHealth", env+"/health", true, ranged(readArgs(ids.Env))),
		get("getEnvironmentMetrics", env+"/metrics", true, ranged(readArgs(ids.Env))),
		get("getTurnMetrics", env+"/metrics/turns", false, ranged(readArgs(ids.Env))),
		get("getIngestMetrics", env+"/metrics/ingest", false, ranged(readArgs(ids.Env))),
		get("getPipelineMetrics", env+"/metrics/pipelines", false, ranged(readArgs(ids.Env))),
		get("getToolCallMetrics", env+"/metrics/tool-calls", false, ranged(readArgs(ids.ActionEnv))),
		get("getAppCallMetrics", env+"/metrics/app-calls", false, ranged(readArgs(ids.ActionEnv))),
		get("getModelCallMetrics", env+"/metrics/model-calls", false, ranged(readArgs(ids.Env))),
		get("getContextMetrics", env+"/metrics/context", false, ranged(readArgs(ids.Env))),
		get("getStaleContextMetrics", env+"/metrics/stale-context", false, ranged(readArgs(ids.Env))),
		get("getEnvironmentStatus", env+"/status", false, readArgs(ids.Env)),
		get("getEnvironmentCapabilities", env+"/capabilities", false, readArgs(ids.Env)),
		get("listEnvironmentAgents", env+"/agents", true, ranged(readArgs(ids.Env))),
		get("getProvenance", env+"/provenance", true, readArgs(ids.Env, "start", "run", "run", ids.RunRef)),
		get("listSpans", env+"/spans", true, ranged(readArgs(ids.Env))),
		adminOnly(get("verifyEvidenceChain", env+"/chain/verify", false, readArgs(ids.Env))),
		get("listLedgerEvents", env+"/ledger/events", true, readArgs(ids.Env)),
		get("getLedgerEvent", env+"/ledger/events/{seq}", true, readArgs(ids.Env, "seq", "1")),
		get("findLedgerEvent", env+"/ledger/hashes/{hash}", true, readArgs(ids.Env, "hash", ledgerHash)),
		get("getLedgerTimeline", env+"/ledger/timeline", true, ranged(readArgs(ids.Env))),
		get("listLedgerVerifications", env+"/ledger/verifications", true, readArgs(ids.Env)),
		get("getLedgerVerification", env+"/ledger/verifications/{verificationId}", true, readArgs(ids.Env, "verificationId", ids.VerificationID)),
		get("listAppCallGroups", env+"/data/app-calls", true, ranged(readArgs(ids.Env))),
		get("listAppCalls", env+"/data/app-calls/calls", false, ranged(readArgs(ids.Env, "protocol", "http"))),
		get("getDeliveredContext", env+"/data/delivered", false, ranged(readArgs(ids.Env))),
		get("getIndexHealth", env+"/data/index-health", true, ranged(readArgs(ids.Env))),
		get("getNeverRetrieved", env+"/data/never-retrieved", true, ranged(readArgs(ids.Env))),
		get("getRecordDetail", env+"/data/record", true, readArgs(ids.RecordEnv, "source", "crm", "id", "c1")),
		get("getRecordsRead", env+"/data/records", true, ranged(readArgs(ids.RecordEnv))),
		get("listRecordVersions", env+"/data/record-versions", false, ranged(readArgs(ids.RecordEnv))),
		get("getSelectionSteps", env+"/data/selections", true, ranged(readArgs(ids.Env))),
		get("getSourceFreshness", env+"/data/sources", true, ranged(readArgs(ids.Env))),
		get("listActionCalls", env+"/actions/calls", true, ranged(readArgs(ids.ActionEnv))),
		get("listToolStats", env+"/actions/tools", true, ranged(readArgs(ids.ActionEnv))),
		get("listToolTargets", env+"/actions/tools/targets", false, ranged(readArgs(ids.ActionEnv, "toolName", "update_order"))),
		get("listActionUsers", env+"/actions/users", false, ranged(readArgs(ids.ActionEnv))),
		get("listConversations", env+"/conversations", true, ranged(readArgs(ids.Env))),
		get("getConversationIssueCounts", env+"/conversations/issue-counts", false, ranged(readArgs(ids.Env))),
		get("listConversationTurns", env+"/conversations/{conversationRef}/turns", true,
			readArgs(ids.Env, "conversationRef", ids.ConversationRef)),
		get("getChat", env+"/chat", true, readArgs(ids.Env, "conversationRef", ids.ConversationRef)),
		get("getConversationScores", env+"/chat/scores", false, readArgs(ids.Env, "conversationRef", ids.ConversationRef)),
		get("listPipelineRuns", env+"/pipelines", true, ranged(readArgs(ids.Env))),
		get("getPipelineFacets", env+"/pipelines/facets", false, readArgs(ids.Env)),
		get("getPipelineRun", env+"/pipelines/{runRef}", true, readArgs(ids.Env, "runRef", ids.RunRef)),
		get("getPipelineRunGraph", env+"/pipelines/{runRef}/graph", false, readArgs(ids.Env, "runRef", ids.RunRef)),
		get("listPipelineRunItems", env+"/pipelines/{runRef}/items", false, readArgs(ids.Env, "runRef", ids.RunRef)),
		get("listTraces", env+"/traces", true, ranged(readArgs(ids.Env))),
		get("getTrace", env+"/traces/{traceRef}", true, readArgs(ids.Env, "traceRef", ids.TraceRef)),
		get("getTurn", env+"/turns/{turnRef}", true, readArgs(ids.Env, "turnRef", ids.TurnRef)),
		get("getTurnNeighbours", env+"/turns/{turnRef}/neighbours", false, readArgs(ids.Env, "turnRef", ids.TurnRef)),
		get("getTurnText", env+"/turns/{turnRef}/text", true, readArgs(ids.Env, "turnRef", ids.TurnRef)),
		get("listOmissions", env+"/omissions", true, ranged(readArgs(ids.Env))),
		get("getOmissionSummary", env+"/omissions/summary", true, ranged(readArgs(ids.Env))),
		{OperationID: "listProjects", Method: http.MethodGet, Template: "/projects", Args: map[string]string{}, MCP: true},
		get("getProject", "/projects/{projectId}", false, map[string]string{"projectId": ids.ProjectID}),
		get("listEnvironments", "/projects/{projectId}/environments", true, map[string]string{"projectId": ids.ProjectID}),
		get("getEnvironmentSettings", "/projects/{projectId}/environments/{environmentId}/settings", false,
			map[string]string{"projectId": ids.ProjectID, "environmentId": ids.Env}),
		get("listCatalogDocuments", "/projects/{projectId}/catalog/documents", true, map[string]string{"projectId": ids.ProjectID}),
		get("listCatalogChunks", "/projects/{projectId}/catalog/chunks", true,
			map[string]string{"projectId": ids.ProjectID, "source": "doc://a"}),
		get("listScoreConfigs", "/projects/{projectId}/score-configs", true, map[string]string{"projectId": ids.ProjectID}),
		get("listLlmConnections", "/projects/{projectId}/llm-connections", false, map[string]string{"projectId": ids.ProjectID}),
		noViewer(get("listLlmConnectionModels", "/projects/{projectId}/llm-connections/{connectionId}/models", false,
			map[string]string{"projectId": ids.ProjectID, "connectionId": ids.ConnectionID})),
		get("listModelPrices", "/projects/{projectId}/model-prices", false, map[string]string{"projectId": ids.ProjectID}),
		get("listModelPriceDefaults", "/projects/{projectId}/model-price-list", false, map[string]string{"projectId": ids.ProjectID}),
		get("listPrompts", "/projects/{projectId}/prompts", true, map[string]string{"projectId": ids.ProjectID}),
		get("getPrompt", "/projects/{projectId}/prompts/{promptId}", true,
			map[string]string{"projectId": ids.ProjectID, "promptId": ids.PromptID}),
		get("listPromptVersions", "/projects/{projectId}/prompts/{promptId}/versions", true,
			map[string]string{"projectId": ids.ProjectID, "promptId": ids.PromptID}),
		get("listPromptRollouts", "/projects/{projectId}/environments/{environmentId}/prompts/{promptId}/rollouts", true,
			map[string]string{"projectId": ids.ProjectID, "environmentId": ids.Env, "promptId": ids.PromptID}),
		get("listAlertMetrics", "/projects/{projectId}/alert-metrics", true, map[string]string{"projectId": ids.ProjectID}),
		get("listAlertRules", "/projects/{projectId}/alert-rules", true, map[string]string{"projectId": ids.ProjectID}),
		get("getAlertRule", "/projects/{projectId}/alert-rules/{ruleId}", true,
			map[string]string{"projectId": ids.ProjectID, "ruleId": ids.AlertRuleID}),
		get("listAlertChannels", "/projects/{projectId}/alert-channels", true, map[string]string{"projectId": ids.ProjectID}),
		get("getAlertChannel", "/projects/{projectId}/alert-channels/{channelId}", false,
			map[string]string{"projectId": ids.ProjectID, "channelId": ids.ChannelID}),
		get("listAlertEpisodes", "/projects/{projectId}/alert-episodes", true, map[string]string{"projectId": ids.ProjectID}),
		get("listEvaluators", "/projects/{projectId}/evaluators", true, map[string]string{"projectId": ids.ProjectID}),
		get("listEvaluatorVersions", "/projects/{projectId}/evaluators/{evaluatorId}/versions", true,
			map[string]string{"projectId": ids.ProjectID, "evaluatorId": ids.EvaluatorID}),
		noViewer(get("listEvaluatorRuns", "/projects/{projectId}/environments/{environmentId}/evaluator-runs", true,
			readArgs(ids.Env, "projectId", ids.ProjectID))),
		noViewer(get("getEvaluatorRun", "/projects/{projectId}/environments/{environmentId}/evaluator-runs/{runId}", true,
			readArgs(ids.Env, "projectId", ids.ProjectID, "runId", ids.EvalRunID))),
		noViewer(get("listEvaluatorRunItems", "/projects/{projectId}/environments/{environmentId}/evaluator-runs/{runId}/items", true,
			readArgs(ids.Env, "projectId", ids.ProjectID, "runId", ids.EvalRunID))),
		get("listScores", "/projects/{projectId}/environments/{environmentId}/scores", true,
			readArgs(ids.Env, "projectId", ids.ProjectID, "from", scoreFrom, "to", scoreTo)),
		get("getScoreSummary", "/projects/{projectId}/environments/{environmentId}/scores/summary", true,
			readArgs(ids.Env, "projectId", ids.ProjectID, "from", scoreFrom, "to", scoreTo)),
		get("listAnnotationQueues", "/projects/{projectId}/environments/{environmentId}/annotation-queues", true,
			readArgs(ids.Env, "projectId", ids.ProjectID)),
		get("listAnnotationQueueItems", "/projects/{projectId}/environments/{environmentId}/annotation-queues/{queueId}/items", false,
			readArgs(ids.Env, "projectId", ids.ProjectID, "queueId", ids.QueueID)),
		get("listAnnotationQueueConversations",
			"/projects/{projectId}/environments/{environmentId}/annotation-queues/{queueId}/conversations", false,
			readArgs(ids.Env, "projectId", ids.ProjectID, "queueId", ids.QueueID)),
		adminOnly(get("listEndUserErasures", "/projects/{projectId}/end-users/erasures", false, map[string]string{"projectId": ids.ProjectID})),
		{
			OperationID: "searchEndUser", Method: http.MethodPost, Template: "/projects/{projectId}/end-users/search",
			Args: map[string]string{"projectId": ids.ProjectID, "userId": "alice"}, MCP: true, Scoped: true, AdminOnly: true,
		},
		{OperationID: "getUsage", Method: http.MethodGet, Template: "/usage", Args: map[string]string{}, MCP: true},
		{OperationID: "getCurrentCredential", Method: http.MethodGet, Template: "/whoami", Args: map[string]string{}},
	}
}

// AlignReceived makes the receipt time of every span of the environment its event time. It writes span rows outside
// the ledger: a re-projection (the cancel of an end-user erasure, a span rebuild) rebuilds the rows from the ledger and
// undoes it, so never use it on data that goes through one. The scenarios are dated in the past and some reads window
// on the time a span was received (traces, spans, catalog); with both equal, every window means the same under either
// reading.
func AlignReceived(t testing.TB, environmentID string) {
	t.Helper()
	Exec(t, `update span set received_at = coalesce(started_at, received_at) where environment_id = $1`, environmentID)
}

// refItem is the part of a conversation, trace or pipeline run of a page that names its ref.
type refItem struct {
	Key, Name, Ref, TraceID, TraceRef string
}

// SeedReadWorld fills organization A of the world with the scenarios (chunks in its own environment, actions and
// records in two more, one pipeline run, the index events) and finds the refs the read cases need.
func SeedReadWorld(t testing.TB, s *Server, w *World) ReadIDs {
	t.Helper()
	chunkEnv := w.A.Tenant
	actionEnv, recordEnv := SeedEnvironment(t, chunkEnv, "actions"), SeedEnvironment(t, chunkEnv, "records")
	ingestAligned(t, s, chunkEnv, chunkDrafts(t), append(append(chunkScenario(), pipelineScenario()...), indexScenario()...))
	IngestActionScenario(t, s, actionEnv)
	IngestRecordScenario(t, s, recordEnv)
	owner := w.A.As(RoleOwner)
	read := func(route string) Resp {
		return Get(t, s, owner, chunkEnv.API()+route+"?"+rangeAll)
	}
	conversations := OK[struct{ Items []refItem }](t, read("/conversations"))
	traces := OK[struct{ Items []refItem }](t, read("/traces"))
	runs := OK[struct{ Items []refItem }](t, read("/pipelines"))
	alice := Find(t, conversations.Items, "conversation c-alice", func(c refItem) bool { return c.Key == "c-alice" })
	trace := Find(t, traces.Items, "the trace of turn T2", func(tr refItem) bool { return tr.TraceID == ScenarioTraceID(chunkT2.n) })
	nightly := Find(t, runs.Items, "pipeline run nightly", func(r refItem) bool { return r.Name == "nightly" })
	// a score field, so that the read of the fields answers rows: the seeded project is inserted by SQL and has none
	API(t, s, owner, http.MethodPost, ProjectsPath+"/"+chunkEnv.ProjectID+"/score-configs",
		map[string]any{"name": "rating", "valueType": "like"}).RequireStatus(t, http.StatusOK)
	// a queue with turn T2, so that the queue reads answer rows
	field := First(t, Rows[string](t, `select id from score_config where project_id = $1`, chunkEnv.ProjectID), "score field")
	queueID := CreateQueue(t, s, owner, chunkEnv, "review", field)
	AddToQueue(t, s, owner, chunkEnv, queueID, ScenarioTraceID(chunkT2.n))
	// a score on turn T2, so that the score reads answer rows
	API(t, s, owner, http.MethodPost, ProjectsPath+"/"+chunkEnv.ProjectID+"/environments/"+chunkEnv.EnvironmentID+"/scores",
		map[string]any{"traceId": ScenarioTraceID(chunkT2.n), "scores": []any{map[string]any{"field": "rating", "like": true}}}).
		RequireStatus(t, http.StatusOK)
	// a verification that ended, for the reads of verifications: it ends before any test takes a snapshot
	started := DecodeVerification(t, StartVerification(t, s, owner, chunkEnv.EnvironmentID), http.StatusAccepted)
	verification, _ := WaitVerification(t, s, owner, chunkEnv.EnvironmentID, started.ID)
	// a run that ended, and its evaluator, so that the evaluator and run reads answer rows
	judge := NewJudge(t, s, owner, chunkEnv, NewFakeModel(t, nil))
	run := judge.Launch(t, map[string]any{"from": rangeFrom, "to": rangeTo}, 1)
	judge.Wait(t, run.ID, 2*time.Minute)
	// a published prompt, so that the prompt reads answer rows
	promptID := publishPrompt(t, s, owner, chunkEnv)
	ruleID := seedAlertRule(t, s, owner, chunkEnv)
	created := API(t, s, owner, http.MethodPost, ProjectsPath+"/"+chunkEnv.ProjectID+"/alert-channels",
		map[string]any{"name": "ops", "type": "slack", "url": "https://hooks.slack.com/services/T0/B0/token"})
	created.RequireStatus(t, http.StatusCreated)
	channelID := Decode[struct{ ID string }](t, created).ID
	return ReadIDs{
		ChannelID:    channelID,
		AlertRuleID:  ruleID,
		PromptID:     promptID,
		ConnectionID: judge.ConnectionID, EvaluatorID: judge.EvaluatorID, EvalRunID: run.ID,
		ProjectID: chunkEnv.ProjectID, Env: chunkEnv.EnvironmentID, RecordEnv: recordEnv.EnvironmentID,
		ActionEnv: actionEnv.EnvironmentID, ConversationRef: alice.Ref, TurnRef: ScenarioTraceID(chunkT2.n) + "-" + ScenarioSpanID(chunkT2.n, 1),
		TraceRef: trace.TraceRef, RunRef: nightly.Ref,
		LedgerHash:     One[string](t, `select hash from evidence_event where environment_id = $1 and seq = 1`, chunkEnv.EnvironmentID),
		VerificationID: verification.ID,
		QueueID:        queueID,
	}
}

// seedAlertRule creates a rule in the environment of tenant, disabled so that no evaluation writes during a test, with
// one episode that ended, and returns its id.
func seedAlertRule(t testing.TB, s *Server, cred Credential, tenant Tenant) string {
	t.Helper()
	rules := ProjectsPath + "/" + tenant.ProjectID + "/alert-rules"
	id := OK[struct{ ID string }](t, API(t, s, cred, http.MethodPost, rules, map[string]any{
		"environmentId": tenant.EnvironmentID, "name": "slow turns", "metric": "turns.latency", "stat": "p95",
		"comparator": ">", "threshold": 1000, "windowSeconds": 300, "severity": "warning",
	})).ID
	API(t, s, cred, http.MethodPatch, rules+"/"+id, map[string]any{"enabled": false}).RequireStatus(t, http.StatusOK)
	Exec(t, `insert into alert_episode (id, tenant_id, project_id, environment_id, rule_id, started_at, ended_at, end_reason,
			first_value, last_value, worst_value)
		values ($1 || '-episode', $2, $3, $4, $1, now() - interval '2 hours', now() - interval '1 hour', 'resolved', 1500, 900, 1800)`,
		id, tenant.TenantID, tenant.ProjectID, tenant.EnvironmentID)
	return id
}

// publishPrompt creates a prompt in the project of tenant, publishes its first version in the environment and returns
// its id.
func publishPrompt(t testing.TB, s *Server, cred Credential, tenant Tenant) string {
	t.Helper()
	project := ProjectsPath + "/" + tenant.ProjectID
	id := OK[struct{ ID string }](t, API(t, s, cred, http.MethodPost, project+"/prompts",
		map[string]any{"name": "greeting", "text": "Hello {{name}}"})).ID
	API(t, s, cred, http.MethodPost, project+"/environments/"+tenant.EnvironmentID+"/prompts/"+id+"/rollouts",
		map[string]any{"variants": []any{map[string]any{"version": 1, "weight": 100}}}).RequireStatus(t, http.StatusOK)
	return id
}
