package main

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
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

func paste(m model, text string) model {
	return press(m, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(text), Paste: true})
}

func TestPasteIntoPlainValue(t *testing.T) {
	for _, tc := range []struct {
		name, value, paste, want string
		cursor                   int
		quoted                   bool
	}{
		{"single line stays plain", "ab", `"x\y"`, `a"x\y"b`, 1, false},
		{"empty value", "", "one\n\ttwo\n", "one\n\ttwo\n", 0, true},
		{"terminal carriage returns", "", "one\rtwo\r\nthree", "one\ntwo\nthree", 0, true},
		{"middle of text needing escapes", `é"\n`, "1\n2", "é\"1\n2\\n", 2, true},
		{"long paste", "", strings.Repeat("line \\ \"q\"\n", 500), strings.Repeat("line \\ \"q\"\n", 500), 0, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := newModel()
			m.setFocus(valueFocus)
			m.setValueInput(tc.value)
			m.valueInput.SetCursor(tc.cursor)
			m = paste(m, tc.paste)
			if m.quotedValue != tc.quoted {
				t.Fatalf("quoted = %v", m.quotedValue)
			}
			if (m.status == quotedValueHint) != tc.quoted {
				t.Fatalf("unexpected status: %q", m.status)
			}
			got := m.valueInput.Value()
			if tc.quoted {
				var err error
				if got, err = strconv.Unquote(got); err != nil {
					t.Fatal(err)
				}
			}
			if got != tc.want {
				t.Fatalf("got %q, want %q", got, tc.want)
			}
		})
	}
}

func TestPasteIntoQuotedValueAtEveryCursorPosition(t *testing.T) {
	value := "a\n\"\\é\xff\x01\u200b\uFFFDz"
	pasted := "C:\\new \"q\"\n\t"
	m := newModel()
	selectValue(&m, value)
	m.setFocus(valueFocus)
	for pos := 0; pos <= len([]rune(m.valueInput.Value())); pos++ {
		edited := m
		edited.valueInput.SetCursor(pos)
		edited = paste(edited, pasted)
		// Typing after the paste must continue right behind it.
		edited = press(edited, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("!")})
		got, err := strconv.Unquote(edited.valueInput.Value())
		if err != nil {
			t.Fatalf("cursor %d: invalid value %q", pos, edited.valueInput.Value())
		}
		if strings.Count(got, pasted+"!") != 1 || strings.Replace(got, pasted+"!", "", 1) != value {
			t.Fatalf("cursor %d: corrupted value %q", pos, got)
		}
	}
}

func TestTargetKey(t *testing.T) {
	m := newModel()
	m.raw = map[string]string{" foo": "1", "foo": "2", "a\tb": "3", "a b": "4"}
	m.setFocus(keyFocus)
	for key := range m.raw {
		m.table.SetRows([]table.Row{{key, "value"}})
		m.fillInputsFromSelection()
		if got := m.targetKey(); got != key {
			t.Fatalf("editing %q would write to %q", key, got)
		}
	}

	m.setKeyInput("a\tb")
	m = press(m, tea.KeyMsg{Type: tea.KeyBackspace})
	m = press(m, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("b")})
	if got := m.targetKey(); got != "a b" {
		t.Fatalf("typed key resolved to %q", got)
	}

	// Retyping part of a stored key still finds it.
	m.setKeyInput(" foo")
	m = press(m, tea.KeyMsg{Type: tea.KeyBackspace})
	m = press(m, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("o")})
	if got := m.targetKey(); got != " foo" {
		t.Fatalf("retyped key resolved to %q", got)
	}

	// A key that disappeared from the list must not turn into another key.
	m.setKeyInput(" foo")
	delete(m.raw, " foo")
	if got := m.targetKey(); got != " foo" {
		t.Fatalf("removed key resolved to %q", got)
	}

	m.setKeyInput("")
	m = paste(m, " new\n")
	if got := m.targetKey(); got != "new" {
		t.Fatalf("new key resolved to %q", got)
	}
}

func TestPasteCursorAndHintAfterLoad(t *testing.T) {
	m := newModel()
	m.setFocus(valueFocus)
	m.setValueInput("éz")
	m.valueInput.SetCursor(1)
	m = paste(m, "\t")
	next, _ := m.Update(listMsg{})
	m = next.(model)
	if m.status != quotedValueHint || m.valueInput.Position() != 4 {
		t.Fatalf("status %q, cursor %d", m.status, m.valueInput.Position())
	}
	m = paste(m, `"\`)
	if got := m.valueInput.Value(); got != `"é\t\"\\z"` || m.valueInput.Position() != 8 {
		t.Fatalf("value %q, cursor %d", got, m.valueInput.Position())
	}
}

// useFakeSkate puts a stub skate first in PATH that stores values as files,
// rejects unknown options like the real one and always warns on stderr.
func useFakeSkate(t *testing.T) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("needs a POSIX shell")
	}
	dir := t.TempDir()
	store := filepath.Join(dir, "store")
	if err := os.Mkdir(store, 0o755); err != nil {
		t.Fatal(err)
	}
	script := `#!/bin/sh
echo "a warning" >&2
command=$1
shift
if [ "$command" = list ]; then ls -A "$SKATER_TEST_STORE"; exit; fi
case $1 in
--) shift ;;
-*) echo "unknown option $1" >&2; exit 1 ;;
esac
case $command in
get) cat "$SKATER_TEST_STORE/$1" ;;
set) cat >"$SKATER_TEST_STORE/$1" ;;
delete) rm "$SKATER_TEST_STORE/$1" ;;
esac
`
	if err := os.WriteFile(filepath.Join(dir, "skate"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("SKATER_TEST_STORE", store)
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	return store
}

func TestCommandsWithUnusualKeysAndWarnings(t *testing.T) {
	store := useFakeSkate(t)
	for _, key := range []string{"-foo", "--help", " foo", "foo", "foo ", "  ", "a\tb"} {
		value := "value of " + key + "\n"
		if msg := setCmd(key, value)().(setMsg); msg.err != nil {
			t.Fatal(msg.err)
		}
		list := loadRowsCmd()().(listMsg)
		if list.err != nil {
			t.Fatal(list.err)
		}
		if len(list.rows) != 1 || list.rawValues[key] != value {
			t.Fatalf("unexpected values for %q: %q", key, list.rawValues)
		}
		if msg := deleteCmd(key)().(deleteMsg); msg.err != nil {
			t.Fatal(msg.err)
		}
		if _, err := os.Stat(filepath.Join(store, key)); !os.IsNotExist(err) {
			t.Fatalf("%q was not deleted", key)
		}
	}
	if msg := deleteCmd("missing")().(deleteMsg); msg.err == nil || !strings.Contains(msg.err.Error(), "a warning") {
		t.Fatalf("stderr missing from error: %v", msg.err)
	}
}
