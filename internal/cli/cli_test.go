package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/KekMail/KekMail-CLI/internal/store"
)

// fakeAPI answers like api.kekmail.com for one address.
type fakeAPI struct {
	sync.Mutex
	*httptest.Server
	token    string
	messages []map[string]any
	fail     int // the next requests for messages fail with this status, failures times
	failures int
	arrived  chan struct{}
	streams  chan struct{}
	deleted  []any
}

func newFakeAPI(t *testing.T) *fakeAPI {
	f := &fakeAPI{token: "T1", arrived: make(chan struct{}, 10), streams: make(chan struct{}, 10)}
	f.Server = httptest.NewServer(http.HandlerFunc(f.serve))
	t.Cleanup(func() { f.CloseClientConnections(); f.Close() })
	return f
}

func (f *fakeAPI) add(id, subject, code string, age time.Duration) {
	f.Lock()
	defer f.Unlock()
	m := map[string]any{"id": id, "from_address": "shop@example.com", "from_name": "Shop", "subject": subject, "code": nil, "link": nil,
		"is_seen": 0, "spam": false, "created_at": time.Now().Add(-age).UTC().Format(time.RFC3339), "text_body": "Hello " + subject,
		"attachments": []map[string]any{{"attachment_id": "At1", "filename": "../../evil.txt", "size_bytes": 4}}}
	if code != "" {
		m["code"] = code
	}
	f.messages = append([]map[string]any{m}, f.messages...)
}

func (f *fakeAPI) serve(w http.ResponseWriter, r *http.Request) {
	reply := func(status int, value map[string]any) {
		w.WriteHeader(status)
		json.NewEncoder(w).Encode(value)
	}
	ok := func(data any) { reply(200, map[string]any{"success": true, "data": data}) }
	if r.URL.Path == "/events" {
		w.WriteHeader(200)
		w.(http.Flusher).Flush()
		f.streams <- struct{}{}
		for {
			select {
			case <-r.Context().Done():
				return
			case <-f.arrived:
				fmt.Fprint(w, "event: message\ndata: {}\n\n")
				w.(http.Flusher).Flush()
			}
		}
	}
	f.Lock()
	defer f.Unlock()
	switch r.Method + " " + r.URL.Path {
	case "POST /mailboxes":
		ok(map[string]any{"address": "me@kekmail.com", "password": "secret", "token": f.token})
		return
	case "POST /token":
		ok(map[string]any{"address": "me@kekmail.com", "token": f.token})
		return
	}
	if r.Header.Get("Authorization") != "Bearer "+f.token {
		reply(401, map[string]any{"success": false, "error": "Your token is no longer valid."})
		return
	}
	switch {
	case r.URL.Path == "/messages":
		if f.failures > 0 {
			f.failures--
			reply(f.fail, map[string]any{"success": false, "error": "Too many requests."})
			return
		}
		list := []map[string]any{}
		for _, m := range f.messages {
			if r.URL.Query().Get("has_code") == "" || m["code"] != nil {
				list = append(list, m)
			}
		}
		ok(map[string]any{"messages": list})
	case r.URL.Path == "/messages/delete":
		var body struct{ IDs []any }
		json.NewDecoder(r.Body).Decode(&body)
		f.deleted = body.IDs
		ok(map[string]any{"message_ids": body.IDs, "deleted": 0})
	case strings.Contains(r.URL.Path, "/attachments/"):
		w.Write([]byte("data"))
	case strings.HasPrefix(r.URL.Path, "/messages/"):
		for _, m := range f.messages {
			if m["id"] == strings.TrimPrefix(r.URL.Path, "/messages/") {
				ok(m)
				return
			}
		}
		reply(404, map[string]any{"success": false, "error": "Message not found."})
	case r.Method == "DELETE" && r.URL.Path == "/mailbox":
		ok(nil)
	default:
		reply(404, map[string]any{"success": false, "error": "Not found."})
	}
}

type runner struct {
	t   *testing.T
	env map[string]string
}

func newRunner(t *testing.T, f *fakeAPI) *runner {
	return &runner{t, map[string]string{"KEKMAIL_API": f.URL, "KEKMAIL_CONFIG_DIR": t.TempDir()}}
}

