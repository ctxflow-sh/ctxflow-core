package cli

import (
	"errors"
	"fmt"
	"time"

	"github.com/zalando/go-keyring"
)

const (
	// keyringService is the service of the items in the system keyring; the user of each one is the URL of its server.
	keyringService = "ctxflow"
	// keyringWait is the longest a call of the system keyring may take: it can wait for the user to unlock it, on a
	// screen that nobody sees.
	keyringWait = 30 * time.Second
)

var errKeyringSlow = fmt.Errorf("the system keyring did not answer in %s", keyringWait)

// bounded runs a call of the system keyring, which has no time limit of its own. A call that runs out of time is left
// behind: the program ends soon after.
func bounded(call func() (string, error)) (string, error) {
	type answer struct {
		value string
		err   error
	}
	done := make(chan answer, 1)
	go func() {
		value, err := call()
		done <- answer{value, err}
	}()
	select {
	case a := <-done:
		return a.value, a.err
	case <-time.After(keyringWait):
		return "", errKeyringSlow
	}
}

func keyringGet(server string) (string, error) {
	return bounded(func() (string, error) { return keyring.Get(keyringService, server) })
}

func keyringSet(server, value string) error {
	_, err := bounded(func() (string, error) { return "", keyring.Set(keyringService, server, value) })
	return err
}

// keyringDelete removes the item of a server; there being none is not an error.
func keyringDelete(server string) error {
	_, err := bounded(func() (string, error) { return "", keyring.Delete(keyringService, server) })
	if errors.Is(err, keyring.ErrNotFound) {
		return nil
	}
	return err
}
