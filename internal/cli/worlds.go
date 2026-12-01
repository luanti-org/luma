package cli

import (
	"cmp"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"slices"
	"strings"
	"text/tabwriter"

	"github.com/luanti-org/luma/internal/content"
	"github.com/luanti-org/luma/internal/engine"
)

// WorldFlag is the global -w/--world value, or WorldEnv's when -w isn't given.
type WorldFlag struct {
	Value    string
	Explicit bool // given as -w, not from engine.WorldEnv
}

func (f WorldFlag) origin() string {
	if f.Explicit {
		return "-w"
	}
	return engine.WorldEnv
}

func worldsList(c *ctx, args []string) int {
	fs := c.newFlagSet()
	namesOnly := fs.Bool("names", false, "print only world names, one per line")
	if code, done := c.parseFlags(fs, args); done {
		return code
	}

	worlds := c.listWorlds()

	if *namesOnly {
		for _, w := range worlds {
			fmt.Fprintln(c.stdout, w.Name)
		}
		return exitOK
	}

	// only an explicit -w marks a world, so a set LUMA_LUANTI_WORLD never changes the output
	selected := ""
	if c.world.Explicit {
		w, err := content.ResolveWorld(worlds, c.world.Value)
		if err != nil {
			return c.err("%s %s: %v", c.world.origin(), c.world.Value, err)
		}
		worlds = content.AddWorld(worlds, w, content.WorldFromFlag)
		selected = w.Path
	}

	if len(worlds) == 0 {
		fmt.Fprintln(c.stdout, "No worlds found.")
		return exitOK
	}

	tw := tabwriter.NewWriter(c.stdout, 0, 0, 2, ' ', 0)
	mark := func(path string) string {
		switch {
		case selected == "":
			return ""
		case path == selected:
			return "* "
		default:
			return "  "
		}
	}
	fmt.Fprintf(tw, "%sNAME\tGAMEID\tFOLDER\tSOURCE\tPATH\n", mark(""))
	for _, w := range worlds {
		fmt.Fprintf(tw, "%s%s\t%s\t%s\t%s\t%s\n", mark(w.Path), w.Name, w.GameID, w.Folder, w.Source, w.Path)
	}
	tw.Flush()

	return exitOK
}

func worldsShow(c *ctx, args []string) int {
	fs := c.newFlagSet()
	if code, done := c.parseFlagsWithArgs(fs, args); done {
		return code
	}
	if fs.NArg() > 1 {
		return c.usageErr("%s: expected at most one world, got %q", fs.Name(), fs.Args())
	}

	value, origin := c.world.Value, c.world.origin()
	if fs.NArg() == 1 {
		value, origin = fs.Arg(0), ""
	}
	if value == "" {
		return c.usageErr("%s: name a world, or use -w or %s", fs.Name(), engine.WorldEnv)
	}

	var worlds []content.ListedWorld
	if !content.IsWorldPath(value) {
		worlds = c.listWorlds()
	}
	w, err := content.ResolveWorld(worlds, value)
	if err != nil {
		if origin != "" {
			return c.err("%s %s: %v", origin, value, err)
		}
		return c.err("%v", err)
	}

	info, err := content.InspectWorld(w, c.eng.GamesDir, c.eng.ModsDir)
	if err != nil {
		return c.err("reading mods of %s: %v", w.Path, err)
	}

	printWorld(c.stdout, info)

	return exitOK
}

// worldTarget holds the resolved -w world for install and mods commands.
type worldTarget struct {
	info         content.WorldInfo
	loaded       map[string]content.ModSource // mod name -> winning source
	disabledMods map[string]bool              // mod names in global mods/ not loaded by the world
}

