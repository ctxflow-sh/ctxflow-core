package projection

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/wire"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/operationaccess"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/semconv"
)

// The one unpacker of the projection: a span in the `ctxflow.*` namespace (`toCanonical`) into the columns of `span`
// and the rows of its child tables. Pure and per span: it never looks at another span, keeps no state and does not
// depend on arrival order. It reads `ctxflow.*` attributes and the structure of the span (kind, status, service, ids);
// never the span name. Each family has one discriminator attribute: `ctxflow.agent.operation` (an agent invocation),
// `ctxflow.llm.operation` (a model call), `ctxflow.tool.kind` (a tool call, a selection step among them),
// `ctxflow.ingest.operation` and
// `ctxflow.data.operation` (lineage), `ctxflow.step.name` (a step). Model, provider and token attributes are read
// from any span that carries them.

// columns are the columns the unpacker fills: every column of `span` but the identity of the row and what the span
// event itself carries (names, times, status). All are written (null when the span does not say), so a rebuild
// overwrites a column that a span no longer fills.
type columns struct {
	ConversationKey   *string `json:"conversation_key"`
	ConversationTitle *string `json:"conversation_title"`
	EndUserRef        *string `json:"end_user_ref"`
	AgentKey          *string `json:"agent_key"`
	AgentName         *string `json:"agent_name"`
	Runtime           *string `json:"runtime"`
	TurnKind          *string `json:"turn_kind"`
	TurnStatus        *string `json:"turn_status"`
	TurnConfidence    *string `json:"turn_confidence"`
	TurnAdapter       *string `json:"turn_adapter"`
	LlmOperation      *string `json:"llm_operation"`
	LlmConfidence     *string `json:"llm_confidence"`
	// TransportDialect is an unused column: nothing reads it.
	TransportDialect    *string `json:"transport_dialect"`
	LlmProvider         *string `json:"llm_provider"`
	LlmModel            *string `json:"llm_model"`
	LlmTokensIn         *int64  `json:"llm_tokens_in"`
	LlmTokensOut        *int64  `json:"llm_tokens_out"`
	LlmTokensCacheRead  *int64  `json:"llm_tokens_cache_read"`
	LlmTokensCacheWrite *int64  `json:"llm_tokens_cache_write"`
	LlmTokensReasoning  *int64  `json:"llm_tokens_reasoning"`
	promptColumns
	toolColumns
	PairID *string `json:"pair_id"`
	appColumns
	stepColumns
	observedColumns
	selectionColumns
}

// promptColumns are the `prompt_*` columns: the prompt a model call used; both null on any other span.
type promptColumns struct {
	PromptName *string `json:"prompt_name"`
	// PromptVersion is null when the application used its own fallback text, and always null without a name.
	PromptVersion *int32 `json:"prompt_version"`
}

// promptColumnsOf are the prompt a model call names (`ctxflow.prompt.*`). A version without a name, or one that is not
// a whole number from 1 that fits the column, is left out.
func promptColumnsOf(a *Attributes, isModelCall bool) promptColumns {
	if !isModelCall {
		return promptColumns{}
	}
	out := promptColumns{PromptName: a.keyPtr(semconv.PromptName)}
	if out.PromptName == nil {
		return out
	}
	if version, ok, _ := positiveInt32Of(a, semconv.PromptVersion); ok {
		out.PromptVersion = &version
	}
	return out
}

// toolColumns are the `tool_*` columns: all null (but the kind) unless the span is a tool call.
type toolColumns struct {
	ToolName         *string `json:"tool_name"`
	ToolKind         *string `json:"tool_kind"`
	ToolSide         *string `json:"tool_side"`
	ToolCallID       *string `json:"tool_call_id"`
	ToolRemote       *bool   `json:"tool_remote"`
	ToolServer       *string `json:"tool_server"`
	ToolDeclaredOp   *string `json:"tool_declared_op"`
	ToolStatus       *string `json:"tool_status"`
	ToolConfidence   *string `json:"tool_confidence"`
	ToolAdapter      *string `json:"tool_adapter"`
	ToolSideInferred *bool   `json:"tool_side_inferred"`
}

