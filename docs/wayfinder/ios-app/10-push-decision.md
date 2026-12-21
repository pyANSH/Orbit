---
id: 10
title: Push decision: none, direct from agents, or a relay
labels: [wayfinder:grilling]
status: open
assignee: yash
blocked_by: [02, 03]
---

## Question

Given the background budget and the APNs options, does Orbithread's iOS app use push at all, and if so through which path? Decide who holds the APNs key, what the payload carries, and what works without push.

## Proposed answer (2026-12-03, awaiting the owner)

[../../spikes/IOS-PUSH.md](../../spikes/IOS-PUSH.md): a blind, self-hostable relay (`agent/cmd/orbit-relay`) holds
the APNs key and forwards only HPKE-sealed payloads; PCs sign each push with a per-pair key the phone gives them;
PushKit + CallKit only for calls (phase 2), Live Activities later (phase 3). Prototype and PC side built, off by
default (PROTOCOL 44).
