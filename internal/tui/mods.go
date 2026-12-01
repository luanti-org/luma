package tui

import (
	"fmt"
	"slices"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/luanti-org/luma/internal/content"
	"github.com/luanti-org/luma/internal/update"
	"github.com/luanti-org/luma/internal/util"
)

// Command rows shown above the mod list on the mods screen, in cursor order.
const (
	modsCmdCheckUpdates = iota
	modsCmdUpdateAll
	modsCmdGame
	modsRowCount // one past the last row, i.e. the row count
)

func (m *model) resetModsState() {
	m.modsCursor = 0
	m.modsLastChecked = time.Time{}
	m.modsUpdateErr = nil
	m.modUpdates = nil
	m.modUpdateQueue = nil
	m.modUpdateIdx = 0
	m.modUpdateResults = nil
	m.depsRunPath = ""
}

// openWorldMods opens the mods screen scoped to w's worldmods/ folder.
func (m model) openWorldMods(w content.World) (tea.Model, tea.Cmd) {
	if m.modActionInProgress && (m.modsWorld == nil || m.modsWorld.info.Path != w.Path) {
		return m, nil
	}
	if m.modsWorld == nil || m.modsWorld.info.Path != w.Path {
		m.resetModsState()
	}
	if !m.modActionInProgress {
		target, err := inspectWorldTarget(w, m.engInfo)
		if err != nil {
			m.modsWorld = nil
			m.mods = nil
			m.modsErr = err
			m.screen = screenMods
			return m, nil
		}
		m.modsWorld = target
		m.mods, m.modsErr = scanModsDir(target.info.WorldModsDir(), true)
		m.modsCursor = min(m.modsCursor, max(modsRowCount+len(m.mods)-1, 0))
	}
	m.screen = screenMods
	return m, nil
}

// modUpdatesCheckedMsg is delivered when checkModUpdatesCmd's ContentDB request finishes
type modUpdatesCheckedMsg struct {
	updates []update.ModUpdate
	err     error
}

// checkModUpdatesCmd runs the blocking ContentDB update
func (m model) checkModUpdatesCmd() tea.Cmd {
	mods := m.mods
	client := m.cdb
	engInfo := m.engInfo

	return func() tea.Msg {
		updates, err := update.CheckAllModUpdates(mods, client, engInfo)
		return modUpdatesCheckedMsg{updates: updates, err: err}
	}
}

// modRunStep is one download of an update run, a new dependency or a mod update.
type modRunStep struct {
	isDep  bool
	dep    update.DepInstall
	update update.ModUpdate
}

// modUpdateResult is one step's outcome from an update run.
type modUpdateResult struct {
	step modRunStep
	err  error
}

// modUpdateStepMsg is delivered when one step's download+install finishes.
type modUpdateStepMsg struct {
	index int // position in m.modUpdateQueue that was just attempted
	err   error
}

// updateModStepCmd downloads and installs a single step,
// one mod at a time.
// Chaining these is what lets the UI show per-mod progress as each step completes
func (m model) updateModStepCmd(index int) tea.Cmd {
	client := m.cdb
	modsDir := m.modsDir()
	step := m.modUpdateQueue[index]

	return func() tea.Msg {
		var err error
		if step.isDep {
			err = update.InstallDep(client, modsDir, step.dep)
		} else {
			err = update.UpdateMod(client, step.update)
		}
		return modUpdateStepMsg{index: index, err: err}
	}
}

// handleModUpdateStep records one step's result and either
// kicks off the next one or, once done, ends the mod action.
func (m model) handleModUpdateStep(msg modUpdateStepMsg) (tea.Model, tea.Cmd) {
	m.modUpdateResults = append(m.modUpdateResults, modUpdateResult{
		step: m.modUpdateQueue[msg.index],
		err:  msg.err,
	})
	m.modUpdateIdx = msg.index + 1

	if m.modUpdateIdx < len(m.modUpdateQueue) {
		return m, m.updateModStepCmd(m.modUpdateIdx)
	}

	m.modsUpdating = false
	m.modActionInProgress = false

	var remaining []update.ModUpdate
	for _, u := range m.modUpdates {
		if !m.modUpdateSucceeded(u.Mod.Path) {
			remaining = append(remaining, u)
		}
	}
	m.modUpdates = remaining

	m.mods, m.modsErr = scanModsDir(m.modsDir(), m.modsWorld != nil)
	if m.modsWorld != nil {
		if target, err := inspectWorldTarget(m.modsWorld.info.World, m.engInfo); err == nil {
			m.modsWorld = target
		}
	}
	m.modsCursor = min(m.modsCursor, max(modsRowCount+len(m.mods)-1, 0))
	for _, mod := range m.mods {
		if mod.Path == m.selectedMod.Path {
			m.selectedMod = mod // the detail screen may be open on it
		}
		if mod.Path == m.depsMod.Path {
			m.depsMod = mod
		}
	}

	if m.screen == screenModDeps {
		m.depsLoading = true
		return m, m.listModDepsCmd(m.depsMod)
	}

	return m, nil
}

