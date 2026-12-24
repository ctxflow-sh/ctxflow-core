package export

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/limits"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/api"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/api/guard"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/apierr"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/tenant"
)

// exportPath is the export route. It is outside the contract (a stream), and a key may call it.
const exportPath = "/api/v1/projects/{projectId}/export"

// Meter takes one unit of a per-day limit of an organization; the limits module implements it.
type Meter interface {
	ConsumeDaily(ctx context.Context, tenantID string, name limits.Name, at time.Time) (bool, error)
}

// Handler is the transport of the export.
type Handler struct {
	api   *api.API
	svc   *Service
	meter Meter
	log   *slog.Logger
	now   func() time.Time
}

// Register mounts the export route on a.
func Register(a *api.API, svc *Service, meter Meter, log *slog.Logger) {
	h := &Handler{api: a, svc: svc, meter: meter, log: log, now: time.Now}
	perm := guard.Can("project", "export")
	api.Raw(a, http.MethodGet, exportPath, perm, h.export, api.AcceptKeys())
}

// export streams a project: NDJSON by default (a manifest, the score fields, the ledger rows, the text rows and the
// scores of each environment, and an `end` line with the counts), or one table as CSV with
// `format=csv&type=events|text|score_fields|scores`. It is streamed page by page, never buffered. A stream that fails stops without the `end` line, so a broken download never looks complete.
func (h *Handler) export(w http.ResponseWriter, r *http.Request, t guard.Tenant) {
	ctx := r.Context()
	c := tenant.From(t)
	projectID := api.PathParam(r, "projectId")
	query, issues := ParseQuery(r.URL.Query())
	if len(issues) > 0 {
		h.api.WriteError(w, apierr.NewValidation(validationIssues(issues)))
		return
	}
	at := h.now()
	opened, err := h.svc.Open(ctx, c, projectID, at)
	if err != nil {
		h.api.WriteError(w, err)
		return
	}
	// Counted once the project is known and the stream is about to start: a stream that fails afterwards still counts.
	taken, err := h.meter.ConsumeDaily(ctx, c.TenantID, limits.ExportPerDay, at)
	if err != nil {
		h.api.WriteError(w, err)
		return
	}
	if !taken {
		w.Header().Set("Retry-After", strconv.Itoa(retryAfter(at)))
		h.api.WriteError(w, apierr.New(apierr.RateLimited, "Daily export limit reached for this organization. Try again after 00:00 UTC."))
		return
	}
	s := &stream{h: h, c: c, projectID: projectID, opened: opened, w: w, rc: http.NewResponseController(w)}
	contentType, filename := "application/x-ndjson", opened.Manifest.Project.Slug+"-"+at.UTC().Format("2006-01-02")+".ndjson"
	if query.CSV {
		contentType = "text/csv; charset=utf-8"
		filename = opened.Manifest.Project.Slug + "-" + query.Type + "-" + at.UTC().Format("2006-01-02") + ".csv"
	}
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("Content-Disposition", `attachment; filename="`+filename+`"`)
	if err := s.run(ctx, query); err != nil {
		level := slog.LevelError
		if errors.Is(err, context.Canceled) {
			level = slog.LevelWarn // the client went away
		}
		h.log.Log(ctx, level, "export: stream failed", "tenantId", c.TenantID, "projectId", projectID, "error", err.Error())
		// No `end` line: the client sees a broken download.
		panic(http.ErrAbortHandler)
	}
}

// retryAfter is the whole seconds until the next UTC day, at least 1.
func retryAfter(at time.Time) int {
	return max(1, int(math.Ceil(limits.NextUTCDayStart(at).Sub(at).Seconds())))
}

func validationIssues(issues []QueryIssue) []apierr.ValidationIssue {
	out := make([]apierr.ValidationIssue, len(issues))
	for i, q := range issues {
		out[i] = apierr.ValidationIssue{Path: []any{q.Field}, Message: q.Message}
	}
	return out
}

// stream writes an export to a response.
type stream struct {
	h         *Handler
	c         tenant.Context
	projectID string
	opened    Opened
	w         http.ResponseWriter
	rc        *http.ResponseController
}

func (s *stream) run(ctx context.Context, q Query) error {
	if q.CSV {
		return s.csv(ctx, q.Type)
	}
	return s.ndjson(ctx)
}

// write sends text and flushes it, so the client reads page by page and a slow client slows the reads down.
func (s *stream) write(text string) error {
	if _, err := s.w.Write([]byte(text)); err != nil {
		return err
	}
	return s.rc.Flush()
}

// line is the NDJSON text of one line, written as JSON.stringify writes it: `<`, `>`, `&`, U+2028 and U+2029 stay raw.
func line(v any) (string, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return "", err
	}
	return string(rawLineSeparators(buf.Bytes())), nil
}

