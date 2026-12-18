package look

import (
	"fmt"
	"strings"

	"github.com/charmbracelet/x/ansi"

	"github.com/bmaltais/omabrain/internal/act"
)

// CostRow is what one brain with one model did in the session, for /cost.
// Chosen says how its turns were picked, such as "pinned 1, sampled 2".
type CostRow struct {
	Brain, Model        string
	Turns, Rounds       int
	TokensIn, TokensOut int
	CostUSD             float64
	Chosen              string
}

// The narrowest the model and the brain are cut to before the table gives way
// to the stacked form.
const modelMin, brainMin = 10, 14

// Costs is the table of /cost, one row for each brain and model, in the order
// given. It is a table when one row fits in cols, with the brain's name in the
// colour of a brain in the "/" menu. On a narrower screen each row is two
// lines: the names, then the figures under them.
func Costs(rows []CostRow, cols int, st Style) []string {
	if len(rows) == 0 {
		return nil
	}
	head := []string{"BRAIN", "MODEL", "TURNS", "ROUNDS", "IN", "OUT", "COST", "CHOSEN"}
	cells := make([][]string, len(rows))
	width := make([]int, len(head))
	for i, h := range head {
		width[i] = len(h)
	}
	for i, r := range rows {
		cells[i] = []string{flat(r.Brain), modelName(r), fmt.Sprint(r.Turns), fmt.Sprint(r.Rounds),
			thousands(r.TokensIn), thousands(r.TokensOut), fmt.Sprintf("$%.4f", r.CostUSD), flat(r.Chosen)}
		for j, c := range cells[i] {
			width[j] = max(width[j], ansi.StringWidth(c))
		}
	}
	const gap = 2
	total := gap * (len(head) - 1)
	for _, w := range width {
		total += w
	}
	// The model is cut first, then the brain's name.
	for _, c := range []struct{ col, floor int }{{1, modelMin}, {0, brainMin}} {
		cut := min(width[c.col], max(width[c.col]-max(total-cols, 0), c.floor))
		total -= width[c.col] - cut
		width[c.col] = cut
	}
	if total > cols {
		return stackedCosts(rows, cols, st)
	}
	line := func(cell func(int) string) string {
		var b strings.Builder
		for j := range head {
			if j > 0 {
				b.WriteString(strings.Repeat(" ", gap))
			}
			b.WriteString(cell(j))
		}
		return strings.TrimRight(b.String(), " ")
	}
	// A cell is padded to its column: left for the names, right for the figures.
	pad := func(j int, text string, code string) string {
		text = ansi.Truncate(text, width[j], "…")
		space := strings.Repeat(" ", width[j]-ansi.StringWidth(text))
		if j >= 2 && j <= 6 {
			return space + paint(code, text)
		}
		return paint(code, text) + space
	}
	out := []string{line(func(j int) string { return pad(j, head[j], st.dim) })}
	for _, row := range cells {
		out = append(out, line(func(j int) string {
			switch j {
			case 0:
				return pad(j, row[j], KindBrain.colour(st))
			case 7:
				return pad(j, row[j], st.dim)
			}
			return pad(j, row[j], "")
		}))
	}
	return out
}

// modelName is the model of a row, or "-" when it has none that differs from
// the brain's name.
func modelName(r CostRow) string {
	if m := flat(r.Model); m != "" && m != r.Brain {
		return m
	}
	return "-"
}

// stackedCosts is Costs for a screen too narrow for the table.
func stackedCosts(rows []CostRow, cols int, st Style) []string {
	var out []string
	for _, r := range rows {
		brain := ansi.Truncate(flat(r.Brain), cols, "…")
		name := paint(KindBrain.colour(st), brain)
		if room := cols - ansi.StringWidth(brain) - 1; room >= 2 && modelName(r) != "-" {
			name += " " + paint(st.dim, ansi.Truncate(modelName(r), room, "…"))
		}
		out = append(out, name)
		text := fmt.Sprintf("%s · %s · %s in / %s out · $%.4f", act.Counted(r.Turns, false, "turn", "turns"),
			act.Counted(r.Rounds, false, "round", "rounds"), thousands(r.TokensIn), thousands(r.TokensOut), r.CostUSD)
		if r.Chosen != "" {
			text += " · " + flat(r.Chosen)
		}
		indent := strings.Repeat(" ", min(2, cols/2))
		for _, l := range wrapAt(max(cols-len(indent), 1), max(cols-len(indent), 1), true, span{st.dim, text, ""}) {
			out = append(out, indent+l)
		}
	}
	return out
}
