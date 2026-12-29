package analytics

import (
	"context"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/apierr"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/db"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/tenant"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/wire"
)

// ConversationScoresQuery names the conversation (or the turn that has none) and the page of its answers.
type ConversationScoresQuery struct {
	ConversationRef, TurnRef string
	// ScoredOnly leaves the answers with no score out of the page, not out of the figures.
	ScoredOnly bool
	Limit      int
	// Cursor is the ref of the last turn of the previous page.
	Cursor string
}

// ReadConversationScores is the figures of the scores of every answer of a conversation and one page of its answers;
// NOT_FOUND when the environment has no such conversation or turn. The texts are read for the page only.
func (s *Service) ReadConversationScores(ctx context.Context, c tenant.Context, environmentID string, q ConversationScoresQuery) (out ConversationScores, err error) {
	if (q.ConversationRef == "") == (q.TurnRef == "") {
		return ConversationScores{}, apierr.NewValidation([]apierr.ValidationIssue{{
			Path: []any{"conversationRef"}, Message: "Give exactly one of conversationRef or turnRef",
		}})
	}
	err = s.read(ctx, c, environmentID, func(ctx context.Context, tx db.TenantTx, env db.Environment) error {
		thread, err := loadChatThread(ctx, tx, env, ChatQuery{ConversationRef: q.ConversationRef, TurnRef: q.TurnRef})
		if err != nil {
			return err
		}
		out, err = s.scoresOfThread(ctx, tx, env, thread, q)
		return err
	})
	return out, err
}

func (s *Service) scoresOfThread(ctx context.Context, tx db.TenantTx, env db.Environment, thread chatThread, q ConversationScoresQuery) (ConversationScores, error) {
	start, err := pageStart(thread.turns, q.Cursor)
	if err != nil {
		return ConversationScores{}, err
	}
	traceIDs := make([]string, len(thread.turns))
	for i, t := range thread.turns {
		traceIDs[i] = t.TraceID
	}
	values, err := s.scores.AnswerValues(ctx, tx, env, traceIDs, refsOfTurns(thread.turns))
	if err != nil {
		return ConversationScores{}, err
	}
	answers, steps := splitSteps(values)
	fields, scored := answerFigures(answers)
	out := ConversationScores{
		ConversationRef: thread.conversationRef, Title: thread.title, TurnCount: len(thread.turns), Fields: fields,
		Items: []ConversationAnswer{},
	}
	for _, n := range steps {
		out.StepScoreCount += n
	}
	for _, t := range thread.turns {
		if out.StepScoreTurnRef == nil && steps[t.TraceID] > 0 {
			out.StepScoreTurnRef = &t.Ref
		}
		if scored[t.TraceID] {
			out.ScoredCount++
		}
	}
	out.PrincipalRef = firstEndUser(thread.turns)
	if len(thread.turns) > 0 {
		out.Agent, out.StartedAt = agentRefOfTurn(thread.turns[0]), wire.ISOPtr(thread.turns[0].Turn.StartedAt)
	}
	places, more := answerPage(thread.turns, scored, q.ScoredOnly, start, q.Limit)
	out.Items, err = s.answersAt(ctx, tx, env, thread.turns, places)
	if more {
		out.NextCursor = &out.Items[len(out.Items)-1].TurnRef
	}
	return out, err
}

// refsOfTurns is the refs of the turns. The scores are read with those of the whole conversation, also for one page: turns
// of one trace share its scores and can be on different pages.
func refsOfTurns(turns []TurnView) []string {
	refs := make([]string, len(turns))
	for i, t := range turns {
		refs[i] = t.Ref
	}
	return refs
}

// answersAt is the answers at these places of the conversation, with their questions and scores.
func (s *Service) answersAt(ctx context.Context, tx db.TenantTx, env db.Environment, turns []TurnView, places []int) ([]ConversationAnswer, error) {
	out := make([]ConversationAnswer, len(places))
	if len(places) == 0 {
		return out, nil
	}
	views := make([]TurnView, len(places))
	traceIDs := make([]string, len(places))
	for i, at := range places {
		views[i], traceIDs[i] = turns[at], turns[at].TraceID
	}
	questions, err := readQuestions(ctx, tx, env, views)
	if err != nil {
		return nil, err
	}
	scores, err := s.scores.AnswerScores(ctx, tx, env, traceIDs, refsOfTurns(turns))
	if err != nil {
		return nil, err
	}
	for i, v := range views {
		list, question := scores[v.TraceID], questions[v.Ref]
		out[i] = ConversationAnswer{
			TurnRef: v.Ref, TraceID: v.TraceID, Seq: places[i] + 1, Question: question.text, Reason: question.reason,
			Scores: list.Items, ScoresTruncated: list.Truncated,
		}
		if question.reason != "" {
			out[i].QuestionState = stateNotFound
		}
	}
	return out, nil
}
