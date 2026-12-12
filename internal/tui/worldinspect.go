package tui

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/luanti-org/luma/internal/content"
	"github.com/luanti-org/luma/internal/util"
)

func (m model) openWorldPlayers() model {
	m.worldPlayers, m.worldPlayersWarn, m.worldPlayersErr = content.ListPlayers(m.worldInfo.World)
	m.worldPlayersCursor = 0
	m.screen = screenWorldPlayers
	return m
}

func (m model) worldPlayersRows() int {
	help := m.worldPlayersHelp()
	chrome := 6 + strings.Count(help, "\n")
	if m.worldPlayersWarn != nil {
		chrome += 2
	}
	return m.listRows(chrome)
}

func (m model) worldPlayersHelp() string {
	if m.worldPlayersErr != nil || len(m.worldPlayers) == 0 {
		return helpLine(m.width, "esc/backspace", "to go back", "q", "to quit")
	}
	return helpLine(m.width, "up/down", "to move", "enter", "to inspect", "esc/backspace", "to go back", "q", "to quit")
}

func (m model) updateWorldPlayers(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch msg.String() {
	case "q":
		return m, tea.Quit
	case "esc", "backspace":
		m.screen = screenWorldDetail
	case "up", "k":
		if m.worldPlayersCursor > 0 {
			m.worldPlayersCursor--
		}
	case "down", "j":
		if m.worldPlayersCursor < len(m.worldPlayers)-1 {
			m.worldPlayersCursor++
		}
	case "pgup":
		m.worldPlayersCursor = max(m.worldPlayersCursor-m.worldPlayersRows(), 0)
	case "pgdown":
		if len(m.worldPlayers) > 0 {
			m.worldPlayersCursor = min(m.worldPlayersCursor+m.worldPlayersRows(), len(m.worldPlayers)-1)
		}
	case "home":
		m.worldPlayersCursor = 0
	case "end":
		if len(m.worldPlayers) > 0 {
			m.worldPlayersCursor = len(m.worldPlayers) - 1
		}
	case "enter", " ":
		if m.worldPlayersErr == nil && len(m.worldPlayers) > 0 {
			return m.openWorldPlayerDetail(m.worldPlayers[m.worldPlayersCursor].Name), nil
		}
	}
	return m, nil
}

func (m model) viewWorldPlayers() string {
	s := truncate(m.worldInfo.Name+" - players", m.width) + "\n\n"

	if m.worldPlayersWarn != nil {
		s += util.WarnStyle.Render(truncate("warning: "+m.worldPlayersWarn.Error(), m.width)) + "\n\n"
	}

	help := m.worldPlayersHelp()
	rows := m.worldPlayersRows()

	if m.worldPlayersErr != nil {
		s += util.ErrorStyle.Render(truncate("error: "+m.worldPlayersErr.Error(), m.width)) + "\n"
		s += strings.Repeat("\n", max(rows-1, 0)) + "\n\n" + help
		return s
	}

	if len(m.worldPlayers) == 0 {
		s += util.MutedStyle.Render("(no players found)") + "\n"
		s += strings.Repeat("\n", max(rows-1, 0)) + "\n\n" + help
		return s
	}

	nameW, posW := 4, 8
	posStrs := make([]string, len(m.worldPlayers))
	for i, p := range m.worldPlayers {
		nameW = max(nameW, len([]rune(p.Name)))
		posStrs[i] = fmt.Sprintf("(%.1f, %.1f, %.1f)", p.Pos.X, p.Pos.Y, p.Pos.Z)
		posW = max(posW, len(posStrs[i]))
	}

	start, end := listWindow(m.worldPlayersCursor, len(m.worldPlayers), rows)
	for i := start; i < end; i++ {
		p := m.worldPlayers[i]
		cursor := " "
		if m.worldPlayersCursor == i {
			cursor = ">"
		}
		login := "-"
		if p.LastLogin > 0 {
			login = time.Unix(p.LastLogin, 0).UTC().Format("2006-01-02 15:04 UTC")
		}
		line := fmt.Sprintf("%s %-*s  hp %-3d  %-*s  %s", cursor, nameW, p.Name, p.HP, posW, posStrs[i], login)
		s += selectRow(truncate(line, m.width), m.worldPlayersCursor == i) + "\n"
	}

	s += strings.Repeat("\n", max(rows-(end-start), 0))
	if end-start < len(m.worldPlayers) {
		s += fmt.Sprintf("(%d-%d of %d)", start+1, end, len(m.worldPlayers))
	}
	s += "\n\n" + help
	return s
}

