package main

import (
	"bufio"
	"bytes"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/atotto/clipboard"
	"github.com/charmbracelet/bubbles/help"
	"github.com/charmbracelet/bubbles/key"
	"github.com/charmbracelet/bubbles/spinner"
	"github.com/charmbracelet/bubbles/table"
	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
)

const (
	keyFocus = iota
	valueFocus
	tableFocus
	focusCount

	tableCellHorizontalFrameSize = 4

	quotedValueHint = `Editing a quoted value: use \n for line breaks and \t for tabs.`
)

type keyMap struct {
	Next       key.Binding
	Previous   key.Binding
	Save       key.Binding
	FocusTable key.Binding
	Delete     key.Binding
	Refresh    key.Binding
	Quit       key.Binding
}

func (k keyMap) ShortHelp() []key.Binding {
	return []key.Binding{k.Next, k.Save, k.Delete, k.Refresh, k.Quit}
}

func (k keyMap) FullHelp() [][]key.Binding {
	return [][]key.Binding{
		{k.Next, k.Previous, k.Save, k.FocusTable},
		{k.Delete, k.Refresh, k.Quit},
	}
}

var keys = keyMap{
	Next:       key.NewBinding(key.WithKeys("tab"), key.WithHelp("tab", "focus")),
	Previous:   key.NewBinding(key.WithKeys("shift+tab"), key.WithHelp("shift+tab", "back")),
	Save:       key.NewBinding(key.WithKeys("enter", "ctrl+s"), key.WithHelp("enter", "save/edit")),
	FocusTable: key.NewBinding(key.WithKeys("esc"), key.WithHelp("esc", "table")),
	Delete:     key.NewBinding(key.WithKeys("d", "delete"), key.WithHelp("d", "delete")),
	Refresh:    key.NewBinding(key.WithKeys("r"), key.WithHelp("r", "refresh")),
	Quit:       key.NewBinding(key.WithKeys("q", "ctrl+c"), key.WithHelp("q/ctrl+c", "quit")),
}

type listMsg struct {
	rows      []table.Row
	rawValues map[string]string
	err       error
}

type setMsg struct {
	key string
	err error
}

type deleteMsg struct {
	key string
	err error
}

type pasteErrMsg struct {
	err error
}

type model struct {
	keyInput textinput.Model
	// editKey is the exact stored key being edited, until the key input changes.
	// The input may show it differently, for example without control characters.
	editKey     string
	valueInput  textinput.Model
	quotedValue bool
	table       table.Model
	help        help.Model
	spinner     spinner.Model

	focus   int
	width   int
	height  int
	loading bool
	status  string
	raw     map[string]string
	// rawStale is set once a write starts, until the values are listed again.
	rawStale bool

	keyColumnWidth   int
	valueColumnWidth int
}

var (
	purple      = lipgloss.Color("99")
	statusStyle = lipgloss.NewStyle().Foreground(lipgloss.Color("242"))
	errorStyle  = lipgloss.NewStyle().Foreground(lipgloss.Color("9"))
	tableFrame  = lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).BorderForeground(lipgloss.Color("240")).Padding(1, 1)
)

