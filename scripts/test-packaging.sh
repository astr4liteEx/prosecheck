#!/usr/bin/env bash
# Exercise both Linux archives and both installation paths without publishing.
set -euo pipefail
root=$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd -P)
cd "$root"
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT

# Exercise the tag/pin check without creating a tag.
(
	# shellcheck source=/dev/null
	source .chainkit/package.sh
	pinned=$(sed -n 's/^prosecheck: *\([^ #]*\).*/\1/p' versions)
	package_validate "$pinned" "$pinned" 0
	if package_validate v999999999.0.0 v999999999.0.0 0 2>/dev/null; then
		echo "mismatched release pin was accepted" >&2
		exit 1
	fi
	package_validate v999999999.0.0 v999999999.0.0 1
)

scripts/release.sh --snapshot --output "$tmp/one"
scripts/release.sh --snapshot --output "$tmp/two"
for name in SHA256SUMS prosecheck_snapshot_linux_amd64.tar.gz prosecheck_snapshot_linux_arm64.tar.gz; do
	cmp "$tmp/one/$name" "$tmp/two/$name"
done
(cd "$tmp/one" && sha256sum -c SHA256SUMS)
for arch in amd64 arm64; do
	tar -tzf "$tmp/one/prosecheck_snapshot_linux_$arch.tar.gz" >"$tmp/contents"
	for entry in prosecheck install.sh .chainkit/package.sh README.md LICENSE; do
		grep -Fx "prosecheck_snapshot_linux_$arch/$entry" "$tmp/contents" >/dev/null
	done
done

arch=$(go env GOARCH)
case $arch in amd64 | arm64) ;; *) echo "unsupported test architecture: $arch" >&2; exit 1 ;; esac
mkdir -p "$tmp/unpacked"
tar -xzf "$tmp/one/prosecheck_snapshot_linux_$arch.tar.gz" -C "$tmp/unpacked"
archive="$tmp/unpacked/prosecheck_snapshot_linux_$arch"
bash "$archive/install.sh" --bin-dir "$tmp/archive-bin"
scripts/install.sh --bin-dir "$tmp/source-bin"
expected=$(sed -n 's/^prosecheck: *\([^ #]*\).*/\1/p' versions)
for binary in "$tmp/archive-bin/prosecheck" "$tmp/source-bin/prosecheck"; do
	actual=$("$binary" version)
	kind=$(printf '%s\n' "$actual" | sed -n 's/.*"kind":"\([^"]*\)".*/\1/p')
	got=$(printf '%s\n' "$actual" | sed -n 's/.*"version":"\([^"]*\)".*/\1/p')
	if [ "$kind" != version ] || [ "$got" != "$expected" ]; then
		echo "$binary: expected version record for $expected, got $actual" >&2
		exit 1
	fi
done
