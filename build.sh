# build.sh: installs Go, and the modules go.mod names, in hypercube's layer
# of a harness's root. build.plan runs it, as root in Alpine, where every
# write to the root lands in the layer.
#
# Go comes from its own archive, so it is the version go.mod names, and is
# checked against the hash Go publishes: https://go.dev/dl/
set -eu

version=1.27.5
case $(apk --print-arch) in
aarch64) arch=arm64 sum=6646f0fca41f88090aef3ebbfc2b93a80b33c329f16f8a140302809eea0ebbdb ;;
x86_64) arch=amd64 sum=174b28eaedab04ef98bf14ee72d24122d14f66fcde618c76028b61d9f88fff91 ;;
*)
	echo "no pinned Go for $(apk --print-arch)" >&2
	exit 1
	;;
esac

archive=go$version.linux-$arch.tar.gz
wget -q -O "/tmp/$archive" "https://dl.google.com/go/$archive"
echo "$sum  /tmp/$archive" | sha256sum -c -
tar -xzf "/tmp/$archive" -C /usr/local
rm "/tmp/$archive"
ln -s /usr/local/go/bin/go /usr/local/go/bin/gofmt /usr/bin/

# The build fails here if Go doesn't run in this machine.
go version

# The modules, each checked against go.sum, where AGENTS.plan's GOMODCACHE
# has Go look for them. -modcacherw: Go makes the cache's directories
# read-only, and hypercube couldn't remove the layer to build it again.
GOTOOLCHAIN=local GOPROXY=https://proxy.golang.org GOFLAGS=-modcacherw \
	GOMODCACHE=/usr/local/gomod go mod download
