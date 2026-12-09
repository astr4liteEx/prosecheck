#!/usr/bin/env bash
# Build archives with the shared chainkit implementation.
set -euo pipefail
root=$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd -P)
chainkit=${CHAINKIT_DIR:-"$root/../chainkit"}
exec "$chainkit/scripts/release.sh" --root "$root" "$@"
