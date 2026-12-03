# Harvester installer: client and server

The installer is one binary, `harvester-installer`, that runs as two processes:

- `harvester-installer serve`: the **server**. It owns the draft config and the session state, checks input, changes the live system (network, DNS, NTP, the `rancher` password and so on), runs the install and collects the dashboard status. It serves a JSON API on the Unix socket `/run/harvester-installer/api.sock`, which only root can open.
- `harvester-installer ui` (also the default when no subcommand is given): the **client**, a Bubble Tea text UI on the console. It shows what the server describes and sends what the user types. It holds no state that matters: when it is restarted, it asks the server where things stand and carries on.

The design and the reasons for it are in [enhancements/20261201-installer-client-server.md](../../enhancements/20261201-installer-client-server.md).

## Components

```mermaid
flowchart LR
    subgraph console["Console (tty1 or a serial port)"]
        getty["getty@tty1 / serial-getty"] --> start["start-installer.sh"]
        start --> ui["harvester-installer ui<br/>pkg/installer/tui"]
    end

    ui -- "apiclient<br/>HTTP/JSON + SSE<br/>/run/harvester-installer/api.sock" --> server

    subgraph svc["harvester-installer.service"]
        server["harvester-installer serve<br/>pkg/installer/server"]
        server --> session["session<br/>wizard steps, draft config, state"]
        server --> engine["engine<br/>install sequence"]
        server --> dashboard["dashboard<br/>node and cluster status"]
        session --> host["host<br/>disks, NICs, network, NTP, password"]
        session --> validate["validate"]
        engine --> harv["harv-install"]
    end

    ctl["harvester-installer ctl<br/>(developer tool)"] -. same API .-> server
    browser["browser<br/>installer-web"] -. "HTTPS :443, session cookie<br/>(started by F9 on the console)" .-> server
```

| Package | Side | Role |
|---|---|---|
| `api/v1` | shared | The API types: requests, responses and events. The only package the client and server share. |
| `apiclient` | client | Typed HTTP client over the socket, the lease token, and `Watch` for event streams. |
| `tui` | client | Bubble Tea models: renders wizard steps, the install log and the dashboard. Linting stops it from importing server-side packages (`.golangci.yaml`, depguard). |
| `server` | server | HTTP handlers, the lease, operations and the event broker. |
| `session` | server | Which steps apply, what each step shows, how input is checked and applied. |
| `engine` | server | The install: generates the config and env, runs `harv-install`, webhooks, reboot. |
| `host`, `validate`, `dashboard`, `preflight`, `config` | server | Operations on the machine and checks, free of any UI. |

## Code layout