// modUpdateSucceeded reports whether the last run updated the mod at path.
func (m model) modUpdateSucceeded(path string) bool {
	for _, r := range m.modUpdateResults {
		if !r.step.isDep && r.step.update.Mod.Path == path && r.err == nil {
			return true
		}
	}

	return false
}

// startModUpdates resolves the dependencies of queue first, the run starts once that is done.
func (m model) startModUpdates(queue []update.ModUpdate) (tea.Model, tea.Cmd) {
	if m.busy() || len(queue) == 0 {
		return m, nil
	}

	m.modActionInProgress = true
	m.modsResolving = true
	m.modsResolveErr = nil
	m.pendingUpdates = queue
	m.depsRunPath = ""

	return m, m.resolveModDepsCmd(queue)
}

// beginModRun installs deps, then applies updates.
func (m model) beginModRun(updates []update.ModUpdate, deps []update.DepInstall) (tea.Model, tea.Cmd) {
	var queue []modRunStep
	for _, d := range deps {
		queue = append(queue, modRunStep{isDep: true, dep: d})
	}
	for _, u := range updates {
		queue = append(queue, modRunStep{update: u})
	}

	m.pendingUpdates = nil
	m.pendingDeps = update.DepPlan{}
	m.modsResolveErr = nil

	m.modActionInProgress = true
	m.modsUpdating = true
	m.modUpdateQueue = queue
	m.modUpdateIdx = 0
	m.modUpdateResults = nil

	return m, m.updateModStepCmd(0)
}

func (m model) updateMods(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	maxCursor := 0
	if m.modsErr == nil {
		maxCursor = modsRowCount - 1
		if len(m.mods) > 0 {
			maxCursor = modsRowCount + len(m.mods) - 1
		}
	}

	switch msg.String() {
	case "q":
		return m, tea.Quit

	case "esc", "backspace":
		if m.modsWorld != nil {
			m = m.refreshWorldDetail()
			m.screen = screenWorldDetail
		} else {
			m.screen = screenMenu
		}

	case "u":
		if m.modsCursor < modsRowCount || len(m.mods) == 0 {
			break
		}
		mod := m.mods[m.modsCursor-modsRowCount]
		for _, u := range m.modUpdates {
			if u.Mod.Path == mod.Path {
				return m.startModUpdates([]update.ModUpdate{u})
			}
		}

	case "up", "k":
		if m.modsCursor > 0 {
			m.modsCursor--
		}

	case "down", "j":
		if m.modsCursor < maxCursor {
			m.modsCursor++
		}

	case "enter", " ":
		if m.modsErr != nil {
			break
		}

		if m.modsCursor < modsRowCount {
			switch m.modsCursor {
			case modsCmdCheckUpdates:
				if m.busy() {
					break
				}
				m.modActionInProgress = true
				m.modsChecking = true
				m.modsUpdateErr = nil
				return m, m.checkModUpdatesCmd()

			case modsCmdUpdateAll:
				queue := append([]update.ModUpdate(nil), m.modUpdates...)
				return m.startModUpdates(queue)

			case modsCmdGame:
				if m.modsWorld != nil {
					if !m.browseInstalling && !m.browseResolving {
						return m.openBrowseForWorld(m.modsWorld.info.World, screenMods)
					}
					break
				}
				if m.busy() {
					break
				}
				return m.openGamePicker(screenMods), nil
			}
			break
		}

		if len(m.mods) > 0 {
			m.selectedMod = m.mods[m.modsCursor-modsRowCount]
			m.modpackModsCursor = 0
			m.modpackMods = m.mods[m.modsCursor-modsRowCount].ModpackMods
			m.screen = screenModDetail
		}
	}

	return m, nil
}

// modHasUpdate reports whether mod was flagged by the last update check.
func (m model) modHasUpdate(mod content.Mod) bool {
	for _, u := range m.modUpdates {
		if u.Mod.Path == mod.Path {
			return true
		}
	}

	return false
}

// modsCommandLabel returns the label for a command row (< modsRowCount).
func (m model) modsCommandLabel(row int) string {
	switch row {
	case modsCmdCheckUpdates:
		return checkUpdatesLabel(m.modsChecking, m.modsUpdateErr, m.modsLastChecked)
	case modsCmdUpdateAll:
		return m.updateAllLabel()
	case modsCmdGame:
		if m.modsWorld != nil {
			return "Install mods from ContentDB"
		}
		return "Base game for dependencies: " + gameLabel(m.modsGame)
	default:
		return ""
	}
}