// documentRow is a row of `span_document`, before the span id is known.
type documentRow struct {
	SpanID      int64           `json:"span_id"`
	Rank        int             `json:"rank"`
	ItemRef     string          `json:"item_ref"`
	Score       *float64        `json:"score"`
	Kind        string          `json:"kind"`
	ContentHash *string         `json:"content_hash"`
	TextHash    *string         `json:"text_hash"`
	Declared    json.RawMessage `json:"declared"`
	Verifiable  bool            `json:"verifiable"`
	Identified  bool            `json:"identified"`
	// Dropped is an item a selection step received and did not pass on.
	Dropped bool `json:"dropped"`
}

// chunkRow is a row of `span_chunk`, before the span id is known.
type chunkRow struct {
	SpanID   int64   `json:"span_id"`
	Position int     `json:"position"`
	ChunkID  string  `json:"chunk_id"`
	TextHash *string `json:"text_hash"`
}

// unpacked is what one span gives: its columns and the rows of its child tables.
type unpacked struct {
	columns       columns
	documents     []documentRow
	artifactRefs  []artifactRefRow
	artifactPairs []artifactPairRow
	chunks        []chunkRow
}

// textAt is the non-empty string member of a list at i.
func textAt(list []any, i int) *string {
	if i >= len(list) {
		return nil
	}
	if s, ok := list[i].(string); ok && s != "" {
		return &s
	}
	return nil
}

// numberAt is a number of a list member (a double, or an int that arrives as decimal text).
func numberAt(list []any, i int) *float64 {
	if i >= len(list) {
		return nil
	}
	switch v := list[i].(type) {
	case string:
		if intTextRe.MatchString(v) {
			return finite(jsNumber(v))
		}
	case float64:
		return finite(v)
	}
	return nil
}

func finite(f float64) *float64 {
	if f != f || f > 1.7976931348623157e308 || f < -1.7976931348623157e308 {
		return nil
	}
	return &f
}

// declaredSource is the source identity keys of one item's metadata (a JSON object as text), as the JSON object
// stored in `declared`.
func declaredSource(metadata *string) json.RawMessage {
	if metadata == nil {
		return nil
	}
	dec := json.NewDecoder(bytes.NewReader([]byte(*metadata)))
	dec.UseNumber()
	var parsed any
	if err := dec.Decode(&parsed); err != nil {
		return nil
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return nil
	}
	object, ok := parsed.(map[string]any)
	if !ok {
		return nil
	}
	out := map[string]string{}
	for _, key := range declaredSourceKeys {
		v, ok := scalarString(object[key])
		if !ok {
			continue
		}
		if key == semconv.SourceTitle {
			title, ok := titleOf(v)
			if !ok {
				continue
			}
			v = title
		}
		out[key] = v
	}
	return jsonObject(out)
}

// declaredSourceKeys are the keys (source identity and version) a context item can declare about the content it got,
// plus the data source and kind of a record.
var declaredSourceKeys = []string{
	semconv.SourceID, semconv.SourceVersion, semconv.SourceHash, semconv.SourceTitle, semconv.ChunkerVersion,
	semconv.EmbedModel, semconv.DataSource, semconv.DataKind,
}

// scalarString is a string, number or boolean member of a JSON object as a string (`stringifyScalars`).
func scalarString(v any) (string, bool) {
	switch s := v.(type) {
	case string:
		return s, true
	case bool:
		return strconv.FormatBool(s), true
	case json.Number:
		return jsNumberText(s.String()), true
	}
	return "", false
}

// maxTitleChars is the longest declared title, in characters.
const maxTitleChars = 256

// titleOf is a declared title: the trimmed text when it is a non-empty string of at most 256 characters.
func titleOf(value string) (string, bool) {
	title := operationaccess.JSTrim(value)
	if title == "" || utf8.RuneCountInString(title) > maxTitleChars {
		return "", false
	}
	return title, true
}

// jsonObject is a map of strings as a JSON object; nil when it is empty.
func jsonObject(m map[string]string) json.RawMessage {
	if len(m) == 0 {
		return nil
	}
	b, err := json.Marshal(m)
	if err != nil {
		return nil
	}
	return b
}

