# hypercube

hyper9 VMs for coding harnesses.

hyper9 runs a small Plan 9 VM, with all syscalls answered by its virtual 
kernel.

hypercube includes schematics for VMs built to run harnesses:
- claude: claude code
- dsh: deepseek harness (experimental)
- pi: pi roam (experimental)

The harnesses' built binaries keep the 9 names: `claude9` for claude, `ds9` for dsh, and `pi9` for pi.

```sh
# builds next to h9
$ bin/build hypercube

# builds a binary for claude's machine, named so it doesn't clash
$ SCHEMATIC=claude bin/build hypercube ~/bin/claude9

# assembles the vm for claude
$ hypercube claude assemble

# logs in, storing token in gopass
# and fake token inside the vm
$ hypercube claude login claude

# project directory:
# assembles vm w/ project specifcs.
$ hypercube claude assemble
$ hypercube claude run
```
