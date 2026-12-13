package tui

import (
	"fmt"
	"maps"
	"slices"
	"strings"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/luanti-org/luma/internal/content"
	"github.com/luanti-org/luma/internal/util"
)

type wmcRowKind int

const (
	wmcRowMod wmcRowKind = iota
	wmcRowPack
	wmcRowMember
	wmcRowMissing
)

type wmcRow struct {
	kind      wmcRowKind
	name      string
	packName  string
	itemIdx   int
	memberIdx int
	overrides content.ModSource
}

func (m model) openWorldModConfig() model {
	m.worldModCfgErr = nil
	m.worldModCfgMsg = ""
	m.worldModCfgWarn = false
	m.worldModCfgConfirmDiscard = false
	m.worldModCfgCursor = 0
	m.worldModCfgExpanded = make(map[string]bool)
	m.worldModCfgOrig = make(map[string]bool)
	m.worldModCfgEnabled = make(map[string]bool)
	m.screen = screenWorldModConfig

	if err := content.CheckWorldModConfigWritable(m.worldInfo.World); err != nil {
		m.worldModCfgErr = err
		return m
	}

	globalMods, err := scanModsDir(m.engInfo.ModsDir, true)
	if err != nil {
		m.worldModCfgErr = err
		return m
	}

	m.worldModCfg = content.BuildWorldModConfig(m.worldInfo, globalMods, m.engInfo.ModsDir)
	for _, item := range m.worldModCfg.Items {
		if item.IsModpack {
			for _, sub := range item.Members {
				m.worldModCfgOrig[sub.Name] = m.worldModCfgOrig[sub.Name] || sub.Enabled
				m.worldModCfgEnabled[sub.Name] = m.worldModCfgOrig[sub.Name]
			}
			continue
		}
		m.worldModCfgOrig[item.Name] = m.worldModCfgOrig[item.Name] || item.Enabled
		m.worldModCfgEnabled[item.Name] = m.worldModCfgOrig[item.Name]
	}
	for _, name := range m.worldModCfg.Missing {
		m.worldModCfgOrig[name] = true
		m.worldModCfgEnabled[name] = true
	}

	return m
}

func (m model) worldModConfigRows() []wmcRow {
	var rows []wmcRow
	for i, item := range m.worldModCfg.Items {
		if item.IsModpack {
			rows = append(rows, wmcRow{
				kind:    wmcRowPack,
				name:    item.Name,
				itemIdx: i,
			})
			if m.worldModCfgExpanded[item.Name] {
				for j, sub := range item.Members {
					rows = append(rows, wmcRow{
						kind:      wmcRowMember,
						name:      sub.Name,
						packName:  item.Name,
						itemIdx:   i,
						memberIdx: j,
						overrides: sub.Overrides,
					})
				}
			}
			continue
		}
		rows = append(rows, wmcRow{
			kind:      wmcRowMod,
			name:      item.Name,
			itemIdx:   i,
			overrides: item.Overrides,
		})
	}
	for _, name := range m.worldModCfg.Missing {
		rows = append(rows, wmcRow{
			kind: wmcRowMissing,
			name: name,
		})
	}
	return rows
}

func (m model) worldModConfigDiff() map[string]bool {
	changes := make(map[string]bool)
	for name, on := range m.worldModCfgEnabled {
		if m.worldModCfgOrig[name] != on {
			changes[name] = on
		}
	}
	return changes
}

func (m model) worldModConfigDirty() bool {
	return len(m.worldModConfigDiff()) > 0
}

func (m model) worldModConfigHelp() string {
	if m.worldModCfgErr != nil {
		return helpLine(m.width, "esc/backspace", "to go back", "q", "to quit")
	}
	return helpLine(m.width, "up/down", "to move", "space/enter", "to toggle", "left/right", "expand pack", "s", "to save", "esc", "to go back", "q", "to quit")
}

func (m model) worldModConfigMissingDepsLine() string {
	unsat := content.UnsatisfiedDeps(
		m.worldModCfg.ModDepends,
		m.worldModCfg.BaseLoaded,
		m.worldModCfgEnabled,
	)
	if len(unsat) == 0 {
		return ""
	}
	deps := make([]string, 0, len(unsat))
	for dep := range unsat {
		deps = append(deps, dep)
	}
	slices.Sort(deps)
	parts := make([]string, len(deps))
	for i, dep := range deps {
		parts[i] = fmt.Sprintf("%s (for %s)", dep, strings.Join(unsat[dep], ", "))
	}
	return "missing deps: " + strings.Join(parts, ", ")
}

