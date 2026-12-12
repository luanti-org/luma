package cli

import (
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/luanti-org/luma/internal/content"
	"github.com/luanti-org/luma/internal/engine"
)

type worldDumpJSON struct {
	World      string                                `json:"world"`
	Players    *[]content.Player                     `json:"players,omitempty"`
	ModStorage *map[string][]content.ModStorageEntry `json:"mod_storage,omitempty"`
}

func worldsDump(c *ctx, args []string) int {
	fs := c.newFlagSet()
	allPlayers := fs.BoolP("players", "p", false, "dump all players")
	onePlayer := fs.StringP("player", "P", "", "dump one named player")
	allStorage := fs.BoolP("mod-storage", "m", false, "dump all mod storage")
	oneMod := fs.StringP("mod", "M", "", "dump one mod's storage")
	asJSON := fs.BoolP("json", "j", false, "output as JSON")

	if code, done := c.parseOnly(fs, args); done {
		return code
	}

	wantPlayers := *allPlayers || *onePlayer != ""
	wantStorage := *allStorage || *oneMod != ""
	if !wantPlayers && !wantStorage {
		fs.Usage()
		return exitUsage
	}
	if *allPlayers && *onePlayer != "" {
		return c.usageErr("%s: --players and --player can't be used together", fs.Name())
	}
	if *allStorage && *oneMod != "" {
		return c.usageErr("%s: --mod-storage and --mod can't be used together", fs.Name())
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

	var players []content.Player
	if wantPlayers {
		var authWarn error
		if *onePlayer != "" {
			var found bool
			var p content.Player
			p, found, authWarn, err = content.ReadPlayer(w, *onePlayer)
			if err != nil {
				return c.err("reading players of %s: %v", w.Path, err)
			}
			if !found {
				return c.err("player %q not found in world %q", *onePlayer, w.Name)
			}
			players = []content.Player{p}
		} else {
			players, authWarn, err = content.ReadPlayers(w)
			if err != nil {
				return c.err("reading players of %s: %v", w.Path, err)
			}
			if players == nil {
				players = []content.Player{}
			}
		}
		if authWarn != nil {
			fmt.Fprintln(c.stderr, "luma: warning:", authWarn)
		}
	}

	var storage map[string][]content.ModStorageEntry
	if wantStorage {
		if *oneMod != "" {
			entries, err := content.ReadModStorage(w, *oneMod)
			if err != nil {
				return c.err("reading mod storage of %s: %v", w.Path, err)
			}
			if len(entries) == 0 {
				return c.err("no mod storage found for %q in world %q", *oneMod, w.Name)
			}
			storage = map[string][]content.ModStorageEntry{*oneMod: entries}
		} else {
			storage, err = content.ReadAllModStorage(w)
			if err != nil {
				return c.err("reading mod storage of %s: %v", w.Path, err)
			}
			if storage == nil {
				storage = map[string][]content.ModStorageEntry{}
			}
		}
	}

	if *asJSON {
		out := worldDumpJSON{World: w.Name}
		if wantPlayers {
			out.Players = &players
		}
		if wantStorage {
			out.ModStorage = &storage
		}
		enc := json.NewEncoder(c.stdout)
		enc.SetIndent("", "  ")
		enc.SetEscapeHTML(false)
		if err := enc.Encode(out); err != nil {
			return c.err("encoding JSON: %v", err)
		}
		return exitOK
	}

	needSep := false
	if wantPlayers {
		printPlayersDump(c.stdout, players)
		needSep = true
	}
	if wantStorage {
		if needSep {
			fmt.Fprintln(c.stdout)
		}
		printModStorageDump(c.stdout, storage)
	}

	return exitOK
}

func printPlayersDump(w io.Writer, players []content.Player) {
	if len(players) == 0 {
		fmt.Fprintln(w, "No players found.")
		return
	}

	for i, p := range players {
		if i > 0 {
			fmt.Fprintln(w)
		}
		fmt.Fprintf(w, "Player: %s\n", p.Name)
		fmt.Fprintf(w, "  Position:   (%.1f, %.1f, %.1f)\n", p.Pos.X, p.Pos.Y, p.Pos.Z)
		fmt.Fprintf(w, "  Pitch/Yaw:  %.1f / %.1f\n", p.Pitch, p.Yaw)
		fmt.Fprintf(w, "  HP/Breath:  %d / %d\n", p.HP, p.Breath)
		if p.CreationDate != "" {
			fmt.Fprintf(w, "  Created:    %s\n", p.CreationDate)
		}
		if p.ModificationDate != "" {
			fmt.Fprintf(w, "  Modified:   %s\n", p.ModificationDate)
		}
		if p.LastLogin > 0 {
			ts := time.Unix(p.LastLogin, 0).UTC().Format("2006-01-02 15:04:05 UTC")
			fmt.Fprintf(w, "  Last login: %s\n", ts)
		}
		if len(p.Privileges) > 0 {
			fmt.Fprintf(w, "  Privileges: %s\n", strings.Join(p.Privileges, ", "))
		}

		if len(p.Metadata) > 0 {
			fmt.Fprintf(w, "  Metadata (%d):\n", len(p.Metadata))
			for _, k := range slices.Sorted(maps.Keys(p.Metadata)) {
				printKeyValue(w, "    ", k, p.Metadata[k])
			}
		}

		if len(p.Inventories) > 0 {
			fmt.Fprintf(w, "  Inventories (%d):\n", len(p.Inventories))
			for _, inv := range p.Inventories {
				unit := "slots"
				if inv.Size == 1 {
					unit = "slot"
				}
				if inv.Width > 0 {
					fmt.Fprintf(w, "    %s (%d %s, width %d):\n", inv.Name, inv.Size, unit, inv.Width)
				} else {
					fmt.Fprintf(w, "    %s (%d %s):\n", inv.Name, inv.Size, unit)
				}
				if len(inv.Items) == 0 {
					fmt.Fprintln(w, "      (empty)")
					continue
				}
				for _, item := range inv.Items {
					fmt.Fprintf(w, "      [%d] %s\n", item.Slot, item.Item)
				}
			}
		}
	}
}

func printModStorageDump(w io.Writer, storage map[string][]content.ModStorageEntry) {
	if len(storage) == 0 {
		fmt.Fprintln(w, "No mod storage entries found.")
		return
	}

	modNames := slices.Sorted(maps.Keys(storage))
	for i, mod := range modNames {
		if i > 0 {
			fmt.Fprintln(w)
		}
		entries := storage[mod]
		fmt.Fprintf(w, "Mod storage: %s (%d)\n", mod, len(entries))
		for _, e := range entries {
			printKeyValue(w, "  ", content.FormatStorageBytes(e.Key), content.FormatStorageBytes(e.Value))
		}
	}
}

func printKeyValue(w io.Writer, indent, key, val string) {
	if !strings.Contains(val, "\n") {
		fmt.Fprintf(w, "%s%s = %s\n", indent, key, val)
		return
	}
	lines := strings.Split(val, "\n")
	fmt.Fprintf(w, "%s%s = %s\n", indent, key, lines[0])
	cont := indent + "  "
	for _, l := range lines[1:] {
		fmt.Fprintf(w, "%s%s\n", cont, l)
	}
}
