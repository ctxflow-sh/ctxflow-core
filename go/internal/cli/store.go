package cli

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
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

const (
	kindToken credentialKind = "token"
	// kindOAuth is a session of the browser login: its access token is renewed with its refresh token.
	kindOAuth credentialKind = "oauth"
)

// storage is where the secret of a stored credential is.
type storage string

const (
	inKeyring storage = "keyring"
	inFile    storage = "file"
)

// secret is what proves a credential: the value of its item in the system keyring, or part of the file.
type secret struct {
	// Token is set for a token, the other fields for a session of the browser login.
	Token   string    `json:"token,omitempty"`
	Access  string    `json:"access,omitempty"`
	Refresh string    `json:"refresh,omitempty"`
	Expiry  time.Time `json:"expiry,omitzero"`
}

// bearer is what a request sends.
func (s secret) bearer() string { return cmp.Or(s.Token, s.Access) }

// entry is the stored credential of a server. One with no storage is a session that has ended: its secret is gone, and
// the server stays known.
type entry struct {
	Kind    credentialKind `json:"kind"`
	Storage storage        `json:"storage"`
	// RenewingSince is when a renewal of the credential that has not ended started: the refresh token may be spent.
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
	// mayHold is set by a put that failed when the system keyring may hold the new secret where it is still read.
	mayHold bool
}

// read is the secret of the entry of server, from where it is stored.
func (s store) read(server string, stored entry) (secret, error) {
	kept := stored.Secret
	if stored.Storage == inKeyring {
		value, err := keyringGet(server)
		if err != nil {
			return secret{}, err
		}
		if json.Unmarshal([]byte(value), &kept) != nil {
			return secret{}, errors.New("the item is not one of ctxflow")
		}
	}
	if kept == nil || kept.bearer() == "" {
		return secret{}, errors.New("it holds no token")
	}
	return *kept, nil
}

// keep writes the secret and the entry of server into file, which load gave under the lock. The secret goes to the
// system keyring, and to the file when that fails for any reason or insecure asks for it. When the file cannot be
// written, undo puts the keyring back as it was; it is nil when the keyring was not changed.
func (s store) keep(file saved, server string, kind credentialKind, kept secret, insecure bool) (
	placed placement, undo func() error, err error,
) {
	earlier := file.Servers[server]
	placed.storage = inKeyring
	if !insecure {
		value, err := json.Marshal(kept)
		if err != nil {
			return placed, nil, err
		}
		undo, placed.refused = keyringReplace(server, string(value), earlier.Storage == inKeyring)
	}
	stored := entry{Kind: kind, Storage: inKeyring}
	if insecure || placed.refused != nil {
		stored.Storage, stored.Secret, placed.storage = inFile, &kept, inFile
	}
	file.Servers[server] = stored
	if err := s.write(file); err != nil {
		return placed, undo, err
	}
	// A keyring that did not answer is not asked again.
	if earlier.Storage == inKeyring && stored.Storage == inFile && !errors.Is(placed.refused, errKeyringSlow) {
		placed.leftover = keyringDelete(server)
	}
	return placed, undo, nil
}

// put stores a new login of server and makes it the current one. When the file cannot be written, the keyring is left
// as it was. A session of the browser login that it replaces is given to retire, once the new one is stored.
func (s store) put(ctx context.Context, server string, kind credentialKind, kept secret, insecure bool,
	retire func(entry, secret, error),
) (placement, error) {
	var placed placement
	err := s.locked(ctx, func() error {
		file, err := s.load()
		if err != nil {
			return err
		}
		earlier := file.Servers[server]
		session := earlier.Kind == kindOAuth && earlier.Storage != ""
		var replaced secret
		var unread error
		if session {
			replaced, unread = s.read(server, earlier)
		}
		file.Current = server
		var undo func() error
		placed, undo, err = s.keep(file, server, kind, kept, insecure)
		if err != nil {
			placed.mayHold, err = abandoned(err, server, undo, placed.refused)
			return err
		}
		if session {
			retire(earlier, replaced, unread)
		}
		return nil
	})
	return placed, err
}

// abandoned is the failure of a put whose file was not written: it takes the new secret out of the system keyring, and
// says what could not be undone. mayHold is set when the new secret may still be there.
func abandoned(cause error, server string, undo func() error, refused error) (mayHold bool, failed error) {
	message := cause.Error()
	if undo != nil {
		if err := undo(); err != nil {
			mayHold = true
			message += fmt.Sprintf("\n  The system keyring could not be put back as it was (%v): the new token may be in the %s.",
				err, keyringItem(server))
		}
	}
	if errors.Is(refused, errKeyringSlow) {
		mayHold = true
		message += "\n  " + mayBeHeld(server)
	}
	return mayHold, &failure{status: exitFailed, message: message}
}

// removal is what remove took away.
type removal struct {
	found, wasCurrent bool
	kind              credentialKind
	// others are the other servers that still have a stored secret and need --api-url, sorted.
	others []string
	// leftover is why the secret is still in the system keyring, nil when it is not.
	leftover error
}

// remove deletes the credential of server, and leaves the others as they are. A session of the browser login is given
// to revoke first; when that fails, nothing is deleted.
func (s store) remove(ctx context.Context, server string,
	revoke func(saved, entry, secret, error) error,
) (removal, error) {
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
		removed, err = s.drop(file, server, revoke)
		return err
	})
	return removed, err
}

// drop takes the entry of server out of file, which load gave under the lock, and its secret out of where it is.
func (s store) drop(file saved, server string, revoke func(saved, entry, secret, error) error) (removal, error) {
	var removed removal
	stored, found := file.Servers[server]
	if !found {
		return removed, nil
	}
	removed.found, removed.wasCurrent, removed.kind = true, file.Current == server, stored.Kind
	if stored.Kind == kindOAuth && stored.Storage != "" {
		kept, unread := s.read(server, stored)
		if err := revoke(file, stored, kept, unread); err != nil {
			return removed, err
		}
	}
	if stored.Storage == inKeyring {
		removed.leftover = keyringDelete(server)
	}
	delete(file.Servers, server)
	for other, kept := range file.Servers {
		if kept.Storage != "" && other != defaultAPIURL {
			removed.others = append(removed.others, other)
		}
	}
	slices.Sort(removed.others)
	if removed.wasCurrent {
		file.Current = ""
	}
	return removed, s.write(file)
}
