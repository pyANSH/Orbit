# internal/webview2

Vendored from [github.com/jchv/go-webview2](https://github.com/jchv/go-webview2) at
`v0.0.0-20260205173254-56598839c808` (MIT, see [LICENSE](LICENSE)):

- `edge/` = `pkg/edge`, `internal/w32/` = `internal/w32`.

Orbithread's changes:

- `edge/corewebview2.go` calls `loader` (this folder) instead of go-webview2's `webviewloader`, which embedded
  Microsoft's `WebView2Loader.dll` and mapped it into memory with go-winloader. `loader/` is new, Orbithread's own code:
  it finds the installed WebView2 Runtime and calls `EmbeddedBrowserWebView.dll` loaded normally from its installed
  path (see `loader/loader_windows.go` and docs/TRANSPARENCY.md).
- Import paths rewritten; `//go:build windows` added to every file; gofmt.
- `edge/probe_windows_test.go` is new, Orbithread's own code (GPL-3.0-or-later): a manual probe of the loader.
- `edge/ICoreWebView2_7.go` is new, Orbithread's own code (GPL-3.0-or-later): `PrintToPdf` with print settings, for a
  note's "Download as PDF" (vtable layouts and IIDs from Microsoft's WebView2.h); `edge/printpdf_windows_test.go`
  tests it against fake COM objects and `edge/printpdf_probe_windows_test.go` is a manual probe in a hidden window.