func (m model) worldModConfigListRows() int {
	chrome := 6 + strings.Count(m.worldModConfigHelp(), "\n")
	if m.worldModCfgErr == nil && m.worldModConfigMissingDepsLine() != "" {
		chrome++
	}
	if m.worldModCfgMsg != "" {
		chrome++
	}
	return m.listRows(chrome)
}

func (m model) updateWorldModConfig(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	rows := m.worldModConfigRows()

	switch msg.String() {
	case "q":
		return m, tea.Quit

	case "esc", "backspace":
		if m.worldModCfgErr == nil && m.worldModConfigDirty() && !m.worldModCfgConfirmDiscard {
			m.worldModCfgConfirmDiscard = true
			m.worldModCfgMsg = "unsaved changes -- press s to save, or esc again to discard"
			m.worldModCfgWarn = true
			return m, nil
		}
		m = m.refreshWorldDetail()
		m.screen = screenWorldDetail
		return m, nil

	case "up", "k":
		m.worldModCfgConfirmDiscard = false
		if m.worldModCfgCursor > 0 {
			m.worldModCfgCursor--
		}

	case "down", "j":
		m.worldModCfgConfirmDiscard = false
		if m.worldModCfgCursor < len(rows)-1 {
			m.worldModCfgCursor++
		}

	case "pgup":
		m.worldModCfgConfirmDiscard = false
		m.worldModCfgCursor = max(m.worldModCfgCursor-m.worldModConfigListRows(), 0)

	case "pgdown":
		m.worldModCfgConfirmDiscard = false
		if len(rows) > 0 {
			m.worldModCfgCursor = min(m.worldModCfgCursor+m.worldModConfigListRows(), len(rows)-1)
		}

	case "home":
		m.worldModCfgConfirmDiscard = false
		m.worldModCfgCursor = 0

	case "end":
		m.worldModCfgConfirmDiscard = false
		if len(rows) > 0 {
			m.worldModCfgCursor = len(rows) - 1
		}

	case "right", "l":
		m.worldModCfgConfirmDiscard = false
		if m.worldModCfgCursor < len(rows) && rows[m.worldModCfgCursor].kind == wmcRowPack {
			m.worldModCfgExpanded[rows[m.worldModCfgCursor].name] = true
		}

	case "left", "h":
		m.worldModCfgConfirmDiscard = false
		if m.worldModCfgCursor < len(rows) {
			row := rows[m.worldModCfgCursor]
			switch row.kind {
			case wmcRowPack:
				m.worldModCfgExpanded[row.name] = false
			case wmcRowMember:
				m.worldModCfgExpanded[row.packName] = false
				for i, r := range m.worldModConfigRows() {
					if r.kind == wmcRowPack && r.name == row.packName {
						m.worldModCfgCursor = i
						break
					}
				}
			}
		}

	case "tab":
		m.worldModCfgConfirmDiscard = false
		if m.worldModCfgCursor < len(rows) && rows[m.worldModCfgCursor].kind == wmcRowPack {
			name := rows[m.worldModCfgCursor].name
			m.worldModCfgExpanded[name] = !m.worldModCfgExpanded[name]
		}

	case " ", "enter":
		m.worldModCfgConfirmDiscard = false
		if m.worldModCfgErr == nil && m.worldModCfgCursor < len(rows) {
			m = m.toggleWorldModConfigRow(rows[m.worldModCfgCursor])
		}

	case "s":
		m.worldModCfgConfirmDiscard = false
		if m.worldModCfgErr != nil {
			break
		}
		changes := m.worldModConfigDiff()
		if len(changes) == 0 {
			m.worldModCfgMsg = "no changes to save"
			m.worldModCfgWarn = false
			break
		}
		if err := content.ApplyWorldModChanges(m.worldInfo.World, changes); err != nil {
			m.worldModCfgMsg = "error saving world.mt: " + err.Error()
			m.worldModCfgWarn = true
			break
		}
		maps.Copy(m.worldModCfgOrig, m.worldModCfgEnabled)
		m = m.refreshWorldDetail()
		unit := "changes"
		if len(changes) == 1 {
			unit = "change"
		}
		m.worldModCfgMsg = fmt.Sprintf("saved %d %s to world.mt", len(changes), unit)
		m.worldModCfgWarn = false
	}

	return m, nil
}

func (m model) toggleWorldModConfigRow(row wmcRow) model {
	m.worldModCfgMsg = ""
	m.worldModCfgWarn = false

	switch row.kind {
	case wmcRowMissing:
		m.worldModCfgEnabled[row.name] = !m.worldModCfgEnabled[row.name]

	case wmcRowMod, wmcRowMember:
		if !m.worldModCfgEnabled[row.name] {
			m = m.enableWorldModsInTUI([]string{row.name})
		} else {
			m = m.disableWorldModsInTUI([]string{row.name})
		}

	case wmcRowPack:
		item := m.worldModCfg.Items[row.itemIdx]
		allOn := true
		names := make([]string, len(item.Members))
		for i, sub := range item.Members {
			names[i] = sub.Name
			if !m.worldModCfgEnabled[sub.Name] {
				allOn = false
			}
		}
		if allOn {
			m = m.disableWorldModsInTUI(names)
		} else {
			m = m.enableWorldModsInTUI(names)
		}
	}

	return m
}

