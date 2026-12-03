package sshserver

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"sync"
	"time"

	"golang.org/x/crypto/ssh"
)

// maxKeyFile bounds host key and authorized_keys files.
const maxKeyFile = 1 << 20

// LoadOrCreateHostKey reads the host key at path, or generates an Ed25519
// key and saves it there so the fingerprint survives restarts and updates.
// If the key cannot be saved, an ephemeral key is used and a warning logged.
// An existing but unreadable or invalid key is an error: it is never
// silently replaced.
func LoadOrCreateHostKey(path string, log *slog.Logger) (ssh.Signer, error) {
	data, err := readSmall(path)
	switch {
	case err == nil:
		signer, err := ssh.ParsePrivateKey(data)
		if err != nil {
			return nil, fmt.Errorf("host key %s: %w", path, err)
		}
		log.Info("loaded ssh host key", "path", path, "fingerprint", ssh.FingerprintSHA256(signer.PublicKey()))
		return signer, nil
	case !errors.Is(err, fs.ErrNotExist):
		return nil, fmt.Errorf("host key %s: %w", path, err)
	}

	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return nil, err
	}
	signer, err := ssh.NewSignerFromKey(priv)
	if err != nil {
		return nil, err
	}
	block, err := ssh.MarshalPrivateKey(priv, "tldr-server host key")
	if err != nil {
		return nil, err
	}
	fp := ssh.FingerprintSHA256(signer.PublicKey())
	if err := writeExclusive(path, pem.EncodeToMemory(block)); err != nil {
		log.Warn("using an ephemeral ssh host key: clients will see a new fingerprint after each restart; mount a writable /data to keep it",
			"path", path, "err", err, "fingerprint", fp)
		return signer, nil
	}
	log.Info("generated ssh host key", "path", path, "fingerprint", fp)
	return signer, nil
}

// writeExclusive creates path with mode 0600, failing if it exists, and
// only makes it visible once fully written.
func writeExclusive(path string, data []byte) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), ".hostkey-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	// Link, unlike rename, fails if another process created the key first.
	return os.Link(tmp.Name(), path)
}

func readSmall(path string) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !fi.Mode().IsRegular() {
		return nil, fmt.Errorf("not a regular file")
	}
	if fi.Size() > maxKeyFile {
		return nil, fmt.Errorf("file too large")
	}
	data := make([]byte, fi.Size())
	_, err = io.ReadFull(f, data)
	return data, err
}

// AuthorizedKeys is an authorized_keys file, reread when it changes so keys
// can be added or revoked without a restart. Key options (from=, command=,
// …) are not supported: a key with options is rejected when loading, so
// that no restriction is silently ignored.
type AuthorizedKeys struct {
	path string
	log  *slog.Logger

	mu      sync.Mutex
	keys    map[string]bool
	modTime time.Time
	size    int64
	checked time.Time
}

// LoadAuthorizedKeys reads an authorized_keys file. It must exist and hold
// at least one key.
func LoadAuthorizedKeys(path string, log *slog.Logger) (*AuthorizedKeys, error) {
	a := &AuthorizedKeys{path: path, log: log}
	fi, err := os.Stat(path)
	if err != nil {
		return nil, fmt.Errorf("authorized keys: %w", err)
	}
	keys, err := parseAuthorizedKeys(path)
	if err != nil {
		return nil, err
	}
	if len(keys) == 0 {
		return nil, fmt.Errorf("authorized keys %s: no keys", path)
	}
	a.keys, a.modTime, a.size = keys, fi.ModTime(), fi.Size()
	log.Info("loaded ssh authorized keys", "path", path, "keys", len(keys))
	return a, nil
}

func parseAuthorizedKeys(path string) (map[string]bool, error) {
	data, err := readSmall(path)
	if err != nil {
		return nil, fmt.Errorf("authorized keys %s: %w", path, err)
	}
	keys := map[string]bool{}
	for i, line := range bytes.Split(data, []byte("\n")) {
		line = bytes.TrimSpace(line)
		if len(line) == 0 || line[0] == '#' {
			continue
		}
		key, _, options, _, err := ssh.ParseAuthorizedKey(line)
		if err != nil {
			return nil, fmt.Errorf("authorized keys %s line %d: %w", path, i+1, err)
		}
		if len(options) > 0 {
			return nil, fmt.Errorf("authorized keys %s line %d: key options are not supported", path, i+1)
		}
		keys[string(key.Marshal())] = true
	}
	return keys, nil
}

// Allowed reports whether k is listed. The file is rechecked at most every
// few seconds. If it is removed or becomes invalid, all logins are denied
// until it is fixed: a botched edit that revokes a key must not keep it.
func (a *AuthorizedKeys) Allowed(k ssh.PublicKey) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	if now := time.Now(); now.Sub(a.checked) > 5*time.Second {
		a.checked = now
		a.reload()
	}
	return a.keys[string(k.Marshal())]
}

// reload rereads the file if it changed. Caller holds a.mu.
func (a *AuthorizedKeys) reload() {
	fi, err := os.Stat(a.path)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) && len(a.keys) > 0 {
			a.log.Warn("authorized keys file removed: denying all ssh logins", "path", a.path)
			a.keys = map[string]bool{}
			a.modTime, a.size = time.Time{}, 0
		}
		return
	}
	if fi.ModTime().Equal(a.modTime) && fi.Size() == a.size {
		return
	}
	keys, err := parseAuthorizedKeys(a.path)
	if err != nil {
		a.log.Error("invalid authorized keys file: denying all ssh logins until it is fixed", "err", err)
		a.keys = map[string]bool{}
		a.modTime, a.size = fi.ModTime(), fi.Size()
		return
	}
	a.keys, a.modTime, a.size = keys, fi.ModTime(), fi.Size()
	a.log.Info("reloaded ssh authorized keys", "path", a.path, "keys", len(keys))
}