// itemRefOf is the key of an item: its id, else its text hash, else its place in the span.
func itemRefOf(id, textHash *string, spanID string, position int) string {
	switch {
	case id != nil:
		return *id
	case textHash != nil:
		return "hash:" + *textHash
	}
	return "unverifiable:" + spanID + ":" + strconv.Itoa(position)
}

// itemLists are the parallel lists that describe the items of one side of a step: one member per item in the same
// order, "" where the item had none.
type itemLists struct {
	ids, hashes, scores, metadata []any
	// recordSource is the data source the ids are records of; "" when the items are chunks.
	recordSource string
}

// itemRow is the row of the item at position j of the lists, with the position as its rank.
func (l itemLists) itemRow(spanID string, j int) documentRow {
	id, textHash := textAt(l.ids, j), textAt(l.hashes, j)
	kind, declared := "chunk", declaredSource(textAt(l.metadata, j))
	if id != nil && l.recordSource != "" {
		kind, id = "record", new(l.recordSource+"/"+*id)
		declared = recordItemSource(declared, l.recordSource, *id)
	}
	row := documentRow{
		Rank: j, ItemRef: wire.BoundKey(itemRefOf(id, textHash, spanID, j)), Kind: kind, TextHash: textHash,
		Score: numberAt(l.scores, j), Declared: declared, Identified: id != nil,
		Verifiable: id != nil || textHash != nil,
	}
	if textHash != nil && sha256Hex.MatchString(*textHash) {
		row.ContentHash = textHash
	}
	return row
}

// count is how many positions the lists describe: an item has an id, a text hash or both.
func (l itemLists) count() int { return max(len(l.ids), len(l.hashes)) }

// returnedLists are the lists of the items a span returned (`ctxflow.retrieval.item_*`).
func returnedLists(a *Attributes, recordSource string) itemLists {
	l := itemLists{recordSource: recordSource}
	l.ids, _ = jsonList(a, semconv.RetrievalItemIDs)
	l.hashes, _ = jsonList(a, semconv.RetrievalItemHashes)
	l.scores, _ = jsonList(a, semconv.RetrievalItemScores)
	l.metadata, _ = jsonList(a, semconv.RetrievalItemMetadata)
	return l
}

// documentsOf are the items a span returned (`ctxflow.retrieval.item_*`) and the records it read (`ctxflow.data.*`, a
// `record` item per valid id). A record whose rank an item already holds is left out: a rank is one row. recordSource
// is set when the item ids are records of that source. A retrieval returns as many items as it names ids; a selection
// step also keeps the items it describes by text hash only, as it receives them.
func documentsOf(a *Attributes, spanID, recordSource string, isSelection, isRecordWrite bool) []documentRow {
	lists := returnedLists(a, recordSource)
	count := len(lists.ids)
	if isSelection {
		count = lists.count()
	}
	verifiable, _ := jsonList(a, semconv.RetrievalItemVerifiable)
	items := make([]documentRow, 0, count)
	taken := map[int]struct{}{}
	for j := range count {
		row := lists.itemRow(spanID, j)
		if j < len(verifiable) && verifiable[j] == false {
			row.Verifiable = false
		}
		items = append(items, row)
		taken[j] = struct{}{}
	}
	// A write declares the records it changed, not the ones it read: no `record` item.
	if isRecordWrite {
		return items
	}
	records := declaredRecords(a)
	if records == nil {
		return items
	}
	for _, r := range records.records {
		if _, ok := taken[r.position]; !ok {
			items = append(items, recordDocument(records, r))
		}
	}
	return items
}

// recordItemSource is the declared source of an item that is a record: what its metadata declared, under the identity
// of the record.
func recordItemSource(declared json.RawMessage, source, ref string) json.RawMessage {
	out := map[string]string{}
	if declared != nil {
		if err := json.Unmarshal(declared, &out); err != nil {
			out = map[string]string{}
		}
	}
	out[semconv.SourceID], out[semconv.DataSource] = ref, source
	return jsonObject(out)
}

