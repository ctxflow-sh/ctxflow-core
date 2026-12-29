//go:build integration

package modelprices

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/integration/harness"
)

// The calls send 1,000,000 input tokens and no output, so the amount of a turn is the input price that applied.

const (
	refreshWait = 60 * time.Second
	copyPath    = "ctxflow/model-prices.json"
)

func TestPriceList(t *testing.T) {
	t.Run("the newest list is used, kept on disk and renewed with its ETag", newestList)
	t.Run("an installation with no way to the hub starts and prices what it can", noHub)
	t.Run("a bad answer of the hub changes no cost", badAnswers)
	t.Run("the long context tier prices the whole call", longContext)
	t.Run("own prices come before the list, and the list of the provider before the one of the creator", priceOrder)
}

// project is an organization with one project and its owner, on any server of this run.
type project struct {
	tenant harness.Tenant
	owner  harness.Credential
}

func newListProject(t *testing.T, label string) project {
	t.Helper()
	tenant, cookie := harness.SeedOwnedTenant(t, label)
	return project{tenant: tenant, owner: harness.Credential{Cookie: cookie}}
}

// send ingests the turn trace: one call of model by provider with in input tokens.
func (p project) send(t *testing.T, s *harness.Server, trace int, provider, model string, in int) {
	t.Helper()
	harness.SendCostTurn(t, s, p.tenant, trace, "",
		harness.ChatCall("", trace, 2, provider, model, harness.TokenUsage(in, 0)...))
}

func (p project) turn(t *testing.T, s *harness.Server, trace int) harness.CostTurn {
	t.Helper()
	return harness.ReadCostTurn(t, s, p.owner, p.tenant, trace)
}

func (p project) assertCost(t *testing.T, s *harness.Server, trace int, amount string) {
	t.Helper()
	harness.AssertCost(t, p.turn(t, s, trace).Cost.TurnCost, harness.AvailableCost(amount, 1))
}

// awaitCost waits for the turn to cost amount: the list is renewed in the background.
func (p project) awaitCost(t *testing.T, s *harness.Server, trace int, amount string) {
	t.Helper()
	harness.Eventually(t, refreshWait, func() (bool, bool) {
		got := p.turn(t, s, trace).Cost.Amount
		return true, got != nil && *got == amount
	})
}

// listAt is a list with model-a by openai at input, checked age ago.
func listAt(t *testing.T, age time.Duration, input string, more ...harness.ListPrice) []byte {
	t.Helper()
	return harness.PriceList(t, time.Now().Add(-age),
		append([]harness.ListPrice{harness.NewListPrice("openai", "model-a", input)}, more...)...)
}

const tenDays = 10 * 24 * time.Hour

// server starts the core with the temporary directory dir, the bundled list and the hub at hubURL.
func server(t *testing.T, dir string, bundled harness.ServerOption, hubURL string, more ...harness.ServerOption) *harness.Server {
	t.Helper()
	opts := append([]harness.ServerOption{
		harness.WithEnv("TMPDIR", dir), bundled, harness.WithEnv("CTXFLOW_HUB_URL", hubURL),
		harness.WithEnv("CTXFLOW_PRICE_LIST_REFRESH_DAYS", ""), // the default period
	}, more...)
	return harness.StartServer(t, opts...)
}

func closedHub(t *testing.T) string {
	t.Helper()
	return "http://127.0.0.1:" + strconv.Itoa(harness.ClosedPort(t))
}

