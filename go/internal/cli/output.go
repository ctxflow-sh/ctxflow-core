package cli

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strings"
)

// output is where the answer of a command goes and in what form.
type output struct {
	out, notices io.Writer
	json         bool
}

// run sends the request of a command and prints its answer, with every page of it when all is set. Nothing is printed
// before every request has succeeded.
func (o output) run(ctx context.Context, to server, c call, all bool) error {
	res, err := to.send(ctx, c)
	if err != nil {
		return err
	}
	if res.status == http.StatusNoContent {
		if !o.json {
			o.notice("Done.")
		}
		return nil
	}
	if o.json && !all {
		return o.writeJSON(res.body)
	}
	answer, err := decodeAnswer(res.body)
	if err != nil {
		return &failure{status: exitFailed, message: fmt.Sprintf("read the answer: %v", err)}
	}
	merged := false
	if all {
		if merged, err = allPages(ctx, to, c, answer); err != nil {
			return err
		}
	}
	switch {
	case !o.json:
		return o.text(c, answer, all)
	case !merged:
		return o.writeJSON(res.body)
	}
	body, err := encodeAnswer(answer)
	if err != nil {
		return &failure{status: exitFailed, message: fmt.Sprintf("write the answer: %v", err)}
	}
	return o.writeJSON(body)
}

// writeJSON writes a JSON value and a newline, with nothing raw that a terminal would obey.
func (o output) writeJSON(body []byte) error {
	return o.write(append(escapeJSON(bytes.TrimSpace(body)), '\n'))
}

// writeObject writes fields as a JSON object.
func (o output) writeObject(fields object) error {
	body, err := encodeAnswer(fields)
	if err != nil {
		return &failure{status: exitFailed, message: fmt.Sprintf("write the answer: %v", err)}
	}
	return o.writeJSON(body)
}

// text prints the answer for a person, and says when there is more of it.
func (o output) text(c call, answer any, all bool) error {
	r := render(answer, paged(c.takes), c.text)
	if err := o.print(r); err != nil {
		return err
	}
	if !all {
		o.more(c, answer)
	}
	return nil
}

// print writes a rendering and says what it leaves out, or that its list is empty.
func (o output) print(r rendering) error {
	if err := o.write([]byte(r.text)); err != nil {
		return err
	}
	if r.emptyList {
		o.notice("No results.")
	}
	if len(r.omitted) > 0 {
		o.notice("Not shown: " + strings.Join(r.omitted, ", ") + ". Use --" + flagJSON + " to see every field.")
	}
	return nil
}

// more says how to get the rest of a list that has more pages.
func (o output) more(c call, answer any) {
	p, ok := findPage(answer)
	if !ok {
		return
	}
	param, next, found := p.next(answer)
	if !found || !c.takes[param] {
		return
	}
	following := []string{"--" + param, shellWord(next)}
	// The next page needs what the server chose for this one.
	for _, s := range c.chosen(answer) {
		following = append(following, "--"+c.flags[s.param], shellWord(s.value))
	}
	o.notice(fmt.Sprintf("There is more: --%s gets every page, %s the next one.", flagAll, strings.Join(following, " ")))
}

// plainWord is a word that a POSIX shell takes as it is.
var plainWord = regexp.MustCompile(`^[A-Za-z0-9_.=-]+$`)

// shellWord is value as it is typed in a POSIX shell: the server chooses it, and it is meant to be copied.
func shellWord(value string) string {
	if plainWord.MatchString(value) {
		return value
	}
	return "'" + strings.ReplaceAll(value, "'", `'\''`) + "'"
}

func (o output) notice(message string) { _, _ = fmt.Fprintln(o.notices, message) }

func (o output) write(data []byte) error {
	if _, err := o.out.Write(data); err != nil {
		return &failure{status: exitFailed, message: fmt.Sprintf("write the answer: %v", err)}
	}
	return nil
}
