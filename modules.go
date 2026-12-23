package hypercube

import "embed"

// The modules of hypercube's source are compiled in. A module name they
// take is built in; any other name is read from modules/ at run time.
//
//go:embed modules/*.star
var builtinModules embed.FS