func (m model) openWorldPlayerDetail(name string) model {
	p, found, _, err := content.ReadPlayer(m.worldInfo.World, name)
	if err != nil {
		m.worldPlayer = content.Player{Name: name}
		m.worldPlayerErr = err
	} else if !found {
		m.worldPlayer = content.Player{Name: name}
		m.worldPlayerErr = fmt.Errorf("player %q not found", name)
	} else {
		m.worldPlayer = p
		m.worldPlayerErr = nil
	}
	m.worldPlayerScroll = 0
	m.screen = screenWorldPlayerDetail
	return m
}

func (m model) worldPlayerHelp() string {
	return helpLine(m.width, "up/down/pgup/pgdown", "to scroll", "esc/backspace", "to go back", "q", "to quit")
}

func (m model) worldPlayerRows() int {
	chrome := 5 + strings.Count(m.worldPlayerHelp(), "\n")
	return m.listRows(chrome)
}

func (m model) worldPlayerLines() []styledLine {
	if m.worldPlayerErr != nil {
		return []styledLine{{text: "error: " + m.worldPlayerErr.Error(), style: &util.ErrorStyle}}
	}

	p := m.worldPlayer
	var lines []styledLine
	add := func(style *lipgloss.Style, format string, a ...any) {
		lines = append(lines, styledLine{text: fmt.Sprintf(format, a...), style: style})
	}

	add(nil, "position:    (%.1f, %.1f, %.1f)", p.Pos.X, p.Pos.Y, p.Pos.Z)
	add(nil, "pitch/yaw:   %.1f / %.1f", p.Pitch, p.Yaw)
	add(nil, "hp/breath:   %d / %d", p.HP, p.Breath)
	if p.CreationDate != "" {
		add(nil, "created:     %s", p.CreationDate)
	}
	if p.ModificationDate != "" {
		add(nil, "modified:    %s", p.ModificationDate)
	}
	if p.LastLogin > 0 {
		add(nil, "last login:  %s", time.Unix(p.LastLogin, 0).UTC().Format("2006-01-02 15:04:05 UTC"))
	}
	if len(p.Privileges) > 0 {
		for _, l := range wrapIndented("privileges:  ", "             ", strings.Join(p.Privileges, ", "), m.width) {
			add(nil, "%s", l)
		}
	}

	if len(p.Metadata) > 0 {
		add(nil, "")
		add(nil, "metadata (%d):", len(p.Metadata))
		for _, k := range slices.Sorted(maps.Keys(p.Metadata)) {
			prefix := "  " + k + " = "
			for _, l := range wrapIndented(prefix, "    ", p.Metadata[k], m.width) {
				add(nil, "%s", l)
			}
		}
	}

	if len(p.Inventories) > 0 {
		add(nil, "")
		add(nil, "inventories (%d):", len(p.Inventories))
		for _, inv := range p.Inventories {
			unit := "slots"
			if inv.Size == 1 {
				unit = "slot"
			}
			if inv.Width > 0 {
				add(nil, "  %s (%d %s, width %d):", inv.Name, inv.Size, unit, inv.Width)
			} else {
				add(nil, "  %s (%d %s):", inv.Name, inv.Size, unit)
			}
			if len(inv.Items) == 0 {
				add(&util.MutedStyle, "    (empty)")
				continue
			}
			for _, item := range inv.Items {
				prefix := fmt.Sprintf("    [%d] ", item.Slot)
				for _, l := range wrapIndented(prefix, "        ", item.Item, m.width) {
					add(nil, "%s", l)
				}
			}
		}
	}

	return lines
}

