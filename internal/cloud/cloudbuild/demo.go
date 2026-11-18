//go:build demo

package cloudbuild

import (
	"github.com/leeovery/terrace/internal/cloud"
	"github.com/leeovery/terrace/internal/cloud/democloud"
)

// New is the demo world's stand-in.
func New(cfg cloud.Config) (cloud.Cloud, error) {
	c, err := democloud.New(cfg)
	if err != nil {
		return nil, err
	}
	return c, nil
}
