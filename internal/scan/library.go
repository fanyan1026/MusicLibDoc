package scan

import "sync"


type albumLoc struct {
	dir    string
	single bool
}

var (
	albumLocMu  sync.Mutex
	albumLocIdx map[string]albumLoc
	albumLocVer uint64
)