func (m model) worldPlayerMaxScroll() int {
	return max(len(m.worldPlayerLines())-m.worldPlayerRows(), 0)
}

func (m model) updateWorldPlayerDetail(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch msg.String() {
	case "q":
		return m, tea.Quit
	case "esc", "backspace":
		m.screen = screenWorldPlayers
	case "up", "k":
		if m.worldPlayerScroll > 0 {
			m.worldPlayerScroll--
		}
	case "down", "j":
		m.worldPlayerScroll = min(m.worldPlayerScroll+1, m.worldPlayerMaxScroll())
	case "pgup":
		m.worldPlayerScroll = max(m.worldPlayerScroll-m.worldPlayerRows(), 0)
	case "pgdown":
		m.worldPlayerScroll = min(m.worldPlayerScroll+m.worldPlayerRows(), m.worldPlayerMaxScroll())
	case "home":
		m.worldPlayerScroll = 0
	case "end":
		m.worldPlayerScroll = m.worldPlayerMaxScroll()
	}
	return m, nil
}

func (m model) viewWorldPlayerDetail() string {
	return m.viewScrollableLines(
		m.worldInfo.Name+" - player: "+m.worldPlayer.Name,
		m.worldPlayerLines(),
		m.worldPlayerScroll,
		m.worldPlayerRows(),
		m.worldPlayerHelp(),
	)
}

func (m model) openWorldModStorage() model {
	m.worldStorageMods, m.worldStorageErr = content.ListModStorageMods(m.worldInfo.World)
	m.worldStorageCursor = 0
	m.screen = screenWorldModStorage
	return m
}

func (m model) worldStorageHelp() string {
	if m.worldStorageErr != nil || len(m.worldStorageMods) == 0 {
		return helpLine(m.width, "esc/backspace", "to go back", "q", "to quit")
	}
	return helpLine(m.width, "up/down", "to move", "enter", "to open", "esc/backspace", "to go back", "q", "to quit")
}

func (m model) worldStorageRows() int {
	chrome := 6 + strings.Count(m.worldStorageHelp(), "\n")
	return m.listRows(chrome)
}

func (m model) updateWorldModStorage(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch msg.String() {
	case "q":
		return m, tea.Quit
	case "esc", "backspace":
		m.screen = screenWorldDetail
	case "up", "k":
		if m.worldStorageCursor > 0 {
			m.worldStorageCursor--
		}
	case "down", "j":
		if m.worldStorageCursor < len(m.worldStorageMods)-1 {
			m.worldStorageCursor++
		}
	case "pgup":
		m.worldStorageCursor = max(m.worldStorageCursor-m.worldStorageRows(), 0)
	case "pgdown":
		if len(m.worldStorageMods) > 0 {
			m.worldStorageCursor = min(m.worldStorageCursor+m.worldStorageRows(), len(m.worldStorageMods)-1)
		}
	case "home":
		m.worldStorageCursor = 0
	case "end":
		if len(m.worldStorageMods) > 0 {
			m.worldStorageCursor = len(m.worldStorageMods) - 1
		}
	case "enter", " ":
		if m.worldStorageErr == nil && len(m.worldStorageMods) > 0 {
			return m.openWorldModStorageEntries(m.worldStorageMods[m.worldStorageCursor].Name), nil
		}
	}
	return m, nil
}

