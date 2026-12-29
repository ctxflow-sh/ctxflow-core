package analytics

import (
	"context"
	"net/http"
	"strings"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/api"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/api/guard"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/apierr"
)

// ArtifactNodeBody is the wire form of ArtifactNode.
type ArtifactNodeBody struct {
	ID              string                            `json:"id"`
	Type            string                            `json:"type" enum:"artifact"`
	Kind            string                            `json:"kind"`
	Ref             string                            `json:"ref"`
	Depth           int                               `json:"depth"`
	Start           bool                              `json:"start"`
	VersionKey      *string                           `json:"versionKey" nullable:"true"`
	VersionLabel    *string                           `json:"versionLabel" nullable:"true"`
	VersionOrdinal  *int                              `json:"versionOrdinal" nullable:"true"`
	FirstSeenAt     *string                           `json:"firstSeenAt" nullable:"true"`
	VersionState    string                            `json:"versionState" enum:"current,replaced,deleted,unknown"`
	NowVersionLabel *string                           `json:"nowVersionLabel" nullable:"true"`
	Namespaces      []string                          `json:"namespaces"`
	Plain           *string                           `json:"plain" nullable:"true" enum:"value,value_hash"`
	Ambiguous       api.Nullable[AmbiguousCandidates] `json:"ambiguous"`
	Facts           ArtifactFacts                     `json:"facts"`
	AtRead          api.Nullable[AtRead]              `json:"atRead"`
}

func artifactBody(a *ArtifactNode) *ArtifactNodeBody {
	return &ArtifactNodeBody{
		ID: a.ID, Type: a.Type, Kind: a.Kind, Ref: a.Ref, Depth: a.Depth, Start: a.Start, VersionKey: a.VersionKey,
		VersionLabel: a.VersionLabel, VersionOrdinal: a.VersionOrdinal, FirstSeenAt: a.FirstSeenAt, VersionState: a.VersionState,
		NowVersionLabel: a.NowVersionLabel, Namespaces: a.Namespaces, Plain: a.Plain, Ambiguous: api.Nullable[AmbiguousCandidates]{Value: a.Ambiguous},
		Facts: a.Facts, AtRead: api.Nullable[AtRead]{Value: a.AtRead},
	}
}

// ProvenanceNode is an artifact, a step, a turn or a group.
type ProvenanceNode = api.Either[ArtifactNodeBody, api.Either[StepNode, api.Either[TurnNode, GroupNode]]]

// ProvenanceGraph is the chain of an item, an artifact or a pipeline run. It holds no content: ids, versions, declared
// names, counts and states.
type ProvenanceGraph struct {
	Direction    string                       `json:"direction" enum:"backward,forward"`
	Nodes        []ProvenanceNode             `json:"nodes"`
	Edges        []ProvenanceEdge             `json:"edges"`
	Start        ProvenanceStart              `json:"start"`
	Bounds       ProvenanceBounds             `json:"bounds"`
	Instrumented bool                         `json:"instrumented"`
	Chain        api.Nullable[ChainFreshness] `json:"chain"`
}

func nodeView(n provNode) ProvenanceNode {
	switch {
	case n.art != nil:
		return ProvenanceNode{A: artifactBody(n.art)}
	case n.step != nil:
		return ProvenanceNode{B: &api.Either[StepNode, api.Either[TurnNode, GroupNode]]{A: n.step}}
	case n.turn != nil:
		return ProvenanceNode{B: &api.Either[StepNode, api.Either[TurnNode, GroupNode]]{
			B: &api.Either[TurnNode, GroupNode]{A: n.turn},
		}}
	}
	return ProvenanceNode{B: &api.Either[StepNode, api.Either[TurnNode, GroupNode]]{
		B: &api.Either[TurnNode, GroupNode]{B: n.group},
	}}
}

func graphBody(r ProvenanceResult) ProvenanceGraph {
	nodes := make([]ProvenanceNode, len(r.Nodes))
	for i, n := range r.Nodes {
		nodes[i] = nodeView(n)
	}
	return ProvenanceGraph{Direction: r.Direction, Nodes: nodes, Edges: r.Edges, Start: r.Start, Bounds: r.Bounds, Instrumented: r.Instrumented, Chain: api.Nullable[ChainFreshness]{Value: r.Chain}}
}

const (
	maxExpandKeys = 8
)

