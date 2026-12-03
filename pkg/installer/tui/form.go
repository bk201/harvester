package tui

import (
	"fmt"
	"slices"
	"strings"

	"charm.land/bubbles/v2/key"
	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	v1 "github.com/harvester/harvester/pkg/installer/api/v1"
)

// formAction is what a key press asks the app to do.
type formAction int

const (
	formNone formAction = iota
	formSubmit
	formBack
	formPreview
)

// widget is how a field is shown and edited.
type widget int

const (
	// widgetText is a text or password input.
	widgetText widget = iota
	// widgetRadio shows a few short choices on one line.
	widgetRadio
	// widgetList shows the choices one per line, with their details.
	widgetList
	// widgetCycle shows the chosen value; Left and Right change it.
	widgetCycle
	// widgetChecks shows check boxes, one per line.
	widgetChecks
)

// formField is the input of a wizard field.
type formField struct {
	def     v1.WizardField
	widget  widget
	input   textinput.Model
	choice  int
	checked map[string]bool
	cursor  int
}

// form shows a wizard step and collects its values.
type form struct {
	step   v1.WizardStep
	fields []*formField
	focus  int
	errors map[string]string
	// width is the width of the content area.
	width int
	// scroll is the first line shown of a step without fields.
	scroll int
}

// markerWidth is the width of the focus marker before a label.
const markerWidth = 2

func (f *form) valueWidth() int {
	return max(16, f.width-markerWidth-labelWidth)
}

// newForm returns a form for the step. Values typed before, by field ID,
// replace the step's values, so a preview keeps what the user typed.
func newForm(step v1.WizardStep, typed map[string]string, width int) *form {
	f := &form{step: step, width: width}
	for _, def := range step.Fields {
		value := def.Value
		if v, ok := typed[def.ID]; ok {
			value = v
		}
		field := &formField{def: def, widget: widgetFor(def, f.valueWidth())}
		switch def.Kind {
		case v1.FieldSelect:
			field.choice = max(0, slices.IndexFunc(def.Options, func(o v1.WizardOption) bool { return o.Value == value }))
		case v1.FieldMultiSelect:
			field.checked = map[string]bool{}
			for _, v := range strings.Split(value, ",") {
				if v != "" {
					field.checked[v] = true
				}
			}
		default:
			field.input = textinput.New()
			field.input.Prompt = ""
			if def.Placeholder != "" {
				field.input.Placeholder = "(" + def.Placeholder + ")"
			}
			field.input.SetStyles(inputStyles())
			field.input.SetValue(value)
			field.input.SetWidth(f.valueWidth() - 1)
			if def.Kind == v1.FieldPassword {
				field.input.EchoMode = textinput.EchoPassword
				field.input.EchoCharacter = '*'
			}
		}
		f.fields = append(f.fields, field)
	}
	return f
}

// widgetFor picks how to show a field.
func widgetFor(def v1.WizardField, width int) widget {
	switch def.Kind {
	case v1.FieldMultiSelect:
		return widgetChecks
	case v1.FieldSelect:
		total := 0
		for _, o := range def.Options {
			if o.Description != "" || o.Detail != "" {
				return widgetList
			}
			total += lipgloss.Width(o.Text) + 3
		}
		if len(def.Options) <= 3 && total <= width {
			return widgetRadio
		}
		return widgetCycle
	}
	return widgetText
}

// focusCmd focuses the current field.
func (f *form) focusCmd() tea.Cmd {
	var cmd tea.Cmd
	for i, field := range f.fields {
		if field.widget != widgetText {
			continue
		}
		if i == f.focus {
			cmd = field.input.Focus()
		} else {
			field.input.Blur()
		}
	}
	return cmd
}

// focusField moves the focus to the field with the ID, if there is one.
func (f *form) focusField(id string) tea.Cmd {
	if i := slices.IndexFunc(f.fields, func(field *formField) bool { return field.def.ID == id }); i >= 0 {
		f.focus = i
	}
	return f.focusCmd()
}

// values returns the values by field ID.
func (f *form) values() map[string]string {
	values := map[string]string{}
	for _, field := range f.fields {
		switch field.def.Kind {
		case v1.FieldSelect:
			if len(field.def.Options) > 0 {
				values[field.def.ID] = field.def.Options[field.choice].Value
			}
		case v1.FieldMultiSelect:
			var selected []string
			for _, o := range field.def.Options {
				if field.checked[o.Value] {
					selected = append(selected, o.Value)
				}
			}
			values[field.def.ID] = strings.Join(selected, ",")
		default:
			values[field.def.ID] = field.input.Value()
		}
	}
	return values
}

