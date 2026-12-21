# Spike: Tailscale optional ("Home network only")

Status: design spike, 2026-12-03. No product code. Branch `night/lan-mode`.

Question: can Orbithread work without Tailscale, with the same security, so that "install Tailscale on every device"
stops being the first thing a new user has to do?

Short answer: **mostly yes, and half of it is already built.** Phone ↔ PC over the home network already exists:
TLS 1.3 with the PC's key pinned through the QR code, device tokens, trusted networks only, a firewall rule
limited to the local subnet, and `lanAuto` turning it on when a PC has no Tailscale. What is missing:

1. **A first-run path that doesn't start with Tailscale.** Setup, onboarding and the docs treat Tailscale as
   required.
2. **PC ↔ PC without Tailscale.** Discovery, pairing, tokens and relaying between PCs all depend on Tailscale
   WhoIs.
3. **A network identity on macOS and Linux that can be trusted.** Today it is the interface name (`en0`), which
   trusts every Wi-Fi network the laptop joins. This is a bug in what already ships, not only a gap for the new
   mode.
4. **Reaching the phone away from home.** Without Tailscale the phone can't reach the PC once it leaves the home
   network, so an agent's `reach_me` / `call_me` can't ring it. Fixing that needs a relay. It is a later phase.

The smallest first phase (section 7) ships 1 and 3 and makes Orbithread usable with no Tailscale for one PC and its
phones on one home network. It needs no new protocol and no new cryptography.

---

## 1. What exists today

### 1.1 The Tailscale transport (the main listener, port 17800)

