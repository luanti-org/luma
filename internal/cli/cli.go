// Package cli runs non-interactive luma commands, in the form <noun> <verb> [flags] or <command> [flags].
package cli

import (
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"os"
	"slices"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/mattn/go-isatty"
	"github.com/spf13/pflag"

	"github.com/luanti-org/luma/internal/contentdb"
	"github.com/luanti-org/luma/internal/engine"
)

const (
	exitOK    = 0
	exitError = 1
	exitUsage = 2
)

const cdbRequestTimeout = 30 * time.Second

// DetectFunc finds the Luanti install, with the same results as engine.Detect.
type DetectFunc func() (info engine.Info, warn, fatal error)

type ctx struct {
	eng    engine.Info
	detect DetectFunc // nil once eng is set
	cdb    *contentdb.Client
	world  WorldFlag
	target *worldTarget
	stdout io.Writer
	stderr io.Writer

	stdin       io.Reader
	interactive bool // stdin is a terminal, so the user can be asked to confirm

	cmdName string // e.g. "mods update" or "install"
	cmd     verb
	noWorld bool
}

type handler func(c *ctx, args []string) int

type verb struct {
	usage   string // what follows "luma <noun> <verb>" or "luma <command>", usually flags and params: "[-n] [name...]"
	summary string
	run     handler
}

type noun struct {
	summary string
	noWorld bool
	verbs   map[string]verb
}

// commands is the registry of every noun and its verbs. Add new commands here and help picks them up.
// Each verb's handler parses its own flags from args, so nothing else in this file needs to change.
var commands = map[string]noun{
	"games": {
		summary: "manage installed games",
		noWorld: true,
		verbs: map[string]verb{
			"list":     {"[--names]", "list installed games", gamesList},
			"outdated": {"[--names]", "list games with a newer release on ContentDB", gamesOutdated},
			"update":   {"[-n] [-x a,b] [id...]", "update the named games, or all outdated games if none are named", gamesUpdate},
		},
	},
	"mods": {
		summary: "manage installed mods",
		verbs: map[string]verb{
			"install-deps": {"[-n] [-y] [--optional] [--game id] name", "install the missing required dependencies of a mod, or its optional ones", modsInstallDeps},
			"list":         {"[--names]", "list installed mods", modsList},
			"list-deps":    {"[--names] [--optional] [--game id] name", "list the required or optional dependencies of a mod and whether they're installed", modsListDeps},
			"outdated":     {"[--names]", "list mods with a newer release on ContentDB", modsOutdated},
			"update":       {"[-n] [-y] [-x a,b] [--no-deps] [--game id] [name...]", "update the named mods, or all outdated mods if none are named, with any new dependencies", modsUpdate},
		},
	},
	"texturepacks": {
		summary: "manage installed texture packs",
		noWorld: true,
		verbs: map[string]verb{
			"list":     {"[--names]", "list installed texture packs", texturepacksList},
			"outdated": {"[--names]", "list texture packs with a newer release on ContentDB", texturepacksOutdated},
			"update":   {"[-n] [-x a,b] [name...]", "update the named texture packs, or all outdated texture packs if none are named", texturepacksUpdate},
		},
	},
	"worlds": {
		summary: "list worlds, show what they load, configure mods, and dump players or mod storage",
		verbs: map[string]verb{
			"dump": {"[-p] [-P name] [-m] [-M name] [-j] [name|path]", "dump a world's players or mod storage (at least one selector flag required)", worldsDump},
			"list": {"[--names]", "list worlds, marking the -w world", worldsList},
			"mods": {"[-e a,b] [-d a,b] [-n] [--no-deps] [name|path]", "list or enable/disable mods from mods/ for a world", worldsMods},
			"show": {"[name|path]", "show a world's game and the mods it loads, the -w world if none is named", worldsShow},
		},
	},
}

// topLevel holds the commands with no noun, for getting content of any type. Their names must not be nouns.
var topLevel = map[string]verb{
	"install": {"[-n] [-y] [-f] [--no-deps] [--game id] [-l path]... [--name name] [name|author/name...]",
		"install packages from ContentDB or local zips and folders, with the dependencies of mods", install},
	"search": {"[-t mod|game|txp] [--names] [-r] [word...]",
		"search ContentDB for packages compatible with the engine, or list them all if no words are given", search},
}

// aliases maps alternative noun names to their entry in commands, help lists only the latter
var aliases = map[string]string{
	"textures": "texturepacks",
}

// Command is a top-level command or command group, as listed in help
type Command struct {
	Name    string
	Summary string
}

// Commands returns the top-level commands and command groups in name order
func Commands() []Command {
	out := make([]Command, 0, len(commands)+len(topLevel))
	for name, n := range commands {
		out = append(out, Command{Name: name, Summary: n.summary})
	}
	for name, v := range topLevel {
		out = append(out, Command{Name: name, Summary: v.summary})
	}
	slices.SortFunc(out, func(a, b Command) int { return strings.Compare(a.Name, b.Name) })
	return out
}

// Run executes the command in args and returns the process exit code.
// detect runs only once a command has parsed its flags, so help and usage errors work outside an install.
func Run(args []string, detect DetectFunc, world WorldFlag, stdout, stderr io.Writer) int {
	cdb := contentdb.New("")
	cdb.HTTPClient = &http.Client{Timeout: cdbRequestTimeout} // don't share/mutate http.DefaultClient

	c := &ctx{detect: detect, cdb: cdb, world: world, stdout: stdout, stderr: stderr, stdin: os.Stdin}
	c.interactive = isatty.IsTerminal(os.Stdin.Fd()) || isatty.IsCygwinTerminal(os.Stdin.Fd())

	return c.run(args)
}