func main() {
	if _, err := exec.LookPath("skate"); err != nil {
		fmt.Fprintln(os.Stderr, "skate was not found in PATH")
		os.Exit(1)
	}

	if _, err := tea.NewProgram(newModel()).Run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func newModel() model {
	keyInput := textinput.New()
	keyInput.Placeholder = "key"
	keyInput.Prompt = ""

	valueInput := textinput.New()
	valueInput.Placeholder = "value"
	valueInput.Prompt = ""

	columns := []table.Column{
		{Title: "Key", Width: 24},
		{Title: "Value", Width: 48},
	}

	t := table.New(
		table.WithColumns(columns),
		table.WithFocused(false),
		table.WithHeight(10),
	)

	styles := table.DefaultStyles()
	styles.Header = styles.Header.Bold(true).BorderStyle(lipgloss.NormalBorder()).BorderBottom(true)
	styles.Selected = styles.Selected.Foreground(lipgloss.Color("230")).Background(lipgloss.Color("62")).Bold(false)
	t.SetStyles(styles)

	s := spinner.New()
	s.Spinner = spinner.Dot
	s.Style = statusStyle

	m := model{
		keyInput:         keyInput,
		valueInput:       valueInput,
		table:            t,
		help:             help.New(),
		spinner:          s,
		loading:          true,
		status:           "loading keys",
		raw:              map[string]string{},
		keyColumnWidth:   columns[0].Width,
		valueColumnWidth: columns[1].Width,
	}
	m.setFocus(0)
	return m
}

func (m model) Init() tea.Cmd {
	return tea.Batch(loadRowsCmd(), m.spinner.Tick)
}

func (m model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	var cmds []tea.Cmd

	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width = msg.Width
		m.height = msg.Height
		m.resize()
		return m, nil

	case spinner.TickMsg:
		if !m.loading {
			return m, nil
		}
		var cmd tea.Cmd
		m.spinner, cmd = m.spinner.Update(msg)
		return m, cmd

	case tea.KeyMsg:
		switch {
		case key.Matches(msg, keys.Quit) && (msg.String() == "ctrl+c" || m.focus == tableFocus):
			return m, tea.Quit
		case key.Matches(msg, keys.Next):
			m.setFocus((m.focus + 1) % focusCount)
			return m, nil
		case key.Matches(msg, keys.Previous):
			m.setFocus((m.focus + focusCount - 1) % focusCount)
			return m, nil
		case key.Matches(msg, keys.Save):
			switch m.focus {
			case keyFocus, valueFocus:
				return m.save()
			case tableFocus:
				m.fillInputsFromSelection()
				m.setFocus(valueFocus)
				return m, nil
			}
		case key.Matches(msg, keys.FocusTable):
			m.setFocus(tableFocus)
			return m, nil
		}

		if m.focus != tableFocus && key.Matches(msg, textinput.DefaultKeyMap.Paste) {
			return m, pasteCmd
		}
		if m.focus == valueFocus && msg.Paste && m.pasteValue(string(msg.Runes)) {
			m.resize()
			return m, nil
		}

		if m.focus == tableFocus {
			switch {
			case key.Matches(msg, keys.Refresh):
				m.loading = true
				m.status = "refreshing"
				return m, tea.Batch(loadRowsCmd(), m.spinner.Tick)
			case key.Matches(msg, keys.Delete):
				row := m.table.SelectedRow()
				if len(row) == 0 {
					m.status = "no key selected"
					return m, nil
				}
				key := row[0]
				m.loading = true
				m.rawStale = true
				m.status = "deleting " + key
				return m, tea.Batch(deleteCmd(key), m.spinner.Tick)
			}
		}

	case pasteErrMsg:
		m.status = "paste failed: " + msg.err.Error()
		return m, nil

	case listMsg:
		m.loading = false
		if msg.err != nil {
			m.status = "list failed: " + msg.err.Error()
			return m, nil
		}
		m.table.SetRows(msg.rows)
		m.raw = msg.rawValues
		m.rawStale = false
		m.resize()
		m.status = fmt.Sprintf("%d keys", len(msg.rows))
		if m.quotedValue {
			m.status = quotedValueHint
		}
		return m, nil

	case setMsg:
		m.loading = false
		m.rawStale = true
		if msg.err != nil {
			m.status = "save failed: " + msg.err.Error()
			return m, nil
		}
		m.status = "saved " + msg.key
		m.setKeyInput("")
		m.setValueInput("")
		m.loading = true
		return m, tea.Batch(loadRowsCmd(), m.spinner.Tick)

	case deleteMsg:
		m.loading = false
		m.rawStale = true
		if msg.err != nil {
			m.status = "delete failed: " + msg.err.Error()
			return m, nil
		}
		if m.targetKey() == msg.key {
			m.setKeyInput("")
			m.setValueInput("")
		}
		m.status = "deleted " + msg.key
		m.loading = true
		return m, tea.Batch(loadRowsCmd(), m.spinner.Tick)
	}

	switch m.focus {
	case keyFocus:
		var cmd tea.Cmd
		before := m.keyInput.Value()
		m.keyInput, cmd = m.keyInput.Update(msg)
		if m.keyInput.Value() != before {
			m.editKey = ""
		}
		m.resize()
		cmds = append(cmds, cmd)
	case valueFocus:
		var cmd tea.Cmd
		m.valueInput, cmd = m.valueInput.Update(msg)
		if m.quotedValue && m.valueInput.Value() == "" {
			m.quotedValue = false
			m.status = "Value cleared: now editing plain text."
		}
		m.resize()
		cmds = append(cmds, cmd)
	case tableFocus:
		var cmd tea.Cmd
		m.table, cmd = m.table.Update(msg)
		cmds = append(cmds, cmd)
	}

	return m, tea.Batch(cmds...)
}