```text
cmd/installer/
├── main.go          CLI root; no subcommand runs `ui`; generate-network-config (used by upgrades)
├── serve.go         `serve`: session.Start → server.New → automatic install? → listen on the socket
├── ui.go            `ui`: tui.Run; exits non-zero unless the user unlocked the console
└── ctl.go           `ctl`: developer tool that drives the API without a UI (status, disks, install, events…)

pkg/installer/
├── api/v1/types.go  THE CONTRACT: System, Lease, WizardStep/Field/Submit/Result, Operation,
│                    InstallStatus, Dashboard, Event. Change here = change for both sides.
│
├── apiclient/       ── client side ─────────────────────────────────────────────
│   └── client.go    one method per endpoint; sends the lease header; Watch() = SSE with resume
├── tui/
│   ├── run.go       starts the Bubble Tea program, releases the lease on exit
│   ├── app.go       Model: screens (wizard / install / dashboard), Update() message handling,
│   │                lease renewal, submit → operation → next step, event handling, View()
│   ├── layout.go    the screen: title bar, list of pages, content box, key bar
│   ├── form.go      generic form: picks a widget per field (radio, list, selector, check
│   │                boxes, text), help, errors, sections, summary; scrolls to the focus
│   ├── install.go   install stages, progress bar, output, full log
│   ├── dashboard.go installed node: logo, management URL, cluster and node status, unlock
│   └── theme.go     16-colour styles that work on the Linux console
│
├── server/          ── server side ─────────────────────────────────────────────
│   ├── server.go    Server struct (cfg, state, lease, install, ops, broker), Deps, routes,
│   │                ListenUnix (socket mode 0600), Run (also polls the dashboard)
│   ├── wizard.go    GET wizard/steps, POST step: preview / errors / sync / async (runStep)
│   ├── operations.go startOperation(): run a func in the background, publish start and end
│   ├── install.go   StartInstall(), finishInstall(), cancel-reboot
│   ├── events.go    broker: numbered events, history, subscribers; SSE writer with keep-alive
│   ├── lease.go     POST/DELETE lease, requireLease middleware
│   ├── config.go    GET/PATCH/validate config (secrets masked)
│   ├── dashboard.go dashboard status and events, unlock
│   └── http.go      Authenticator hook (allows all on the root-only socket), request logging
├── session/
│   ├── session.go   Start(): decide the mode, preflight, boot config; State (non-config choices)
│   ├── wizard.go    Wizard: the step interface, NewWizard (the steps and the pages made of
│   │                them), Steps() (which pages apply), Step/Preview/Submit lookups, Next()
│   ├── page.go      a page: shows several steps as sections, checks them together on a
│   │                draft, applies them in order and commits them together
│   ├── step_*.go    one file per step: its ID, describe(), submit(), and preview() when its
│   │                fields change as the user types (step_network.go, step_sshd.go, …)
│   └── wizard_deps.go  WizardDeps: the host operations the steps use (tests replace them)
├── engine/
│   ├── run.go       Run(): complete and check the config, then install or configure
│   ├── install.go   Install(): env + config files, run harv-install, stream its output
│   ├── progress.go  Progress: install stages and percent from the install output
│   ├── webhooks.go  STARTED / SUCCEEDED / FAILED webhooks
│   └── output.go    Output interface (the server turns each line into a log event)
├── host/            the machine: disks.go (lsblk), network.go (NetworkManager), vip.go (DHCP),
│                    system.go (NTP, DNS, SSH keys, remote config, proxy client), password.go,
│                    hostname.go, tty.go (first console)
├── validate/        whole-config checks, used before installing (also for automatic installs)
├── dashboard/       node info, cluster and node status, admin password check
├── preflight/       hardware checks (BIOS, CPU, memory, virtualization, KVM host, NIC speed)
├── config/          HarvesterConfig type, read/merge, conversion to the OS (cos.go) and
│                    the rancherd/rke2/NetworkManager templates written at install
├── util/            small helpers (kernel cmdline, crypt, IPs, disks)
└── version/         version string linked in at build time
```

Outside `pkg/`, the boot wiring lives in `package/harvester-os/files/`:

| File | Role |
|---|---|
| `system/oem/91_installer.yaml` | Runs `setup-installer.sh` at boot, unless `harvester.installer.disable` is set |
| `usr/bin/setup-installer.sh` | Picks the first console and writes its getty drop-in, which wants the server unit |
| `usr/lib/systemd/system/harvester-installer.service` | Runs `harvester-installer serve`; not enabled, started by the drop-in |
| `usr/bin/start-installer.sh` | Run by agetty: waits for the socket, runs `ui`, then a shell after an unlock |

### Where to start reading

1. `api/v1/types.go`: the vocabulary of everything else.
2. `cmd/installer/serve.go` and `server/server.go` (`New`, `Handler`): what the server holds and serves.
3. `server/wizard.go`, `session/wizard.go` and one `session/step_*.go`: one step from request to commit. `wizard.go` holds the order of the steps; each step file holds everything else about that step.
4. `tui/app.go` (`onSystem`, `onSubmit`, `onOperation`, `afterStep`): the client side of the same flow.
5. `server/install.go` → `engine/run.go` → `engine/install.go`: what happens after "confirm".

### One request through the code

Submitting the network step, which is asynchronous:

| Where | What |
|---|---|
| `tui/form.go` | Enter on the last field; `form.values()` collects `{interfaces, method, ...}` |
| `tui/app.go` `submit()` | `api.SubmitStep(ctx, "network", values, false)` |
| `apiclient/client.go` | `POST /v1/wizard/steps/network`, with `X-Installer-Lease` |
| `server/lease.go` `requireLease` | the token matches the active lease |
| `server/wizard.go` `postWizardStep` | `snapshot()` copies the config and state |
| `session/wizard.go` `Submit` → `step_network.go` `networkStep.submit` | checks the values; returns `Submission{Async: true, Run}` |
| `server/operations.go` `startOperation` | answers `{operation}` at once; `Run` goes to a goroutine |
| `host/network.go` `ApplyNetworks` | applies the management network through NetworkManager |
| `server/wizard.go` `runStep` | applies the `Commit` to the real config under the lock; `Next()` |
| `server/events.go` `publish` | `operation` event with `phase: succeeded, result: {next}` |
| `tui/app.go` `waitOperation` → `onOperation` → `afterStep` | fetches the wizard again and shows the next step |

## Web installer

