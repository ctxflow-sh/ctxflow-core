package analytics

// noteNoSelectionSteps is why the figure of the selection steps is unavailable.
const noteNoSelectionSteps = "No selection steps in this range"

// SelectionStepRow is what the calls of one selection step with one reason received and left out, as they declared it.
type SelectionStepRow struct {
	Step               string   `json:"step" doc:"The name of the step as the turn view shows it: its selection name, else its tool name, else the span name. A LlamaIndex reranker that OpenInference records is named after its class; the model of a reranker never names the step."`
	Reason             *string  `json:"reason" nullable:"true"`
	Calls              int      `json:"calls" doc:"Calls that did not fail."`
	FailedCalls        int      `json:"failedCalls" doc:"Failed calls. They count in no other field."`
	CallsWithoutInput  int      `json:"callsWithoutInput" doc:"Calls that did not report what they received, or reported an incomplete list of it. Not in received, discarded or rate."`
	CallsWithoutOutput int      `json:"callsWithoutOutput" doc:"Calls that reported what they received but not all of what they kept. Not in received, discarded or rate."`
	Received           int      `json:"received" doc:"Items with an id or a text hash that the other calls received."`
	Discarded          int      `json:"discarded" doc:"Items with an id or a text hash that the other calls left out."`
	Rate               *float64 `json:"rate" nullable:"true" doc:"discarded / received; null when received is 0."`
}

// SelectionStepList is a page of the selection steps of a range.
type SelectionStepList struct {
	Items      []SelectionStepRow `json:"items"`
	NextCursor *string            `json:"nextCursor" nullable:"true" minLength:"1"`
}

// SelectionSteps is the response of the selection steps view.
type SelectionSteps struct {
	EnvironmentID string
	Range         AppliedRange
	Result        Figure[SelectionStepList]
}

// discardRate is discarded over received, nil when nothing was received.
func discardRate(discarded, received int) *float64 {
	if received == 0 {
		return nil
	}
	return new(ratioOf(discarded, received).Ratio)
}
