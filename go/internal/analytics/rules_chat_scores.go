package analytics

import (
	"math"
	"slices"
	"strings"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/scoring"
)

// The scores of the answers of a whole conversation. Pure.

const (
	// disagreement is how far apart the average of the people and the value of the judge of an answer are when they
	// count as different, on the 0 to 1 scale (like is 1, dislike 0).
	disagreement = 0.5
	// roundingSlack keeps a difference of exactly disagreement from falling short of it by the rounding of floats.
	roundingSlack = 1e-9
)

// The sources the difference is of.
const (
	sourcePeople = "human"
	sourceJudge  = "judge"
)

// ConversationScoreSource is the current scores one kind of author gave to the answers in one field.
type ConversationScoreSource struct {
	Source string `json:"source" enum:"api,judge,human,end_user"`
	// Answers is the answers with a score of the field by this kind of author.
	Answers int `json:"answers"`
	Scores  int `json:"scores"`
	// Average is from 0 to 1; null for a like field and a text field.
	Average *float64 `json:"average" nullable:"true"`
	// Likes and Dislikes count the scores of a like field; both are 0 for any other.
	Likes    int `json:"likes"`
	Dislikes int `json:"dislikes"`
	// Judges is the evaluators behind the scores of the judges; 0 for any other source.
	Judges int `json:"judges"`
}

// ConversationScoreField is one field of the answers of a conversation. Kinds of author are never averaged together.
type ConversationScoreField struct {
	FieldID   string `json:"fieldId"`
	Field     string `json:"field"`
	ValueType string `json:"valueType" enum:"number,like,text"`
	// Differing is the answers where the average of the people and the value of the judge are 0.5 or more apart.
	Differing int                       `json:"differing"`
	Sources   []ConversationScoreSource `json:"sources" nullable:"false"`
}

// ConversationAnswer is one answer of a conversation with its current scores.
type ConversationAnswer struct {
	TurnRef string `json:"turnRef"`
	TraceID string `json:"traceId"`
	// Seq is the place of the answer in the conversation, from 1.
	Seq int `json:"seq"`
	// Question is the start of the question: untrusted text. Empty when there is no text to show.
	Question string `json:"question"`
	// QuestionState is not_found when the input does not tell the question, with Reason why; else both are absent.
	QuestionState   string              `json:"questionState,omitempty" enum:"not_found" doc:"not_found when the input does not tell the question."`
	Reason          string              `json:"reason,omitempty" enum:"answered,no_person,no_role,cut_after,cut_before" doc:"Why the question is not found; only with questionState not_found."`
	Scores          []scoring.ScoreBody `json:"scores" nullable:"false"`
	ScoresTruncated bool                `json:"scoresTruncated"`
}

// ConversationScores is the scores of the answers of a conversation: the figures of all of them and one page of them.
type ConversationScores struct {
	// ConversationRef is null for a turn that has no conversation.
	ConversationRef *string `json:"conversationRef" nullable:"true"`
	Title           *string `json:"title" nullable:"true"`
	// Agent is put on the wire by the transport, which declares it nullable.
	Agent        *AgentRef `json:"-"`
	PrincipalRef *string   `json:"principalRef" nullable:"true"`
	StartedAt    *string   `json:"startedAt" nullable:"true" format:"date-time"`
	TurnCount    int       `json:"turnCount"`
	// ScoredCount is the answers with a current score.
	ScoredCount int `json:"scoredCount"`
	// StepScoreCount is the current scores of steps and items inside the answers, which no figure here counts.
	StepScoreCount int `json:"stepScoreCount"`
	// StepScoreTurnRef is the first answer with one of those; null when there is none.
	StepScoreTurnRef *string                  `json:"stepScoreTurnRef" nullable:"true"`
	Fields           []ConversationScoreField `json:"fields" nullable:"false"`
	Items            []ConversationAnswer     `json:"items" nullable:"false"`
	NextCursor       *string                  `json:"nextCursor" nullable:"true" minLength:"1"`
}

