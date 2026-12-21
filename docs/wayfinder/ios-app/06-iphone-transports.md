---
id: 06
title: How an iPhone can connect to Orbithread
labels: [wayfinder:research]
status: resolved
assignee: yash
blocked_by: []
---

## Question

Android phones reach PCs over Tailscale, the home network (HTTPS/TLS 1.3, key pinned at pairing, UDP rediscovery) and Bluetooth RFCOMM. What works on iOS 26: Tailscale's iOS app (on-demand VPN, can the Orbithread app detect it or its 100.x address, does the agent's `tailscale whois` check identify the iPhone), the home-network path (local network permission, Bonjour vs UDP discovery, pinning with URLSession/Network.framework), and a Bluetooth fallback (RFCOMM needs MFi, so: BLE GATT with the PC as peripheral or central, throughput, background limits). Note what the agent would have to add.

## Answer

Resolved 2026-11-05. Findings: branch `research/ios-transports` (commit 818c585, local, not pushed), file `docs/research/ios-transports.md`.

- Tailscale works with no agent change: `tailscale whois` on the PC identifies an iPhone signed in to the same account (`agent/internal/auth/whois.go:180`). The app can't query the Tailscale app; it infers Tailscale from a utun interface with a 100.64/10 address. Plain HTTP to 100.x needs `NSAllowsLocalNetworking`. Tailscale traffic does not trigger the Local Network prompt (VPN interfaces are exempt).
- Home network: TLS 1.3 and key pinning work (URLSession delegate or Network.framework). The existing UDP broadcast discovery needs the multicast entitlement, so the agent should also advertise `_orbit._tcp` over Bonjour (Windows `DnsServiceRegister`).
- Classic Bluetooth (RFCOMM) is MFi-only: out.
- A BLE fallback is possible with the PC as GATT peripheral. Windows has no LE L2CAP API, so HTTP must run over GATT characteristics there; the Mac can use L2CAP. Both agents need a new BLE listener. iOS hides Bluetooth addresses, so run the same pinned TLS session over BLE to identify the PC.
- SSE and long-poll work only while the app is in the foreground; iOS suspends about 5 s after backgrounding and may drop sockets.
- Background delivery options: BLE notify (PC in range), Local Push Connectivity (listed Wi-Fi networks only, entitlement on request), or APNs (needs a relay outside the user's devices).

Open, to verify on device: URLSession accepting a pinned self-signed cert for an IP; binding requests to the Tailscale interface; whether a `*.ts.net` lookup starts Tailscale VPN On Demand; Windows `GattServiceProvider` from the unpackaged Go agent; real GATT throughput.
