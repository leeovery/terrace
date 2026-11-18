//go:build !demo

package cloudbuild

import (
	"github.com/leeovery/terrace/internal/cloud"
	"github.com/leeovery/terrace/internal/cloud/awscloud"
)

// New is AWS.
func New(cfg cloud.Config) (cloud.Cloud, error) {
	c, err := awscloud.New(cfg)
	if err != nil {
		return nil, err
	}
	return c, nil
}
