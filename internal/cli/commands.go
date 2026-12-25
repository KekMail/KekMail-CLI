package cli

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"text/tabwriter"
	"time"

	"golang.org/x/term"

	"github.com/KekMail/KekMail-CLI/internal/api"
	"github.com/KekMail/KekMail-CLI/internal/store"
)

func contextUntil(parent context.Context, stop <-chan struct{}) (context.Context, context.CancelFunc) {
	ctx, cancel := context.WithCancel(parent)
	go func() {
		select {
		case <-stop:
			cancel()
		case <-ctx.Done():
		}
	}()
	return ctx, cancel
}

func commands() []*command {
	return []*command{
		{"new", "[name]", "Make a new address and use it", runNew, func(f *flags) {
			f.String("domain", "", "`domain` of the address (see: kekmail domains)")
			f.Bool("words", false, "random words instead of a person's name")
			f.String("country", "", "names from this country, a two-letter `code` such as NL")
			f.String("password", "", "`password` of the address (default: a generated one)")
			f.String("self-destruct", "", "delete the address this `time` after its first email: 5m to 7d")
			f.String("role", "", "`label` such as attacker or victim; -a finds the address by it")
			f.String("project", "", "put it in this `project` of your account, made when it doesn't exist")
			f.withJSON()
		}},
		{"code", "", "Print the newest verification code or confirmation link", runCode, func(f *flags) {
			f.Bool("wait", false, "wait for a code that wasn't printed before")
			f.String("timeout", "5m", "stop waiting after this `time`; 0 waits for ever")
			f.String("max-age", "15m", "with --wait, also take a code that arrived at most this `time` ago")
			f.Bool("link", false, "print the confirmation link, not the code")
			withFilters(f)
			f.withAddress()
			f.withJSON()
		}},
		{"wait", "", "Wait for the next email and show it", runWait, func(f *flags) {
			f.String("timeout", "5m", "stop waiting after this `time`; 0 waits for ever")
			withFilters(f)
			f.withAddress()
			f.withJSON()
		}},
		{"watch", "", "Show new mail as it arrives", runWatch, func(f *flags) {
			f.String("project", "", "every address of this `project` of your account")
			withFilters(f)
			f.withAddress()
			f.withJSON()
		}},
		{"inbox", "", "List your mail", runInbox, func(f *flags) {
			f.String("folder", "all", "`folder`: all, inbox, archive, spam, trash or starred")
			f.String("search", "", "`text` in the sender, subject or +tag")
			f.Bool("unread", false, "only unread mail")
			f.Int("page", 1, "`page`, 50 emails each")
			f.String("project", "", "every address of this `project` of your account")
			withFilters(f)
			f.withAddress()
			f.withJSON()
		}},
		{"read", "[id]", "Show an email, the newest without an id", runRead, func(f *flags) {
			f.Bool("html", false, "print the HTML")
			f.Bool("raw", false, "print the source with all headers (.eml)")
			f.withAddress()
			f.withJSON()
		}},
		{"links", "[id]", "Show the links of an email and check their tokens", runLinks, func(f *flags) {
			f.Bool("plain", false, "only the links, one per line")
			f.withAddress()
			f.withJSON()
		}},
		{"compare", "[id] [id]", "Compare the tokens of two emails, to see if they can be guessed", runCompare, func(f *flags) {
			f.String("with", "", "the second email came to this saved `address`")
			f.withAddress()
			f.withJSON()
		}},
		{"download", "[id]", "Save the attachments of an email", runDownload, func(f *flags) {
			f.String("dir", ".", "`folder` to save them in")
			f.withAddress()
		}},
		{"delete", "<id>...", "Move emails to the trash", runDelete, func(f *flags) { f.withAddress() }},
		{"address", "", "Print the current address", runAddress, func(f *flags) {
			f.String("tag", "", "add +`tag`, to see later which site leaked or sold it")
			f.withAddress()
		}},
		{"list", "", "List the addresses saved on this computer", runList, func(f *flags) {
			f.Bool("passwords", false, "show the passwords too")
			f.withJSON()
		}},
		{"use", "<address>", "Make a saved address the current one", runUse, nil},
		{"login", "<address>", "Open an address you already have", runLogin, func(f *flags) {
			f.Bool("password-stdin", false, "read the password from standard input")
		}},
		{"forget", "[address]", "Remove an address from this computer only", runForget, nil},
		{"destroy", "[address]", "Delete an address and all its mail for good", runDestroy, func(f *flags) {
			f.Bool("yes", false, "don't ask first")
		}},
		{"account", "[login|logout]", "Sign in to your KekMail account, or show it", runAccount, func(f *flags) {
			f.Bool("number-stdin", false, "read the account number from standard input")
			f.withJSON()
		}},
		{"projects", "", "List the projects of your account and their addresses", runProjects, func(f *flags) { f.withJSON() }},
		{"domains", "", "List the domains you can use", runDomains, func(f *flags) { f.withJSON() }},
	}
}

