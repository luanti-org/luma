package cli

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"text/tabwriter"

	"github.com/luanti-org/luma/internal/content"
	"github.com/luanti-org/luma/internal/contentdb"
	"github.com/luanti-org/luma/internal/update"
)

func modsList(c *ctx, args []string) int {
	fs := c.newFlagSet()
	namesOnly := fs.Bool("names", false, "print only mod names, one per line")
	if code, done := c.parseFlags(fs, args); done {
		return code
	}
	if !c.useWorldTarget() {
		return exitError
	}

	mods, ok := c.scanMods()
	if !ok {
		return exitError
	}

	if *namesOnly {
		for _, m := range mods {
			fmt.Fprintln(c.stdout, m.Name)
		}
		return exitOK
	}

	tw := tabwriter.NewWriter(c.stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "NAME\tAUTHOR\tRELEASE")

	for _, m := range mods {
		name := m.Name
		if m.IsModpack {
			name += " [P]"
		}
		fmt.Fprintf(tw, "%s\t%s\t%s\n", name, orDash(m.Author), releaseStr(m.Release))
	}

	tw.Flush()

	return exitOK
}

func modsOutdated(c *ctx, args []string) int {
	fs := c.newFlagSet()
	namesOnly := fs.Bool("names", false, "print only mod names, one per line")
	if code, done := c.parseFlags(fs, args); done {
		return code
	}
	if !c.useWorldTarget() {
		return exitError
	}

	mods, ok := c.scanMods()
	if !ok {
		return exitError
	}

	updates, err := update.CheckAllModUpdates(mods, c.cdb, c.eng)
	if err != nil {
		return c.err("checking for updates: %v", err)
	}

	if *namesOnly {
		for _, u := range updates {
			fmt.Fprintln(c.stdout, u.Mod.Name)
		}
		return exitOK
	}

	if len(updates) == 0 {
		fmt.Fprintln(c.stdout, "All mods are up to date.")
		return exitOK
	}

	printUpdates(c.stdout, updates)

	return exitOK
}

