// Package cli is the kekmail command line.
package cli

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"runtime"
	"runtime/debug"
	"strconv"
	"strings"
	"syscall"
	"time"

	"golang.org/x/term"

	"github.com/KekMail/KekMail-CLI/internal/api"
	"github.com/KekMail/KekMail-CLI/internal/store"
)

// Exit codes, also in the README: scripts rely on them.
const (
	exitOK      = 0
	exitError   = 1
	exitUsage   = 2
	exitNothing = 3 // no such email yet, or the wait timed out
	exitStopped = 130
)

type usageError struct{ message string }

func (e usageError) Error() string { return e.message }

type nothingError struct{ message string }

func (e nothingError) Error() string { return e.message }

type app struct {
	ctx     context.Context
	in      io.Reader
	out     io.Writer
	err     io.Writer
	outTTY  bool
	inTTY   bool
	getenv  func(string) string
	version string
	client  *api.Client
	store   *store.Store
}

type command struct {
	name    string
	args    string
	summary string
	run     func(*app, *flags, []string) error
	// setup declares the flags.
	setup func(*flags)
}

// Main runs the program and returns its exit code.
func Main(version string, args []string) int {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	a := &app{
		ctx: ctx, in: os.Stdin, out: os.Stdout, err: os.Stderr, getenv: os.Getenv, version: buildVersion(version),
		outTTY: term.IsTerminal(int(os.Stdout.Fd())), inTTY: term.IsTerminal(int(os.Stdin.Fd())),
	}
	return a.main(args)
}

// buildVersion is the release's version, or the one "go install" recorded.
func buildVersion(version string) string {
	if version != "" {
		return version
	}
	if info, ok := debug.ReadBuildInfo(); ok && info.Main.Version != "" && info.Main.Version != "(devel)" {
		return strings.TrimPrefix(info.Main.Version, "v")
	}
	return "dev"
}

func (a *app) main(args []string) int {
	err := a.run(args)
	var usage usageError
	var nothing nothingError
	switch {
	case err == nil:
		return exitOK
	case a.ctx.Err() != nil:
		return exitStopped
	case errors.As(err, &usage):
		fmt.Fprintln(a.err, "kekmail: "+cleanLine(usage.message))
		return exitUsage
	case errors.As(err, &nothing):
		fmt.Fprintln(a.err, "kekmail: "+cleanLine(nothing.message))
		return exitNothing
	}
	fmt.Fprintln(a.err, "kekmail: "+cleanLine(err.Error()))
	return exitError
}

func (a *app) run(args []string) error {
	if len(args) == 0 {
		a.help()
		return nil
	}
	name, rest := args[0], args[1:]
	switch name {
	case "help", "-h", "--help":
		if len(rest) > 0 {
			if c := findCommand(rest[0]); c != nil {
				a.commandHelp(c)
				return nil
			}
		}
		a.help()
		return nil
	case "version", "-v", "--version":
		fmt.Fprintf(a.out, "kekmail %s (%s/%s)\n", a.version, runtime.GOOS, runtime.GOARCH)
		return nil
	}
	c := findCommand(name)
	if c == nil {
		return usageError{fmt.Sprintf("there is no command %q. See: kekmail help", name)}
	}
	f := newFlags(c)
	positional, err := f.parse(rest)
	if errors.Is(err, flag.ErrHelp) {
		a.commandHelp(c)
		return nil
	}
	if err != nil {
		return usageError{err.Error() + ". See: kekmail help " + c.name}
	}
	if err := a.connect(); err != nil {
		return err
	}
	return c.run(a, f, positional)
}

func (a *app) connect() error {
	base := a.getenv("KEKMAIL_API")
	if base == "" {
		base = api.DefaultBase
	}
	var err error
	if a.client, err = api.New(base, "KekMail-CLI/"+a.version+" ("+runtime.GOOS+")"); err != nil {
		return err
	}
	a.store, err = store.Open(a.getenv("KEKMAIL_CONFIG_DIR"))
	return err
}