// recordDocument is the `record` item of a declared record.
func recordDocument(records *declared, r declaredRecord) documentRow {
	ref := records.source + "/" + r.id
	declared := map[string]string{semconv.SourceID: ref, semconv.DataSource: records.source}
	if r.version != nil {
		declared[semconv.SourceVersion] = *r.version
	}
	if records.kind != nil {
		declared[semconv.DataKind] = *records.kind
	}
	return documentRow{
		Rank: r.position, ItemRef: wire.BoundKey(ref), Kind: "record", Declared: jsonObject(declared), Verifiable: true,
		Identified: true,
	}
}

// chunksOf is one chunk per declared id (`ctxflow.chunks.*`): a place with no id has no row and keeps its text hash
// position.
func chunksOf(a *Attributes) []chunkRow {
	ids, _ := jsonList(a, "ctxflow.chunks.ids")
	hashes, _ := jsonList(a, "ctxflow.chunks.text_hashes")
	var rows []chunkRow
	for position, raw := range ids {
		id, ok := raw.(string)
		if !ok || id == "" {
			continue
		}
		rows = append(rows, chunkRow{Position: position, ChunkID: wire.BoundKey(id), TextHash: textAt(hashes, position)})
	}
	return rows
}

// tokensOf is a count (tokens): a safe integer of 0 or more.
func tokensOf(a *Attributes, key string) *int64 {
	n, ok := a.number(key)
	if v, ok := tokenCount(n, ok); ok {
		return &v
	}
	return nil
}

// declaredStatus is `ok` or `error` as `ctxflow.tool.status` declares it, "" otherwise.
func declaredStatus(a *Attributes, key string) string {
	v := strings.ToLower(a.textValue(key))
	if v == "ok" || v == "error" {
		return v
	}
	return ""
}

// agentKeyOf is the agent key: `ctxflow.agent.id`, else on an agent invocation the agent name. The service is never an
// agent: a span that declares neither has no agent.
func agentKeyOf(a *Attributes, isInvocation bool) *string {
	if id := a.keyPtr(semconv.AgentID); id != nil || !isInvocation {
		return id
	}
	name := a.textPtr(semconv.AgentName)
	if name == nil {
		return nil
	}
	return new(wire.BoundKey(*name))
}

// boundNameOf is a name attribute, bounded like a mark; nil when it is absent or empty.
func boundNameOf(a *Attributes, key string) *string {
	if name, ok := a.text(key); ok {
		return new(boundName(name))
	}
	return nil
}

// isRemote is a call that crosses a process boundary, so its other side is expected as a span of another service: span
// kind CLIENT, or an MCP call. An INTERNAL in-process tool or retriever is not remote.
func isRemote(kind int, a *Attributes) bool {
	return kind == kindClient || a.textValue(semconv.CallProtocol) == "mcp"
}

// toolColumnsOf are the `tool_*` columns of the span.
func toolColumnsOf(a *Attributes, s structure, kind *string, callID *string, status string, dialectOf func(string) string) toolColumns {
	if kind == nil {
		return toolColumns{}
	}
	side := "client"
	if s.kind == kindServer {
		side = "server"
	}
	toolStatus := declaredStatus(a, semconv.ToolStatus)
	if toolStatus == "" {
		toolStatus = declaredStatus(a, semconv.CallStatus)
	}
	if toolStatus == "" {
		toolStatus = status
	}
	return toolColumns{
		ToolName: boundNameOf(a, semconv.CtxflowToolName), ToolKind: kind, ToolSide: &side, ToolCallID: callID,
		ToolRemote: new(isRemote(s.kind, a)), ToolServer: mcpToolServer(a, s),
		ToolDeclaredOp: nilIfEmpty(operationaccess.ParseDeclaredOperation(a.textValue(semconv.DataOperation))),
		ToolStatus:     &toolStatus, ToolConfidence: new("declared"), ToolAdapter: new(dialectOf(semconv.ToolKind)),
	}
}

// memberOf is the value when it is one of the members, else nil.
func memberOf(value *string, members ...string) *string {
	if value == nil {
		return nil
	}
	if slices.Contains(members, *value) {
		return value
	}
	return nil
}

// llmOperationOf is the kind of model call a canonical span is, or nil when it is none.
func llmOperationOf(a *Attributes) *string {
	return memberOf(a.textPtr(semconv.LlmOperation), semconv.LlmOperationChat, semconv.LlmOperationTextCompletion,
		semconv.LlmOperationGenerateContent, semconv.LlmOperationLlm)
}

