package look

// The rows of the /model picker (docs/terminal.md, "/model"): a dim title and
// a list whose row under the cursor is bold.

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
