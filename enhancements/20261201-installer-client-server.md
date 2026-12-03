# Installer client/server split with a Bubble Tea client

## Summary

The Harvester installer is a single Go binary (`harvester-installer`) whose text UI is built on `gocui` and a forked `termbox-go`. The UI callbacks hold the wizard state, call the functions that change the live system (network, DHCP, DNS, NTP, the live `rancher` password), and run the whole install sequence. The post-install console dashboard is built the same way.

This enhancement splits the installer into two processes. A **server** (`harvester-installer serve`) owns the configuration, validation, every change to the live system, the install itself and the dashboard status, and exposes them through a versioned local API. A new **client** (`harvester-installer ui`), written with [Bubble Tea](https://github.com/charmbracelet/bubbletea) v2, only draws screens and forwards input to the server. Both are subcommands of the same Go binary. The automatic (PXE) install path runs in the server and no longer needs a console at all.

### Related Issues

- TBD

## Motivation

- The install logic cannot be tested without a terminal. The full install sequence lives in a goroutine inside a gocui callback (`installPanel.PreShow`), and functions such as `doInstall`, `execute` and `retryRemoteConfig` take a `*gocui.Gui` only to print lines into a panel. None of this is covered by unit tests today.
- Wizard state is spread across package globals (`userInputData`, `mgmtNetwork`, `alreadyInstalled`, `installModeOnly`, `preflightAck`, `diskOptionsCache`, ...) that both UI code and validation code read, so behaviour depends on the order in which panels were shown.
- The automatic install is started by whichever getty happens to be on the first active console (`isFirstConsoleTTY`). It shares its code path with the interactive UI, including UI-only state such as `preflightAck`.
- `gocui` v0.5.0 and the forked `termbox-go` are unmaintained. Layout is computed by hand from the terminal size, and every new field means changing coordinates on several panels.
- There is no way to drive or observe an install from anything other than the local console.

### Goals

- A UI-free Go backend (host operations, validation, install engine, session state, dashboard status) with unit tests.
- A `harvester-installer serve` process that exposes that backend through a versioned HTTP/JSON API over a Unix socket, with streamed install logs and progress.
- A new console client built with Bubble Tea that covers both the install wizard and the post-install dashboard, with the same flows and key bindings as today, and that talks to the server only through the API.
- Automatic installs run entirely in the server; any client that attaches shows progress.
- A web installer: the console can serve the same installer to a browser over HTTPS, for people who reach the machine over the network.
- The gocui UI, the `widgets` package, the `gocui` dependency and the `termbox-go` replace directive are removed.

### Non-goals

- Changing the installed OS layout, `harv-install`, `elemental`, or the Harvester configuration format.
- Changing what the wizard asks for. Screens may look different but collect the same data.
- Graphical (framebuffer or X) installers.

## Proposal

### User Stories

#### Story 1: interactive install

An operator boots the ISO on a server with a VGA console or a serial console. Today they get the gocui wizard. After this change they get a new wizard with the same steps, the same key bindings, and clearer layout and error messages. If the client crashes or is restarted, it reconnects to the server and resumes at the same step, because the state lives in the server.

#### Story 2: automatic (PXE) install

An operator PXE-boots nodes with `harvester.install.automatic=true` and a `config_url`. Today the install runs inside the TUI on the first console only, and preflight warnings abort the install unless `skipchecks` is set. After this change the server starts the install as soon as it is up. Every console shows the same progress, and the result is also available from the API for tooling.

#### Story 3: post-install console

On an installed node, the console shows the management URL, cluster status and node status, and F12 asks for the admin password before dropping to a shell. This behaviour is kept; the status data now comes from the server as structured values instead of pre-coloured strings.

### User Experience In Detail

- Boot, mode selection, the wizard steps and their order, and the confirmation screen are unchanged. The step list is computed by the server for the current mode and role, so every client shows the same flow.
- Keys: Enter or Down moves to the next field, Up to the previous one, Esc goes back a page, Tab opens a drop-down, Space toggles multi-select items, F12 opens the shell prompt on the dashboard.
- Long checks (applying the network, DHCP for the VIP, NTP probes, pinging the management address, fetching SSH keys or the remote config) show a spinner and can no longer freeze the UI.
- During install, the log view can be scrolled back.
- `harvester.installer.disable=true` keeps its current meaning and disables both the server and the client. There is no option to start the old gocui UI.

### API changes

There are no changes to Harvester's Kubernetes API or CRDs. The installer gets a new local API, version `v1`, served on `/run/harvester-installer/api.sock` (owner root, mode 0600). Requests and responses are JSON; streams use Server-Sent Events.

| Area | Endpoints |
|---|---|
| System | `GET /v1/system` (mode, version, already installed, binaries only, automatic, preflight warnings, console), `POST /v1/system/reboot`, `POST /v1/preflight/ack` |
| Session | `POST /v1/session/lease`, `DELETE /v1/session/lease`, `GET /v1/config` (secrets masked), `PATCH /v1/config` (JSON merge patch), `POST /v1/config/validate` |
| Inventory | `GET /v1/disks`, `GET /v1/nics` |
| Operations | `POST /v1/operations/apply-network`, `POST /v1/operations/check-ntp`, `POST /v1/operations/vip-dhcp`, `GET /v1/operations/{id}`, `GET /v1/operations/{id}/events` |
| Install | `POST /v1/install`, `GET /v1/install`, `GET /v1/install/events` (log and status, with the install stages, overall progress and the time of the pending reboot), `POST /v1/install/cancel-reboot` |
| Dashboard | `GET /v1/dashboard`, `GET /v1/dashboard/events`, `POST /v1/console/unlock` |
| Wizard | `GET /v1/wizard` (ordered list of pages for the mode and role), `GET /v1/wizard/steps/{step}`, `POST /v1/wizard/steps/{step}` (check a page and apply it, returning field-keyed errors, the next page, or an operation for pages that change the live system; with `preview`, return the page's fields for the values given without applying them) |

Only one client at a time holds the session lease and may change the session; it renews the 60-second lease with its token and sends the token in the `X-Installer-Lease` header. Other clients can read and follow events. The server describes each wizard step as a list of fields (text, password, select, multi-select) with labels, options and notes, so the client only lays them out; a select marked `preview` asks the server for the step again when it changes, because it shows or hides other fields (for example the static VIP address). `PATCH /v1/config` rejects unknown fields and keeps the current value of secrets sent back masked. Operations change the live system in the background and report through their event stream. Events have increasing IDs; the server keeps the last 50000, so a client that connects late or reconnects with `Last-Event-ID` gets what it missed. The install runs on a copy of the draft config and runs once per server start, as in the console. Without a user interface, `harvester-installer ctl` drives the same API.

## Design

### Implementation Overview

#### Current architecture

```
getty (first console) -> start-installer.sh -> harvester-installer (gocui)
                                                 |- panels + package globals
                                                 |- host side effects (nmcli, DHCP, timedatectl, yip ...)
                                                 `- install sequence -> harv-install -> elemental install
```

#### Proposed architecture

```
getty / serial-getty -> start-installer.sh -> harvester-installer ui (Bubble Tea)
                                                 |  HTTP/1.1 JSON + SSE
                                                 |  /run/harvester-installer/api.sock
systemd: harvester-installer.service -> harvester-installer serve
                                                 |- session  (draft config, wizard rules, lease)
                                                 |- host     (disks, NICs, network, DHCP/VIP, DNS, NTP, password)
                                                 |- engine   (install, configure installed node, automatic install)
                                                 `- dashboard (status collector)
```

#### Go packages

The current `pkg/installer/console` package is split into:

- `pkg/installer/host`: host operations (network apply, NIC listing, DHCP and VIP, disk enumeration, NTP, DNS, SSH key and remote config fetch, live password change, console detection). Commands run through an injectable runner so they can be faked in tests.
- `pkg/installer/validate`: the existing `ConfigValidator` plus the per-field checks that are currently inline in panels, returning errors keyed by field.
- `pkg/installer/engine`: the install sequence now in `installPanel.PreShow`, plus `doInstall`, `configureInstalledNode` and webhooks. Output goes to an `EventSink` (log line, phase change, result) instead of a gocui panel.
- `pkg/installer/session`: mode detection (dashboard, configure installed node, install, automatic), the draft config, and the wizard rules that decide which steps apply. Each wizard step is a type in its own `step_*.go` file that describes its fields, checks and applies its values, and keeps the state it needs between submits. Pages (`page.go`) combine steps: mode (with the role when joining), password, disks (with earlier installs to wipe), network (with the hostname and DNS), cluster (VIP or management address, token, cluster network), addons (when creating a cluster: the built-in addons to enable), services (NTP, proxy, SSH keys and server, remote config), and the summary. A page checks all its steps on a draft that holds the values of the steps before, returns all field errors together, then applies the steps in order and commits them together. `NewWizard` in `wizard.go` defines the pages and `Wizard.Steps()` decides which pages apply, from the draft config and the session state.
- `pkg/installer/dashboard`: management URL, cluster and node status as structured values.
- `pkg/installer/server` and `pkg/installer/api/v1`: the HTTP server, operation registry, event broadcaster and API types. Only the Go standard library is used for the server.
- `pkg/installer/apiclient`: a typed client for the API over the Unix socket, including the SSE reader. Used by the UI and by `harvester-installer ctl`.
- `pkg/installer/tui`: the Bubble Tea client.

`pkg/installer/config`, `util`, `preflight` and `version` are unchanged. The `generate-network-config` subcommand used by the upgrade image is kept.

`config.ConvertToCOS` rewrites the live NetworkManager profiles and changes its input, and `config.GenerateRancherdConfig` restarts networking. The engine calls them once, at install time, on a copy of the session config. No API endpoint calls them for previews.

#### Client

The client is `pkg/installer/tui`, started as `harvester-installer ui`. It uses Bubble Tea v2 (`charm.land/bubbletea/v2`), Lip Gloss v2 for styling and layout, and Bubbles v2 components: text input, spinner, viewport for the install log, progress bar, and key bindings with help for the key bar.

Every screen has a title bar, a box with the list of pages on the left and the content on the right, and a key bar with the keys of the focused field. Below 72 columns the list of pages is left out and the page title shows "n/N". The client chooses a widget for each field from its data: a few short choices on one line as radio buttons, choices with a description or detail (install modes, disks) as a vertical list, longer choice lists as a selector changed with Left and Right, and check boxes with aligned details for NICs. The server sends section headings, help for each field and placeholders; the help of the focused field, and the description of its chosen option, are shown in an area at the bottom of the page, apart from the values. A page taller than the screen scrolls to keep the focused field visible. The summary page shows the choices in sections, in two columns on a wide screen. The install screen shows the stages with a progress bar and the last lines of the output; a key shows the whole log. The dashboard shows the management URL and the cluster and node status in a box, with the name in block letters when the screen has at least 30 lines.

The client imports only `pkg/installer/api/v1` and `pkg/installer/apiclient`, never the host, engine or session packages, so it cannot change the system except through the API. A Go lint rule (`depguard`) enforces this. The API types are shared Go types, so no code generation is needed.

The client keeps no state of its own across restarts: on start it reads the system info, the page list and the config, and attaches to the install event stream if an install is running.

Building the client into the same binary keeps packaging as it is today. It can be moved to its own binary later without changing the API.

#### Web installer

The web client is `installer-web/` at the root of the repository: a Vue 3, Vite and TypeScript project built to static files, which the installer embeds with the `webui` build tag. It shows the same pages from the same page data as the console, with the same widget rules (radio buttons, lists with detail columns, drop-downs, check boxes), a help panel, and Back and Next buttons. Its TypeScript API types are generated from `pkg/installer/api/v1` by a Go test that fails when they are out of date.

The console client stays the default. F9 on the console starts the web installer, which serves HTTPS on port 443 of all addresses of the live system (so it keeps working when the network page changes the address), and shows:

- the URLs, one per address of the live system,
- a sign-in code of eight characters,
- the SHA-256 fingerprint of the self-signed certificate, to compare with the browser's certificate warning.

Security model:

- The web installer is off until someone at the console turns it on, and stops when the console turns it off (`x` on its screen), when the server exits, or when the machine reboots after the install.
- Only the local socket, which only root can open, can start or stop it and read the code; browsers never see the code.
- A browser signs in with the code and gets a session cookie (`HttpOnly`, `Secure`, `SameSite=Strict`). Requests that change the session also need the lease token in a header, which a cross-site form cannot send. Wrong codes are limited to five a minute per client, and ten wrong codes replace the code.
- Responses forbid framing and loading anything from elsewhere (`Content-Security-Policy`, `X-Frame-Options`).

Control: signing in takes the lease, so the browser has control and the console shows who has it instead of the page. Any client can take control back (`t` on the console, "Take control" in the browser); lease events, which never carry the token, tell the other clients at once. When the browser goes away, the console gets control again when its lease renewal succeeds. The console follows an install that the browser starts.

Applying the network can change the address the browser uses: the browser asks first and says where to reconnect (the static address, or the console for a DHCP one); the session survives on the server, and the same code signs in again.

#### Terminal constraints

The installer runs on the Linux virtual console and on serial consoles, both with `TERM=linux` (`start-installer.sh` sets it). The [feasibility spike](#feasibility-spike) on a real Linux console showed these rules for the client's theme and behaviour:

- Use only the 16 ANSI colours. Lip Gloss converts any colour to the detected profile, and `TERM=linux` is detected as 16 colours.
- Use only colours 0-7 as backgrounds. The Linux console shows bright backgrounds (SGR 100-107) as the normal colour, so a colour that converts to bright black becomes black.
- Do not combine Bold with bright foregrounds (colours 8-15). The Linux console implements bright foregrounds as bold, so the "normal intensity" sequence that ends a bold span (SGR 22) turns following bright text into its dark colour; bright black becomes invisible. Use bright colours for emphasis instead of Bold.
- Do not use underline or italic. The Linux console shows them as cyan and green text.
- Use only glyphs in the default console font: single and double box drawing, `░▒▓█▄▀`, arrows, `▶` and `•` work; `╭╮╰╯`, `●`, `✓`, `✗` and `…` do not.
- Clear the screen before exiting. The Linux console has no alternate screen, so the last frame stays visible otherwise.
- Do not rely on F1-F5. The Linux console sends `ESC [[A` to `ESC [[E` for them, which Bubble Tea does not decode. The installer does not use them today.
- Keep kernel messages off the console while the client runs. On serial consoles they are printed over the screen unless the console log level is lowered (`dmesg --console-off`).
- Do not rely on the terminal size on serial consoles. A serial console reports 0x0; Bubble Tea then uses 80x24, and every screen must fit in 80x24.

#### Packaging

- No new build stage. The client is part of `harvester-installer`, built in the existing `build-installer` stage.
- Bubble Tea, Lip Gloss, Bubbles and their dependencies are added to `go.mod` and `vendor/`. This raises `github.com/mattn/go-runewidth` (0.0.16 to 0.0.31), `github.com/rivo/uniseg` (0.4.7 to a 0.4.8 pre-release) and `github.com/dustin/go-humanize` (1.0.1 to 1.1.0), which other dependencies of the module also use.
- A new `harvester-installer.service` unit (in `/usr/lib/systemd/system`, so upgrades replace it) runs the server. It is not enabled: the getty drop-in that `setup-installer.sh` writes on every boot for the installer console wants it. The server therefore runs exactly when the installer console does, and `harvester.installer.disable` and the choice of console work as today, also on installed nodes, where `/etc/systemd` persists.
- `start-installer.sh` waits for the socket, then runs `harvester-installer ui`. The client exits with 0 only after an unlock (F12 and the admin password) or after the reboot that follows an install is cancelled with Ctrl+C; only then does the script start a shell, as today. On any error it exits after a short pause and agetty starts it again; the server, and an install it runs, are not affected.
- `harvester-installer` without a subcommand runs `ui`, so typing `harvester-installer` in a shell still opens the installer or the dashboard.
- The gocui UI is not kept as a fallback. A fallback would have to be chosen on the kernel command line, because the legacy UI must never run next to the server (both would start an automatic install), and keeping it would mean keeping two UIs, `gocui` and the forked `termbox-go` in sync with every new wizard step.
- The console used for the install (passed to `harv-install` as `HARVESTER_TTY` for the installed system's kernel arguments) is detected by the server as it is today, from `/sys/class/tty/console/active`.

#### Licensing

All modules linked into the client are under MIT or BSD-3-Clause licences: Bubble Tea, Bubbles, Lip Gloss, `charmbracelet/colorprofile`, `charmbracelet/harmonica` (used by the progress bar), `charmbracelet/ultraviolet` and `charmbracelet/x/*`, `clipperhouse/*`, `go-colorful`, `go-runewidth`, `muesli/cancelreader`, `rivo/uniseg` and `xo/terminfo` (MIT), and `golang.org/x/sys`, `golang.org/x/sync` and `atotto/clipboard` (BSD-3-Clause). There is no native code and nothing under LGPL. The web client uses Vue (MIT) at run time; its build tools (Vite, TypeScript, Vitest) are not shipped. They are declared in `go.mod`, so the FOSSA workflow scans them like the rest of the module.

#### Phases

1. Extract the UI-free backend from `pkg/installer/console` with no behaviour change; the gocui UI calls the new packages. Small bug fixes found during the analysis land first as separate commits.
2. Add the server, the API client and the `serve` subcommand, plus a small `harvester-installer ctl` command for driving the server without a UI.
3. Build the Bubble Tea client and the `ui` subcommand.
4. Package the server unit in the ISO and switch the default.
5. Remove the gocui UI, the `widgets` package, the `gocui` dependency and the `termbox-go` replace directive.

#### Feasibility spike

A demo shaped like the installer was built with Bubble Tea v2.2.0, Bubbles v2.2.2 and Lip Gloss v2.1.1 on Go 1.26. It has a terminal check page (colours, attributes, glyphs, decoded keys), a select list, a form with text inputs, a drop-down and radio buttons, a disk checklist, masked password inputs with errors, a confirmation with buttons, a simulated install with spinner, progress bar and scrolling log, and a dashboard table. It was tested in three ways:

- under a pseudo-terminal with `TERM=linux`, with a terminal that answers only what the Linux console answers (DA1 and cursor position reports) and with one that answers nothing;
- on the VGA console of a local VM booted from the Harvester v1.9.1 ISO (kernel 6.12, live ISO console font), on a spare virtual terminal, with keys sent and screens captured from the host;
- on the serial console (`ttyS0`) of the same VM.

| Check | Result |
|---|---|
| Build | `CGO_ENABLED=0 go build` for `amd64` and `arm64`; no other toolchain. |
| Binary size | 4.9 MB (amd64) and 4.8 MB (arm64) for the stand-alone demo, stripped. Added to `harvester-installer`, the increase is smaller because the Go runtime and shared packages are already there. |
| Memory | About 16 MB RSS at 80x25 and 128x48 (measured under the pseudo-terminal). |
| Start-up | First frame after 0.02 s. The renderer sends no query that it waits for, so a silent terminal does not delay start-up. |
| Keys | Text input, arrows, Tab, Enter, F12, Ctrl+C and a bare Esc are decoded on the VGA console, on the serial console and under the pseudo-terminal; Space and Backspace were also checked on the VGA console. Esc reaches the program about 55 ms after it is typed (pseudo-terminal). The Linux console's F1-F5 (`ESC [[A` to `ESC [[E`) are not decoded. |
| Colours | `TERM=linux` is detected as the 16-colour profile and every colour is written as a 16-colour SGR; no 256-colour or 24-bit sequences are sent. On the VGA console the base and bright foregrounds, the base backgrounds, the blue selection highlight, bold, reverse and faint display correctly. Bright backgrounds show as the normal colour, underline and italic show as cyan and green text, and bright text after a bold span turns dark (see [Terminal constraints](#terminal-constraints)). |
| Glyphs | Single and double box drawing, `░▒▓█▄▀`, arrows, `▶` and `•` are in the console font. `╭╮╰╯`, `●`, `✓`, `✗` and `…` are not. |
| Sequences | Cursor movement (CUP, HPA, CUU), erase (ED, EL, ECH), insert and delete lines and characters, scroll regions and reverse index, all supported by the Linux console. The renderer also sends the alternate screen, bracketed paste, Kitty keyboard, modifyOtherKeys and synchronized output requests; the Linux console ignores them and leaves no stray characters. |
| Serial console | The serial console reports 0x0; the demo used 80x24 and rendered correctly. The first frame is about 2.2 KB (0.19 s at 115200 baud, 2.3 s at 9600). Later updates only send what changed: about 95 bytes to move a selection and 350-800 bytes to change page. An idle screen with a blinking cursor in a text field sends nothing. |
| Exit | The Linux console has no alternate screen, so the last frame stayed visible after exit until the demo cleared the screen itself. |

Conclusions:

- Bubble Tea works on the Linux console and on serial consoles, provided the client follows the theme rules in [Terminal constraints](#terminal-constraints).
- The client adds a few megabytes to the image, no new toolchain, and only MIT and BSD-3-Clause code.
- The console font was not checked on `tty1` of a freshly booted ISO, and only one serial line speed (QEMU's, which is not throttled) was tested.

### Alternatives considered

**OpenTUI with SolidJS, compiled with Bun.** OpenTUI was the first choice and a spike with `@opentui/solid` 0.9.2 and Bun 1.4.4 showed that it works on `TERM=linux` and on silent serial terminals. It was not chosen because:

- The compiled client is 124 MB per architecture (about 43 MB compressed), against a few megabytes for Bubble Tea, and uses about 54 MB of RSS against 16 MB.
- It always writes 24-bit colours; it has no 16-colour mode, so the theme has to be limited by hand to colours that the Linux console maps well.
- The prebuilt native library statically links FFmpeg with the H.264 and AAC decoders, which raises patent questions, and Bun statically links JavaScriptCore and tinycc under LGPL. Removing FFmpeg needs a source build with Zig.
- It adds a second language, a JavaScript toolchain, a new build stage and type generation from Go to TypeScript to a Go-only repository.

**Keeping gocui.** This avoids new dependencies, but gocui and the forked `termbox-go` are unmaintained, and the manual layout is the main reason UI changes are costly today.

### Test plan

- Unit tests for the new Go packages, including install-engine tests with a fake command runner that check the event sequence and the environment passed to `harv-install`.
- HTTP handler tests with fake host operations, and tests for the event stream.
- Client tests: the Bubble Tea models are driven with key messages against a fake API client, and every screen is checked to fit in 80x24.
- A check that no client view uses Bold with a bright colour, a bright background, underline, italic, or a glyph outside the console font.
- Install tests in local VMs: create, join, install binaries only, configure an installed node, automatic install with a `config_url`, dashboard and F12 to shell, on both the VGA console and a serial console. The existing `install-test.yaml` workflow covers the automatic install path.

### Upgrade strategy

The installer only runs from the ISO, from PXE, and on an installed node's console. A node upgraded to a release with this change gets the new dashboard client on next boot; no data migration is needed because the dashboard reads the same `/oem/harvester.config`. The upgrade image keeps using `harvester-installer generate-network-config`, which is unchanged.

## Note

Open questions:

- Whether the dependency updates that Bubble Tea brings into the module (`go-runewidth`, `uniseg`, `go-humanize`) are acceptable, or should wait for Renovate.
- Whether the client should stay a subcommand of `harvester-installer` or become its own binary.

Possible improvements, not planned for now:

- Make the wizard flow easier to see in the code. `Wizard.Steps()` computes the page list from the draft config and the session state with conditions and an early return for "install binaries only", and each page has its own conditions for its steps, so the full flow for each mode only appears after tracing the code. Options:
  - A table of every step in order, each with its implementation and a named condition for when it applies (for example `joining`, `creating`, `freshNode` for "not installed yet", `configuresNode` for "not install binaries only"). `Steps()` keeps the rows whose condition holds. The table would also replace the map of steps in `NewWizard`. The flow reads top to bottom at the cost of repeating `configuresNode` on most rows. This is the preferred option.
  - One explicit step list per flow (create, join, install binaries only). The most literal, but the optional steps (preflight, wipe disks) and the already-installed variants still need conditions, and a new common step must be added to every list.
  - A test that computes the flow for each mode and state and writes a Mermaid diagram into the documentation, failing when the file is out of date. It explains the code rather than simplifying it, and can be combined with either option above.

Bugs found while analysing the current code, fixed separately:

- `HTTPS_PROXY` is never set by the proxy panel because the variable name has a trailing space.
- A failure to save the elemental config is reported as success.
- A failure in `ToCosInstallEnv` makes `generateEnvAndConfig` return no error and no config.
- `HARVESTER_ADDITIONAL_KERNEL_ARGUMENTS` can be set twice, which drops `multipath=off`.
- The temporary macvlan used for the DHCP VIP is left behind when DHCP fails.
- The cluster token is written to the installer log.
- `setup-installer.sh` quotes the globs it uses to remove getty units, so they never match.
- On a serial console, kernel messages (for example SELinux audit messages) are printed over the installer, because `setterm --msg off` only works on virtual terminals.
- The dashboard logs a failed VIP lookup with the error as the format string, so the log shows `%!(EXTRA string=)` instead of the cause.

Known gaps kept as they are for now:

- Automatic and `config_url` installs skip the CIDR and DNS checks that the wizard does per field.
- `checkIP` accepts IPv4 only, so IPv6 VIP and management addresses are rejected.
- The webhook template's IP fields are empty when the management network uses a VLAN.
