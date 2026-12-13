package content

import (
	"cmp"
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"github.com/luanti-org/luma/internal/util"
)

// CheckWorldModConfigWritable reports whether world.mt can be edited to toggle mods/.
func CheckWorldModConfigWritable(w World) error {
	if w.HasEmbeddedGame {
		return fmt.Errorf("world %q has an embedded game and does not load mods/", w.Name)
	}
	if w.Legacy {
		return fmt.Errorf("legacy world %q has no world.mt", w.Name)
	}
	return nil
}

// WorldModMember is one loadable mod inside a modpack in global mods/.
type WorldModMember struct {
	Name      string
	Enabled   bool
	Overrides ModSource
	Depends   []string
}

// WorldModItem is a top-level mod or modpack in global mods/ with its enabled state for a world.
type WorldModItem struct {
	Name      string
	Title     string
	IsModpack bool
	Enabled   bool // for plain mods; modpacks derive state from Members
	Overrides ModSource
	Depends   []string
	Members   []WorldModMember
}

// WorldModConfig describes all toggleable global mods/ and missing load_mod_ entries for a world.
type WorldModConfig struct {
	Items      []WorldModItem
	Missing    []string
	BaseLoaded map[string]ModSource // mods always loaded from game or worldmods/
	ModDepends map[string][]string  // mod name -> hard deps for every loadable global mod
}

// BuildWorldModConfig combines world state with scanned global mods/.
func BuildWorldModConfig(info WorldInfo, globalMods []Mod, modsDir string) WorldModConfig {
	baseLoaded := baseLoadedSources(info)
	modDepends := make(map[string][]string)

	var items []WorldModItem
	for _, m := range globalMods {
		if m.IsModpack {
			if len(m.ModpackMods) == 0 {
				continue
			}
			members := make([]WorldModMember, 0, len(m.ModpackMods))
			for _, sub := range m.ModpackMods {
				on := modEnabledAt(info.World, modsDir, sub.Name, sub.Path)
				members = append(members, WorldModMember{
					Name:      sub.Name,
					Enabled:   on,
					Overrides: baseLoaded[sub.Name],
					Depends:   sub.Depends,
				})
				if _, exists := modDepends[sub.Name]; !exists {
					modDepends[sub.Name] = sub.Depends
				}
			}
			slices.SortFunc(members, func(a, b WorldModMember) int { return cmp.Compare(a.Name, b.Name) })
			items = append(items, WorldModItem{
				Name:      m.Name,
				Title:     m.Title,
				IsModpack: true,
				Members:   members,
			})
			continue
		}

		if !m.HasInit {
			continue
		}
		on := modEnabledAt(info.World, modsDir, m.Name, m.Path)
		items = append(items, WorldModItem{
			Name:      m.Name,
			Title:     m.Title,
			Enabled:   on,
			Overrides: baseLoaded[m.Name],
			Depends:   m.Depends,
		})
		if _, exists := modDepends[m.Name]; !exists {
			modDepends[m.Name] = m.Depends
		}
	}

	slices.SortFunc(items, func(a, b WorldModItem) int { return cmp.Compare(a.Name, b.Name) })

	missing := slices.Clone(info.Loaded.Missing)
	slices.Sort(missing)

	return WorldModConfig{
		Items:      items,
		Missing:    missing,
		BaseLoaded: baseLoaded,
		ModDepends: modDepends,
	}
}

// WorldModPlan is the validated set of world.mt changes to apply.
type WorldModPlan struct {
	Changes       map[string]bool // mod name -> true (enable) / false (disable)
	Enabled       []string        // explicitly requested mods being enabled
	AutoEnabled   []string        // hard deps auto-enabled
	Disabled      []string        // mods being disabled
	AlreadyOn     []string        // requested enables that were already enabled
	AlreadyOff    []string        // requested disables that were already disabled
	MissingDeps   []string        // hard deps not found in game, worldmods/, or mods/
	DepWarnings   []string        // enabled mods that depend on a disabled mod
	OverrideNotes []string        // enabled mods that override a game or worldmods/ mod
	Errors        []string        // validation errors; if non-empty, nothing should be written
}

