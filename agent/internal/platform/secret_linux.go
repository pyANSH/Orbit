// SPDX-License-Identifier: GPL-3.0-or-later

//go:build linux

package platform

// Stored secrets on Linux (pairing tokens for other PCs, the home network TLS key): AES-256-GCM in Go (macsecret.go,
// the "OMK1" format) with a random 32-byte key kept in the user's keyring through the Secret Service API
// (org.freedesktop.secrets: GNOME Keyring, KWallet 5.97+, KeePassXC), item attributes application=orbit,
// purpose=secret-key — the counterpart of DPAPI and the macOS Keychain.
//
// Without a Secret Service on the session bus (a server, a minimal desktop) the key is a 0600 file in the 0700 data
// folder, <DataDir>/secret.key: then the protection is only the file permissions, as the log says. Once that file
// exists it stays the key (secrets sealed with it must stay readable). A keyring that is there but refuses (locked
// and the unlock prompt dismissed) is an error: nothing is stored in plain.

import (
	"crypto/rand"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/godbus/dbus/v5"
)

const (
	secretsDest  = "org.freedesktop.secrets"
	secretsPath  = dbus.ObjectPath("/org/freedesktop/secrets")
	secretsIface = "org.freedesktop.Secret"
)

var secretAttrs = map[string]string{"application": "orbit", "purpose": "secret-key"}

var errNoSecretKey = errors.New("keyring: Orbit's key for stored secrets is missing")

var secretKey struct {
	sync.Mutex
	key []byte
}

// secretValue is the Secret Service's Secret struct (oayays).
type secretValue struct {
	Session     dbus.ObjectPath
	Parameters  []byte
	Value       []byte
	ContentType string
}

func secretKeyFile() string { return filepath.Join(DataDir(), "secret.key") }

// storedKey is the secret key, read once per run; create makes one when there is none.
func storedKey(create bool) ([]byte, error) {
	secretKey.Lock()
	defer secretKey.Unlock()
	if secretKey.key != nil {
		return secretKey.key, nil
	}
	if testing.Testing() { // a test binary never touches the user's keyring
		key := make([]byte, 32)
		if k := os.Getenv("ORBIT_TEST_SECRET_KEY"); len(k) == len(key) { // a test that starts its process again
			copy(key, k)
		} else if _, err := rand.Read(key); err != nil {
			return nil, err
		}
		secretKey.key = key
		return key, nil
	}
	if key, err := os.ReadFile(secretKeyFile()); err == nil {
		if len(key) != 32 {
			return nil, fmt.Errorf("%s has %d bytes, not 32", secretKeyFile(), len(key))
		}
		secretKey.key = key
		return key, nil
	}
	conn, err := sessionBus()
	if err != nil || !dbusAvailable(conn, secretsDest) {
		if !create {
			return nil, errNoSecretKey
		}
		key, err := newKeyFile()
		if err != nil {
			return nil, err
		}
		log.Printf("secrets: no keyring (Secret Service) on this desktop: the key is the file %s (0600)", secretKeyFile())
		secretKey.key = key
		return key, nil
	}
	key, err := keyringKey(conn, create)
	if err != nil {
		return nil, err
	}
	secretKey.key = key
	return key, nil
}

func newKeyFile() ([]byte, error) {
	key := make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(secretKeyFile(), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return nil, err
	}
	if _, err := f.Write(key); err != nil {
		f.Close()
		os.Remove(secretKeyFile())
		return nil, err
	}
	return key, f.Close()
}

// keyringKey reads Orbit's key from the Secret Service (unlocking it if needed), or stores a new one.
func keyringKey(conn *dbus.Conn, create bool) ([]byte, error) {
	var out dbus.Variant
	var session dbus.ObjectPath
	if err := dbusCall(conn, secretsDest, secretsPath, secretsIface+".Service.OpenSession", []any{&out, &session},
		"plain", dbus.MakeVariant("")); err != nil {
		return nil, fmt.Errorf("keyring: %w", err)
	}
	defer dbusCall(conn, secretsDest, session, secretsIface+".Session.Close", nil)
	var unlocked, locked []dbus.ObjectPath
	if err := dbusCall(conn, secretsDest, secretsPath, secretsIface+".Service.SearchItems", []any{&unlocked, &locked},
		secretAttrs); err != nil {
		return nil, fmt.Errorf("keyring: %w", err)
	}
	if len(unlocked) == 0 && len(locked) > 0 {
		var err error
		if unlocked, err = secretUnlock(conn, locked[:1]); err != nil {
			return nil, err
		}
	}
	if len(unlocked) > 0 {
		var secrets map[dbus.ObjectPath]secretValue
		if err := dbusCall(conn, secretsDest, secretsPath, secretsIface+".Service.GetSecrets", []any{&secrets},
			unlocked[:1], session); err != nil {
			return nil, fmt.Errorf("keyring read: %w", err)
		}
		s, ok := secrets[unlocked[0]]
		if !ok || len(s.Value) != 32 {
			return nil, errors.New("keyring: the stored key is unreadable")
		}
		return s.Value, nil
	}
	if !create {
		return nil, errNoSecretKey
	}
	return keyringAdd(conn, session)
}

