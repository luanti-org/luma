package tui

import (
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/luanti-org/luma/internal/content"
	"github.com/luanti-org/luma/internal/contentdb"
	"github.com/luanti-org/luma/internal/engine"
	"github.com/luanti-org/luma/internal/update"
	"github.com/luanti-org/luma/internal/util"
)

// Rows of the confirm screen, see confirmRows.
const (
	confirmRowDeps = iota
	confirmRowContinue
	confirmRowCancel
)

// modDepsResolvedMsg is delivered when resolveModDepsCmd finishes.
type modDepsResolvedMsg struct {
	index map[string]contentdb.Package // nil if it could not be fetched
	plan  update.DepPlan
	err   error
}

// resolveModDepsCmd plans the new dependencies of queue, counting the base game's mods as installed.
func (m model) resolveModDepsCmd(queue []update.ModUpdate) tea.Cmd {
	client := m.cdb
	engInfo := m.engInfo
	index := m.packageIndex
	game := m.modsGame
	var world *content.World
	if m.modsWorld != nil {
		w := m.modsWorld.info.World
		world = &w
	}

	return func() tea.Msg {
		installed, err := installedModNames(engInfo, game, world)
		if err != nil {
			return modDepsResolvedMsg{err: err}
		}

		if index == nil {
			index, err = update.FetchPackageIndex(client, engInfo)
			if err != nil {
				return modDepsResolvedMsg{err: fmt.Errorf("fetching package list: %w", err)}
			}
		}

		plan, err := update.ResolveModDeps(client, queue, installed, index, nil)
		return modDepsResolvedMsg{index: index, plan: plan, err: err}
	}
}

// installedModNames returns the mod names in the mods folder (or loaded by world), plus those of game if set.
func installedModNames(engInfo engine.Info, game content.Game, world *content.World) (map[string]bool, error) {
	if world != nil {
		target, err := inspectWorldTarget(*world, engInfo)
		if err != nil {
			return nil, err
		}
		return target.installedNames(), nil
	}

	mods, err := content.ScanMods(engInfo.ModsDir)
	if err != nil {
		return nil, err
	}
	installed := content.ProvidedModNames(mods)

	if game.ID != "" {
		if _, err := os.Stat(game.Path); err != nil {
			return nil, fmt.Errorf("game not installed: %s", game.ID)
		}

		gameMods, err := content.ScanMods(filepath.Join(game.Path, "mods"))
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return nil, fmt.Errorf("scanning mods of game %s: %w", game.ID, err)
		}
		maps.Copy(installed, content.ProvidedModNames(gameMods))
	}

	return installed, nil
}

// handleModDepsResolved starts the run when nothing new is needed and resolving worked, else asks first.
func (m model) handleModDepsResolved(msg modDepsResolvedMsg) (tea.Model, tea.Cmd) {
	m.modsResolving = false
	m.modActionInProgress = false

	if msg.index != nil {
		m.packageIndex = msg.index
	}

	if msg.err == nil && len(msg.plan.Install) == 0 && len(msg.plan.NotFound) == 0 {
		return m.beginModRun(m.pendingUpdates, nil)
	}

	m.modsResolveErr = msg.err
	m.pendingDeps = msg.plan
	m.confirmInstallDeps = true
	m.confirmReturn = m.screen
	// on Cancel, so a key pressed before the screen appeared changes nothing
	m.confirmCursor = len(m.confirmRows()) - 1
	m.screen = screenUpdateConfirm

	return m, nil
}

// confirmRows lists the selectable rows, the checkbox only for updates that would install something.
func (m model) confirmRows() []int {
	if len(m.pendingDeps.Install) == 0 || len(m.pendingUpdates) == 0 {
		return []int{confirmRowContinue, confirmRowCancel}
	}
	return []int{confirmRowDeps, confirmRowContinue, confirmRowCancel}
}