func findCommand(name string) *command {
	for _, c := range commands() {
		if c.name == name {
			return c
		}
	}
	return nil
}

func withFilters(f *flags) {
	f.String("from", "", "only mail whose sender contains this `text`")
	f.String("subject", "", "only mail whose subject contains this `text`")
	f.String("tag", "", "only mail sent to name+`tag`@")
}

func filters(f *flags) url.Values {
	query := url.Values{}
	for flagName, name := range map[string]string{"from": "from", "subject": "subject", "tag": "plus_tag"} {
		if value := f.str(flagName); value != "" {
			query.Set(name, value)
		}
	}
	return query
}

type opened struct {
	Address  string `json:"address"`
	Password string `json:"password"`
	Token    string `json:"token"`
	Warning  string `json:"domain_warning"`

	id, role, project string
}

func (a *app) save(m opened) error {
	return a.store.Update(func(d *store.Data) {
		d.Put(store.Mailbox{Address: m.Address, Password: m.Password, Token: m.Token, ID: m.id, Role: m.role, Project: m.project, CreatedAt: time.Now().UTC().Truncate(time.Second)})
	})
}

type domain struct {
	Name string `json:"name"`
	Type string `json:"type"`
}

func (a *app) domains() ([]domain, json.RawMessage, error) {
	raw, _, err := a.client.Call(a.ctx, http.MethodGet, "/domains", "", nil)
	if err != nil {
		return nil, nil, err
	}
	var data struct {
		List json.RawMessage `json:"domain_list"`
	}
	var list []domain
	if err := json.Unmarshal(raw, &data); err != nil {
		return nil, nil, err
	}
	return list, data.List, json.Unmarshal(data.List, &list)
}