// keyringAdd stores a new random key in the default collection (the login keyring).
func keyringAdd(conn *dbus.Conn, session dbus.ObjectPath) ([]byte, error) {
	var coll dbus.ObjectPath
	if err := dbusCall(conn, secretsDest, secretsPath, secretsIface+".Service.ReadAlias", []any{&coll}, "default"); err != nil {
		return nil, fmt.Errorf("keyring: %w", err)
	}
	if coll == "" || coll == "/" {
		coll = secretsPath + "/aliases/default"
	}
	if v, err := dbusProp(conn, secretsDest, coll, secretsIface+".Collection", "Locked"); err == nil && vBool(v) {
		if _, err := secretUnlock(conn, []dbus.ObjectPath{coll}); err != nil {
			return nil, err
		}
	}
	key := make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		return nil, err
	}
	props := map[string]dbus.Variant{
		secretsIface + ".Item.Label":      dbus.MakeVariant("Orbit"),
		secretsIface + ".Item.Attributes": dbus.MakeVariant(secretAttrs),
	}
	var item, prompt dbus.ObjectPath
	if err := dbusCall(conn, secretsDest, coll, secretsIface+".Collection.CreateItem", []any{&item, &prompt}, props,
		secretValue{Session: session, Value: key, ContentType: "application/octet-stream"}, true); err != nil {
		return nil, fmt.Errorf("keyring add: %w", err)
	}
	if prompt != "" && prompt != "/" {
		if _, err := secretPrompt(conn, prompt); err != nil {
			return nil, err
		}
	}
	return key, nil
}

// secretUnlock unlocks objects, showing the keyring's own unlock prompt when it asks for one.
func secretUnlock(conn *dbus.Conn, objs []dbus.ObjectPath) ([]dbus.ObjectPath, error) {
	var unlocked []dbus.ObjectPath
	var prompt dbus.ObjectPath
	if err := dbusCall(conn, secretsDest, secretsPath, secretsIface+".Service.Unlock", []any{&unlocked, &prompt}, objs); err != nil {
		return nil, fmt.Errorf("keyring unlock: %w", err)
	}
	if prompt == "" || prompt == "/" {
		return unlocked, nil
	}
	res, err := secretPrompt(conn, prompt)
	if err != nil {
		return nil, err
	}
	paths, _ := res.Value().([]dbus.ObjectPath)
	return paths, nil
}

// secretPrompt runs a Secret Service prompt and waits (up to 2 minutes) for its Completed signal.
func secretPrompt(conn *dbus.Conn, prompt dbus.ObjectPath) (dbus.Variant, error) {
	match := []dbus.MatchOption{dbus.WithMatchObjectPath(prompt), dbus.WithMatchInterface(secretsIface + ".Prompt"),
		dbus.WithMatchMember("Completed")}
	if err := conn.AddMatchSignal(match...); err != nil {
		return dbus.Variant{}, err
	}
	defer conn.RemoveMatchSignal(match...)
	ch := make(chan *dbus.Signal, 4)
	conn.Signal(ch)
	defer conn.RemoveSignal(ch)
	if err := dbusCall(conn, secretsDest, prompt, secretsIface+".Prompt.Prompt", nil, ""); err != nil {
		return dbus.Variant{}, fmt.Errorf("keyring prompt: %w", err)
	}
	timeout := time.After(2 * time.Minute)
	for {
		select {
		case sig := <-ch:
			if sig.Path != prompt || len(sig.Body) < 2 {
				continue
			}
			if dismissed, _ := sig.Body[0].(bool); dismissed {
				return dbus.Variant{}, errors.New("keyring: the unlock prompt was dismissed")
			}
			v, _ := sig.Body[1].(dbus.Variant)
			return v, nil
		case <-timeout:
			dbusCall(conn, secretsDest, prompt, secretsIface+".Prompt.Dismiss", nil)
			return dbus.Variant{}, errors.New("keyring: no answer to the unlock prompt")
		}
	}
}

// ProtectSecret encrypts data with Orbit's key ("OMK1" format). An error when the keyring can't be used: callers
// then don't store the secret at all.
func ProtectSecret(data []byte) ([]byte, error) {
	if len(data) == 0 {
		return nil, errors.New("nothing to protect")
	}
	key, err := storedKey(true)
	if err != nil {
		return nil, err
	}
	return sealSecret(key, data)
}

// UnprotectSecret decrypts what ProtectSecret returned. Data without the "OMK1" prefix was stored in plain by a
// development build and is returned as it is.
func UnprotectSecret(data []byte) ([]byte, error) {
	if len(data) == 0 {
		return nil, errors.New("nothing to unprotect")
	}
	if !isSealedSecret(data) {
		return append([]byte(nil), data...), nil
	}
	key, err := storedKey(false)
	if err != nil {
		return nil, err
	}
	return openSecret(key, data)
}