func (m model) View() string {
	status := statusStyle.Render(m.status)
	if strings.Contains(m.status, "failed:") || strings.Contains(m.status, "required") {
		status = errorStyle.Render(m.status)
	}
	if m.loading {
		status = statusStyle.Render(m.spinner.View() + " " + m.status)
	}

	return lipgloss.JoinVertical(
		lipgloss.Left,
		"",
		lipgloss.NewStyle().MarginLeft(2).Render(m.inputRowView()),
		"",
		tableFrame.Render(m.table.View()),
		"",
		status,
		m.help.View(keys),
	)
}

func (m *model) setFocus(next int) {
	m.focus = next

	m.keyInput.Blur()
	m.valueInput.Blur()
	m.table.Blur()

	switch next {
	case keyFocus:
		m.keyInput.Focus()
	case valueFocus:
		m.valueInput.Focus()
	case tableFocus:
		m.table.Focus()
	}

	m.applyInputStyles()
}

func (m model) save() (tea.Model, tea.Cmd) {
	key := m.targetKey()
	if key == "" {
		m.status = "key is required"
		return m, nil
	}
	value := m.valueInput.Value()
	if m.quotedValue {
		decoded, err := strconv.Unquote(value)
		if err != nil || !strings.HasPrefix(value, `"`) {
			m.status = "save failed: enter a double-quoted value with valid escapes"
			return m, nil
		}
		value = decoded
	}
	if current, exists := m.raw[key]; exists && !m.rawStale && current == value {
		m.status = "no changes to " + key
		return m, nil
	}
	m.loading = true
	m.rawStale = true
	m.status = "saving " + key
	return m, tea.Batch(setCmd(key, value), m.spinner.Tick)
}

func (m *model) resize() {
	width := m.width
	if width <= 0 {
		width = 80
	}

	maxWidth := max(52, width-tableFrame.GetHorizontalFrameSize())
	contentWidth := min(maxWidth, m.desiredWidth())
	m.help.Width = contentWidth
	m.table.SetWidth(contentWidth)

	keyWidth, valueWidth := m.columnWidths(contentWidth)
	m.keyColumnWidth = keyWidth
	m.valueColumnWidth = valueWidth
	m.keyInput.Width = keyWidth
	m.valueInput.Width = valueWidth
	m.table.SetColumns([]table.Column{
		{Title: "Key", Width: keyWidth},
		{Title: "Value", Width: valueWidth},
	})

	// ponytail: grow with row count, capped at 32 so the table doesn't eat the screen.
	headerHeight := lipgloss.Height(m.table.View()) - m.table.Height()
	tableHeight := len(m.table.Rows()) + headerHeight
	tableHeight = min(max(5, tableHeight), 32)
	tableHeight = min(tableHeight, max(5, m.height-10))
	m.table.SetHeight(tableHeight)
}

func (m model) desiredWidth() int {
	keyWidth := max(12, m.desiredKeyWidth())
	valueWidth := max(12, m.desiredValueWidth())

	return max(52, keyWidth+valueWidth+tableCellHorizontalFrameSize)
}

func (m model) columnWidths(contentWidth int) (int, int) {
	const (
		minKeyWidth   = 12
		minValueWidth = 12
	)

	available := max(0, contentWidth-tableCellHorizontalFrameSize)
	keyWidth := max(minKeyWidth, m.desiredKeyWidth())
	valueWidth := max(minValueWidth, m.desiredValueWidth())

	if keyWidth+valueWidth <= available {
		return keyWidth, available - keyWidth
	}

	if available <= minKeyWidth+minValueWidth {
		return minKeyWidth, minValueWidth
	}

	valueWidth = max(minValueWidth, min(valueWidth, available-keyWidth))
	keyWidth = max(minKeyWidth, available-valueWidth)

	return keyWidth, valueWidth
}

