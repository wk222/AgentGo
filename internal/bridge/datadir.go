package bridge

import "sync"

var (
	dataDirMu  sync.RWMutex
	dataDirSet string
)

// SetDataDir moves the directory DefaultDataDir reports. A product built on this
// engine (see products/) calls it once at startup, before NewRuntime, so the
// runtime, the host link, the access token and the log file all agree on one
// place instead of sharing the stock AgentGo directory. An empty dir restores
// the default location.
func SetDataDir(dir string) {
	dataDirMu.Lock()
	dataDirSet = dir
	dataDirMu.Unlock()
}

func dataDirOverride() string {
	dataDirMu.RLock()
	defer dataDirMu.RUnlock()
	return dataDirSet
}
