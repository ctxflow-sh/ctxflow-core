package analytics

import "strings"

// Signal is the id of an ingestion signal. Its value is the slug the API uses.
type Signal string

// The signals of the catalog. Usage, ingestion and target system are never recorded by this version.
const (
	SignalAgentTurns   Signal = "agent-turns"
	SignalIdentity     Signal = "identity"
	SignalTools        Signal = "tools"
	SignalRetrievalIDs Signal = "retrieval-ids"
	SignalItemMetadata Signal = "item-metadata"
	SignalItemHash     Signal = "item-hash"
	SignalUsage        Signal = "usage"
	SignalIngestion    Signal = "ingestion"
	SignalIndexWrites  Signal = "index-writes"
	SignalSourceReads  Signal = "source-reads"
	SignalTargetSystem Signal = "target-system"
)

// computedSignals are the signals this version computes, in the order the API lists them.
var computedSignals = []Signal{
	SignalAgentTurns, SignalIdentity, SignalTools, SignalRetrievalIDs, SignalItemMetadata, SignalItemHash,
	SignalIndexWrites, SignalSourceReads,
}

// signalSpec is what a signal is and the integration that unlocks it.
type signalSpec struct {
	name       string
	unlockedBy string
}

// signalCatalog is the catalog of the signals the data views name.
var signalCatalog = map[Signal]signalSpec{
	SignalAgentTurns:   {"Turn", "Agent spans (OTel GenAI invoke_agent, OpenInference AGENT/CHAIN, ctxflow-otel agent.turn)"},
	SignalIdentity:     {"Identity", "session.id / gen_ai.conversation.id and user.id on the spans"},
	SignalTools:        {"Tools", "Tool spans (execute_tool, OpenInference TOOL, ctxflow-otel tool calls)"},
	SignalRetrievalIDs: {"Retrieval with IDs", "Retriever spans with document.id and score"},
	SignalItemMetadata: {"Item metadata", "document.metadata on the retriever spans (the source_id keys)"},
	SignalItemHash:     {"Item content hash", "Item text hashes (ctxflow.retrieval.item_hashes) from the ctxflow SDK, or the text of the retrieved documents (retrieval.documents.{i}.document.content) on the retriever spans"},
	SignalIndexWrites: {"Index writes", "ingest.upsert spans of the ctxflow SDK in your ingestion (chunk ids, source ids, text hashes). " +
		"An ingest.* span is a step with a known name; a generic step (ctxflow.step.name) does not count: it records derivation, not the state of an index"},
	SignalSourceReads: {"Source reads", "ingest.parse spans of the ctxflow SDK in your ingestion (source id, version, hash); a data.write span (a record write) counts too. " +
		"An ingest.* span is a step with a known name; a generic step (ctxflow.step.name) does not count: it records derivation, not the state of a source"},
}

const docsOrigin = "https://docs.ctxflow.sh"

// signalGuide is the guide page of the integration that brings each signal.
var signalGuide = map[Signal]string{
	SignalAgentTurns:   docsOrigin + "/instrument/python-sdk/",
	SignalIdentity:     docsOrigin + "/instrument/identity/",
	SignalTools:        docsOrigin + "/instrument/retrieval/#a-complete-rag-turn",
	SignalRetrievalIDs: docsOrigin + "/instrument/retrieval/#a-complete-rag-turn",
	SignalItemMetadata: docsOrigin + "/instrument/retrieval/#source-identity",
	SignalItemHash:     docsOrigin + "/instrument/retrieval/#source-identity",
	SignalIndexWrites:  docsOrigin + "/instrument/ingestion/",
	SignalSourceReads:  docsOrigin + "/instrument/ingestion/",
}

// signalGuidePath is the guide URL of a signal; nil when the guide has no page for it.
func signalGuidePath(s Signal) *string {
	p, ok := signalGuide[s]
	if !ok {
		return nil
	}
	return &p
}

// firstGuidePath is the first guide page among the signals that has one.
func firstGuidePath(signals []Signal) *string {
	for _, s := range signals {
		if p := signalGuidePath(s); p != nil {
			return p
		}
	}
	return nil
}

// missingSignalsUnlockedBy names the integrations that unlock the signals in missing, one per signal.
func missingSignalsUnlockedBy(missing []Signal) string {
	parts := make([]string, len(missing))
	for i, s := range missing {
		parts[i] = signalCatalog[s].name + ": " + signalCatalog[s].unlockedBy
	}
	return strings.Join(parts, "; ")
}

// missingSignalsReason is the reason text of a figure that needs signals the environment lacks.
func missingSignalsReason(missing []Signal) string {
	parts := make([]string, len(missing))
	for i, s := range missing {
		parts[i] = signalCatalog[s].name + " (" + signalCatalog[s].unlockedBy + ")"
	}
	return "Needs " + strings.Join(parts, "; ")
}

// Wording shared by the data views.
var (
	contentHashUnlock  = "ctxflow.source_hash on the source reads and on the chunks the ingestion writes (the ctxflow SDK sends both)"
	retrievalIDsUnlock = signalCatalog[SignalRetrievalIDs].name + ": " + signalCatalog[SignalRetrievalIDs].unlockedBy
)

// missing lists the signals of want that are not in present, in the order of want.
func missing(want []Signal, present map[Signal]bool) []Signal {
	var out []Signal
	for _, s := range want {
		if !present[s] {
			out = append(out, s)
		}
	}
	return out
}
