package store

import (
	"fmt"
	"os"
	"runtime"
	"sync"
	"testing"
)

func TestCommandsAtTheSameTimeLoseNothing(t *testing.T) {
	dir := t.TempDir()
	var group sync.WaitGroup
	for i := range 20 {
		group.Go(func() {
			s, err := Open(dir)
			if err == nil {
				err = s.Update(func(d *Data) { d.Put(Mailbox{Address: fmt.Sprintf("a%d@kekmail.com", i)}) })
			}
			if err != nil {
				t.Error(err)
			}
		})
	}
	group.Wait()
	s, _ := Open(dir)
	data, err := s.Load()
	if err != nil || len(data.Mailboxes) != 20 {
		t.Fatalf("%d addresses saved, %v", len(data.Mailboxes), err)
	}
	info, err := os.Stat(s.Path)
	if err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" && info.Mode().Perm() != 0o600 {
		t.Fatalf("others can read the passwords: %s", info.Mode())
	}
}

func TestFindAndRemove(t *testing.T) {
	d := &Data{}
	for _, address := range []string{"anna@kekmail.com", "anne@kekmail.com", "bob@kekmail.com"} {
		d.Put(Mailbox{Address: address})
	}
	if _, err := d.Find("ann"); err == nil {
		t.Error("ann is two addresses")
	}
	if m, err := d.Find("ANNA"); err != nil || m.Address != "anna@kekmail.com" {
		t.Errorf("got %v, %v", m, err)
	}
	d.Remove("bob@kekmail.com")
	if d.Current != "anne@kekmail.com" {
		t.Errorf("current is %q", d.Current)
	}
}

func TestFindByRole(t *testing.T) {
	d := &Data{}
	d.Put(Mailbox{Address: "a@kekmail.com", Role: "Attacker", Project: "One"})
	d.Put(Mailbox{Address: "b@kekmail.com", Role: "Victim", Project: "One"})
	d.Put(Mailbox{Address: "c@kekmail.com", Role: "Attacker", Project: "Two"})
	// The current address is in Two, which has no victim: never take the one of another project.
	if m, err := d.Find("victim"); err == nil {
		t.Errorf("found %s", m.Address)
	}
	if m, err := d.Find("attacker"); err != nil || m.Address != "c@kekmail.com" {
		t.Errorf("got %v, %v", m, err)
	}
	d.Current = "a@kekmail.com"
	if m, err := d.Find("victim"); err != nil || m.Address != "b@kekmail.com" {
		t.Errorf("got %v, %v", m, err)
	}
	d.Put(Mailbox{Address: "b@kekmail.com", Token: "new"})
	if m := d.Get("b@kekmail.com"); m.Role != "Victim" || m.Token != "new" {
		t.Errorf("a new token lost the role: %+v", m)
	}
}