func runNew(a *app, f *flags, args []string) error {
	if err := maxArgs(args, 1); err != nil {
		return err
	}
	body := map[string]any{}
	domainName := f.str("domain")
	if len(args) == 1 {
		name := args[0]
		if strings.Contains(name, "@") && domainName != "" {
			return usageError{"give the domain once: in the address or with --domain"}
		}
		if !strings.Contains(name, "@") {
			if domainName == "" {
				list, _, err := a.domains()
				if err != nil {
					return err
				}
				for _, d := range list {
					if d.Type == "official" {
						domainName = d.Name
						break
					}
				}
			}
			name += "@" + domainName
		}
		body["address"] = name
	} else if domainName != "" {
		body["domain"] = domainName
	}
	if f.on("words") {
		body["style"] = "words"
	}
	for _, name := range []string{"country", "password"} {
		if value := f.str(name); value != "" {
			body[name] = value
		}
	}
	if value := f.str("self-destruct"); value != "" {
		after, err := duration(value)
		if err != nil {
			return err
		}
		body["self_destruct_minutes"] = int(after.Minutes())
	}
	// Say so before the address exists, not after.
	data, err := a.store.Load()
	if err != nil {
		return err
	}
	role, project := strings.TrimSpace(f.str("role")), strings.TrimSpace(f.str("project"))
	if len([]rune(role)) > 20 {
		return usageError{"a role has at most 20 characters"}
	}
	var raw json.RawMessage
	var id string
	if project != "" {
		raw, id, project, err = a.newInProject(data, project, role, body)
	} else {
		raw, _, err = a.client.Call(a.ctx, http.MethodPost, "/mailboxes", "", body)
	}
	if err != nil {
		return err
	}
	made := opened{id: id, role: role, project: project}
	if err := json.Unmarshal(raw, &made); err != nil {
		return err
	}
	if err := a.save(made); err != nil {
		// Without this the address would be lost.
		a.note("Made %s with password %s, but it isn't saved.", cleanLine(made.Address), cleanLine(made.Password))
		return err
	}
	if made.Warning != "" {
		a.note("Note: %s", cleanLine(made.Warning))
	}
	if role != "" && project == "" {
		// The web inbox shows it too. The address works without it.
		if _, _, err := a.client.Call(a.ctx, http.MethodPost, "/mailbox/tag", made.Token, map[string]string{"tag": role}); err != nil {
			a.note("The role is only saved on this computer: %s", cleanLine(err.Error()))
		}
	}
	if f.json {
		return a.printJSON(raw, false)
	}
	fmt.Fprintln(a.out, cleanLine(made.Address))
	if a.outTTY {
		a.note("Get the code with: kekmail code --wait")
	}
	return nil
}

func runCode(a *app, f *flags, args []string) error {
	if err := maxArgs(args, 0); err != nil {
		return err
	}
	timeout, err := duration(f.str("timeout"))
	if err != nil {
		return err
	}
	maxAge, err := duration(f.str("max-age"))
	if err != nil {
		return err
	}
	s, err := a.open(f.address)
	if err != nil {
		return err
	}
	used := map[string]bool{}
	if s.saved {
		data, err := a.store.Load()
		if err != nil {
			return err
		}
		if m := data.Get(s.address); m != nil {
			for _, id := range m.Used {
				used[id] = true
			}
		}
	}
	query := filters(f)
	query.Set("has_code", "1")
	var found *message
	var oldest time.Time // by the server's clock, set once: mail that arrives during the wait always counts
	check := func() (bool, error) {
		messages, now, err := s.list(query)
		if err != nil {
			return false, err
		}
		if oldest.IsZero() {
			oldest = now.Add(-maxAge)
		}
		for i, m := range messages {
			if f.on("link") && m.Link == "" {
				continue
			}
			if f.on("wait") && (used[m.ID] || m.CreatedAt.Before(oldest)) {
				continue
			}
			found = &messages[i]
			return true, nil
		}
		return false, nil
	}
	if f.on("wait") {
		err = s.wait(timeout, check)
	} else if _, err = check(); err == nil && found == nil {
		err = nothingError{"no email with a code or link yet. To wait for it: kekmail code --wait"}
	}
	if err != nil {
		return err
	}
	if s.saved {
		if err := a.store.Update(func(d *store.Data) {
			if m := d.Get(s.address); m != nil {
				m.MarkUsed(found.ID)
			}
		}); err != nil {
			return err
		}
	}
	if f.json {
		return a.printJSON(found.raw, false)
	}
	result := found.Code
	if f.on("link") || result == "" {
		result = found.Link
	}
	fmt.Fprintln(a.out, cleanLine(result))
	return nil
}

// newMail calls show for every message that arrives from now on, oldest first, until it returns true.
func (s *session) newMail(query url.Values, timeout time.Duration, ready func(), show func(message) (bool, error)) error {
	var seen map[string]bool
	return s.wait(timeout, func() (bool, error) {
		var fresh []message
		for page := 1; page <= 10; page++ {
			query.Set("page", fmt.Sprint(page))
			messages, _, err := s.list(query)
			if err != nil {
				return false, err
			}
			if seen == nil {
				seen = map[string]bool{}
				for _, m := range messages {
					seen[m.ID] = true
				}
				ready()
				return false, nil
			}
			known := false
			for _, m := range messages {
				if seen[m.ID] {
					known = true
				} else {
					fresh = append(fresh, m)
				}
			}
			if known || len(messages) < 50 {
				break
			}
		}
		for i := len(fresh) - 1; i >= 0; i-- {
			if seen[fresh[i].ID] {
				continue
			}
			seen[fresh[i].ID] = true
			if done, err := show(fresh[i]); done || err != nil {
				return done, err
			}
		}
		return false, nil
	})
}