func (m model) desiredKeyWidth() int {
	width := max(lipgloss.Width("Key"), lipgloss.Width(m.keyInput.Value()))
	for _, row := range m.table.Rows() {
		if len(row) > 0 {
			width = max(width, lipgloss.Width(row[0]))
		}
	}
	return width
}

func (m model) desiredValueWidth() int {
	width := max(lipgloss.Width("Value"), lipgloss.Width(m.valueInput.Value()))
	for _, row := range m.table.Rows() {
		if len(row) > 1 {
			width = max(width, lipgloss.Width(row[1]))
		}
	}
	return width
}

func (m model) inputRowView() string {
	cellStyle := lipgloss.NewStyle().Padding(0, 1)
	innerStyle := func(width int) lipgloss.Style {
		return lipgloss.NewStyle().Width(width).MaxWidth(width).Inline(true)
	}

	keyCell := cellStyle.Render(innerStyle(m.keyColumnWidth).Render(m.keyInput.View()))
	valueCell := cellStyle.Render(innerStyle(m.valueColumnWidth).Render(m.valueInput.View()))

	return lipgloss.JoinHorizontal(lipgloss.Top, keyCell, valueCell)
}

func (m *model) applyInputStyles() {
	muted := lipgloss.NewStyle().Foreground(lipgloss.Color("240"))
	active := lipgloss.NewStyle().Foreground(purple)
	plain := lipgloss.NewStyle()

	m.keyInput.TextStyle = plain
	m.keyInput.PlaceholderStyle = muted
	m.keyInput.Cursor.Style = plain.Reverse(true)
	m.keyInput.Cursor.TextStyle = plain
	m.valueInput.TextStyle = plain
	m.valueInput.PlaceholderStyle = muted
	m.valueInput.Cursor.Style = plain.Reverse(true)
	m.valueInput.Cursor.TextStyle = plain

	if m.focus == keyFocus {
		m.keyInput.TextStyle = active
		m.keyInput.PlaceholderStyle = active
		m.keyInput.Cursor.Style = active.Reverse(true)
		m.keyInput.Cursor.TextStyle = active
	}

	if m.focus == valueFocus {
		m.valueInput.TextStyle = active
		m.valueInput.PlaceholderStyle = active
		m.valueInput.Cursor.Style = active.Reverse(true)
		m.valueInput.Cursor.TextStyle = active
	}
}

func (m *model) fillInputsFromSelection() {
	row := m.table.SelectedRow()
	if len(row) < 1 {
		return
	}
	m.setKeyInput(row[0])
	m.setValueInput(m.raw[row[0]])
	m.status = "editing " + row[0]
	if m.quotedValue {
		m.status = quotedValueHint
	}
	m.resize()
}

func (m *model) setKeyInput(key string) {
	m.keyInput.SetValue(key)
	m.keyInput.CursorEnd()
	m.editKey = key
}

// targetKey returns the key to save to. Stored keys are used exactly as they
// are; surrounding spaces are only dropped from new ones.
func (m model) targetKey() string {
	if m.editKey != "" {
		return m.editKey
	}
	key := m.keyInput.Value()
	if _, exists := m.raw[key]; exists {
		return key
	}
	return strings.TrimSpace(key)
}

func (m *model) setValueInput(value string) {
	m.quotedValue = needsQuoting(value)
	if m.quotedValue {
		value = `"` + escapeValue(value) + `"`
	}
	m.valueInput.SetValue(value)
}

// needsQuoting reports whether the text input would drop or replace part of
// value, which it does for control characters and U+FFFD.
func needsQuoting(value string) bool {
	return !utf8.ValidString(value) || strings.ContainsFunc(value, func(r rune) bool {
		return r == utf8.RuneError || unicode.IsControl(r)
	})
}

// escapeValue escapes value for use between double quotes.
func escapeValue(value string) string {
	quoted := strconv.Quote(value)
	return strings.ReplaceAll(quoted[1:len(quoted)-1], "\uFFFD", `\ufffd`)
}

