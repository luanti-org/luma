package tui

import (
	"cmp"
	"fmt"
	"slices"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/luanti-org/luma/internal/content"
	"github.com/luanti-org/luma/internal/util"
)

// scanWorlds refreshes the worlds list, keeping the cursor in range.
func (m *model) scanWorlds() {
	m.worlds, m.worldsWarn = content.ListWorlds(m.engInfo.WorldsDirs, m.engInfo.DefaultWorldsDir(), m.engInfo.MapDir)
	if m.selectedWorldPath != "" {
		if w, err := content.ScanWorld(m.selectedWorldPath); err == nil {
			m.worlds = content.AddWorld(m.worlds, w, content.WorldFromFlag)
		}
	}
	m.worldsCursor = min(m.worldsCursor, max(len(m.worlds)-1, 0))
}

// openWorldDetail shows what w loads.
func (m model) openWorldDetail(w content.World) model {
	m.worldInfo, m.worldInfoErr = content.InspectWorld(w, m.engInfo.GamesDir, m.engInfo.ModsDir)
	m.worldScroll = 0
	m.screen = screenWorldDetail
	return m
}

// openStartWorld resolves the -w world and opens its detail screen, or notes why it can't.
func (m model) openStartWorld(value string) model {
	m.scanWorlds()
	w, err := content.ResolveWorld(m.worlds, value)
	if err != nil {
		m.worldStartErr = fmt.Errorf("-w %s: %w", value, err)
		return m
	}
	m.selectedWorldPath = w.Path
	m.worlds = content.AddWorld(m.worlds, w, content.WorldFromFlag)
	m.worldsCursor = max(content.IndexWorld(m.worlds, w.Path), 0)

	return m.openWorldDetail(w)
}

func (m model) updateWorlds(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch msg.String() {
	case "q":
		return m, tea.Quit

	case "esc", "backspace":
		m.screen = screenMenu

	case "up", "k":
		if m.worldsCursor > 0 {
			m.worldsCursor--
		}

	case "down", "j":
		if m.worldsCursor < len(m.worlds)-1 {
			m.worldsCursor++
		}

	case "enter", " ":
		if len(m.worlds) > 0 {
			return m.openWorldDetail(m.worlds[m.worldsCursor].World), nil
		}
	}

	return m, nil
}

func (m model) viewWorlds() string {
	s := "worlds\n\n"

	if m.worldsWarn != nil {
		for _, line := range strings.Split(m.worldsWarn.Error(), "\n") {
			s += util.WarnStyle.Render(truncate("warning: "+line, m.width)) + "\n"
		}
		s += "\n"
	}

	help := helpLine(m.width, "up/down", "to move", "enter", "to show", "esc/backspace", "to go back", "q", "to quit")
	chrome := 6 + strings.Count(help, "\n")
	if m.worldsWarn != nil {
		chrome += strings.Count(m.worldsWarn.Error(), "\n") + 2
	}
	rows := m.listRows(chrome)

	if len(m.worlds) == 0 {
		s += "(no worlds found)\n"
	}

	nameW, gameW := 4, 6
	for _, w := range m.worlds {
		nameW = max(nameW, len([]rune(w.Name)))
		gameW = max(gameW, len([]rune(w.GameID)))
	}

	start, end := listWindow(m.worldsCursor, len(m.worlds), rows)
	for i := start; i < end; i++ {
		w := m.worlds[i]
		cursor := " "
		if m.worldsCursor == i {
			cursor = ">"
		}
		mark := " "
		if w.Path == m.selectedWorldPath {
			mark = "*"
		}
		line := fmt.Sprintf("%s %s %-*s  %-*s  %s", cursor, mark, nameW, w.Name, gameW, w.GameID, w.Source)
		s += selectRow(truncate(line, m.width), m.worldsCursor == i) + "\n"
	}

	pad := rows - (end - start)
	if len(m.worlds) == 0 {
		pad--
	}
	s += strings.Repeat("\n", max(pad, 0))
	if end-start < len(m.worlds) {
		s += fmt.Sprintf("(%d-%d of %d)", start+1, end, len(m.worlds))
	}
	s += "\n\n"
	if m.selectedWorldPath != "" {
		s += "(* = the -w world)\n"
	}
	s += help

	return s
}