func newestList(t *testing.T) {
	const etag = `W/"abc"`
	hub := harness.StartPriceStub(t)
	hub.Reply(harness.PriceReply{Status: http.StatusOK, Body: listAt(t, 0, "3"), ETag: etag})
	dir := t.TempDir()
	bundled := harness.BundledList(t, listAt(t, tenDays, "2"))
	p := newListProject(t, "list-newest")

	s := server(t, dir, bundled, hub.URL)
	p.send(t, s, 1, "openai", "model-a", 1_000_000)
	p.awaitCost(t, s, 1, "3")
	harness.Equal(t, "If-None-Match of the calls", hub.Calls(), []string{""})
	s.Stop()

	// with the hub down, the downloaded list is still there
	s = server(t, dir, bundled, closedHub(t))
	p.assertCost(t, s, 1, "3")
	s.Stop()

	// a copy of today is not renewed: counted once the server is gone, so that no call is still to come
	s = server(t, dir, bundled, hub.URL)
	p.assertCost(t, s, 1, "3")
	s.Stop()
	harness.Equal(t, "calls with a copy of today", len(hub.Calls()), 1)

	// an old copy is renewed with its ETag, and a 304 keeps it
	ageCopy(t, dir, 30*24*time.Hour)
	hub.Reply(harness.PriceReply{Status: http.StatusNotModified, ETag: etag})
	noBundled := harness.BundledList(t, nil)
	s = server(t, dir, noBundled, hub.URL)
	p.assertCost(t, s, 1, "3")
	// the 304 has been dealt with once the copy is written again: it renews the time of the last successful check
	awaitRewritten(t, dir)
	p.assertCost(t, s, 1, "3")
	s.Stop()
	harness.Equal(t, "If-None-Match of the calls", hub.Calls(), []string{"", etag})

	s = server(t, dir, noBundled, hub.URL)
	p.assertCost(t, s, 1, "3")
	s.Stop()
	harness.Equal(t, "no call after the 304", hub.Calls(), []string{"", etag})
	p.assertCost(t, server(t, dir, noBundled, closedHub(t)), 1, "3")
}

// awaitRewritten waits until the downloaded copy, dated in the past by ageCopy, has been written again.
func awaitRewritten(t *testing.T, dir string) {
	t.Helper()
	harness.Eventually(t, refreshWait, func() (bool, bool) {
		info, err := os.Stat(filepath.Join(dir, copyPath))
		return true, err == nil && time.Since(info.ModTime()) < 24*time.Hour
	})
}

// ageCopy moves every time of the downloaded copy by into the past. Nothing else can make a copy old: the period is in
// whole days. It reads no more of the format than "JSON with times in it" (epoch numbers or RFC 3339 texts).
func ageCopy(t *testing.T, dir string, by time.Duration) {
	t.Helper()
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatalf("open %s: %v", dir, err)
	}
	defer func() { _ = root.Close() }()
	data, err := root.ReadFile(copyPath)
	if err != nil {
		t.Fatalf("the downloaded copy: %v", err)
	}
	var doc any
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	if err := dec.Decode(&doc); err != nil {
		t.Fatalf("the downloaded copy is not JSON: %v", err)
	}
	aged := 0
	doc = older(doc, by, &aged)
	if aged == 0 {
		t.Fatalf("the downloaded copy holds no time to move back: %s", data)
	}
	past := time.Now().Add(-by)
	if err := root.WriteFile(copyPath, []byte(harness.JSON(t, doc)), 0o600); err != nil {
		t.Fatalf("write the copy: %v", err)
	}
	if err := root.Chtimes(copyPath, past, past); err != nil {
		t.Fatalf("date the copy: %v", err)
	}
}

// older is v with its times moved back by, counted in aged.
func older(v any, by time.Duration, aged *int) any {
	switch x := v.(type) {
	case map[string]any:
		for k, item := range x {
			x[k] = older(item, by, aged)
		}
	case []any:
		for i, item := range x {
			x[i] = older(item, by, aged)
		}
	case json.Number:
		return olderEpoch(x, by, aged)
	case string:
		if at, err := time.Parse(time.RFC3339Nano, x); err == nil {
			*aged++
			return at.Add(-by).Format(time.RFC3339Nano)
		}
	}
	return v
}

// olderEpoch moves back a number that is a time of this century in seconds or milliseconds; others are left as they are.
func olderEpoch(n json.Number, by time.Duration, aged *int) any {
	i, err := n.Int64()
	switch {
	case err != nil:
	case i > 1e9 && i < 1e11:
		*aged++
		return i - int64(by/time.Second)
	case i > 1e12 && i < 1e14:
		*aged++
		return i - by.Milliseconds()
	}
	return n
}

