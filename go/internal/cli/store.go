package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"time"

	"github.com/gofrs/flock"
)

const (
	// storeVersion is the version of the format of the credentials file.
	storeVersion = 1
	storeFile    = "credentials.json"
	lockFile     = "credentials.lock"
	// lockWait is the longest a command waits for another one that is changing the credentials.
	lockWait  = 60 * time.Second
	lockRetry = 100 * time.Millisecond
)

// credentialKind is how a stored credential was obtained.
type credentialKind string

const kindToken credentialKind = "token"

// storage is where the secret of a stored credential is.
type storage string

const (
	inKeyring storage = "keyring"
	inFile    storage = "file"
)

// secret is what proves a credential: the value of its item in the system keyring, or part of the file.
type secret struct {
	Token string `json:"token"`
}

// entry is the stored credential of a server.
type entry struct {
	Kind    credentialKind `json:"kind"`
	Storage storage        `json:"storage"`
	// RenewingSince is when a renewal of the credential that has not ended started.
	RenewingSince *time.Time `json:"renewingSince"`
	// Secret is set only when the storage is the file.
	Secret *secret `json:"secret,omitempty"`
}

// saved is the credentials file. There is one whenever there is a login, and it says where each secret is: the system
// keyring is not touched for a server that has no entry.
type saved struct {
	Version int `json:"version"`
	// Current is the server of the last login, empty when there is none.
	Current string           `json:"current"`
	Servers map[string]entry `json:"servers"`
}

// store is the directory of the credentials of the user.
type store struct{ dir string }

// openStore is the store in the configuration directory of the user. It fails when the user has none.
func openStore() (store, error) {
	dir, err := os.UserConfigDir()
	if err != nil {
		return store{}, err
	}
	return store{dir: filepath.Join(dir, keyringService)}, nil
}

func (s store) path() string { return filepath.Join(s.dir, storeFile) }

// load reads the file. A missing one is an empty one; one that cannot be understood is an error, so that it is never
// overwritten.
func (s store) load() (saved, error) {
	empty := saved{Version: storeVersion, Servers: map[string]entry{}}
	data, err := os.ReadFile(filepath.Clean(s.path()))
	if errors.Is(err, fs.ErrNotExist) {
		return empty, nil
	}
	if err != nil {
		return saved{}, s.unusable(err)
	}
	var head struct {
		Version int `json:"version"`
	}
	if err := json.Unmarshal(data, &head); err != nil {
		return saved{}, s.unusable(err)
	}
	if head.Version > storeVersion {
		return saved{}, &failure{status: exitFailed, message: fmt.Sprintf(
			"%s has version %d, written by a later ctxflow: update this one", s.path(), head.Version)}
	}
	if head.Version != storeVersion {
		return saved{}, s.unusable(errors.New("it has no version"))
	}
	file := empty
	if err := json.Unmarshal(data, &file); err != nil {
		return saved{}, s.unusable(err)
	}
	if file.Servers == nil {
		file.Servers = map[string]entry{}
	}
	return file, nil
}

func (s store) unusable(err error) *failure {
	return &failure{status: exitFailed, message: fmt.Sprintf(
		"cannot read the credentials file %s: %v\n  Repair it, or remove it and sign in again.", s.path(), err)}
}

// locked runs change while no other ctxflow changes the credentials.
func (s store) locked(ctx context.Context, change func() error) error {
	if err := os.MkdirAll(s.dir, 0o700); err != nil {
		return &failure{status: exitFailed, message: fmt.Sprintf("create the directory of the credentials: %v", err)}
	}
	lock := flock.New(filepath.Join(s.dir, lockFile), flock.SetPermissions(0o600))
	waiting, cancel := context.WithTimeout(ctx, lockWait)
	defer cancel()
	if _, err := lock.TryLockContext(waiting, lockRetry); err != nil {
		message := fmt.Sprintf("lock the credentials with %s: %v", lock.Path(), err)
		// Only the end of the wait means that another one has the lock: the command may also have been canceled.
		if errors.Is(err, context.DeadlineExceeded) && ctx.Err() == nil {
			message = fmt.Sprintf("another ctxflow is changing the credentials: it kept the lock %s for %s. Try again when it ends.",
				lock.Path(), lockWait)
		}
		return &failure{status: exitFailed, message: message}
	}
	defer func() { _ = lock.Unlock() }()
	return change()
}