// pasteValue inserts text at the cursor of the value input, escaping it when
// the value is quoted and switching to a quoted value when text needs it. It
// returns false if the text input can handle the paste itself.
func (m *model) pasteValue(text string) bool {
	// Many terminals send line breaks in pasted text as carriage returns.
	text = strings.ReplaceAll(text, "\r\n", "\n")
	text = strings.ReplaceAll(text, "\r", "\n")
	if text == "" || (!m.quotedValue && !needsQuoting(text)) {
		return false
	}

	value := []rune(m.valueInput.Value())
	pos := m.valueInput.Position()
	var head, tail string
	if m.quotedValue {
		pos = quotedInsertPosition(value, pos)
		head, tail = string(value[:pos]), string(value[pos:])
	} else {
		head = `"` + escapeValue(string(value[:pos]))
		tail = escapeValue(string(value[pos:])) + `"`
	}
	head += escapeValue(text)

	m.quotedValue = true
	m.valueInput.SetValue(head + tail)
	m.valueInput.SetCursor(utf8.RuneCountInString(head))
	m.status = quotedValueHint
	return true
}

// quotedInsertPosition returns the first position at or after pos that is
// between the quotes and not inside an escape sequence.
func quotedInsertPosition(value []rune, pos int) int {
	if len(value) == 0 || value[0] != '"' {
		return pos
	}
	i := 1
	rest := string(value[1:])
	for i < pos && rest != "" {
		if rest == `"` {
			break
		}
		_, _, tail, err := strconv.UnquoteChar(rest, '"')
		if err != nil {
			_, size := utf8.DecodeRuneInString(rest)
			rest = rest[size:]
			i++
			continue
		}
		i += utf8.RuneCountInString(rest[:len(rest)-len(tail)])
		rest = tail
	}
	return i
}

// pasteCmd reads the clipboard and delivers it like a paste from the terminal.
func pasteCmd() tea.Msg {
	text, err := clipboard.ReadAll()
	if err != nil {
		return pasteErrMsg{err: err}
	}
	return tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(text), Paste: true}
}

// runSkate returns only what skate writes to stdout. Its stderr is used for
// the error, so warnings never end up in a key or value.
func runSkate(stdin io.Reader, args ...string) ([]byte, error) {
	var stdout, stderr bytes.Buffer
	cmd := exec.Command("skate", args...)
	cmd.Stdin = stdin
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return nil, commandErr(err, stderr.Bytes())
	}
	return stdout.Bytes(), nil
}

func loadRowsCmd() tea.Cmd {
	return func() tea.Msg {
		out, err := runSkate(nil, "list", "--keys-only")
		if err != nil {
			return listMsg{err: err}
		}

		keys := parseKeys(out)
		rows := make([]table.Row, 0, len(keys))
		rawValues := make(map[string]string, len(keys))
		for _, key := range keys {
			// "--" keeps keys that start with a dash from being read as options.
			valueOut, err := runSkate(nil, "get", "--", key)
			if err != nil {
				return listMsg{err: err}
			}
			value := string(valueOut)
			rawValues[key] = value
			rows = append(rows, table.Row{key, displayValue(value)})
		}

		return listMsg{rows: rows, rawValues: rawValues}
	}
}

func setCmd(key string, value string) tea.Cmd {
	return func() tea.Msg {
		_, err := runSkate(strings.NewReader(value), "set", "--", key)
		return setMsg{key: key, err: err}
	}
}

func deleteCmd(key string) tea.Cmd {
	return func() tea.Msg {
		_, err := runSkate(nil, "delete", "--", key)
		return deleteMsg{key: key, err: err}
	}
}

func parseKeys(out []byte) []string {
	keys := []string{}
	scanner := bufio.NewScanner(bytes.NewReader(out))
	for scanner.Scan() {
		line := strings.TrimSuffix(scanner.Text(), "\r")
		if line == "" {
			continue
		}
		keys = append(keys, line)
	}
	return keys
}

func displayValue(value string) string {
	value = strings.ReplaceAll(value, "\r\n", "\n")
	value = strings.ReplaceAll(value, "\r", "\\r")
	return strings.ReplaceAll(value, "\n", "\\n")
}

func commandErr(err error, out []byte) error {
	msg := strings.TrimSpace(string(out))
	if msg == "" {
		return err
	}
	return fmt.Errorf("%w: %s", err, msg)
}
