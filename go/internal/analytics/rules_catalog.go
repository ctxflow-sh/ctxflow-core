package analytics

import "strings"

// Signal is the id of an ingestion signal, S1 to S11.
type Signal string

// The signals this version computes.
const (
	S1  Signal = "S1"
	S2  Signal = "S2"
	S3  Signal = "S3"
	S4  Signal = "S4"
	S5  Signal = "S5"
	S6  Signal = "S6"
	S9  Signal = "S9"
	S10 Signal = "S10"
)

// signalSpec is what a signal is and the integration that unlocks it.
type signalSpec struct {
	name       string
	unlockedBy string
}

// signalCatalog is the catalog of the signals the data views name (the twin of SIGNAL_CATALOG).
var signalCatalog = map[Signal]signalSpec{
	S1: {"Turn", "Agent spans (OTel GenAI invoke_agent, OpenInference AGENT/CHAIN, ctxflow-otel agent.turn)"},
	S2: {"Identity", "session.id / gen_ai.conversation.id and user.id on the spans"},
	S3: {"Tools", "Tool spans (execute_tool, OpenInference TOOL, ctxflow-otel tool calls)"},
	S4: {"Retrieval with IDs", "Retriever spans with document.id and score"},
	S5: {"Item metadata", "document.metadata on the retriever spans (the source_id keys)"},
	S6: {"Item content hash", "Item text hashes (ctxflow.retrieval.item_hashes) from the ctxflow SDK, or the text of the retrieved documents (retrieval.documents.{i}.document.content) on the retriever spans"},
	S9: {"Index writes", "ingest.upsert spans of the ctxflow SDK in your ingestion (chunk ids, source ids, text hashes). " +
		"An ingest.* span is a step with a known name; a generic step (ctxflow.step.name) does not count: it records derivation, not the state of an index"},
	S10: {"Source reads", "ingest.parse spans of the ctxflow SDK in your ingestion (source id, version, hash); a data.write span (a record write) counts too. " +
		"An ingest.* span is a step with a known name; a generic step (ctxflow.step.name) does not count: it records derivation, not the state of a source"},
}

const docsOrigin = "https://docs.ctxflow.sh"

// signalGuide is the guide page of the integration that brings each signal.
var signalGuide = map[Signal]string{
	S1:  docsOrigin + "/instrument/python-sdk/",
	S2:  docsOrigin + "/instrument/identity/",
	S3:  docsOrigin + "/instrument/retrieval/#a-complete-rag-turn",
	S4:  docsOrigin + "/instrument/retrieval/#a-complete-rag-turn",
	S5:  docsOrigin + "/instrument/retrieval/#source-identity",
	S6:  docsOrigin + "/instrument/retrieval/#source-identity",
	S9:  docsOrigin + "/instrument/ingestion/",
	S10: docsOrigin + "/instrument/ingestion/",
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
	n2Unlock = "ctxflow.source_hash on the source reads and on the chunks the ingestion writes (the ctxflow SDK sends both)"
	s4Unlock = signalCatalog[S4].name + ": " + signalCatalog[S4].unlockedBy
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