func modsUpdate(c *ctx, args []string) int {
	fs := c.newFlagSet()
	dryRun := fs.BoolP("dry-run", "n", false, "show what would be updated without changing anything")
	excludeList := fs.StringP("exclude", "x", "", "comma-separated mod names to skip")
	yes := fs.BoolP("yes", "y", false, "install new dependencies without asking")
	noDeps := fs.Bool("no-deps", false, "don't install new dependencies of the updated mods")
	gameID := fs.String("game", "", "count this game's mods as installed when resolving dependencies")
	if code, done := c.parseFlagsWithArgs(fs, args); done {
		return code
	}
	if c.world.Explicit && *gameID != "" {
		return c.usageErr("%s: --game can't be used with -w", fs.Name())
	}
	if !c.useWorldTarget() {
		return exitError
	}

	mods, ok := c.scanMods()
	if !ok {
		return exitError
	}

	installed := make(map[string]content.Mod, len(mods))
	for _, m := range mods {
		installed[m.Name] = m
	}

	names := dedupe(fs.Args())
	excluded := dedupe(splitList(*excludeList))

	// an excluded name may be a new dependency rather than an installed mod
	var depExcludes []string
	for _, n := range excluded {
		if _, ok := installed[n]; !ok {
			depExcludes = append(depExcludes, n)
		}
	}

	// checked before any network use so a typo fails fast and a mistyped --exclude can't update what it meant to skip
	var unknown []string
	for _, n := range names {
		if _, ok := installed[n]; !ok {
			unknown = append(unknown, n)
		}
	}
	if *noDeps {
		unknown = append(unknown, depExcludes...)
	}
	if len(unknown) > 0 {
		return c.err("not installed: %s", strings.Join(dedupe(unknown), ", "))
	}

	provided, ok := c.providedModNames(mods, *gameID)
	if !ok {
		return exitError
	}

	updates, err := update.CheckAllModUpdates(mods, c.cdb, c.eng)
	if err != nil {
		return c.err("checking for updates: %v", err)
	}

	plan := planUpdates(c, installed, updates, names, excluded)

	var deps update.DepPlan
	if !*noDeps && len(plan) > 0 {
		deps, err = c.resolveDeps(plan, provided, excluded)
		if err != nil {
			return c.err("%v", err)
		}
	}

	if unused := unusedExcludes(depExcludes, deps); len(unused) > 0 {
		return c.err("not installed and not a new dependency: %s", strings.Join(unused, ", "))
	}

	if len(plan) == 0 {
		fmt.Fprintln(c.stdout, "Nothing to update.")
		return exitOK
	}

	c.printNotFound(deps.NotFound)

	if *dryRun {
		fmt.Fprintln(c.stdout, "Would update:")
		printUpdates(c.stdout, plan)
		if len(deps.Install) > 0 {
			fmt.Fprintln(c.stdout, "\nWould install as dependencies:")
			printDepInstalls(c.stdout, deps.Install, c.disabledModNames())
		}
		return exitOK
	}

	if len(deps.Install) > 0 && !*yes {
		if !c.interactive {
			return c.err("new dependencies required (%s), rerun with -y or --no-deps", depNames(deps.Install))
		}
		if !c.confirmDeps(plan, deps.Install) {
			return c.err("aborted, nothing was changed")
		}
	}

	// dependencies go first, an updated mod missing one would not load
	depsFailed := c.installDeps(deps.Install)

	failed := 0
	for _, u := range plan {
		if err := update.UpdateMod(c.cdb, u); err != nil {
			failed++
			fmt.Fprintf(c.stderr, "luma: %s: update failed: %v\n", u.Mod.Name, err)
			continue
		}
		fmt.Fprintf(c.stdout, "%s: updated %s -> %d\n", u.Mod.Name, releaseStr(u.Mod.Release), u.LatestRelease)
	}

	if depsFailed > 0 {
		c.err("%d of %d dependency installs failed", depsFailed, len(deps.Install))
	}
	if failed > 0 {
		c.err("%d of %d updates failed", failed, len(plan))
	}
	if depsFailed > 0 || failed > 0 {
		return exitError
	}

	return exitOK
}

func modsListDeps(c *ctx, args []string) int {
	fs := c.newFlagSet()
	namesOnly := fs.Bool("names", false, "print only dependency names, one per line")
	optional := fs.Bool("optional", false, "list the optional dependencies instead of the required ones")
	gameID := fs.String("game", "", "count this game's mods as installed")
	if code, done := c.parseFlagsWithArgs(fs, args); done {
		return code
	}
	if fs.NArg() != 1 {
		return c.usageErr("%s: expected one mod name", fs.Name())
	}
	if c.world.Explicit && *gameID != "" {
		return c.usageErr("%s: --game can't be used with -w", fs.Name())
	}
	if !c.useWorldTarget() {
		return exitError
	}

	name := fs.Arg(0)
	l, ok := c.modDeps(name, *gameID, *optional)
	if !ok {
		return exitError
	}

	if *namesOnly {
		for _, d := range l.deps {
			fmt.Fprintln(c.stdout, d.Dep)
		}
		return exitOK
	}

	if len(l.deps) == 0 {
		kind := "required"
		if *optional {
			kind = "optional"
		}
		fmt.Fprintf(c.stdout, "%s has no %s dependencies.\n", name, kind)
		return exitOK
	}

	tw := tabwriter.NewWriter(c.stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "DEP\tSTATUS\tPACKAGE\tRELEASE")

	for _, d := range l.deps {
		switch {
		case d.Installed:
			fmt.Fprintf(tw, "%s\tinstalled\t-\t-\n", d.Dep)
		case d.Available:
			fmt.Fprintf(tw, "%s\tavailable\t%s/%s\t%d\n", d.Dep, d.Package.Author, d.Package.Name, d.Package.Release)
		case d.Ambiguous:
			fmt.Fprintf(tw, "%s\tambiguous\t-\t-\n", d.Dep)
		case d.GameOnly:
			fmt.Fprintf(tw, "%s\tfrom game\t-\t-\n", d.Dep)
		default:
			fmt.Fprintf(tw, "%s\tnot found\t-\t-\n", d.Dep)
		}
	}

	tw.Flush()

	return exitOK
}

