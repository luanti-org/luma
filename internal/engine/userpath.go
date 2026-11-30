package engine

import (
	"os"
	"path/filepath"

	"github.com/luanti-org/luma/internal/util"
)

// setUserPaths fills in the content folders found under the engine's user path.
// worldEnv adds the LUANTI_WORLD_PATH dirs, which a flatpak sandbox doesn't see.
func setUserPaths(info *Info, userPath string, runInPlace, worldEnv bool) {
	info.ModsDir = filepath.Join(userPath, "mods")
	info.GamesDir = filepath.Join(userPath, "games")
	info.TexturesDir = filepath.Join(userPath, "textures")

	var dirs []string
	if worldEnv {
		dirs = envWorldsDirs()
	}
	info.WorldsDirs = dedupePaths(append(dirs, filepath.Join(userPath, "worlds")))
	info.MapDir = readMapDir(configCandidates(userPath, runInPlace))
}

// envWorldsDirs splits LUANTI_WORLD_PATH, else MINETEST_WORLD_PATH, as getWorldPathEnv does.
func envWorldsDirs() []string {
	value, ok := os.LookupEnv("LUANTI_WORLD_PATH")
	if !ok {
		value = os.Getenv("MINETEST_WORLD_PATH")
	}

	var dirs []string
	for _, d := range filepath.SplitList(value) {
		if d == "" {
			continue
		}
		if abs, err := filepath.Abs(d); err == nil {
			d = abs
		}
		dirs = append(dirs, d)
	}

	return dirs
}

func dedupePaths(paths []string) []string {
	seen := make(map[string]bool)
	var out []string
	for _, p := range paths {
		p = filepath.Clean(p)
		if !seen[p] {
			seen[p] = true
			out = append(out, p)
		}
	}

	return out
}

// configCandidates lists the minetest.conf files the engine tries without --config, in order.
func configCandidates(userPath string, runInPlace bool) []string {
	files := []string{
		filepath.Join(userPath, "minetest.conf"),
		filepath.Join(userPath, "..", "minetest.conf"),
	}
	if runInPlace {
		files = append(files, filepath.Join(userPath, "..", "..", "minetest.conf"))
	}

	return files
}

// readMapDir returns map-dir from the first readable file, "" if unset or relative.
func readMapDir(files []string) string {
	for _, f := range files {
		data, err := os.ReadFile(f)
		if err != nil {
			continue
		}
		// a relative map-dir is against the server's cwd, which luma can't know
		if dir := util.ParseConfFile(data)["map-dir"]; filepath.IsAbs(dir) {
			return filepath.Clean(dir)
		}
		return ""
	}

	return ""
}

// DefaultWorldsDir is the user path's worlds/, the one of WorldsDirs not from the environment.
func (i Info) DefaultWorldsDir() string {
	if i.ModsDir == "" {
		return ""
	}
	return filepath.Join(filepath.Dir(i.ModsDir), "worlds")
}
