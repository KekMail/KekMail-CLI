package cli

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"regexp"
	"time"

	"github.com/KekMail/KekMail-CLI/internal/api"
	"github.com/KekMail/KekMail-CLI/internal/store"
)

// How often to look for mail while waiting: rarely when the live stream works, because the
// stream says when to look.
const (
	pollWithStream    = 20 * time.Second
	pollWithoutStream = 4 * time.Second
	streamRetry       = 5 * time.Second
)

// session is one opened address, or all addresses of a project (project is its id, token the account's).
type session struct {
	project  string
	app      *app
	address  string
	token    string
	password string
	saved    bool
	id       string // of an account address
	account  string // the account token that can open it again
}

// open finds the address a command is about: KEKMAIL_TOKEN, --address, KEKMAIL_ADDRESS or the current one.
func (a *app) open(name string) (*session, error) {
	if token := a.getenv("KEKMAIL_TOKEN"); token != "" && name == "" {
		return &session{app: a, token: token}, nil
	}
	data, err := a.store.Load()
	if err != nil {
		return nil, err
	}
	if name == "" {
		name = a.getenv("KEKMAIL_ADDRESS")
	}
	if name == "" {
		name = data.Current
	}
	if name == "" {
		return nil, errors.New("you have no address yet. Make one with: kekmail new")
	}
	m, err := data.Find(name)
	if errors.Is(err, store.ErrUnknown) && data.Account != nil {
		m, err = a.openFromAccount(data, name)
	}
	if err != nil {
		return nil, err
	}
	s := &session{app: a, address: m.Address, token: m.Token, password: m.Password, saved: true, id: m.ID}
	if data.Account != nil {
		s.account = data.Account.Token
	}
	return s, nil
}

// signedIn runs call, and once more with a fresh token when the old one stopped working.
func (s *session) signedIn(call func() error) error {
	err := call()
	if !api.Unauthorized(err) || !s.saved || (s.password == "" && (s.id == "" || s.account == "")) {
		return err
	}
	var raw json.RawMessage
	var signInErr error
	if s.password != "" {
		raw, _, signInErr = s.app.client.Call(s.app.ctx, http.MethodPost, "/token", "", map[string]string{"address": s.address, "password": s.password})
	} else {
		raw, _, signInErr = s.app.client.Call(s.app.ctx, http.MethodPost, "/account/mailboxes/"+s.id+"/open", s.account, nil)
	}
	if signInErr != nil {
		if api.Unauthorized(signInErr) {
			return errors.New(s.address + " can't be opened any more: it was deleted, released or got another password")
		}
		return signInErr
	}
	var fresh struct{ Token string }
	if json.Unmarshal(raw, &fresh) != nil || fresh.Token == "" {
		return err
	}
	s.token = fresh.Token
	if err := s.app.store.Update(func(d *store.Data) {
		if m := d.Get(s.address); m != nil {
			m.Token = fresh.Token
		}
	}); err != nil {
		return err
	}
	return call()
}

func (s *session) call(method, path string, body any, headers ...string) (raw json.RawMessage, now time.Time, err error) {
	err = s.signedIn(func() error {
		raw, now, err = s.app.client.Call(s.app.ctx, method, path, s.token, body, headers...)
		return err
	})
	return raw, now, err
}

type message struct {
	ID              string    `json:"id"`
	FromAddress     string    `json:"from_address"`
	FromName        string    `json:"from_name"`
	To              string    `json:"to_header"`
	Subject         string    `json:"subject"`
	Seen            int       `json:"is_seen"`
	Spam            bool      `json:"spam"`
	Code            string    `json:"code"`
	Link            string    `json:"link"`
	PlusTag         string    `json:"plus_tag"`
	CreatedAt       time.Time `json:"created_at"`
	AttachmentCount int       `json:"attachment_count"`
	Address         string    `json:"address"`     // with an account or project
	Role            string    `json:"mailbox_tag"` // the same
	TextBody        string    `json:"text_body"`
	HTMLBody        string    `json:"html_body"`
	Attachments     []struct {
		ID       string `json:"attachment_id"`
		Filename string `json:"filename"`
		Size     int64  `json:"size_bytes"`
	} `json:"attachments"`

	raw json.RawMessage
}

