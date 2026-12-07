#!/usr/bin/env bash
# Writes the Homebrew formula of the cotask CLI to stdout.
# Usage: cli-formula.sh <version> <dist dir with the tarballs and checksums.txt>
set -euo pipefail
VERSION="$1"
DIST="$2"
BASE="https://github.com/wanggang316/cotask/releases/download/cli-v${VERSION}"

sha() {
  local file="cotask_${VERSION}_$1.tar.gz"
  local sum
  sum=$(awk -v f="$file" '$2 == f { print $1 }' "$DIST/checksums.txt")
  if [ ${#sum} -ne 64 ]; then
    echo "missing checksum for $file" >&2
    exit 1
  fi
  echo "$sum"
}

cat <<RUBY
# This file is written by the "CLI release" workflow of wanggang316/cotask.
# Edit scripts/cli-formula.sh there instead: a change here is overwritten by
# the next release.
class Cotask < Formula
  desc "Command-line client and agent daemon for the Cotask task manager"
  homepage "https://github.com/wanggang316/cotask"
  version "${VERSION}"

  livecheck do
    url "https://github.com/wanggang316/cotask/releases"
    regex(/^cli-v?(\d+(?:\.\d+)+)$/i)
    strategy :github_releases
  end

  on_macos do
    on_arm do
      url "${BASE}/cotask_${VERSION}_darwin_arm64.tar.gz"
      sha256 "$(sha darwin_arm64)"
    end
    on_intel do
      url "${BASE}/cotask_${VERSION}_darwin_amd64.tar.gz"
      sha256 "$(sha darwin_amd64)"
    end
  end

  on_linux do
    on_arm do
      url "${BASE}/cotask_${VERSION}_linux_arm64.tar.gz"
      sha256 "$(sha linux_arm64)"
    end
    on_intel do
      url "${BASE}/cotask_${VERSION}_linux_amd64.tar.gz"
      sha256 "$(sha linux_amd64)"
    end
  end

  def install
    bin.install "cotask"
    generate_completions_from_executable(bin/"cotask", "completion")
  end

  def caveats
    <<~EOS
      Connect this machine: copy the connect command from Settings → Agents
      in the Cotask web app and run it here.

      Update later with \`cotask upgrade\`: it runs brew upgrade and restarts
      the agent daemon. After a plain \`brew upgrade cotask\`, restart the
      daemon yourself: cotask daemon stop && cotask daemon start
    EOS
  end

  test do
    assert_match version.to_s, shell_output("#{bin}/cotask --version")
  end
end
RUBY