func (m model) updateAllLabel() string {
	if m.modsResolving {
		return "Resolving dependencies..."
	}
	if m.modsUpdating {
		verb := "Installing"
		if slices.ContainsFunc(m.modUpdateQueue, func(s modRunStep) bool { return !s.isDep }) {
			verb = "Updating mods"
		}
		return fmt.Sprintf("%s... (%d/%d)", verb, m.modUpdateIdx, len(m.modUpdateQueue))
	}

	label := "Update all (no updates available)"
	if len(m.modUpdates) > 0 {
		label = fmt.Sprintf("Update all (%d available)", len(m.modUpdates))
	}
	if len(m.modUpdateResults) > 0 {
		label += fmt.Sprintf(" [last run: %d/%d succeeded]",
			len(m.modUpdateResults)-countModUpdateErrs(m.modUpdateResults), len(m.modUpdateResults))
	}

	return label
}

func countModUpdateErrs(results []modUpdateResult) int {
	n := 0
	for _, r := range results {
		if r.err != nil {
			n++
		}
	}
	return n
}

func checkUpdatesLabel(checking bool, err error, lastChecked time.Time) string {
	switch {
	case checking:
		return "Checking for updates..."
	case err != nil:
		return fmt.Sprintf("Check for updates (last check failed: %v)", err)
	case !lastChecked.IsZero():
		age := time.Since(lastChecked).Round(time.Second)
		return fmt.Sprintf("Check for updates [last checked: %s ago]", age)
	default:
		return "Check for updates"
	}
}

func (m model) viewMods() string {
	s := fmt.Sprintf("mods in %s\n\n", m.engInfo.ModsDir)
	if m.modsWorld != nil {
		s = fmt.Sprintf("worldmods of %s (%s)\n\n", m.modsWorld.info.Name, m.modsDir())
	}

	if m.modsErr != nil {
		s += util.ErrorStyle.Render(fmt.Sprintf("error: %v", m.modsErr)) + "\n"
		s += "\n" + helpLine(m.width, "backspace", "to go back") + "\n"
		return s
	}

	for row := 0; row < modsRowCount; row++ {
		cursor := " "
		if m.modsCursor == row {
			cursor = ">"
		}
		line := truncate(fmt.Sprintf("%s %s", cursor, m.modsCommandLabel(row)), m.width)
		switch {
		case row == modsCmdCheckUpdates && m.modsUpdateErr != nil:
			line = util.ErrorStyle.Render(line)
		case row == modsCmdUpdateAll && countModUpdateErrs(m.modUpdateResults) > 0:
			line = styleFrom(line, "[last run:", util.WarnStyle)
		}
		s += selectRow(line, m.modsCursor == row) + "\n"
	}
	s += "\n"

	if len(m.mods) == 0 {
		s += "(no mods found)\n"
	}

	help := helpLine(m.width, "up/down", "to move", "enter", "to select", "u", "to update mod", "esc/backspace", "to go back", "q", "to quit")
	rows := m.listRows(7 + modsRowCount + strings.Count(help, "\n"))
	listCursor := max(m.modsCursor-modsRowCount, 0)
	start, end := listWindow(listCursor, len(m.mods), rows)

	for i := start; i < end; i++ {
		mod := m.mods[i]
		cursor := " "
		if m.modsCursor == i+modsRowCount {
			cursor = ">"
		}

		updateTag := "   "
		if m.modHasUpdate(mod) {
			updateTag = "[U]" // update available
		}

		tag := "   " // regular, well-formed mod: no flag needed
		if mod.IsModpack {
			tag = "[P]" // modpack, not scanned further yet
			// } else if !mod.ConfOK {
			// 	tag = "[!]" // missing/malformed mod.conf, name is a folder-name guess
		}

		line := truncate(fmt.Sprintf("%s %s %s %s", cursor, updateTag, tag, mod.Name), m.width)
		if m.modHasUpdate(mod) {
			line = strings.Replace(line, "[U]", util.UpdateTagStyle.Render("[U]"), 1)
		}

		s += selectRow(line, m.modsCursor == i+modsRowCount) + "\n"
	}

	pad := rows - (end - start)
	if len(m.mods) == 0 {
		pad-- // the "no ... found" line
	}

	s += strings.Repeat("\n", pad)
	if end-start < len(m.mods) {
		s += fmt.Sprintf("(%d-%d of %d)", start+1, end, len(m.mods))
	}

	s += "\n\n(P = modpack, U = update available)\n"
	s += help

	return s
}
