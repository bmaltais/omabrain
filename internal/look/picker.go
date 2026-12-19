package look

// The rows of the /model picker (docs/terminal.md, "/model"): a dim title and
// a list whose row under the cursor is bold; and the rows of the "/" menu.

import (
	"strings"

	"github.com/charmbracelet/x/ansi"
)

// PickerTitle is the line over the rows of a picker.
func PickerTitle(text string, st Style) string { return paint(st.dim, text) }

// PickerRows styles lines, and the one at cursor is bold.
func PickerRows(lines []string, cursor int, st Style) []string {
	out := make([]string, len(lines))
	for i, l := range lines {
		if i == cursor {
			l = paint(st.bold, l)
		}
		out[i] = l
	}
	return out
}

// Kind is what a name of the "/" menu is: what /NAME reaches. The order is
// that of a tie in the menu.
type Kind int

const (
	KindCommand Kind = iota // a command of omabrain
	KindSkill               // a skill, of a folder or a plugin, user-only too
	KindBrain               // a brain
	KindRole                // a role of roles.toml
)

func (k Kind) String() string { return [...]string{"command", "skill", "brain", "role"}[k] }

// colour is the SGR code of the name of a kind: commands in the accent (blue),
// skills green, brains magenta, roles yellow.
func (k Kind) colour(st Style) string {
	return [...]string{st.accent, st.green, st.magenta, st.yellow}[k]
}

// kindCols is the width of the kind word at the right of a menu row.
const kindCols = 7 // "command"

// kindMinCols is the narrowest terminal whose coloured menu rows name the
// kind: below it the colour tells the kind and the description gets the room.
// A style with no colour keeps the word at any width.
const kindMinCols = 60

// MenuRow is a row of the "/" menu, cols wide at most: a mark ("▸" on the
// selected row, which is bold), "/name" in the colour of its kind in a column
// of nameW cells, the description dim, and the kind word dim at the right.
// The description is cut to what room is left, and a row with no room for it
// has the name alone. Under kindMinCols a coloured row has no kind word. name and desc
// are plain and on one line.
func MenuRow(k Kind, name, desc string, selected bool, nameW, cols int, st Style) string {
	mark, code := "  ", k.colour(st)
	if selected {
		mark = paint(st.bold, "▸ ")
		switch {
		case code == "":
			code = st.bold
		case st.bold != "":
			code = st.bold + ";" + code
		}
	}
	n := ansi.Truncate("/"+name, nameW, "…")
	head := "  " + mark + paint(code, n) + strings.Repeat(" ", nameW-ansi.StringWidth(n))
	showKind := cols >= kindMinCols || code == "" // with no colour the word is the only sign of the kind
	room := cols - 2 - 2 - nameW - 2 - 1
	if showKind {
		room -= kindCols + 1
	}
	if room < 4 {
		return head
	}
	desc = ansi.Truncate(desc, room, "…")
	if !showKind {
		return head + "  " + paint(st.dim, desc)
	}
	pad := strings.Repeat(" ", room-ansi.StringWidth(desc))
	kind := strings.Repeat(" ", kindCols-len(k.String())) + k.String()
	return head + "  " + paint(st.dim, desc) + pad + " " + paint(st.dim, kind)
}
