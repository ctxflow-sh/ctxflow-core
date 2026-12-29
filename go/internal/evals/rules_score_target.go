package evals

import "strings"

// shownName is the name of a person as a reader of scores sees it: none when it is blank or holds an email address,
// which not every reader may see.
func shownName(name string) *string {
	name = strings.TrimSpace(name)
	if name == "" || strings.ContainsRune(name, '@') {
		return nil
	}
	return &name
}