func runWait(a *app, f *flags, args []string) error {
	if err := maxArgs(args, 0); err != nil {
		return err
	}
	timeout, err := duration(f.str("timeout"))
	if err != nil {
		return err
	}
	s, err := a.open(f.address)
	if err != nil {
		return err
	}
	var found message
	err = s.newMail(filters(f), timeout, func() {
		if a.outTTY {
			a.note("Waiting for the next email…")
		}
	}, func(m message) (bool, error) {
		found = m
		return true, nil
	})
	if err != nil {
		return err
	}
	return s.show(found.ID, f.json)
}

func runWatch(a *app, f *flags, args []string) error {
	if err := maxArgs(args, 0); err != nil {
		return err
	}
	s, err := a.openOrProject(f)
	if err != nil {
		return err
	}
	return s.newMail(filters(f), 0, func() {
		if a.outTTY {
			a.note("Watching %s. Press Ctrl+C to stop.", cleanLine(s.address))
		}
	}, func(m message) (bool, error) {
		if f.json {
			return false, a.printJSON(m.raw, true)
		}
		extra := ""
		if m.Code != "" {
			extra = "  code: " + cleanLine(m.Code)
		} else if m.Link != "" {
			extra = "  link: " + cleanLine(m.Link)
		}
		if m.Spam {
			extra += "  [spam]"
		}
		to := ""
		if s.project != "" {
			to = m.to() + "  "
		}
		_, err := fmt.Fprintf(a.out, "%s  %s  %s%s  %s%s\n", m.CreatedAt.Local().Format("15:04:05"), m.ID, to, m.from(), cleanLine(m.Subject), extra)
		return false, err
	})
}

func runInbox(a *app, f *flags, args []string) error {
	if err := maxArgs(args, 0); err != nil {
		return err
	}
	folder := f.str("folder")
	if !strings.Contains(" all inbox archive spam trash starred ", " "+folder+" ") {
		return usageError{"--folder is all, inbox, archive, spam, trash or starred"}
	}
	s, err := a.openOrProject(f)
	if err != nil {
		return err
	}
	query := filters(f)
	query.Set("folder", folder)
	query.Set("page", f.str("page"))
	if value := f.str("search"); value != "" {
		query.Set("q", value)
	}
	if f.on("unread") {
		query.Set("unread", "1")
	}
	messages, _, err := s.list(query)
	if err != nil {
		return err
	}
	if f.json {
		list := make([]json.RawMessage, len(messages))
		for i, m := range messages {
			list[i] = m.raw
		}
		return a.printJSON(list, false)
	}
	if len(messages) == 0 {
		a.note("No email here.")
		return nil
	}
	table := tabwriter.NewWriter(a.out, 0, 4, 2, ' ', 0)
	for _, m := range messages {
		mark := " "
		if m.Seen == 0 {
			mark = "*"
		}
		subject := shorten(cleanLine(m.Subject), 60)
		if m.Spam {
			subject = "[spam] " + subject
		}
		if m.AttachmentCount > 0 {
			subject += fmt.Sprintf(" (%d attached)", m.AttachmentCount)
		}
		to := ""
		if s.project != "" {
			to = m.to() + "\t"
		}
		fmt.Fprintf(table, "%s %s\t%s\t%s%s\t%s\t%s\n", mark, m.ID, m.CreatedAt.Local().Format("Jan 02 15:04"), to,
			shorten(cleanLine(m.FromAddress), 34), cleanLine(m.Code), subject)
	}
	return table.Flush()
}

