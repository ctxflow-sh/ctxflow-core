package modelprices

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"math"
	"os"
	"path/filepath"
	"sync/atomic"
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/background"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/hub"
)

// ListSource gives the list prices: the hub.
type ListSource interface {
	ModelPrices(ctx context.Context, etag string) (hub.ModelPrices, error)
}

// BundledListName is the file name of the list prices that come with the program.
const BundledListName = "model-prices.json"

// retryWait is the least wait after a failed refresh.
const retryWait = time.Hour

// maxRetryWait bounds the wait that an answer may ask for.
const maxRetryWait = 365 * 24 * time.Hour

// CatalogConfig is where the list prices of a process come from.
type CatalogConfig struct {
	// BundledFile is the list that came with the program; a missing or empty file is no list.
	BundledFile string
	// CopyFile keeps the downloaded list over a restart.
	CopyFile string
	// RefreshEvery is how old the last check may get before the source is asked again; 0 never asks it.
	RefreshEvery time.Duration
}

// DefaultCatalogConfig is the configuration of a server: bundledFile, or the list next to the executable when it is
// empty, and the copy in the temporary directory of the system.
func DefaultCatalogConfig(bundledFile string, refreshDays int) CatalogConfig {
	if bundledFile == "" {
		// Without the path of the executable there is no list next to it: the server starts without one.
		if exe, err := os.Executable(); err == nil {
			bundledFile = filepath.Join(filepath.Dir(exe), BundledListName)
		}
	}
	return CatalogConfig{
		BundledFile: bundledFile, CopyFile: filepath.Join(os.TempDir(), "ctxflow", BundledListName),
		RefreshEvery: time.Duration(refreshDays) * 24 * time.Hour,
	}
}

// Catalog holds the list prices of a process, in memory. A request reads them without waiting; Activity refreshes them
// from the source in the background when they are due. A nil Catalog has no list.
type Catalog struct {
	source ListSource
	cfg    CatalogConfig
	base   context.Context
	bg     *background.Group
	log    *slog.Logger

	current atomic.Pointer[PriceList]
	// due is when the next refresh may start, in Unix nanoseconds.
	due        atomic.Int64
	refreshing atomic.Bool
	failed     atomic.Bool
	// last is the downloaded copy the list in use comes from, its ETag empty when the list is the bundled one. Only Load
	// and the one refresh at a time use it.
	last listCopy
}

// NewCatalog returns a Catalog with no list; Load reads the files. A refresh runs under base, the context of the
// process, is aborted when it ends and is tracked by bg so that shutdown can wait for it.
func NewCatalog(base context.Context, source ListSource, cfg CatalogConfig, bg *background.Group, log *slog.Logger) *Catalog {
	c := &Catalog{source: source, cfg: cfg, base: base, bg: bg, log: log}
	if cfg.RefreshEvery <= 0 {
		c.due.Store(math.MaxInt64)
	}
	return c
}

// Current is the list in use; nil when there is none.
func (c *Catalog) Current() *PriceList {
	if c == nil {
		return nil
	}
	return c.current.Load()
}

// Search returns at most limit prices of the list in use whose model or provider holds query.
func (c *Catalog) Search(query string, limit int) ListPage {
	list := c.Current()
	if list == nil {
		return ListPage{Status: ListUnavailable, Items: []Price{}}
	}
	out := list.search(query, limit)
	out.Stale = c.failed.Load() && time.Since(list.CheckedAt) > c.cfg.RefreshEvery
	return out
}

