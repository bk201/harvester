// The state of the web client and the flow of the installer, as in the
// console client: the server owns the session; the browser shows pages,
// sends values and follows events.

import { reactive } from 'vue'
import { APIError, Client } from './api/client'
import {
  EventInstall,
  EventLease,
  EventLog,
  InstallIdle,
  InstallRunning,
  OperationRunning,
  StepInstall,
  type InstallStatus,
  type Operation,
  type System,
  type Wizard,
  type WizardResult,
  type WizardStep,
} from './api/types.gen'

export type Screen = 'loading' | 'signin' | 'wizard' | 'install' | 'unavailable'

// The page that submitting starts the install from.
export const confirmStep = 'confirm'
const leaseInterval = 20_000
const maxLogLines = 5000

export interface State {
  screen: Screen
  system?: System
  wizard?: Wizard
  stepIndex: number
  // values typed on the current page, by field ID
  values: Record<string, string>
  errors: Record<string, string>
  busy: string
  error: string
  // holder is who this browser is as lease holder; controller is who has
  // control when it is not this browser.
  holder: string
  controller: string
  install?: InstallStatus
  logs: string[]
}

export function newState(): State {
  return { screen: 'loading', stepIndex: 0, values: {}, errors: {}, busy: '', error: '', holder: '', controller: '', logs: [] }
}

export class Store {
  readonly state: State = reactive(newState())
  private leaseTimer?: ReturnType<typeof setInterval>
  private stops: (() => void)[] = []

  constructor(readonly api: Client = new Client()) {}

  get step(): WizardStep | undefined {
    return this.state.wizard?.steps[this.state.stepIndex]
  }

  get readOnly(): boolean {
    return this.state.controller !== ''
  }

  // start reads where the installer is and shows it.
  async start(): Promise<void> {
    const s = this.state
    try {
      s.system = await this.api.system()
    } catch (e) {
      s.screen = e instanceof APIError && e.status === 401 ? 'signin' : 'unavailable'
      return
    }
    this.watchLease()
    if (!this.api.token) {
      // A reload keeps the sign-in but not the lease: ask for it, and
      // stay read-only when another client has it.
      s.holder = s.holder || 'browser'
      try {
        await this.api.renewLease(s.holder)
        this.keepLease()
      } catch (e) {
        if (e instanceof APIError && e.status === 409) {
          s.controller = 'another client'
        }
      }
    }
    s.install = await this.api.install()
    if (s.install.phase !== InstallIdle) {
      this.showInstall()
      return
    }
    await this.loadWizard('')
  }

  async signIn(code: string): Promise<void> {
    this.state.error = ''
    try {
      const lease = await this.api.signIn(code)
      this.state.holder = lease.holder
      this.state.controller = ''
      this.keepLease()
      await this.start()
    } catch (e) {
      this.state.error = message(e)
    }
  }

  // keepLease renews the lease; when another client takes it, the browser
  // becomes read-only.
  private keepLease() {
    clearInterval(this.leaseTimer)
    this.leaseTimer = setInterval(async () => {
      if (this.readOnly) {
        return
      }
      try {
        await this.api.renewLease(this.state.holder)
      } catch (e) {
        if (e instanceof APIError && e.status === 409) {
          this.state.controller = 'another client'
        }
      }
    }, leaseInterval)
  }

  private watchLease() {
    this.stops.push(
      this.api.watch('/v1/session/events', (e) => {
        if (e.type !== EventLease || !e.lease) {
          return
        }
        const holder = e.lease.holder
        this.state.controller = holder && holder !== this.state.holder ? holder : ''
      }),
    )
  }

  async takeControl(): Promise<void> {
    await this.api.takeControl(this.state.holder)
    this.state.controller = ''
    await this.loadWizard(this.step?.id ?? '')
  }

