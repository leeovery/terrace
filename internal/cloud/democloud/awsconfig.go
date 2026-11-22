package democloud

import (
	"bufio"
	"slices"
	"strings"

	"github.com/leeovery/terrace/internal/account"
	"github.com/leeovery/terrace/internal/cloud"
	"github.com/leeovery/terrace/internal/config"
)

// awsConfig is an AWS config file's sections, each its keys, by the
// section's header: "profile acme-prod", "default", "sso-session acme".
// It reads the shape the demo world writes, never the SDK's every rule.
type awsConfig map[string]map[string]string

func parseAWSConfig(text string) awsConfig {
	c := awsConfig{}
	var section map[string]string
	scanner := bufio.NewScanner(strings.NewReader(text))
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		switch {
		case line == "" || strings.HasPrefix(line, "#") || strings.HasPrefix(line, ";"):
		case strings.HasPrefix(line, "[") && strings.HasSuffix(line, "]"):
			header := strings.Join(strings.Fields(line[1:len(line)-1]), " ")
			section = map[string]string{}
			c[header] = section
		case section != nil:
			if key, value, ok := strings.Cut(line, "="); ok {
				section[strings.TrimSpace(key)] = strings.TrimSpace(value)
			}
		}
	}
	return c
}

// profileNames are the profiles the config names, in order.
func (c awsConfig) profileNames() []config.ProfileName {
	var names []config.ProfileName
	for header := range c {
		if name, ok := strings.CutPrefix(header, "profile "); ok {
			names = append(names, config.ProfileName(name))
		}
	}
	slices.Sort(names)
	return names
}

// profile is the named profile, and false where the config has none.
func (c awsConfig) profile(name config.ProfileName) (cloud.Profile, bool) {
	keys, ok := c["profile "+string(name)]
	if !ok && name == "default" {
		keys, ok = c["default"]
	}
	if !ok {
		return cloud.Profile{}, false
	}
	p := cloud.Profile{Name: name, Region: cloud.Region(keys["region"]), RoleARN: cloud.ARN(keys["role_arn"])}
	session, legacy := keys["sso_session"], keys["sso_start_url"]
	if session == "" && legacy == "" {
		return p, true
	}
	ic := &cloud.IdentityCenter{
		Profile:   name,
		StartURL:  legacy,
		Region:    cloud.Region(keys["sso_region"]),
		AccountID: account.ID(keys["sso_account_id"]),
		RoleName:  keys["sso_role_name"],
	}
	if session != "" {
		s := c["sso-session "+session]
		ic.Session, ic.StartURL, ic.Region = session, s["sso_start_url"], cloud.Region(s["sso_region"])
	}
	p.IdentityCenter = ic
	return p, true
}