func (m model) enableWorldModsInTUI(names []string) model {
	for _, name := range names {
		m.worldModCfgEnabled[name] = true
	}

	auto, _ := content.ResolveEnableDeps(
		m.worldModCfg.ModDepends,
		m.worldModCfg.BaseLoaded,
		m.worldModCfgEnabled,
		nil,
		names,
	)
	for _, dep := range auto {
		m.worldModCfgEnabled[dep] = true
	}

	if len(auto) > 0 {
		m.worldModCfgMsg = "auto-enabled deps: " + strings.Join(auto, ", ")
	}
	return m
}

func (m model) disableWorldModsInTUI(names []string) model {
	for _, name := range names {
		m.worldModCfgEnabled[name] = false
	}
	return m
}

func (m model) viewWorldModConfig() string {
	title := m.worldInfo.Name + " - configure mods"
	if m.worldModCfgErr == nil && m.worldModConfigDirty() {
		title += " [modified]"
	}
	s := truncate(title, m.width) + "\n\n"

	help := m.worldModConfigHelp()
	listRows := m.worldModConfigListRows()

	if m.worldModCfgErr != nil {
		s += util.WarnStyle.Render(truncate(m.worldModCfgErr.Error(), m.width)) + "\n"
		s += strings.Repeat("\n", max(listRows-1, 0)) + "\n\n" + help
		return s
	}

	rows := m.worldModConfigRows()
	if len(rows) == 0 {
		s += util.MutedStyle.Render("(no mods found in mods/)") + "\n"
		s += strings.Repeat("\n", max(listRows-1, 0))
	} else {
		start, end := listWindow(m.worldModCfgCursor, len(rows), listRows)
		for i := start; i < end; i++ {
			r := rows[i]
			cursor := " "
			if m.worldModCfgCursor == i {
				cursor = ">"
			}
			line := m.formatWorldModConfigRow(cursor, r)
			s += selectRow(truncate(line, m.width), m.worldModCfgCursor == i) + "\n"
		}
		s += strings.Repeat("\n", max(listRows-(end-start), 0))
		if end-start < len(rows) {
			s += fmt.Sprintf("(%d-%d of %d)", start+1, end, len(rows))
		}
	}

	s += "\n"
	if missingLine := m.worldModConfigMissingDepsLine(); missingLine != "" {
		s += util.WarnStyle.Render(truncate(missingLine, m.width)) + "\n"
	}
	if m.worldModCfgMsg != "" {
		msgLine := truncate(m.worldModCfgMsg, m.width)
		if m.worldModCfgWarn {
			s += util.WarnStyle.Render(msgLine) + "\n"
		} else {
			s += util.MutedStyle.Render(msgLine) + "\n"
		}
	}
	s += "\n" + help
	return s
}

func (m model) formatWorldModConfigRow(cursor string, r wmcRow) string {
	check := func(on bool) string {
		if on {
			return "[x]"
		}
		return "[ ]"
	}

	switch r.kind {
	case wmcRowPack:
		item := m.worldModCfg.Items[r.itemIdx]
		on := 0
		for _, sub := range item.Members {
			if m.worldModCfgEnabled[sub.Name] {
				on++
			}
		}
		box := "[ ]"
		switch {
		case on == len(item.Members):
			box = "[x]"
		case on > 0:
			box = "[-]"
		}
		fold := "+"
		if m.worldModCfgExpanded[r.name] {
			fold = "-"
		}
		return fmt.Sprintf("%s %s %s %s [P] (%d/%d)", cursor, box, fold, r.name, on, len(item.Members))

	case wmcRowMember:
		line := fmt.Sprintf("%s     %s %s", cursor, check(m.worldModCfgEnabled[r.name]), r.name)
		if r.overrides != "" {
			line += fmt.Sprintf("  (overrides %s mod)", r.overrides)
		}
		return line

	case wmcRowMissing:
		return fmt.Sprintf("%s %s %s  (missing from mods/)", cursor, check(m.worldModCfgEnabled[r.name]), r.name)

	default:
		line := fmt.Sprintf("%s %s %s", cursor, check(m.worldModCfgEnabled[r.name]), r.name)
		if r.overrides != "" {
			line += fmt.Sprintf("  (overrides %s mod)", r.overrides)
		}
		return line
	}
}
