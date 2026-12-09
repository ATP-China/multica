#!/usr/bin/env bash
set -euo pipefail
umask 077

: "${ATP_RELEASE_REPO:?Set ATP_RELEASE_REPO to the dedicated build checkout}"
: "${ATP_RELEASE_DIR:?Set ATP_RELEASE_DIR to the private release directory}"
: "${ATP_TRANSLATION_SRC:?Set ATP_TRANSLATION_SRC to the translation checkout}"
: "${ATP_TRANSLATION_REF:?Set ATP_TRANSLATION_REF to the approved translation commit}"

repo=$(cd "$ATP_RELEASE_REPO" && pwd)
release_dir=$(cd "$ATP_RELEASE_DIR" && pwd)
tag=$(curl -fsSL --max-time 30 https://api.github.com/repos/multica-ai/multica/releases/latest |
  jq -er 'select(.draft == false and .prerelease == false) | .tag_name')
if [[ ! "$tag" =~ ^v[0-9]+\.[0-9]+\.[0-9]+$ ]]; then
  printf 'Unexpected upstream release tag: %s\n' "$tag" >&2
  exit 1
fi

lock="$release_dir/.sync.lock"
if ! mkdir "$lock"; then
  printf 'The release directory is locked: %s\n' "$release_dir" >&2
  exit 1
fi
scratch=''
cleanup() {
  if [[ -n "$scratch" ]]; then
    if [[ -f "$scratch/source/.git" ]]; then
      git -C "$repo" worktree remove --force "$scratch/source" || return 1
    fi
    rm -rf -- "$scratch"
  fi
  rmdir -- "$lock"
}
trap cleanup EXIT
trap 'exit 130' INT
trap 'exit 143' TERM

destination="$release_dir/$tag"
if [[ -f "$destination/SHA256SUMS" ]]; then
  printf 'UP_TO_DATE %s %s\n' "$tag" "$destination"
  exit 0
fi
if [[ -e "$destination" || -L "$destination" ]]; then
  printf 'Release path exists without a build manifest: %s\n' "$destination" >&2
  exit 1
fi

if [[ "$(git -C "$repo" branch --show-current)" != main || -n "$(git -C "$repo" status --porcelain)" ]]; then
  printf 'The dedicated checkout must be on a clean main branch.\n' >&2
  exit 1
fi
export GIT_TERMINAL_PROMPT=0
git -C "$repo" fetch --no-tags upstream "refs/tags/$tag:refs/tags/$tag" >&2
official=$(git -C "$repo" rev-parse "refs/tags/$tag^{commit}")
if ! git -C "$repo" merge-base --is-ancestor "$official" HEAD; then
  git -C "$repo" merge --ff-only "$official" >&2
fi
git -C "$repo" fetch --no-tags origin refs/heads/atp/main:refs/remotes/origin/atp/main >&2
translation=$(git -C "$ATP_TRANSLATION_SRC" rev-parse --verify --end-of-options "$ATP_TRANSLATION_REF^{commit}")

scratch=$(mktemp -d "$release_dir/.build.XXXXXXXX")
source="$scratch/source"
git -C "$repo" worktree add --detach "$source" refs/remotes/origin/atp/main >&2
if ! git -C "$source" merge --no-ff -m "chore(sync): 同步官方 $tag" "$official" >&2; then
  conflicts=$(git -C "$source" diff --name-only --diff-filter=U)
  if [[ -n "$conflicts" ]]; then
    printf 'CONFLICT %s\n%s\n' "$tag" "$conflicts"
    exit 3
  fi
  exit 1
fi

revision=$(git -C "$source" rev-parse HEAD)
git -C "$source" diff --check "$official" HEAD >&2
bash "$source/deploy/atp/release-web.test.sh" >&2

bundle="$scratch/bundle"
mkdir "$bundle"
version="atp-main-${revision:0:9}"
backend="atp-china/multica-backend:$version"
docker buildx build --platform linux/amd64 --load --build-arg "VERSION=$version" \
  --build-arg "COMMIT=$revision" --label "org.opencontainers.image.revision=$revision" \
  -t "$backend" "$source" >&2
docker run --rm --platform linux/amd64 --network none --entrypoint /app/multica "$backend" --version >&2
backend_id=$(docker image inspect --format '{{.Id}}' "$backend")
docker image save "$backend" | gzip -1 > "$bundle/backend.tar.gz"
bash "$source/deploy/atp/build-web.sh" "$revision" "$translation" "$bundle/web" >&2

printf 'release=%s\nupstream=%s\nmultica=%s\ntranslation=%s\nbackend=%s\nbackend_id=%s\n' \
  "$tag" "$official" "$revision" "$translation" "$backend" "$backend_id" > "$bundle/RELEASE"
(cd "$bundle" && shasum -a 256 RELEASE backend.tar.gz web/IMAGE web/web.tar.gz > SHA256SUMS)
git -C "$source" push origin HEAD:refs/heads/atp/main >&2
mv -- "$bundle" "$destination"
printf 'BUILT %s %s %s\n' "$tag" "$revision" "$destination"