// PlanWorldModChanges validates enable/disable requests and computes the world.mt diff.
func PlanWorldModChanges(info WorldInfo, globalMods []Mod, enable, disable []string, withDeps bool) WorldModPlan {
	plan := WorldModPlan{
		Changes: make(map[string]bool),
	}

	if err := CheckWorldModConfigWritable(info.World); err != nil {
		plan.Errors = append(plan.Errors, err.Error())
		return plan
	}

	baseLoaded := baseLoadedSources(info)
	packByName := make(map[string]Mod)
	modByName := make(map[string]Mod)
	for _, m := range globalMods {
		if m.IsModpack {
			if len(m.ModpackMods) > 0 {
				packByName[m.Name] = m
			}
			for _, sub := range m.ModpackMods {
				if _, exists := modByName[sub.Name]; !exists {
					modByName[sub.Name] = sub
				}
			}
			continue
		}
		if m.HasInit {
			if _, exists := modByName[m.Name]; !exists {
				modByName[m.Name] = m
			}
		}
	}

	missingSet := make(map[string]bool, len(info.Loaded.Missing))
	for _, name := range info.Loaded.Missing {
		missingSet[name] = true
	}

	currentlyEnabled := make(map[string]bool, len(info.EnabledMods))
	for name := range info.EnabledMods {
		currentlyEnabled[name] = true
	}

	enableSet := make(map[string]bool)
	for _, raw := range enable {
		name := strings.TrimSpace(raw)
		if name == "" {
			continue
		}
		if mp, ok := packByName[name]; ok {
			for _, sub := range mp.ModpackMods {
				enableSet[sub.Name] = true
			}
		} else if _, ok := modByName[name]; ok {
			enableSet[name] = true
		} else {
			plan.Errors = append(plan.Errors, fmt.Sprintf("mod %q is not installed in mods/", name))
		}
	}

	disableSet := make(map[string]bool)
	for _, raw := range disable {
		name := strings.TrimSpace(raw)
		if name == "" {
			continue
		}
		if mp, ok := packByName[name]; ok {
			for _, sub := range mp.ModpackMods {
				disableSet[sub.Name] = true
			}
		} else if _, ok := modByName[name]; ok {
			disableSet[name] = true
		} else if currentlyEnabled[name] {
			disableSet[name] = true
		} else if src, ok := baseLoaded[name]; ok {
			plan.Errors = append(plan.Errors, fmt.Sprintf("mod %q is loaded from %s and cannot be disabled in world.mt", name, src))
		} else {
			plan.Errors = append(plan.Errors, fmt.Sprintf("mod %q is not installed in mods/ or enabled in world.mt", name))
		}
	}

	for name := range enableSet {
		if disableSet[name] {
			plan.Errors = append(plan.Errors, fmt.Sprintf("mod %q cannot be both enabled and disabled", name))
		}
	}

	if len(plan.Errors) > 0 {
		slices.Sort(plan.Errors)
		return plan
	}

	desiredEnabled := make(map[string]bool, len(currentlyEnabled))
	for name := range currentlyEnabled {
		desiredEnabled[name] = true
	}

	for name := range enableSet {
		if currentlyEnabled[name] && !missingSet[name] {
			plan.AlreadyOn = append(plan.AlreadyOn, name)
		} else {
			desiredEnabled[name] = true
			plan.Changes[name] = true
			plan.Enabled = append(plan.Enabled, name)
		}
	}

	for name := range disableSet {
		if !currentlyEnabled[name] {
			plan.AlreadyOff = append(plan.AlreadyOff, name)
		} else {
			delete(desiredEnabled, name)
			plan.Changes[name] = false
			plan.Disabled = append(plan.Disabled, name)
		}
	}

	if withDeps && len(enableSet) > 0 {
		modDepends := make(map[string][]string, len(modByName))
		for name, m := range modByName {
			modDepends[name] = m.Depends
		}
		roots := make([]string, 0, len(enableSet))
		for name := range enableSet {
			roots = append(roots, name)
		}
		auto, missing := ResolveEnableDeps(modDepends, baseLoaded, desiredEnabled, disableSet, roots)
		for _, dep := range auto {
			desiredEnabled[dep] = true
			plan.Changes[dep] = true
		}
		plan.AutoEnabled = auto
		plan.MissingDeps = missing
	}

	for name, on := range plan.Changes {
		if !on {
			continue
		}
		if src, ok := baseLoaded[name]; ok {
			plan.OverrideNotes = append(plan.OverrideNotes, fmt.Sprintf("%s overrides %s mod", name, src))
		}
	}

	if len(plan.Disabled) > 0 {
		modDepends := make(map[string][]string, len(modByName))
		for name, m := range modByName {
			modDepends[name] = m.Depends
		}
		dependents := DependentsOf(modDepends, desiredEnabled, plan.Disabled)
		for _, dep := range sortedKeys(dependents) {
			plan.DepWarnings = append(plan.DepWarnings,
				fmt.Sprintf("disabled %s is required by enabled mod(s): %s", dep, strings.Join(dependents[dep], ", ")))
		}
	}

	slices.Sort(plan.Enabled)
	slices.Sort(plan.AutoEnabled)
	slices.Sort(plan.Disabled)
	slices.Sort(plan.AlreadyOn)
	slices.Sort(plan.AlreadyOff)
	slices.Sort(plan.MissingDeps)
	slices.Sort(plan.DepWarnings)
	slices.Sort(plan.OverrideNotes)

	return plan
}

