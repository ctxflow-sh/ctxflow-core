package cli

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/api"
)

const (
	// fromStdin is the value of a flag that reads the standard input.
	fromStdin = "-"
	// apiSegment is the segment the paths of the API start with.
	apiSegment = "api"
)

// call is one request to the API, built from the flags before anything is sent.
type call struct {
	method string
	// path is under the base path of the API.
	path  string
	query url.Values
	body  []byte
	// flags are the flag of each input, by its name in the API.
	flags map[string]string
	// takes are the query parameters of the operation.
	takes map[string]bool
	// text is how the answer is written for a person.
	text api.TextOutput
}

// target is the path and query of the request.
func (c call) target() string {
	if len(c.query) == 0 {
		return c.path
	}
	return c.path + "?" + c.query.Encode()
}

// draft is a request being filled from the flags.
type draft struct {
	path  string
	query url.Values
	// fields are the fields of an object body; nil when --data is another JSON value or the operation takes no flags.
	fields map[string]json.RawMessage
	// flagged is true when a flag added a field to the body.
	flagged bool
}

// newCall builds the request of an endpoint from its flags and the value of --data (nil when not given).
func newCall(e endpoint, inputs []*input, data *string, stdin io.Reader) (call, error) {
	if err := readSecrets(inputs, data, stdin); err != nil {
		return call{}, err
	}
	body, fields, err := readBody(e, data, stdin)
	if err != nil {
		return call{}, err
	}
	if missing := missingFlags(inputs, fields); len(missing) > 0 {
		return call{}, fmt.Errorf("required flag(s) missing: %s", strings.Join(missing, ", "))
	}
	d := draft{path: e.path, query: url.Values{}, fields: fields}
	for _, in := range inputs {
		if !in.given {
			continue
		}
		if err := d.add(in); err != nil {
			return call{}, err
		}
	}
	if d.flagged || (body == nil && e.body != nil && e.body.required && d.fields != nil) {
		if body, err = json.Marshal(d.fields); err != nil {
			return call{}, err
		}
	}
	c := call{method: e.method, path: d.path, query: d.query, body: body, flags: map[string]string{}, takes: e.queries(), text: e.text}
	for _, f := range e.fields {
		c.flags[f.name] = f.flag
	}
	return c, nil
}

// readSecrets reads the value of the write-only flags from the standard input. It is never taken from the command line,
// where it would stay in the shell history, and no error repeats it.
func readSecrets(inputs []*input, data *string, stdin io.Reader) error {
	// reader is the flag that reads the standard input, which only one can.
	reader := ""
	if data != nil && *data == fromStdin {
		reader = "--" + flagData
	}
	var secret *input
	for _, in := range inputs {
		if !in.given || !in.field.writeOnly {
			continue
		}
		flag := "--" + in.field.flag
		if in.exposed {
			return fmt.Errorf("%s takes only %s: the value is read from the standard input, so that it does not stay in the shell history",
				flag, fromStdin)
		}
		if reader != "" {
			return fmt.Errorf("%s and %s cannot both read the standard input", reader, flag)
		}
		reader, secret = flag, in
	}
	if secret == nil {
		return nil
	}
	return secret.read(stdin)
}

// read takes the value of the input from r, without its final newline.
func (in *input) read(r io.Reader) error {
	value, err := io.ReadAll(r)
	if err != nil {
		return fmt.Errorf("read --%s from the standard input: %w", in.field.flag, err)
	}
	text, found := strings.CutSuffix(string(value), "\n")
	if found {
		text = strings.TrimSuffix(text, "\r")
	}
	if err := in.set(text); err != nil {
		return fmt.Errorf("--%s %w", in.field.flag, err)
	}
	return nil
}

// missingFlags names the required flags that were not given; a body field may come from --data instead.
func missingFlags(inputs []*input, fields map[string]json.RawMessage) []string {
	var missing []string
	for _, in := range inputs {
		f := in.field
		if in.given || !f.required {
			continue
		}
		if _, inData := fields[f.name]; f.in != inBody || !inData {
			missing = append(missing, "--"+f.flag)
		}
	}
	return missing
}