| Piece | Where | What it assumes |
|---|---|---|
| Listener binding | `agent/internal/server/server.go` `Start` (l. 500); `listen.go` `follow`, `localTailnetAddrs`, `tailscaleIPs` (l. 216–334) | Binds 127.0.0.1 and **this PC's Tailscale addresses only**. It re-binds when they change. With no Tailscale address only loopback is served. |
| Local address check | `server.go` `localAddrOK` (l. 616) | The connection must have arrived on loopback or a bound Tailscale address. |
| Source filter + WhoIs gate | `server.go` `Handler` (l. 420–458) | A non-loopback source must be in `100.64.0.0/10` / `fd7a:115c:a1e0::/48` (`IsTailscale`, l. 602). Then `gate.Check` runs. Anything else gets 403 before routing. |
| Identity rule | `agent/internal/auth/whois.go` `Gate`, `Check`, `Accept` (l. 41–213) | `tailscale whois --json <ip>`, cached for 10 min. The node must have the same login/UserID as this PC's Tailscale user, no tags (unless `trustTags`), and must not be shared in. |
| Token binding | `server/gate.go` `authenticate` (l. 108–175) | The bearer token's device record must carry `nodeId` = the WhoIs StableID of the source. A record without a node (paired over the home network) is pinned on its first Tailscale request (l. 155). |
| CLI | `agent/internal/tailscale/tailscale.go` `Query` (l. 136), `QueryWhoIs` (l. 191); `ping.go` `Ping`, `Login` | Discovery, WhoIs, the setup connection test (`tailscale ping`), `tailscale login`. |
| PC discovery | `agent/internal/registry/registry.go` `discover` (l. 571), `sameOwner` (l. 633), `SetAgentAuth` (l. 650) | Every 30 s `tailscale status --json`. Online peers that pass the WhoIs gate get `GET /api/ping`. An agent that "left the tailnet" is dropped. |
| PC → PC token | `server/pair.go` `agentToken` (l. 416) | An outgoing token is sent only if WhoIs says the host is still the node the agent was paired on. |
| PC ↔ PC pairing | `pair.go` `postPairAgent` (l. 646, refuses non-Tailscale hosts at l. 669); `postPair` refuses PCs over the home network (l. 234); `gate.go` l. 144 refuses PC tokens on any transport other than Tailscale | PCs pair and talk only over Tailscale (PROTOCOL 20, "PC ↔ PC traffic … stays Tailscale-only"). |
| "Send to my phone" (removed in 5.0.0) | `server/pair_tailnet.go`; Android `phonelink/PairOfferListener.kt` (listens on the phone's Tailscale IPv4 only) | Pair offers go to the phones in `tailscale status`, over plain HTTP inside WireGuard. |
| Firewall (installer) | `platform/platform.go` l. 160: rule **Orbithread**, TCP 17800, `remoteip=100.64.0.0/10,fd7a:115c:a1e0::/48`, `profile=any` | The rule lets in only tailnet addresses. Linux: the `.deb` adds `ufw allow in on tailscale0` (`platform/firewall_linux.go`). |
| Setup / onboarding | PROTOCOL 37; `docs/ONBOARDING.md` 1–4 | Slide 2 is "Tailscale", with four rows that show red without it. The connection test uses `tailscale ping` (`via:"lan"` is "not produced yet"). Android onboarding has a Tailscale step (`ui/Onboarding.kt`). |
| iPhone | `ios/Orbit/API.swift` l. 113/126, `PairView.swift` l. 22 | Manual pairing with a typed `100.x` address. Plain HTTP over Tailscale only. |
| Phone requests | PROTOCOL 19.3; Android `sync/Collectors.kt`, `link/Links.kt` | Anything sent to a tailnet address is bound to the phone's Tailscale VPN network. |

In plain words, Tailscale gives Orbithread three things today:

- **Encryption.** WireGuard, so the main API is plain HTTP.
- **Proof of whose device it is.** WhoIs ownership: only devices on the user's own Tailscale login get in, before
  any token is checked.
- **A second factor for every token.** A stolen token is useless from any node other than the one it was paired on.

### 1.2 The home network transport (port 17801): already Tailscale-free

PROTOCOL 20.1 / 20.1a / 20.3, `agent/internal/server/transport.go`, Android `shared/.../Connect.kt`.

- **Encryption.** TLS 1.3 only. The server key is ECDSA P-256, self-signed, 20 years, stored with DPAPI /
  Keychain / Secret Service (`tlsCert`, l. 870). The **pin** is the SHA-256 of the certificate DER (`CertPin`,
  l. 863). Clients compare the pin and never a hostname or a CA (Android `Pin.TrustManager`, `Connect.kt` l. 149).
  There are no client certificates today (`TLSConfig`, `transport.go` l. 309).
- **Binding.** The listener runs on each private address of the adapters on a trusted network: RFC1918 or
  `fc00::/7`, never a wildcard, never Tailscale or loopback (`syncLAN`, l. 215). The remote address must be private
  (`lanSource`, l. 77) or the connection is closed before the handshake. Limits: 64 connections, 6 per source;
  unauthenticated connections are closed after 15 s.
- **Trusted networks.** On Windows a network is named per adapter: Wi-Fi by its SSID, Ethernet by its Windows
  network-profile name. "Unidentified network" and gateway-less networks are never trusted. "Trust this network"
  is one click in Settings → Connections.
- **Firewall.** `platform/lan_windows.go` `EnsureLANFirewall` (l. 102) adds rule **Orbit LAN**, TCP+UDP 17801,
  `remoteip=localsubnet`, `profile=private,domain` (never Public). It costs one UAC prompt, and `lanAuto` never
  raises that prompt unasked (V3-API 5). macOS and Linux add no rule (`lan_other.go` l. 39).
- **Discovery.** A UDP broadcast `{"orbit":"discover"}` is answered with `{"id","port","pin"}`. Clients use an answer
  only for an agent id they are paired with **and** whose pin matches (`LanDiscovery.accept`, `Connect.kt` l. 247).
- **Pairing.** QR v3 `orbit://pair?v=3&…&host=&lan=<ip>&lport=17801&pin=<pin>&code=…`. With `host` empty the
  phone pairs with `POST https://<lan>:17801/api/pair`, checking the pin from the QR. `POST /api/pair/code` works
  without Tailscale whenever the home network is on (`pair.go` l. 86).
- **Auth.** The bearer device token, as on Tailscale but **without the node check** (`gate.go` l. 133–150). Failures
  are rate-limited per source IP.
- **`lanAuto`** (default on): a PC with no Tailscale address turns the home network transport on by itself
  (`lanOn`, `transport.go` l. 372). It still serves only on a trusted network, and with no trusted network nothing
  happens.
- **Phone order** (20.4): Tailscale → home network → Bluetooth.
- **Bluetooth** (20.2) is also Tailscale-free: RFCOMM, bonded and encrypted links only, the same tokens.

What the home network transport does **not** have: PC ↔ PC traffic, and any second factor bound to the token.

### 1.3 Two problems in what already ships

1. **macOS / Linux trusted networks are interface names.** `platform/lan_other.go` `LANNets` (l. 14) names each
   network after its interface ("development builds: there is no Wi-Fi or network profile name to go by"). Yet
   MAC-FEATURES lists the home network as ✅ and LINUX.md documents it. On a MacBook "Trust this network" stores
   `en0`, so the TLS listener and discovery come up on **every** Wi-Fi the laptop joins, café Wi-Fi included. Linux
   also adds no firewall rule. The pinned TLS and tokens still protect the API, but the pairing endpoint and
   discovery are then exposed on hostile networks. Discovery answers with the stable agent id and pin, which lets
   anyone track the laptop from network to network. **Fix this first, in any plan.**
2. **An unauthenticated `GET /api/ping` over the home network returns the PC's name, OS and exact version**
   (`api.go` l. 27–46). On Tailscale only the user's own nodes can ask; on a LAN every device on the network can.
   Over the home network and Bluetooth, an unauthenticated ping should return only `app`, `proto` and `id`.

---

## 2. Design principle: no "security mode", only transports

Every transport already has its own guarantees and its own way to authenticate (WhoIs node, pinned TLS, bonded
Bluetooth). Paired devices, tokens and permissions are shared across transports, and none of them weakens another.
So "Local mode" is **not** a new security mode. It decides:

- which transports first-run sets up and checks, and
- which second factor a token is bound to when there is no Tailscale node.

A config field records the choice and is used only for UX:

```json
"network": "tailscale" | "home"
```

A config without it means `"tailscale"`: existing installs behave exactly as today. `"home"` changes four things:

- setup shows the Tailscale rows as "Not used" instead of red;
- the home network transport is required, not optional;
- the agent skips the Tailscale CLI (no `status` every 30 s, no failed-discovery log lines);
- the dashboard stops calling Tailscale "Recommended" and says what is lost instead (section 5).

Installing Tailscale later just adds the transport. Phones already try it first, and records pin their node on the
first Tailscale request (`gate.go` l. 155).

---

## 3. Proposed Local mode, piece by piece

### 3.1 Discovery

| Who finds whom | Today | Proposal |
|---|---|---|
| Phone → paired PC | UDP broadcast, filtered by paired id + pin | Keep it. It works, and a spoofed answer can at worst point to an address whose TLS pin then fails. |
| PC → PC | `tailscale status` | Phase 2: the same UDP `discover` from each PC's trusted adapters, plus mDNS (below). |
| New device → unpaired PC (pairing) | QR carries the LAN IPs | Keep the QR. Typed-code pairing finds the PC by mDNS or broadcast. |
| iPhone → PC | none (Tailscale only) | **mDNS / DNS-SD is required.** On iOS, sending UDP broadcasts needs Apple's multicast networking entitlement (`com.apple.developer.networking.multicast`, granted on request). Bonjour browsing needs only `NSLocalNetworkUsageDescription` + `NSBonjourServices`. |

Proposed mDNS record (PC advertises only while its home network listener runs, i.e. only on trusted networks):

```
_orbit-pc._tcp.local.   instance = random 8-char label, rotated each time the listener starts
TXT  v=1  h=<first 16 chars of base64url(HMAC-SHA256(pin, "orbit-mdns"))>
SRV  port 17801
```

- No PC name, OS or agent id in the record. A paired client knows the pin and computes `h` to recognise its PC.
  Strangers on the LAN learn only "something runs Orbithread here", which is less than `/api/ping` tells them today.
- Android already does NSD for the phone ↔ phone link (`phonelink/PhoneLink.kt` l. 168, type `_orbit._tcp`). Use a
  separate type, `_orbit-pc._tcp`, so phones and PCs don't resolve each other by mistake.
- Go: a small responder on each trusted adapter. A dependency such as `github.com/grandcat/zeroconf` or a minimal
  hand-written responder (one record, about 300 lines plus tests). It must not answer on untrusted adapters, the
  same rule as the UDP discovery socket (`discoveryAddrs`, `transport.go` l. 391).
- Windows has its own mDNS responder on UDP 5353. Sharing the port needs `SO_REUSEADDR`, and the firewall rule
  "Orbit LAN" has to cover UDP 5353 inbound for the local subnet only. This is a TRANSPARENCY.md change. An
  alternative is DNS-SD through the OS (Windows `DnsServiceRegister`, macOS `dns_sd`, Linux Avahi D-Bus): no port
  sharing, but three platform implementations. **Recommendation: the OS APIs on macOS (required there anyway) and
  Windows, Avahi on Linux when present, else no mDNS (broadcast still works for Android).**

### 3.2 Transport security and identity

Today, on the home network: **the server is authenticated by its pin** (from the QR) and **the client by its bearer
token**. Compared with the rivals the brief named:

| | Server auth | Client auth | Key exchange at pairing |
|---|---|---|---|
| Orbithread home network (today) | pinned self-signed cert (P-256) | 256-bit bearer token (stored hashed) | QR carries the pin, a one-time code authorises the client |
| Orbithread over Tailscale | WireGuard + WhoIs owner | token + WhoIs node | WhoIs |
| KDE Connect | TLS, self-signed, trust on first use + the user compares keys | mutual TLS | trust on first use |
| NectarLink (per its description) | QUIC / TLS 1.3, Ed25519 device keys | mutual | at pairing |

Orbithread's QR pin is already stronger than trust on first use: the attacker would have to swap the QR on the PC's own
screen. **What mutual TLS would add is a second factor for the token, the job the WhoIs node does on Tailscale.**

- A token copied off a phone (backup, root, malware with access to app data) is useless without the private key, if
  that key is non-exportable (Android Keystore / StrongBox, Secure Enclave).
- For PC ↔ PC it replaces the WhoIs node binding that `agentToken` and `authenticate` rely on today.
- In TLS 1.3 the client certificate is sent encrypted, so it doesn't identify the device to eavesdroppers on the LAN.

Proposal:

1. **Client certificates become optional on the home network listener**: `ClientAuth: tls.RequestClientCert`, no CA
   check. The handler compares the SHA-256 of `r.TLS.PeerCertificates[0].Raw` with the device record.
2. A **new record field `cpin`** (client certificate pin) sits next to `nodeId`. Rule in `authenticate`, mirroring
   the node rule:
   - record has `cpin`: the token counts only on a TLS connection whose client certificate matches it (home network
     only; Tailscale keeps the `nodeId` rule);
   - record has no `cpin` (every pairing so far): the token alone counts, as today, so **existing pairings keep
     working**;
   - `cpin` is set **only** at pairing (`POST /api/pair` over a connection that presented a certificate) or by an
     authenticated Tailscale request of that device. It is never learnt from a home network request alone, where a
     stolen token could pin an attacker's key.
3. **PCs**: reuse each PC's existing `tls.crt` as its client certificate. PC tokens are then accepted on the home
   network **only with a matching `cpin`**. This lifts the refusals at `gate.go` l. 144 and `pair.go` l. 234 for PCs
   with a pinned certificate.
4. **Keys**: stay on ECDSA P-256, which the PCs already use and which Android Keystore/StrongBox and the Secure
   Enclave support in hardware. Ed25519, which NectarLink uses, has no hardware key store on most phones. QUIC isn't
   needed: HTTP/1.1 over TLS already carries screen streams on the LAN (20.5–20.7).

### 3.3 Pairing without Tailscale

| Pair | Channel | How MITM is ruled out |
|---|---|---|
| Phone ↔ PC by QR (exists) | `POST https://<lan>:17801/api/pair`, pin from QR | The pin comes from the PC's screen. Phase 3 adds `cpin`: the phone presents its Keystore certificate during this POST. |
| Phone ↔ PC by typed code (Android manual entry) | Over the LAN the phone has no pin, so this would be trust on first use | **Don't offer it in Local mode**; QR only. Alternatively the PC shows a 6-digit check number (next row). |
| PC ↔ PC (phase 2) | PC B lists PCs found by mDNS/broadcast, the user types A's code on B | **A typed code alone isn't enough over a LAN.** B can't check A's pin, so a MITM could relay the handshake. A code-based MAC doesn't help either: an observer could brute-force the 40-bit code offline from the MAC. Use **numeric comparison** as Bluetooth does. Over mutual TLS, B commits to a nonce, then both sides show `SAS = 6 digits of SHA-256("orbit-pair-sas" ‖ pinA ‖ pinB ‖ nA ‖ nB)` and the user confirms "Does DESK show **482 913**?". A MITM holds two different TLS sessions and gets two different numbers (≥ 1 − 10⁻⁶). The code still decides *who* may pair (rate limits as 19.2). Alternative: a PAKE (CPace) bound to the TLS exporter. It is a better fit for crypto purists, but it needs a new dependency, and the user still has to cross-check. |
| "Send to my phone" (removed in 5.0.0) | Tailscale only | Hidden in Local mode: the phone would have to listen on the LAN unauthenticated. QR replaces it. |
| iPhone | none | Phase 3: QR scan (the app needs a camera view), pinned TLS through `URLSessionDelegate` server-trust evaluation against the pin. |

A pairing code is 8 characters of Crockford base32, about 40 bits: single use, 5 minutes, 5 wrong tries per source,
20 in total. Online guessing within those limits stays negligible on a LAN.

### 3.4 Listener binding

Already right (1.2). Two additions:

- **Windows network profile.** The "Orbit LAN" rule applies on Private/Domain networks only. Windows 11 marks a newly
  joined network **Public** by default, and then the rule silently doesn't apply. Add a setup row `lan.profile`:
  "Windows treats <network> as public, so other devices can't reach Orbithread." The fix opens that network's Settings
  page (`ms-settings:network-status`). Orbithread doesn't flip the profile itself: `Set-NetConnectionProfile` needs admin
  and changes more than Orbithread's own port, so it is the user's call, and the row says so.
- **macOS / Linux network identity** (fixes 1.3.1). Identify a network by its **default gateway's MAC address plus
  the subnet** (and the SSID where the OS gives it):
  - Linux: NetworkManager's active connection UUID/name over D-Bus when NM runs, else gateway MAC from
    `/proc/net/route` + `/proc/net/arp`.
  - macOS: the gateway from the routing table (`route -n get default`, or `sysctl` `NET_RT_FLAGS`) plus the
    neighbour cache. The SSID through CoreWLAN needs Location Services permission on recent macOS, so it is shown
    when available and never required.
  - Stored as `"Home-WiFi · gw 3c:84:…"`. A café with the same SSID has a different gateway MAC. An attacker who
    spoofs the home gateway's MAC on a foreign network gets only an exposed endpoint that still needs a pinned TLS
    key plus a token: no worse than today's home LAN.
  - Migration: an interface-name entry (`en0`, `eth0`) is treated as untrusted. It is replaced by the current
    network the first time the PC is on it and the user confirms ("Is <network> your home network?"). Unlike
    `migrateEthernet`, it is never replaced silently, because `en0` never named a network.
- **Linux firewall.** When ufw is active, offer the same pkexec fix as for Tailscale:
  `ufw allow from <local subnet> to any port 17801` (TCP and UDP). List it in TRANSPARENCY.md.
- **macOS**: the app firewall asks once per signed binary. Keep "macOS may ask to allow incoming connections"
  (MAC-FEATURES).

### 3.5 Threat model (Local mode)

| Threat | Outcome |
|---|---|
| **Hostile device on the home LAN** (guest phone, compromised IoT) | It can reach 17801 and the UDP discovery port. It can't read traffic (TLS 1.3). Tokens are 256-bit and rate-limited to 10 failures/min per IP. It can try pairing codes only while one is active (40-bit, 5 tries per source). Unauthenticated connections are capped (64/6 per IP, 15 s). Left over: today `/api/ping` tells it the PC's name, OS and version (fix 1.3.2), and it can flood connection slots, which is DoS only. |
| **ARP spoofing / rogue DHCP / evil-twin access point with the home SSID** | The attacker becomes man in the middle. Pinned TLS fails, and clients never send a token to an unpinned certificate (Android `Pin.TrustManager`). Discovery answers are filtered by pin. Result: denial of service, no disclosure. The evil twin is also why the macOS/Linux identity uses the gateway MAC, not the SSID alone, though it is not a security boundary even then. |
| **Café / hotel Wi-Fi** | Windows: the network isn't trusted, the profile is Public, and the rule is Private/Domain only, so nothing listens. macOS/Linux: the same after the 3.4 fix; **before it, the listener runs (1.3.1)**. The phone side: on a foreign network the phone only ever talks to pinned certificates, so it fails closed. |
| **Replay** | TLS 1.3 has per-record sequence numbers, and Go's server does no 0-RTT. Pairing codes are single use. A captured token is ciphertext. A token stolen off a device works from any private address on the home LAN until revoked; phase 3 `cpin` closes that. |
| **Stolen phone** | Same as today: revoke under Settings → Paired devices, and the app lock protects the phone UI. |
| **Tracking across networks** | Discovery answers only on trusted networks (and, on macOS/Linux, only after the fix). mDNS carries no stable id (3.1). |
| **Downgrade to the Tailscale path** | None: the main listener refuses non-tailnet sources whatever the mode (`Handler`). |
| **Lost ownership check** | On Tailscale, WhoIs keeps out other people's devices before any token is checked. On the LAN that job falls to "has a token, or holds an active code". This is the one real difference, and the reason the threat surface is "every device on your home network" rather than "your devices". The warning text of 20.4 already says this. Keep it in first-run. |

### 3.6 Features with and without Tailscale

| Feature | Home network only, same LAN | Away from home (phone on mobile data / other Wi-Fi) |
|---|---|---|
| Phone ↔ PC: status, power, media, ring, clipboard, files, notifications, SMS/calls, screen view/control, commands, mic/listen | ✅ (all exist over 20.1) | ❌, except Bluetooth (20.2) when in range |
| `lan.full` "Everything on the home network" | ✅ | — |
| Wake-on-LAN from the phone | ✅ (direct broadcast) | ❌ (today a PC at home relays it over Tailscale) |
| PC ↔ PC: device list, relay, scenes on other PCs, screen proxy, clipboard/media/DND sync (SYNC.md), Orbithread Notes vault sync, files any → any, wake routing | ❌ today, ✅ after phase 2 | ❌ (needs Tailscale; vault sync catches up when back) |
| AI agents: MCP (loopback only, `cmd/orbit/mcp.go` l. 819) | ✅ | ✅ (the MCP side is local) |
| `ask` / `notify` / island at the PC | ✅ | ✅ (on the PC itself) |
| Questions and notifications on the phone (inbox long-poll) | ✅ | ❌ They queue in the inbox and arrive when the phone is home again. Bluetooth in range still works. |
| `call_me` / `reach_me` when away | ✅ if the phone is still on the home network (another room) | ❌ **The headline gap.** Away, the phone can't poll, so nothing rings it. See below. |
| Presence (PRESENCE.md) | ✅ | Partly. The phone can't report away from home. Add rule 2b: in Local mode, no inbox poll for > 60 s while the phone used to poll over the home network means **away** (it left the network). That is the same answer rule 2 ("off Wi-Fi") would give. |
| Pairing by QR | ✅ | ❌ (be home to pair) |
| iPhone app | ❌ until phase 3 | ❌ |

**Agents when away.** `reach_me` must not pretend. In Local mode, when presence says away and the phone's last poll
is older than 60 s, `call_me` / `reach_me` answer `{"queued":true,"why":"phone not reachable (home network only)"}`
and the question waits in the inbox. That is honest. It needs the presence check in `mcp_presence.go` and the
agent-message path; it is listed in phase 1.

### 3.7 Away from home later: a relay

Options, in order of fit with "no Orbithread server, no account":

1. **Push-only wake plus an end-to-end mailbox.** A relay that stores small sealed messages (questions, answers,
   notifications) and pushes a wake-up. The iPhone push spike on branch `night/ios-push` (docs/spikes/IOS-PUSH.md
   and PROTOCOL 44 on that branch, not merged yet) builds the core: HPKE-sealed payloads the relay can't read
   (`pushrelay/box.go`) and an Ed25519 key per pair whose hash is the relay address (`pushrelay/sign.go`). That
   spike hands the pair key over "the paired Tailscale link". In Local mode the same key would go over the pinned
   home network channel at pairing. Extending it from iOS-only APNs to an Android delivery path (FCM in the Play
   build, UnifiedPush/ntfy in the GitHub build), plus a reply path phone → relay → PC (the PC long-polls its relay
   mailbox), covers `call_me`/`reach_me`/notifications away from home. It does not cover screen, files or calls.
   Self-hostable, opt-in.
2. **A full tunnel relay** (iroh-style, NectarLink's optional relay): everything works away from home, but it means
   building and running a NAT-traversal and relay service. That re-creates Tailscale, worse. Not recommended. Users
   who want everything everywhere install Tailscale.

---

## 4. Agents and presence in Local mode

- The MCP server talks to Orbithread over loopback (`endpoint.json`, loopback hosts only), so it doesn't change.
- Island, `ask`, `notify` and `report` on the PC: unchanged.
- Phone delivery goes over whichever transport the phone's inbox poll uses: home network, else Bluetooth.
- Presence: add rule 2b (3.6). Calibration (`presence_probe`) works over the home network as it does over Tailscale.
- `reach_me` when away: answers "queued" (3.6) until the relay exists.

---

## 5. Migration and UX

### 5.1 First run (desktop, ONBOARDING 1)

Slide 2 becomes **"How should your devices connect?"**, two cards:

- **Tailscale. Works anywhere.** "Your phone reaches this PC from anywhere, and PCs see each other. Needs the free
  Tailscale app on every device, signed in to one account." It shows the four Tailscale rows, as today.
- **Home network only.** "No extra app. Your phone reaches this PC only while both are on your home Wi-Fi (or over
  Bluetooth nearby). Any device on your home network can try to connect, but only paired devices get in." It shows
  the rows: `lan` (required, its fix doubles as the firewall consent), "Trust <current network>" (one click, names
  the network), `lan.profile` (Windows), Linux ufw.

The choice stores `network`. Both cards remain reachable later under Settings → Connections ("Add Tailscale later:
nothing to re-pair"). Slide 5 shows only the QR in Local mode ("Send to my phone" needs Tailscale; removed in 5.0.0). Slide 6's test
reports `via:"lan"` from the paired phones' last home network contact: phones don't serve, so the PC can't ping
them, and the test reads "Pixel 9 · home network · seen 4 s ago".

### 5.2 Android (ONBOARDING 4)

The Tailscale step becomes the same choice. **Home network only** turns the phone's "Home network" switch on, asks
nothing else, and goes to the QR scanner. The "Recommended" label next to Tailscale in Settings → Connections
changes to the plain trade-off ("Needed away from home"). Pairing by QR with an empty `host` already works.

### 5.3 Existing users

- No config change unless they pick it: a missing `network` means `"tailscale"`.
- Pairings stay as they are: records keep `nodeId`; `cpin` is empty, so the token-only rule on the home network is
  unchanged.
- A Tailscale user who also turns on the home network gets nothing new except the optional `cpin` hardening when
  they re-pair (phase 3).
- macOS/Linux users with an interface-name trust entry get the one-time "Is <network> your home network?" (3.4).

---

## 6. Effort (one developer who knows the code base)

| Component | Phase | Work | Estimate |
|---|---|---|---|
| Agent (all OS) | 1 | `network` config + `/api/config`; setup checks mode-aware (Tailscale rows "not used", `lan` required, `lan.profile`); skip the Tailscale CLI in home mode; trimmed unauthenticated LAN ping; `via:"lan"` in the setup test; presence rule 2b; `reach_me`/`call_me` "queued" when the phone is unreachable | 3–4 days |
| Agent macOS/Linux | 1 | Gateway-MAC network identity (+ NM on Linux), migration prompt, Linux ufw fix for 17801 | 2–3 days (mac part unverified without hardware) |
| Dashboard | 1 | Slide 2 choice, Local-mode slides 3/5/6, Connections copy | 2 days |
| Android | 1 | Onboarding choice, Connections copy, home-network switch on by choice | 1–2 days |
| Docs | 1 | README requirements ("Tailscale or your home network"), ONBOARDING, FEATURES, LINUX/MAC, SECURITY scope ("a device on your home network" joins "not on your Tailscale account"), TRANSPARENCY (ufw rule), PROTOCOL section | 1 day |
| Agent | 2 | Mutual TLS on 17801 (`RequestClientCert`), `cpin` field and rule, PC client cert = `tls.crt`, pinned outgoing TLS transport (`agentTransport` dials `https://<lan>:17801` with pin + client cert), registry LAN discovery (broadcast + mDNS), PC ↔ PC pairing with SAS, lift the PC refusals; vault/clipboard/media sync, relay and screen proxy take an agent URL instead of a tailnet IP; WoL routing to a PC on the same LAN | 8–12 days |
| Agent mDNS | 2 | Windows `DnsServiceRegister`, macOS `dns_sd`, Avahi | 2–3 days |
| Android | 3 | Keystore client certificate (reuse `phonelink/PhoneTls.kt`'s Keystore code), `X509KeyManager` in `Pin.socketFactory`, send it at pairing | 3–4 days |
| iOS | 3 | QR pairing, pinned TLS (`URLSessionDelegate`), Bonjour browse, local network usage string; client identity needs a self-built X.509 (iOS has no API to make one) | 5–7 days, unbuildable here |
| Relay (away from home) | 4 | On top of the push relay of `night/ios-push`: Android delivery, reply mailbox, hosting/self-hosting docs | 2–4 weeks; needs owner decisions (hosting, FCM in the Play build) |

## 7. Phased plan

**Phase 1: "Home network only" for one PC and its phones (≈ 1.5–2 weeks).** Ships nothing new on the wire.

1. Fix the macOS/Linux network identity (1.3.1) and the unauthenticated LAN ping (1.3.2). Ship these even if the
   rest waits: they are bugs in a shipped feature.
2. The `network` choice in first-run (desktop + Android), mode-aware setup checks, the Windows profile row, the
   Linux ufw fix.
3. Agents and presence: rule 2b, honest "queued" from `reach_me`/`call_me`.
4. Docs: README drops "Tailscale on every device" as a hard requirement and states the trade-off; SECURITY.md scope.

What users get: install Orbithread on a PC and an Android phone, choose "Home network only", allow the firewall once,
trust the network, scan the QR, and everything phone ↔ PC works at home. Agents reach the user at the PC, and on
the phone while it is at home.

**Phase 2: PCs see each other on the home network (≈ 2–3 weeks).** Mutual TLS between PCs with `cpin`, SAS
pairing, LAN discovery including mDNS, the PC ↔ PC features listed in 3.6.

**Phase 3: hardware-bound phone keys and the iPhone.** `cpin` for Android (Keystore), the iPhone over the home
network with Bonjour.

**Phase 4: away from home without Tailscale.** The E2E mailbox and push relay (3.7), opt-in and self-hostable.

## 8. Risks

- **The support burden moves to home networks:** Public-profile Windows networks, client isolation on mesh and guest
  Wi-Fi (phones can't reach the PC at all), routers that block broadcast/multicast between Wi-Fi and Ethernet, dual
  subnets. These are real, frequent, and invisible to Orbithread. Mitigation: a phone-side diagnostic ("I can see the
  Wi-Fi but not the PC: your router may isolate devices").
- **DHCP address changes:** already handled. Clients rediscover by broadcast when the stored IP fails (20.4).
- **Users expect "works away" from the rivals.** The first-run card must say plainly that home-only means home only.
  Otherwise "Orbithread doesn't work on mobile data" bug reports follow.
- **Android local-network restrictions.** Recent Android versions are adding a permission for local-network access.
  Check the Android 16/17 behaviour for the app's targetSdk before phase 1 ships. Today's home network transport
  would be affected too.
- **iOS local network privacy prompt:** one-time, but if refused the app silently can't see the PC. The app needs
  a "Local network access is off" state.
- **macOS:** no real hardware to test on (MAC.md), and the gateway-MAC code can't be run here. Mark it unverified.
- **mDNS on Windows:** port 5353 sharing with the OS responder is fiddly. Using the OS DNS-SD API avoids it.
- **SAS pairing UX:** one more step than today's typed code. Acceptable, since PC ↔ PC pairing is rare.
- **Security review:** the open-source release invites scrutiny. Phase 1 adds no new crypto. Phase 2 does (mutual
  TLS, SAS): write its PROTOCOL section first and have it reviewed before coding.

## 9. Decisions for the owner

1. Ship phase 1 at all? (Recommended. It mostly exposes what exists, plus two fixes.)
2. Ship the macOS/Linux network identity fix and the trimmed LAN ping now, independent of Local mode?
   (Recommended.)
3. PC ↔ PC pairing check: SAS numeric comparison (recommended, no new dependency) or a PAKE?
4. mDNS through OS APIs (recommended) or one Go responder?
5. Away from home: build the mailbox on the iOS-push relay (phase 4), or keep "install Tailscale for away" as the
   answer?
