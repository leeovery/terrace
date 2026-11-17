package record

import (
	"os"
	"strings"

	"github.com/leeovery/terrace/internal/seam"
)

// thisHost is the machine this process runs on: its name, and its boot where
// the system says.
func thisHost() seam.Host {
	name, err := os.Hostname()
	if err != nil {
		name = ""
	}
	return seam.Host{Name: name, Boot: strings.TrimSpace(bootID())}
}
