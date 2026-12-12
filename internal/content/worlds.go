package content

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/luanti-org/luma/internal/util"
)

// LegacyGameID is the gameid the engine gives a world with only map_meta.txt
const LegacyGameID = "minetest"

// ErrNotWorld means a folder has neither world.mt nor map_meta.txt
var ErrNotWorld = errors.New("not a world, no world.mt or map_meta.txt")

// World describes one world folder.
type World struct {
	Name   string // world_name from world.mt, else the folder name
	Folder string
	Path   string
	GameID string
	Legacy bool // no readable world.mt, gameid inferred from map_meta.txt

	Conf map[string]string // world.mt, empty if unreadable
	// EnabledMods maps the load_mod_ names not set to false/nil to their value: true or a virtual path
	EnabledMods map[string]string

	HasWorldMods      bool
	HasEmbeddedGame   bool // a game/ folder, used instead of the installed gameid
	Backend           string
	PlayerBackend     string
	ModStorageBackend string
	AuthBackend       string
}

// EffectivePlayerBackend returns the configured player backend, or Luanti's fallback.
func (w World) EffectivePlayerBackend() string {
	return w.effectiveBackend(w.PlayerBackend, "players.sqlite")
}

// EffectiveModStorageBackend returns the configured mod storage backend, or Luanti's fallback.
func (w World) EffectiveModStorageBackend() string {
	return w.effectiveBackend(w.ModStorageBackend, "mod_storage.sqlite")
}

// EffectiveAuthBackend returns the configured auth backend, or Luanti's fallback.
func (w World) EffectiveAuthBackend() string {
	return w.effectiveBackend(w.AuthBackend, "auth.sqlite")
}

func (w World) effectiveBackend(configured, sqliteFile string) string {
	if configured != "" {
		return configured
	}
	if w.Legacy && util.FileExists(filepath.Join(w.Path, sqliteFile)) {
		return "sqlite3"
	}
	return "files"
}

// WorldModsDir is the world's own mods folder, always loaded.
func (w World) WorldModsDir() string {
	return filepath.Join(w.Path, "worldmods")
}

// EmbeddedGameDir is the world's game/ folder, used when HasEmbeddedGame.
func (w World) EmbeddedGameDir() string {
	return filepath.Join(w.Path, "game")
}

// ScanWorlds lists the worlds directly under each of dirs, as the engine's world list does.
// A missing dir is skipped, other read errors are returned along with the worlds found.
func ScanWorlds(dirs []string) ([]World, error) {
	var worlds []World
	var errs []error

	for _, dir := range dirs {
		entries, err := os.ReadDir(dir)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			errs = append(errs, err)
			continue
		}

		for _, e := range entries {
			if !e.IsDir() {
				continue
			}
			w := readWorld(filepath.Join(dir, e.Name()))
			// the engine lists only worlds with a name and a gameid
			if w.Name != "" && w.GameID != "" {
				worlds = append(worlds, w)
			}
		}
	}

	return worlds, errors.Join(errs...)
}

// ScanWorld reads the world at path, which may also name its world.mt.
func ScanWorld(path string) (World, error) {
	path = filepath.Clean(path)
	if filepath.Base(path) == "world.mt" && util.FileExists(path) {
		path = filepath.Dir(path)
	}
	if abs, err := filepath.Abs(path); err == nil {
		path = abs
	}

	st, err := os.Stat(path)
	if err != nil {
		return World{}, err
	}
	if !st.IsDir() {
		return World{}, fmt.Errorf("%s: not a directory", path)
	}
	if !util.FileExists(filepath.Join(path, "world.mt")) && !util.FileExists(filepath.Join(path, "map_meta.txt")) {
		return World{}, fmt.Errorf("%s: %w", path, ErrNotWorld)
	}

	return readWorld(path), nil
}

func readWorld(path string) World {
	folder := filepath.Base(path)
	w := World{
		Name:            folder,
		Folder:          folder,
		Path:            path,
		Conf:            map[string]string{},
		EnabledMods:     map[string]string{},
		HasWorldMods:    dirExists(filepath.Join(path, "worldmods")),
		HasEmbeddedGame: pathExists(filepath.Join(path, "game")),
	}

	data, err := os.ReadFile(filepath.Join(path, "world.mt"))
	if err != nil {
		if pathExists(filepath.Join(path, "map_meta.txt")) {
			w.GameID, w.Legacy = LegacyGameID, true
		}
		return w
	}

	w.Conf = util.ParseConfFile(data)
	if name, ok := w.Conf["world_name"]; ok {
		w.Name = name
	}
	w.GameID = w.Conf["gameid"]
	w.Backend = w.Conf["backend"]
	w.PlayerBackend = w.Conf["player_backend"]
	w.ModStorageBackend = w.Conf["mod_storage_backend"]
	w.AuthBackend = w.Conf["auth_backend"]

	for k, v := range w.Conf {
		name, ok := strings.CutPrefix(k, "load_mod_")
		if ok && name != "" && v != "false" && v != "nil" {
			w.EnabledMods[name] = v
		}
	}

	return w
}

// FindWorld looks name up by world_name, then by folder name. More than one match is an error.
func FindWorld(worlds []World, name string) (World, error) {
	for _, byFolder := range []bool{false, true} {
		var found []World
		for _, w := range worlds {
			if (!byFolder && w.Name == name) || (byFolder && w.Folder == name) {
				found = append(found, w)
			}
		}

		switch len(found) {
		case 0:
			continue
		case 1:
			return found[0], nil
		default:
			paths := make([]string, len(found))
			for i, w := range found {
				paths[i] = "  " + w.Path
			}
			return World{}, fmt.Errorf("world name %q is ambiguous, use a path:\n%s", name, strings.Join(paths, "\n"))
		}
	}

	return World{}, fmt.Errorf("no world named %q", name)
}

