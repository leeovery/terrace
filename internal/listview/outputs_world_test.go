package listview_test

import (
	"encoding/json/jsontext"

	"github.com/leeovery/terrace/internal/listview"
	"github.com/leeovery/terrace/internal/terragrunt"
)

// frameOutputs are acme-prod/production/api's outputs (output-*): a unit
// at a time, named from the target, two of them sensitive.
func frameOutputs() listview.Outputs {
	units := []struct {
		name    string
		outputs [][2]string
	}{
		{"alb", [][2]string{
			{"arn", `"arn:aws:elasticloadbalancing:eu-west-1:111122223333:loadbalancer/app/acme-prod-api/4f2a9c1e7b3d5a60"`},
			{"dns_name", `"acme-prod-api-1846203917.eu-west-1.elb.amazonaws.com"`},
			{"zone_id", `"Z32O12XQLNTSW2"`},
		}},
		{"bucket", [][2]string{{"arn", `"arn:aws:s3:::acme-prod-api-uploads"`}, {"name", `"acme-prod-api-uploads"`}}},
		{"cache", [][2]string{
			{"auth_token", ""}, {"port", "6379"},
			{"primary_endpoint", `"master.acme-prod-api.x7k2pq.euw1.cache.amazonaws.com"`},
		}},
		{"database", [][2]string{
			{"address", `"acme-prod-api.c9x2k4mzt1qa.eu-west-1.rds.amazonaws.com"`},
			{"password", ""}, {"port", "5432"}, {"security_group_id", `"sg-0a4f9c2e71b3d5806"`},
		}},
		{"dns", [][2]string{{"fqdn", `"api.acme.example"`}, {"zone_id", `"Z04812733KQ1V9F5XHC2R"`}}},
		{"queue", [][2]string{
			{"dlq_url", `"https://sqs.eu-west-1.amazonaws.com/111122223333/acme-prod-jobs-dlq"`},
			{"url", `"https://sqs.eu-west-1.amazonaws.com/111122223333/acme-prod-jobs"`},
		}},
		{"secrets", [][2]string{
			{"db_password_arn", `"arn:aws:secretsmanager:eu-west-1:111122223333:secret:acme-prod-api-db-3fK9xQ"`},
		}},
		{"service", [][2]string{
			{"cluster", `"acme-prod"`}, {"name", `"api"`},
			{"task_role_arn", `"arn:aws:iam::111122223333:role/acme-prod-api-task"`},
		}},
	}
	out := listview.Outputs{Target: "acme-prod/production/api", Region: "eu-west-1"}
	for _, u := range units {
		read := terragrunt.UnitOutputs{Unit: path("acme-prod/production/api/eu-west-1/" + u.name), Outputs: []terragrunt.Output{},
			Status: terragrunt.StatusSucceeded}
		for _, o := range u.outputs {
			read.Outputs = append(read.Outputs, terragrunt.Output{Name: o[0], Sensitive: o[1] == "", Value: jsontext.Value(o[1])})
		}
		out.Units = append(out.Units, listview.UnitOutputs{Name: u.name, UnitOutputs: read})
	}
	return out
}
