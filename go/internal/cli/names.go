package cli

import (
	"slices"
	"strings"
	"unicode"
)

// words splits an identifier or a label into lower-case words: at spaces, "-", "_", "." and at camel-case boundaries,
// an acronym being one word (getAPIKey is get, api, key).
func words(s string) []string {
	var out []string
	var word []rune
	flush := func() {
		if len(word) > 0 {
			out = append(out, strings.ToLower(string(word)))
			word = nil
		}
	}
	runes := []rune(s)
	for i, r := range runes {
		switch {
		case r == ' ' || r == '-' || r == '_' || r == '.':
			flush()
			continue
		case unicode.IsUpper(r) && i > 0:
			acronymEnd := i+1 < len(runes) && unicode.IsLower(runes[i+1])
			if !unicode.IsUpper(runes[i-1]) || acronymEnd {
				flush()
			}
		}
		word = append(word, r)
	}
	flush()
	return out
}

// kebab is the identifier as a command or flag name: projectId is project-id.
func kebab(s string) string { return strings.Join(words(s), "-") }

// singular is the word without its English plural ending, good enough to compare the words of a tag and an id.
func singular(word string) string {
	switch {
	case strings.HasSuffix(word, "ies"):
		return strings.TrimSuffix(word, "ies") + "y"
	case hasAnySuffix(word, "sses", "xes", "ches", "shes", "tuses"):
		return strings.TrimSuffix(word, "es")
	case hasAnySuffix(word, "ss", "us", "is"):
		return word
	}
	return strings.TrimSuffix(word, "s")
}

func hasAnySuffix(word string, suffixes ...string) bool {
	return slices.ContainsFunc(suffixes, func(suffix string) bool { return strings.HasSuffix(word, suffix) })
}

// groupName is the group of the operations of a tag: "API keys" is api-keys.
func groupName(tag string) string {
	return strings.ReplaceAll(strings.ToLower(tag), " ", "-")
}

// commandName is the operation id in words without the first run of words, never the first word, that repeats the
// words of the tag (singular and plural being the same); the whole id when there is none.
func commandName(tag, operationID string) string {
	name, label := words(operationID), words(tag)
	same := func(a, b string) bool { return singular(a) == singular(b) }
	for i := 1; len(label) > 0 && i+len(label) <= len(name); i++ {
		if slices.EqualFunc(name[i:i+len(label)], label, same) {
			return strings.Join(slices.Delete(name, i, i+len(label)), "-")
		}
	}
	return strings.Join(name, "-")
}
