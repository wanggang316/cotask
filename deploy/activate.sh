#!/usr/bin/env bash
# Atomically swap to a new release tarball produced by .github/workflows/deploy.yml.
#
# Invoked from the GitHub Actions runner over SSH. Lives on the VM at
# /opt/cotask/bin/activate.sh (installed by deploy/install.sh on first boot).
#
# Args:
#   $1  absolute path to release.tgz on this host
#   $2  release name (e.g. 20260625-abc1234) — becomes the directory name

set -euo pipefail

TARBALL="${1:?tarball path required}"
RELEASE_NAME="${2:?release name required}"

ROOT=/opt/cotask
RELEASES_DIR="$ROOT/releases"
SHARED_DIR="$ROOT/shared"
RELEASE_DIR="$RELEASES_DIR/$RELEASE_NAME"
KEEP_RELEASES=5
HEALTH_URL="http://localhost:8080/api/health"

log() { printf '\033[36m[activate]\033[0m %s\n' "$*"; }
err() { printf '\033[31m[activate]\033[0m %s\n' "$*" >&2; }

# ---------------------------------------------------------------
# Optional: pull shared env from a central project-env store if nanops
# provides one. Skipped silently otherwise — the sanity check below still
# enforces that .env exists (seeded by install.sh, filled in by hand).
# ---------------------------------------------------------------
if command -v project-env-install >/dev/null; then
  log "Installing env from project-env"
  project-env-install cotask prod "$SHARED_DIR/.env" || true
fi

# ---------------------------------------------------------------
# Sanity
# ---------------------------------------------------------------
[[ -f "$TARBALL"         ]] || { err "Tarball not found: $TARBALL"; exit 1; }
[[ -d "$SHARED_DIR/data" ]] || { err "Missing $SHARED_DIR/data";    exit 1; }
[[ -f "$SHARED_DIR/.env" ]] || { err "Missing $SHARED_DIR/.env";    exit 1; }

# ---------------------------------------------------------------
# Extract release
# ---------------------------------------------------------------
log "Extracting $TARBALL to $RELEASE_DIR"
mkdir -p "$RELEASE_DIR"
tar -xzf "$TARBALL" -C "$RELEASE_DIR"

[[ -f "$RELEASE_DIR/bin/cotask-server" ]] || { err "server binary missing in release"; exit 1; }
[[ -f "$RELEASE_DIR/web/index.html"    ]] || { err "web bundle missing in release";    exit 1; }
chmod +x "$RELEASE_DIR/bin/cotask-server"

# ---------------------------------------------------------------
# Sync the systemd unit shipped in the release
# ---------------------------------------------------------------
SYSTEMD_CHANGED=0
src="$RELEASE_DIR/deploy/cotask-api.service"
dst="/etc/systemd/system/cotask-api.service"
if [[ -f "$src" ]] && ! cmp -s "$src" "$dst" 2>/dev/null; then
  log "Updating systemd unit: cotask-api.service"
  install -m 644 "$src" "$dst"
  SYSTEMD_CHANGED=1
fi
[[ "$SYSTEMD_CHANGED" == "1" ]] && systemctl daemon-reload

# ---------------------------------------------------------------
# Sync this project's Caddy snippet into /etc/caddy/conf.d/cotask.caddy.
# The base /etc/caddy/Caddyfile (nanops-owned) imports conf.d/*.caddy; cotask
# only contributes its own site block. Validate the *merged* config before
# committing to a reload so a bad snippet can't take Caddy down.
# ---------------------------------------------------------------
CADDY_RELOAD=0
if [[ -f "$RELEASE_DIR/deploy/cotask.caddy" ]]; then
  src="$RELEASE_DIR/deploy/cotask.caddy"
  dst=/etc/caddy/conf.d/cotask.caddy
  mkdir -p /etc/caddy/conf.d
  log "Installing Caddy snippet → $dst"
  install -m 644 "$src" "$dst"
  if caddy validate --config /etc/caddy/Caddyfile --adapter caddyfile >/dev/null 2>&1; then
    CADDY_RELOAD=1
  else
    err "Merged Caddy config failed validation; reverting $dst"
    rm -f "$dst"
  fi
