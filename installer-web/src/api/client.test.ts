import { APIError, Client } from './client'

function respond(status: number, body: unknown) {
  return vi.fn().mockResolvedValue(new Response(body === undefined ? '' : JSON.stringify(body), { status }))
}

describe('Client', () => {
  afterEach(() => vi.unstubAllGlobals())

  it('sends the lease token on requests', async () => {
    const fetch = respond(200, { steps: [] })
    vi.stubGlobal('fetch', fetch)
    const c = new Client()
    c.token = 'the-token'
    await c.wizard()
    expect(fetch.mock.calls[0][1].headers['X-Installer-Lease']).toBe('the-token')
  })

  it('turns errors into APIError with the server message', async () => {
    vi.stubGlobal('fetch', respond(401, { error: 'wrong code' }))
    await expect(new Client().signIn('x')).rejects.toEqual(new APIError(401, 'wrong code'))
  })

  it('keeps the lease token after signing in', async () => {
    vi.stubGlobal('fetch', respond(200, { holder: 'browser at 10.0.0.9', token: 't', expiresAt: '' }))
    const c = new Client()
    await c.signIn('K7QM-3PXD')
    expect(c.token).toBe('t')
  })
})