// ModSource is where a loaded mod comes from.
type ModSource string

const (
	SourceGame      ModSource = "game"
	SourceWorldMods ModSource = "worldmods"
	SourceMods      ModSource = "mods"
)

// LoadedMod is one mod a world loads.
type LoadedMod struct {
	Name      string
	Source    ModSource
	Path      string
	Pack      string    // modpack folder for a modpack member, "" otherwise
	Pinned    string    // the load_mod_ value when it's a virtual path, not true
	Overrides ModSource // the source of a same-named mod this one replaces, "" if none
}

// Note describes where m comes from beyond its source, "" if nothing to add.
func (m LoadedMod) Note() string {
	var notes []string
	if m.Pinned != "" {
		notes = append(notes, "pinned to "+m.Pinned)
	} else if m.Pack != "" {
		notes = append(notes, "in modpack "+m.Pack)
	}
	if m.Overrides != "" {
		notes = append(notes, "overrides "+string(m.Overrides)+" mod")
	}

	return strings.Join(notes, ", ")
}

// LoadedMods is what a world loads, in engine order.
type LoadedMods struct {
	Mods []LoadedMod
	// Missing lists load_mod_ names that nothing provides, sorted
	Missing []string
	// Conflicts lists names given by two mods in one pass of one source: 5.18+ refuses to start, older engines may keep only one
	Conflicts []string
}

// LoadedMods merges game, worldmods and enabled mods/ mods the way the engine's
// ServerModManager does, a later source replacing a same-named earlier mod.
// mods is the scanned mods/ folder at modsDir, pass nil for an embedded-game world.
func (w World) LoadedMods(game, worldmods, mods []Mod, modsDir string) LoadedMods {
	var out LoadedMods
	index := make(map[string]int)

	conflicts := make(map[string]bool)

	// addPass mirrors one pass of the engine's addMods: a name already
	// added in the same pass is a conflict, from an earlier pass an override
	addPass := func(pass []LoadedMod) {
		seen := make(map[string]bool)
		for _, lm := range pass {
			i, ok := index[lm.Name]
			switch {
			case !ok:
				index[lm.Name] = len(out.Mods)
				out.Mods = append(out.Mods, lm)
			case !seen[lm.Name]:
				if prev := out.Mods[i]; prev.Source != lm.Source {
					lm.Overrides = prev.Source
				}
				out.Mods[i] = lm
				delete(conflicts, lm.Name)
			default:
				lm.Overrides = out.Mods[i].Overrides
				out.Mods[i] = lm
				conflicts[lm.Name] = true
			}
			seen[lm.Name] = true
		}
	}

	enabled := func(lm LoadedMod) (LoadedMod, bool) {
		value, ok := w.EnabledMods[lm.Name]
		switch {
		case !ok:
			return lm, false
		case isYes(value):
			return lm, true
		case value == virtualPath(modsDir, lm.Path):
			lm.Pinned = value
			return lm, true
		}
		return lm, false
	}

	for _, pass := range flattenLoaded(game, SourceGame) {
		addPass(pass)
	}
	for _, pass := range flattenLoaded(worldmods, SourceWorldMods) {
		addPass(pass)
	}
	for _, pass := range flattenLoaded(mods, SourceMods) {
		var on []LoadedMod
		for _, lm := range pass {
			if lm, ok := enabled(lm); ok {
				on = append(on, lm)
			}
		}
		addPass(on)
	}

	for name := range conflicts {
		out.Conflicts = append(out.Conflicts, name)
	}
	slices.Sort(out.Conflicts)

	for name := range w.EnabledMods {
		if _, ok := index[name]; !ok {
			out.Missing = append(out.Missing, name)
		}
	}
	slices.Sort(out.Missing)

	return out
}

// flattenLoaded splits the loadable mods in mods into the engine's two passes: modpack members, then plain mods.
func flattenLoaded(mods []Mod, src ModSource) [2][]LoadedMod {
	var members, plain []LoadedMod
	for _, m := range mods {
		if m.IsModpack {
			for _, member := range m.ModpackMods {
				members = append(members, LoadedMod{Name: member.Name, Source: src, Path: member.Path, Pack: m.Dir})
			}
			continue
		}
		if m.HasInit {
			plain = append(plain, LoadedMod{Name: m.Name, Source: src, Path: m.Path})
		}
	}

	return [2][]LoadedMod{members, plain}
}

// virtualPath is the engine's name for a mods/ mod in world.mt, e.g. "mods/pack/sub".
func virtualPath(modsDir, path string) string {
	rel, err := filepath.Rel(modsDir, path)
	if err != nil {
		return ""
	}
	return "mods/" + filepath.ToSlash(rel)
}

// isYes matches the engine's is_yes: y, yes, true or a non-zero number.
func isYes(s string) bool {
	s = strings.ToLower(strings.TrimSpace(s))
	if s == "y" || s == "yes" || s == "true" {
		return true
	}

	return leadingInt(s) != 0
}

// leadingInt parses an optional sign and leading digits like atoi, 0 if none.
func leadingInt(s string) int {
	end := 0
	if end < len(s) && (s[end] == '-' || s[end] == '+') {
		end++
	}
	for end < len(s) && s[end] >= '0' && s[end] <= '9' {
		end++
	}
	n, _ := strconv.Atoi(s[:end])

	return n
}

func dirExists(path string) bool {
	st, err := os.Stat(path)
	return err == nil && st.IsDir()
}

func pathExists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}