// add puts the value of a given flag in its place.
func (d *draft) add(in *input) error {
	f := in.field
	switch f.in {
	case inPath:
		value := strings.Join(in.texts, ",")
		if value == "" {
			return fmt.Errorf("--%s is empty", f.flag)
		}
		d.path = strings.ReplaceAll(d.path, "{"+f.name+"}", segment(value))
	case inQuery:
		if f.explode {
			d.query[f.name] = in.texts
		} else {
			d.query.Set(f.name, strings.Join(in.texts, ","))
		}
	case inBody:
		if d.fields == nil {
			return fmt.Errorf("--%s cannot be added to a --data that is not a JSON object", f.flag)
		}
		d.fields[f.name], d.flagged = in.raw, true
	}
	return nil
}

// segment escapes a value of the path. "." and ".." are escaped too: left as they are, they would change the path.
func segment(value string) string {
	if value == "." || value == ".." {
		return strings.ReplaceAll(value, ".", "%2E")
	}
	return url.PathEscape(value)
}

// readBody reads --data. It returns the body as given (nil without --data) and, for an object body, its fields, to
// which the body flags are added.
func readBody(e endpoint, data *string, stdin io.Reader) ([]byte, map[string]json.RawMessage, error) {
	if e.body == nil {
		return nil, nil, nil
	}
	fields := map[string]json.RawMessage{}
	if data == nil {
		if !e.body.object {
			if e.body.required {
				return nil, nil, errors.New("required flag(s) missing: --" + flagData)
			}
			fields = nil
		}
		return nil, fields, nil
	}
	body, err := dataBytes(*data, stdin)
	if err != nil {
		return nil, nil, err
	}
	if !json.Valid(body) {
		return nil, nil, errors.New("--data is not valid JSON")
	}
	if json.Unmarshal(body, &fields) != nil || fields == nil {
		if e.body.object {
			return nil, nil, errors.New("--data must be a JSON object")
		}
		return body, nil, nil
	}
	return body, fields, nil
}

// dataBytes is the value of --data: the JSON itself, "@file", or "-" for the standard input.
func dataBytes(value string, stdin io.Reader) ([]byte, error) {
	switch {
	case value == fromStdin:
		b, err := io.ReadAll(stdin)
		if err != nil {
			return nil, fmt.Errorf("read --data from the standard input: %w", err)
		}
		return b, nil
	case strings.HasPrefix(value, "@"):
		b, err := os.ReadFile(filepath.Clean(value[1:]))
		if err != nil {
			return nil, fmt.Errorf("read --data: %w", err)
		}
		return b, nil
	}
	return []byte(value), nil
}

// parseBaseURL checks the URL of the server: https, or http for a loopback host only, so that a token never travels
// the network in the clear. The client adds the path of the API, so a URL that has it is refused.
func parseBaseURL(value string) (string, error) {
	u, err := url.Parse(value)
	if err != nil || u.Host == "" || (u.Scheme != "https" && u.Scheme != "http") {
		return "", errors.New("the server URL must be a full http or https URL")
	}
	// The text is checked: a "?" or a "#" with nothing after it leaves no trace in the parsed URL.
	if u.User != nil || strings.ContainsAny(value, "?#") {
		return "", errors.New("the server URL takes no user, query or fragment")
	}
	if u.Scheme == "http" && !loopback(u.Hostname()) {
		return "", errors.New("http is accepted only for a loopback host; use https")
	}
	segments := strings.Split(u.EscapedPath(), "/")
	if i := slices.Index(segments, apiSegment); i >= 0 {
		server := u.Scheme + "://" + u.Host + strings.TrimRight(strings.Join(segments[:i], "/"), "/")
		return "", fmt.Errorf("the server URL is given without the path of the API: use %s", server)
	}
	// Written in one way, so that a server has one stored credential however its URL is typed.
	u.Host = host(u)
	return strings.TrimRight(u.String(), "/"), nil
}

// host is the host of u written in one way: in lower case and without the default port of its scheme.
func host(u *url.URL) string {
	out := strings.ToLower(u.Host)
	if port := u.Port(); port == "" || port == defaultPorts[u.Scheme] {
		out = strings.TrimSuffix(out, ":"+port)
	}
	return out
}

var defaultPorts = map[string]string{"https": "443", "http": "80"}

func loopback(host string) bool {
	ip := net.ParseIP(host)
	return strings.EqualFold(host, "localhost") || (ip != nil && ip.IsLoopback())
}
