#!/usr/bin/env bash
set -euo pipefail
umask 077

if (($# != 3)); then
  printf 'Usage: ATP_TRANSLATION_SRC=<checkout> %s <multica-ref> <translation-ref> <bundle-dir>\n' "$0" >&2
  exit 2
fi
: "${ATP_TRANSLATION_SRC:?Set ATP_TRANSLATION_SRC to the translation checkout}"

repo=$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)
multica_rev=$(git -C "$repo" rev-parse --verify --end-of-options "$1^{commit}")
translation_rev=$(git -C "$ATP_TRANSLATION_SRC" rev-parse --verify --end-of-options "$2^{commit}")
bundle_dir=$3
if [[ -e "$bundle_dir" || -L "$bundle_dir" ]]; then
  printf 'Bundle path already exists: %s\n' "$bundle_dir" >&2
  exit 1
fi

scratch=$(mktemp -d "$(dirname -- "$bundle_dir")/.atp-web-build.XXXXXXXX")
trap 'rm -rf -- "$scratch"' EXIT
mkdir "$scratch/web" "$scratch/translation" "$scratch/bundle"
git -C "$repo" archive "$multica_rev" | tar -xpf - -C "$scratch/web"
git -C "$ATP_TRANSLATION_SRC" archive "$translation_rev" | tar -xpf - -C "$scratch/translation"

web_version="atp-main-${multica_rev:0:9}"
web_image="atp-china/multica-web:$web_version"
image="$web_image-tr-${translation_rev:0:9}"
web_dockerfile="$scratch/web/Dockerfile.web"
if [[ -n "${ATP_NODE_IMAGE:-}" ]]; then
  if [[ ! "$ATP_NODE_IMAGE" =~ ^[a-zA-Z0-9./:_-]+@sha256:[0-9a-f]{64}$ ]]; then
    printf 'ATP_NODE_IMAGE must reference an image by SHA-256 digest.\n' >&2
    exit 2
  fi
  mirrored_dockerfile="$scratch/web/Dockerfile.release.web"
  sed "s|^FROM node:[^ ]* AS |FROM $ATP_NODE_IMAGE AS |" "$web_dockerfile" > "$mirrored_dockerfile"
  if cmp -s "$web_dockerfile" "$mirrored_dockerfile"; then
    printf 'Web Dockerfile has no Node stages to mirror.\n' >&2
    exit 1
  fi
  web_dockerfile="$mirrored_dockerfile"
fi

docker buildx build --platform linux/amd64 --load -f "$web_dockerfile" \
  --build-arg "NEXT_PUBLIC_APP_VERSION=$web_version" \
  --label "org.opencontainers.image.revision=$multica_rev" \
  -t "$web_image" "$scratch/web"
docker buildx build --platform linux/amd64 --load -f "$scratch/web/deploy/atp/Dockerfile.web" \
  --build-arg "WEB_BASE=$web_image" \
  --label "org.opencontainers.image.revision=$multica_rev" \
  --label "cn.atp.translation.revision=$translation_rev" \
  -t "$image" "$scratch/translation"

image_id=$(docker image inspect --format '{{.Id}}' "$image")
printf '%s\n%s\n' "$image" "$image_id" > "$scratch/bundle/IMAGE"
docker image save "$image" | gzip -1 > "$scratch/bundle/web.tar.gz"
(cd "$scratch/bundle" && shasum -a 256 IMAGE web.tar.gz > SHA256SUMS)

mkdir -- "$bundle_dir"
mv -- "$scratch/bundle/IMAGE" "$scratch/bundle/web.tar.gz" "$scratch/bundle/SHA256SUMS" "$bundle_dir/"
printf 'Built %s (%s) in %s\n' "$image" "$image_id" "$bundle_dir"
