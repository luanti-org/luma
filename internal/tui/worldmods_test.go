package tui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/luanti-org/luma/internal/content"
	"github.com/luanti-org/luma/internal/contentdb"
	"github.com/luanti-org/luma/internal/engine"
	"github.com/luanti-org/luma/internal/update"
)

func setupWorldTestEnv(t *testing.T) (engine.Info, content.World) {
	t.Helper()
	root := t.TempDir()

	gamesDir := filepath.Join(root, "games")
	modsDir := filepath.Join(root, "mods")
	worldsDir := filepath.Join(root, "worlds")
	worldDir := filepath.Join(worldsDir, "myworld")

	// Game with one mod ("game_mod").
	writeTestMod(t, filepath.Join(gamesDir, "mygame", "mods", "game_mod"), "game_mod", "", 0)

	// Global mods: one enabled ("enabled_global"), one disabled ("disabled_global").
	writeTestMod(t, filepath.Join(modsDir, "enabled_global"), "enabled_global", "alice", 1)
	writeTestMod(t, filepath.Join(modsDir, "disabled_global"), "disabled_global", "bob", 1)

	// World without worldmods/ yet.
	if err := os.MkdirAll(worldDir, 0o755); err != nil {
		t.Fatal(err)
	}
	worldMT := "world_name = My World\ngameid = mygame\nload_mod_enabled_global = true\n"
	if err := os.WriteFile(filepath.Join(worldDir, "world.mt"), []byte(worldMT), 0o644); err != nil {
		t.Fatal(err)
	}

	eng := engine.Info{
		GamesDir:   gamesDir,
		ModsDir:    modsDir,
		WorldsDirs: []string{worldsDir},
	}
	w, err := content.ScanWorld(worldDir)
	if err != nil {
		t.Fatal(err)
	}
	return eng, w
}

func writeTestMod(t *testing.T, dir, name, author string, release int) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	conf := "name = " + name + "\n"
	if author != "" {
		conf += "author = " + author + "\n"
	}
	if err := os.WriteFile(filepath.Join(dir, "mod.conf"), []byte(conf), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "init.lua"), []byte("-- test\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	_ = release
}

func keyRune(r rune) tea.KeyMsg {
	return tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}}
}

func keyType(kt tea.KeyType) tea.KeyMsg {
	return tea.KeyMsg{Type: kt}
}

func TestInspectWorldTarget(t *testing.T) {
	eng, w := setupWorldTestEnv(t)
	writeTestMod(t, filepath.Join(w.WorldModsDir(), "local_wmod"), "local_wmod", "carol", 1)

	target, err := inspectWorldTarget(w, eng)
	if err != nil {
		t.Fatalf("inspectWorldTarget: %v", err)
	}

	installed := target.installedNames()
	for _, want := range []string{"game_mod", "enabled_global", "local_wmod"} {
		if !installed[want] {
			t.Errorf("expected %q in installedNames", want)
		}
	}
	if installed["disabled_global"] {
		t.Errorf("did not expect disabled_global in installedNames")
	}
	if !target.disabledMods["disabled_global"] {
		t.Errorf("expected disabled_global in disabledMods")
	}

	if got := target.conflictWarning("game_mod"); !strings.Contains(got, "from its game") {
		t.Errorf("unexpected game conflict warning: %q", got)
	}
	if got := target.conflictWarning("enabled_global"); !strings.Contains(got, "from mods/, which overrides worldmods") {
		t.Errorf("unexpected mods/ conflict warning: %q", got)
	}
	if got := target.conflictWarning("local_wmod"); !strings.Contains(got, "already installed in worldmods") {
		t.Errorf("unexpected worldmods conflict warning: %q", got)
	}
	if got := target.conflictWarning("fresh_mod"); got != "" {
		t.Errorf("expected empty conflict warning for fresh_mod, got %q", got)
	}

	if got := target.engInfo(eng).ModsDir; got != w.WorldModsDir() {
		t.Errorf("engInfo().ModsDir = %q, want %q", got, w.WorldModsDir())
	}
}