// rawLineSeparators turns the `\u2028` and `\u2029` escapes of encoded JSON back to the characters, which the
// encoder escapes even with HTML escaping off. An escaped backslash is skipped, so the text `\\u2028` is kept.
func rawLineSeparators(b []byte) []byte {
	out := make([]byte, 0, len(b))
	for i := 0; i < len(b); i++ {
		if b[i] != '\\' || i+1 >= len(b) {
			out = append(out, b[i])
			continue
		}
		if b[i+1] == 'u' && i+5 < len(b) && b[i+2] == '2' && b[i+3] == '0' && b[i+4] == '2' && (b[i+5] == '8' || b[i+5] == '9') {
			out = append(out, 0xE2, 0x80, 0xA8+(b[i+5]-'8'))
			i += 5
			continue
		}
		out = append(out, b[i], b[i+1])
		i++
	}
	return out
}

// each walks the pages of fetch from the start of an environment and passes each page's lines to emit.
func each[T, C any](fetch func(after C) (Page[T, C], error), emit func([]T) error) error {
	var after C
	for {
		page, err := fetch(after)
		if err != nil {
			return err
		}
		if len(page.Lines) > 0 {
			if err := emit(page.Lines); err != nil {
				return err
			}
		}
		if !page.More {
			return nil
		}
		after = page.Next
	}
}

func (s *stream) events(ctx context.Context, env EnvironmentRef, emit func([]EventLine) error) error {
	cut := s.opened.Cut[env.ID]
	return each(func(after int64) (Page[EventLine, int64], error) {
		return s.h.svc.Events(ctx, s.c, s.projectID, env.ID, after, cut)
	}, emit)
}

func (s *stream) texts(ctx context.Context, env EnvironmentRef, emit func([]TextLine) error) error {
	cut := s.opened.Cut[env.ID]
	return each(func(after int64) (Page[TextLine, int64], error) {
		return s.h.svc.Texts(ctx, s.c, s.projectID, env.ID, after, cut)
	}, emit)
}

func (s *stream) scores(ctx context.Context, env EnvironmentRef, emit func([]ScoreLine) error) error {
	return each(func(after ScorePosition) (Page[ScoreLine, ScorePosition], error) {
		return s.h.svc.Scores(ctx, s.c, s.projectID, env.ID, after, s.opened.ScoresCut)
	}, emit)
}

// ndjson streams the manifest, the score fields, each environment's events, text and scores, then the `end` line with
// the counts.
func (s *stream) ndjson(ctx context.Context) error {
	var counts Counts
	first, err := line(s.opened.Manifest)
	if err != nil {
		return err
	}
	if err := s.write(first); err != nil {
		return err
	}
	counts.ScoreField = len(s.opened.Fields)
	if err := writeLines(s, s.opened.Fields); err != nil {
		return err
	}
	for _, env := range s.opened.Manifest.Environments {
		err := s.events(ctx, env, func(lines []EventLine) error {
			counts.Event += len(lines)
			return writeLines(s, lines)
		})
		if err != nil {
			return err
		}
		err = s.texts(ctx, env, func(lines []TextLine) error {
			counts.Text += len(lines)
			return writeLines(s, lines)
		})
		if err != nil {
			return err
		}
		err = s.scores(ctx, env, func(lines []ScoreLine) error {
			counts.Score += len(lines)
			return writeLines(s, lines)
		})
		if err != nil {
			return err
		}
	}
	last, err := line(EndLine{Type: "end", Counts: counts})
	if err != nil {
		return err
	}
	return s.write(last)
}

// writeLines sends lines as NDJSON.
func writeLines[T any](s *stream, lines []T) error {
	var out strings.Builder
	for _, l := range lines {
		text, err := line(l)
		if err != nil {
			return err
		}
		out.WriteString(text)
	}
	return s.write(out.String())
}

// csvTable streams one table of every environment under one header row; walk reads the pages of one environment.
func csvTable[T any](s *stream, columns []string, cells func(T) []any, walk func(EnvironmentRef, func([]T) error) error) error {
	if err := s.write(header(columns)); err != nil {
		return err
	}
	for _, env := range s.opened.Manifest.Environments {
		err := walk(env, func(lines []T) error { return writeRecords(s, lines, cells) })
		if err != nil {
			return err
		}
	}
	return nil
}

// writeRecords sends lines as CSV records.
func writeRecords[T any](s *stream, lines []T, cells func(T) []any) error {
	var out strings.Builder
	for _, l := range lines {
		out.WriteString(CSVRecord(cells(l)))
	}
	return s.write(out.String())
}

// csv streams one table of every environment, or the score fields of the project.
func (s *stream) csv(ctx context.Context, table string) error {
	switch table {
	case "events":
		return csvTable(s, EventColumns, EventCells, func(env EnvironmentRef, emit func([]EventLine) error) error {
			return s.events(ctx, env, emit)
		})
	case "text":
		return csvTable(s, TextColumns, TextCells, func(env EnvironmentRef, emit func([]TextLine) error) error {
			return s.texts(ctx, env, emit)
		})
	case "scores":
		return csvTable(s, ScoreColumns, ScoreCells, func(env EnvironmentRef, emit func([]ScoreLine) error) error {
			return s.scores(ctx, env, emit)
		})
	}
	if err := s.write(header(ScoreFieldColumns)); err != nil {
		return err
	}
	return writeRecords(s, s.opened.Fields, ScoreFieldCells)
}

// header is the header row of a CSV table.
func header(columns []string) string { return strings.Join(columns, ",") + "\r\n" }
