# SPDX-License-Identifier: GPL-3.0-or-later
# Homebrew cask for the Orbithread Mac app (template). docs/BUILDING.md "Publishing to Homebrew and winget".
#
# Before publishing:
#   1. Replace OWNER with the GitHub owner of the repository (the same OWNER as ORBIT_URL in build.sh).
#   2. Set version to the release's version, without the "v" (the tag is v#{version}).
#   3. Use the notarized Orbithread.dmg. Skip this release if it only has an unnotarized image.
#      Set sha256 using the release's SHA256SUMS-mac file:
#        grep ' Orbithread\.dmg$' SHA256SUMS-mac | cut -d' ' -f1
#      or, from the published file: curl -sL <url> | shasum -a 256
#   4. Copy this file to Casks/orbithread.rb in a tap repository named OWNER/homebrew-orbithread, then:
#        brew install --cask OWNER/orbithread/orbithread

cask "orbithread" do
  version "0.0.0"
  sha256 "0000000000000000000000000000000000000000000000000000000000000000"

  url "https://github.com/pyANSH/Orbit/releases/download/v#{version}/Orbithread.dmg"
  name "Orbithread"
  desc "Lets AI agents reach you on your PC or phone, and links all your devices over Tailscale"
  homepage "https://github.com/pyANSH/Orbit"

  livecheck do
    url :url
    strategy :github_latest
  end

  depends_on macos: ">= :sonoma"

  app "Orbit.app"
  # `orbit mcp` for AI agents, `orbit status`, `orbit devices`… from the Terminal.
  binary "#{appdir}/Orbit.app/Contents/MacOS/Orbit", target: "orbit"

  uninstall launchctl: "dev.orbit.mac",
            quit:      "dev.orbit.mac"

  zap trash: [
    "~/Library/Application Support/Orbit",
    "~/Library/LaunchAgents/dev.orbit.mac.plist",
  ]

  caveats <<~EOS
    Orbithread needs Tailscale on every device, signed in to the same account:
      https://tailscale.com/download

    Orbithread for Mac is limited and hasn't been tested on a real Mac yet:
      https://github.com/pyANSH/Orbit/blob/main/docs/MAC.md
  EOS
end
