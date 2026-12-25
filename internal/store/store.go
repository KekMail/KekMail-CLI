// Package store keeps the addresses of this computer in one private JSON file.
package store

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const (
	lockWait  = 5 * time.Second
	lockStale = 30 * time.Second
	usedMax   = 50
)

// Mailbox is a saved address with what is needed to open it.
type Mailbox struct {
	Address   string    `json:"address"`
	Password  string    `json:"password,omitempty"`
	Token     string    `json:"token"`
	CreatedAt time.Time `json:"created_at"`
	// ID is set for an address of the account, which can open it again without its password.
	ID      string `json:"mailbox_id,omitempty"`
	Role    string `json:"role,omitempty"`
	Project string `json:"project,omitempty"`
	// Used holds the ids of emails whose code was printed, so "code --wait" gives each code once.
	Used []string `json:"used,omitempty"`
}

// MarkUsed remembers that the code of a message was printed.
func (m *Mailbox) MarkUsed(id string) {
	for _, used := range m.Used {
		if used == id {
			return
		}
	}
	m.Used = append(m.Used, id)
	if len(m.Used) > usedMax {
		m.Used = m.Used[len(m.Used)-usedMax:]
	}
}

// Account is the KekMail account this computer is signed in to.
type Account struct {
	Token string `json:"token"`
	Last4 string `json:"number_last4"`
}

// Data is the content of the file.
type Data struct {
	Current   string    `json:"current"`
	Account   *Account  `json:"account,omitempty"`
	Mailboxes []Mailbox `json:"mailboxes"`
}

// Get returns the saved address, or nil.
func (d *Data) Get(address string) *Mailbox {
	for i := range d.Mailboxes {
		if strings.EqualFold(d.Mailboxes[i].Address, address) {
			return &d.Mailboxes[i]
		}
	}
	return nil
}

// ErrUnknown says that no saved address has this name.
var ErrUnknown = errors.New("isn't saved on this computer")

// withRole returns the address with this role, never one of another project than the current address.
func (d *Data) withRole(role string) *Mailbox {
	project := ""
	if current := d.Get(d.Current); current != nil {
		project = current.Project
	}
	var found *Mailbox
	for i := range d.Mailboxes {
		m := &d.Mailboxes[i]
		if m.Role == "" || !strings.EqualFold(m.Role, role) || (project != "" && m.Project != project) {
			continue
		}
		if found != nil {
			return nil
		}
		found = m
	}
	return found
}

// Find returns the address that is or starts with name, or that has it as its role.
func (d *Data) Find(name string) (*Mailbox, error) {
	if exact := d.Get(name); exact != nil {
		return exact, nil
	}
	if found := d.withRole(name); found != nil {
		return found, nil
	}
	var found *Mailbox
	for i := range d.Mailboxes {
		if strings.HasPrefix(strings.ToLower(d.Mailboxes[i].Address), strings.ToLower(name)) {
			if found != nil {
				return nil, fmt.Errorf("%q matches more than one address. Type more of it", name)
			}
			found = &d.Mailboxes[i]
		}
	}
	if found == nil {
		return nil, fmt.Errorf("%q %w. Use: kekmail login %s", name, ErrUnknown, name)
	}
	return found, nil
}

// Put adds an address or replaces it, and makes it the current one.
func (d *Data) Put(m Mailbox) {
	if old := d.Get(m.Address); old != nil {
		m.CreatedAt, m.Used = old.CreatedAt, old.Used
		// Opened with its password, it is still the same address of the account.
		if m.ID == "" {
			m.ID, m.Role, m.Project = old.ID, old.Role, old.Project
		}
		*old = m
	} else {
		d.Mailboxes = append(d.Mailboxes, m)
	}
	d.Current = m.Address
}

// Remove takes an address off the list. The newest one left becomes the current one.
func (d *Data) Remove(address string) {
	kept := []Mailbox{}
	for _, m := range d.Mailboxes {
		if !strings.EqualFold(m.Address, address) {
			kept = append(kept, m)
		}
	}
	d.Mailboxes = kept
	if strings.EqualFold(d.Current, address) {
		d.Current = ""
		if len(kept) > 0 {
			d.Current = kept[len(kept)-1].Address
		}
	}
}

// Store is the file.
type Store struct{ Path string }

// Open finds the file: dir, or the user's configuration folder.
func Open(dir string) (*Store, error) {
	if dir == "" {
		base, err := os.UserConfigDir()
		if err != nil {
			return nil, fmt.Errorf("can't find your configuration folder: %w. Set KEKMAIL_CONFIG_DIR", err)
		}
		dir = filepath.Join(base, "kekmail")
	}
	return &Store{Path: filepath.Join(dir, "mailboxes.json")}, nil
}

// Load reads the file. No file is an empty list.
func (s *Store) Load() (*Data, error) {
	data := &Data{}
	raw, err := os.ReadFile(s.Path)
	if errors.Is(err, fs.ErrNotExist) {
		return data, nil
	}
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(raw, data); err != nil {
		return nil, fmt.Errorf("can't read %s: %w", s.Path, err)
	}
	return data, nil
}

// Update changes the file. Commands that run at the same time wait for each other.
func (s *Store) Update(change func(*Data)) error {
	dir := filepath.Dir(s.Path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	unlock, err := s.lock()
	if err != nil {
		return err
	}
	defer unlock()
	data, err := s.Load()
	if err != nil {
		return err
	}
	change(data)
	raw, err := json.MarshalIndent(data, "", "  ")
	if err != nil {
		return err
	}
	// Written next to it and renamed, so a crash never leaves half a file. CreateTemp makes it 0600.
	temp, err := os.CreateTemp(dir, "mailboxes-*.tmp")
	if err != nil {
		return err
	}
	defer os.Remove(temp.Name())
	_, err = temp.Write(append(raw, '\n'))
	if closeErr := temp.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	return os.Rename(temp.Name(), s.Path)
}

func (s *Store) lock() (func(), error) {
	path := s.Path + ".lock"
	for deadline := time.Now().Add(lockWait); ; time.Sleep(20 * time.Millisecond) {
		file, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
		if err == nil {
			file.Close()
			return func() { os.Remove(path) }, nil
		}
		// Windows answers "permission denied" while another program is removing the file.
		if !errors.Is(err, fs.ErrExist) && !errors.Is(err, fs.ErrPermission) {
			return nil, err
		}
		if info, statErr := os.Stat(path); statErr == nil && time.Since(info.ModTime()) > lockStale {
			os.Remove(path)
		}
		if time.Now().After(deadline) {
			return nil, fmt.Errorf("another kekmail is still running, or can't write to %s: %w", path, err)
		}
	}
}