func (c *ctx) run(args []string) int {
	if len(args) == 0 {
		return c.usageErr("expected a command")
	}

	if v, ok := topLevel[args[0]]; ok {
		c.cmdName = args[0]
		c.cmd = v
		return v.run(c, args[1:])
	}

	nounName := args[0]
	if canonical, ok := aliases[nounName]; ok {
		nounName = canonical
	}

	n, ok := commands[nounName]
	if !ok {
		return c.usageErr("unknown command %q", nounName)
	}

	if len(args) == 1 {
		printNounHelp(c.stderr, nounName, n)
		return exitUsage
	}
	if args[1] == "-h" || args[1] == "--help" {
		printNounHelp(c.stderr, nounName, n)
		return exitOK
	}

	v, ok := n.verbs[args[1]]
	if !ok {
		fmt.Fprintf(c.stderr, "luma: unknown command %q\nRun 'luma %s --help' for its verbs.\n", nounName+" "+args[1], nounName)
		return exitUsage
	}

	c.cmdName = nounName + " " + args[1]
	c.cmd = v
	c.noWorld = n.noWorld

	return v.run(c, args[2:])
}

func printNounHelp(w io.Writer, name string, n noun) {
	fmt.Fprintf(w, "Usage: luma %s <verb> [flags]\n\nVerbs:\n", name)

	tw := tabwriter.NewWriter(w, 0, 0, 3, ' ', 0)
	for _, vn := range slices.Sorted(maps.Keys(n.verbs)) {
		fmt.Fprintf(tw, "  %s\t%s\n", vn, n.verbs[vn].summary)
	}
	tw.Flush()

	fmt.Fprintf(w, "\nRun 'luma %s <verb> --help' for its flags.\n", name)
}

// newFlagSet returns a flag set for the running command, with a usage built from its verb entry.
func (c *ctx) newFlagSet() *pflag.FlagSet {
	fs := pflag.NewFlagSet(c.cmdName, pflag.ContinueOnError)
	fs.Usage = func() {
		w := fs.Output()
		fmt.Fprintf(w, "Usage: luma %s %s\n\n%s\n", c.cmdName, c.cmd.usage, c.cmd.summary)
		if fs.HasFlags() {
			fmt.Fprintf(w, "\nFlags:\n")
			fs.PrintDefaults()
		}
	}
	return fs
}

func (c *ctx) usageErr(format string, a ...any) int {
	fmt.Fprintf(c.stderr, "luma: "+format+"\nRun 'luma --help' for usage.\n", a...)
	return exitUsage
}

func (c *ctx) err(format string, a ...any) int {
	fmt.Fprintf(c.stderr, "luma: "+format+"\n", a...)
	return exitError
}

// parseFlags parses a subcommand's flags and rejects positional args.
// done is true when the caller should return code immediately.
func (c *ctx) parseFlags(fs *pflag.FlagSet, args []string) (code int, done bool) {
	if code, done := c.parseOnly(fs, args); done {
		return code, true
	}

	if fs.NArg() > 0 {
		return c.usageErr("%s: unexpected arguments %q", fs.Name(), fs.Args()), true
	}

	return c.loadEngine()
}

// parseFlagsWithArgs is parseFlags for commands that take positional args, left in fs.Args().
func (c *ctx) parseFlagsWithArgs(fs *pflag.FlagSet, args []string) (code int, done bool) {
	if code, done := c.parseOnly(fs, args); done {
		return code, true
	}

	return c.loadEngine()
}

// loadEngine runs the engine detection once, printing its warning or fatal error.
func (c *ctx) loadEngine() (code int, done bool) {
	if c.detect == nil {
		return exitOK, false
	}

	eng, warn, fatal := c.detect()
	c.detect = nil
	if fatal != nil {
		fmt.Fprintln(c.stderr, "luma:", fatal)
		return exitError, true
	}
	if warn != nil {
		fmt.Fprintln(c.stderr, "luma: warning:", warn)
	}
	c.eng = eng

	return exitOK, false
}

func (c *ctx) parseOnly(fs *pflag.FlagSet, args []string) (code int, done bool) {
	fs.SetOutput(c.stderr)

	if err := CheckFlagStyle(fs, args); err != nil {
		return c.usageErr("%v", err), true
	}

	if err := fs.Parse(args); err != nil {
		if errors.Is(err, pflag.ErrHelp) {
			return exitOK, true
		}
		return c.usageErr("%s: %v", fs.Name(), err), true
	}

	if c.noWorld && c.world.Explicit {
		return c.usageErr("%s: -w can't be used here", fs.Name()), true
	}

	return exitOK, false
}

// CheckFlagStyle rejects "-word" and "-word=v" where word is a long flag of fs,
// which pflag would otherwise read as -w with the value "ord".
func CheckFlagStyle(fs *pflag.FlagSet, args []string) error {
	for _, a := range args {
		if a == "--" {
			break
		}
		if len(a) < 3 || a[0] != '-' || a[1] == '-' {
			continue
		}

		name, _, _ := strings.Cut(a[1:], "=")
		if name == "help" || fs.Lookup(name) != nil {
			return fmt.Errorf("use -%s, not %s", a, a)
		}
	}

	return nil
}
