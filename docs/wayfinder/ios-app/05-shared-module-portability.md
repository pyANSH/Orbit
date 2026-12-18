---
id: 05
title: How much of android/shared depends on Java-only APIs
labels: [wayfinder:research]
status: resolved
assignee: yash
blocked_by: []
---

## Question

`android/shared` (39 Kotlin files, ~8.6K lines) holds the API client, protocol models, phone link, media link and more; only one file imports android.*. How much of it uses JVM-only APIs (java.net, javax.net.ssl, java.security, threads), and what would Kotlin Multiplatform need (Ktor or a platform HTTP/TLS layer, certificate pinning, SSE, QR generation)? Compare with porting to Swift: size, the protocol's rate of change (contracts first: PROTOCOL/V3-API change often), testing, build setup on this Mac. Recommend, with evidence from the code.

## Answer

Resolved 2026-11-05. Findings: branch `research/ios-shared-module-portability` (commit 01bdab1, local, not pushed), file `docs/research/ios-shared-module-portability.md`.

- JVM or Android API use is small (329 of 8,645 lines, about 4%; 10 of 39 files use none) but sits in the network core: the HTTP/TLS client (`OrbitApi.kt`), the phone-link server (`MiniHttp.kt`), pinning (`Connect.kt`), plus 73 lines of `R.drawable`/`R.color` in 6 files.
- Seven files are not needed on iOS (about 1,400 lines): `MiniHttp`, `PhoneApi`, `MirrorCommands`, `Update`, `Ed25519`, `BtLink`, probably `QrCode`.
- KMP still means rewriting the network layer (`HttpURLConnection`, custom TLS socket factory, `InputStream` callbacks) on Ktor Darwin plus Security/CommonCrypto from Kotlin (CryptoKit is Swift-only).
- Swift interop is weak: `suspend` functions arrive as completion handlers (async is experimental); Swift export is Alpha and lacks generics, ruling out `ApiResult<T>`.
- A Swift port covers about 4,100 Kotlin lines; Apple's SDK has every platform piece. Main work: the 114 models (Swift decoding throws on a missing key unless the field is optional).
- Tests: 348 in shared, 300 cover code iOS needs.
- The protocol changes several times a week, mostly new optional fields (Nov 5: PROTOCOL.md +64 lines, 9 shared files changed).
- This Mac: JDK 17 and Xcode 27.2 installed; the active developer directory points at the Command Line Tools (needs `xcode-select -s`); no Gradle 8.13 cache or Kotlin/Native toolchain.
- Recommendation: Swift-only, with `PROTOCOL.md` as the spec and shared JSON test fixtures; revisit KMP only for a small I/O-free rules module.

Open: KMP support for Xcode 27.2 (JetBrains' table stops at 26.4).