func (m model) viewWorldModStorage() string {
	s := truncate(m.worldInfo.Name+" - mod storage", m.width) + "\n\n"
	help := m.worldStorageHelp()
	rows := m.worldStorageRows()

	if m.worldStorageErr != nil {
		s += util.ErrorStyle.Render(truncate("error: "+m.worldStorageErr.Error(), m.width)) + "\n"
		s += strings.Repeat("\n", max(rows-1, 0)) + "\n\n" + help
		return s
	}

	if len(m.worldStorageMods) == 0 {
		s += util.MutedStyle.Render("(no mod storage entries found)") + "\n"
		s += strings.Repeat("\n", max(rows-1, 0)) + "\n\n" + help
		return s
	}

	nameW := 4
	for _, mod := range m.worldStorageMods {
		nameW = max(nameW, len([]rune(mod.Name)))
	}

	start, end := listWindow(m.worldStorageCursor, len(m.worldStorageMods), rows)
	for i := start; i < end; i++ {
		mod := m.worldStorageMods[i]
		cursor := " "
		if m.worldStorageCursor == i {
			cursor = ">"
		}
		unit := "entries"
		if mod.EntryCount == 1 {
			unit = "entry"
		}
		line := fmt.Sprintf("%s %-*s  %d %s", cursor, nameW, mod.Name, mod.EntryCount, unit)
		s += selectRow(truncate(line, m.width), m.worldStorageCursor == i) + "\n"
	}

	s += strings.Repeat("\n", max(rows-(end-start), 0))
	if end-start < len(m.worldStorageMods) {
		s += fmt.Sprintf("(%d-%d of %d)", start+1, end, len(m.worldStorageMods))
	}
	s += "\n\n" + help
	return s
}

func (m model) openWorldModStorageEntries(modname string) model {
	m.worldStorageModName = modname
	m.worldStorageEntries, m.worldStorageEntryErr = content.ReadModStorage(m.worldInfo.World, modname)
	m.worldStorageEntryCur = 0
	m.screen = screenWorldModStorageEntries
	return m
}

func (m model) worldStorageEntriesHelp() string {
	if m.worldStorageEntryErr != nil || len(m.worldStorageEntries) == 0 {
		return helpLine(m.width, "esc/backspace", "to go back", "q", "to quit")
	}
	return helpLine(m.width, "up/down", "to move", "enter", "to view value", "esc/backspace", "to go back", "q", "to quit")
}

func (m model) worldStorageEntriesRows() int {
	chrome := 6 + strings.Count(m.worldStorageEntriesHelp(), "\n")
	return m.listRows(chrome)
}

func (m model) updateWorldModStorageEntries(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch msg.String() {
	case "q":
		return m, tea.Quit
	case "esc", "backspace":
		m.screen = screenWorldModStorage
	case "up", "k":
		if m.worldStorageEntryCur > 0 {
			m.worldStorageEntryCur--
		}
	case "down", "j":
		if m.worldStorageEntryCur < len(m.worldStorageEntries)-1 {
			m.worldStorageEntryCur++
		}
	case "pgup":
		m.worldStorageEntryCur = max(m.worldStorageEntryCur-m.worldStorageEntriesRows(), 0)
	case "pgdown":
		if len(m.worldStorageEntries) > 0 {
			m.worldStorageEntryCur = min(m.worldStorageEntryCur+m.worldStorageEntriesRows(), len(m.worldStorageEntries)-1)
		}
	case "home":
		m.worldStorageEntryCur = 0
	case "end":
		if len(m.worldStorageEntries) > 0 {
			m.worldStorageEntryCur = len(m.worldStorageEntries) - 1
		}
	case "enter", " ":
		if m.worldStorageEntryErr == nil && len(m.worldStorageEntries) > 0 {
			m.worldStorageValScroll = 0
			m.worldStorageValRaw = false
			m.screen = screenWorldModStorageValue
		}
	}
	return m, nil
}