func (r *runner) try(args ...string) (int, string, string) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	var out, errOut bytes.Buffer
	a := &app{ctx: ctx, in: strings.NewReader(""), out: &out, err: &errOut, getenv: func(k string) string { return r.env[k] }, version: "test"}
	code := a.main(args)
	return code, out.String(), errOut.String()
}

func (r *runner) want(code int, output string, args ...string) {
	r.t.Helper()
	gotCode, got, errOut := r.try(args...)
	if gotCode != code || got != output {
		r.t.Fatalf("kekmail %v: exit %d, output %q, errors %q; want exit %d, output %q", args, gotCode, got, errOut, code, output)
	}
}

func TestCodeGivesEachCodeOnce(t *testing.T) {
	f := newFakeAPI(t)
	r := newRunner(t, f)
	r.want(0, "me@kekmail.com\n", "new")
	r.want(3, "", "code")
	f.add("Old1", "old", "111111", time.Hour)
	r.want(3, "", "code", "--wait", "--timeout", "50ms") // too old
	r.want(0, "111111\n", "code")
	f.add("New1", "new", "222222", time.Minute)
	r.want(0, "222222\n", "code", "--wait")
	r.want(3, "", "code", "--wait", "--timeout", "50ms") // printed before
	r.want(0, "222222\n", "code")
}

func TestCodeWaitUsesTheLiveStream(t *testing.T) {
	f := newFakeAPI(t)
	r := newRunner(t, f)
	r.want(0, "me@kekmail.com\n", "new")
	go func() {
		<-f.streams
		time.Sleep(100 * time.Millisecond)
		f.add("New1", "new", "333333", 0)
		f.arrived <- struct{}{}
	}()
	start := time.Now()
	r.want(0, "333333\n", "code", "--wait", "--max-age", "0")
	if took := time.Since(start); took > 3*time.Second {
		t.Fatalf("took %s: found by polling, not by the stream", took)
	}
}

func TestWaitIgnoresMailThatWasThere(t *testing.T) {
	f := newFakeAPI(t)
	r := newRunner(t, f)
	r.want(0, "me@kekmail.com\n", "new")
	f.add("Old1", "old", "", 0)
	go func() {
		<-f.streams
		time.Sleep(100 * time.Millisecond)
		f.Lock()
		f.fail, f.failures = 429, 0
		f.Unlock()
		f.add("New1", "fresh", "", 0)
		f.arrived <- struct{}{}
	}()
	code, out, errOut := r.try("wait")
	if code != 0 || !strings.Contains(out, "Hello fresh") {
		t.Fatalf("exit %d, output %q, errors %q", code, out, errOut)
	}
}

func TestWaitSurvivesATemporaryError(t *testing.T) {
	f := newFakeAPI(t)
	r := newRunner(t, f)
	r.want(0, "me@kekmail.com\n", "new")
	go func() {
		<-f.streams
		time.Sleep(100 * time.Millisecond)
		f.Lock()
		f.fail, f.failures = 429, 1
		f.Unlock()
		f.arrived <- struct{}{}
		time.Sleep(200 * time.Millisecond)
		f.add("New1", "new", "444444", 0)
		f.arrived <- struct{}{}
	}()
	r.want(0, "444444\n", "code", "--wait")
}

func TestFreshTokenAfter401(t *testing.T) {
	f := newFakeAPI(t)
	r := newRunner(t, f)
	r.want(0, "me@kekmail.com\n", "new")
	f.add("New1", "new", "555555", 0)
	f.Lock()
	f.token = "T2"
	f.Unlock()
	r.want(0, "555555\n", "code")
	data, _ := (&store.Store{Path: filepath.Join(r.env["KEKMAIL_CONFIG_DIR"], "mailboxes.json")}).Load()
	if data.Mailboxes[0].Token != "T2" {
		t.Fatal("the fresh token isn't saved")
	}
}

func TestTokenFromEnvironment(t *testing.T) {
	f := newFakeAPI(t)
	r := newRunner(t, f)
	r.env["KEKMAIL_TOKEN"] = "T1"
	f.add("New1", "new", "666666", 0)
	r.want(0, "666666\n", "code")
	if _, err := os.Stat(filepath.Join(r.env["KEKMAIL_CONFIG_DIR"], "mailboxes.json")); err == nil {
		t.Fatal("a token from the environment must not be saved")
	}
}