// Load takes the newest of the bundled list and the downloaded copy, by the date of their prices. It calls nobody.
func (c *Catalog) Load() {
	bundled := c.loadBundled()
	stored, downloaded, found, err := readCopy(c.cfg.CopyFile)
	if err != nil {
		c.log.Warn("the downloaded price list is ignored", "file", c.cfg.CopyFile, "error", err.Error())
	}
	var list *PriceList
	var origin string
	var lastCheck time.Time
	switch {
	case found && (bundled == nil || !bundled.CheckedAt.After(downloaded.CheckedAt)):
		list, origin, c.last = downloaded, "downloaded", stored
	case bundled != nil:
		list, origin, lastCheck = bundled, "bundled", bundled.CheckedAt
	}
	if found {
		lastCheck = stored.FetchedAt
	}
	if list == nil {
		c.log.Info("no price list: only the prices of each project apply until one is downloaded")
	} else {
		c.current.Store(list)
		c.log.Info("price list loaded", "source", origin, "checkedAt", list.CheckedAt, "prices", list.Len())
	}
	if c.cfg.RefreshEvery > 0 && !lastCheck.IsZero() {
		if now := time.Now(); lastCheck.After(now) {
			lastCheck = now
		}
		c.due.Store(lastCheck.Add(c.cfg.RefreshEvery).UnixNano())
	}
}

// loadBundled reads the list that came with the program; nil when there is none that can be used.
func (c *Catalog) loadBundled() *PriceList {
	data, err := readListFile(c.cfg.BundledFile, hub.MaxResponseBytes)
	switch {
	case errors.Is(err, fs.ErrNotExist) || err == nil && len(data) == 0:
		c.log.Info("no bundled price list", "file", c.cfg.BundledFile)
		return nil
	case err == nil:
		var list *PriceList
		if list, err = ParsePriceList(data); err == nil {
			return list
		}
	}
	c.log.Warn("the bundled price list is ignored", "file", c.cfg.BundledFile, "error", err.Error())
	return nil
}

// Activity starts a refresh in the background when one is due. It is called for the requests the server gets, costs one
// comparison when nothing is due and never waits.
func (c *Catalog) Activity() {
	if c == nil || time.Now().UnixNano() < c.due.Load() || c.base.Err() != nil || !c.refreshing.CompareAndSwap(false, true) {
		return
	}
	c.bg.Go(func() {
		defer c.refreshing.Store(false)
		// Another refresh may have ended between the look at the date and here.
		if time.Now().UnixNano() >= c.due.Load() {
			c.refresh()
		}
	})
}

// refresh asks the source for the list and takes it. A failure leaves the list as it is and delays the next try.
func (c *Catalog) refresh() {
	err := c.download()
	if c.base.Err() != nil {
		return // the process is stopping: the call was cut, which is no failure of the source
	}
	c.failed.Store(err != nil)
	wait := c.cfg.RefreshEvery
	if err != nil {
		wait = retryWait
		if asked, ok := errors.AsType[*hub.Error](err); ok {
			wait = max(wait, min(asked.RetryAfter, maxRetryWait))
		}
		c.log.Warn("the price list was not refreshed", "error", err.Error(), "retryIn", wait.String())
	}
	c.due.Store(time.Now().Add(wait).UnixNano())
}

func (c *Catalog) download() error {
	answer, err := c.source.ModelPrices(c.base, c.last.ETag)
	if err != nil {
		return fmt.Errorf("ask for the price list: %w", err)
	}
	next := listCopy{Format: copyFormat, ETag: answer.ETag, FetchedAt: time.Now().UTC(), List: c.last.List}
	if !answer.NotModified {
		list, err := ParsePriceList(answer.Body)
		if err != nil {
			return err
		}
		next.List = answer.Body
		c.take(list)
	}
	c.last = next
	if err := writeCopy(c.cfg.CopyFile, next); err != nil {
		c.log.Warn("the price list is kept in memory only", "file", c.cfg.CopyFile, "error", err.Error())
	}
	return nil
}

// take puts a downloaded list in use, unless the one in use is of a later date, which only a bundled list newer than
// what the source has can be: the newest list wins, here as at start.
func (c *Catalog) take(list *PriceList) {
	if current := c.current.Load(); current != nil && current.CheckedAt.After(list.CheckedAt) {
		c.log.Info("the downloaded price list is older than the one in use", "checkedAt", list.CheckedAt, "inUse", current.CheckedAt)
		return
	}
	c.current.Store(list)
	c.log.Info("price list downloaded", "checkedAt", list.CheckedAt, "prices", list.Len())
}