func TestInspectWorldTargetEmbeddedGame(t *testing.T) {
	eng, w := setupWorldTestEnv(t)
	writeTestMod(t, filepath.Join(w.EmbeddedGameDir(), "mods", "emb_mod"), "emb_mod", "", 0)

	w2, err := content.ScanWorld(w.Path)
	if err != nil {
		t.Fatal(err)
	}
	target, err := inspectWorldTarget(w2, eng)
	if err != nil {
		t.Fatalf("inspectWorldTarget: %v", err)
	}
	if len(target.disabledMods) != 0 {
		t.Errorf("expected no disabledMods for embedded game, got %v", target.disabledMods)
	}
	if !target.installedNames()["emb_mod"] {
		t.Errorf("expected emb_mod in installedNames")
	}
}

func TestWorldDetailRowNavigationAndActions(t *testing.T) {
	eng, w := setupWorldTestEnv(t)
	m := New(eng, nil, "").openWorldDetail(w)
	m.browsePackages = []contentdb.Package{} // avoid network fetch in openBrowseForWorld

	if m.screen != screenWorldDetail || m.worldCursor != worldActConfigMods {
		t.Fatalf("unexpected initial state: screen=%v cursor=%d", m.screen, m.worldCursor)
	}

	view := m.View()
	for _, want := range []string{"Configure mods", "Manage worldmods", "Install mods from ContentDB", "Inspect players", "Inspect mod storage"} {
		if !strings.Contains(view, want) {
			t.Fatalf("expected action row %q in view:\n%s", want, view)
		}
	}

	// Move down to second row ("Manage worldmods").
	next, _ := m.Update(keyType(tea.KeyDown))
	m = next.(model)
	if m.worldCursor != worldActMods || m.worldScroll != 0 {
		t.Fatalf("expected cursor=%d scroll=0, got cursor=%d scroll=%d", worldActMods, m.worldCursor, m.worldScroll)
	}

	// Move down through remaining action rows, then scroll body.
	for _, want := range []int{worldActInstall, worldActPlayers, worldActModStorage, worldActModStorage} {
		next, _ = m.Update(keyType(tea.KeyDown))
		m = next.(model)
		if m.worldCursor != want {
			t.Fatalf("expected cursor=%d, got %d", want, m.worldCursor)
		}
	}

	// Move back up to "Install mods from ContentDB" and open world-scoped Browse.
	for m.worldScroll > 0 || m.worldCursor > worldActInstall {
		next, _ = m.Update(keyType(tea.KeyUp))
		m = next.(model)
	}

	// Enter opens world-scoped Browse.
	next, _ = m.Update(keyType(tea.KeyEnter))
	m = next.(model)
	if m.screen != screenBrowse || m.browseWorld == nil || m.browseReturn != screenWorldDetail {
		t.Fatalf("expected world-scoped browse, got screen=%v browseWorld=%v ret=%v", m.screen, m.browseWorld, m.browseReturn)
	}

	// Esc returns to world detail.
	next, _ = m.Update(keyType(tea.KeyEsc))
	m = next.(model)
	if m.screen != screenWorldDetail {
		t.Fatalf("expected return to screenWorldDetail, got %v", m.screen)
	}

	// Up to first row and Enter opens worldmods.
	next, _ = m.Update(keyType(tea.KeyUp))
	m = next.(model)
	next, _ = m.Update(keyType(tea.KeyEnter))
	m = next.(model)
	if m.screen != screenMods || m.modsWorld == nil {
		t.Fatalf("expected world-scoped mods screen, got screen=%v modsWorld=%v", m.screen, m.modsWorld)
	}
}

