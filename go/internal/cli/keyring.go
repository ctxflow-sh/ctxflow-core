package cli

import (
	"errors"
	"fmt"
	"os"
	"runtime"
	"time"

	"github.com/zalando/go-keyring"
)

const (
	// keyringService is the service of the items in the system keyring; the user of each one is the URL of its server.
	keyringService = "ctxflow"
	// keyringWait is the longest a call of the system keyring may take: it can wait for the user to unlock it, on a
	// screen that nobody sees.
	keyringWait = 30 * time.Second
	// sessionBusVar is the address of the D-Bus session bus, which the system keyring of Linux and the BSDs is on.
	sessionBusVar = "DBUS_SESSION_BUS_ADDRESS"
)

var (
	errKeyringSlow  = fmt.Errorf("the system keyring did not answer in %s", keyringWait)
	errNoSessionBus = errors.New(sessionBusVar + " is set and empty: there is no session bus")
)

// noSessionBus is true when the user says that there is no session bus, and so no system keyring: the library takes an
// empty address for one that is not set and finds the bus by itself. macOS and Windows have no use for the bus.
func noSessionBus() bool {
	if runtime.GOOS == "darwin" || runtime.GOOS == "windows" {
		return false
	}
	address, set := os.LookupEnv(sessionBusVar)
	return set && address == ""
}

// bounded runs a call of the system keyring, or fails at once when there is none. The call has no time limit of its
// own: one that runs out of time is left behind, and the program ends soon after.
func bounded(call func() (string, error)) (string, error) {
	if noSessionBus() {
		return "", errNoSessionBus
	}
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

// keyringReplace makes value the item of server, and returns how to put back what was there. held says that there is an
// item already: when it cannot be read, it is not replaced, because it could not be put back.
func keyringReplace(server, value string, held bool) (undo func() error, err error) {
	var before string
	if held {
		before, err = keyringGet(server)
		if errors.Is(err, keyring.ErrNotFound) {
			held = false
		} else if err != nil {
			return nil, err
		}
	}
	if err := keyringSet(server, value); err != nil {
		return nil, err
	}
	return func() error {
		if held {
			return keyringSet(server, before)
		}
		return keyringDelete(server)
	}, nil
}

// keyringItem is the item of a server in words, so that the user can find it.
func keyringItem(server string) string {
	return fmt.Sprintf("item of service %q and user %q", keyringService, server)
}

// mayBeHeld is the warning for a keyring that did not answer: an earlier item may still be there, and the call that was
// left behind may still store the new one.
func mayBeHeld(server string) string {
	return "The system keyring may still hold a secret of this server: remove the " + keyringItem(server) + " by hand."
}

// keyringDelete removes the item of a server; there being none is not an error.
func keyringDelete(server string) error {
	_, err := bounded(func() (string, error) { return "", keyring.Delete(keyringService, server) })
	if errors.Is(err, keyring.ErrNotFound) {
		return nil
	}
	return err
}
