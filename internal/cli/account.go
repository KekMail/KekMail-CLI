package cli

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"strings"
	"time"

	"golang.org/x/term"

	"github.com/KekMail/KekMail-CLI/internal/api"
	"github.com/KekMail/KekMail-CLI/internal/store"
)

// The optional KekMail account: it keeps addresses together, in projects. The CLI works without it.

var errSignedOut = errors.New("projects are part of a KekMail account. Sign in first: kekmail account login")

type accountBox struct {
	ID        string `json:"mailbox_id"`
	Address   string `json:"address"`
	Role      string `json:"tag"`
	ProjectID string `json:"project_id"`
	Unread    int    `json:"unread_count"`
}

type accountData struct {
	Last4     string       `json:"number_last4"`
	Mailboxes []accountBox `json:"mailboxes"`
	Projects  []struct {
		ID   string `json:"project_id"`
		Name string `json:"name"`
	} `json:"projects"`
}

// project finds a project by name.
func (d *accountData) project(name string) (id, exact string) {
	for _, p := range d.Projects {
		if strings.EqualFold(p.Name, name) {
			return p.ID, p.Name
		}
	}
	return "", ""
}

func (d *accountData) projectName(id string) string {
	for _, p := range d.Projects {
		if p.ID == id {
			return p.Name
		}
	}
	return ""
}

func (a *app) loadAccount(token string) (*accountData, error) {
	raw, _, err := a.client.Call(a.ctx, http.MethodGet, "/account", token, nil)
	if err != nil {
		if api.Unauthorized(err) {
			return nil, errors.New("you are signed out of your account. Sign in again: kekmail account login")
		}
		return nil, err
	}
	data := &accountData{}
	return data, json.Unmarshal(raw, data)
}

// openFromAccount opens an address of the account that isn't saved here yet, and saves it. The
// current address stays the current one.
func (a *app) openFromAccount(data *store.Data, name string) (*store.Mailbox, error) {
	token := data.Account.Token
	account, err := a.loadAccount(token)
	if err != nil {
		return nil, err
	}
	// The same rules as for saved addresses: whole address, role or first letters.
	all := store.Data{Current: data.Current}
	for _, box := range account.Mailboxes {
		all.Mailboxes = append(all.Mailboxes, store.Mailbox{ID: box.ID, Address: box.Address, Role: box.Role, Project: account.projectName(box.ProjectID)})
	}
	m, err := all.Find(name)
	if err != nil {
		return nil, err
	}
	raw, _, err := a.client.Call(a.ctx, http.MethodPost, "/account/mailboxes/"+m.ID+"/open", token, nil)
	if err != nil {
		return nil, err
	}
	var fresh struct{ Token string }
	if err := json.Unmarshal(raw, &fresh); err != nil {
		return nil, err
	}
	m.Token, m.CreatedAt = fresh.Token, time.Now().UTC().Truncate(time.Second)
	return m, a.store.Update(func(d *store.Data) {
		current := d.Current
		d.Put(*m)
		if current != "" {
			d.Current = current
		}
	})
}

// newInProject makes an address in a project of the account, and the project when it is new.
func (a *app) newInProject(data *store.Data, name, role string, body map[string]any) (raw json.RawMessage, id, project string, err error) {
	if data.Account == nil {
		return nil, "", "", errSignedOut
	}
	token := data.Account.Token
	account, err := a.loadAccount(token)
	if err != nil {
		return nil, "", "", err
	}
	projectID, project := account.project(name)
	if projectID == "" {
		raw, _, err := a.client.Call(a.ctx, http.MethodPost, "/account/projects", token, map[string]string{"name": name})
		if err != nil {
			return nil, "", "", err
		}
		var made struct {
			ID   string `json:"project_id"`
			Name string `json:"name"`
		}
		if err := json.Unmarshal(raw, &made); err != nil {
			return nil, "", "", err
		}
		projectID, project = made.ID, made.Name
	}
	body["project_id"] = projectID
	if role != "" {
		body["tag"] = role
	}
	raw, _, err = a.client.Call(a.ctx, http.MethodPost, "/account/mailboxes", token, body)
	if err != nil {
		return nil, "", "", err
	}
	var made accountBox
	err = json.Unmarshal(raw, &made)
	return raw, made.ID, project, err
}

// openOrProject opens the address of a command, or with --project all addresses of a project.
func (a *app) openOrProject(f *flags) (*session, error) {
	name := strings.TrimSpace(f.str("project"))
	if name == "" {
		return a.open(f.address)
	}
	if f.address != "" {
		return nil, usageError{"choose --address or --project"}
	}
	data, err := a.store.Load()
	if err != nil {
		return nil, err
	}
	if data.Account == nil {
		return nil, errSignedOut
	}
	account, err := a.loadAccount(data.Account.Token)
	if err != nil {
		return nil, err
	}
	id, exact := account.project(name)
	if id == "" {
		return nil, fmt.Errorf("there is no project %q. See: kekmail projects", name)
	}
	return &session{app: a, address: exact, token: data.Account.Token, project: id}, nil
}

