# SPDX-License-Identifier: GPL-3.0-or-later
# Sourced by build-deb.sh and appimage/build-appimage.sh: puts the speech runtime of Voice and Dictation (sherpa-onnx
# 2.0.3's C API with ONNX Runtime, Apache-2.0 and MIT; agent/internal/voice/runtimes.go) for an architecture into a
# folder, as <prefix>/usr/lib/orbit/sherpa-onnx/{libonnxruntime.so,libsherpa-onnx-c-api.so}. The agent loads them
# from there (voice.PackagedRuntime) and downloads only the models. The archives are the ones the agent itself would
# download, checked against the same SHA-256s, and cached in SHERPA_CACHE (default ~/.cache/orbit-build).
#
#   sherpa_onnx_libs <amd64|arm64> <dest dir>

sherpa_onnx_libs() {
  local arch="$1" dest="$2" name sha
  case "$arch" in
    amd64) name=sherpa-onnx-v2.0.3-linux-x64-shared-lib sha=898e710a00ae0ed64e82d8696f65e40969e18c65e664b41fa80c52c4d865bd33 ;;
    arm64) name=sherpa-onnx-v2.0.3-linux-aarch64-shared-cpu-lib sha=e67c22b1d06a20cd5e1577d14be2d80d9be7cf555dc0732b9af3dbc37843a5dc ;;
    *) echo "sherpa-onnx: unsupported arch $arch" >&2; return 2 ;;
  esac
  local cache="${SHERPA_CACHE:-${XDG_CACHE_HOME:-$HOME/.cache}/orbit-build}"
  local file="$cache/$name.tar.bz2"
  mkdir -p "$cache"
  if ! echo "$sha  $file" | sha256sum -c --status 2>/dev/null; then
    echo "downloading $name"
    curl -fsSL --retry 3 -o "$file.part" "https://github.com/k2-fsa/sherpa-onnx/releases/download/v2.0.3/$name.tar.bz2"
    mv "$file.part" "$file"
    echo "$sha  $file" | sha256sum -c --status || { echo "sherpa-onnx: $name has the wrong SHA-256" >&2; rm -f "$file"; return 1; }
  fi
  mkdir -p "$dest"
  tar -xjf "$file" -C "$dest" --strip-components=2 "$name/lib/libonnxruntime.so" "$name/lib/libsherpa-onnx-c-api.so"
}
