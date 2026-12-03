import { detailColumns, splitValues, widgetFor } from './widgets'
import type { WizardField } from './api/types.gen'

const field = (f: Partial<WizardField>): WizardField => ({ id: 'f', label: 'F', kind: 'select', ...f })

describe('widgetFor', () => {
  it('picks the same widgets as the console', () => {
    expect(widgetFor(field({ options: [{ value: 'dhcp', text: 'DHCP' }, { value: 'static', text: 'Static' }] }))).toBe('radio')
    expect(widgetFor(field({ options: 'abcd'.split('').map((v) => ({ value: v, text: v })) }))).toBe('select')
    expect(widgetFor(field({ options: [{ value: 'vda', text: 'vda', detail: '500G' }] }))).toBe('list')
    expect(widgetFor(field({ options: [{ value: 'create', text: 'Create', description: 'A new cluster' }] }))).toBe('list')
    expect(widgetFor(field({ kind: 'multiselect' }))).toBe('checks')
    expect(widgetFor(field({ kind: 'password' }))).toBe('password')
    expect(widgetFor(field({ kind: 'text' }))).toBe('text')
  })
})

describe('detailColumns', () => {
  it('lines up columns', () => {
    expect(detailColumns(['1.8T  NVMe  Samsung', '500G', undefined])).toEqual([
      ['1.8T', 'NVMe', 'Samsung'],
      ['500G', '', ''],
      ['', '', ''],
    ])
  })
})

describe('splitValues', () => {
  it('reads multi-select values', () => {
    expect(splitValues('eth0,eth1')).toEqual(['eth0', 'eth1'])
    expect(splitValues('')).toEqual([])
    expect(splitValues(undefined)).toEqual([])
  })
})