func noHub(t *testing.T) {
	for _, c := range []struct {
		name, label  string
		bundled, off bool
	}{
		{"the hub is down, with a bundled list", "list-down", true, false},
		{"the hub is down, with no list", "list-none", false, false},
		{"renewal is off, with a bundled list", "list-off", true, true},
		{"renewal is off, with no list", "list-off-none", false, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			var body []byte
			if c.bundled {
				body = listAt(t, tenDays, "2")
			}
			hubURL, hub := closedHub(t), harness.StartPriceStub(t)
			var more []harness.ServerOption
			if c.off {
				// a hub that answers, to count that nobody calls it
				hub.Reply(harness.PriceReply{Status: http.StatusOK, Body: listAt(t, 0, "3")})
				hubURL, more = hub.URL, []harness.ServerOption{harness.WithEnv("CTXFLOW_PRICE_LIST_REFRESH_DAYS", "0")}
			}
			s := server(t, t.TempDir(), harness.BundledList(t, body), hubURL, more...)
			p := newListProject(t, c.label)
			p.send(t, s, 1, "openai", "model-a", 1_000_000)
			if c.bundled {
				p.assertCost(t, s, 1, "2")
			} else {
				p.assertNoList(t, s)
			}
			s.Stop()
			harness.Equal(t, "calls to the hub", len(hub.Calls()), 0)
		})
	}
}

// assertNoList checks that the turn 1 has no cost for want of a list, and that an own price still gives one.
func (p project) assertNoList(t *testing.T, s *harness.Server) {
	t.Helper()
	harness.AssertCost(t, p.turn(t, s, 1).Cost.TurnCost, harness.TurnCost{
		Status: "unavailable", Currency: "USD", TotalCalls: 1, Reasons: []string{"price_list_unavailable"},
	})
	harness.CreateModelPrice(t, s, p.owner, p.tenant.ProjectID, body("model-b", "1", "3"))
	p.send(t, s, 2, "openai", "model-b", 1_000_000)
	p.assertCost(t, s, 2, "1")
}

// badLists are answers that must leave the list as it was. Each one that has a list has model-a at 9.
func badLists(t *testing.T) map[string]harness.PriceReply {
	t.Helper()
	ok := func(body []byte) harness.PriceReply {
		return harness.PriceReply{Status: http.StatusOK, Body: body, ETag: `"bad"`}
	}
	good := listAt(t, 0, "9")
	huge := make([]harness.ListPrice, 40_000)
	for i := range huge {
		huge[i] = harness.NewListPrice("openai", fmt.Sprintf("model-%06d", i), "1")
	}
	big := listAt(t, 0, "9", huge...)
	if len(big) <= 5<<20 {
		t.Fatalf("the big list has only %d bytes", len(big))
	}
	return map[string]harness.PriceReply{
		"broken JSON":      ok(good[:len(good)-5]),
		"a negative price": ok(listAt(t, 0, "9", harness.NewListPrice("openai", "model-n", "-1"))),
		"an empty list":    ok(harness.PriceList(t, time.Now(), []harness.ListPrice{}...)),
		"more than 5 MB":   ok(big),
		"404":              {Status: http.StatusNotFound, Body: good},
		"429":              {Status: http.StatusTooManyRequests, Body: good, RetryAfter: "7200"},
		"503":              {Status: http.StatusServiceUnavailable, Body: good},
	}
}

func badAnswers(t *testing.T) {
	bundled := harness.BundledList(t, listAt(t, tenDays, "2"))
	i := 0
	for name, reply := range badLists(t) {
		i++
		label := "list-bad-" + strconv.Itoa(i)
		t.Run(name, func(t *testing.T) {
			hub := harness.StartPriceStub(t)
			hub.Reply(reply)
			s := server(t, t.TempDir(), bundled, hub.URL)
			p := newListProject(t, label)
			p.send(t, s, 1, "openai", "model-a", 1_000_000)
			// the list says it is old once the try to renew it has failed: the answer has been dealt with
			p.awaitStale(t, s)
			if len(hub.Calls()) == 0 {
				t.Error("the hub was not called")
			}
			p.assertCost(t, s, 1, "2")
		})
	}
}

