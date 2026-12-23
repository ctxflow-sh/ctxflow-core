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