// note prints a hint for people. Scripts read stdout, so hints never go there.
func (a *app) note(format string, values ...any) {
	fmt.Fprintf(a.err, format+"\n", values...)
}

func (a *app) printJSON(value any, compact bool) error {
	raw, ok := value.(json.RawMessage)
	if !ok {
		var err error
		if raw, err = json.Marshal(value); err != nil {
			return err
		}
	}
	_, err := fmt.Fprintln(a.out, cleanJSON(raw, compact))
	return err
}

// ---------------------------------------------------------------------------
// Flags: --name or -name, before or after the other arguments.
// ---------------------------------------------------------------------------

type flags struct {
	*flag.FlagSet
	address string
	json    bool
}

func newFlags(c *command) *flags {
	f := &flags{FlagSet: flag.NewFlagSet(c.name, flag.ContinueOnError)}
	f.SetOutput(io.Discard)
	f.Usage = func() {}
	if c.setup != nil {
		c.setup(f)
	}
	return f
}

func (f *flags) withAddress() {
	f.StringVar(&f.address, "address", "", "use this saved `address` (or its first letters) instead of the current one; short: -a")
	f.StringVar(&f.address, "a", "", "")
}

func (f *flags) withJSON() {
	f.BoolVar(&f.json, "json", false, "print JSON")
}

func (f *flags) parse(args []string) ([]string, error) {
	var positional []string
	for {
		if err := f.Parse(args); err != nil {
			return nil, err
		}
		rest := f.Args()
		if len(rest) == 0 {
			return positional, nil
		}
		// After "--" everything is an argument.
		if used := len(args) - len(rest); used > 0 && args[used-1] == "--" {
			return append(positional, rest...), nil
		}
		positional = append(positional, rest[0])
		args = rest[1:]
	}
}

func (f *flags) str(name string) string { return f.Lookup(name).Value.String() }
func (f *flags) on(name string) bool    { return f.str(name) == "true" }

// duration reads 30s, 5m, 2h or 1d.
func duration(s string) (time.Duration, error) {
	if days, ok := strings.CutSuffix(s, "d"); ok {
		if n, err := strconv.Atoi(days); err == nil && n >= 0 && n <= 3650 {
			return time.Duration(n) * 24 * time.Hour, nil
		}
	} else if d, err := time.ParseDuration(s); err == nil && d >= 0 {
		return d, nil
	} else if s == "0" {
		return 0, nil
	}
	return 0, usageError{fmt.Sprintf("%q is not a time. Use for example 30s, 5m, 2h or 1d", s)}
}

func maxArgs(args []string, max int) error {
	if len(args) > max {
		return usageError{fmt.Sprintf("too many arguments: %q", args[max])}
	}
	return nil
}

func (a *app) help() {
	fmt.Fprint(a.out, "Temporary email in your terminal. https://kekmail.com\n\nUsage: kekmail <command> [options]\n\n")
	for _, c := range commands() {
		fmt.Fprintf(a.out, "  %-28s %s\n", strings.TrimSpace(c.name+" "+c.args), c.summary)
	}
	fmt.Fprintf(a.out, "  %-28s %s\n", "version", "Show the version")
	fmt.Fprint(a.out, `
Example:
  kekmail new                  make an address, then sign up somewhere with it
  kekmail code --wait          print the verification code when it arrives

Options of a command: kekmail help <command>
`)
}

func (a *app) commandHelp(c *command) {
	fmt.Fprintf(a.out, "%s.\n\nUsage: kekmail %s\n", c.summary, strings.Join(strings.Fields(c.name+" "+c.args+" [options]"), " "))
	first := true
	newFlags(c).VisitAll(func(option *flag.Flag) {
		if option.Usage == "" {
			return
		}
		if first {
			fmt.Fprint(a.out, "\nOptions:\n")
			first = false
		}
		value, usage := flag.UnquoteUsage(option)
		if option.DefValue != "" && option.DefValue != "false" {
			usage += " (default " + option.DefValue + ")"
		}
		fmt.Fprintf(a.out, "  %-24s %s\n", strings.TrimSpace("--"+option.Name+" "+value), usage)
	})
}