func runRead(a *app, f *flags, args []string) error {
	if err := maxArgs(args, 1); err != nil {
		return err
	}
	modes := 0
	for _, name := range []string{"html", "raw", "json"} {
		if f.on(name) {
			modes++
		}
	}
	if modes > 1 {
		return usageError{"choose one of --html, --raw and --json"}
	}
	s, err := a.open(f.address)
	if err != nil {
		return err
	}
	id, err := s.messageID(first(args))
	if err != nil {
		return err
	}
	if f.on("raw") {
		if !a.outTTY {
			return s.signedIn(func() error { return a.client.Download(a.ctx, "/messages/"+id+"/source", s.token, a.out) })
		}
		var source strings.Builder
		if err := s.signedIn(func() error {
			source.Reset()
			return a.client.Download(a.ctx, "/messages/"+id+"/source", s.token, &source)
		}); err != nil {
			return err
		}
		fmt.Fprintln(a.out, cleanText(source.String()))
		return nil
	}
	if f.on("html") {
		m, err := s.read(id)
		if err != nil {
			return err
		}
		if m.HTMLBody == "" {
			return nothingError{"this email has no HTML"}
		}
		body := m.HTMLBody
		if a.outTTY {
			body = cleanText(body)
		}
		fmt.Fprintln(a.out, body)
		return nil
	}
	return s.show(id, f.json)
}

func (s *session) read(id string) (message, error) {
	var m message
	raw, _, err := s.call(http.MethodGet, "/messages/"+id, nil)
	if err != nil {
		return m, err
	}
	m.raw = raw
	return m, json.Unmarshal(raw, &m)
}

// show prints a whole email.
func (s *session) show(id string, asJSON bool) error {
	m, err := s.read(id)
	if err != nil {
		return err
	}
	a := s.app
	if asJSON {
		return a.printJSON(m.raw, false)
	}
	fmt.Fprintf(a.out, "From:     %s\nTo:       %s\nDate:     %s\nSubject:  %s\n", m.from(), cleanLine(m.To),
		m.CreatedAt.Local().Format("Mon 2 Jan 2006 15:04:05"), cleanLine(m.Subject))
	if m.Spam {
		fmt.Fprintln(a.out, "Spam:     yes")
	}
	if m.Code != "" {
		fmt.Fprintln(a.out, "Code:     "+cleanLine(m.Code))
	}
	if m.Link != "" {
		fmt.Fprintln(a.out, "Link:     "+cleanLine(m.Link))
	}
	for _, file := range m.Attachments {
		fmt.Fprintf(a.out, "Attached: %s (%d bytes)\n", cleanLine(file.Filename), file.Size)
	}
	body := m.TextBody
	if strings.TrimSpace(body) == "" {
		body = htmlText(m.HTMLBody)
	}
	_, err = fmt.Fprintf(a.out, "\n%s\n", strings.TrimSpace(cleanText(body)))
	return err
}

func runDownload(a *app, f *flags, args []string) error {
	if err := maxArgs(args, 1); err != nil {
		return err
	}
	s, err := a.open(f.address)
	if err != nil {
		return err
	}
	id, err := s.messageID(first(args))
	if err != nil {
		return err
	}
	m, err := s.read(id)
	if err != nil {
		return err
	}
	if len(m.Attachments) == 0 {
		return nothingError{"this email has no attachments"}
	}
	if err := os.MkdirAll(f.str("dir"), 0o755); err != nil {
		return err
	}
	for _, file := range m.Attachments {
		if !messageID.MatchString(file.ID) {
			return errors.New("KekMail sent an attachment without a valid id")
		}
		path, err := s.saveAttachment("/messages/"+id+"/attachments/"+file.ID, f.str("dir"), safeFilename(file.Filename))
		if err != nil {
			return err
		}
		fmt.Fprintln(a.out, path)
	}
	return nil
}

