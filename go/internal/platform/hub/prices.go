package hub

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/hub/hubapi"
)

// ModelPrices is an answer of the hub to a request for the list prices of the models.
type ModelPrices struct {
	// NotModified says that the list the caller has is still the current one: Body is nil.
	NotModified bool
	// ETag is the entity tag of the list, as received: the value to send on the next call.
	ETag string
	// Body is the answer as received: a JSON document by its content type, which the hub package does not decode.
	Body []byte
}

// ModelPrices reads the list prices. etag is the ETag of the list the caller has, as it received it; empty when it has
// none. Every failure is an *Error.
func (c *Client) ModelPrices(ctx context.Context, etag string) (ModelPrices, error) {
	params := &hubapi.ModelPricesParams{}
	if etag != "" {
		params.IfNoneMatch = &etag
	}
	res, err := c.api.ModelPrices(ctx, params)
	if err != nil {
		if failed, ok := errors.AsType[*Error](err); ok {
			return ModelPrices{}, failed
		}
		return ModelPrices{}, &Error{cause: fmt.Errorf("build the request: %w", err)}
	}
	defer func() { _ = res.Body.Close() }() // the body is in memory
	switch {
	case res.StatusCode == http.StatusOK:
		return readModelPrices(res)
	case res.StatusCode == http.StatusNotModified && etag != "":
		answer := ModelPrices{NotModified: true, ETag: res.Header.Get("ETag")}
		if answer.ETag == "" {
			answer.ETag = etag
		}
		return answer, nil
	}
	return ModelPrices{}, failure(res, nil)
}

// errNotJSON is the cause of the failure for a 200 answer of another content type.
var errNotJSON = errors.New("the answer is not JSON")

// readModelPrices takes the list of a 200 answer.
func readModelPrices(res *http.Response) (ModelPrices, error) {
	if !strings.Contains(res.Header.Get("Content-Type"), "json") {
		return ModelPrices{}, failure(res, errNotJSON)
	}
	body, err := io.ReadAll(res.Body)
	if err != nil {
		return ModelPrices{}, failure(res, fmt.Errorf("read the list: %w", err))
	}
	return ModelPrices{ETag: res.Header.Get("ETag"), Body: body}, nil
}
