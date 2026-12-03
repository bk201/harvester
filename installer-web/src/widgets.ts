// How a field is shown, from the data the server sends; the same rules as
// the console client (pkg/installer/tui/form.go).

import { FieldMultiSelect, FieldPassword, FieldSelect, type WizardField } from './api/types.gen'

export type Widget = 'text' | 'password' | 'radio' | 'list' | 'select' | 'checks'

// widgetFor picks the widget of a field: radio buttons for a few short
// choices, a list for choices with details or descriptions (disks, install
// modes), a drop-down for longer lists, and check boxes for multi-select.
export function widgetFor(field: WizardField): Widget {
  if (field.kind === FieldMultiSelect) {
    return 'checks'
  }
  if (field.kind === FieldSelect) {
    const options = field.options ?? []
    if (options.some((o) => o.detail || o.description)) {
      return 'list'
    }
    const width = options.reduce((n, o) => n + o.text.length + 3, 0)
    return options.length <= 3 && width <= 60 ? 'radio' : 'select'
  }
  return field.kind === FieldPassword ? 'password' : 'text'
}

// detailColumns splits the details of options into aligned columns; the
// server separates columns with two spaces.
export function detailColumns(details: (string | undefined)[]): string[][] {
  const rows = details.map((d) => (d ? d.split('  ') : []))
  const width = Math.max(0, ...rows.map((r) => r.length))
  return rows.map((r) => Array.from({ length: width }, (_, i) => r[i] ?? ''))
}

// splitValues reads a multi-select value.
export function splitValues(value: string | undefined): string[] {
  return (value ?? '').split(',').filter((v) => v !== '')
}