func modsInstallDeps(c *ctx, args []string) int {
	fs := c.newFlagSet()
	dryRun := fs.BoolP("dry-run", "n", false, "show what would be installed without changing anything")
	yes := fs.BoolP("yes", "y", false, "install without asking")
	optional := fs.Bool("optional", false, "install the optional dependencies instead of the required ones")
	gameID := fs.String("game", "", "count this game's mods as installed")
	if code, done := c.parseFlagsWithArgs(fs, args); done {
		return code
	}
	if fs.NArg() != 1 {
		return c.usageErr("%s: expected one mod name", fs.Name())
	}
	if c.world.Explicit && *gameID != "" {
		return c.usageErr("%s: --game can't be used with -w", fs.Name())
	}
	if !c.useWorldTarget() {
		return exitError
	}

	l, ok := c.modDeps(fs.Arg(0), *gameID, *optional)
	if !ok {
		return exitError
	}

	var picks []update.ModDep
	var missing []string
	for _, d := range l.deps {
		switch {
		case d.Installed:
		case d.Available:
			picks = append(picks, d)
		case *optional:
			// optional ones that can't be installed don't leave the mod broken
		case d.Ambiguous:
			missing = append(missing, d.Dep)
			fmt.Fprintf(c.stderr, "luma: dependency %s for %s is ambiguous, install it with \"author/name\"\n", d.Dep, d.RequiredBy)
		case d.GameOnly:
			missing = append(missing, d.Dep)
			fmt.Fprintf(c.stderr, "luma: could not find dependency %s for %s, only games provide it, see --game\n", d.Dep, d.RequiredBy)
		default:
			missing = append(missing, d.Dep)
			fmt.Fprintf(c.stderr, "luma: could not find dependency %s for %s\n", d.Dep, d.RequiredBy)
		}
	}

	var plan update.DepPlan
	if len(picks) > 0 {
		var err error
		plan, err = update.PlanDeps(c.cdb, picks, l.provided, l.index, nil)
		if err != nil {
			return c.err("%v", err)
		}
	}

	c.printNotFound(plan.NotFound)
	for _, nf := range plan.NotFound {
		missing = append(missing, nf.Dep)
	}

	switch {
	case len(plan.Install) == 0:
		fmt.Fprintln(c.stdout, "Nothing to install.")

	case *dryRun:
		fmt.Fprintln(c.stdout, "Would install:")
		printDepInstalls(c.stdout, plan.Install, c.disabledModNames())
		return exitOK

	default:
		if !*yes {
			if !c.interactive {
				return c.err("would install %s, rerun with -y", depNames(plan.Install))
			}
			fmt.Fprintln(c.stderr, "Will install:")
			printDepInstalls(c.stderr, plan.Install, c.disabledModNames())
			if !c.askContinue() {
				return c.err("aborted, nothing was changed")
			}
		}

		if failed := c.installDeps(plan.Install); failed > 0 {
			return c.err("%d of %d installs failed", failed, len(plan.Install))
		}
	}

	if len(missing) > 0 && !*dryRun {
		return c.err("required dependencies still missing: %s", strings.Join(dedupe(missing), ", "))
	}

	return exitOK
}

// depList is what modDeps found, along with the provided names and package index used to find it.
type depList struct {
	deps     []update.ModDep
	provided map[string]bool
	index    map[string]contentdb.Package
}

