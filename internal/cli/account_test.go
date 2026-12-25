package cli

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// accountAPI answers for an account with one project of two addresses. Mailbox tokens are "T-" and
// the address's id; the token of m2 stops working once.
type accountAPI struct {
	expired bool
	opened  int
	compare string
}

func (f *accountAPI) serve(w http.ResponseWriter, r *http.Request) {
	ok := func(data any) { json.NewEncoder(w).Encode(map[string]any{"success": true, "data": data}) }
	refuse := func(status int, text string) {
		w.WriteHeader(status)
		json.NewEncoder(w).Encode(map[string]any{"success": false, "error": text})
	}
	token := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
	mail := func(id, address string) map[string]any {
		return map[string]any{"id": id, "from_address": "shop@example.com", "subject": "Reset", "code": "1234", "is_seen": 0,
			"created_at": "2026-12-25T10:00:00Z", "address": address, "mailbox_tag": "Victim"}
	}
	route := r.Method + " " + r.URL.Path
	switch route {
	case "POST /account/token":
		var body map[string]string
		json.NewDecoder(r.Body).Decode(&body)
		if body["account_number"] != "1111 2222 3333 4444" {
			refuse(401, "No account has that number.")
			return
		}
		ok(map[string]any{"token": "ACC"})
		return
	}
	if strings.HasPrefix(r.URL.Path, "/account") {
		if token != "ACC" {
			refuse(401, "You are signed out of your account.")
			return
		}
		switch route {
		case "GET /account":
			ok(map[string]any{"number_last4": "4444", "projects": []any{map[string]any{"project_id": "p1", "name": "Shop"}}, "mailboxes": []any{
				map[string]any{"mailbox_id": "m2", "address": "eva@kekmail.com", "tag": "Victim", "project_id": "p1", "unread_count": 1},
				map[string]any{"mailbox_id": "m1", "address": "jan@kekmail.com", "tag": "Attacker", "project_id": "p1"}}})
		case "POST /account/mailboxes":
			var body map[string]any
			json.NewDecoder(r.Body).Decode(&body)
			if body["project_id"] != "p1" || body["tag"] != "Attacker" {
				refuse(422, "wrong project or tag")
				return
			}
			ok(map[string]any{"address": "jan@kekmail.com", "password": "secret", "token": "T-m1", "mailbox_id": "m1"})
		case "POST /account/mailboxes/m2/open":
			f.opened++
			f.expired = f.opened == 1
			ok(map[string]any{"address": "eva@kekmail.com", "token": "T-m2"})
		case "GET /account/messages":
			if r.URL.Query().Get("project_id") != "p1" {
				refuse(404, "Project not found.")
				return
			}
			ok(map[string]any{"messages": []any{mail("Aa1", "eva@kekmail.com")}})
		default:
			ok(nil)
		}
		return
	}
	if token == "T-m2" && f.expired {
		f.expired = false
		refuse(401, "Your token is no longer valid.")
		return
	}
	switch {
	case r.URL.Path == "/messages":
		ok(map[string]any{"messages": []any{mail(map[string]string{"T-m1": "Bb2", "T-m2": "Aa1"}[token], "")}})
	case strings.HasSuffix(r.URL.Path, "/analysis"):
		ok(map[string]any{"link_list": []any{map[string]any{"url": "https://shop.example/r?token=\u001b[31m12", "params": []any{
			map[string]any{"name": "token", "value": "12", "kind": "number", "weak": true, "note": "2 digits"}}}}})
	case strings.Contains(r.URL.Path, "/compare/"):
		f.compare = r.URL.Path + " " + r.Header.Get("X-Other-Token")
		ok(map[string]any{"messages": []any{mail("Aa1", "eva@kekmail.com"), mail("Bb2", "jan@kekmail.com")}, "summary": "1 value looks predictable or reused.",
			"items": []any{map[string]any{"where": "Code", "a": "1234", "b": "1235", "level": "weak", "findings": []string{"The codes are only 1 apart."}}}})
	default:
		ok(map[string]any{"address": "x@kekmail.com"})
	}
}

func TestAccountProjectsAndCompare(t *testing.T) {
	f := &accountAPI{}
	server := httptest.NewServer(http.HandlerFunc(f.serve))
	defer server.Close()
	r := &runner{t, map[string]string{"KEKMAIL_API": server.URL, "KEKMAIL_CONFIG_DIR": t.TempDir()}}

	r.want(exitError, "", "projects")
	r.want(exitError, "", "new", "--project", "Shop")
	r.want(exitNothing, "", "account")
	r.want(exitUsage, "", "account", "login")
	r.env["KEKMAIL_ACCOUNT"] = "1111 2222 3333 4445"
	r.want(exitError, "", "account", "login")
	r.env["KEKMAIL_ACCOUNT"] = "1111 2222 3333 4444"
	r.want(exitOK, "", "account", "login")
	r.want(exitOK, "Account ending in 4444: 2 addresses, 1 projects\n", "account")
	r.want(exitOK, "Shop\n  eva@kekmail.com  [Victim]  1 unread\n  jan@kekmail.com  [Attacker]\n", "projects")
	// The project keeps the name it has.
	r.want(exitOK, "jan@kekmail.com\n", "new", "--project", "shop", "--role", "Attacker")
	r.want(exitOK, "* jan@kekmail.com  [Attacker]  Shop\n", "list")
	// The victim isn't saved here: the account opens it, and again when its token stops working.
	r.want(exitOK, "1234\n", "code", "-a", "victim")
	if f.opened != 2 {
		t.Errorf("opened %d times", f.opened)
	}
	r.want(exitOK, "* jan@kekmail.com  [Attacker]  Shop\n  eva@kekmail.com  [Victim]  Shop\n", "list")
	r.want(exitError, "", "inbox", "--project", "Other")
	r.want(exitUsage, "", "inbox", "--project", "Shop", "-a", "victim")
	if code, out, _ := r.try("inbox", "--project", "shop"); code != exitOK || !strings.Contains(out, "[Victim]") {
		t.Errorf("inbox of a project: %d %q", code, out)
	}
	r.want(exitOK, "https://shop.example/r?token=[31m12\n  ! token = 12  [number]\n      2 digits\n", "links")
	r.want(exitOK, "https://shop.example/r?token=[31m12\n", "links", "--plain")
	if code, out, _ := r.try("compare", "--with", "victim"); code != exitOK || !strings.Contains(out, "Code  [WEAK]\n  1234\n  1235\n    The codes are only 1 apart.") {
		t.Errorf("compare: %d %q", code, out)
	}
	if f.compare != "/messages/Bb2/compare/Aa1 T-m2" {
		t.Errorf("compared %q", f.compare)
	}
	r.want(exitNothing, "", "compare") // only one email here
	r.want(exitUsage, "", "compare", "Aa1", "../x")
	r.want(exitOK, "", "account", "logout")
	r.want(exitError, "", "projects")
	r.want(exitOK, "eva@kekmail.com\n", "use", "eva")
}
