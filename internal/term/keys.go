package term

import (
	"strings"

	tea "github.com/charmbracelet/bubbletea"
)

// Encode turns a Bubble Tea key press into the bytes a terminal would send.
// ok is false for keys that have no terminal meaning (handled by the caller).
func Encode(k tea.KeyMsg) (b []byte, ok bool) {
	if k.Paste {
		return []byte(string(k.Runes)), true
	}
	seq := func(s string) ([]byte, bool) { return []byte(s), true }
	switch k.Type {
	case tea.KeyRunes:
		s := string(k.Runes)
		if k.Alt {
			return seq("\x1b" + s)
		}
		return seq(s)
	case tea.KeySpace:
		if k.Alt {
			return seq("\x1b ")
		}
		return seq(" ")
	case tea.KeyEnter:
		return seq("\r")
	case tea.KeyBackspace:
		if k.Alt {
			return seq("\x1b\x7f")
		}
		return seq("\x7f")
	case tea.KeyTab:
		return seq("\t")
	case tea.KeyShiftTab:
		return seq("\x1b[Z")
	case tea.KeyEsc:
		return seq("\x1b")
	case tea.KeyUp:
		return seq("\x1b[A")
	case tea.KeyDown:
		return seq("\x1b[B")
	case tea.KeyRight:
		return seq("\x1b[C")
	case tea.KeyLeft:
		return seq("\x1b[D")
	case tea.KeyShiftUp:
		return seq("\x1b[1;2A")
	case tea.KeyShiftDown:
		return seq("\x1b[1;2B")
	case tea.KeyShiftRight:
		return seq("\x1b[1;2C")
	case tea.KeyShiftLeft:
		return seq("\x1b[1;2D")
	case tea.KeyCtrlUp:
		return seq("\x1b[1;5A")
	case tea.KeyCtrlDown:
		return seq("\x1b[1;5B")
	case tea.KeyCtrlRight:
		return seq("\x1b[1;5C")
	case tea.KeyCtrlLeft:
		return seq("\x1b[1;5D")
	case tea.KeyHome:
		return seq("\x1b[H")
	case tea.KeyEnd:
		return seq("\x1b[F")
	case tea.KeyPgUp:
		return seq("\x1b[5~")
	case tea.KeyPgDown:
		return seq("\x1b[6~")
	case tea.KeyDelete:
		return seq("\x1b[3~")
	case tea.KeyInsert:
		return seq("\x1b[2~")
	case tea.KeyF1:
		return seq("\x1bOP")
	case tea.KeyF2:
		return seq("\x1bOQ")
	case tea.KeyF3:
		return seq("\x1bOR")
	case tea.KeyF4:
		return seq("\x1bOS")
	case tea.KeyF5:
		return seq("\x1b[15~")
	case tea.KeyF6:
		return seq("\x1b[17~")
	case tea.KeyF7:
		return seq("\x1b[18~")
	case tea.KeyF8:
		return seq("\x1b[19~")
	case tea.KeyF9:
		return seq("\x1b[20~")
	case tea.KeyF10:
		return seq("\x1b[21~")
	case tea.KeyF11:
		return seq("\x1b[23~")
	case tea.KeyF12:
		return seq("\x1b[24~")
	}
	// ctrl+letter and friends: Bubble Tea names them "ctrl+a" … "ctrl+z",
	// "ctrl+@", "ctrl+[", "ctrl+\\", "ctrl+]", "ctrl+^", "ctrl+_".
	name := k.String()
	if strings.HasPrefix(name, "ctrl+") && len(name) == 6 {
		c := name[5]
		switch {
		case c >= 'a' && c <= 'z':
			return []byte{c - 'a' + 1}, true
		case c == '@':
			return []byte{0}, true
		case c == '[':
			return []byte{0x1b}, true
		case c == '\\':
			return []byte{0x1c}, true
		case c == ']':
			return []byte{0x1d}, true
		case c == '^':
			return []byte{0x1e}, true
		case c == '_':
			return []byte{0x1f}, true
		}
	}
	return nil, false
}
