#!/usr/bin/env bash
# Builds the .web-docs folder (the Packer integrations layout) from the rendered
# docs: .web-docs/README.md and .web-docs/components/<type>/<slug>/README.md.
#
# Usage: compile-to-webdocs.sh <rendered docs dir> <web docs dir>
set -euo pipefail

DOCS_DIR="$1"
WEB_DOCS_DIR="$2"
COMPONENTS_DIR="$WEB_DOCS_DIR/components"

component_type() {
  case "$1" in
    builders) echo "builder" ;;
    provisioners) echo "provisioner" ;;
    post-processors) echo "post-processor" ;;
    datasources) echo "data-source" ;;
    *) echo "" ;;
  esac
}

rm -rf "$COMPONENTS_DIR" "$WEB_DOCS_DIR/README.md"
mkdir -p "$COMPONENTS_DIR"
cp "$DOCS_DIR/README.md" "$WEB_DOCS_DIR/README.md"

for dir in "$DOCS_DIR"/*/; do
  folder="$(basename "$dir")"
  type="$(component_type "$folder")"
  [ -n "$type" ] || continue
  for file in "$dir"*.mdx; do
    [ -e "$file" ] || continue
    slug="$(basename "$file" .mdx)"
    out="$COMPONENTS_DIR/$type/$slug"
    mkdir -p "$out"
    # Drop the front matter: the integrations site reads metadata.hcl instead.
    awk 'BEGIN{fm=0} NR==1 && $0=="---"{fm=1; next} fm==1 && $0=="---"{fm=2; next} fm!=1{print}' "$file" \
      | sed '1{/^$/d;}' > "$out/README.md"
  done
done
