package tui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/luanti-org/luma/internal/content"
)

func TestWorldModConfigToggleSaveAndDiscard(t *testing.T) {
	eng, w := setupWorldTestEnv(t)

	// Add a mod that depends on disabled_global, and a modpack with two members.
	appDir := filepath.Join(eng.ModsDir, "app_mod")
	if err := os.MkdirAll(appDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(appDir, "mod.conf"), []byte("name = app_mod\ndepends = disabled_global\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(appDir, "init.lua"), []byte(""), 0o644); err != nil {
		t.Fatal(err)
	}

	packDir := filepath.Join(eng.ModsDir, "pack")
	if err := os.MkdirAll(packDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(packDir, "modpack.conf"), []byte("name = pack\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	writeTestMod(t, filepath.Join(packDir, "p1"), "p1", "", 0)
	writeTestMod(t, filepath.Join(packDir, "p2"), "p2", "", 0)

	m := New(eng, nil, "").openWorldDetail(w)

	// Enter on row 0 ("Configure mods") opens screenWorldModConfig.
	next, _ := m.Update(keyType(tea.KeyEnter))
	m = next.(model)
	if m.screen != screenWorldModConfig {
		t.Fatalf("expected screenWorldModConfig, got %v", m.screen)
	}

	// Row 0 is app_mod (sorted: app_mod, disabled_global, enabled_global, pack).
	// Toggling app_mod on should auto-enable disabled_global.
	next, _ = m.Update(keyRune(' '))
	m = next.(model)
	if !m.worldModCfgEnabled["app_mod"] || !m.worldModCfgEnabled["disabled_global"] {
		t.Fatalf("expected app_mod and auto-dep disabled_global enabled, got %v", m.worldModCfgEnabled)
	}
	if !strings.Contains(m.worldModCfgMsg, "auto-enabled deps: disabled_global") {
		t.Errorf("expected auto-enabled dep message, got %q", m.worldModCfgMsg)
	}
	if !strings.Contains(m.View(), "[modified]") {
		t.Errorf("expected [modified] in view:\n%s", m.View())
	}

	// First Esc warns about unsaved changes instead of leaving.
	next, _ = m.Update(keyType(tea.KeyEsc))
	m = next.(model)
	if m.screen != screenWorldModConfig || !m.worldModCfgConfirmDiscard {
		t.Fatalf("expected discard confirmation on first Esc, screen=%v confirm=%v", m.screen, m.worldModCfgConfirmDiscard)
	}

	// Move down to pack (index 3), expand with right, toggle p1 on -> pack shows partial [-].
	for i := 0; i < 3; i++ {
		next, _ = m.Update(keyType(tea.KeyDown))
		m = next.(model)
	}
	next, _ = m.Update(keyType(tea.KeyRight))
	m = next.(model)
	next, _ = m.Update(keyType(tea.KeyDown)) // p1
	m = next.(model)
	next, _ = m.Update(keyRune(' '))
	m = next.(model)
	if !strings.Contains(m.View(), "[-] - pack [P] (1/2)") {
		t.Errorf("expected partial expanded pack in view:\n%s", m.View())
	}

	// Press 's' to save.
	next, _ = m.Update(keyRune('s'))
	m = next.(model)
	if m.worldModConfigDirty() {
		t.Fatalf("expected clean state after save")
	}
	if !strings.Contains(m.worldModCfgMsg, "saved 3 changes") {
		t.Errorf("unexpected save message: %q", m.worldModCfgMsg)
	}

	// Verify world.mt was written.
	w2, err := content.ScanWorld(w.Path)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"app_mod", "disabled_global", "enabled_global", "p1"} {
		if w2.EnabledMods[want] != "true" {
			t.Errorf("expected %q enabled in world.mt, got %v", want, w2.EnabledMods)
		}
	}

	// Esc now returns cleanly to screenWorldDetail with refreshed worldInfo.
	next, _ = m.Update(keyType(tea.KeyEsc))
	m = next.(model)
	if m.screen != screenWorldDetail {
		t.Fatalf("expected screenWorldDetail, got %v", m.screen)
	}
	if !strings.Contains(m.View(), "app_mod") {
		t.Errorf("expected refreshed world detail to show app_mod:\n%s", m.View())
	}
}

func TestWorldModConfigDiscardOnSecondEsc(t *testing.T) {
	eng, w := setupWorldTestEnv(t)
	mtPath := filepath.Join(w.Path, "world.mt")
	before, _ := os.ReadFile(mtPath)

	m := New(eng, nil, "").openWorldDetail(w).openWorldModConfig()
	next, _ := m.Update(keyRune(' ')) // toggle disabled_global
	m = next.(model)

	// Two Esc presses discard and return without touching world.mt.
	next, _ = m.Update(keyType(tea.KeyEsc))
	m = next.(model)
	next, _ = m.Update(keyType(tea.KeyEsc))
	m = next.(model)
	if m.screen != screenWorldDetail {
		t.Fatalf("expected screenWorldDetail after second Esc, got %v", m.screen)
	}
	after, _ := os.ReadFile(mtPath)
	if string(after) != string(before) {
		t.Errorf("discard modified world.mt")
	}
}

func TestWorldModConfigEmbeddedGame(t *testing.T) {
	eng, w := setupWorldTestEnv(t)
	if err := os.MkdirAll(filepath.Join(w.Path, "game"), 0o755); err != nil {
		t.Fatal(err)
	}
	w, err := content.ScanWorld(w.Path)
	if err != nil {
		t.Fatal(err)
	}

	m := New(eng, nil, "").openWorldDetail(w).openWorldModConfig()
	if m.worldModCfgErr == nil || !strings.Contains(m.View(), "embedded game") {
		t.Errorf("expected embedded game error in view:\n%s", m.View())
	}
}

func TestWorldModConfigCombinedMissingDeps(t *testing.T) {
	eng, w := setupWorldTestEnv(t)

	writeDepMod := func(name, deps string) {
		dir := filepath.Join(eng.ModsDir, name)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		conf := "name = " + name + "\n"
		if deps != "" {
			conf += "depends = " + deps + "\n"
		}
		if err := os.WriteFile(filepath.Join(dir, "mod.conf"), []byte(conf), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "init.lua"), []byte(""), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	writeDepMod("app_mod", "disabled_global")
	writeDepMod("mod_a", "ghost_a")
	writeDepMod("mod_b", "ghost_a, ghost_b")

	m := New(eng, nil, "").openWorldDetail(w).openWorldModConfig()
	m.width = 160
	m.height = 30

	toggleByName := func(name string) {
		t.Helper()
		for i, r := range m.worldModConfigRows() {
			if r.name == name {
				m.worldModCfgCursor = i
				next, _ := m.Update(keyRune(' '))
				m = next.(model)
				return
			}
		}
		t.Fatalf("row %q not found", name)
	}

	// Enable mod_a -> shows ghost_a.
	toggleByName("mod_a")
	if !strings.Contains(m.View(), "missing deps: ghost_a (for mod_a)") {
		t.Fatalf("expected ghost_a missing dep:\n%s", m.View())
	}

	// Enable mod_b -> combines ghost_a (for mod_a, mod_b) and ghost_b (for mod_b).
	toggleByName("mod_b")
	if !strings.Contains(m.View(), "missing deps: ghost_a (for mod_a, mod_b), ghost_b (for mod_b)") {
		t.Fatalf("expected combined missing deps:\n%s", m.View())
	}

	// Enable app_mod (auto-enables disabled_global), then disable disabled_global.
	toggleByName("app_mod")
	toggleByName("disabled_global")
	wantAll := "missing deps: disabled_global (for app_mod), ghost_a (for mod_a, mod_b), ghost_b (for mod_b)"
	if !strings.Contains(m.View(), wantAll) {
		t.Fatalf("expected %q in view:\n%s", wantAll, m.View())
	}

	// Toggling an unrelated mod keeps the combined missing deps visible.
	toggleByName("enabled_global")
	if !strings.Contains(m.View(), wantAll) {
		t.Fatalf("expected %q to persist after toggling unrelated mod:\n%s", wantAll, m.View())
	}

	// Re-enabling disabled_global and disabling mod_a updates the summary.
	toggleByName("disabled_global")
	toggleByName("mod_a")
	wantRemaining := "missing deps: ghost_a (for mod_b), ghost_b (for mod_b)"
	if !strings.Contains(m.View(), wantRemaining) {
		t.Fatalf("expected %q in view:\n%s", wantRemaining, m.View())
	}

	// Disabling mod_b clears the missing deps line.
	toggleByName("mod_b")
	if strings.Contains(m.View(), "missing deps:") {
		t.Fatalf("expected no missing deps after disabling mod_b:\n%s", m.View())
	}
}
