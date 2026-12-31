# Orbithread in the Microsoft Store (MSIX)

Orbithread for Windows ships two ways from the same source:

| | Direct download (GitHub Releases) | Microsoft Store |
|---|---|---|
| File | `Orbithread.exe`, `Orbithread-arm64.exe` | `Orbithread-<ver>-x64.msix`, `-arm64.msix`, `Orbithread-<ver>.msixbundle` |
| Build | `./build.sh windows` | `./build.sh windows-store` (Go build tag `store`) |
| Installs itself | yes: `%LOCALAPPDATA%\Programs\Orbit`, Run key, shortcut, Apps entry, tel:, firewall rule through UAC | no: Windows installs the package; the manifest declares all of that |
| Updates | by hand: run the new `Orbithread.exe` from the release page (Orbithread doesn't update itself) | the Microsoft Store |
| Elevation (UAC) | once, for `netsh` (firewall rule) | never |
| Signed by | optional Authenticode (`ORBIT_SIGN_CERT`) | Microsoft, on publishing (the build is unsigned) |

## Building

```sh
ORBIT_MSIX_IDENTITY=12345Publisher.Orbithread \
ORBIT_MSIX_PUBLISHER='CN=01234567-89AB-CDEF-0123-456789ABCDEF' \
ORBIT_MSIX_PUBLISHER_NAME='Your publisher name' \
VERSION=4.7.0 ./build.sh windows-store
```

- The three identity values come from Partner Center → *your app* → *Product management → Product identity*
  (`Package/Identity/Name`, `Package/Identity/Publisher`, `Package/Properties/PublisherDisplayName`). Without them
  the package gets obvious placeholders (`OrbitDev.Orbit`, `CN=Orbit Development Placeholder`), which the Store
  rejects, and the build says so.
- `VERSION` becomes `a.b.c.0` (the Store reserves the fourth field); a pre-release suffix is dropped.
- Output in `dist/`: one `.msix` per architecture and a `.msixbundle` of both, **unsigned**. Upload the bundle.
- Needs Go, `go-winres` and the Windows SDK's `makeappx.exe` and `makepri.exe`. From WSL the newest
  `C:\Program Files (x86)\Windows Kits\10\bin\<ver>\x64` is used (or set `MAKEAPPX`, `MAKEPRI`), staging in
  `C:\Users\Public\orbit-msix.*` (removed afterwards). On Windows it runs from Git Bash.
- `makeappx pack` validates the manifest against the package schema; a manifest error fails the build.
- The script checks that each `Orbit.exe` it packs is a `-tags store` build (`go version -m`).
- Logos: `packaging/windows/msix/Assets/` is generated from `agent/assets/icon.ico` (16 to 64 px, drawn for their
  pixel grid), `icon.png` and `macicon.png` (all made by `design/gen-logo.py`) by
  `packaging/windows/msix/gen-assets.sh` (ImageMagick) and committed; `makepri` indexes the scale and targetsize
  variants into `resources.pri`.

To try a package before the Store has it, sign it with a test certificate whose subject equals
`ORBIT_MSIX_PUBLISHER`, trust that certificate, and install with `Add-AppxPackage` — on a test machine, not your
daily PC (it also needs the direct-download Orbithread removed first, see *Both builds on one PC*).

## What the package declares

`packaging/windows/msix/AppxManifest.xml.in` declares what `platform.Install` does by hand in the direct download;
Windows adds it on install and removes it on uninstall:

| Direct download (by hand) | Store package (manifest) |
|---|---|
| copy to `%LOCALAPPDATA%\Programs\Orbit`, Start menu shortcut, Apps entry | the package |
| HKCU `Run` value `"Orbit.exe" --background` | `desktop:StartupTask` `OrbitStartup`, `uap10:Parameters="--background"`, enabled; the switch in Orbithread (Settings, tray) uses `Windows.ApplicationModel.StartupTask`; Task Manager → Startup apps also turns it off, and then only the user can turn it on there |
| `tel:`/`callto:` handler in Default apps | `uap:Protocol` `tel` and `callto`, `uap10:Parameters="dial "%1""` |
| AppUserModelID `Orbit` + `CustomActivator` in HKCU | package identity + `desktop:ToastNotificationActivation` and `com:ExeServer` with the same CLSID (`-ToastActivated` starts Orbithread in the tray when it isn't running) |
| `Orbit.exe` on a path you type | `uap3:AppExecutionAlias` `orbit.exe` (`orbit mcp`, `orbit notify`, `orbit send`) |
| firewall rule through UAC + `netsh` | `desktop2:FirewallRules` (see *Firewall*) |
| Explorer "Send to" entries | none (see *Other differences*) |

Capability: `runFullTrust` (restricted) only — Orbithread is a Win32 tray app (WebView2 dashboard, named pipe,
Tailscale CLI, Bluetooth, screen capture); a full-trust app's other capabilities aren't enforced.

## Firewall

### What MSIX can declare

`desktop2:FirewallRules` (namespace `http://schemas.microsoft.com/appx/manifest/desktop/windows10/2`, Windows 10
1703+, needs `runFullTrust`) takes one attribute, `Executable`, and up to 1000 `desktop2:Rule` children. A rule has
exactly these attributes:

| Attribute | Values |
|---|---|
| `Direction` (required) | `in`, `out` |
| `IPProtocol` (required) | `TCP`, `UDP`, `ICMPv4`, `ICMPv6`, `GRE`, … |
| `Profile` (required) | `domain`, `private`, `domainAndPrivate`, `public`, `all` |
| `LocalPortMin`, `LocalPortMax`, `RemotePortMin`, `RemotePortMax` (optional) | 1–65535 |

There is **no remote address, local address, interface, interface type or edge-traversal attribute**. Tested with
`makeappx pack` (Windows SDK 10.0.26100, MakeAppx 10.0.26100.9457) on Orbithread's manifest with one extra attribute on
the 17800 rule — each is rejected by the schema:

```
RemoteAddress="100.64.0.0/10"  → error C00CE015: App manifest validation error: The app manifest must be valid as per schema: Line 115, Column 116, Reason: The attribute 'RemoteAddress' on the element '{http://schemas.microsoft.com/appx/manifest/desktop/windows10/2}Rule' is not defined in the DTD/Schema.
LocalAddress="100.64.0.0/10"   → … The attribute 'LocalAddress' … is not defined in the DTD/Schema.
InterfaceType="remoteAccess"   → … The attribute 'InterfaceType' … is not defined in the DTD/Schema.
InterfaceAlias="Tailscale"     → … The attribute 'InterfaceAlias' … is not defined in the DTD/Schema.
as shipped                     → Package creation succeeded.
```

So a Store package **cannot limit its rule to the Tailscale interface or to tailnet addresses**. The direct
download's rule (`netsh … program=<Orbit.exe> localport=17800 remoteip=100.64.0.0/10,fd7a:115c:a1e0::/48
localip=<same> profile=any`) has no MSIX equivalent; the narrowest a manifest can say is *this exe, this port,
these network profiles*.

### What the Store build does

The manifest declares, for the packaged `Orbit.exe`:

- **TCP 17800 inbound, `private` only** (the API and dashboard; `model.DefaultPort`). Tailscale marks its adapter
  as a private network (its client reports `set-network-category-failed` when it can't); on the development PC
  `Get-NetConnectionProfile` shows `Tailscale  Private`. Public networks (cafés, hotels) never match.
- **TCP and UDP 17801 inbound, `domainAndPrivate`** (the opt-in home network transport and discovery,
  `config.DefaultLANPort`; the direct build uses `private,domain` too, plus `remoteip=localsubnet`, which MSIX
  can't express).

What still keeps everyone but your own devices out — unchanged from the direct build, and the actual boundary:

1. **Orbithread never listens on a wildcard address**: only `127.0.0.1` and this PC's Tailscale addresses
   (`internal/server/listen.go`, re-checked every 30 s). On a home LAN or any other private network there is no
   socket on its addresses, so the wider firewall rule admits nothing there (the stack refuses the connection).
2. **Every tailnet peer is checked with `tailscale whois`**: only devices of the same Tailscale user, then
   paired-device tokens (PROTOCOL 19).
3. The home network port listens only while that feature is on, only on networks you trusted, over TLS with the
   pairing PIN (PROTOCOL 20).

Residual difference: if another program ever listened on 17800 under the packaged exe's identity — impossible
without replacing the signed, read-only package files — or if Tailscale's adapter were set to *Public* (then the
rule doesn't apply and other devices can't connect; Settings → *Run setup again* says so).

Settings → *Run setup again* (firewall row) in the Store build reads the stored rules (no elevation) and reports
*ok* when an active Allow rule for this exe covers TCP 17800 on private networks, *bad* when a Block rule for the
exe exists (Windows leaves one when its "allow access?" prompt is declined; block wins) or the port was changed
from 17800, and *warn* when no rule is found. There is no *Fix* button.

### Options considered

| Option | Verdict |
|---|---|
| **A. Manifest rule (chosen)** | No elevation ever; added and removed with the package; survives Store updates. Cost: no tailnet-address or interface scope (above), port fixed at 17800/17801. |
| B. No manifest rule, in-app UAC + `netsh` as the direct build does | Technically works from a full-trust package (`ShellExecute runas netsh.exe` runs outside the package). But the rule's `program=` path is under `C:\Program Files\WindowsApps\<Name>_<version>_<arch>__<hash>\`, which changes with **every Store update**, so the rule goes stale and the user is asked for admin rights again after each update — or the rule must drop `program=` and allow any process on that port. It also adds the only elevation in an otherwise elevation-free Store app; Store policy 10.2.8 requires consent and supported methods for changing Windows settings, and certification is likely to question an app that asks for admin rights. Not used. |
| C. Both | The worst of both. Not used. |
| D. Optional Store helper adds a port Block rule | Keeps A, and an elevated helper the user installs on purpose adds a *Block* rule for every remote address **outside** the tailnet on TCP 17800 (block wins over the manifest's allow). No `program=`, so it never goes stale. Designed, not built: see [Optional Store helper](#optional-store-helper-designed-not-built). |

## Updates

The Microsoft Store updates the Store package. No Orbithread build updates itself since 4.7: the direct download is
updated by hand from the release page, so the two builds differ only in who installs a new version. Settings →
About says the same in both.

Built with `-tags store` (`agent/internal/channel`), the installer is compiled out: the install offer,
`install`/`uninstall`, the Run key, the copy to Programs, the shortcut and Apps entry, the tel: registry entries,
`Orbit.previous.exe` handling and the firewall UAC prompt (`cmd/orbit/install.go`,
`internal/platform/install_windows.go`, `firewall_direct_windows.go` are `!store`; their `store` counterparts are
stubs).

Tests: `go test -tags store ./...` — `cmd/orbit/store_test.go`.

## Other differences in the packaged app

Packaged desktop apps run with package identity, and Windows redirects some of their writes:

- **AppUserModelID** is the package's (`<family name>!Orbithread`), used for toasts, the Jump List and the windows;
  Orbithread sets no explicit AppID and registers nothing under `HKCU\Software\Classes` when packaged
  (`platform.Packaged`). Writes under HKCU go to a private per-package hive anyway.
- **Jump List** entries start Orbithread through the `orbit.exe` execution alias (the exe under `WindowsApps` changes
  path with every update).
- **Send to entries**: not created. New files under `%APPDATA%` (`…\SendTo`) are redirected into the package's
  private folder, where Explorer never sees them, and MSIX has no "Send to" declaration (only COM
  context-menu handlers). The tray's *Send clipboard to…* still works. The optional Store helper (below) would add
  the entries from outside the package.
- **Data** (`%LOCALAPPDATA%\Orbit`): new files go to the package's private copy and are deleted with the package
  (Windows 10 1903+); an existing file from a direct-download install is read and updated in place.
- **Glass shell** ([SHELL.md](SHELL.md)): Windows can remove the package while the shell hides the taskbar. The x64
  package has `OrbitGuard.exe` for that (`agent/cmd/orbit-guard`). It runs from a copy in the data folder, outside the
  package's identity, and puts the taskbar back when Orbithread is gone. `orbit-shell -check uninstall` checks it with a
  throwaway package on a PC with Developer Mode on.
  It can't show Windows' own notifications: that needs the `userNotificationListener` capability, which the manifest
  doesn't declare. The settings and the shell say so.
- **Settings → Startup** shows *Orbithread* (the StartupTask), not a Run-key entry.

### Both builds on one PC

Don't. Both use port 17800 and the same per-user pipe, so the second one only shows the first. Remove the direct
download first (*Settings → Apps → Orbithread → Uninstall*, or `Orbit.exe uninstall`), then install from the Store. The
direct download's firewall rule `Orbit` is removed by its uninstall; the Store package brings its own.

## Optional Store helper (designed, not built)

The Store build lacks three things the direct download has, all for the same reason: each needs a write outside
the package that a packaged app can't make (or can't make without elevation that goes stale with every update):

| Missing in the Store build | Why | Where |
|---|---|---|
| Admin mode for screen sharing (elevated screen helper, PROTOCOL 48.4) | Needs a SYSTEM scheduled task and a copy of the exe under `%ProgramFiles%`; the helper only talks to the Orbit.exe *path* recorded at setup, and the packaged exe's path changes with every Store update | `platform/screenadmin_other.go` (`store` tag) |
| Explorer's *Send to* entries | `%APPDATA%\Microsoft\Windows\SendTo` writes are redirected into the package | above |
| Firewall rule limited to Tailscale | MSIX rules have no remote-address attribute | [Firewall](#firewall) |

**Approach: one optional, separately downloaded helper the user runs once, elevated.** It is the direct-download
`Orbit.exe` (same signed binary, nothing new to trust) started as `Orbit.exe store-helper install` from a
*Settings → Screen → Admin mode → Get the helper* link in the Store build; `store-helper uninstall` (and the Store
app's own uninstall notice) remove it. Run elevated and unpackaged, it:

1. **Screen helper**: does exactly what `screen-admin install` does today (copy to `%ProgramFiles%\Orbit Screen
   Helper`, the SYSTEM task, the admin password), but records the client as `pkg:<PackageFamilyName>` instead of
   an exe path. The helper's client check (`screenadmin_windows.go`, `client process … image`) then compares
   `GetPackageFamilyName` of the connecting process instead of its image path: the family name is fixed by the
   Store signing identity and survives updates, and only Microsoft-signed packages of that publisher can carry
   it. The admin password stays the real gate, as now. The Store build then needs the *client* half of
   `screenadmin_windows.go` (`StartScreenAdmin`, `DialScreenAdmin`, the pipe-owner check) under the `store` tag,
   with the install half still compiled out.
2. **Send to**: writes `Orbit.lnk` into the real `SendTo` folder, targeting the execution alias
   `%LOCALAPPDATA%\Microsoft\WindowsApps\orbit.exe send` (stable across updates, like the Jump List).
3. **Firewall**: adds one Block rule, `Orbithread (Store) outside Tailscale`: inbound TCP 17800, any program, remote
   addresses `0.0.0.0-100.63.255.255, 100.128.0.0-255.255.255.255, ::-fd7a:115c:a1df:ffff:ffff:ffff:ffff:ffff,
   fd7a:115c:a1e1::-ffff:ffff:ffff:ffff:ffff:ffff:ffff:ffff` (the complement of `100.64.0.0/10` and
   `fd7a:115c:a1e0::/48`; loopback isn't filtered). Block beats the manifest's Allow, so 17800 ends up as narrow
   as the direct build's rule, and with no `program=` the rule never goes stale. 17801 (home network) stays as the
   manifest declares it.

Why it isn't built yet: it touches the security boundary of admin mode (the client check), needs a Store package
to test the family-name check and the Block rule against the manifest rule, and the helper download has to be
signed and published next to the Store listing. None of it changes the Store package itself, so certification
(policy 10.2.8, no elevation inside the Store app) is unaffected: the elevation happens in the separately
downloaded direct build, at the user's request.

## Release signing keys in CI (direct download)

- Authenticode: `ORBIT_SIGN_CERT` (path) or `ORBIT_SIGN_CERT_BASE64` (secret, base64 of the `.pfx`, written to the
  build's temp folder and removed on exit), with `ORBIT_SIGN_PASS`.
- Never commit it; the Store package doesn't use it.

## For the owner: before the first submission

1. **Reserve the name** in Partner Center and set `ORBIT_MSIX_IDENTITY`, `ORBIT_MSIX_PUBLISHER`,
   `ORBIT_MSIX_PUBLISHER_NAME` from *Product identity*.
2. **Restricted capability `runFullTrust`**: Partner Center asks why. Suggested text: *Orbithread is a Win32 desktop
   app (tray icon, WebView2 window, named-pipe CLI for AI agents, Tailscale CLI, Bluetooth and screen capture
   for the user's own devices). It needs full trust to run as a desktop app.*
3. **Store listing**: policy 10.2.4 — disclose at the **beginning of the description** that Orbithread needs
   Tailscale (a separate app and account) to reach your other devices.
   Privacy policy URL: <https://github.com/pyANSH/Orbit/blob/main/PRIVACY.md> ([PRIVACY.md](../PRIVACY.md)).
   Licence terms, names and badges: follow [STORE-LISTINGS.md](STORE-LISTINGS.md).
4. **Certification notes**: Orbithread works only between devices on the tester's own tailnet; without Tailscale it
   starts and shows its setup checks. No account or server of Orbithread's own.
5. Upload `dist/Orbithread-<ver>.msixbundle`. The Store signs it.
6. Test on a spare machine before submitting (not verified yet, see below).

### Not yet verified on an installed package

Built and schema-validated only; nothing was installed on the development PC. Check on a test machine:

- Autostart through the StartupTask and the switch in Orbithread (the WinRT calls were exercised on the development PC
  without package identity: the activation factory and `GetAsync` resolve, failing only with *Element not found*,
  as expected outside a package).
- Toast clicks through the packaged COM activator, with Orbithread running and not running.
- `tel:` and `callto:` in *Default apps* (both may be on Windows' reserved scheme list for packaged apps; if
  Windows ignores them, the Store build simply doesn't offer Orbithread for phone links), and `uap10:Parameters` passing
  `dial "<uri>"` (a lone URI argument is mapped to `dial` anyway).
- The firewall rules' stored form (the check expects `App=<packaged exe>`, `LPort=17800`, `Profile=Private`).
- An uninstall while the glass shell is on, with the signed package under `WindowsApps` (checked with a package
  registered from a folder: Windows ends it and deletes its data the same way).
- `orbit mcp` through the execution alias from an AI agent (stdio through the alias).
