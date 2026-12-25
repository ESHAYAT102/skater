package main

import (
	"errors"
	"strconv"
	"strings"
	"testing"

	"github.com/charmbracelet/bubbles/table"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
)

func TestEditMultilineValuePreservesStoredBytes(t *testing.T) {
	m := newModel()
	value := "first\\path\r\n\tsecond\n"
	m.raw["key"] = value
	m.table.SetRows([]table.Row{{"key", displayValue(value)}})
	m.fillInputsFromSelection()
	if !m.quotedValue || m.valueInput.Value() != strconv.Quote(value) {
		t.Fatalf("editor did not preserve the value: %q", m.valueInput.Value())
	}
	if next, cmd := m.save(); cmd != nil || next.(model).status != "no changes to key" {
		t.Fatal("unchanged value should not be rewritten")
	}
	m.valueInput.SetValue(`"an invalid \x escape"`)
	if next, cmd := m.save(); cmd != nil || !strings.HasPrefix(next.(model).status, "save failed:") {
		t.Fatal("invalid escapes should not be saved")
	}
}

func TestParseKeys(t *testing.T) {
	keys := parseKeys([]byte("alpha\nbeta\n"))

	if len(keys) != 2 {
		t.Fatalf("expected 2 keys, got %d", len(keys))
	}
	if keys[0] != "alpha" {
		t.Fatalf("unexpected first key: %q", keys[0])
	}
	if keys[1] != "beta" {
		t.Fatalf("unexpected second key: %q", keys[1])
	}
}

func TestParseKeysSkipsEmptyLines(t *testing.T) {
	keys := parseKeys([]byte("alpha\n\nbeta\n"))

	if len(keys) != 2 {
		t.Fatalf("expected 2 keys, got %d", len(keys))
	}
	if keys[0] != "alpha" || keys[1] != "beta" {
		t.Fatalf("unexpected keys: %#v", keys)
	}
}

func TestDisplayValueEscapesNewlines(t *testing.T) {
	got := displayValue("one\ntwo\r\nthree")

	if got != `one\ntwo\nthree` {
		t.Fatalf("unexpected display value: %q", got)
	}
}

func TestResizeColumnsFillTableWidth(t *testing.T) {
	m := newModel()
	m.width = 80
	m.height = 24
	m.resize()

	got := m.keyColumnWidth + m.valueColumnWidth + tableCellHorizontalFrameSize
	if got != m.table.Width() {
		t.Fatalf("column widths plus cell padding = %d, table width = %d", got, m.table.Width())
	}
	if got := lipgloss.Width(m.inputRowView()); got != m.table.Width() {
		t.Fatalf("input row width = %d, table width = %d", got, m.table.Width())
	}
}

func TestResizeColumnsFitContentBeforeTerminalMax(t *testing.T) {
	m := newModel()
	key := strings.Repeat("k", 40)
	value := "short"
	m.table.SetRows([]table.Row{{key, value}})
	m.width = 120
	m.height = 24
	m.resize()

	maxWidth := m.width - tableFrame.GetHorizontalFrameSize()
	if m.table.Width() >= maxWidth {
		t.Fatalf("table width = %d, max width = %d; expected content-sized table", m.table.Width(), maxWidth)
	}
	if m.keyColumnWidth < lipgloss.Width(key) {
		t.Fatalf("key column width = %d, key width = %d", m.keyColumnWidth, lipgloss.Width(key))
	}
	if m.valueColumnWidth < lipgloss.Width(value) {
		t.Fatalf("value column width = %d, value width = %d", m.valueColumnWidth, lipgloss.Width(value))
	}
}

func TestResizeColumnsUseTerminalMaxWhenContentTooWide(t *testing.T) {
	m := newModel()
	m.table.SetRows([]table.Row{{"key", strings.Repeat("v", 120)}})
	m.width = 80
	m.height = 24
	m.resize()

	maxWidth := m.width - tableFrame.GetHorizontalFrameSize()
	if m.table.Width() != maxWidth {
		t.Fatalf("table width = %d, max width = %d", m.table.Width(), maxWidth)
	}
	if got := m.keyColumnWidth + m.valueColumnWidth + tableCellHorizontalFrameSize; got != m.table.Width() {
		t.Fatalf("column widths plus cell padding = %d, table width = %d", got, m.table.Width())
	}
}

func TestResizeTableHeightGrowsWithRowsAndCapsAtThirtyTwo(t *testing.T) {
	m := newModel()
	m.width = 80
	m.height = 50

	rows := make([]table.Row, 14)
	for i := range rows {
		rows[i] = table.Row{"key", "value"}
	}
	m.table.SetRows(rows)
	m.resize()

	if got := m.table.Height(); got != 14 {
		t.Fatalf("viewport height = %d, expected 14", got)
	}
	if got := lipgloss.Height(m.table.View()); got != 16 {
		t.Fatalf("table height = %d, expected 16", got)
	}

	rows = make([]table.Row, 40)
	for i := range rows {
		rows[i] = table.Row{"key", "value"}
	}
	m.table.SetRows(rows)
	m.resize()

	if got := lipgloss.Height(m.table.View()); got != 32 {
		t.Fatalf("table height = %d, expected 32", got)
	}
}

func press(m model, msg tea.KeyMsg) model {
	next, _ := m.Update(msg)
	return next.(model)
}

func selectValue(m *model, value string) {
	m.raw = map[string]string{"key": value}
	m.table.SetRows([]table.Row{{"key", displayValue(value)}})
	m.table.SetCursor(0)
	m.fillInputsFromSelection()
}

func TestReplacementCharacterSurvivesEditing(t *testing.T) {
	for _, value := range []string{"a\uFFFDb", "a\uFFFD\\\n\xff"} {
		m := newModel()
		selectValue(&m, value)
		if next, cmd := m.save(); cmd != nil || next.(model).status != "no changes to key" {
			t.Fatalf("opening and saving %q would change it: %q", value, m.valueInput.Value())
		}
	}
}

func TestUnchangedCheckIgnoresOutdatedValues(t *testing.T) {
	m := newModel()
	next, _ := m.Update(listMsg{rawValues: map[string]string{"key": "old"}})
	m = next.(model)
	m.keyInput.SetValue("key")
	m.setValueInput("new")
	next, _ = m.save()
	next, _ = next.(model).Update(setMsg{key: "key"})
	next, _ = next.(model).Update(listMsg{err: errors.New("locked")})
	m = next.(model)
	m.keyInput.SetValue("key")
	m.setValueInput("old")
	if _, cmd := m.save(); cmd == nil {
		t.Fatal("restoring the old value should be saved")
	}
}

func TestQuotedModeEndsWithPlainValues(t *testing.T) {
	m := newModel()
	selectValue(&m, "one\ntwo")
	selectValue(&m, `"plain\n"`)
	if m.quotedValue || strings.Contains(m.status, "quoted") {
		t.Fatalf("plain value still treated as quoted: %q", m.status)
	}

	selectValue(&m, "one\ntwo")
	m.setFocus(valueFocus)
	m.valueInput.CursorEnd()
	m = press(m, tea.KeyMsg{Type: tea.KeyCtrlU})
	if m.quotedValue || strings.Contains(m.status, "quoted") {
		t.Fatalf("cleared value still treated as quoted: %q", m.status)
	}
	m = press(m, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("plain")})
	if _, cmd := m.save(); cmd == nil {
		t.Fatal("plain replacement should be saved")
	}
}
