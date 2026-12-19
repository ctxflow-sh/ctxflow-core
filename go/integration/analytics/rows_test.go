//go:build integration

package analytics

// conversationRow is a conversation of the list, and callRow a tool call of the actions list, as these tests read them.
type (
	conversationRow struct {
		Key    string  `json:"key"`
		Ref    string  `json:"ref"`
		Title  *string `json:"title"`
		Topics struct {
			Tools         []string `json:"tools"`
			ToolCount     int      `json:"toolCount"`
			DocumentCount int      `json:"documentCount"`
		} `json:"topics"`
	}
	callRow struct {
		ConversationKey   string  `json:"conversationKey"`
		ConversationRef   string  `json:"conversationRef"`
		ConversationTitle *string `json:"conversationTitle"`
	}
)

// page is a page of a list of the API: the items and the cursor of the next page (null on the last).
type page[T any] struct {
	Items      []T     `json:"items"`
	NextCursor *string `json:"nextCursor"`
}

// metricRow is a metric of the environment metrics, and omissionKindRow a kind of the omission summary.
type (
	metricRow       struct{ Status string }
	omissionKindRow struct{ Count *int }
)
