# shellcheck shell=bash
# Sourced by chainkit's shared release and install scripts.
# shellcheck disable=SC2034
package_name=prosecheck
# Release archives use the version without a leading v.
# shellcheck disable=SC2034
package_strip_v=1
# shellcheck disable=SC2034
package_builds=("prosecheck=./cmd/prosecheck")
# shellcheck disable=SC2034
package_files=("README.md=README.md" "LICENSE=LICENSE")

package_validate() {
	local tag=$1 snapshot=$3 pinned
	if [ "$snapshot" = 1 ]; then return; fi
	pinned=$(sed -n 's/^prosecheck: *\([^ #]*\).*/\1/p' versions)
	if [ "$pinned" != "$tag" ]; then
		echo "release.sh: versions says prosecheck: $pinned, but the tag is $tag" >&2
		return 1
	fi
}