// useWorldTarget resolves an explicit -w world and redirects c.eng.ModsDir to its worldmods/.
// Returns true if -w was not given or resolution succeeded.
func (c *ctx) useWorldTarget() bool {
	if !c.world.Explicit {
		return true
	}

	var worlds []content.ListedWorld
	if !content.IsWorldPath(c.world.Value) {
		worlds = c.listWorlds()
	}
	w, err := content.ResolveWorld(worlds, c.world.Value)
	if err != nil {
		c.err("%s %s: %v", c.world.origin(), c.world.Value, err)
		return false
	}

	info, err := content.InspectWorld(w, c.eng.GamesDir, c.eng.ModsDir)
	if err != nil {
		c.err("reading mods of %s: %v", w.Path, err)
		return false
	}

	loaded := make(map[string]content.ModSource, len(info.Loaded.Mods))
	for _, m := range info.Loaded.Mods {
		loaded[m.Name] = m.Source
	}

	disabledMods := make(map[string]bool)
	if !info.HasEmbeddedGame && c.eng.ModsDir != "" {
		globalMods, err := content.ScanMods(c.eng.ModsDir)
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			c.err("scanning mods: %v", err)
			return false
		}
		for name := range content.ProvidedModNames(globalMods) {
			if _, ok := loaded[name]; !ok {
				disabledMods[name] = true
			}
		}
	}

	c.target = &worldTarget{
		info:         info,
		loaded:       loaded,
		disabledMods: disabledMods,
	}
	c.eng.ModsDir = info.WorldModsDir()

	return true
}

func (c *ctx) disabledModNames() map[string]bool {
	if c.target == nil {
		return nil
	}
	return c.target.disabledMods
}

// listWorlds scans the install's worlds, printing any warning.
func (c *ctx) listWorlds() []content.ListedWorld {
	worlds, warn := content.ListWorlds(c.eng.WorldsDirs, c.eng.DefaultWorldsDir(), c.eng.MapDir)
	if warn != nil {
		for _, line := range strings.Split(warn.Error(), "\n") {
			fmt.Fprintln(c.stderr, "luma: warning:", line)
		}
	}

	return worlds
}

func printWorld(w io.Writer, info content.WorldInfo) {
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	fmt.Fprintf(tw, "Name:\t%s\n", info.Name)
	fmt.Fprintf(tw, "Folder:\t%s\n", info.Folder)
	fmt.Fprintf(tw, "Path:\t%s\n", info.Path)
	fmt.Fprintf(tw, "Game:\t%s\n", info.GameLabel())
	fmt.Fprintf(tw, "Backend:\t%s\n", orDash(info.Backend))
	tw.Flush()

	groups := []struct {
		src   content.ModSource
		title string
	}{
		{content.SourceGame, "Game mods"},
		{content.SourceWorldMods, "Worldmods"},
		{content.SourceMods, "Enabled mods from mods/"},
	}
	for _, g := range groups {
		var mods []content.LoadedMod
		for _, m := range info.Loaded.Mods {
			if m.Source == g.src {
				mods = append(mods, m)
			}
		}
		slices.SortFunc(mods, func(a, b content.LoadedMod) int { return cmp.Compare(a.Name, b.Name) })

		fmt.Fprintf(w, "\n%s (%d):\n", g.title, len(mods))
		switch {
		case g.src == content.SourceGame && !info.GameInstalled:
			fmt.Fprintln(w, "  game not installed")
			continue
		case g.src == content.SourceMods && info.HasEmbeddedGame:
			fmt.Fprintln(w, "  not loaded, the world has an embedded game")
			continue
		}

		if len(mods) == 0 {
			continue
		}
		var buf strings.Builder
		tw := tabwriter.NewWriter(&buf, 0, 0, 2, ' ', 0)
		for _, m := range mods {
			fmt.Fprintf(tw, "  %s\t%s\n", m.Name, m.Note())
		}
		tw.Flush()
		// rows without a note would end in the column padding
		for _, line := range strings.Split(strings.TrimSuffix(buf.String(), "\n"), "\n") {
			fmt.Fprintln(w, strings.TrimRight(line, " "))
		}
	}

	if len(info.Loaded.Conflicts) > 0 {
		fmt.Fprintf(w, "\nConflicts, two mods of one source share a name, the server may refuse to start or load only one (%d):\n", len(info.Loaded.Conflicts))
		for _, name := range info.Loaded.Conflicts {
			fmt.Fprintf(w, "  %s\n", name)
		}
	}

	if len(info.Loaded.Missing) > 0 {
		fmt.Fprintf(w, "\nMissing, enabled in world.mt but not found (%d):\n", len(info.Loaded.Missing))
		tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
		for _, name := range info.Loaded.Missing {
			fmt.Fprintf(tw, "  %s\tload_mod_%s = %s\n", name, name, info.EnabledMods[name])
		}
		tw.Flush()
	}
}
