package awscloud

import (
	"net/url"
	"testing"

	"github.com/leeovery/terrace/internal/cloud"
)

func TestActionsMatchAsIAMMatchesThem(t *testing.T) {
	tests := []struct {
		pattern, action string
		want            bool
	}{
		{"*", "rds:DeleteDBInstance", true},
		{"rds:*", "rds:DeleteDBInstance", true},
		{"RDS:delete*", "rds:DeleteDBInstance", true},
		{"rds:Delete?BInstance", "rds:DeleteDBInstance", true},
		{"*:Delete*", "s3:DeleteBucket", true},
		{"rds:Delete", "rds:DeleteDBInstance", false},
		{"rds:Describe*", "rds:DeleteDBInstance", false},
		{"s3:*", "rds:DeleteDBInstance", false},
		{"rds:*Instance", "rds:DeleteDBCluster", false},
		{"", "rds:DeleteDBInstance", false},
	}
	for _, tt := range tests {
		t.Run(tt.pattern, func(t *testing.T) {
			if got := actionMatches(tt.pattern, tt.action); got != tt.want {
				t.Errorf("actionMatches(%q, %q) = %t, want %t", tt.pattern, tt.action, got, tt.want)
			}
		})
	}
}

func TestWhichStatementsAreScopedGrants(t *testing.T) {
	const next cloud.ARN = "arn:aws:iam::111122223333:role/Deployer"
	tests := []struct {
		name      string
		statement string
		want      bool
	}{
		{"a delete on *, which the simulator decides", `{"Effect":"Allow","Action":"rds:DeleteDBInstance","Resource":"*"}`, false},
		{"a delete on a pattern", `{"Effect":"Allow","Action":"rds:DeleteDBInstance","Resource":"arn:aws:rds:*:*:db:prod-*"}`, true},
		{"a delete on * and a pattern", `{"Effect":"Allow","Action":"rds:DeleteDBInstance","Resource":["*","arn:aws:rds:*:*:db:prod-*"]}`, true},
		{"a delete on every resource but one", `{"Effect":"Allow","Action":"rds:DeleteDBInstance","NotResource":"arn:aws:rds:*:*:db:prod"}`, true},
		{"a delete with no resource named", `{"Effect":"Allow","Action":"rds:DeleteDBInstance"}`, true},
		{"a delete denied", `{"Effect":"Deny","Action":"rds:DeleteDBInstance","Resource":"arn:aws:rds:*:*:db:prod-*"}`, false},
		{"a read on a pattern", `{"Effect":"Allow","Action":"rds:Describe*","Resource":"arn:aws:rds:*:*:db:prod-*"}`, false},
		{"every action but a delete's service", `{"Effect":"Allow","NotAction":["rds:*","s3:*"],"Resource":"arn:aws:s3:::acme"}`, true},
		{"every action but every delete and assuming roles", `{"Effect":"Allow","NotAction":["*:Delete*","kms:ScheduleKeyDeletion","sts:*"],"Resource":"arn:aws:s3:::acme"}`, false},
		{"the next role alone", `{"Effect":"Allow","Action":"sts:AssumeRole","Resource":"arn:aws:iam::111122223333:role/Deployer"}`, false},
		{"the next role and another", `{"Effect":"Allow","Action":"sts:AssumeRole","Resource":["arn:aws:iam::111122223333:role/Deployer","arn:aws:iam::111122223333:role/Admin"]}`, true},
		{"roles matching a pattern", `{"Effect":"Allow","Action":"sts:*","Resource":"arn:aws:iam::111122223333:role/Admin*"}`, true},
		{"the next role and a delete, on it", `{"Effect":"Allow","Action":["sts:AssumeRole","s3:DeleteBucket"],"Resource":"arn:aws:iam::111122223333:role/Deployer"}`, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p, err := parsePolicy("test", url.PathEscape(`{"Statement":`+tt.statement+`}`))
			if err != nil {
				t.Fatal(err)
			}

			if got := p.scopedGrant(next); got != tt.want {
				t.Errorf("scopedGrant() of %s = %t, want %t", tt.statement, got, tt.want)
			}
		})
	}
}

func TestAPolicyThatWontParseIsAnError(t *testing.T) {
	for _, document := range []string{`{"Statement":`, `{"Version":"2012-10-17"}`, `{"Statement":[{"Action":7}]}`, "%zz"} {
		t.Run(document, func(t *testing.T) {
			if _, err := parsePolicy("test", document); err == nil {
				t.Errorf("parsePolicy(%q) error = nil, want one", document)
			}
		})
	}
}

func FuzzParsePolicy(f *testing.F) {
	for _, seed := range []string{
		`{"Version":"2012-10-17","Statement":{"Effect":"Allow","Action":"*","Resource":"*"}}`,
		`{"Statement":[{"Effect":"Allow","NotAction":["iam:*"],"NotResource":"arn:aws:s3:::acme"}]}`,
		`%7B%22Statement%22%3A%5B%5D%7D`,
		`{"Statement":null}`,
	} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, document string) {
		p, err := parsePolicy("fuzz", document)
		if err != nil {
			return
		}
		_ = p.scopedGrant("arn:aws:iam::111122223333:role/Deployer") // never panics
	})
}
