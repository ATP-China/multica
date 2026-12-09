#!/usr/bin/env bash
set -euo pipefail

release_script=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)/release-web.sh
fixture=$(mktemp -d)
trap 'rm -rf -- "$fixture"' EXIT
mkdir "$fixture/bin" "$fixture/bundle" "$fixture/site"
export PATH="$fixture/bin:$PATH"
export OLD_IMAGE=atp-china/multica-web:atp-main-111111111-tr-333333333
export NEW_IMAGE=atp-china/multica-web:atp-main-222222222-tr-333333333
export OLD_ID=sha256:1111111111111111111111111111111111111111111111111111111111111111
export NEW_ID=sha256:2222222222222222222222222222222222222222222222222222222222222222

cd "$fixture/site"
cat > compose.sh <<EOF
#!/usr/bin/env bash
export ATP_WEB_IMAGE=$OLD_IMAGE
case \$1 in
  config)
    if [[ \$2 == --images ]]; then printf '%s\\n' backend postgres "\$ATP_WEB_IMAGE" "\$ATP_WEB_IMAGE"; fi
    ;;
  port)
    if [[ \$2 == frontend ]]; then echo 127.0.0.1:3000; else echo 127.0.0.1:8080; fi
    ;;
  ps) printf '%s\\n' "\$3" ;;
  up)
    [[ "\$*" == 'up -d --no-deps --pull never frontend translate' ]] || exit 98
    printf '%s\\n' "\$ATP_WEB_IMAGE" | tee running >> recreates
    ;;
  *) exit 99 ;;
esac
EOF
chmod +x compose.sh
cp compose.sh original

cat > "$fixture/bin/docker" <<'EOF'
#!/usr/bin/env bash
set -euo pipefail
if [[ $1 == image && $2 == load ]]; then
  touch imported
elif [[ $1 == image && $2 == inspect ]]; then
  case $5 in
    "$OLD_IMAGE") echo "$OLD_ID" ;;
    "$NEW_IMAGE")
      [[ -f imported ]] || exit 1
      if [[ $4 == *Architecture* ]]; then echo "$NEW_ID linux/amd64"; else echo "$NEW_ID"; fi
      ;;
    *) exit 99 ;;
  esac
elif [[ $1 == inspect ]]; then
  case $6 in
    frontend|translate)
      running=$(cat running)
      if [[ "$running" == "$OLD_IMAGE" ]]; then id=$OLD_ID; else id=$NEW_ID; fi
      echo "$running $id"
      ;;
    backend|postgres) printf '%s started-before-release\n' "${@:6}" ;;
    *) exit 99 ;;
  esac
else
  exit 99
fi
EOF
cat > "$fixture/bin/curl" <<'EOF'
#!/usr/bin/env bash
case ${!#} in
  */login) printf 200 ;;
  */readyz) echo '{"checks":{"db":"ok","migrations":"ok"}}' ;;
  */healthz)
    if [[ -f fail-candidate && "$(cat running)" == "$NEW_IMAGE" ]]; then exit 22; fi
    echo '{"status":"ok"}'
    ;;
  *) exit 99 ;;
esac
EOF
printf '#!/usr/bin/env bash\nexit 0\n' > "$fixture/bin/flock"
cp "$fixture/bin/flock" "$fixture/bin/sleep"
chmod +x "$fixture/bin/"*

printf '%s\n%s\n' "$NEW_IMAGE" "$NEW_ID" > "$fixture/bundle/IMAGE"
printf 'archive\n' > "$fixture/bundle/web.tar.gz"
(cd "$fixture/bundle" && sha256sum IMAGE web.tar.gz > SHA256SUMS)
printf '%s\n' "$OLD_IMAGE" > running
release() { bash "$release_script" "$fixture/bundle" https://board.example.test; }

printf 'corrupt\n' >> "$fixture/bundle/web.tar.gz"
if release; then
  printf 'Corrupt archive unexpectedly accepted.\n' >&2
  exit 1
fi
[[ ! -e imported && ! -e recreates ]]
printf 'archive\n' > "$fixture/bundle/web.tar.gz"

touch fail-candidate
if release; then
  printf 'Unhealthy candidate unexpectedly published.\n' >&2
  exit 1
fi
cmp -s original compose.sh
cmp -s recreates <(printf '%s\n%s\n' "$NEW_IMAGE" "$OLD_IMAGE")
grep -Fq 'Rolled back to' backups/*/release.txt

rm fail-candidate
release
grep -Fq "$NEW_IMAGE" compose.sh
[[ "$(cat running)" == "$NEW_IMAGE" ]]
cmp -s recreates <(printf '%s\n%s\n%s\n' "$NEW_IMAGE" "$OLD_IMAGE" "$NEW_IMAGE")
release
[[ "$(wc -l < recreates)" -eq 3 ]]

cp original compose.sh
if release; then
  printf 'A stale Compose entry was treated as a completed release.\n' >&2
  exit 1
fi
[[ "$(wc -l < recreates)" -eq 3 ]]
printf 'Bundle rejection, rollback, cutover, safe rerun and stale entry detection passed.\n'