func (f *form) move(delta int) tea.Cmd {
	f.focus = min(max(f.focus+delta, 0), max(len(f.fields)-1, 0))
	return f.focusCmd()
}

// choose changes the choice of a select field.
func (f *form) choose(field *formField, delta int) formAction {
	n := len(field.def.Options)
	if n == 0 {
		return formNone
	}
	field.choice = (field.choice + delta + n) % n
	if field.def.Preview {
		return formPreview
	}
	return formNone
}

// update handles a key press.
func (f *form) update(msg tea.KeyPressMsg) (formAction, tea.Cmd) {
	k := msg.String()
	if k == "esc" {
		return formBack, nil
	}
	if len(f.fields) == 0 {
		switch k {
		case "enter":
			return formSubmit, nil
		case "up":
			f.scroll = max(0, f.scroll-1)
		case "down":
			f.scroll = min(f.scroll+1, len(f.lines()))
		case "pgup":
			f.scroll = max(0, f.scroll-10)
		case "pgdown":
			f.scroll = min(f.scroll+10, len(f.lines()))
		}
		return formNone, nil
	}
	field := f.fields[f.focus]
	last := f.focus == len(f.fields)-1

	switch field.widget {
	case widgetRadio, widgetCycle:
		switch k {
		case "left":
			return f.choose(field, -1), nil
		case "right", "space":
			return f.choose(field, 1), nil
		}
	case widgetList:
		switch k {
		case "up":
			if field.choice > 0 {
				return f.choose(field, -1), nil
			}
		case "down":
			if field.choice < len(field.def.Options)-1 {
				return f.choose(field, 1), nil
			}
		}
	case widgetChecks:
		switch k {
		case "up":
			if field.cursor > 0 {
				field.cursor--
				return formNone, nil
			}
		case "down":
			if field.cursor < len(field.def.Options)-1 {
				field.cursor++
				return formNone, nil
			}
		case "space":
			if len(field.def.Options) > 0 {
				v := field.def.Options[field.cursor].Value
				field.checked[v] = !field.checked[v]
			}
			return formNone, nil
		}
	}

	switch k {
	case "up", "shift+tab":
		return formNone, f.move(-1)
	case "down", "tab":
		return formNone, f.move(1)
	case "enter":
		if last {
			return formSubmit, nil
		}
		return formNone, f.move(1)
	}

	if field.widget == widgetText {
		var cmd tea.Cmd
		field.input, cmd = field.input.Update(msg)
		return formNone, cmd
	}
	return formNone, nil
}

// help is the help for the focused field: the description of its chosen
// option and its help text. The screen shows it in an area of its own, so
// it is not mistaken for a value.
func (f *form) help() string {
	if len(f.fields) == 0 {
		return ""
	}
	field := f.fields[f.focus]
	var parts []string
	if len(field.def.Options) > 0 {
		// The option under the cursor: the choice of a list, or the
		// check box the cursor is on.
		var d string
		switch field.widget {
		case widgetList:
			d = field.def.Options[field.choice].Description
		case widgetChecks:
			d = field.def.Options[field.cursor].Description
		}
		if d != "" {
			parts = append(parts, d)
		}
	}
	if field.def.Help != "" {
		parts = append(parts, field.def.Help)
	}
	return strings.Join(parts, " ")
}

// keys are the key bindings for the focused field, for the key bar: the
// keys of the field first, then Esc, and the main action last, at the end
// of the line where the eye lands.
func (f *form) keys() []key.Binding {
	var keys []key.Binding
	next := keyBinding("enter", "next")
	if len(f.fields) == 0 {
		next = keyBinding("enter", "continue")
		switch {
		case f.step.ID == confirmStep:
			next = keyBinding("enter", "install")
		case len(f.step.Warnings) > 0:
			next = keyBinding("enter", "proceed anyway")
		}
		if len(f.step.Summary) > 0 {
			keys = append(keys, keyBinding("↑/↓", "scroll"))
		}
	} else {
		if f.focus == len(f.fields)-1 {
			next = keyBinding("enter", "continue")
		}
		switch f.fields[f.focus].widget {
		case widgetRadio, widgetCycle:
			keys = append(keys, keyBinding("←/→", "change"), keyBinding("↑/↓", "field"))
		case widgetList:
			keys = append(keys, keyBinding("↑/↓", "choose"))
		case widgetChecks:
			keys = append(keys, keyBinding("space", "select"), keyBinding("↑/↓", "move"))
		default:
			keys = append(keys, keyBinding("↑/↓", "field"))
		}
	}
	return append(keys, keyBinding("esc", "back"), next)
}