  // loadWizard reads the pages again, which choices change, and shows the
  // page goTo, or the current one.
  async loadWizard(goTo: string): Promise<void> {
    const s = this.state
    s.wizard = await this.api.wizard()
    let index = s.stepIndex
    if (goTo) {
      index = s.wizard.steps.findIndex((step) => step.id === goTo)
    }
    s.stepIndex = Math.min(Math.max(index, 0), Math.max(s.wizard.steps.length - 1, 0))
    this.resetValues()
    s.screen = 'wizard'
  }

  private resetValues() {
    const s = this.state
    s.values = {}
    s.errors = {}
    for (const f of this.step?.fields ?? []) {
      s.values[f.id] = f.value ?? ''
    }
  }

  setValue(id: string, value: string) {
    this.state.values[id] = value
    const field = this.step?.fields?.find((f) => f.id === id)
    if (field?.preview) {
      void this.preview()
    }
  }

  // preview asks the server for the page as it would be with the values,
  // which shows or hides fields, and keeps what was typed.
  private async preview() {
    const step = this.step
    if (!step || !this.state.wizard) {
      return
    }
    const result = await this.api.submitStep(step.id, { ...this.state.values }, true)
    if (result.step && this.step?.id === step.id) {
      const typed = { ...this.state.values }
      this.state.wizard.steps[this.state.stepIndex] = result.step
      this.resetValues()
      for (const f of result.step.fields ?? []) {
        if (f.id in typed) {
          this.state.values[f.id] = typed[f.id]
        }
      }
    }
  }

  async back(): Promise<void> {
    if (this.state.stepIndex > 0) {
      this.state.stepIndex--
      await this.loadWizard(this.step?.id ?? '')
    }
  }

  // submit checks and applies the current page. Pages that change the live
  // system run as an operation; the page is done when it succeeds.
  async submit(): Promise<void> {
    const s = this.state
    const step = this.step
    if (!step || s.busy) {
      return
    }
    s.busy = step.id === confirmStep ? 'Starting the install...' : 'Checking...'
    s.errors = {}
    try {
      let result = await this.api.submitStep(step.id, { ...s.values })
      if (result.operation) {
        s.busy = 'Applying...'
        const op = await this.waitOperation(result.operation)
        if (op.phase !== 'succeeded') {
          s.errors = { '': op.error ?? 'The operation failed' }
          return
        }
        result = (op.result as WizardResult | undefined) ?? {}
      }
      if (result.errors && Object.keys(result.errors).length > 0) {
        s.errors = result.errors
        return
      }
      if (result.next === StepInstall) {
        s.install = { phase: InstallRunning, progress: 0 }
        this.showInstall()
        return
      }
      await this.loadWizard(result.next ?? '')
    } catch (e) {
      s.errors = { '': message(e) }
    } finally {
      s.busy = ''
    }
  }

  private waitOperation(op: Operation): Promise<Operation> {
    return new Promise((resolve) => {
      const stop = this.api.watch(`/v1/operations/${encodeURIComponent(op.id)}/events`, (e) => {
        if (e.operation && e.operation.phase !== OperationRunning) {
          stop()
          resolve(e.operation)
        }
      })
    })
  }

  private showInstall() {
    this.state.screen = 'install'
    this.stops.push(
      this.api.watch('/v1/install/events', (e) => {
        if (e.type === EventLog && e.line !== undefined) {
          const logs = this.state.logs
          logs.push(e.line)
          if (logs.length > maxLogLines) {
            logs.splice(0, logs.length - maxLogLines)
          }
        } else if (e.type === EventInstall && e.install) {
          this.state.install = e.install
        }
      }),
    )
  }

  async cancelReboot(): Promise<void> {
    this.state.install = await this.api.cancelReboot()
  }

  stop() {
    clearInterval(this.leaseTimer)
    this.stops.forEach((stop) => stop())
    this.stops = []
  }
}

export function message(e: unknown): string {
  return e instanceof Error ? e.message : String(e)
}
