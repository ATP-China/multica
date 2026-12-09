#!/usr/bin/env bash
set -euo pipefail
umask 077

fail() {
  printf '%s\n' "$*" >&2
  exit 1
}

if (($# != 2)); then
  printf 'Run from the deployment directory. Usage: %s <bundle-dir> <web-origin>\n' "$0" >&2
  exit 2
fi

bundle=$(cd "$1" && pwd)
origin=${2%/}
[[ "$origin" =~ ^https?://[a-zA-Z0-9.:-]+$ ]] || fail "Specify a Web origin, without a path."
current=./compose.sh
[[ -x "$current" ]] || fail "Run beside the active compose.sh."

exec 9>>.atp-release.lock
flock -n 9 || fail "Another ATP release holds the deployment lock."

(cd "$bundle" && sha256sum IMAGE web.tar.gz | cmp -s - SHA256SUMS) || fail "Bundle checksum mismatch."
{
  IFS= read -r image
  IFS= read -r image_id
} < "$bundle/IMAGE"
[[ "$image" =~ ^atp-china/multica-web:atp-main-[0-9a-f]{9}-tr-[0-9a-f]{9}$ &&
   "$image_id" =~ ^sha256:[0-9a-f]{64}$ ]] || fail "Invalid ATP image metadata."

container_image() {
  local container
  container=$("$1" ps -q "$2") && [[ -n "$container" ]] &&
    docker inspect --type container --format '{{.Config.Image}} {{.Image}}' "$container"
}

preserved_instances() {
  local backend postgres
  backend=$("$1" ps -q backend) && postgres=$("$1" ps -q postgres) &&
    [[ -n "$backend" && -n "$postgres" ]] &&
    docker inspect --type container --format '{{.Id}} {{.State.StartedAt}}' "$backend" "$postgres"
}

web_ready() {
  local url=$1 reply
  [[ "$(curl -fsS --max-time 3 -o /dev/null -w '%{http_code}' "$url/login")" == 200 ]] &&
    reply=$(curl -fsS --max-time 3 "$url/api/atp-translate/healthz") &&
    python3 -c 'import json, sys; sys.exit(json.load(sys.stdin).get("status") != "ok")' <<< "$reply"
}

backend_ready() {
  local reply
  reply=$(curl -fsS --max-time 3 "$backend_url/readyz") &&
    python3 -c 'import json, sys; c = json.load(sys.stdin)["checks"]; sys.exit(c.get("db") != "ok" or c.get("migrations") != "ok")' <<< "$reply"
}

wait_web() {
  local compose=$1 expected=$2 attempt
  for ((attempt = 0; attempt < 30; attempt++)); do
    if [[ "$(container_image "$compose" frontend)" == "$expected" &&
          "$(container_image "$compose" translate)" == "$expected" ]] &&
       web_ready "$frontend_url" && web_ready "$origin"; then
      return 0
    fi
    sleep 1
  done
  return 1
}

"$current" config --quiet
current_images=$("$current" config --images | sort)
frontend_url="http://$("$current" port frontend 3000)"
backend_url="http://$("$current" port backend 8080)"
old=$(container_image "$current" frontend) &&
  [[ "$(container_image "$current" translate)" == "$old" ]] ||
  fail "Frontend and translator must be running the same image."
read -r old_image old_id <<< "$old"
[[ "$(grep -Fxc "$old_image" <<< "$current_images")" -eq 2 ]] ||
  fail "The active Compose entry does not match the running Web images."
[[ "$(docker image inspect --format '{{.Id}}' "$old_image")" == "$old_id" ]] ||
  fail "The rollback tag does not match the running image."
web_ready "$frontend_url" && web_ready "$origin" && backend_ready || fail "Current deployment is unhealthy."

if [[ "$old" == "$image $image_id" ]]; then
  printf '%s is already running and healthy.\n' "$image"
  exit 0
fi

if cached_id=$(docker image inspect --format '{{.Id}}' "$image" 2>/dev/null); then
  [[ "$cached_id" == "$image_id" ]] || fail "Existing candidate tag points to another image."
else
  docker image load --input "$bundle/web.tar.gz"
fi
candidate_identity=$(docker image inspect --format '{{.Id}} {{.Os}}/{{.Architecture}}' "$image")
[[ "$candidate_identity" == "$image_id linux/amd64" ]] || fail "Candidate image ID or platform mismatch."

mkdir -p backups
backup=$(mktemp -d backups/atp-web-XXXXXXXX)
cp -p "$current" "$backup/compose.sh"
printf '%s\n' "$current_images" > "$backup/images.before"
preserved_instances "$current" > "$backup/instances.before"
[[ "$(wc -l < "$backup/instances.before")" -eq 2 ]] || fail "Expected one backend and one PostgreSQL instance."
printf '%s\nPrevious %s\nCandidate %s %s\nOrigin %s\n' "$(date +'%Y-%m-%dT%H:%M:%S%z')" \
  "$old" "$image" "$image_id" "$origin" > "$backup/release.txt"

candidate=$(mktemp .compose-web-XXXXXXXX)
recreate_started=false
finish() {
  local result=$?
  trap - EXIT
  if [[ "$recreate_started" == true && -f "$candidate" ]]; then
    printf 'Cutover failed. Restoring %s. Backup: %s\n' "$old_image" "$backup" >&2
    if "$current" up -d --no-deps --pull never frontend translate &&
       wait_web "$current" "$old" && backend_ready &&
       preserved_instances "$current" | cmp -s - "$backup/instances.before"; then
      printf 'Previous frontend and translator restored.\n' >&2
      printf 'Rolled back to %s\n' "$old" >> "$backup/release.txt"
    else
      printf 'Automatic recovery could not be verified. Backup: %s\n' "$backup" >&2
      printf 'Recovery unverified for %s\n' "$old" >> "$backup/release.txt"
    fi
  fi
  rm -f -- "$candidate"
  exit "$result"
}
trap finish EXIT
trap 'exit 130' INT
trap 'exit 143' TERM

cp -p "$current" "$candidate"
python3 - "$current" "$candidate" "$old_image" "$image" <<'PY'
from pathlib import Path
import sys

current, candidate, old, new = sys.argv[1:]
text = Path(current).read_text()
if text.count(old) != 1:
    sys.exit("The active image must appear exactly once in compose.sh.")
Path(candidate).write_text(text.replace(old, new))
PY
candidate="./$candidate"
"$candidate" config --quiet
"$candidate" config --images | sort > "$backup/images.after"
grep -Fxv "$old_image" "$backup/images.before" | cmp -s - <(
  grep -Fxv "$image" "$backup/images.after"
) || fail "Candidate changes other images."
[[ "$(grep -Fxc "$image" "$backup/images.after")" -eq 2 ]] ||
  fail "Expected the Web image exactly twice in Compose."

recreate_started=true
"$candidate" up -d --no-deps --pull never frontend translate
wait_web "$candidate" "$image $image_id" && backend_ready ||
  fail "Candidate failed its production health checks."
preserved_instances "$candidate" | cmp -s - "$backup/instances.before" ||
  fail "Backend or PostgreSQL instance changed during cutover."
printf 'Candidate health and preserved instances verified.\n' >> "$backup/release.txt"
mv -f -- "$candidate" "$current"
printf 'Released %s (%s). Rollback entry: %s/compose.sh\n' "$image" "$image_id" "$backup"
