package content

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/luanti-org/luma/internal/util"
)

// Where a listed world was found.
const (
	WorldFromWorlds = "worlds"  // the user path's worlds/
	WorldFromEnv    = "env"     // a LUANTI_WORLD_PATH dir
	WorldFromMapDir = "map-dir" // map-dir in minetest.conf
	WorldFromFlag   = "-w"      // a -w path outside the scanned dirs
)

// ListedWorld is a world with where it was found.
type ListedWorld struct {
	World
	Source string
}

// ListWorlds scans dirs and adds the map-dir world, deduped by path.
// defaultDir is the dir among dirs that is the user path's worlds/.
// warn holds unreadable dirs and a map-dir that is missing or not a world.
func ListWorlds(dirs []string, defaultDir, mapDir string) (worlds []ListedWorld, warn error) {
	var warns []error
	for _, dir := range dirs {
		found, err := ScanWorlds([]string{dir})
		if err != nil {
			warns = append(warns, err)
		}
		src := WorldFromEnv
		if defaultDir != "" && filepath.Clean(dir) == filepath.Clean(defaultDir) {
			src = WorldFromWorlds
		}
		for _, w := range found {
			worlds = append(worlds, ListedWorld{w, src})
		}
	}

	if mapDir != "" {
		w, err := ScanWorld(mapDir)
		switch {
		case errors.Is(err, fs.ErrNotExist):
			warns = append(warns, fmt.Errorf("map-dir %s from minetest.conf does not exist", mapDir))
		case err != nil:
			warns = append(warns, fmt.Errorf("map-dir from minetest.conf: %w", err))
		default:
			worlds = AddWorld(worlds, w, WorldFromMapDir)
		}
	}

	return worlds, errors.Join(warns...)
}

// AddWorld appends w unless a world with its path is already listed.
func AddWorld(worlds []ListedWorld, w World, source string) []ListedWorld {
	if IndexWorld(worlds, w.Path) >= 0 {
		return worlds
	}
	return append(worlds, ListedWorld{w, source})
}

// IndexWorld returns the index of the world at path, -1 if not listed.
func IndexWorld(worlds []ListedWorld, path string) int {
	for i, w := range worlds {
		if w.Path == path {
			return i
		}
	}
	return -1
}

// IsWorldPath reports whether a -w value is a path rather than a world name:
// it has a separator, is a dir, or is a bare world.mt that exists.
func IsWorldPath(value string) bool {
	return strings.ContainsRune(value, filepath.Separator) || strings.ContainsRune(value, '/') ||
		dirExists(value) || (value == "world.mt" && util.FileExists(value))
}

// ResolveWorld picks a world by -w value: a path if IsWorldPath, else a name in worlds.
func ResolveWorld(worlds []ListedWorld, value string) (World, error) {
	if IsWorldPath(value) {
		return ScanWorld(value)
	}

	plain := make([]World, len(worlds))
	for i, w := range worlds {
		plain[i] = w.World
	}

	return FindWorld(plain, value)
}

// WorldInfo is a world with the mods it loads resolved against an install.
type WorldInfo struct {
	World
	Loaded        LoadedMods
	GamePath      string // the game's folder, "" if not installed
	GameInstalled bool   // true for an embedded game too
}

// InspectWorld resolves what w loads from the install's games and mods folders.
func InspectWorld(w World, gamesDir, modsDir string) (WorldInfo, error) {
	info := WorldInfo{World: w}

	var game, mods []Mod
	var err error
	if w.HasEmbeddedGame {
		info.GamePath, info.GameInstalled = w.EmbeddedGameDir(), true
	} else if w.GameID != "" {
		// findSubgame matches the game's folder name
		path := filepath.Join(gamesDir, w.GameID)
		if dirExists(path) {
			info.GamePath, info.GameInstalled = path, true
		}
	}
	// the engine takes any world/game path as embedded, a file just has no mods
	if info.GameInstalled && dirExists(info.GamePath) {
		if game, err = scanOptional(filepath.Join(info.GamePath, "mods")); err != nil {
			return info, err
		}
	}

	worldmods, err := scanOptional(w.WorldModsDir())
	if err != nil {
		return info, err
	}

	// an embedded game gets no addon mod paths, so mods/ isn't loaded
	if !w.HasEmbeddedGame {
		if mods, err = scanOptional(modsDir); err != nil {
			return info, err
		}
	}

	info.Loaded = w.LoadedMods(game, worldmods, mods, modsDir)

	return info, nil
}

// GameLabel is the world's gameid with notes on where the game comes from.
func (info WorldInfo) GameLabel() string {
	game := info.GameID
	if game == "" {
		game = "no gameid"
	}
	switch {
	case info.HasEmbeddedGame:
		game += " (embedded game)"
	case !info.GameInstalled:
		game += " (not installed)"
	}
	if info.Legacy {
		game += ", from map_meta.txt"
	}

	return game
}

func scanOptional(dir string) ([]Mod, error) {
	mods, err := ScanMods(dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	return mods, err
}