// modDeps lists the required or optional dependencies of the installed mod name.
// Mods ContentDB can't look up are listed from their mod.conf. It reports any error itself, ok is false on failure.
func (c *ctx) modDeps(name, gameID string, optional bool) (l depList, ok bool) {
	mods, ok := c.scanMods()
	if !ok {
		return depList{}, false
	}

	i := slices.IndexFunc(mods, func(m content.Mod) bool { return m.Name == name })
	if i < 0 {
		c.err("not installed: %s", name)
		return depList{}, false
	}
	m := mods[i]

	l.provided, ok = c.providedModNames(mods, gameID)
	if !ok {
		return depList{}, false
	}

	var err error
	l.index, err = c.packageIndex()
	if err != nil {
		c.err("%v", err)
		return depList{}, false
	}

	_, found := l.index[strings.ToLower(m.Author+"/"+m.Name)]
	switch {
	case m.Author == "":
		c.listedLocally(m, "no author in "+m.ConfName())
		l.deps, err = update.ListLocalDeps(c.cdb, m, l.provided, l.index)
	case !found:
		c.listedLocally(m, "no compatible package on ContentDB")
		l.deps, err = update.ListLocalDeps(c.cdb, m, l.provided, l.index)
	default:
		l.deps, err = update.ListDeps(c.cdb, m.Author+"/"+m.Name, l.provided, l.index)
	}
	if err != nil {
		c.err("%v", err)
		return depList{}, false
	}

	l.deps = slices.DeleteFunc(l.deps, func(d update.ModDep) bool { return d.Optional != optional })

	return l, true
}

func (c *ctx) listedLocally(m content.Mod, reason string) {
	source := "mod.conf"
	if m.IsModpack {
		source = "its mods' mod.conf"
	}
	fmt.Fprintf(c.stderr, "luma: %s: %s, listed from %s\n", m.Name, reason, source)
}

// installDeps installs each of installs, reporting the outcome of each, and returns how many failed.
func (c *ctx) installDeps(installs []update.DepInstall) (failed int) {
	for _, d := range installs {
		id := d.Package.Author + "/" + d.Package.Name
		if err := update.InstallDep(c.cdb, c.eng.ModsDir, d); err != nil {
			failed++
			fmt.Fprintf(c.stderr, "luma: %s: install failed: %v\n", id, err)
			continue
		}
		fmt.Fprintf(c.stdout, "%s: installed %d (dependency of %s)\n", id, d.Package.Release, d.RequiredBy)
	}
	return failed
}

func (c *ctx) printNotFound(missing []update.MissingDep) {
	for _, m := range missing {
		switch {
		case m.Ambiguous:
			fmt.Fprintf(c.stderr, "luma: dependency %s for %s is ambiguous, install it with \"author/name\"\n", m.Dep, m.RequiredBy)
		case m.GameOnly:
			fmt.Fprintf(c.stderr, "luma: could not find dependency %s for %s, only games provide it, see --game\n", m.Dep, m.RequiredBy)
		case !m.Excluded:
			fmt.Fprintf(c.stderr, "luma: could not find dependency %s for %s\n", m.Dep, m.RequiredBy)
		case m.Package != "":
			fmt.Fprintf(c.stderr, "luma: skipping excluded dependency %s (%s) for %s\n", m.Dep, m.Package, m.RequiredBy)
		default:
			fmt.Fprintf(c.stderr, "luma: skipping excluded dependency %s for %s\n", m.Dep, m.RequiredBy)
		}
	}
}

// providedModNames returns the mod names mods provide, plus those of game gameID if set. ok is false on failure.
func (c *ctx) providedModNames(mods []content.Mod, gameID string) (provided map[string]bool, ok bool) {
	if c.target != nil {
		if !c.target.info.GameInstalled && c.target.info.GameID != "" {
			fmt.Fprintf(c.stderr, "luma: warning: game %s is not installed, its mods are treated as missing\n", c.target.info.GameID)
		}
		provided = make(map[string]bool, len(c.target.loaded))
		for name := range c.target.loaded {
			provided[name] = true
		}
		return provided, true
	}

	provided = content.ProvidedModNames(mods)
	if gameID == "" {
		return provided, true
	}

	gameMods, ok := c.scanGameMods(gameID)
	if !ok {
		return nil, false
	}
	maps.Copy(provided, content.ProvidedModNames(gameMods))

	return provided, true
}