`installer-web/` is a web client of the same API (Vue 3, Vite, TypeScript), embedded in the binary with the `webui` build tag. F9 on the console starts it (`POST /v1/remote`, local socket only) and shows the URLs, a sign-in code and the certificate fingerprint.

```mermaid
sequenceDiagram
    autonumber
    actor U as User
    participant C as console (tui)
    participant SV as server
    participant B as browser

    U->>C: F9
    C->>SV: POST /v1/remote (Unix socket)
    SV-->>C: URLs, code, fingerprint
    U->>B: open https://10.0.11.41, accept the certificate
    B->>SV: POST /web/login {code}
    SV->>SV: take the lease for "browser at 10.0.0.9"
    SV-->>B: session cookie + lease token
    SV-->>C: lease event: holder "browser at 10.0.0.9"
    C->>C: "controlled from browser at 10.0.0.9 · t take back control"
    B->>SV: GET /v1/wizard, POST /v1/wizard/steps/{page} (cookie + X-Installer-Lease)
    opt t on the console
        C->>SV: POST /v1/session/lease {takeover: true}
        SV-->>B: lease event: the browser is read-only
    end
    B->>SV: POST /v1/wizard/steps/confirm
    C->>SV: GET /v1/install (polls while controlled) → running
    C->>C: shows the install
```

- `server/remote.go`: the HTTPS listener, the code, sign-in, sessions, rate limits, security headers. `RemoteHandler()` serves the web files, `/web/login` and the `/v1` API behind the session; the local `Handler()` adds `/v1/remote`.
- `installer-web/src/store.ts` drives the flow like `tui/app.go`; `src/widgets.ts` has the console's widget rules; `src/api/types.gen.ts` is generated by `pkg/installer/api/v1/typescript_test.go` (`UPDATE_TS=1 go test ./pkg/installer/api/v1`).
- Develop with `npm --prefix installer-web run dev` and `INSTALLER_URL=https://<VM address>`, which proxies the API to a running web installer; test with `npm --prefix installer-web test`.

## The pattern

1. **The server owns the state; the client is a view.** The draft config lives in the server. The client never builds a `HarvesterConfig`; it sends field values by ID.
2. **The server describes the UI as data.** `GET /v1/wizard` returns the ordered pages for the current choices. Each page is a name, a title, a note, summary sections and fields of four kinds (`text`, `password`, `select`, `multiselect`) with labels, help, placeholders, section headings, and options with details and descriptions. The client renders any page the same way and picks the widget for each field from this data, so a new step needs no client or API change.
3. **Commands return quickly; long work becomes an operation.** A step that changes the live system for a while (network, DNS, the VIP over DHCP, the server URL check, NTP, fetching SSH keys) returns an operation ID right away and runs in the background. The step is done when the operation succeeds.
4. **Progress is an event stream.** Operations, the install log, the install phase and the dashboard are published as numbered events over Server-Sent Events. A client that connects late, or reconnects, sends `Last-Event-ID` and gets the events it missed.
5. **One writer, many readers.** Requests that change the session need a lease token. Any number of clients can read and follow the events.

## Start-up

```mermaid
sequenceDiagram
    autonumber
    participant S as setup-installer.sh
    participant G as getty@tty1
    participant SV as harvester-installer serve
    participant SH as start-installer.sh
    participant UI as harvester-installer ui

    S->>G: write a drop-in: Wants/After=harvester-installer.service,<br/>ExecStart=agetty -n -l start-installer.sh
    G->>SV: systemd starts the server first
    SV->>SV: session.Start: mode = install / dashboard,<br/>preflight checks, merge the boot config
    opt harvester.install.automatic=true
        SV->>SV: StartInstall(automatic): runs without any client
    end
    SV->>SV: listen on /run/harvester-installer/api.sock
    G->>SH: agetty runs the script on the console
    SH->>SH: wait up to 60 s for the socket
    SH->>UI: harvester-installer ui --socket ...
    UI->>SV: GET /v1/system, GET /v1/install
    alt mode is dashboard
        UI->>SV: GET /v1/dashboard/events (SSE)
    else an install is running
        UI->>SV: POST /v1/session/lease
        UI->>SV: GET /v1/install/events (SSE)
    else wizard
        UI->>SV: POST /v1/session/lease
        UI->>SV: GET /v1/wizard
    end
    Note over UI,SH: exit 0 only after an unlock or a cancelled reboot,<br/>then the script starts bash -l. On error it exits after 5 s and agetty restarts it.
```

## A wizard step

