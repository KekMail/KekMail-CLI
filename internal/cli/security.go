package cli

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
)

type linkReport struct {
	URL    string `json:"url"`
	Label  string `json:"label"`
	Params []struct {
		Name  string `json:"name"`
		Value string `json:"value"`
		Kind  string `json:"kind"`
		Weak  bool   `json:"weak"`
		Note  string `json:"note"`
	} `json:"params"`
}

func runLinks(a *app, f *flags, args []string) error {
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
	raw, _, err := s.call(http.MethodGet, "/messages/"+id+"/analysis", nil)
	if err != nil {
		return err
	}
	var report struct {
		Links json.RawMessage `json:"link_list"`
	}
	var links []linkReport
	if err := json.Unmarshal(raw, &report); err != nil {
		return err
	}
	if err := json.Unmarshal(report.Links, &links); err != nil {
		return err
	}
	if f.json {
		return a.printJSON(report.Links, false)
	}
	if len(links) == 0 {
		return nothingError{"this email has no web links"}
	}
	for _, link := range links {
		fmt.Fprintln(a.out, cleanLine(link.URL))
		if f.on("plain") {
			continue
		}
		for _, p := range link.Params {
			name := cleanLine(p.Name)
			if name == "" {
				name = "(path)"
			}
			mark := " "
			if p.Weak {
				mark = "!"
			}
			fmt.Fprintf(a.out, "  %s %s = %s  [%s]\n", mark, name, shorten(cleanLine(p.Value), 100), p.Kind)
			if p.Note != "" {
				fmt.Fprintf(a.out, "      %s\n", cleanLine(p.Note))
			}
		}
	}
	return nil
}

// runCompare compares two emails. Without ids: the newest one with a code or link, and the one
// before it from the same sender, or with --with the newest one of that sender at the other address.
func runCompare(a *app, f *flags, args []string) error {
	if err := maxArgs(args, 2); err != nil {
		return err
	}
	for _, id := range args {
		if !messageID.MatchString(id) {
			return usageError{"that is not a message id. See: kekmail inbox"}
		}
	}
	s, err := a.open(f.address)
	if err != nil {
		return err
	}
	other := s
	var headers []string
	if name := f.str("with"); name != "" {
		if other, err = a.open(name); err != nil {
			return err
		}
		// A request that opens the other address first, so its token is a working one.
		if _, _, err := other.call(http.MethodGet, "/mailbox", nil); err != nil {
			return err
		}
		headers = []string{"X-Other-Token", other.token}
	}
	if len(args) < 2 {
		if args, err = pairToCompare(s, other, first(args)); err != nil {
			return err
		}
	}
	raw, _, err := s.call(http.MethodGet, "/messages/"+args[0]+"/compare/"+args[1], nil, headers...)
	if err != nil {
		return err
	}
	if f.json {
		return a.printJSON(raw, false)
	}
	var result struct {
		Messages []message `json:"messages"`
		Items    []struct {
			Where    string   `json:"where"`
			A        string   `json:"a"`
			B        string   `json:"b"`
			Level    string   `json:"level"`
			Findings []string `json:"findings"`
		} `json:"items"`
		Summary string `json:"summary"`
	}
	if err := json.Unmarshal(raw, &result); err != nil {
		return err
	}
	for _, m := range result.Messages {
		fmt.Fprintf(a.out, "%s  %s  %s  %s\n", m.ID, m.CreatedAt.Local().Format("Jan 02 15:04:05"), cleanLine(m.Address), cleanLine(m.Subject))
	}
	for _, item := range result.Items {
		fmt.Fprintf(a.out, "\n%s  [%s]\n  %s\n  %s\n", cleanLine(item.Where), strings.ToUpper(cleanLine(item.Level)), cleanLine(item.A), cleanLine(item.B))
		for _, finding := range item.Findings {
			fmt.Fprintf(a.out, "    %s\n", cleanLine(finding))
		}
	}
	fmt.Fprintf(a.out, "\n%s\n", cleanLine(result.Summary))
	return nil
}

func pairToCompare(s, other *session, id string) ([]string, error) {
	var from string
	if id != "" {
		m, err := s.read(id)
		if err != nil {
			return nil, err
		}
		from = m.FromAddress
	} else {
		messages, _, err := s.list(url.Values{"has_code": {"1"}})
		if err != nil {
			return nil, err
		}
		if len(messages) == 0 {
			return nil, nothingError{"no email with a code or link yet"}
		}
		id, from = messages[0].ID, messages[0].FromAddress
	}
	messages, _, err := other.list(url.Values{"has_code": {"1"}, "from": {from}})
	if err != nil {
		return nil, err
	}
	for _, m := range messages {
		if m.ID != id {
			return []string{id, m.ID}, nil
		}
	}
	return nil, nothingError{"there is no second email with a code or link from " + from}
}