// view renders the step in height lines at most, scrolled so the focused
// field shows.
func (f *form) view(height int) string {
	lines := f.lines()
	start, end := focusLines(lines)
	offset := 0
	if len(lines) > height {
		if len(f.fields) == 0 {
			offset = min(f.scroll, len(lines)-height)
		} else {
			offset = min(max(0, end-height+1), start)
		}
	}
	shown := lines[offset:min(len(lines), offset+height)]
	if offset > 0 {
		shown[0] = styleDim.Render("  ↑ more")
	}
	if offset+height < len(lines) {
		shown[len(shown)-1] = styleDim.Render("  ↓ more")
	}
	return strings.Join(shown, "\n")
}

// focusMark marks the lines of the focused field.
const focusMark = "\x00"

// focusLines returns the first and last lines of the focused field and
// removes their marks.
func focusLines(lines []string) (int, int) {
	start, end := -1, 0
	for i, line := range lines {
		if strings.Contains(line, focusMark) {
			if start < 0 {
				start = i
			}
			end = i
			lines[i] = strings.ReplaceAll(line, focusMark, "")
		}
	}
	return max(start, 0), end
}

// lines renders the whole step. The lines of the focused field carry a
// focusMark.
func (f *form) lines() []string {
	var out []string
	if len(f.step.Warnings) > 0 {
		out = append(out, warningLines(f.step.Warnings, f.width)...)
	}
	if len(f.step.Summary) > 0 {
		out = append(out, summaryLines(f.step.Summary, f.width)...)
	}
	// Fields shown under another field's chosen option.
	nested := map[string][]int{}
	for i, field := range f.fields {
		if f.hasParent(field) {
			nested[field.def.Under] = append(nested[field.def.Under], i)
		}
	}

	for i, field := range f.fields {
		if f.hasParent(field) {
			continue
		}
		if field.def.Section != "" {
			if len(out) > 0 {
				out = append(out, "")
			}
			out = append(out, sectionLine(field.def.Section, f.width), "")
		}
		out = append(out, f.fieldBlock(i, nested[field.def.ID])...)
	}

	wrap := lipgloss.NewStyle().Width(f.width)
	if f.step.Note != "" {
		if len(out) > 0 && out[len(out)-1] != "" {
			out = append(out, "")
		}
		out = append(out, strings.Split(wrap.Render(f.step.Note), "\n")...)
	}
	if len(f.step.Warnings) > 0 && len(f.fields) == 0 {
		out = append(out, "", "Press "+styleBright.Render("Enter")+" to proceed anyway.")
	}
	if msg := f.errors[""]; msg != "" {
		out = append(out, "")
		out = append(out, strings.Split(wrap.Foreground(colorError).Render("! "+msg), "\n")...)
	}
	return out
}

// warningLines renders warnings in a box with the warning color.
func warningLines(warnings []string, width int) []string {
	border := styleWarn
	inner := max(10, width-4)
	out := []string{border.Render("┌" + strings.Repeat("─", width-2) + "┐")}
	for _, w := range warnings {
		for i, l := range strings.Split(lipgloss.NewStyle().Width(inner-2).Render(w), "\n") {
			mark := "  "
			if i == 0 {
				mark = styleWarn.Render("! ")
			}
			out = append(out, border.Render("│")+" "+padRight(mark+styleBright.Render(strings.TrimRight(l, " ")), inner)+" "+border.Render("│"))
		}
	}
	return append(out, border.Render("└"+strings.Repeat("─", width-2)+"┘"), "")
}

// hasParent tells whether the field is shown under another field.
func (f *form) hasParent(field *formField) bool {
	return field.def.Under != "" && slices.ContainsFunc(f.fields, func(p *formField) bool {
		return p.def.ID == field.def.Under && p.widget == widgetList
	})
}

// wrapped wraps text to the width, each line after the prefix.
func wrapped(text string, style lipgloss.Style, prefix string, width int) []string {
	lines := strings.Split(lipgloss.NewStyle().Width(max(10, width)).Render(text), "\n")
	out := make([]string, 0, len(lines))
	for _, l := range lines {
		out = append(out, prefix+style.Render(strings.TrimRight(l, " ")))
	}
	return out
}