func (m model) updateWorldDetail(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch msg.String() {
	case "q":
		return m, tea.Quit

	case "esc", "backspace":
		m.scanWorlds()
		m.screen = screenWorlds

	case "up", "k":
		m.worldScroll = max(m.worldScroll-1, 0)

	case "down", "j":
		m.worldScroll = min(m.worldScroll+1, m.worldMaxScroll())

	case "pgup":
		m.worldScroll = max(m.worldScroll-m.worldRows(), 0)

	case "pgdown":
		m.worldScroll = min(m.worldScroll+m.worldRows(), m.worldMaxScroll())
	}

	return m, nil
}

func (m model) worldHelp() string {
	return helpLine(m.width, "up/down/pgup/pgdown", "to scroll", "esc/backspace", "to go back", "q", "to quit")
}

func (m model) worldRows() int {
	return m.listRows(3 + strings.Count(m.worldHelp(), "\n"))
}

func (m model) worldMaxScroll() int {
	return max(len(m.worldLines())-m.worldRows(), 0)
}

// worldLines is the detail screen's body, styled after truncation.
func (m model) worldLines() []styledLine {
	info := m.worldInfo
	var lines []styledLine
	add := func(style *lipgloss.Style, format string, a ...any) {
		lines = append(lines, styledLine{text: fmt.Sprintf(format, a...), style: style})
	}

	add(nil, "%s", info.Name)
	add(nil, "")
	add(nil, "folder:   %s", info.Folder)
	add(nil, "path:     %s", info.Path)

	game := info.GameLabel()
	if !info.GameInstalled {
		add(&util.WarnStyle, "game:     %s", game)
	} else {
		add(nil, "game:     %s", game)
	}
	if info.Backend != "" {
		add(nil, "backend:  %s", info.Backend)
	}

	if m.worldInfoErr != nil {
		add(nil, "")
		add(&util.ErrorStyle, "error: %v", m.worldInfoErr)
		return lines
	}

	groups := []struct {
		src   content.ModSource
		title string
	}{
		{content.SourceGame, "game mods"},
		{content.SourceWorldMods, "worldmods"},
		{content.SourceMods, "enabled mods from mods/"},
	}
	for _, g := range groups {
		var mods []content.LoadedMod
		for _, lm := range info.Loaded.Mods {
			if lm.Source == g.src {
				mods = append(mods, lm)
			}
		}
		slices.SortFunc(mods, func(a, b content.LoadedMod) int { return cmp.Compare(a.Name, b.Name) })

		add(nil, "")
		add(nil, "%s (%d):", g.title, len(mods))
		switch {
		case g.src == content.SourceGame && !info.GameInstalled:
			add(&util.MutedStyle, "  game not installed")
			continue
		case g.src == content.SourceMods && info.HasEmbeddedGame:
			add(&util.MutedStyle, "  not loaded, the world has an embedded game")
			continue
		}

		if g.src == content.SourceGame {
			// games can have hundreds of mods, names only
			names := make([]string, len(mods))
			for i, lm := range mods {
				names[i] = lm.Name
			}
			for _, line := range wrapText(strings.Join(names, ", "), m.width-2) {
				add(nil, "  %s", line)
			}
			continue
		}
		for _, lm := range mods {
			note := lm.Note()
			if note == "" {
				add(nil, "  %s", lm.Name)
			} else {
				add(nil, "  %s  (%s)", lm.Name, note)
			}
		}
	}

	if len(info.Loaded.Conflicts) > 0 {
		add(nil, "")
		add(&util.ErrorStyle, "name conflicts, the server may not start (%d):", len(info.Loaded.Conflicts))
		for _, name := range info.Loaded.Conflicts {
			add(&util.ErrorStyle, "  %s", name)
		}
	}

	if len(info.Loaded.Missing) > 0 {
		add(nil, "")
		add(&util.WarnStyle, "missing, enabled in world.mt but not found (%d):", len(info.Loaded.Missing))
		for _, name := range info.Loaded.Missing {
			add(&util.WarnStyle, "  %s = %s", name, info.EnabledMods[name])
		}
	}

	return lines
}

func (m model) viewWorldDetail() string {
	lines := m.worldLines()
	rows := m.worldRows()
	start := min(m.worldScroll, max(len(lines)-rows, 0))
	end := min(start+rows, len(lines))

	s := ""
	for _, l := range lines[start:end] {
		s += l.render(m.width) + "\n"
	}
	s += strings.Repeat("\n", max(rows-(end-start), 0))
	if len(lines) > rows {
		s += fmt.Sprintf("(lines %d-%d of %d)", start+1, end, len(lines))
	}
	s += "\n\n" + m.worldHelp()

	return s
}