type provenanceInput struct {
	EnvironmentPath
	Start     string               `query:"start" required:"true" enum:"item,run,artifact" doc:"What the graph starts from: a read item, a pipeline run or an artifact."`
	Turn      string               `query:"turn" minLength:"1" maxLength:"256" doc:"start=item: the turn ref."`
	Call      string               `query:"call" minLength:"1" maxLength:"256" doc:"start=item: the span ref of the tool call."`
	Rank      api.Optional[int]    `query:"rank" minimum:"0" maximum:"1000000" doc:"start=item: the rank of the item."`
	Run       string               `query:"run" minLength:"1" maxLength:"256" doc:"start=run: the run ref."`
	Kind      api.Optional[string] `query:"kind" maxLength:"200" doc:"start=artifact: the kind, empty for a plain value."`
	Ref       string               `query:"ref" minLength:"1" maxLength:"4096" doc:"start=artifact: the artifact ref."`
	Version   api.Optional[string] `query:"version" maxLength:"4096" doc:"start=artifact: the version key (empty is the key of no version); the newest one when omitted."`
	Direction string               `query:"direction" enum:"backward,forward" doc:"Which way to walk; by default backward from an item or an artifact and forward from a run."`
	Depth     int                  `query:"depth" minimum:"1" maximum:"12" default:"6" doc:"Steps to walk from the start."`
	Expand    string               `query:"expand" maxLength:"4000" doc:"Group keys to open, comma separated."`
}

type provenanceOutput struct{ Body ProvenanceGraph }

func requireField(ok bool, field string) error {
	if ok {
		return nil
	}
	return validationAt(field, "Required for this start")
}

// check refuses a query that lacks the fields of its start or whose expand list is not valid.
func (in *provenanceInput) check() error {
	required := map[string]error{
		"item":     firstError(requireField(in.Turn != "", "turn"), requireField(in.Call != "", "call"), requireField(in.Rank.IsSet, "rank")),
		"run":      requireField(in.Run != "", "run"),
		"artifact": firstError(requireField(in.Kind.IsSet, "kind"), requireField(in.Ref != "", "ref")),
	}
	if err := required[in.Start]; err != nil {
		return err
	}
	_, err := in.expandKeys()
	return err
}

func firstError(errs ...error) error {
	for _, e := range errs {
		if e != nil {
			return e
		}
	}
	return nil
}

// expandKeys are the group keys of `expand`: up to maxExpandKeys, each 1 to 400 characters. A key that is too long is
// an issue at its position in the list; too many keys is an issue at `expand`.
func (in *provenanceInput) expandKeys() ([]string, error) {
	var keys []string
	var issues []apierr.ValidationIssue
	for k := range strings.SplitSeq(in.Expand, ",") {
		if k == "" {
			continue
		}
		if len(k) > 400 {
			issues = append(issues, apierr.ValidationIssue{Path: []any{"expand", len(keys)}, Message: "expected length <= 400"})
		}
		keys = append(keys, k)
	}
	if len(keys) > maxExpandKeys {
		issues = append(issues, apierr.ValidationIssue{Path: []any{"expand"}, Message: "expected array length <= 8"})
	}
	if len(issues) > 0 {
		return nil, apierr.NewValidation(issues)
	}
	return keys, nil
}

func (in *provenanceInput) query() (ProvenanceQuery, error) {
	keys, err := in.expandKeys()
	if err != nil {
		return ProvenanceQuery{}, err
	}
	q := ProvenanceQuery{
		Start: in.Start, Turn: in.Turn, Call: in.Call, Run: in.Run, Kind: in.Kind.Value, Ref: in.Ref,
		Direction: in.Direction, Depth: in.Depth, Expand: keys,
	}
	if in.Rank.IsSet {
		q.Rank = in.Rank.Value
	}
	if in.Version.IsSet {
		q.Version = &in.Version.Value
	}
	return q, nil
}

func registerProvenance(a *api.API, svc *Service) {
	api.Register(a, api.Operation{
		ID: "getProvenance", Method: http.MethodGet, Path: "/environments/{environmentId}/provenance", Tags: []string{environmentsTag},
		Summary: "Provenance graph of an item, an artifact or a pipeline run",
		Description: "From a context item (`start=item&turn&call&rank`), an artifact (`start=artifact&kind&ref&version`) or a pipeline run (`start=run&run`), " +
			"walked `backward` (where it came from) or `forward` (what came of it) up to `depth` steps. At most 40 nodes; siblings above 6 are groups that " +
			"`expand` opens. Never content: ids, versions, declared names, counts and states.",
		Audience: api.AudiencePublic, Status: api.StatusDone, Scope: api.ScopeProject, MCP: &api.MCP{Expose: true},
		Errors: []apierr.Code{apierr.Validation, apierr.NotFound},
	}, guard.Permission(readEnvironment), func(ctx context.Context, t guard.Tenant, in *provenanceInput) (*provenanceOutput, error) {
		if err := in.check(); err != nil {
			return nil, err
		}
		q, err := in.query()
		if err != nil {
			return nil, err
		}
		out, err := svc.Provenance(ctx, ctxOf(t), in.EnvironmentID, q)
		return &provenanceOutput{Body: graphBody(out)}, err
	})
}