The client shows the step at `stepIndex` from the list it fetched. Pressing Enter on the last field submits it.

```mermaid
sequenceDiagram
    autonumber
    actor U as User
    participant UI as tui (client)
    participant SV as server
    participant W as session.Wizard
    participant H as host

    UI->>SV: GET /v1/wizard
    SV->>W: Steps(cfg, state), then Step(cfg, state, id) for each
    SV-->>UI: steps [{id, title, note, fields}]
    UI->>U: render the current step

    opt a field has preview: true and the user changes it
        UI->>SV: POST /v1/wizard/steps/{id} {values, preview: true}
        SV->>W: Preview(cfg, state, id, values)
        SV-->>UI: {step}: fields shown or hidden for these values
    end

    U->>UI: Enter on the last field
    UI->>SV: POST /v1/wizard/steps/{id} {values}<br/>X-Installer-Lease: token
    SV->>W: Submit(copy of cfg, state, id, values)
    alt invalid input
        SV-->>UI: {errors: {fieldId: message}}
        UI->>U: show the errors, focus the first bad field
    else quick step (commit only)
        SV->>SV: Run(), commit to cfg/state, Next()
        SV-->>UI: {next: "dns"}
    else long step (Async)
        SV-->>UI: {operation: {id: "wizard-step-3", phase: running}}
        SV->>H: Run() in the background (for example apply the network)
        UI->>SV: GET /v1/operations/wizard-step-3/events (SSE)
        H-->>SV: done
        SV->>SV: commit to cfg/state, Next()
        SV-->>UI: event {operation: {phase: succeeded, result: {next}}}
    end
    UI->>SV: GET /v1/wizard (the list can change with the choices)
    UI->>U: render the next step
```

Notes:

- `Submit` works on a copy of the config. Nothing changes until `Run` succeeds and its `Commit` is applied under the server lock. A failed network apply leaves the draft config as it was.
- The page list is fetched again after every page, because choices change it: install binaries only skips the network and later pages, and the install mode decides which steps the cluster page shows.
- The wizard's `step` in the API is a page. A page is made of steps (`page.go`), each in its own `step_*.go` file; the network page, for example, shows the network, hostname and DNS steps.
- Errors keyed by `""` belong to the step, not a field. A failed operation is shown the same way.

## Install, events and reconnecting

Submitting the `confirm` step starts the install, which also happens with no client at all for an automatic install.

```mermaid
sequenceDiagram
    autonumber
    participant UI1 as client A (tty1)
    participant UI2 as client B (restarted, or ctl)
    participant SV as server
    participant B as event broker
    participant E as engine / harv-install

    UI1->>SV: POST /v1/wizard/steps/confirm
    SV->>E: StartInstall: engine.Run in a goroutine
    SV-->>UI1: {next: "install"}
    UI1->>SV: GET /v1/install/events (SSE)
    loop each output line and phase change
        E->>B: publish {id: n, type: log, line}
        B-->>UI1: data: {"id": n, "type": "log", ...}
    end
    Note over UI1: the client crashes or getty restarts it
    UI2->>SV: GET /v1/system, GET /v1/install → phase: running
    UI2->>SV: GET /v1/install/events
    B-->>UI2: replay of the kept events (up to 50,000), then live ones
    E->>B: publish {type: install, phase: succeeded, rebootAt}
    B-->>UI2: install event
    opt Ctrl+C before the reboot
        UI2->>SV: POST /v1/install/cancel-reboot
        UI2->>UI2: exit 0 → shell
    end
```

- Each event has an increasing ID. `apiclient.Watch` remembers the last one and, when a stream drops, reconnects after a second with `Last-Event-ID`, so no line is lost or shown twice.
- A client that falls more than 1,024 events behind is dropped by the broker and reconnects the same way. A keep-alive comment is sent every 15 seconds.
- The same streams serve operations (`/v1/operations/{id}/events`) and the dashboard (`/v1/dashboard/events`); a filter by event type picks what each one carries.

## The lease

```mermaid
sequenceDiagram
    participant A as client A
    participant SV as server
    participant B as client B

    A->>SV: POST /v1/session/lease {holder}
    SV-->>A: {token, expiresAt: now+60s}
    loop every 20 s
        A->>SV: POST /v1/session/lease {holder, token}
        SV-->>A: renewed
    end
    B->>SV: POST /v1/session/lease {holder}
    SV-->>B: 409: held by "harvester-installer ui" until ...
    Note over B: read only: can show steps and follow events
    B->>SV: POST /v1/wizard/steps/disks (no token)
    SV-->>B: 403: this request needs the session lease
    A->>SV: DELETE /v1/session/lease (on exit)
    Note over B: the next renewal attempt gets the lease
```

