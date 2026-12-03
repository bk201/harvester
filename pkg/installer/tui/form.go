package tui

import (
	"slices"
	"strings"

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

// formField is the input of a wizard field.
type formField struct {
	def     v1.WizardField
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
	width  int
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
		field := &formField{def: def}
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
			field.input.SetValue(value)
			field.input.SetWidth(max(10, width-labelWidth-6))
			if def.Kind == v1.FieldPassword {
				field.input.EchoMode = textinput.EchoPassword
				field.input.EchoCharacter = '*'
			}
		}
		f.fields = append(f.fields, field)
	}
	return f
}

// focusCmd focuses the current field.
func (f *form) focusCmd() tea.Cmd {
	var cmd tea.Cmd
	for i, field := range f.fields {
		if field.def.Kind != v1.FieldText && field.def.Kind != v1.FieldPassword {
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

// update handles a key press.
func (f *form) update(msg tea.KeyPressMsg) (formAction, tea.Cmd) {
	key := msg.String()
	if key == "esc" {
		return formBack, nil
	}
	if len(f.fields) == 0 {
		if key == "enter" {
			return formSubmit, nil
		}
		return formNone, nil
	}
	field := f.fields[f.focus]
	last := f.focus == len(f.fields)-1

	switch field.def.Kind {
	case v1.FieldSelect:
		n := len(field.def.Options)
		switch key {
		case "left", "right", "space":
			if n == 0 {
				return formNone, nil
			}
			if key == "left" {
				field.choice = (field.choice + n - 1) % n
			} else {
				field.choice = (field.choice + 1) % n
			}
			if field.def.Preview {
				return formPreview, nil
			}
			return formNone, nil
		}
	case v1.FieldMultiSelect:
		switch key {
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

	switch key {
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

	if field.def.Kind == v1.FieldText || field.def.Kind == v1.FieldPassword {
		var cmd tea.Cmd
		field.input, cmd = field.input.Update(msg)
		return formNone, cmd
	}
	return formNone, nil
}

// view renders the fields with their errors.
func (f *form) view() string {
	var b strings.Builder
	for _, section := range f.step.Summary {
		b.WriteString(styleTitle.Render(section.Title) + "\n")
		for _, item := range section.Items {
			b.WriteString(styleLabel.Render(item.Label) + item.Value + "\n")
		}
		b.WriteString("\n")
	}
	for i, field := range f.fields {
		focused := i == f.focus
		label := labelFor(field.def.Label, focused)
		switch field.def.Kind {
		case v1.FieldSelect:
			text := ""
			if len(field.def.Options) > 0 {
				text = field.def.Options[field.choice].Text
			}
			value := "< " + text + " >"
			if focused {
				value = styleSelected.Render(value)
			}
			b.WriteString(label + value + "\n")
		case v1.FieldMultiSelect:
			b.WriteString(label + "\n")
			if len(field.def.Options) == 0 {
				b.WriteString(styleLabel.Render("") + styleDim.Render("(none)") + "\n")
			}
			for j, o := range field.def.Options {
				mark := "[ ]"
				if field.checked[o.Value] {
					mark = "[x]"
				}
				line := mark + " " + o.Text
				if focused && j == field.cursor {
					line = styleSelected.Render(line)
				}
				b.WriteString(styleLabel.Render("") + line + "\n")
			}
		default:
			b.WriteString(label + field.input.View() + "\n")
		}
		if msg := f.errors[field.def.ID]; msg != "" {
			b.WriteString(styleLabel.Render("") + styleError.Render(msg) + "\n")
		}
	}
	if f.step.Note != "" {
		b.WriteString("\n" + lipgloss.NewStyle().Width(max(20, f.width-6)).Render(f.step.Note) + "\n")
	}
	if msg := f.errors[""]; msg != "" {
		b.WriteString("\n" + lipgloss.NewStyle().Width(max(20, f.width-6)).Foreground(colorError).Render(msg) + "\n")
	}
	return strings.TrimRight(b.String(), "\n")
}

// labelFor renders a field label in the label column. A label too long for
// the column goes on a line of its own, and the value starts below it.
func labelFor(text string, focused bool) string {
	style := styleLabel
	if focused {
		style = styleFocus
	}
	if lipgloss.Width(text) < labelWidth {
		return style.Render(text)
	}
	return style.UnsetWidth().Render(text) + "\n" + styleLabel.Render("")
}

// hints are the key hints of the focused field.
func (f *form) hints() string {
	if len(f.fields) == 0 {
		return "Enter continue · Esc back"
	}
	switch f.fields[f.focus].def.Kind {
	case v1.FieldSelect:
		return "←/→ choose · ↑/↓ field · Enter next · Esc back"
	case v1.FieldMultiSelect:
		return "Space select · ↑/↓ move · Enter next · Esc back"
	}
	return "↑/↓ field · Enter next · Esc back"
}