func (m model) viewWorldModStorageEntries() string {
	s := truncate(m.worldInfo.Name+" - mod storage: "+m.worldStorageModName, m.width) + "\n\n"
	help := m.worldStorageEntriesHelp()
	rows := m.worldStorageEntriesRows()

	if m.worldStorageEntryErr != nil {
		s += util.ErrorStyle.Render(truncate("error: "+m.worldStorageEntryErr.Error(), m.width)) + "\n"
		s += strings.Repeat("\n", max(rows-1, 0)) + "\n\n" + help
		return s
	}

	if len(m.worldStorageEntries) == 0 {
		s += util.MutedStyle.Render("(no entries)") + "\n"
		s += strings.Repeat("\n", max(rows-1, 0)) + "\n\n" + help
		return s
	}

	start, end := listWindow(m.worldStorageEntryCur, len(m.worldStorageEntries), rows)
	for i := start; i < end; i++ {
		e := m.worldStorageEntries[i]
		cursor := " "
		if m.worldStorageEntryCur == i {
			cursor = ">"
		}
		key := singleLinePreview(content.FormatStorageBytes(e.Key))
		val := singleLinePreview(content.FormatStorageBytes(e.Value))
		line := fmt.Sprintf("%s %s = %s", cursor, key, val)
		s += selectRow(truncate(line, m.width), m.worldStorageEntryCur == i) + "\n"
	}

	s += strings.Repeat("\n", max(rows-(end-start), 0))
	if end-start < len(m.worldStorageEntries) {
		s += fmt.Sprintf("(%d-%d of %d)", start+1, end, len(m.worldStorageEntries))
	}
	s += "\n\n" + help
	return s
}

func (m model) selectedStorageEntry() (content.ModStorageEntry, bool) {
	if m.worldStorageEntryCur < 0 || m.worldStorageEntryCur >= len(m.worldStorageEntries) {
		return content.ModStorageEntry{}, false
	}
	return m.worldStorageEntries[m.worldStorageEntryCur], true
}

func isPrettyJSON(b []byte) bool {
	trimmed := bytes.TrimSpace(b)
	if len(trimmed) < 2 {
		return false
	}
	if trimmed[0] != '{' && trimmed[0] != '[' {
		return false
	}
	return json.Valid(trimmed)
}

func (m model) worldStorageValueHelp() string {
	entry, ok := m.selectedStorageEntry()
	if ok && content.IsTextBytes(entry.Value) && isPrettyJSON(entry.Value) {
		mode := "raw"
		if m.worldStorageValRaw {
			mode = "pretty json"
		}
		return helpLine(m.width, "up/down/pgup/pgdown", "to scroll", "r", "for "+mode, "esc/backspace", "to go back", "q", "to quit")
	}
	return helpLine(m.width, "up/down/pgup/pgdown", "to scroll", "esc/backspace", "to go back", "q", "to quit")
}

func (m model) worldStorageValueRows() int {
	chrome := 5 + strings.Count(m.worldStorageValueHelp(), "\n")
	return m.listRows(chrome)
}

func (m model) worldStorageValueLines() []styledLine {
	entry, ok := m.selectedStorageEntry()
	if !ok {
		return nil
	}

	var lines []styledLine
	if !content.IsTextBytes(entry.Value) {
		lines = append(lines, styledLine{
			text:  fmt.Sprintf("binary value (%d bytes, base64):", len(entry.Value)),
			style: &util.MutedStyle,
		})
		b64 := base64.StdEncoding.EncodeToString(entry.Value)
		for _, l := range wrapHard(b64, m.width) {
			lines = append(lines, styledLine{text: l})
		}
		return lines
	}

	text := string(entry.Value)
	if !m.worldStorageValRaw && isPrettyJSON(entry.Value) {
		var buf bytes.Buffer
		if json.Indent(&buf, bytes.TrimSpace(entry.Value), "", "  ") == nil {
			text = buf.String()
		}
	}
	for _, l := range wrapHard(text, m.width) {
		lines = append(lines, styledLine{text: l})
	}
	return lines
}

func (m model) worldStorageValueMaxScroll() int {
	return max(len(m.worldStorageValueLines())-m.worldStorageValueRows(), 0)
}