// sourceTally adds up the scores of one field and kind of author.
type sourceTally struct {
	traces        map[string]bool
	scores, likes int
	total         float64
	judges        map[string]bool
	// byTrace is the sum and number of the values of each answer.
	byTrace map[string][2]float64
}

// fieldTally adds up one field.
type fieldTally struct {
	field   ConversationScoreField
	sources map[string]*sourceTally
}

// splitSteps is the values of the whole answers, and the number per trace of those of their steps and items.
func splitSteps(values []scoring.AnswerValue) (answers []scoring.AnswerValue, steps map[string]int) {
	steps = map[string]int{}
	for _, v := range values {
		if v.OfStep {
			steps[v.TraceID]++
		} else {
			answers = append(answers, v)
		}
	}
	return answers, steps
}

// answerFigures is the figures of each field, in the order the values come in, and the traces with a score.
func answerFigures(values []scoring.AnswerValue) (fields []ConversationScoreField, scored map[string]bool) {
	scored = map[string]bool{}
	tallies := map[string]*fieldTally{}
	var order []*fieldTally
	for _, v := range values {
		scored[v.TraceID] = true
		f := tallies[v.FieldID]
		if f == nil {
			f = &fieldTally{
				field:   ConversationScoreField{FieldID: v.FieldID, Field: v.Field, ValueType: v.ValueType},
				sources: map[string]*sourceTally{},
			}
			tallies[v.FieldID], order = f, append(order, f)
		}
		f.add(v)
	}
	fields = make([]ConversationScoreField, len(order))
	for i, f := range order {
		fields[i] = f.figures()
	}
	return fields, scored
}

func (f *fieldTally) add(v scoring.AnswerValue) {
	t := f.sources[v.Source]
	if t == nil {
		t = &sourceTally{traces: map[string]bool{}, judges: map[string]bool{}, byTrace: map[string][2]float64{}}
		f.sources[v.Source] = t
	}
	t.traces[v.TraceID] = true
	t.scores++
	if v.Judge != "" {
		t.judges[v.Judge] = true
	}
	if v.Value == nil {
		return
	}
	if *v.Value >= 1 {
		t.likes++
	}
	t.total += *v.Value
	sum := t.byTrace[v.TraceID]
	t.byTrace[v.TraceID] = [2]float64{sum[0] + *v.Value, sum[1] + 1}
}

func (f *fieldTally) figures() ConversationScoreField {
	out := f.field
	out.Sources = []ConversationScoreSource{}
	for source, t := range f.sources {
		s := ConversationScoreSource{Source: source, Answers: len(t.traces), Scores: t.scores, Judges: len(t.judges)}
		switch out.ValueType {
		case "like":
			s.Likes, s.Dislikes = t.likes, t.scores-t.likes
		case "number":
			s.Average = new(t.total / float64(t.scores))
		}
		out.Sources = append(out.Sources, s)
	}
	slices.SortFunc(out.Sources, func(a, b ConversationScoreSource) int { return strings.Compare(a.Source, b.Source) })
	out.Differing = differing(f.sources[sourcePeople], f.sources[sourceJudge])
	return out
}

// differing is the answers where the two kinds of author are disagreement or more apart.
func differing(people, judge *sourceTally) int {
	if people == nil || judge == nil {
		return 0
	}
	n := 0
	for trace, p := range people.byTrace {
		if j, ok := judge.byTrace[trace]; ok && math.Abs(p[0]/p[1]-j[0]/j[1]) >= disagreement-roundingSlack {
			n++
		}
	}
	return n
}

// answerPage is the places of up to limit turns from start, only the scored ones when asked, and whether more follow.
func answerPage(turns []TurnView, scored map[string]bool, scoredOnly bool, start, limit int) (places []int, more bool) {
	for i := start; i < len(turns); i++ {
		if scoredOnly && !scored[turns[i].TraceID] {
			continue
		}
		if len(places) == limit {
			return places, true
		}
		places = append(places, i)
	}
	return places, false
}
