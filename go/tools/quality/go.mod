module github.com/ctxflow-sh/ctxflow-core/go/tools/quality

go 1.27

require (
	github.com/ctxflow-sh/ctxflow-core/go/tools/layers v0.0.0
	github.com/golangci/dupl v0.0.0-20260401084720-c99c5cf5c202
	go.yaml.in/yaml/v3 v3.0.6
)

replace github.com/ctxflow-sh/ctxflow-core/go/tools/layers => ../layers