func runAccount(a *app, f *flags, args []string) error {
	if err := maxArgs(args, 1); err != nil {
		return err
	}
	data, err := a.store.Load()
	if err != nil {
		return err
	}
	switch first(args) {
	case "login":
		return a.accountLogin(f)
	case "logout":
		if data.Account == nil {
			return errors.New("you aren't signed in to an account")
		}
		// Signed out here even when the server can't be reached or already forgot the token.
		_, _, callErr := a.client.Call(a.ctx, http.MethodPost, "/account/sign-out", data.Account.Token, nil)
		if err := a.store.Update(func(d *store.Data) { d.Account = nil }); err != nil {
			return err
		}
		if callErr != nil && !api.Unauthorized(callErr) {
			a.note("Signed out on this computer only: %s", cleanLine(callErr.Error()))
			return nil
		}
		a.note("Signed out. The addresses saved on this computer stay: kekmail list")
		return nil
	case "":
	default:
		return usageError{"use: kekmail account, kekmail account login or kekmail account logout"}
	}
	if data.Account == nil {
		return nothingError{"you aren't signed in to an account. Sign in with: kekmail account login"}
	}
	account, err := a.loadAccount(data.Account.Token)
	if err != nil {
		return err
	}
	if f.json {
		return a.printJSON(account, false)
	}
	fmt.Fprintf(a.out, "Account ending in %s: %d addresses, %d projects\n", cleanLine(account.Last4), len(account.Mailboxes), len(account.Projects))
	return nil
}

func (a *app) accountLogin(f *flags) error {
	number := a.getenv("KEKMAIL_ACCOUNT")
	switch {
	case number != "":
	case f.on("number-stdin"):
		line, err := bufio.NewReader(a.in).ReadString('\n')
		if err != nil && line == "" {
			return errors.New("there is no account number on standard input")
		}
		number = line
	case a.inTTY:
		fmt.Fprint(a.err, "Account number (16 digits): ")
		typed, err := term.ReadPassword(int(os.Stdin.Fd()))
		fmt.Fprintln(a.err)
		if err != nil {
			return err
		}
		number = string(typed)
	default:
		return usageError{"set KEKMAIL_ACCOUNT or use --number-stdin"}
	}
	raw, _, err := a.client.Call(a.ctx, http.MethodPost, "/account/token", "", map[string]string{"account_number": strings.TrimSpace(number)})
	if err != nil {
		return err
	}
	var signedIn struct{ Token string }
	if err := json.Unmarshal(raw, &signedIn); err != nil {
		return err
	}
	account, err := a.loadAccount(signedIn.Token)
	if err != nil {
		return err
	}
	if err := a.store.Update(func(d *store.Data) { d.Account = &store.Account{Token: signedIn.Token, Last4: account.Last4} }); err != nil {
		return err
	}
	a.note("Signed in: %d addresses, %d projects. See: kekmail projects", len(account.Mailboxes), len(account.Projects))
	return nil
}

func runProjects(a *app, f *flags, args []string) error {
	if err := maxArgs(args, 0); err != nil {
		return err
	}
	data, err := a.store.Load()
	if err != nil {
		return err
	}
	if data.Account == nil {
		return errSignedOut
	}
	account, err := a.loadAccount(data.Account.Token)
	if err != nil {
		return err
	}
	type member struct {
		Address string `json:"address"`
		Role    string `json:"role,omitempty"`
		Unread  int    `json:"unread_count"`
	}
	type project struct {
		Name      string   `json:"name"`
		Addresses []member `json:"addresses"`
	}
	list := []project{}
	for _, p := range account.Projects {
		item := project{Name: p.Name, Addresses: []member{}}
		for _, box := range account.Mailboxes {
			if box.ProjectID == p.ID {
				item.Addresses = append(item.Addresses, member{box.Address, box.Role, box.Unread})
			}
		}
		list = append(list, item)
	}
	if f.json {
		return a.printJSON(list, false)
	}
	if len(list) == 0 {
		a.note("No projects yet. Make one with: kekmail new --project shop.example --role attacker")
	}
	for _, p := range list {
		fmt.Fprintln(a.out, cleanLine(p.Name))
		for _, m := range p.Addresses {
			unread := ""
			if m.Unread > 0 {
				unread = fmt.Sprintf("  %d unread", m.Unread)
			}
			fmt.Fprintln(a.out, "  "+cleanLine(m.Address)+label(m.Role, "")+unread)
		}
	}
	return nil
}

// label is what follows an address in a list: its role and project.
func label(role, project string) string {
	text := ""
	if role != "" {
		text += "  [" + cleanLine(role) + "]"
	}
	if project != "" {
		text += "  " + cleanLine(project)
	}
	return text
}

// to is the address a message of a project came to, by its role when it has one.
func (m message) to() string {
	if m.Role != "" {
		return "[" + cleanLine(m.Role) + "]"
	}
	return cleanLine(m.Address)
}