func (c *ctx) packageIndex() (map[string]contentdb.Package, error) {
	index, err := update.FetchPackageIndex(c.cdb, c.eng)
	if err != nil {
		return nil, fmt.Errorf("fetching package list: %w", err)
	}
	return index, nil
}

// resolveDeps plans the new dependencies of the mods in plan.
func (c *ctx) resolveDeps(plan []update.ModUpdate, provided map[string]bool, excluded []string) (update.DepPlan, error) {
	index, err := c.packageIndex()
	if err != nil {
		return update.DepPlan{}, err
	}

	skip := make(map[string]bool, len(excluded))
	for _, n := range excluded {
		skip[n] = true
	}

	return update.ResolveModDeps(c.cdb, plan, provided, index, skip)
}

// unusedExcludes returns the names in depExcludes that no dependency in deps was excluded by.
func unusedExcludes(depExcludes []string, deps update.DepPlan) []string {
	used := make(map[string]bool)
	for _, m := range deps.NotFound {
		if !m.Excluded {
			continue
		}
		used[m.Dep] = true
		if _, name, ok := strings.Cut(m.Package, "/"); ok {
			used[name] = true
		}
	}

	var unused []string
	for _, n := range depExcludes {
		if !used[n] {
			unused = append(unused, n)
		}
	}
	return unused
}

// scanGameMods scans the mods of the installed game id, reporting any error itself. ok is false on failure.
func (c *ctx) scanGameMods(id string) (mods []content.Mod, ok bool) {
	games, err := content.ScanGames(c.eng.GamesDir)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		c.err("scanning games: %v", err)
		return nil, false
	}

	for _, g := range games {
		if g.ID != id {
			continue
		}

		mods, err := content.ScanMods(filepath.Join(g.Path, "mods"))
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			c.err("scanning mods of game %s: %v", id, err)
			return nil, false
		}
		return mods, true
	}

	c.err("game not installed: %s", id)
	return nil, false
}

// planUpdates picks which of updates to apply: those named (in order), or all when names is empty, minus excluded.
func planUpdates(c *ctx, installed map[string]content.Mod, updates []update.ModUpdate, names, excluded []string) []update.ModUpdate {
	skip := make(map[string]bool, len(excluded))
	for _, n := range excluded {
		skip[n] = true
	}

	if len(names) == 0 {
		var plan []update.ModUpdate
		for _, u := range updates {
			if !skip[u.Mod.Name] {
				plan = append(plan, u)
			}
		}
		return plan
	}

	byName := make(map[string]update.ModUpdate, len(updates))
	for _, u := range updates {
		byName[u.Mod.Name] = u
	}

	var plan []update.ModUpdate
	for _, n := range names {
		if skip[n] {
			continue
		}
		u, ok := byName[n]
		if !ok {
			fmt.Fprintf(c.stdout, "%s: %s\n", n, noUpdateReason(installed[n]))
			continue
		}
		plan = append(plan, u)
	}

	return plan
}

func noUpdateReason(m content.Mod) string {
	if m.Release <= 0 && update.IsGitCheckout(m.Path) {
		return "git checkout with no release, skipped"
	}
	if m.Author != "" {
		return "no update available"
	}
	return "can't check for updates, no author in " + m.ConfName()
}

