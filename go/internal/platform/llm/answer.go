package llm

import (
	"bytes"
	"encoding/json"
	"errors"
	"strings"

	"github.com/santhosh-tekuri/jsonschema/v6"
)

const schemaURL = "urn:ctxflow:answer"

// noLoader refuses every reference to a schema outside the one of the request.
type noLoader struct{}

func (noLoader) Load(string) (any, error) {
	return nil, errors.New("external references are not allowed")
}

func compileSchema(raw json.RawMessage) (*jsonschema.Schema, error) {
	doc, err := jsonschema.UnmarshalJSON(bytes.NewReader(raw))
	if err != nil {
		return nil, err
	}
	compiler := jsonschema.NewCompiler()
	compiler.UseLoader(noLoader{})
	if err := compiler.AddResource(schemaURL, doc); err != nil {
		return nil, err
	}
	return compiler.Compile(schemaURL)
}

// checkAnswer returns the text as one JSON object, when it is one and it matches the schema.
func checkAnswer(schema *jsonschema.Schema, text string) (json.RawMessage, bool) {
	text = unfenced(text)
	value, err := jsonschema.UnmarshalJSON(strings.NewReader(text))
	if err != nil {
		return nil, false
	}
	if _, isObject := value.(map[string]any); !isObject || schema.Validate(value) != nil {
		return nil, false
	}
	return json.RawMessage(text), true
}

// The bounds of the search for an answer inside a text, so that a server cannot make it cost much.
const (
	maxWrappedText  = 256 << 10
	maxObjectStarts = 100
)

// findAnswer returns the answer that a compatible server wrote with text or a code fence around it: the one object of
// the text that matches the schema. None, or more than one, is no answer.
func findAnswer(schema *jsonschema.Schema, text string) (json.RawMessage, bool) {
	if len(text) > maxWrappedText {
		return nil, false
	}
	var found json.RawMessage
	starts := 0
	for at := strings.IndexByte(text, '{'); at >= 0; at = strings.IndexByte(text, '{') {
		if starts++; starts > maxObjectStarts {
			return nil, false
		}
		text = text[at:]
		var object json.RawMessage
		if json.NewDecoder(strings.NewReader(text)).Decode(&object) != nil {
			text = text[1:]
			continue
		}
		// What is inside a whole object is part of it, not another answer.
		text = text[len(object):]
		if answer, ok := checkAnswer(schema, string(object)); ok {
			if found != nil {
				return nil, false
			}
			found = answer
		}
	}
	return found, found != nil
}

// unfenced removes the Markdown code fence that a model without a structured format may put around its JSON.
func unfenced(text string) string {
	text = strings.TrimSpace(text)
	inner, ok := strings.CutPrefix(text, "```")
	if !ok {
		return text
	}
	inner, ok = strings.CutSuffix(inner, "```")
	if !ok {
		return text
	}
	return strings.TrimSpace(strings.TrimPrefix(inner, "json"))
}
