package record_test

import (
	"testing"
	"time"

	"github.com/leeovery/terrace/internal/config"
	"github.com/leeovery/terrace/internal/record"
	"github.com/leeovery/terrace/internal/repo"
	"github.com/leeovery/terrace/internal/unit"
)

// For is a repo's records: its folder by the repo's identity, and its plans
// lasting as long as its config's longest, the default's where the config
// doesn't parse.
func TestForIsTheReposRecords(t *testing.T) {
	conf, err := config.Parse([]byte("tier \"production\" {\n  match = [\"acme-prod/**\"]\n  plan_expiry = \"3h\"\n}\n"), "terrace.hcl")
	if err != nil {
		t.Fatal(err)
	}
	id := repo.Identity{Origin: "github.com/acme/infra", Sub: unit.Root()}
	tests := []struct {
		name string
		conf *config.Config
		want time.Duration
	}{
		{"with its config", conf, 3 * time.Hour},
		{"with none that parses", nil, config.DefaultPlanExpiry},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			base := record.Config{Dir: "/state", Host: here}

			got := base.For(id, tt.conf)

			if got.Identity != id || got.LongestPlanExpiry != tt.want || got.Dir != "/state" || got.Host != here {
				t.Errorf("For() = %+v, want the base's, with %+v and %s", got, id, tt.want)
			}
		})
	}
}