// saveAttachment never overwrites a file: a second report.pdf becomes "report (2).pdf".
func (s *session) saveAttachment(source, dir, name string) (string, error) {
	extension := filepath.Ext(name)
	path := filepath.Join(dir, name)
	for i := 2; ; i++ {
		file, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
		if errors.Is(err, fs.ErrExist) {
			path = filepath.Join(dir, fmt.Sprintf("%s (%d)%s", strings.TrimSuffix(name, extension), i, extension))
			continue
		}
		if err != nil {
			return "", err
		}
		err = s.app.client.Download(s.app.ctx, source, s.token, file)
		if closeErr := file.Close(); err == nil {
			err = closeErr
		}
		if err != nil {
			os.Remove(path)
		}
		return path, err
	}
}

func runDelete(a *app, f *flags, args []string) error {
	if len(args) == 0 {
		return usageError{"which email? Give its id from: kekmail inbox"}
	}
	for _, id := range args {
		if !messageID.MatchString(id) {
			return usageError{fmt.Sprintf("%q is not a message id", id)}
		}
	}
	s, err := a.open(f.address)
	if err != nil {
		return err
	}
	raw, _, err := s.call(http.MethodPost, "/messages/delete", map[string]any{"ids": args})
	if err != nil {
		return err
	}
	var result struct {
		IDs     []string `json:"message_ids"`
		Deleted int      `json:"deleted"`
	}
	if err := json.Unmarshal(raw, &result); err != nil {
		return err
	}
	if len(result.IDs)+result.Deleted == 0 {
		return nothingError{"no email with that id"}
	}
	a.note("%d moved to the trash, %d deleted for good.", len(result.IDs), result.Deleted)
	return nil
}

func runAddress(a *app, f *flags, args []string) error {
	if err := maxArgs(args, 0); err != nil {
		return err
	}
	s, err := a.open(f.address)
	if err != nil {
		return err
	}
	if s.address == "" {
		raw, _, err := s.call(http.MethodGet, "/mailbox", nil)
		if err != nil {
			return err
		}
		var m opened
		if err := json.Unmarshal(raw, &m); err != nil {
			return err
		}
		s.address = m.Address
	}
	address := s.address
	if tag := strings.TrimPrefix(f.str("tag"), "+"); tag != "" {
		if len(tag) > 40 || strings.Trim(strings.ToLower(tag), "abcdefghijklmnopqrstuvwxyz0123456789._-") != "" {
			return usageError{"a tag has at most 40 letters, digits, dots, dashes or underscores"}
		}
		name, host, _ := strings.Cut(address, "@")
		address = name + "+" + strings.ToLower(tag) + "@" + host
	}
	fmt.Fprintln(a.out, cleanLine(address))
	return nil
}

func runList(a *app, f *flags, args []string) error {
	if err := maxArgs(args, 0); err != nil {
		return err
	}
	data, err := a.store.Load()
	if err != nil {
		return err
	}
	type item struct {
		Address  string `json:"address"`
		Current  bool   `json:"current"`
		Password string `json:"password,omitempty"`
		Role     string `json:"role,omitempty"`
		Project  string `json:"project,omitempty"`
	}
	list := []item{}
	for _, m := range data.Mailboxes {
		i := item{Address: m.Address, Current: m.Address == data.Current, Role: m.Role, Project: m.Project}
		if f.on("passwords") {
			i.Password = m.Password
		}
		list = append(list, i)
	}
	if f.json {
		return a.printJSON(list, false)
	}
	if len(list) == 0 {
		a.note("No addresses yet. Make one with: kekmail new")
	}
	for _, i := range list {
		mark := " "
		if i.Current {
			mark = "*"
		}
		fmt.Fprintln(a.out, strings.TrimRight(mark+" "+cleanLine(i.Address)+label(i.Role, i.Project)+"  "+cleanLine(i.Password), " "))
	}
	return nil
}

func runUse(a *app, _ *flags, args []string) error {
	if len(args) != 1 {
		return usageError{"which address? See: kekmail list"}
	}
	s, err := a.open(args[0])
	if err != nil {
		return err
	}
	address := s.address
	if err := a.store.Update(func(d *store.Data) { d.Current = address }); err != nil {
		return err
	}
	fmt.Fprintln(a.out, address)
	return nil
}

