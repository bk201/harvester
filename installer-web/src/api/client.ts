// The installer API for the browser: the same API as the console uses,
// through the web installer, which signs the browser in with a cookie.

import {
  EventDashboard,
  EventInstall,
  EventLease,
  EventLog,
  EventOperation,
  LeaseHeader,
  type Event,
  type InstallStatus,
  type Lease,
  type System,
  type Wizard,
  type WizardResult,
} from './types.gen'

export class APIError extends Error {
  constructor(
    readonly status: number,
    message: string,
  ) {
    super(message)
  }
}

const eventTypes = [EventLog, EventInstall, EventOperation, EventDashboard, EventLease]

export class Client {
  // token is the lease token; requests that change the session send it.
  token = ''

  constructor(private readonly base = '') {}

  async request<T>(method: string, path: string, body?: unknown): Promise<T> {
    const headers: Record<string, string> = {}
    if (body !== undefined) {
      headers['Content-Type'] = 'application/json'
    }
    if (this.token) {
      headers[LeaseHeader] = this.token
    }
    const resp = await fetch(this.base + path, {
      method,
      headers,
      body: body === undefined ? undefined : JSON.stringify(body),
      credentials: 'same-origin',
    })
    const text = await resp.text()
    if (!resp.ok) {
      let message = text || resp.statusText
      try {
        message = (JSON.parse(text) as { error: string }).error
      } catch {
        // not JSON
      }
      throw new APIError(resp.status, message)
    }
    return (text ? JSON.parse(text) : undefined) as T
  }

  async signIn(code: string): Promise<Lease> {
    const lease = await this.request<Lease>('POST', '/web/login', { code })
    this.token = lease.token ?? ''
    return lease
  }

  signOut(): Promise<void> {
    this.token = ''
    return this.request('POST', '/web/logout')
  }

  system(): Promise<System> {
    return this.request('GET', '/v1/system')
  }

  install(): Promise<InstallStatus> {
    return this.request('GET', '/v1/install')
  }

  wizard(): Promise<Wizard> {
    return this.request('GET', '/v1/wizard')
  }

  submitStep(id: string, values: Record<string, string>, preview = false): Promise<WizardResult> {
    return this.request('POST', `/v1/wizard/steps/${encodeURIComponent(id)}`, { values, preview })
  }

  // renewLease keeps the lease, or gets it when nobody holds it; it fails
  // when another client has it.
  async renewLease(holder: string): Promise<Lease> {
    const lease = await this.request<Lease>('POST', '/v1/session/lease', { holder, token: this.token })
    if (lease.token) {
      this.token = lease.token
    }
    return lease
  }

  // takeControl takes the lease from the client that holds it.
  async takeControl(holder: string): Promise<Lease> {
    const lease = await this.request<Lease>('POST', '/v1/session/lease', { holder, takeover: true })
    this.token = lease.token ?? ''
    return lease
  }

  cancelReboot(): Promise<InstallStatus> {
    return this.request('POST', '/v1/install/cancel-reboot')
  }

  // watch follows an event stream; the browser reconnects and resumes
  // after the last event on its own. It returns a function that stops.
  watch(path: string, onEvent: (e: Event) => void): () => void {
    const source = new EventSource(this.base + path)
    const listener = (msg: MessageEvent<string>) => onEvent(JSON.parse(msg.data) as Event)
    for (const type of eventTypes) {
      source.addEventListener(type, listener)
    }
    return () => source.close()
  }
}
