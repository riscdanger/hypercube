# build.sh: installs Claude Code in claude9's layer. build.plan runs it, as
# root in Alpine, where every write to the root lands in the layer.
#
# Claude Code comes from its apk repository, as its setup guide has it:
# https://code.claude.com/docs/en/setup#install-with-linux-package-managers
set -eu

# The repository's signing key, checked against the hash the guide gives
# before apk trusts it.
key=claude-code.rsa.pub
wget -q -O "/tmp/$key" "https://downloads.claude.ai/keys/$key"
echo "395759c1f7449ef4cdef305a42e820f3c766d6090d142634ebdb049f113168b6  /tmp/$key" | sha256sum -c -
mv "/tmp/$key" "/etc/apk/keys/$key"

# The stable channel. `bin/run hypercube build -f claude9` installs its newest.
echo https://downloads.claude.ai/claude-code/apk/stable >> /etc/apk/repositories

# bash is the shell Claude Code runs its commands in, and git what it reads
# a repository with.
apk add --no-cache bash git claude-code

# The build fails here if Claude Code doesn't run in this machine.
claude --version