func TestWorldModsScreenAndStateReset(t *testing.T) {
	eng, w := setupWorldTestEnv(t)
	m := New(eng, nil, "")
	m.browsePackages = []contentdb.Package{}

	// Simulate prior global mods check state.
	m.modsLastChecked = time.Now()
	m.modUpdates = []update.ModUpdate{{Mod: content.Mod{Name: "old"}, LatestRelease: 2}}

	// Open worldmods when worldmods/ does not exist yet: should not error.
	next, _ := m.openWorldMods(w)
	m = next.(model)
	if m.modsErr != nil {
		t.Fatalf("expected nil modsErr for missing worldmods/, got %v", m.modsErr)
	}
	if !m.modsLastChecked.IsZero() || len(m.modUpdates) != 0 {
		t.Errorf("expected mods state to be reset when switching to world")
	}

	view := m.View()
	if !strings.Contains(view, "worldmods of My World") {
		t.Errorf("expected worldmods header, got:\n%s", view)
	}
	if !strings.Contains(view, "Install mods from ContentDB") {
		t.Errorf("expected Install mods from ContentDB row, got:\n%s", view)
	}

	// Move down to row 2 (modsCmdGame) even though worldmods/ is empty.
	next, _ = m.Update(keyType(tea.KeyDown))
	m = next.(model)
	next, _ = m.Update(keyType(tea.KeyDown))
	m = next.(model)
	if m.modsCursor != modsCmdGame {
		t.Fatalf("expected modsCursor=%d, got %d", modsCmdGame, m.modsCursor)
	}

	// Enter on row 2 opens browse for world returning to screenMods.
	next, _ = m.Update(keyType(tea.KeyEnter))
	m = next.(model)
	if m.screen != screenBrowse || m.browseReturn != screenMods {
		t.Fatalf("expected browse returning to screenMods, got screen=%v ret=%v", m.screen, m.browseReturn)
	}

	// Esc returns to screenMods, then Esc returns to screenWorldDetail.
	next, _ = m.Update(keyType(tea.KeyEsc))
	m = next.(model)
	if m.screen != screenMods {
		t.Fatalf("expected screenMods, got %v", m.screen)
	}
	next, _ = m.Update(keyType(tea.KeyEsc))
	m = next.(model)
	if m.screen != screenWorldDetail {
		t.Fatalf("expected screenWorldDetail, got %v", m.screen)
	}

	// Switching back to global Mods from menu resets modsWorld.
	m.screen = screenMenu
	m.cursor = 1 // Mods
	m.modsLastChecked = time.Now()
	next, _ = m.Update(keyType(tea.KeyEnter))
	m = next.(model)
	if m.screen != screenMods || m.modsWorld != nil || !m.modsLastChecked.IsZero() {
		t.Fatalf("expected global mods with reset state, got screen=%v world=%v", m.screen, m.modsWorld)
	}
}

func TestWorldBrowseAndConflictWarning(t *testing.T) {
	eng, w := setupWorldTestEnv(t)
	m := New(eng, nil, "")
	m.browsePackages = []contentdb.Package{
		{Author: "alice", Name: "enabled_global", Title: "Enabled Global", Type: "mod", Release: 2},
		{Author: "dave", Name: "some_game", Title: "Some Game", Type: "game", Release: 1},
	}

	next, _ := m.openBrowseForWorld(w, screenWorldDetail)
	m = next.(model)

	if m.browseFilter != browseFilterMods {
		t.Fatalf("expected browseFilter=%d (Mods), got %d", browseFilterMods, m.browseFilter)
	}
	if got := m.browseEngInfo().ModsDir; got != w.WorldModsDir() {
		t.Fatalf("expected browseEngInfo.ModsDir=%q, got %q", w.WorldModsDir(), got)
	}

	// Tab / 1 should not switch away from Mods tab.
	next, _ = m.Update(keyType(tea.KeyTab))
	m = next.(model)
	next, _ = m.Update(keyRune('1'))
	m = next.(model)
	if m.browseFilter != browseFilterMods {
		t.Fatalf("expected browseFilter locked to %d, got %d", browseFilterMods, m.browseFilter)
	}
	if list := m.browseList(); len(list) != 1 || list[0].Name != "enabled_global" {
		t.Fatalf("expected only mod package in list, got %+v", list)
	}

	// Open detail for conflicting mod ("enabled_global" is loaded from mods/).
	pkg := m.browseList()[0]
	m.browseSelected = pkg
	m.browseDetails = &contentdb.PackageDetails{}
	m.screen = screenBrowseDetail
	detailView := m.View()
	if !strings.Contains(detailView, "overrides worldmods") {
		t.Errorf("expected conflict warning on detail view:\n%s", detailView)
	}

	// Resolving with no deps must still open confirmation dialog because of browseConflict.
	next, _ = m.startBrowseInstall(pkg)
	m = next.(model)
	if m.browseConflict == "" {
		t.Fatalf("expected browseConflict to be set")
	}
	next, _ = m.handleBrowseResolved(browseResolvedMsg{
		id:      packageID(pkg),
		hasDeps: false,
	})
	m = next.(model)
	if m.screen != screenBrowseInstall {
		t.Fatalf("expected screenBrowseInstall on conflict even with no deps, got %v", m.screen)
	}

	installView := m.View()
	if !strings.Contains(installView, "warning:") || !strings.Contains(installView, "which overrides") {
		t.Errorf("expected warning in install dialog:\n%s", installView)
	}
	if strings.Contains(installView, "Base game for dependencies") {
		t.Errorf("did not expect Base game row in world install dialog:\n%s", installView)
	}
}