// confirmDeps shows the plan on stderr and asks whether to go ahead, defaulting to no.
func (c *ctx) confirmDeps(plan []update.ModUpdate, installs []update.DepInstall) bool {
	fmt.Fprintln(c.stderr, "Will update:")
	printUpdates(c.stderr, plan)
	fmt.Fprintln(c.stderr, "\nWill also install as dependencies:")
	printDepInstalls(c.stderr, installs, c.disabledModNames())

	return c.askContinue()
}

// askContinue asks on stderr whether to go ahead, defaulting to no.
func (c *ctx) askContinue() bool {
	fmt.Fprint(c.stderr, "\nContinue? [y/N] ")

	answer, _ := bufio.NewReader(c.stdin).ReadString('\n')
	answer = strings.ToLower(strings.TrimSpace(answer))

	return answer == "y" || answer == "yes"
}

func depNames(installs []update.DepInstall) string {
	names := make([]string, len(installs))
	for i, d := range installs {
		names[i] = d.Package.Author + "/" + d.Package.Name
	}
	return strings.Join(names, ", ")
}

func printDepInstalls(w io.Writer, installs []update.DepInstall, disabled map[string]bool) {
	hasNote := false
	for _, d := range installs {
		if disabled[d.Dep] {
			hasNote = true
			break
		}
	}

	var buf strings.Builder
	out := w
	if hasNote {
		out = &buf
	}

	tw := tabwriter.NewWriter(out, 0, 0, 2, ' ', 0)
	if hasNote {
		fmt.Fprintln(tw, "NAME\tRELEASE\tFOR\tNEEDED BY\tNOTE")
	} else {
		fmt.Fprintln(tw, "NAME\tRELEASE\tFOR\tNEEDED BY")
	}

	for _, d := range installs {
		if hasNote {
			note := ""
			if disabled[d.Dep] {
				note = "also in mods/, not enabled in this world"
			}
			fmt.Fprintf(tw, "%s/%s\t%d\t%s\t%s\t%s\n", d.Package.Author, d.Package.Name, d.Package.Release, d.Dep, d.RequiredBy, note)
		} else {
			fmt.Fprintf(tw, "%s/%s\t%d\t%s\t%s\n", d.Package.Author, d.Package.Name, d.Package.Release, d.Dep, d.RequiredBy)
		}
	}

	tw.Flush()

	if hasNote {
		for _, line := range strings.Split(strings.TrimSuffix(buf.String(), "\n"), "\n") {
			fmt.Fprintln(w, strings.TrimRight(line, " "))
		}
	}
}

func printUpdates(w io.Writer, updates []update.ModUpdate) {
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "NAME\tCURRENT\tLATEST")

	for _, u := range updates {
		fmt.Fprintf(tw, "%s\t%s\t%d\n", u.Mod.Name, releaseStr(u.Mod.Release), u.LatestRelease)
	}

	tw.Flush()
}

func splitList(s string) []string {
	var out []string
	for _, part := range strings.Split(s, ",") {
		if p := strings.TrimSpace(part); p != "" {
			out = append(out, p)
		}
	}
	return out
}

func dedupe(in []string) []string {
	seen := make(map[string]bool, len(in))
	var out []string
	for _, s := range in {
		if !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	return out
}

// scanMods scans the detected mods dir, reporting any error itself. ok is false on failure.
func (c *ctx) scanMods() (mods []content.Mod, ok bool) {
	if c.eng.ModsDir == "" {
		c.err("no Luanti install detected, pass --dir")
		return nil, false
	}

	mods, err := content.ScanMods(c.eng.ModsDir)
	// a flatpak install that was never launched, or a world without worldmods/, has no mods dir yet
	if (c.eng.ViaFlatpak || c.target != nil) && errors.Is(err, fs.ErrNotExist) {
		return nil, true
	}
	if err != nil {
		c.err("scanning mods: %v", err)
		return nil, false
	}

	return mods, true
}

func orDash(s string) string {
	if s == "" {
		return "-"
	}
	return s
}

func releaseStr(r int) string {
	if r == 0 {
		return "-"
	}
	return strconv.Itoa(r)
}
