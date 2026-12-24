package modelprices

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/hub"
)

// copyFormat is the version of the file of the downloaded copy; a copy of another one is ignored.
const copyFormat = 1

// maxCopyBytes is the largest downloaded copy read: the longest answer of the hub and what the file adds to it.
const maxCopyBytes = hub.MaxResponseBytes + 4096

// listCopy is the list prices as downloaded, kept in a file so that a restart has them.
type listCopy struct {
	Format int `json:"format"`
	// ETag is the entity tag of the list, as the hub sent it.
	ETag string `json:"etag"`
	// FetchedAt is when the hub last said that this is the list.
	FetchedAt time.Time       `json:"fetchedAt"`
	List      json.RawMessage `json:"list"`
}

// readListFile reads a regular file of at most maxBytes. Anything else is refused before it is opened: the open of a
// FIFO waits for a writer.
func readListFile(path string, maxBytes int64) ([]byte, error) {
	info, err := os.Stat(path)
	if err != nil {
		return nil, fmt.Errorf("find the price list: %w", err)
	}
	if !info.Mode().IsRegular() {
		return nil, errors.New("the price list file is not a regular file")
	}
	f, err := os.Open(path) //gosec:disable G304 -- a path the operator configured, or the copy of this program
	if err != nil {
		return nil, fmt.Errorf("open the price list: %w", err)
	}
	defer func() { _ = f.Close() }() // read-only: nothing to report on close
	data, err := io.ReadAll(io.LimitReader(f, maxBytes+1))
	if err != nil {
		return nil, fmt.Errorf("read the price list: %w", err)
	}
	if int64(len(data)) > maxBytes {
		return nil, errors.New("the price list file is too large")
	}
	return data, nil
}

// readCopy reads the downloaded copy; found is false when there is none.
func readCopy(path string) (out listCopy, list *PriceList, found bool, err error) {
	data, err := readListFile(path, maxCopyBytes)
	if errors.Is(err, fs.ErrNotExist) {
		return listCopy{}, nil, false, nil
	}
	if err != nil {
		return listCopy{}, nil, false, err
	}
	if err := json.Unmarshal(data, &out); err != nil {
		return listCopy{}, nil, false, fmt.Errorf("decode the copy of the price list: %w", err)
	}
	if out.Format != copyFormat || out.FetchedAt.IsZero() {
		return listCopy{}, nil, false, errors.New("the copy of the price list is of another version")
	}
	list, err = ParsePriceList(out.List)
	if err != nil {
		return listCopy{}, nil, false, err
	}
	return out, list, true, nil
}

// WriteListFile writes data to path as a whole or not at all, creating its folder: a reader of the file, another
// process included, sees the old content or the new one.
func WriteListFile(path string, data []byte, perm os.FileMode) (err error) {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return fmt.Errorf("create the folder of the price list: %w", err)
	}
	f, err := os.CreateTemp(dir, ".model-prices-*")
	if err != nil {
		return fmt.Errorf("create the price list file: %w", err)
	}
	defer func() {
		if err != nil {
			_ = os.Remove(f.Name()) // the failure to report is the one of the write
		}
	}()
	_, werr := f.Write(data)
	if err := errors.Join(werr, f.Chmod(perm), f.Close()); err != nil {
		return fmt.Errorf("write the price list file: %w", err)
	}
	if err := os.Rename(f.Name(), path); err != nil {
		return fmt.Errorf("replace the price list file: %w", err)
	}
	return nil
}

func writeCopy(path string, c listCopy) error {
	data, err := json.Marshal(c)
	if err != nil {
		return fmt.Errorf("encode the copy of the price list: %w", err)
	}
	return WriteListFile(path, data, 0o600)
}
