package content

import (
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/luanti-org/luma/internal/util"
)

// Game describes one game folder found under a games directory.
//
// Unlike a mod, a game's identifier is always its folder name
// (gameid) -- game.conf has no equivalent of mod.conf's `name`
// override. `title` is the required human-readable name (with a
// deprecated `name` synonym in older game.conf files).
type Game struct {
	ID          string // folder name, e.g. "minetest_game"
	Title       string
	Description string
	Author      string
	Release     int      // from game.conf's `release`; 0 if absent
	Aliases     []string // normalized aliases from game.conf's `aliases`

	Dir  string
	Path string

	// ConfOK is true only if game.conf exists and has a usable
	// title (via `title`, or the deprecated `name` synonym). If
	// neither is present, Title falls back to the folder name.
	ConfOK bool
}

// ScanGames scans the immediate subdirectories of dir for games.
func ScanGames(dir string) ([]Game, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}

	var games []Game

	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}

		gameDir := entry.Name()
		games = append(games, scanGameDir(gameDir, filepath.Join(dir, gameDir)))
	}

	return games, nil
}

func scanGameDir(dir, path string) Game {
	g := Game{
		ID:    dir,
		Title: dir, // fallback, overwritten below if game.conf has a title
		Dir:   dir,
		Path:  path,
	}

	data, err := os.ReadFile(filepath.Join(path, "game.conf"))
	if err != nil {
		return g
	}

	conf := util.ParseConfFile(data)

	title := conf["title"]
	if title == "" {
		title = conf["name"] // deprecated synonym for title
	}
	if title != "" {
		g.Title = title
		g.ConfOK = true
	}

	g.Description = conf["description"]
	g.Author = conf["author"]
	g.Release = util.ParseIntField(conf, "release")
	if raw := conf["aliases"]; raw != "" {
		for _, part := range strings.Split(raw, ",") {
			if alias := strings.TrimSpace(part); alias != "" {
				g.Aliases = append(g.Aliases, NormalizeGameID(alias))
			}
		}
	}

	return g
}

// NormalizeGameID strips the "_game" suffix the engine ignores in game folder names.
func NormalizeGameID(id string) string {
	if short := strings.TrimSuffix(id, "_game"); short != "" {
		return short
	}
	return id
}

// FindGame matches id against games by exact folder name, normalized ID (ignoring
// a trailing "_game"), or game.conf aliases, matching the engine's findSubgame.
func FindGame(games []Game, id string) (Game, bool) {
	if id == "" {
		return Game{}, false
	}
	for _, g := range games {
		if g.ID == id {
			return g, true
		}
	}
	want := NormalizeGameID(id)
	for _, g := range games {
		if NormalizeGameID(g.ID) == want {
			return g, true
		}
	}
	for _, g := range games {
		if slices.Contains(g.Aliases, want) {
			return g, true
		}
	}
	return Game{}, false
}

// FindGameDir locates the installed game folder for id under gamesDir.
func FindGameDir(gamesDir, id string) (string, bool) {
	if gamesDir == "" || id == "" {
		return "", false
	}
	want := NormalizeGameID(id)
	for _, name := range []string{id, want, want + "_game"} {
		path := filepath.Join(gamesDir, name)
		if dirExists(path) {
			return path, true
		}
	}
	games, err := ScanGames(gamesDir)
	if err != nil {
		return "", false
	}
	g, ok := FindGame(games, id)
	return g.Path, ok
}
