#!/usr/bin/env bash
# One-time cotask-specific bootstrap on a VM that nanops already prepared.
#
# Prereq: the nanops baseline is in place (Caddy + ufw + a base
# /etc/caddy/Caddyfile that imports /etc/caddy/conf.d/*.caddy). cotask ships a
# self-contained Go binary, so no Node/build toolchain is required on the VM.
#
# This script only sets up the cotask project itself:
#   - /opt/cotask/{bin,releases,shared/data}
#   - /opt/cotask/bin/activate.sh
#   - /opt/cotask/shared/.env (seeded from template if missing)
#   - cotask-api systemd unit (enabled, not started — no release yet)
#
# Run as root:
#   git clone <repo> /tmp/cotask-bootstrap
#   bash /tmp/cotask-bootstrap/deploy/install.sh
#
# Idempotent. Never overwrites an existing .env or database.

set -euo pipefail

ROOT=/opt/cotask
BOOTSTRAP_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"

log() { printf '\033[36m[cotask-install]\033[0m %s\n' "$*"; }
die() { printf '\033[31m[cotask-install]\033[0m %s\n' "$*" >&2; exit 1; }

[[ $EUID -eq 0 ]] || die "Run as root"

# ---------------------------------------------------------------
# Sanity: nanops baseline must already be in place
# ---------------------------------------------------------------
command -v caddy >/dev/null 2>&1 || die "caddy not found — run the nanops bootstrap first"
[[ -d /etc/caddy/conf.d ]] || die "/etc/caddy/conf.d missing — run the nanops bootstrap first"

# ---------------------------------------------------------------
# Directory layout
# ---------------------------------------------------------------
log "Preparing layout under $ROOT"
mkdir -p "$ROOT/releases" "$ROOT/bin" "$ROOT/shared/data"
chmod 755 "$ROOT/shared/data"

log "Installing $ROOT/bin/activate.sh"
install -m 755 "$BOOTSTRAP_DIR/deploy/activate.sh" "$ROOT/bin/activate.sh"

# Seed .env from template if missing
if [[ ! -f "$ROOT/shared/.env" ]]; then
  log "Seeding $ROOT/shared/.env from template — fill in secrets before first deploy"
  install -m 600 "$BOOTSTRAP_DIR/deploy/.env.production.example" "$ROOT/shared/.env"
  echo
  echo "  >>> Edit $ROOT/shared/.env and set COTASK_JWT_SECRET before pushing to main."
  echo "  >>> Generate it with: openssl rand -hex 32"
  echo
else
  log "$ROOT/shared/.env already exists — leaving untouched"
fi

# ---------------------------------------------------------------
# systemd unit (the Caddy snippet is installed by activate.sh per deploy)
# ---------------------------------------------------------------
log "Installing systemd unit"
install -m 644 "$BOOTSTRAP_DIR/deploy/cotask-api.service" /etc/systemd/system/cotask-api.service
systemctl daemon-reload
systemctl enable cotask-api.service

log "Bootstrap complete. The service is NOT started — it needs a release first."
echo
echo "Next steps:"
echo "  1. Edit $ROOT/shared/.env (set COTASK_JWT_SECRET)."
echo "  2. Point a DNS A record for cotask.gumpw.com at this VM."
echo "  3. Push to main; CI runs $ROOT/bin/activate.sh on the first deploy."