// write replaces the file in one step, so that a reader never sees a part of it. Only the user can read it.
func (s store) write(file saved) error {
	data, err := json.MarshalIndent(file, "", "  ")
	if err == nil {
		err = replaceFile(s.path(), append(data, '\n'))
	}
	if err != nil {
		return &failure{status: exitFailed, message: fmt.Sprintf("write the credentials file %s: %v", s.path(), err)}
	}
	return nil
}

// replaceFile writes data to a temporary file next to path, which only the user can read, and renames it to path.
func replaceFile(path string, data []byte) (err error) {
	temp, err := os.CreateTemp(filepath.Dir(path), filepath.Base(path)+".*")
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			_ = os.Remove(temp.Name())
		}
	}()
	_, err = temp.Write(data)
	if err == nil {
		err = temp.Sync()
	}
	if err = errors.Join(err, temp.Close()); err != nil {
		return err
	}
	return os.Rename(temp.Name(), path)
}

// placement is where put left a secret.
type placement struct {
	storage storage
	// refused is why the system keyring did not take the secret, nil when it did or was not asked to.
	refused error
	// leftover is why the earlier secret is still in the system keyring, nil when it is not.
	leftover error
}

// put stores the token of server and makes it the current one. It goes to the system keyring, and to the file when
// that fails for any reason or insecure asks for it. When the file cannot be written, the keyring is left as it was.
func (s store) put(ctx context.Context, server, token string, insecure bool) (placement, error) {
	placed := placement{storage: inKeyring}
	err := s.locked(ctx, func() error {
		file, err := s.load()
		if err != nil {
			return err
		}
		earlier := file.Servers[server]
		kept := secret{Token: token}
		var undo func() error
		if !insecure {
			value, err := json.Marshal(kept)
			if err != nil {
				return err
			}
			undo, placed.refused = keyringReplace(server, string(value), earlier.Storage == inKeyring)
		}
		stored := entry{Kind: kindToken, Storage: inKeyring}
		if insecure || placed.refused != nil {
			stored.Storage, stored.Secret, placed.storage = inFile, &kept, inFile
		}
		file.Servers[server], file.Current = stored, server
		if err := s.write(file); err != nil {
			return abandoned(err, server, undo, placed.refused)
		}
		// A keyring that did not answer is not asked again.
		if earlier.Storage == inKeyring && stored.Storage == inFile && !errors.Is(placed.refused, errKeyringSlow) {
			placed.leftover = keyringDelete(server)
		}
		return nil
	})
	return placed, err
}

// abandoned is the failure of a put whose file was not written: it takes the new secret out of the system keyring, and
// says what could not be undone.
func abandoned(cause error, server string, undo func() error, refused error) error {
	message := cause.Error()
	if undo != nil {
		if err := undo(); err != nil {
			message += fmt.Sprintf("\n  The system keyring could not be put back as it was (%v): the new token may be in the %s.",
				err, keyringItem(server))
		}
	}
	if errors.Is(refused, errKeyringSlow) {
		message += "\n  " + mayBeHeld(server)
	}
	return &failure{status: exitFailed, message: message}
}

// removal is what remove took away.
type removal struct {
	found, wasCurrent bool
	// leftover is why the secret is still in the system keyring, nil when it is not.
	leftover error
}

// remove deletes the credential of server, and leaves the others as they are.
func (s store) remove(ctx context.Context, server string) (removal, error) {
	var removed removal
	// Looked for first, so that nothing is created when there is nothing to remove.
	file, err := s.load()
	if err != nil {
		return removed, err
	}
	if _, found := file.Servers[server]; !found {
		return removed, nil
	}
	err = s.locked(ctx, func() error {
		file, err := s.load()
		if err != nil {
			return err
		}
		stored, found := file.Servers[server]
		if !found {
			return nil
		}
		removed.found, removed.wasCurrent = true, file.Current == server
		if stored.Storage == inKeyring {
			removed.leftover = keyringDelete(server)
		}
		delete(file.Servers, server)
		if removed.wasCurrent {
			file.Current = ""
		}
		return s.write(file)
	})
	return removed, err
}
