#!/usr/bin/env bash
set -euo pipefail

SKIP_DOCS=0
RAW_VERSION=""
CHART_FILE="${CHART_FILE:-charts/drakspire-api/Chart.yaml}"
CHART_SEARCH_ROOT="${CHART_SEARCH_ROOT:-charts}"
TEMPLATE_FILE="${TEMPLATE_FILE:-README.md.gotmpl}"

for arg in "$@"; do
  case "$arg" in
    --skip-docs)
      SKIP_DOCS=1
      ;;
    -*)
      echo "Unknown option: $arg" >&2
      echo "Usage: $0 [--skip-docs] <version>" >&2
      exit 1
      ;;
    *)
      if [ -n "$RAW_VERSION" ]; then
        echo "Error: unexpected extra argument '$arg'" >&2
        echo "Usage: $0 [--skip-docs] <version>" >&2
        exit 1
      fi
      RAW_VERSION="$arg"
      ;;
  esac
done

VERSION="${RAW_VERSION#v}"
if [ -z "$VERSION" ]; then
  echo "Usage: $0 [--skip-docs] <version>" >&2
  exit 1
fi

if [ ! -f "$CHART_FILE" ]; then
  echo "Error: Chart file not found: $CHART_FILE" >&2
  exit 1
fi

TMP_FILE="$(mktemp)"
trap 'rm -f "$TMP_FILE"' EXIT

awk -v ver="$VERSION" '
  /^version:[[:space:]]*/ {
    print "version: " ver
    v_updated++
    next
  }
  /^appVersion:[[:space:]]*/ {
    print "appVersion: \"" ver "\""
    a_updated++
    next
  }
  /image:[[:space:]]*ghcr\.io\/drakonico\/drakspire-api:/ {
    sub(/ghcr\.io\/drakonico\/drakspire-api:[^[:space:]]+/, "ghcr.io/drakonico/drakspire-api:" ver)
    i_updated++
    print
    next
  }
  { print }
  END {
    if (v_updated != 1 || a_updated != 1 || i_updated != 1) {
      printf("Error: expected 1 update each for version (%d), appVersion (%d), artifacthub.io/images (%d)\n", v_updated, a_updated, i_updated) > "/dev/stderr"
      exit 1
    }
  }
' "$CHART_FILE" > "$TMP_FILE"

mv "$TMP_FILE" "$CHART_FILE"
echo "Updated $CHART_FILE to version $VERSION"

if [ "$SKIP_DOCS" -eq 0 ]; then
  if ! command -v helm-docs >/dev/null 2>&1; then
    echo "Error: 'helm-docs' CLI not found on PATH." >&2
    echo "Install it via: go install github.com/norwoodj/helm-docs/cmd/helm-docs@v1.14.2" >&2
    exit 1
  fi
  helm-docs --chart-search-root="$CHART_SEARCH_ROOT" --template-files="$TEMPLATE_FILE"
  echo "Regenerated Helm chart documentation via helm-docs"
fi
