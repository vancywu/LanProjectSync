package engine

import (
	"os"
	"strings"
	"sync/atomic"
)

// Diagnostic switches. They exist so a suspected regression can be isolated
// without a rebuild; they are read once at startup and never change behaviour
// of the wire protocol.
var (
	qualityDisabled atomic.Bool
	bindDisabled    atomic.Bool
)

func init() {
	qualityDisabled.Store(strings.EqualFold(strings.TrimSpace(os.Getenv("LPS_MULTIPATH_QUALITY")), "off"))
	bindDisabled.Store(strings.EqualFold(strings.TrimSpace(os.Getenv("LPS_MULTIPATH_BIND")), "off"))
}

func pathQualityEnabled() bool   { return !qualityDisabled.Load() }
func interfaceBindEnabled() bool { return !bindDisabled.Load() }