func runLogin(a *app, f *flags, args []string) error {
	if len(args) != 1 || !strings.Contains(args[0], "@") {
		return usageError{"give the whole address: kekmail login name@domain"}
	}
	password := a.getenv("KEKMAIL_PASSWORD")
	switch {
	case password != "":
	case f.on("password-stdin"):
		line, err := bufio.NewReader(a.in).ReadString('\n')
		if err != nil && line == "" {
			return errors.New("there is no password on standard input")
		}
		password = strings.TrimRight(line, "\r\n")
	case a.inTTY:
		fmt.Fprint(a.err, "Password: ")
		typed, err := term.ReadPassword(int(os.Stdin.Fd()))
		fmt.Fprintln(a.err)
		if err != nil {
			return err
		}
		password = string(typed)
	default:
		return usageError{"set KEKMAIL_PASSWORD or use --password-stdin"}
	}
	raw, _, err := a.client.Call(a.ctx, http.MethodPost, "/token", "", map[string]string{"address": args[0], "password": password})
	if err != nil {
		return err
	}
	m := opened{Address: args[0]}
	if err := json.Unmarshal(raw, &m); err != nil {
		return err
	}
	m.Password = password
	if err := a.save(m); err != nil {
		return err
	}
	fmt.Fprintln(a.out, cleanLine(m.Address))
	return nil
}

// savedAddress is the address in args, or the current one.
func (a *app) savedAddress(args []string) (*session, error) {
	if err := maxArgs(args, 1); err != nil {
		return nil, err
	}
	name := first(args)
	if name == "" {
		data, err := a.store.Load()
		if err != nil {
			return nil, err
		}
		if name = data.Current; name == "" {
			return nil, errors.New("there is no address to remove")
		}
	}
	return a.open(name)
}

func runForget(a *app, _ *flags, args []string) error {
	s, err := a.savedAddress(args)
	if err != nil {
		return err
	}
	if err := a.store.Update(func(d *store.Data) { d.Remove(s.address) }); err != nil {
		return err
	}
	if s.password == "" {
		a.note("Removed %s from this computer. It is still in your account.", s.address)
		return nil
	}
	a.note("Removed %s from this computer. It keeps receiving mail. Its password was: %s", s.address, cleanLine(s.password))
	return nil
}

func runDestroy(a *app, f *flags, args []string) error {
	s, err := a.savedAddress(args)
	if err != nil {
		return err
	}
	if !f.on("yes") {
		if !a.inTTY {
			return usageError{"add --yes to delete an address from a script"}
		}
		fmt.Fprintf(a.err, "Delete %s and all its mail? This can't be undone. [y/N] ", s.address)
		answer, _ := bufio.NewReader(a.in).ReadString('\n')
		if answer = strings.ToLower(strings.TrimSpace(answer)); answer != "y" && answer != "yes" {
			return errors.New("nothing was deleted")
		}
	}
	if _, _, err := s.call(http.MethodDelete, "/mailbox", nil); err != nil {
		var refused *api.Error
		if errors.As(err, &refused) {
			return fmt.Errorf("%w To only remove it here: kekmail forget %s", err, s.address)
		}
		return err
	}
	if err := a.store.Update(func(d *store.Data) { d.Remove(s.address) }); err != nil {
		return err
	}
	a.note("Deleted %s.", s.address)
	return nil
}

func runDomains(a *app, f *flags, args []string) error {
	if err := maxArgs(args, 0); err != nil {
		return err
	}
	list, raw, err := a.domains()
	if err != nil {
		return err
	}
	if f.json {
		return a.printJSON(raw, false)
	}
	for _, d := range list {
		note := ""
		if d.Type != "official" {
			note = "  (added by a user, not run by KekMail)"
		}
		fmt.Fprintln(a.out, cleanLine(d.Name)+note)
	}
	return nil
}

func first(args []string) string {
	if len(args) == 0 {
		return ""
	}
	return args[0]
}
