# Installer client/server split with an OpenTUI client

## Summary

The Harvester installer is a single Go binary (`harvester-installer`) whose text UI is built on `gocui` and a forked `termbox-go`. The UI callbacks hold the wizard state, call the functions that change the live system (network, DHCP, DNS, NTP, the live `rancher` password), and run the whole install sequence. The post-install console dashboard is built the same way.

This enhancement splits the installer into two programs. A Go **server** (`harvester-installer serve`) owns the configuration, validation, every change to the live system, the install itself and the dashboard status, and exposes them through a versioned local API. A new **client** (`harvester-installer-ui`), written in TypeScript with [OpenTUI](https://opentui.com/) and SolidJS and compiled with Bun into one binary, only draws screens and forwards input. The automatic (PXE) install path runs in the server and no longer needs a console at all.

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
- A new console client built with OpenTUI and SolidJS that covers both the install wizard and the post-install dashboard, with the same flows and key bindings as today.
- Automatic installs run entirely in the server; any client that attaches shows progress.
- The API is designed so a remote client (TCP, TLS, token) can be added later without changing the endpoints.
- The current gocui UI stays available as a fallback for one release.

### Non-goals

- A remote or web client. Only the local Unix socket is implemented here.
- Changing the installed OS layout, `harv-install`, `elemental`, or the Harvester configuration format.
- Changing what the wizard asks for. Screens may look different but collect the same data.
- Graphical (framebuffer or X) installers.

## Proposal

### User Stories

#### Story 1: interactive install

An operator boots the ISO on a server with a VGA console or a serial console. Today they get the gocui wizard. After this change they get an OpenTUI wizard with the same steps, the same key bindings, and clearer layout and error messages. If the client crashes or is restarted, it reconnects to the server and resumes at the same step, because the state lives in the server.

#### Story 2: automatic (PXE) install

An operator PXE-boots nodes with `harvester.install.automatic=true` and a `config_url`. Today the install runs inside the TUI on the first console only, and preflight warnings abort the install unless `skipchecks` is set. After this change the server starts the install as soon as it is up. Every console shows the same progress, and the result is also available from the API for tooling.

#### Story 3: post-install console

On an installed node, the console shows the management URL, cluster status and node status, and F12 asks for the admin password before dropping to a shell. This behaviour is kept; the status data now comes from the server as structured values instead of pre-coloured strings.

### User Experience In Detail

- Boot, mode selection, the wizard steps and their order, and the confirmation screen are unchanged. The step list is computed by the server for the current mode and role, so every client shows the same flow.
- Keys: Enter or Down moves to the next field, Up to the previous one, Esc goes back a page, Tab opens a drop-down, Space toggles multi-select items, F12 opens the shell prompt on the dashboard.
- Long checks (applying the network, DHCP for the VIP, NTP probes, pinging the management address, fetching SSH keys or the remote config) show a spinner and can no longer freeze the UI.
- During install, the log view can be scrolled back.
- The kernel command line option `harvester.installer.ui=legacy` starts the old gocui UI instead. `harvester.installer.disable=true` keeps its current meaning and disables both the server and the client.

### API changes

There are no changes to Harvester's Kubernetes API or CRDs. The installer gets a new local API, version `v1`, served on `/run/harvester-installer/api.sock` (owner root, mode 0600). Requests and responses are JSON; streams use Server-Sent Events.

| Area | Endpoints |
|---|---|
| System | `GET /v1/system` (mode, version, automatic flag, preflight warnings, console), `POST /v1/system/reboot` |
| Session | `GET /v1/config` (secrets masked), `PATCH /v1/config`, `GET /v1/wizard` (ordered step list), `POST /v1/wizard/steps/{step}` (validate the step and run its side effects), `POST /v1/session/lease` |
| Inventory | `GET /v1/disks`, `GET /v1/nics`, `GET /v1/hostname/suggested` |
| Operations | `GET /v1/operations/{id}`, `GET /v1/operations/{id}/events` |
| Install | `POST /v1/install`, `GET /v1/install`, `GET /v1/install/events`, `POST /v1/install/cancel-reboot` |
| Dashboard | `GET /v1/dashboard`, `GET /v1/dashboard/events`, `POST /v1/console/unlock` |

Step endpoints return either field-keyed validation errors or an operation ID for long-running work. Only one client at a time holds the controller lease and may change the session; other clients are read-only.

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
getty / serial-getty -> start-installer.sh -> harvester-installer-ui (Bun, OpenTUI, Solid)
                                                 |  HTTP/1.1 JSON + SSE
                                                 |  /run/harvester-installer/api.sock
systemd: harvester-installer.service -> harvester-installer serve (Go)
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
- `pkg/installer/session`: mode detection (dashboard, configure installed node, install, automatic), the draft config, and the wizard rules that decide which steps apply.
- `pkg/installer/dashboard`: management URL, cluster and node status as structured values.
- `pkg/installer/server` and `pkg/installer/api/v1`: the HTTP server, operation registry, event broadcaster and API types. Only the Go standard library is used for the server, so no new vendored dependencies are needed.

`pkg/installer/config`, `util`, `preflight` and `version` are unchanged. The `generate-network-config` subcommand used by the upgrade image is kept.

`config.ConvertToCOS` rewrites the live NetworkManager profiles and changes its input, and `config.GenerateRancherdConfig` restarts networking. The engine calls them once, at install time, on a copy of the session config. No API endpoint calls them for previews.

#### Client

The client lives in `ui/installer/` and uses `@opentui/solid`. It is compiled with `bun build --compile` for `linux-x64` and `linux-arm64` (glibc). Bun embeds the OpenTUI native library in the binary, so the OS image needs no JavaScript runtime. API types are generated from the Go types in `pkg/installer/api/v1` with `tygo`, and `make validate-ci` fails if the generated file is out of date.

The client keeps no state of its own across restarts: on start it reads the system info, the step list and the config, and attaches to the install event stream if an install is running.

#### Terminal constraints

The installer runs on the Linux virtual console (`TERM=linux`) and on serial consoles. Both have at most 16 colours, no Kitty keyboard protocol, and serial terminals may not answer capability queries or report size changes. The client uses a theme limited to the 16 ANSI colours and plain box-drawing characters. The results of a feasibility spike are recorded in [Feasibility spike](#feasibility-spike).

#### Packaging

- A new Dockerfile stage builds the client with a pinned Bun version. The `build-iso` stage copies `harvester-installer-ui` next to `harvester-installer` in `/usr/bin` of the OS image.
- A new `harvester-installer.service` unit runs the server. It is enabled from the same initramfs stage that sets up the getty today, under the same `harvester.installer.disable` check.
- `start-installer.sh` waits for the socket, then starts the client. It starts the legacy UI instead when `harvester.installer.ui=legacy` is set or the client fails to start. Exiting to a shell after F12 works as it does today.
- The console used for the install (passed to `harv-install` as `HARVESTER_TTY` for the installed system's kernel arguments) is detected by the server as it is today, from `/sys/class/tty/console/active`.

#### Licensing

The compiled client contains three groups of code. This is an engineering review of what ships, not legal advice; the result needs a review by legal before the client ships in a release.

| Component | Licence | Notes |
|---|---|---|
| Client code (`ui/installer/`) | Apache-2.0 | Same as the rest of the repository. |
| npm packages in the bundle: `@opentui/core` 0.9.2, `@opentui/solid` 0.9.2, `solid-js` 1.9.19, `web-tree-sitter` 0.25.10, `entities` 7.0.1 | MIT, BSD-2-Clause (`entities`) | Taken from the build metafile. Only the target platform's native package is embedded. |
| OpenTUI native library (`@opentui/core-linux-x64`, `-arm64`) | `MIT AND LGPL-2.1-or-later` | Bundles Ghostty, Yoga, Zig runtime, lcms2, stb, zlib (MIT, zlib), Wuffs and LLVM runtime parts (Apache-2.0, with the LLVM exception), libwebp (BSD-3-Clause plus Google's WebM patent grant), and a statically linked FFmpeg 9.0.2 (LGPL-2.1-or-later, GPL and nonfree parts disabled). |
| Bun 1.4.4 runtime | MIT | Statically links JavaScriptCore and WebKit (LGPL-2) and tinycc (LGPL-2.1), plus BoringSSL, ICU, mimalloc, simdutf, highway, lsquic, SQLite and others under permissive licences. |

Findings:

- **FFmpeg brings patent-encumbered codecs (open, must be resolved before a release).** The prebuilt native library contains FFmpeg's H.264 video and AAC audio decoders (MP4 demuxing for OpenTUI's video widget). The installer has no use for video. Shipping H.264 and AAC decoders raises patent licensing questions that distributions usually avoid by leaving these codecs out, and the statically linked FFmpeg adds an LGPL obligation. The MVP uses the prebuilt library as is. Before the client ships in a release, the likely fix is to build `libopentui` from source without the FFmpeg prefix (upstream documents that this produces a library with video disabled) and point the client at it, which needs Zig (0.17.1 for OpenTUI 0.9.x) in the client build stage. This has not been tried yet.
- **LGPL obligations from Bun remain.** JavaScriptCore/WebKit and tinycc are statically linked into every Bun executable. LGPL-2.x requires that recipients can modify the library and relink. Bun publishes its WebKit fork and build instructions, and the client bundle is open source, so this can be met by recording the exact Bun version and WebKit revision and offering the corresponding source, as is done for other LGPL code in the OS image.
- **Notices.** The permissive licences (MIT, BSD, Apache-2.0, ICU, zlib, Google's patent grant) need their notices shipped. The client package installs a third-party notices file, for example under `/usr/share/licenses/harvester-installer-ui/`, generated from the npm packages, the OpenTUI native licence files and Bun's licence list.
- **Scanning.** The FOSSA workflow scans dependency manifests. It needs to cover `ui/installer/` (or the client's dependencies must be declared manually if the Bun lockfile is not supported), and the Bun runtime and the native library's bundled components must be declared manually because they are not visible in any manifest.

#### Phases

1. Extract the UI-free backend from `pkg/installer/console` with no behaviour change; the gocui UI calls the new packages. Small bug fixes found during the analysis land first as separate commits.
2. Add the server and the `serve` subcommand, plus a small `harvester-installer ctl` command for driving the server without a UI.
3. Build the OpenTUI client.
4. Package the client and server in the ISO and switch the default, keeping the legacy UI as a fallback.
5. After one release, remove the gocui UI, the `widgets` package, the `gocui` dependency and the `termbox-go` replace directive.

#### Feasibility spike

A minimal client (bordered box, text input, select list, the eight base colours, box-drawing and arrow glyphs) was built with Bun 1.4.4, `@opentui/core` and `@opentui/solid` 0.9.2 and `solid-js` 1.9.19, using `Bun.build` with the `@opentui/solid/bun-plugin` transform, `compile` and `OPENTUI_LIBC=glibc`. It was run under a pseudo-terminal in an SLES 15 SP6 container (glibc 2.38) with `TERM=linux`, with two terminal behaviours: one that answers only what the Linux console answers (DA1 and cursor position reports), and one that answers nothing, as many serial terminal programs do.

| Check | Result |
|---|---|
| Build | `bun build --compile` works in a container for `linux-x64` and cross-compiles `linux-arm64`. The cross-compile downloads the target Bun runtime at build time. |
| Runtime dependencies | glibc only (`libc`, `libm`, `libpthread`, `libdl`). No JavaScript runtime needed on the host. |
| Binary size | 124 MB per architecture (about 43 MB with xz, 45 MB with zstd -19). Almost all of it is the Bun runtime; the OpenTUI native library is 8.9 MB. |
| Memory | About 54 MB RSS at 80x25 and 128x48. |
| Start-up | First frame after 0.06 s in both cases. A terminal that never answers capability queries does not delay start-up. |
| Keys | Text input, arrows, Tab, F12 (`ESC [24~`), the Linux console's F1 (`ESC [[A`) and a bare Esc are all decoded. Esc reaches the app about 30 ms after it is typed. |
| Colours | No capabilities are detected (`rgb` and `ansi256` are false), but colours are still written as 24-bit SGR (`38;2;r;g;b`); there is no 16-colour output mode. The Linux console maps these to its 8 base colours: a foreground channel counts if it is above half of the brightest channel, and a background channel counts only if it is 128 or more. The default select highlight background (`#334455`) therefore becomes black and the highlighted row disappears. With a theme that uses only pure colours (each channel 0 or at least 128, for example `#0000c0` for the highlight) the output maps correctly. |
| Glyphs | Borders use U+2500 to U+257F, which the default console fonts include. The select list's marker `▶` (U+25B6) may be missing from the console font; it can be turned off with `showSelectionIndicator={false}`. |
| Ignored sequences | The renderer enables mouse modes, the alternate screen, bracketed paste and synchronized output, and sends XTVERSION, DECRQM, Kitty keyboard and OSC colour queries. The Linux console ignores them. |

Conclusions:

- OpenTUI is usable on the Linux console and on silent serial terminals, provided the client uses a theme of pure colours and avoids glyphs outside the console font. The theme is a hard requirement, not a cosmetic one.
- The cost is size: about 43 MB more in the compressed ISO and 124 MB more in the installed image per architecture.
- Still to verify on a real console in a local VM booted from an ISO: the kernel's colour mapping and glyph coverage on `tty1` with the default console font, and behaviour on a serial console (`ttyS0`).

### Test plan

- Unit tests for the new Go packages, including install-engine tests with a fake command runner that check the event sequence and the environment passed to `harv-install`.
- HTTP handler tests with fake host operations, and tests for the event stream.
- Client tests with `bun test` and OpenTUI's test renderer, against a fake server.
- Install tests in local VMs: create, join, install binaries only, configure an installed node, automatic install with a `config_url`, dashboard and F12 to shell, the legacy fallback, on both the VGA console and a serial console. The existing `install-test.yaml` workflow covers the automatic install path.

### Upgrade strategy

The installer only runs from the ISO, from PXE, and on an installed node's console. A node upgraded to a release with this change gets the new dashboard client on next boot; no data migration is needed because the dashboard reads the same `/oem/harvester.config`. The upgrade image keeps using `harvester-installer generate-network-config`, which is unchanged.

## Note

Open questions:

- Which base image to use for the Bun build stage, and how it fits the project's image sourcing rules.
- How much ISO growth is acceptable for the client binary (about 43 MB compressed per architecture, see the spike results).
- Legal review of the licensing findings in [Licensing](#licensing) before a release: the FFmpeg H.264 and AAC decoders in the prebuilt OpenTUI library (the MVP ships the prebuilt library), and the LGPL source offer for Bun's JavaScriptCore.
- How to make the arm64 cross-build work without network access at build time (pre-fetch the Bun runtime for the target).
- Whether the legacy UI fallback should be kept for more than one release.

Bugs found while analysing the current code, fixed separately:

- `HTTPS_PROXY` is never set by the proxy panel because the variable name has a trailing space.
- A failure to save the elemental config is reported as success.
- A failure in `ToCosInstallEnv` makes `generateEnvAndConfig` return no error and no config.
- `HARVESTER_ADDITIONAL_KERNEL_ARGUMENTS` can be set twice, which drops `multipath=off`.
- The temporary macvlan used for the DHCP VIP is left behind when DHCP fails.
- The cluster token is written to the installer log.
- `setup-installer.sh` quotes the globs it uses to remove getty units, so they never match.

Known gaps kept as they are for now:

- Automatic and `config_url` installs skip the CIDR and DNS checks that the wizard does per field.
- `checkIP` accepts IPv4 only, so IPv6 VIP and management addresses are rejected.
- The webhook template's IP fields are empty when the management network uses a VLAN.
