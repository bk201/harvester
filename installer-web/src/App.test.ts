import { flushPromises, mount } from '@vue/test-utils'
import App from './App.vue'
import { APIError, Client } from './api/client'
import { Store } from './store'
import type { Event, Wizard, WizardResult } from './api/types.gen'

const wizard: Wizard = {
  steps: [
    {
      id: 'mode',
      name: 'Mode',
      title: 'Installation mode',
      fields: [
        {
          id: 'mode',
          label: 'Mode',
          kind: 'select',
          value: 'create',
          preview: true,
          options: [
            { value: 'create', text: 'Create a new Harvester cluster', description: 'A new cluster.' },
            { value: 'join', text: 'Join an existing Harvester cluster', description: 'An existing cluster.' },
          ],
        },
      ],
    },
    {
      id: 'network',
      name: 'Network',
      title: 'Network',
      fields: [
        { id: 'method', label: 'IPv4 method', kind: 'select', value: 'dhcp', options: [{ value: 'dhcp', text: 'DHCP' }, { value: 'static', text: 'Static' }] },
        { id: 'hostname', label: 'Hostname', kind: 'text', section: 'Host', help: 'A lowercase name.' },
      ],
    },
    { id: 'confirm', name: 'Summary', title: 'Summary', note: 'The disks will be formatted.', summary: [{ title: 'Cluster', items: [{ label: 'VIP', value: '10.0.0.100' }] }] },
  ],
}

// FakeClient answers like the installer server.
class FakeClient extends Client {
  signedIn = false
  submitted: { id: string; values: Record<string, string>; preview: boolean }[] = []
  watchers = new Map<string, (e: Event) => void>()
  result: WizardResult = { next: 'network' }

  override async system() {
    if (!this.signedIn) throw new APIError(401, 'sign in')
    return { mode: 'install', version: 'v1.9.0', alreadyInstalled: false, installModeOnly: false, automatic: false, console: 'tty1' }
  }
  override async signIn(code: string) {
    if (code !== 'K7QM-3PXD') throw new APIError(401, 'wrong code')
    this.signedIn = true
    this.token = 't'
    return { holder: 'browser at 10.0.0.9', token: 't', expiresAt: '' }
  }
  override async install() {
    return { phase: 'idle', progress: 0 }
  }
  override async wizard() {
    return structuredClone(wizard)
  }
  override async submitStep(id: string, values: Record<string, string>, preview = false) {
    this.submitted.push({ id, values, preview })
    return preview ? { step: structuredClone(wizard.steps[0]) } : this.result
  }
  override async takeControl(holder: string) {
    return { holder, token: 't2', expiresAt: '' }
  }
  override watch(path: string, onEvent: (e: Event) => void) {
    this.watchers.set(path, onEvent)
    return () => this.watchers.delete(path)
  }
}

async function setup() {
  const api = new FakeClient()
  const store = new Store(api)
  const wrapper = mount(App, { props: { store }, attachTo: document.body })
  await flushPromises()
  return { api, store, wrapper }
}

describe('App', () => {
  afterEach(() => {
    document.body.innerHTML = ''
  })

  it('signs in with the code', async () => {
    const { wrapper } = await setup()
    expect(wrapper.text()).toContain('Enter the code shown on the console')
    await wrapper.find('#code').setValue('WRONG')
    await wrapper.find('form').trigger('submit')
    await flushPromises()
    expect(wrapper.text()).toContain('wrong code')

    await wrapper.find('#code').setValue('K7QM-3PXD')
    await wrapper.find('form').trigger('submit')
    await flushPromises()
    expect(wrapper.text()).toContain('Installation mode')
    expect(wrapper.find('[aria-current="step"]').text()).toContain('Mode')
  })

  it('shows a page, its help and goes to the next page', async () => {
    const { api, store, wrapper } = await setup()
    await store.signIn('K7QM-3PXD')
    await flushPromises()
    expect(wrapper.find('.help').text(), 'the help describes the chosen option').toContain('A new cluster.')

    await wrapper.findAll('input[type="radio"]')[1].setValue(true)
    await flushPromises()
    expect(api.submitted.at(-1), 'a preview field asks for a preview').toMatchObject({ id: 'mode', preview: true })

    await wrapper.find('.actions .primary').trigger('click')
    await flushPromises()
    expect(api.submitted.at(-1)).toMatchObject({ id: 'mode', preview: false, values: { mode: 'join' } })
    expect(wrapper.find('h2').text()).toBe('Network')
    expect(wrapper.find('.section').text()).toBe('Host')
  })

  it('warns before applying the network and confirms the install', async () => {
    const { api, store, wrapper } = await setup()
    await store.signIn('K7QM-3PXD')
    await store.loadWizard('network')
    await flushPromises()
    await wrapper.find('.actions .primary').trigger('click')
    expect(document.body.textContent).toContain('Apply the network?')
    expect(document.body.textContent).toContain('comes from DHCP')
    const before = api.submitted.length
    ;(document.querySelector('.dialog button') as HTMLButtonElement).click()
    await flushPromises()
    expect(api.submitted.length, 'cancel applies nothing').toBe(before)

    await store.loadWizard('confirm')
    await flushPromises()
    expect(wrapper.text()).toContain('10.0.0.100')
    expect(wrapper.find('.actions .primary').text()).toBe('Install')
    await wrapper.find('.actions .primary').trigger('click')
    expect(document.body.textContent).toContain('Install Harvester?')
    expect(document.activeElement?.textContent, 'cancel has the focus').toBe('Cancel')
  })

  it('becomes read-only when the console takes control', async () => {
    const { api, store, wrapper } = await setup()
    await store.signIn('K7QM-3PXD')
    await flushPromises()
    api.watchers.get('/v1/session/events')?.({ id: 5, type: 'lease', lease: { holder: 'harvester-installer ui', expiresAt: '' } })
    await flushPromises()
    expect(wrapper.text()).toContain('Controlled from harvester-installer ui')
    expect(wrapper.find('.actions .primary').attributes('disabled')).toBeDefined()

    await wrapper.find('.banner button').trigger('click')
    await flushPromises()
    expect(wrapper.text()).not.toContain('read-only')
  })

  it('shows the install', async () => {
    const { api, store, wrapper } = await setup()
    await store.signIn('K7QM-3PXD')
    await store.loadWizard('confirm')
    api.result = { next: 'install' }
    await store.submit()
    await flushPromises()
    const events = api.watchers.get('/v1/install/events')!
    events({ id: 1, type: 'log', line: 'Loading images' })
    events({ id: 2, type: 'install', install: { phase: 'running', progress: 40, stages: ['One', 'Two'], stage: 'Two' } })
    await flushPromises()
    expect(wrapper.text()).toContain('Installing Harvester')
    expect(wrapper.text()).toContain('40%')
    expect(wrapper.text(), 'the output is hidden at first').not.toContain('Loading images')
    await wrapper.find('.install button').trigger('click')
    expect(wrapper.text()).toContain('Loading images')
  })
})