func (p project) awaitStale(t *testing.T, s *harness.Server) {
	t.Helper()
	path := harness.ProjectsPath + "/" + p.tenant.ProjectID + "/model-price-list"
	harness.Eventually(t, refreshWait, func() (bool, bool) {
		list := harness.OK[struct {
			Stale bool `json:"stale"`
		}](t, harness.API(t, s, p.owner, http.MethodGet, path, nil))
		return true, list.Stale
	})
}

// listOnly is a server that has this bundled list and renews nothing.
func listOnly(t *testing.T, prices ...harness.ListPrice) *harness.Server {
	t.Helper()
	return server(t, t.TempDir(), harness.BundledList(t, harness.PriceList(t, time.Now(), prices...)), closedHub(t),
		harness.WithEnv("CTXFLOW_PRICE_LIST_REFRESH_DAYS", "0"))
}

// assertListLine checks that the one line of the turn took the list price of provider, of the tier above, and returns
// the cost.
func assertListLine(t *testing.T, turn harness.CostTurn, provider, input string, above *int) {
	t.Helper()
	line := harness.Only(t, turn.Cost.Lines, "lines")
	price := harness.Deref(t, line.Price, "price of the line")
	if price.CheckedAt == nil {
		t.Error("a list price with no checkedAt")
	}
	price.CheckedAt = nil
	harness.Equal(t, "price of the line", price, harness.LinePrice{
		Source: "list_price", Provider: &provider, InputUsd: input, OutputUsd: "10", AboveInputTokens: above,
	})
}

func longContext(t *testing.T) {
	price := harness.NewListPrice("openai", "model-a", "2")
	price.Tiers = []harness.ListTier{{AboveInputTokens: 200_000, InputUsd: "4", OutputUsd: "10"}}
	s := listOnly(t, price)
	p := newListProject(t, "list-tiers")
	for i, c := range []struct {
		tokens        int
		amount, input string
		above         *int
	}{
		{199_999, "0.399998", "2", nil},
		{200_000, "0.4", "2", nil},
		{200_001, "0.800004", "4", new(200_000)},
	} {
		t.Run(strconv.Itoa(c.tokens)+" input tokens", func(t *testing.T) {
			p.send(t, s, i+1, "openai", "model-a", c.tokens)
			p.assertCost(t, s, i+1, c.amount)
			assertListLine(t, p.turn(t, s, i+1), "openai", c.input, c.above)
		})
	}
}

func priceOrder(t *testing.T) {
	creator := harness.NewListPrice("gcp.gemini", "model-a", "5")
	creator.ModelOwner = true
	later := harness.NewListPrice("openai", "model-a", "1")
	later.ValidFrom = new(time.Date(2099, 1, 1, 0, 0, 0, 0, time.UTC).Unix())
	s := listOnly(t, creator, harness.NewListPrice("openai", "model-a", "4"), later)

	anyProvider := body("model-a", "2", "10")
	withProvider := body("model-a", "3", "10")
	withProvider["provider"] = "openai"
	for _, c := range []struct {
		name, label, provider string
		own                   []map[string]any
		amount                string
		// listProvider is the provider of the list price that applies; empty when an own price does.
		listProvider string
	}{
		{"own price of the provider", "order-own-provider", "openai", []map[string]any{anyProvider, withProvider}, "3", ""},
		{"own price with no provider", "order-own-any", "openai", []map[string]any{anyProvider}, "2", ""},
		{"list price of the provider, not the future one", "order-list", "openai", nil, "4", "openai"},
		{"list price of the creator of the model", "order-creator", "google", nil, "5", "gcp.gemini"},
	} {
		t.Run(c.name, func(t *testing.T) {
			p := newListProject(t, c.label)
			for _, own := range c.own {
				harness.CreateModelPrice(t, s, p.owner, p.tenant.ProjectID, own)
			}
			p.send(t, s, 1, c.provider, "model-a", 1_000_000)
			p.assertCost(t, s, 1, c.amount)
			turn := p.turn(t, s, 1)
			if c.listProvider != "" {
				assertListLine(t, turn, c.listProvider, c.amount, nil)
				return
			}
			line := harness.Only(t, turn.Cost.Lines, "lines")
			harness.Equal(t, "source", harness.Deref(t, line.Price, "price").Source, "project_price")
		})
	}
}
