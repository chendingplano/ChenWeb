package app

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/zalando/go-keyring"
)

const keyringService = "semos-sync"

// Where a key is kept.
const (
	StoreSystem = "system" // Keychain, Credential Manager or Secret Service
	StoreFile   = "file"   // device-key in the config folder, mode 0600
)

// KeyStore keeps the device key in the system's password store, or, where there is none (a Linux
// machine without a desktop), in a file only the user can read. It is not encrypted by the driver:
// a key the program could decrypt by itself would be no safer (design decision 14).
type KeyStore struct {
	Dir     string // the config folder
	Account string // the server address: one key per server
}

func (k KeyStore) file() string { return filepath.Join(k.Dir, "device-key") }

// Save stores the key and says where it went.
func (k KeyStore) Save(key string) (string, error) {
	if err := keyring.Set(keyringService, k.Account, key); err == nil {
		_ = os.Remove(k.file())
		return StoreSystem, nil
	}
	if err := writeFileAtomic(k.file(), []byte(key), 0o600); err != nil {
		return "", err
	}
	return StoreFile, nil
}

// Load returns the key and where it is kept; an empty key means not signed in.
func (k KeyStore) Load() (string, string, error) {
	if key, err := keyring.Get(keyringService, k.Account); err == nil && key != "" {
		return key, StoreSystem, nil
	}
	b, err := os.ReadFile(k.file())
	if errors.Is(err, fs.ErrNotExist) {
		return "", "", nil
	}
	if err != nil {
		return "", "", err
	}
	return strings.TrimSpace(string(b)), StoreFile, nil
}

// Delete removes the key from both places.
func (k KeyStore) Delete() error {
	_ = keyring.Delete(keyringService, k.Account) // not there, or no password store: nothing to remove
	if err := os.Remove(k.file()); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if key, err := keyring.Get(keyringService, k.Account); err == nil && key != "" {
		return errors.New("the device key could not be removed from the system's password store (MID-20261207-65)")
	}
	return nil
}
