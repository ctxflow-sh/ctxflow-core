// Package dnstxt reads the TXT records of a DNS name.
package dnstxt

import (
	"context"
	"errors"
	"fmt"
	"net"
)

// System asks the resolver of the system.
type System struct{}

// LookupTXT returns the TXT records of name, which is taken as fully qualified. A name with no record is no error.
func (System) LookupTXT(ctx context.Context, name string) ([]string, error) {
	records, err := net.DefaultResolver.LookupTXT(ctx, name+".")
	if notFound, ok := errors.AsType[*net.DNSError](err); ok && notFound.IsNotFound {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("look up the TXT records: %w", err)
	}
	return records, nil
}