func (m model) updateWorldModStorageValue(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch msg.String() {
	case "q":
		return m, tea.Quit
	case "esc", "backspace":
		m.screen = screenWorldModStorageEntries
	case "r":
		if entry, ok := m.selectedStorageEntry(); ok && content.IsTextBytes(entry.Value) && isPrettyJSON(entry.Value) {
			m.worldStorageValRaw = !m.worldStorageValRaw
			m.worldStorageValScroll = 0
		}
	case "up", "k":
		if m.worldStorageValScroll > 0 {
			m.worldStorageValScroll--
		}
	case "down", "j":
		m.worldStorageValScroll = min(m.worldStorageValScroll+1, m.worldStorageValueMaxScroll())
	case "pgup":
		m.worldStorageValScroll = max(m.worldStorageValScroll-m.worldStorageValueRows(), 0)
	case "pgdown":
		m.worldStorageValScroll = min(m.worldStorageValScroll+m.worldStorageValueRows(), m.worldStorageValueMaxScroll())
	case "home":
		m.worldStorageValScroll = 0
	case "end":
		m.worldStorageValScroll = m.worldStorageValueMaxScroll()
	}
	return m, nil
}

func (m model) viewWorldModStorageValue() string {
	entry, ok := m.selectedStorageEntry()
	title := m.worldInfo.Name + " - " + m.worldStorageModName
	if ok {
		key := singleLinePreview(content.FormatStorageBytes(entry.Key))
		tag := ""
		if !content.IsTextBytes(entry.Value) {
			tag = " [binary]"
		} else if isPrettyJSON(entry.Value) {
			if m.worldStorageValRaw {
				tag = " [raw]"
			} else {
				tag = " [json]"
			}
		}
		title += " / " + key + tag
	}
	return m.viewScrollableLines(
		title,
		m.worldStorageValueLines(),
		m.worldStorageValScroll,
		m.worldStorageValueRows(),
		m.worldStorageValueHelp(),
	)
}

func (m model) viewScrollableLines(title string, lines []styledLine, scroll, rows int, help string) string {
	s := truncate(title, m.width) + "\n\n"
	start := min(scroll, max(len(lines)-rows, 0))
	end := min(start+rows, len(lines))

	for _, l := range lines[start:end] {
		s += l.render(m.width) + "\n"
	}
	s += strings.Repeat("\n", max(rows-(end-start), 0))
	if len(lines) > rows {
		s += fmt.Sprintf("(lines %d-%d of %d)", start+1, end, len(lines))
	}
	s += "\n\n" + help
	return s
}

func singleLinePreview(s string) string {
	s = strings.ReplaceAll(s, "\r\n", `\n`)
	s = strings.ReplaceAll(s, "\n", `\n`)
	s = strings.ReplaceAll(s, "\r", `\r`)
	s = strings.ReplaceAll(s, "\t", " ")
	return s
}

// wrapHard splits text on newlines and wraps any line exceeding width runes.
func wrapHard(text string, width int) []string {
	text = strings.ReplaceAll(text, "\r\n", "\n")
	rawLines := strings.Split(text, "\n")
	if width <= 0 {
		return rawLines
	}

	var out []string
	for _, line := range rawLines {
		r := []rune(line)
		if len(r) == 0 {
			out = append(out, "")
			continue
		}
		for len(r) > width {
			out = append(out, string(r[:width]))
			r = r[width:]
		}
		out = append(out, string(r))
	}
	return out
}

func wrapIndented(firstPrefix, contPrefix, value string, width int) []string {
	if width <= 0 {
		return []string{firstPrefix + value}
	}

	firstRunes := []rune(firstPrefix)
	contRunes := []rune(contPrefix)
	rawLines := strings.Split(strings.ReplaceAll(value, "\r\n", "\n"), "\n")

	var out []string
	for lineIdx, line := range rawLines {
		prefix := contPrefix
		prefixLen := len(contRunes)
		if lineIdx == 0 {
			prefix = firstPrefix
			prefixLen = len(firstRunes)
		}

		avail := width - prefixLen
		if avail <= 0 {
			out = append(out, prefix+line)
			continue
		}
		r := []rune(line)
		if len(r) == 0 {
			out = append(out, prefix)
			continue
		}
		for len(r) > 0 {
			n := min(len(r), avail)
			out = append(out, prefix+string(r[:n]))
			r = r[n:]
			prefix = contPrefix
			avail = max(width-len(contRunes), 1)
		}
	}
	return out
}
