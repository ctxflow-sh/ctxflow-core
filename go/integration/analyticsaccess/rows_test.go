//go:build integration

package analyticsaccess

// conversationRow is a conversation of the list, as these tests read it.
type conversationRow struct {
	Key string `json:"key"`
	Ref string `json:"ref"`
}