Only requests that change the session check the lease (`requireLease` in `server.go`): step submits, config patches, operations, starting the install, cancelling the reboot and rebooting. Reads and event streams don't. The lease expires 60 seconds after the last renewal, so a client that dies without releasing it blocks others for a minute at most.

## Dashboard and unlock

On an installed node (`HARVESTER_DASHBOARD=true` in `/etc/rancher/installer/env`), `session.Start` picks the dashboard mode. The server collects the management URL and the node and cluster status and publishes `dashboard` events; the client only renders them. F12 asks for the admin password, which the client sends to `POST /v1/console/unlock`; the server checks it against `/etc/shadow`. On success the client exits 0 and `start-installer.sh` starts a shell.

## API summary

| Method and path | Lease | What it does |
|---|---|---|
| `GET /v1/system` | | Mode, version, whether the install is automatic, preflight warnings |
| `POST /v1/session/lease`, `DELETE /v1/session/lease` | | Get, renew or release the lease |
| `GET /v1/wizard` | | All steps for the current choices |
| `GET /v1/wizard/steps/{step}` | | One step |
| `POST /v1/wizard/steps/{step}` | yes (not for a preview) | Preview, or check and apply a step |
| `GET /v1/config`, `PATCH /v1/config`, `POST /v1/config/validate` | patch | The draft config, with secrets masked (used by `ctl`) |
| `GET /v1/disks`, `GET /v1/nics` | | Inventory |
| `POST /v1/operations/{kind}` | yes | Apply the network, check NTP, get the VIP over DHCP (used by `ctl`) |
| `GET /v1/operations/{id}`, `.../events` | | Follow an operation |
| `POST /v1/install`, `GET /v1/install`, `GET /v1/install/events` | start | Start, read and follow the install |
| `POST /v1/install/cancel-reboot`, `POST /v1/system/reboot` | yes | Around the reboot after the install |
| `GET /v1/dashboard`, `GET /v1/dashboard/events` | | Dashboard status |
| `POST /v1/console/unlock` | | Check the admin password |

Note: a preview submit currently also goes through `requireLease`, as the route is shared.

## Adding a wizard step

All the work is in `pkg/installer/session`; the API and the client do not change. `step_sshd.go` is a small, complete example.

1. Create `step_foo.go` with the step ID constant (`const StepFoo = "foo"`), a type (`type fooStep struct{}`, or with `w *Wizard` when it needs host operations from `WizardDeps`), and its two methods:
   - `describe(cfg, st)` returns the step: `ID`, `Title`, `Note`, and `Fields` with an `ID`, `Label`, `Kind`, the current `Value` read from the config, `Options` for selects, and optionally `Help` and `Placeholder`. Set `Preview: true` on a select whose value changes what the page shows.
   - `submit(cfg, st, values)` checks the values and returns `fieldError(...)` for bad input. Otherwise it returns `commitOnly(func(cfg, st) {...})` for a step that only changes the config, or a `Submission{Async: true, Run: ...}` when it has to touch the live system first.
   - `preview(draft, values)`, when a later step on the same page depends on this step's values or a field has `Preview: true`: it sets the values in the draft config.
2. Add it to the `parts` map in `NewWizard` (`wizard.go`), and to a page there as a `part` with a `name` for error messages, a `section` heading if it starts a new group, and a `when` condition if it doesn't always apply. For a new page, add the page there and its ID to `Steps()`; `TestEveryStepIsRegistered` fails if a page is missing.
3. If the summary should list the choice, add it to `step_confirm.go`.
4. Test the step in `step_foo_test.go` with the `fakeHost` deps from `wizard_test.go` (`describePart`, `submit`), and the page in `page_test.go` (`submitPage`).

State a step must remember between submits (for example `ntpStep.checked`, the last NTP servers checked) is a field of the step type. The wizard's lock is held while `describe` and `submit` run; code that runs later, in `Run` or the commit, takes `s.w.mu` itself.

To try it on a VM booted from an ISO without rebuilding the ISO, build the installer (`make build-installer`), copy `bin/harvester-installer` to the VM, bind-mount it over `/usr/bin/harvester-installer`, then restart `harvester-installer.service` and `getty@tty1`. For a full install the installer's version must match the ISO's, or the Harvester chart never becomes ready: set the version fields in `scripts/.version_env` to the ISO's (from `/run/initramfs/live/harvester-release.yaml`) before building.