// fieldBlock renders a field with its label, the fields under it, its help
// and its error.
func (f *form) fieldBlock(i int, children []int) []string {
	field := f.fields[i]
	focused := i == f.focus
	vw := f.valueWidth()
	indent := strings.Repeat(" ", markerWidth+labelWidth)

	values, after := field.valueLines(focused, vw)
	inner := make([]string, 0, len(children)*2)
	for _, j := range children {
		inner = append(inner, f.nestedBlock(j)...)
	}
	values = slices.Insert(values, after, inner...)

	block := labelLines(field.def.Label, focused, values[0])
	for _, v := range values[1:] {
		block = append(block, indent+v)
	}
	if msg := f.errors[field.def.ID]; msg != "" {
		block = append(block, wrapped("! "+msg, styleError, indent, vw)...)
	}
	if focused {
		for j := range block {
			block[j] += focusMark
		}
	}
	return block
}

// nestedIndent is how far a field under an option is indented.
const nestedIndent = 4

// nestedBlock renders a field shown under another field's option, as
// lines of the value column.
func (f *form) nestedBlock(i int) []string {
	field := f.fields[i]
	focused := i == f.focus
	pad := strings.Repeat(" ", nestedIndent)
	valuePad := pad + strings.Repeat(" ", markerWidth)
	width := f.valueWidth() - len(valuePad)

	label := "  " + field.def.Label
	if focused {
		label = styleBright.Render("▶ " + field.def.Label)
	}
	block := []string{pad + label}
	values, _ := field.valueLines(focused, width)
	for _, v := range values {
		block = append(block, valuePad+v)
	}
	if msg := f.errors[field.def.ID]; msg != "" {
		block = append(block, wrapped("! "+msg, styleError, valuePad, width)...)
	}
	if focused {
		for j := range block {
			block[j] += focusMark
		}
	}
	return block
}

// labelLines renders a label with the first value line. A label too long
// for the label column goes on a line of its own.
func labelLines(label string, focused bool, value string) []string {
	marker, style := "  ", styleLabel
	if focused {
		marker, style = styleBright.Render("▶ "), styleFocus
	}
	if lipgloss.Width(label) < labelWidth {
		return []string{marker + style.Render(label) + value}
	}
	return []string{marker + style.UnsetWidth().Render(label), strings.Repeat(" ", markerWidth+labelWidth) + value}
}

// sectionLine is a heading with a rule to the width.
func sectionLine(title string, width int) string {
	rule := max(0, width-lipgloss.Width(title)-1)
	return styleHeading.Render(title) + " " + styleRule.Render(strings.Repeat("─", rule))
}

// chip renders a chosen option: filled with the selection color when the
// field has the focus, light otherwise.
func chip(text string, focused bool) string {
	if focused {
		return styleSelected.Render(text)
	}
	return styleChip.Render(text)
}

// valueLines renders the value of a field, one or more lines. For a list,
// it also returns the line after the chosen option, where the fields under
// it go.
func (field *formField) valueLines(focused bool, width int) ([]string, int) {
	opts := field.def.Options
	switch field.widget {
	case widgetRadio:
		parts := make([]string, 0, len(opts))
		for i, o := range opts {
			text := " " + o.Text + " "
			if i == field.choice {
				text = chip(text, focused)
			}
			parts = append(parts, text)
		}
		return []string{strings.Join(parts, " ")}, 1
	case widgetCycle:
		text := ""
		if len(opts) > 0 {
			text = opts[field.choice].Text
		}
		if focused {
			return []string{styleBright.Render("← ") + styleSelected.Render(" "+text+" ") + styleBright.Render(" →")}, 1
		}
		// Lined up with the padded options of the other widgets.
		return []string{" " + text}, 1
	case widgetList, widgetChecks:
		if len(opts) == 0 {
			return []string{styleDim.Render("(none)")}, 1
		}
		return field.listLines(focused, width)
	}
	return []string{field.input.View()}, 1
}

// listRows is the most options a list shows at a time.
const listRows = 8