// unpack unpacks one canonical span. canonical.sources says which dialect gave each family discriminator, for the
// `*_adapter` columns (`ctxflow` when the span carries the attribute itself).
func unpack(c canonical, s structure) unpacked {
	a := c.attributes
	dialectOf := func(key string) string {
		if d, ok := c.sources[key]; ok {
			return d
		}
		return "ctxflow"
	}
	status := statusOfCode(s.statusCode)

	isInvocation := memberOf(a.textPtr(semconv.AgentOperation), semconv.AgentOperationInvoke) != nil
	llmOperation := llmOperationOf(a)
	// A tool call; a tool that declares the records it read is a retrieval.
	declaredKind := memberOf(a.textPtr(semconv.ToolKind), semconv.ToolKindTool, semconv.ToolKindRetrieval, semconv.ToolKindRerank,
		semconv.ToolKindSelect)
	step := unpackStep(a, s.statusCode)
	toolKind := declaredKind
	if declaredKind != nil && *declaredKind == semconv.ToolKindTool && declaredRecords(a) != nil && !step.isRecordWrite {
		toolKind = new(semconv.ToolKindRetrieval)
	}
	callID := a.textPtr(semconv.ToolCallID)
	s.isModelCall = llmOperation != nil
	app, appPairID := appColumnsOf(a, s)

	col := columns{
		ConversationKey: a.keyPtr(semconv.ConversationID), EndUserRef: a.keyPtr(semconv.EndUserID),
		AgentKey: agentKeyOf(a, isInvocation), AgentName: boundNameOf(a, semconv.AgentName),
		Runtime: a.textPtr(semconv.AgentBackend), LlmOperation: llmOperation,
		LlmProvider: a.textPtr(semconv.LlmProvider), LlmModel: a.textPtr(semconv.LlmModel),
		LlmTokensIn: tokensOf(a, semconv.LlmUsageInput), LlmTokensOut: tokensOf(a, semconv.LlmUsageOutput),
		LlmTokensCacheRead: tokensOf(a, semconv.LlmUsageCacheRead), LlmTokensCacheWrite: tokensOf(a, semconv.LlmUsageCacheWrite),
		LlmTokensReasoning: tokensOf(a, semconv.LlmUsageReasoning),
		promptColumns:      promptColumnsOf(a, llmOperation != nil),
		toolColumns:        toolColumnsOf(a, s, toolKind, callID, status, dialectOf),
		appColumns:         app, stepColumns: step.columns, observedColumns: observedOf(a, step.record, step.isRecordWrite),
	}
	if title, ok := titleOf(a.textValueRaw(semconv.ConversationTitle)); ok {
		col.ConversationTitle = &title
	}
	if isInvocation {
		col.TurnKind, col.TurnStatus, col.TurnConfidence = new("agent"), &status, new("declared")
		col.TurnAdapter = new(dialectOf(semconv.AgentOperation))
	}
	if llmOperation != nil {
		col.LlmConfidence = new("declared")
	}
	if toolKind != nil {
		col.PairID = firstOf(callID, mcpPairID(a), appPairID)
	} else {
		col.PairID = appPairID
	}
	isSelection := isSelectionKind(toolKind)
	documents := documentsOf(a, s.spanID, selectionRecordSource(a, toolKind), isSelection, step.isRecordWrite)
	if isSelection {
		if s.lostAttributes && (c.listed[semconv.RetrievalItemIDs] || c.listed[semconv.RetrievalItemHashes] ||
			c.listed[semconv.SelectionInputIDs] || c.listed[semconv.SelectionInputHashes]) {
			col.selectionColumns, documents = selectionNamesOf(a, s.name), nil
		} else {
			col.selectionColumns, documents = selectionOf(a, s.spanID, s.name, *toolKind, *col.ToolStatus, documents)
		}
	}
	return unpacked{
		columns: col, documents: documents, artifactRefs: step.artifactRefs,
		artifactPairs: step.artifactPairs, chunks: chunksOf(a),
	}
}
