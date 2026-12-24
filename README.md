# hypercube

hyper9 VMs for coding harnesses.

hyper9 runs a small Plan 9 VM, with all syscalls answered by its virtual 
kernel.

hypercube includes schematics for VMs built to run harnesses:
- claude9: claude code
- ds9: deepseek harness (experimental)
- pi9: pi roam (experimental)

```sh
# builds next to h9
$ bin/build hypercube

# assembles the vm for claude9
$ hypercube claude9 assemble

# logs in, storing token in gopass
# and fake token inside the vm
$ hypercube claude9 login claude

# project directory:
# assembles vm w/ project specifcs.
$ hypercube claude9 assemble
$ hypercube claude9 run
```
