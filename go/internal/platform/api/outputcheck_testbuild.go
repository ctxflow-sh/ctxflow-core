//go:build testbuild

package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"reflect"
	"strconv"

	"github.com/danielgtaylor/huma/v2"
)

// checkOutput validates the body a handler returned against the response schema of its
// operation, and fails the request (a logged 500) when it does not match: a handler that breaks
// its own contract shows in the first test. Operations marked LargeRead are skipped, as the
// check costs as much as the read. It exists only in the test build (-tags testbuild).
func (a *API) checkOutput(oc *opContext, out any) error {
	if oc.op.LargeRead || out == nil {
		return nil
	}
	v := reflect.ValueOf(out)
	if v.Kind() == reflect.Pointer {
		v = v.Elem()
	}
	if v.Kind() != reflect.Struct || !v.FieldByName("Body").IsValid() {
		return nil
	}
	status := oc.doc.DefaultStatus
	if status == 0 {
		status = http.StatusOK
	}
	resp := oc.doc.Responses[strconv.Itoa(status)]
	if resp == nil || resp.Content["application/json"] == nil {
		return nil
	}
	raw, err := json.Marshal(v.FieldByName("Body").Interface())
	if err != nil {
		return fmt.Errorf("output of %s: %w", oc.op.ID, err)
	}
	var body any
	if err := json.Unmarshal(raw, &body); err != nil {
		return fmt.Errorf("output of %s: %w", oc.op.ID, err)
	}
	res := &huma.ValidateResult{}
	huma.Validate(a.reg, resp.Content["application/json"].Schema, huma.NewPathBuffer([]byte("body"), 4), huma.ModeReadFromServer, body, res)
	if len(res.Errors) > 0 {
		return fmt.Errorf("output of %s does not match its contract: %v", oc.op.ID, res.Errors)
	}
	return nil
}