func TestEmailCannotControlTheTerminal(t *testing.T) {
	f := newFakeAPI(t)
	r := newRunner(t, f)
	r.want(0, "me@kekmail.com\n", "new")
	f.add("Evil", "a\x1b]0;owned\x07b\u009b2J\u202egpj.exe\nFrom: fake", "", 0)
	for _, args := range [][]string{{"inbox"}, {"read"}, {"read", "--json"}, {"inbox", "--json"}} {
		code, out, _ := r.try(args...)
		if code != 0 || strings.ContainsAny(out, "\x1b\x07\u009b\u202e") {
			t.Errorf("%v: exit %d, unsafe output %q", args, code, out)
		}
		if strings.Contains(strings.SplitN(out, "\n\n", 2)[0], "\nFrom: fake") {
			t.Errorf("%v: a subject made its own line", args)
		}
	}
	_, out, _ := r.try("read", "--json")
	var m struct{ Subject string }
	if json.Unmarshal([]byte(out), &m) != nil || !strings.Contains(m.Subject, "\u009b") {
		t.Error("JSON must keep the exact text, escaped")
	}
}

func TestDownloadStaysInTheFolder(t *testing.T) {
	f := newFakeAPI(t)
	r := newRunner(t, f)
	r.want(0, "me@kekmail.com\n", "new")
	f.add("New1", "new", "", 0)
	dir := t.TempDir()
	r.want(0, filepath.Join(dir, "evil.txt")+"\n", "download", "--dir", dir)
	r.want(0, filepath.Join(dir, "evil (2).txt")+"\n", "download", "New1", "--dir", dir)
}

func TestUsage(t *testing.T) {
	f := newFakeAPI(t)
	r := newRunner(t, f)
	r.want(2, "", "nonsense")
	r.want(2, "", "code", "--nonsense")
	r.want(1, "", "code") // no address yet
	r.want(0, "me@kekmail.com\n", "new")
	r.want(2, "", "read", "../mailbox")
	r.want(2, "", "destroy")
	r.want(0, "me+shop@kekmail.com\n", "address", "--tag", "Shop")
	r.want(0, "* me@kekmail.com\n", "list")
	r.want(0, "", "destroy", "me", "--yes")
	r.want(0, "", "list")
	for _, c := range commands() {
		if code, out, _ := r.try(c.name, "--help"); code != 0 || !strings.Contains(out, "Usage: kekmail "+c.name) {
			t.Errorf("no help for %s", c.name)
		}
	}
	r.env["KEKMAIL_API"] = "http://example.com"
	r.want(1, "", "domains")
}

func TestSafeFilename(t *testing.T) {
	for name, want := range map[string]string{
		"report.pdf": "report.pdf", "../../.ssh/authorized_keys": "authorized_keys", `C:\x\a.exe`: "a.exe", "..": "attachment",
		"": "attachment", ".bashrc": "bashrc", "con.txt": "_con.txt", "a\x00b\u202etxt": "abtxt", "a:b?.txt": "a_b_.txt", "x/": "attachment",
	} {
		if got := safeFilename(name); got != want {
			t.Errorf("safeFilename(%q) = %q, want %q", name, got, want)
		}
	}
	if long := safeFilename(strings.Repeat("é", 300) + ".pdf"); len(long) > 150 || !strings.HasSuffix(long, ".pdf") {
		t.Errorf("long name became %q", long)
	}
}

func TestHTMLText(t *testing.T) {
	got := htmlText("<style>p{}</style><p>Hi &amp; welcome</p><p><a class=x href=\"https://example.com/?a=1&amp;b=2\">Confirm</a></p>")
	if want := "Hi & welcome\nConfirm <https://example.com/?a=1&b=2>"; got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}

func TestDuration(t *testing.T) {
	for text, want := range map[string]time.Duration{"0": 0, "30s": 30 * time.Second, "2h": 2 * time.Hour, "7d": 168 * time.Hour} {
		if got, err := duration(text); err != nil || got != want {
			t.Errorf("duration(%q) = %s, %v", text, got, err)
		}
	}
	for _, text := range []string{"", "x", "-5m", "5", "-1d"} {
		if _, err := duration(text); err == nil {
			t.Errorf("duration(%q) must fail", text)
		}
	}
}
