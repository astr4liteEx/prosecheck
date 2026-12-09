# shellcheck shell=bash
# Sourced by chainkit's shared release and install scripts.
# shellcheck disable=SC2034
package_name=themis
# shellcheck disable=SC2034
package_builds=("themis=./cmd/themis")
# shellcheck disable=SC2034
package_files=("README.md=README.md" "LICENSE=LICENSE")

package_validate() {
	local tag=$1 snapshot=$3 pinned
	if [ "$snapshot" = 1 ]; then return; fi
	pinned=$(sed -n 's/^themis: *\([^ #]*\).*/\1/p' versions)
	if [ "$pinned" != "$tag" ]; then
		echo "release.sh: versions says themis: $pinned, but the tag is $tag" >&2
		return 1
	fi
}