// listLines renders a list or check boxes. A list longer than listRows
// shows a window around the current option when it has the focus, and
// only its chosen (or checked) options when it does not, so long lists
// such as twenty disks keep the page short.
func (field *formField) listLines(focused bool, width int) ([]string, int) {
	opts := field.def.Options
	current := field.choice
	if field.widget == widgetChecks {
		current = field.cursor
	}
	textWidth := 0
	for _, o := range opts {
		textWidth = max(textWidth, lipgloss.Width(o.Text))
	}
	details := alignColumns(opts)

	row := func(i int) string {
		o := opts[i]
		cell := " " + o.Text + strings.Repeat(" ", textWidth-lipgloss.Width(o.Text)) + " "
		var line string
		if field.widget == widgetList {
			line = cell
			if i == field.choice {
				line = chip(cell, focused)
			}
		} else {
			mark := "[ ]"
			if field.checked[o.Value] {
				mark = "[x]"
			}
			line = mark + cell
			if focused && i == field.cursor {
				line = styleSelected.Render(mark + cell)
			}
		}
		if details[i] != "" {
			line += " " + styleDim.Render(details[i])
		}
		return lipgloss.NewStyle().MaxWidth(width).Render(line)
	}

	// The options to show.
	shown := make([]int, 0, len(opts))
	more := func(n int, arrow string) string {
		return styleDim.Render(fmt.Sprintf(" %s %d more", arrow, n))
	}
	var lines []string
	switch {
	case len(opts) <= listRows:
		for i := range opts {
			shown = append(shown, i)
		}
	case focused:
		start := min(max(0, current-listRows/2), len(opts)-listRows)
		for i := start; i < start+listRows; i++ {
			shown = append(shown, i)
		}
		if start > 0 {
			lines = append(lines, more(start, "↑"))
		}
	default:
		for i := range opts {
			if (field.widget == widgetList && i == field.choice) || (field.widget == widgetChecks && field.checked[opts[i].Value]) {
				shown = append(shown, i)
			}
		}
		if len(shown) == 0 {
			lines = append(lines, styleDim.Render(fmt.Sprintf(" (none of %d)", len(opts))))
		}
	}

	after := 0
	for _, i := range shown {
		lines = append(lines, row(i))
		if i == field.choice {
			after = len(lines)
		}
	}
	if focused && len(opts) > listRows {
		if end := shown[len(shown)-1] + 1; end < len(opts) {
			lines = append(lines, more(len(opts)-end, "↓"))
		}
	}
	if field.widget == widgetChecks || after == 0 {
		after = len(lines)
	}
	return lines, after
}

// alignColumns lines up the columns of the options' details, which the
// server separates with two spaces.
func alignColumns(opts []v1.WizardOption) []string {
	cells := make([][]string, len(opts))
	var widths []int
	for i, o := range opts {
		if o.Detail == "" {
			continue
		}
		cells[i] = strings.Split(o.Detail, "  ")
		for c, cell := range cells[i] {
			if c == len(widths) {
				widths = append(widths, 0)
			}
			widths[c] = max(widths[c], lipgloss.Width(cell))
		}
	}
	out := make([]string, len(opts))
	for i, row := range cells {
		for c, cell := range row {
			if c < len(row)-1 {
				cell += strings.Repeat(" ", widths[c]-lipgloss.Width(cell)+2)
			}
			out[i] += cell
		}
	}
	return out
}

// summaryLines renders summary sections, in two columns when the width
// allows.
func summaryLines(sections []v1.SummarySection, width int) []string {
	render := func(secs []v1.SummarySection, w int) []string {
		var out []string
		valueWidth := max(10, w-labelWidth)
		for i, s := range secs {
			if i > 0 {
				out = append(out, "")
			}
			out = append(out, sectionLine(s.Title, w), "")
			for _, item := range s.Items {
				value := lipgloss.NewStyle().Width(valueWidth).Render(item.Value)
				for j, v := range strings.Split(value, "\n") {
					label := ""
					if j == 0 {
						label = item.Label
					}
					out = append(out, styleDim.Width(labelWidth).Render(label)+styleBright.Render(strings.TrimRight(v, " ")))
				}
			}
		}
		return out
	}
	const minColumn = 44
	if width < 2*minColumn+3 || len(sections) < 2 {
		return append(render(sections, width), "")
	}
	// Split the sections where the two columns are closest in length.
	colWidth := (width - 3) / 2
	best, bestDiff := 1, 1<<30
	for i := 1; i < len(sections); i++ {
		d := len(render(sections[:i], colWidth)) - len(render(sections[i:], colWidth))
		if d < 0 {
			d = -d
		}
		if d < bestDiff {
			best, bestDiff = i, d
		}
	}
	left, right := render(sections[:best], colWidth), render(sections[best:], colWidth)
	var out []string
	for i := 0; i < max(len(left), len(right)); i++ {
		l, r := "", ""
		if i < len(left) {
			l = left[i]
		}
		if i < len(right) {
			r = right[i]
		}
		out = append(out, padRight(l, colWidth)+"   "+r)
	}
	return append(out, "")
}

// padRight pads s with spaces to the width, cutting it when it is wider.
func padRight(s string, width int) string {
	s = lipgloss.NewStyle().MaxWidth(width).Render(s)
	return s + strings.Repeat(" ", max(0, width-lipgloss.Width(s)))
}
