package cli

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"strings"
	"text/tabwriter"

	"github.com/luanti-org/luma/internal/content"
	"github.com/luanti-org/luma/internal/engine"
)

func worldsMods(c *ctx, args []string) int {
	flags := c.newFlagSet()
	enable := flags.StringSliceP("enable", "e", nil, "mods or modpacks to enable (comma-separated or repeatable)")
	disable := flags.StringSliceP("disable", "d", nil, "mods or modpacks to disable (comma-separated or repeatable)")
	dryRun := flags.BoolP("dry-run", "n", false, "show what would change without writing world.mt")
	noDeps := flags.Bool("no-deps", false, "don't auto-enable installed hard dependencies")

	if code, done := c.parseOnly(flags, args); done {
		return code
	}
	if flags.NArg() > 1 {
		return c.usageErr("%s: expected at most one world, got %q", flags.Name(), flags.Args())
	}

	mutating := len(*enable) > 0 || len(*disable) > 0
	if !mutating && (*dryRun || *noDeps) {
		return c.usageErr("%s: --dry-run and --no-deps require --enable or --disable", flags.Name())
	}

	var value, origin string
	switch {
	case flags.NArg() == 1:
		value, origin = flags.Arg(0), ""
	case c.world.Explicit:
		value, origin = c.world.Value, c.world.origin()
	case !mutating && c.world.Value != "":
		value, origin = c.world.Value, c.world.origin()
	case mutating:
		return c.usageErr("%s: name a world or pass -w to enable or disable mods (%s is ignored when editing world.mt)", flags.Name(), engine.WorldEnv)
	default:
		return c.usageErr("%s: name a world, or use -w or %s", flags.Name(), engine.WorldEnv)
	}

	if code, done := c.loadEngine(); done {
		return code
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

	var globalMods []content.Mod
	if !info.HasEmbeddedGame && c.eng.ModsDir != "" {
		globalMods, err = content.ScanMods(c.eng.ModsDir)
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return c.err("scanning mods: %v", err)
		}
	}

	if !mutating {
		printWorldModsList(c.stdout, info, globalMods, c.eng.ModsDir)
		return exitOK
	}

	plan := content.PlanWorldModChanges(info, globalMods, *enable, *disable, !*noDeps)
	if len(plan.Errors) > 0 {
		for _, msg := range plan.Errors {
			c.err("%s", msg)
		}
		return exitError
	}

	if !*dryRun && len(plan.Changes) > 0 {
		if err := content.ApplyWorldModChanges(info.World, plan.Changes); err != nil {
			return c.err("writing world.mt: %v", err)
		}
	}

	printWorldModPlan(c.stdout, c.stderr, plan, *dryRun)

	return exitOK
}

func printWorldModsList(w io.Writer, info content.WorldInfo, globalMods []content.Mod, modsDir string) {
	if info.HasEmbeddedGame {
		fmt.Fprintf(w, "World %q has an embedded game and does not load mods/.\n", info.Name)
		return
	}

	cfg := content.BuildWorldModConfig(info, globalMods, modsDir)
	if len(cfg.Items) == 0 && len(cfg.Missing) == 0 {
		fmt.Fprintln(w, "No mods found in mods/.")
		return
	}

	var buf strings.Builder
	tw := tabwriter.NewWriter(&buf, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "MOD\tSTATUS\tNOTE")

	for _, item := range cfg.Items {
		if item.IsModpack {
			on := 0
			for _, m := range item.Members {
				if m.Enabled {
					on++
				}
			}
			status := fmt.Sprintf("disabled (0/%d)", len(item.Members))
			switch {
			case on == len(item.Members):
				status = fmt.Sprintf("enabled (%d/%d)", on, len(item.Members))
			case on > 0:
				status = fmt.Sprintf("partial (%d/%d)", on, len(item.Members))
			}
			fmt.Fprintf(tw, "%s [P]\t%s\t\n", item.Name, status)
			for _, m := range item.Members {
				mStatus := "disabled"
				if m.Enabled {
					mStatus = "enabled"
				}
				note := ""
				if m.Overrides != "" {
					note = "overrides " + string(m.Overrides) + " mod"
				}
				fmt.Fprintf(tw, "  %s\t%s\t%s\n", m.Name, mStatus, note)
			}
			continue
		}

		status := "disabled"
		if item.Enabled {
			status = "enabled"
		}
		note := ""
		if item.Overrides != "" {
			note = "overrides " + string(item.Overrides) + " mod"
		}
		fmt.Fprintf(tw, "%s\t%s\t%s\n", item.Name, status, note)
	}

	for _, name := range cfg.Missing {
		fmt.Fprintf(tw, "%s\tenabled (missing)\tnot found in mods/\n", name)
	}

	tw.Flush()
	for _, line := range strings.Split(strings.TrimSuffix(buf.String(), "\n"), "\n") {
		fmt.Fprintln(w, strings.TrimRight(line, " "))
	}
}

func printWorldModPlan(stdout, stderr io.Writer, plan content.WorldModPlan, dryRun bool) {
	enLabel := "Enabled"
	autoLabel := "Auto-enabled (dependencies)"
	disLabel := "Disabled"
	if dryRun {
		enLabel = "Would enable"
		autoLabel = "Would auto-enable (dependencies)"
		disLabel = "Would disable"
	}

	if len(plan.Enabled) > 0 {
		fmt.Fprintf(stdout, "%s: %s\n", enLabel, strings.Join(plan.Enabled, ", "))
	}
	if len(plan.AutoEnabled) > 0 {
		fmt.Fprintf(stdout, "%s: %s\n", autoLabel, strings.Join(plan.AutoEnabled, ", "))
	}
	if len(plan.Disabled) > 0 {
		fmt.Fprintf(stdout, "%s: %s\n", disLabel, strings.Join(plan.Disabled, ", "))
	}
	if len(plan.AlreadyOn) > 0 {
		fmt.Fprintf(stdout, "Already enabled: %s\n", strings.Join(plan.AlreadyOn, ", "))
	}
	if len(plan.AlreadyOff) > 0 {
		fmt.Fprintf(stdout, "Already disabled: %s\n", strings.Join(plan.AlreadyOff, ", "))
	}
	if len(plan.Changes) == 0 && len(plan.AlreadyOn) == 0 && len(plan.AlreadyOff) == 0 {
		fmt.Fprintln(stdout, "No changes.")
	}

	for _, note := range plan.OverrideNotes {
		fmt.Fprintf(stderr, "luma: note: %s\n", note)
	}
	if len(plan.MissingDeps) > 0 {
		fmt.Fprintf(stderr, "luma: warning: missing dependencies not installed anywhere: %s\n", strings.Join(plan.MissingDeps, ", "))
	}
	for _, warn := range plan.DepWarnings {
		fmt.Fprintf(stderr, "luma: warning: %s\n", warn)
	}
}