func (m message) from() string {
	if name := cleanLine(m.FromName); name != "" {
		return name + " <" + cleanLine(m.FromAddress) + ">"
	}
	return cleanLine(m.FromAddress)
}

// list returns one page of messages, newest first, and the server's time.
func (s *session) list(query url.Values) ([]message, time.Time, error) {
	path := "/messages?"
	if s.project != "" {
		path = "/account/messages?"
		query.Set("project_id", s.project)
		if query.Get("folder") == "" {
			query.Set("folder", "all")
		}
	}
	raw, now, err := s.call(http.MethodGet, path+query.Encode(), nil)
	if err != nil {
		return nil, now, err
	}
	var page struct{ Messages []json.RawMessage }
	if err := json.Unmarshal(raw, &page); err != nil {
		return nil, now, err
	}
	messages := make([]message, len(page.Messages))
	for i, item := range page.Messages {
		if err := json.Unmarshal(item, &messages[i]); err != nil {
			return nil, now, err
		}
		messages[i].raw = item
	}
	return messages, now, nil
}

var messageID = regexp.MustCompile(`^[0-9A-Za-z]{1,32}$`)

// messageID checks an id, or finds the newest message for "latest" and "".
func (s *session) messageID(id string) (string, error) {
	if id != "" && id != "latest" {
		if !messageID.MatchString(id) {
			return "", usageError{"that is not a message id. See: kekmail inbox"}
		}
		return id, nil
	}
	messages, _, err := s.list(url.Values{})
	if err != nil {
		return "", err
	}
	if len(messages) == 0 {
		return "", nothingError{"no email yet"}
	}
	return messages[0].ID, nil
}

// wait calls check at once, and again whenever mail may have arrived, until it says it is done.
// timeout 0 waits for ever.
func (s *session) wait(timeout time.Duration, check func() (bool, error)) error {
	done, err := check()
	if done || err != nil {
		return err
	}
	ctx := s.app.ctx
	var deadline <-chan time.Time
	if timeout > 0 {
		timer := time.NewTimer(timeout)
		defer timer.Stop()
		deadline = timer.C
	}
	wake := make(chan struct{}, 1)
	live := make(chan bool, 1)
	signal := func() {
		select {
		case wake <- struct{}{}:
		default:
		}
	}
	stop := make(chan struct{})
	defer close(stop)
	go s.listen(stop, live, signal)

	interval := pollWithoutStream
	complained := false
	for {
		poll := time.NewTimer(interval)
		select {
		case <-ctx.Done():
			poll.Stop()
			return ctx.Err()
		case <-deadline:
			poll.Stop()
			return nothingError{"no such email arrived in " + timeout.String()}
		case on := <-live:
			poll.Stop()
			interval = pollWithoutStream
			if on {
				interval = pollWithStream
			}
		case <-wake:
			poll.Stop()
		case <-poll.C:
		}
		done, err := check()
		if err != nil {
			if !api.Temporary(err) {
				return err
			}
			if !complained {
				s.app.note("kekmail: %s Still trying.", cleanLine(err.Error()))
				complained = true
			}
			// Don't hammer a server that is in trouble or asks to slow down.
			interval = pollWithStream
			continue
		}
		complained = false
		if done {
			return nil
		}
	}
}

// listen keeps the live stream open until stop, and signals after every connect and new email.
func (s *session) listen(stop <-chan struct{}, live chan bool, signal func()) {
	ctx, cancel := contextUntil(s.app.ctx, stop)
	defer cancel()
	report := func(on bool) {
		select {
		case live <- on:
		case <-ctx.Done():
		}
	}
	token := s.token
	for ctx.Err() == nil {
		connected := false
		err := s.app.client.Listen(ctx, token, s.project != "", func() { connected = true; report(true) }, signal)
		if connected {
			report(false)
		}
		if api.Unauthorized(err) {
			return // checking for mail still works, or reports it
		}
		select {
		case <-ctx.Done():
		case <-time.After(streamRetry):
		}
	}
}