func (m model) updateUpdateConfirm(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	rows := m.confirmRows()

	switch msg.String() {
	case "q":
		return m, tea.Quit

	case "esc", "backspace":
		return m.cancelUpdateConfirm(), nil

	case "up", "k":
		if m.confirmCursor > 0 {
			m.confirmCursor--
		}

	case "down", "j":
		if m.confirmCursor < len(rows)-1 {
			m.confirmCursor++
		}

	case "enter", " ":
		switch rows[m.confirmCursor] {
		case confirmRowDeps:
			m.confirmInstallDeps = !m.confirmInstallDeps

		case confirmRowContinue:
			var deps []update.DepInstall
			if m.confirmInstallDeps {
				deps = m.pendingDeps.Install
			}
			m.screen = m.confirmReturn
			if len(m.pendingUpdates) == 0 {
				return m.beginDepsInstall(deps)
			}
			return m.beginModRun(m.pendingUpdates, deps)

		case confirmRowCancel:
			return m.cancelUpdateConfirm(), nil
		}
	}

	return m, nil
}

func (m model) cancelUpdateConfirm() model {
	m.screen = m.confirmReturn
	m.pendingUpdates = nil
	m.pendingDeps = update.DepPlan{}
	m.modsResolveErr = nil

	return m
}

func (m model) confirmRowLabel(row int) string {
	switch row {
	case confirmRowDeps:
		box := "[ ]"
		if m.confirmInstallDeps {
			box = "[x]"
		}
		return box + " Install missing dependencies"
	case confirmRowContinue:
		if m.modsResolveErr != nil {
			return "Update without dependencies"
		}
		return "Continue"
	default:
		return "Cancel"
	}
}

func (m model) viewUpdateConfirm() string {
	installOnly := len(m.pendingUpdates) == 0

	verb, n, noun := "update", len(m.pendingUpdates), "mod"
	if installOnly {
		verb, n, noun = "install", len(m.pendingDeps.Install), "package"
	}
	if n != 1 {
		noun += "s"
	}
	s := fmt.Sprintf("%s %d %s\n\n", verb, n, noun)

	var body []styledLine
	add := func(text string, style *lipgloss.Style) { body = append(body, styledLine{text, style}) }

	if m.modsResolveErr != nil {
		for _, line := range wrapText(fmt.Sprintf("could not resolve dependencies: %v", m.modsResolveErr), m.width) {
			add(line, &util.ErrorStyle)
		}
		add("", nil)
	}

	if len(m.pendingDeps.Install) > 0 {
		heading := "new dependencies:"
		if installOnly {
			heading = "to install:"
		}
		add(heading, nil)
		for _, d := range m.pendingDeps.Install {
			add(fmt.Sprintf("  %s/%s %d (%s, needed by %s)",
				d.Package.Author, d.Package.Name, d.Package.Release, d.Dep, d.RequiredBy), nil)
			if m.modsDisabled()[d.Dep] {
				add("    also in mods/, not enabled in this world", &util.WarnStyle)
			}
		}
		add("", nil)
	}

	if len(m.pendingDeps.NotFound) > 0 {
		add("dependencies not found:", nil)
		for _, d := range m.pendingDeps.NotFound {
			add(fmt.Sprintf("  %s (needed by %s)", d.Dep, d.RequiredBy), &util.MutedStyle)
		}
		add("", nil)
	}

	// last, so a short terminal cuts this list rather than the dependencies
	if !installOnly {
		add("mods to update:", nil)
	}
	for _, u := range m.pendingUpdates {
		current := "?"
		if u.Mod.Release > 0 {
			current = fmt.Sprint(u.Mod.Release)
		}
		add(fmt.Sprintf("  %s %s -> %d", u.Mod.Name, current, u.LatestRelease), nil)
	}
	if n := len(body); n > 0 && body[n-1].text == "" {
		body = body[:n-1]
	}

	rows := m.confirmRows()
	help := helpLine(m.width, "up/down", "to move", "enter", "to select", "esc/backspace", "to cancel", "q", "to quit")
	space := m.listRows(5 + len(rows) + strings.Count(help, "\n"))
	if len(body) > space {
		hidden := len(body) - space + 1
		body = append(body[:space-1:space-1], styledLine{text: fmt.Sprintf("  (%d more lines)", hidden)})
	}

	for _, line := range body {
		s += line.render(m.width) + "\n"
	}
	s += "\n"

	for i, row := range rows {
		cursor := " "
		if m.confirmCursor == i {
			cursor = ">"
		}
		s += selectRow(truncate(fmt.Sprintf("%s %s", cursor, m.confirmRowLabel(row)), m.width), m.confirmCursor == i) + "\n"
	}

	s += "\n" + help

	return s
}
