package main

import (
	"os"
	"strconv"

	tea "charm.land/bubbletea/v2"
)

// The renderer computes hit regions from the same wrapped, scrolled lines it
// draws. Recompute them only for clicks, without retaining a second layout.
type screenHit struct {
	x, y, bodyTop int
	action        string
	index         int
}

func (h *screenHit) zone(x, y, width int, action string, index int) {
	if h != nil && h.y == y && h.x >= x && h.x < x+width {
		h.action, h.index = action, index
	}
}

func mouseEnabled() bool { return os.Getenv("DCL_NO_MOUSE") == "" && os.Getenv("TERM") != "dumb" }

func (m *tuiEditor) click(x, y int) tea.Cmd {
	if m.saved != "" || m.modal == "busy" || m.width < 40 || m.height < 10 {
		return nil
	}
	hit := screenHit{x: x, y: y}
	renderTUI(m.snapshot(), &hit)
	switch hit.action {
	case "tab":
		if m.modal == "" && !m.typing {
			return m.key(strconv.Itoa(hit.index+1), "")
		}
	case "row":
		if m.modal == "" && !m.typing {
			m.pos[m.tab] = hit.index
			return m.key("enter", "")
		}
	case "item":
		switch m.modal {
		case "choice", "preset", "providers", "auth":
			m.index = hit.index
			return m.key("enter", "")
		case "review", "help", "delete", "quit":
			m.index = hit.index
		}
	case "", "↑↓", "←→", "y": // Ignore navigation legends.
	default:
		return m.key(hit.action, "")
	}
	return nil
}