fi

# ---------------------------------------------------------------
# Pre-deploy backup
#
# The new binary may run one-way migrations on startup. Stop the old service
# so nothing writes during the snapshot, copy the database with VACUUM INTO and
# check the copy. On any failure, start the old release again and abort before
# the switch, so the old binary never runs against a migrated database.
#
# Backups live at $ROOT/backups (outside $SHARED_DIR) so nanops-backup does not
# re-snapshot and upload historical copies alongside the live database.
# ---------------------------------------------------------------
parse_env_var() {
  local file="$1" key="$2" line val=""
  local re_assign="^[[:space:]]*${key}=(.*)$"
  local re_dquote='^"([^"]*)"([[:space:]]*(#.*)?)?$'
  local re_squote="^'([^']*)'([[:space:]]*(#.*)?)?$"
  while IFS= read -r line || [[ -n "$line" ]]; do
    line="${line%$'\r'}"
    if [[ "$line" =~ $re_assign ]]; then
      val="${BASH_REMATCH[1]}"
      if [[ "$val" =~ $re_dquote ]]; then
        val="${BASH_REMATCH[1]}"
      elif [[ "$val" =~ $re_squote ]]; then
        val="${BASH_REMATCH[1]}"
      else
        val="${val%%#*}"
        val="${val#"${val%%[![:space:]]*}"}"
        val="${val%"${val##*[![:space:]]}"}"
      fi
    fi
  done < "$file"
  printf '%s' "$val"
}

BACKUP_DIR="$ROOT/backups"
KEEP_BACKUPS=10
DB_PATH="$(parse_env_var "$SHARED_DIR/.env" COTASK_DB)"
DB_PATH="${DB_PATH:-${XDG_CONFIG_HOME:-${HOME:-/root}/.config}/cotask/cotask.db}"
BACKUP_FILE=""

if [[ -n "$DB_PATH" && -f "$DB_PATH" ]]; then
  command -v sqlite3 >/dev/null || { err "sqlite3 is required to back up $DB_PATH"; exit 1; }
  mkdir -p "$BACKUP_DIR"
  chmod 700 "$BACKUP_DIR"
  BACKUP_FILE="$BACKUP_DIR/pre-$RELEASE_NAME.db"

  restart_old() {
    err "Backup failed; restarting the previous release and aborting"
    rm -f "$BACKUP_FILE"
    systemctl start cotask-api.service || true
    exit 1
  }

  log "Stopping cotask-api for the pre-deploy backup"
  systemctl stop cotask-api.service
  if systemctl is-active --quiet cotask-api.service; then
    err "cotask-api is still active after stop"
    restart_old
  fi

  log "Backing up $DB_PATH -> $BACKUP_FILE"
  rm -f "$BACKUP_FILE"
  sqlite3 -cmd '.timeout 10000' "$DB_PATH" "VACUUM INTO '$BACKUP_FILE'" || restart_old

  INTEGRITY="$(sqlite3 "$BACKUP_FILE" 'PRAGMA integrity_check;' 2>&1)" || restart_old
  if [[ "$INTEGRITY" != "ok" ]]; then
    err "integrity_check on the backup: $INTEGRITY"
    restart_old
  fi
  FK="$(sqlite3 "$BACKUP_FILE" 'PRAGMA foreign_key_check;' 2>&1)" || restart_old
  if [[ -n "$FK" ]]; then
    err "foreign_key_check on the backup reported violations:"
    printf '%s\n' "$FK" | head -20 >&2
    restart_old
  fi
  LAST_MIGRATION="$(sqlite3 "$BACKUP_FILE" 'SELECT name FROM schema_migrations ORDER BY name DESC LIMIT 1;' 2>/dev/null || echo unknown)"
  chmod 600 "$BACKUP_FILE"
  log "Backup verified ($(du -h "$BACKUP_FILE" | cut -f1), last migration: ${LAST_MIGRATION:-none})"
  echo "$BACKUP_FILE" > "$RELEASE_DIR/PRE_DEPLOY_BACKUP"

  # shellcheck disable=SC2012
  ls -1t "$BACKUP_DIR"/pre-*.db 2>/dev/null | tail -n +$((KEEP_BACKUPS + 1)) | xargs -r rm -f
elif [[ -L "$ROOT/current" ]]; then
  err "Refusing to deploy without a backup: $ROOT/current exists but no database was found at '${DB_PATH:-<empty>}'"
  exit 1
else
  log "No database at $DB_PATH yet; skipping backup (first install)"
fi

# ---------------------------------------------------------------
# Atomic switch
# ---------------------------------------------------------------
log "Switching $ROOT/current -> $RELEASE_NAME"
ln -sfn "$RELEASE_DIR" "$ROOT/current"

# ---------------------------------------------------------------
# Restart the service
# ---------------------------------------------------------------
log "Restarting cotask-api"
systemctl restart cotask-api.service

if [[ "$CADDY_RELOAD" == "1" ]]; then
  # `caddy validate` above runs as root and provisions loggers, so a brand-new
  # per-site log file is created as root:root — which the caddy service user
  # then cannot open, failing the reload. Re-home any root-owned log files to
  # the caddy user before reloading.
  CADDY_OWNER="$(stat -c '%U:%G' /var/log/caddy 2>/dev/null || echo caddy:caddy)"
  find /var/log/caddy -maxdepth 1 -type f -user root -exec chown "$CADDY_OWNER" {} + 2>/dev/null || true
  log "Reloading caddy"
  systemctl reload caddy.service
fi

# ---------------------------------------------------------------
# Health check
# ---------------------------------------------------------------
log "Waiting for $HEALTH_URL"
for i in 1 2 3 4 5 6 7 8 9 10; do
  if curl -fsS --max-time 3 "$HEALTH_URL" >/dev/null 2>&1; then
    log "Health OK after ${i}s"
    break
  fi
  if [[ $i -eq 10 ]]; then
    err "Health check failed after 10s"
    systemctl --no-pager --lines=20 status cotask-api || true
    err "Do not point current back at an older release if this one ran migrations."
    [[ -n "$BACKUP_FILE" ]] && err "Pre-deploy backup: $BACKUP_FILE (see deploy/README.md, Rollback)"
    exit 1
  fi
  sleep 1
done

# ---------------------------------------------------------------
# Cleanup
# ---------------------------------------------------------------
log "Pruning old releases (keeping $KEEP_RELEASES newest)"
cd "$RELEASES_DIR"
# shellcheck disable=SC2012
ls -1dt */ 2>/dev/null | tail -n +$((KEEP_RELEASES + 1)) | xargs -r rm -rf

rm -f "$TARBALL"

# Self-update from the activated release so a fixed activate.sh ships with the
# next deploy. Runs last so we never overwrite the script we're executing.
SELF_SRC="$RELEASE_DIR/deploy/activate.sh"
SELF_DST="$ROOT/bin/activate.sh"
if [[ -f "$SELF_SRC" ]] && ! cmp -s "$SELF_SRC" "$SELF_DST" 2>/dev/null; then
  log "Updating $SELF_DST from release"
  install -m 755 "$SELF_SRC" "$SELF_DST"
fi

log "Activated $RELEASE_NAME"
log "SHA: $(cat "$RELEASE_DIR/SHA" 2>/dev/null || echo unknown)"
log "Built: $(cat "$RELEASE_DIR/BUILT_AT" 2>/dev/null || echo unknown)"