// ResolveEnableDeps walks hard dependencies of roots and returns installed mods
// that need to be enabled and deps not provided anywhere.
// excluded names (e.g. explicitly disabled) are never auto-enabled.
func ResolveEnableDeps(modDepends map[string][]string, baseLoaded map[string]ModSource, enabled, excluded map[string]bool, roots []string) (autoEnabled, missing []string) {
	queue := slices.Clone(roots)
	visited := make(map[string]bool, len(roots))
	for _, r := range roots {
		visited[r] = true
	}

	autoSet := make(map[string]bool)
	missingSet := make(map[string]bool)

	for len(queue) > 0 {
		cur := queue[0]
		queue = queue[1:]

		for _, dep := range modDepends[cur] {
			if baseLoaded[dep] != "" || enabled[dep] || autoSet[dep] {
				continue
			}
			if excluded[dep] {
				continue
			}
			if _, ok := modDepends[dep]; ok {
				autoSet[dep] = true
				if !visited[dep] {
					visited[dep] = true
					queue = append(queue, dep)
				}
			} else {
				missingSet[dep] = true
			}
		}
	}

	for name := range autoSet {
		autoEnabled = append(autoEnabled, name)
	}
	for name := range missingSet {
		missing = append(missing, name)
	}
	slices.Sort(autoEnabled)
	slices.Sort(missing)
	return autoEnabled, missing
}

// DependentsOf returns, for each name in targets, the sorted enabled mods that hard-depend on it.
func DependentsOf(modDepends map[string][]string, enabled map[string]bool, targets []string) map[string][]string {
	targetSet := make(map[string]bool, len(targets))
	for _, t := range targets {
		targetSet[t] = true
	}

	out := make(map[string][]string)
	for modName, on := range enabled {
		if !on {
			continue
		}
		for _, dep := range modDepends[modName] {
			if targetSet[dep] {
				out[dep] = append(out[dep], modName)
			}
		}
	}
	for dep := range out {
		slices.Sort(out[dep])
		out[dep] = slices.Compact(out[dep])
	}
	return out
}

// UnsatisfiedDeps returns each hard dependency of an enabled mod that is not
// satisfied by baseLoaded or an installed enabled mod, mapped to the sorted
// enabled mods that require it.
func UnsatisfiedDeps(modDepends map[string][]string, baseLoaded map[string]ModSource, enabled map[string]bool) map[string][]string {
	out := make(map[string][]string)
	for modName, on := range enabled {
		if !on {
			continue
		}
		for _, dep := range modDepends[modName] {
			if baseLoaded[dep] != "" {
				continue
			}
			if _, installed := modDepends[dep]; installed && enabled[dep] {
				continue
			}
			out[dep] = append(out[dep], modName)
		}
	}
	for dep := range out {
		slices.Sort(out[dep])
		out[dep] = slices.Compact(out[dep])
	}
	return out
}

// ApplyWorldModChanges writes load_mod_<name> = true|false entries to the world's world.mt.
func ApplyWorldModChanges(w World, changes map[string]bool) error {
	if len(changes) == 0 {
		return nil
	}
	if err := CheckWorldModConfigWritable(w); err != nil {
		return err
	}

	fields := make(map[string]string, len(changes))
	for name, on := range changes {
		val := "false"
		if on {
			val = "true"
		}
		fields["load_mod_"+name] = val
	}

	return util.SetConfFields(filepath.Join(w.Path, "world.mt"), fields)
}

// baseLoadedSources returns mods always loaded from game or worldmods/, even when shadowed by mods/.
func baseLoadedSources(info WorldInfo) map[string]ModSource {
	base := make(map[string]ModSource)
	for _, lm := range info.Loaded.Mods {
		switch lm.Source {
		case SourceGame, SourceWorldMods:
			base[lm.Name] = lm.Source
		case SourceMods:
			if lm.Overrides != "" {
				base[lm.Name] = lm.Overrides
			}
		}
	}
	return base
}

func modEnabledAt(w World, modsDir, name, path string) bool {
	value, ok := w.EnabledMods[name]
	if !ok {
		return false
	}
	if isYes(value) {
		return true
	}
	return modsDir != "" && value == virtualPath(modsDir, path)
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}
