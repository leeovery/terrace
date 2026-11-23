package seamtest

import (
	"encoding/json/jsontext"
	"time"

	"github.com/leeovery/terrace/internal/config"
	"github.com/leeovery/terrace/internal/seam"
	"github.com/leeovery/terrace/internal/unit"
)

// k7f2's world: the agent's apply of acme-prod/production, its 40 units in
// eu-west-1, planned from 14:00, clicked at 14:10 and signed in at 14:11,
// round 1 applied by 14:24, data/etl planned again, approved at 14:25 and
// done at 14:26.
const (
	K7F2Code   = seam.Code("k7f2")
	k7f2Target = "acme-prod/production"
	region     = "eu-west-1"
)

// The moments k7f2's frames are drawn at.
var (
	// K7F2Planning is 1m 22s into its plan (plan-*).
	K7F2Planning = At(14, 1, 22)
	// K7F2Applying is 6m 41s into its apply (apply-*, ctrlc-*, short-*,
	// watch-join-*).
	K7F2Applying = At(14, 17, 41)
	// K7F2Detached is when d at the Ctrl-C question detaches (detached-*).
	K7F2Detached = At(14, 17, 0)
	// K7F2Round2Planning is 13m 41s into its apply, round 2 planning
	// (round2-plan-*).
	K7F2Round2Planning = At(14, 24, 41)
	// K7F2Failed is the failure's close (failure-*).
	K7F2Failed = At(14, 22, 4)
	// K7F2Asking is while its question waits, the agent's note in
	// (summary-*); K7F2DetachedWaiting is when d at Ctrl-C's question there
	// detaches (detached-waiting-*).
	K7F2Asking          = At(14, 9, 0)
	K7F2DetachedWaiting = At(14, 5, 0)
)

// k7f2Shown is when its summaries are drawn: round 1's as its question
// waits, round 2's as it's approved.
var k7f2Shown = map[int]time.Time{1: At(14, 10, 0), 2: At(14, 25, 0)}

var k7f2Started = At(14, 0, 0)

// k7f2Waves are acme-prod/production's units by the layer of the
// dependency graph each sits in, which is the run's order.
var k7f2Waves = [][]string{
	{"platform/vpc", "platform/kms", "platform/logs", "platform/dns", "platform/ecr", "ops/budgets", "ops/sns", "auth/secrets"},
	{"platform/endpoints", "platform/cluster", "api/secrets", "web/certs", "web/waf", "data/bucket", "auth/pool", "auth/dns", "ops/iam"},
	{"platform/nodes", "api/database", "api/cache", "api/queue", "data/stream", "data/database", "web/bucket", "auth/lambda", "api/bucket"},
	{"api/service", "api/alb", "data/warehouse", "data/etl", "web/cdn", "data/catalog", "data/backups", "auth/alarms"},
	{"api/dns", "web/service", "web/dns", "data/alarms", "ops/alarms", "ops/dashboards"},
}

func k7f2Names() []string {
	var out []string
	for _, w := range k7f2Waves {
		out = append(out, w...)
	}
	return out
}

// k7f2Path is a unit of k7f2's path from the repo's root.
func k7f2Path(name string) unit.Path {
	return path(k7f2Target + "/" + region + "/" + name)
}

// k7f2Plan is each unit with changes, and its changes.
func k7f2Plan() map[string][]seam.Change {
	db := change(seam.ChangeKindReplace, "aws_db_instance.main")
	db.Why = "replace_because_cannot_update"
	db.Attributes = []seam.Attribute{
		{Name: "engine_version", Before: jsontext.Value(`"15.4"`), After: jsontext.Value(`"16.1"`), Why: seam.AttributeWhyForcesReplacement},
		{Name: "parameter_group_name", Before: jsontext.Value(`"acme-prod-api-pg15"`), After: jsontext.Value(`"acme-prod-api-pg16"`)},
		{Name: "arn", Before: jsontext.Value(`"arn:aws:rds:eu-west-1:111122223333:db:acme-prod-api"`), KnownAfterApply: true},
		{Name: "endpoint", Before: jsontext.Value(`"acme-prod-api.c9x2k4mzt1qa.eu-west-1.rds.amazonaws.com:5432"`), KnownAfterApply: true},
	}
	sg := update("aws_security_group.db")
	sg.Attributes = []seam.Attribute{{Name: "ingress", Why: seam.AttributeWhyDrift}}
	return map[string][]seam.Change{
		"platform/endpoints": {add("aws_vpc_endpoint.ssm"), add("aws_vpc_endpoint.ssmmessages")},
		"platform/cluster":   {update("aws_eks_cluster.main", "enabled_cluster_log_types")},
		"platform/nodes":     {update("aws_eks_node_group.general", "scaling_config"), update("aws_eks_node_group.spot", "scaling_config")},
		"platform/ecr":       {add("aws_ecr_repository.worker")},
		"api/database":       {db, sg, update("aws_iam_role_policy.snapshot_export", "policy"), add("aws_db_parameter_group.pg16")},
		"api/cache":          {update("aws_elasticache_replication_group.main", "engine_version")},
		"api/queue":          {add("aws_sqs_queue.jobs"), add("aws_sqs_queue.jobs_dlq")},
		"api/service":        {update("aws_ecs_service.api", "desired_count"), update("aws_appautoscaling_policy.cpu", "target_value")},
		"api/alb":            {destroy("aws_lb_listener_rule.legacy_redirect"), update("aws_lb_listener.https", "ssl_policy")},
		"api/dns":            {destroy("aws_route53_record.old_api"), add("aws_route53_record.api_v2")},
		"web/bucket":         {update("aws_s3_bucket_lifecycle_configuration.assets", "rule")},
		"web/cdn":            {update("aws_cloudfront_distribution.main", "default_cache_behavior", "price_class")},
		"web/service":        {update("aws_ecs_service.web", "task_definition")},
		"web/dns":            {update("aws_route53_record.www", "alias")},
		"data/stream":        {add("aws_kinesis_stream.events"), add("aws_iam_role.firehose"), add("aws_kinesis_firehose_delivery_stream.events")},
		"data/etl":           {add("aws_glue_job.events"), add("aws_glue_trigger.hourly")},
		"data/warehouse":     {update("aws_redshift_cluster.main", "number_of_nodes")},
		"data/bucket":        {update("aws_s3_bucket_policy.raw", "policy"), change(seam.ChangeKindImport, "aws_s3_bucket.logs")},
		"data/alarms": {
			add("aws_cloudwatch_metric_alarm.stream_lag"), add("aws_cloudwatch_metric_alarm.etl_failures"),
			add("aws_cloudwatch_metric_alarm.warehouse_cpu"), add("aws_cloudwatch_metric_alarm.warehouse_disk"),
		},
		"auth/pool":   {update("aws_cognito_user_pool.main", "password_policy")},
		"auth/lambda": {update("aws_lambda_function.pre_signup", "runtime", "source_code_hash")},
		"ops/iam":     {update("aws_iam_role.deploy", "max_session_duration"), update("aws_iam_role_policy.deploy", "policy")},
		"ops/sns":     {add("aws_sns_topic.oncall")},
		"ops/alarms":  {update("aws_cloudwatch_metric_alarm.api_5xx", "threshold")},
	}
}

// k7f2Waits is the unit planned against mock outputs, and whose.
var k7f2Waits = map[string]string{"data/etl": "data/stream"}

// The plan: units planned by 1m 22s in the order they finished, the units
// planning then, with their last line and when it came, and the units
// planned after.
var (
	k7f2Planned = []timed{
		t("ops/sns", 4.1), t("platform/vpc", 4.4), t("platform/ecr", 5.3), t("platform/kms", 5.6),
		t("ops/budgets", 3.2), t("auth/secrets", 3.9), t("platform/logs", 6.0), t("platform/dns", 6.8),
		t("auth/pool", 6.1), t("data/bucket", 7.2), t("web/certs", 4.6), t("api/secrets", 3.8),
		t("auth/dns", 5.0), t("web/waf", 8.3), t("ops/iam", 8.8), t("platform/cluster", 12.4),
		t("platform/endpoints", 9.7), t("api/bucket", 4.2), t("web/bucket", 5.5), t("api/queue", 6.3),
		t("data/database", 11.0), t("auth/lambda", 7.9), t("api/cache", 9.1), t("data/stream", 10.6),
		t("platform/nodes", 14.8), t("api/database", 18.2), t("data/catalog", 5.1), t("auth/alarms", 4.0),
		t("api/alb", 8.4), t("data/backups", 6.6), t("data/etl", 9.8),
	}
	k7f2PlanningUnits = []running{
		{"web/cdn", At(14, 0, 43), "aws_cloudfront_distribution.main: Refreshing state... [id=E2Q4M8ZK1XW7PL]", At(14, 0, 44)},
		{"data/warehouse", At(14, 1, 12.9), "aws_redshift_cluster.main: Refreshing state... [id=acme-prod-warehouse]", At(14, 1, 21)},
		{"api/service", At(14, 1, 14.6), "data.aws_iam_policy_document.task_execution: Reading...", At(14, 1, 19)},
	}
	k7f2PlannedLater = []finished{
		{"api/service", At(14, 1, 14.6), seconds(9.3)}, {"data/warehouse", At(14, 1, 12.9), seconds(12.8)},
		{"web/cdn", At(14, 0, 43), seconds(44.0)}, {"api/dns", At(14, 1, 26), seconds(5.6)},
		{"web/dns", At(14, 1, 27), seconds(4.9)}, {"data/alarms", At(14, 1, 28.5), seconds(3.8)},
		{"ops/alarms", At(14, 1, 28), seconds(4.4)}, {"ops/dashboards", At(14, 1, 29.5), seconds(3.1)},
		{"web/service", At(14, 1, 26), seconds(7.1)},
	}
)

// running is a unit running at a frame's moment: when it started, and its
// last line and when it came.
type running struct {
	unit    string
	started time.Time
	line    string
	lineAt  time.Time
}

// finished is a unit that started at a time and took a while.
type finished struct {
	unit    string
	started time.Time
	took    time.Duration
}

// The apply: units applied by 6m 41s in the order they finished, the units
// applying then, and the units round 1 applies after, in the order they
// finish on the way to round 1's end, and on the way to the failure.
var (
	k7f2ApplyBegan = At(14, 11, 0)
	k7f2Applied    = []timed{
		t("ops/sns", 4.8), t("platform/ecr", 6.2), t("data/bucket", 3.9), t("auth/pool", 5.1),
		t("web/bucket", 2.2), t("platform/cluster", 41.0), t("data/stream", 48.3),
		t("platform/nodes", 34.6), mt("platform/endpoints", 1, 38), t("api/queue", 2.7),
	}
	k7f2Applying = []running{
		{"api/database", At(14, 12, 51), "aws_db_instance.main: Still creating... [4m30s elapsed]", At(14, 17, 21)},
		{"web/cdn", At(14, 14, 39), "aws_cloudfront_distribution.main: Still modifying... [id=E2Q4M8ZK1XW7PL, 2m50s elapsed]", At(14, 17, 29)},
		{"data/warehouse", At(14, 15, 27), "aws_redshift_cluster.main: Modifications complete after 2m3s [id=acme-prod-warehouse]", At(14, 17, 40)},
		{"ops/iam", At(14, 15, 49), "Acquiring state lock. This may take a few moments...", At(14, 16, 1)},
	}
	// k7f2Later are round 1's units that finish after 6m 41s, as the
	// failure has them finish: data/warehouse, then the rest once
	// api/database has failed.
	k7f2Later = []timed{
		mt("data/warehouse", 2, 31), mt("web/cdn", 4, 47), mt("ops/iam", 2, 6), mt("api/cache", 3, 12),
		t("auth/lambda", 11.4), t("api/alb", 4.0), mt("web/service", 1, 21), t("api/dns", 38.9),
		t("web/dns", 36.2), t("data/alarms", 3.3),
	}
	// k7f2Last are round 1's last units, which finish once api/database
	// has applied, where it doesn't fail.
	k7f2Last = []timed{mt("api/database", 9, 52), mt("api/service", 1, 5), t("ops/alarms", 2.9)}
)

// k7f2Error is OpenTofu's error as api/database's replacement fails.
var k7f2Error = []string{
	"╷",
	"│ Error: creating RDS DB Instance (acme-prod-api): operation error RDS: CreateDBInstance, https " +
		"response error StatusCode: 400, RequestID: 6c1d0b8e-2f4a-4e7b-9c35-8a1f0d7e2b64, api error " +
		"InvalidParameterCombination: Cannot find version 16.1 for postgres",
	"│ ",
	"│   with aws_db_instance.main,",
	"│   on main.tf line 14, in resource \"aws_db_instance\" \"main\":",
	"│   14: resource \"aws_db_instance\" \"main\" {",
	"│ ",
	"╵",
}

// K7F2Started is k7f2's start.
func K7F2Started() seam.RunStarted {
	names := k7f2Names()
	units := make([]seam.Unit, len(names))
	for i, n := range names {
		units[i] = seam.Unit{Path: k7f2Path(n), Name: n}
	}
	return seam.RunStarted{
		Code: K7F2Code, Verb: config.VerbApply, Target: path(k7f2Target), By: seam.ByAgent,
		Tier: "production", Levels: seam.TierLevels{Apply: config.LevelHuman, Destroy: config.LevelHuman},
		Units: units, Region: region, Count: len(units),
		Host: seam.Host{Name: "acme-mac", Boot: "boot-1"},
	}
}

// K7F2 is k7f2 from its start to its close: round 1 applied, round 2
// planned, approved and applied.
func K7F2() Run {
	s := &script{}
	k7f2Plans(s, K7F2Started())
	k7f2Asks(s)
	k7f2Clicked(s)
	k7f2ApplyBegins(s)
	k7f2ApplyRound1(s)
	k7f2Round2(s)
	return s.run(k7f2Shown)
}

// K7F2Failure is k7f2 as round 1 goes the other way: api/database's
// replacement fails, what needs it doesn't run, and the run closes failed.
func K7F2Failure() Run {
	s := &script{}
	k7f2Plans(s, K7F2Started())
	k7f2Asks(s)
	k7f2Clicked(s)
	k7f2ApplyBegins(s)
	k7f2Fails(s)
	return s.run(k7f2Shown)
}

// k7f2Plans is k7f2's start, as started, and its plan, every unit of it.
func k7f2Plans(s *script, started seam.RunStarted) {
	plan := k7f2Plan()
	s.at(k7f2Started, started)
	finish := k7f2Started
	for _, p := range k7f2Planned {
		finish = later(finish.Add(500*time.Millisecond), k7f2Started.Add(p.took))
		k7f2PlanUnit(s, plan, p.unit, finish.Add(-p.took), p.took)
	}
	for _, r := range k7f2PlanningUnits {
		s.at(r.lineAt, seam.UnitOutput{Unit: k7f2Path(r.unit), Line: r.line})
	}
	for _, f := range k7f2PlannedLater {
		k7f2PlanUnit(s, plan, f.unit, f.started, f.took)
	}
	s.at(K7F2Planning.Add(-time.Millisecond), seam.Progress{
		Phase: seam.PhasePlan, Round: 1, Done: 31, Total: 40, Running: 3, Queued: 6, NoChanges: 15,
		Estimate: 25 * time.Second,
	})
}

func later(a, b time.Time) time.Time {
	if a.After(b) {
		return a
	}
	return b
}

// k7f2PlanUnit is a unit of k7f2's planned: started at start, taking took.
func k7f2PlanUnit(s *script, plan map[string][]seam.Change, name string, start time.Time, took time.Duration) {
	p := k7f2Path(name)
	s.at(start, seam.UnitStarted{Unit: p, Phase: seam.PhasePlan, Round: 1})
	planned := seam.UnitPlanned{Unit: p, Round: 1, Changes: plan[name], Duration: took}
	if from, ok := k7f2Waits[name]; ok {
		planned.Wait = &seam.Wait{Reason: seam.WaitReasonMockOutputs, From: []unit.Path{k7f2Path(from)}}
	}
	s.planned(start, planned)
}

// k7f2Asks is k7f2's summary, its question, and the agent's note.
func k7f2Asks(s *script) {
	k7f2Summarised(s)
	s.at(At(14, 4, 0), seam.NoteAttached{Text: "The Postgres 16 upgrade is what this change is for, so replacing " +
		"api/database is expected; a snapshot was taken at 13:58. The drifted rule opened port 5432 to 0.0.0.0/0 " +
		"and should go."})
}

// k7f2Summarised is k7f2's summary and its question.
func k7f2Summarised(s *script) {
	planned := At(14, 2, 0)
	s.at(planned, k7f2Summary(planned))
	s.at(planned, seam.ApprovalWaiting{Round: 1, Needs: seam.NeedClickAndSignin, ExpiresAt: At(15, 2, 0), SignIn: "acme-prod-delete"})
}

// k7f2Clicked is k7f2's click and its delete sign-in.
func k7f2Clicked(s *script) {
	s.at(At(14, 10, 0), seam.Answered{
		Question: seam.Question{Round: 1, Seq: 1}, Answer: seam.AnswerApproved, By: seam.ByYou, Via: seam.ViaTerminal,
	})
	plan := k7f2Plan()
	s.at(At(14, 10, 0), seam.SignInStarted{User: "acme-prod-delete", Deletes: []seam.Deletion{
		{Unit: k7f2Path("api/database"), Change: plan["api/database"][0]},
		{Unit: k7f2Path("api/alb"), Change: plan["api/alb"][0]},
		{Unit: k7f2Path("api/dns"), Change: plan["api/dns"][0]},
	}, CodeExpiresAt: At(14, 20, 0)})
	s.at(At(14, 11, 0), seam.SignedIn{User: "acme-prod-delete"})
}

// k7f2Summary is round 1's plan, summed up: it applies every unit it
// changes but data/etl, which waits for round 2.
func k7f2Summary(planned time.Time) seam.Summary {
	plan := k7f2Plan()
	sum := seam.Summary{
		Round: 1, Rounds: 2, PlannedAt: planned, ExpiresAt: planned.Add(time.Hour), Needs: seam.NeedClickAndSignin,
		Flags: []seam.Flag{
			{Level: seam.FlagLevelRed, Kind: seam.FlagKindReplace, Address: "aws_db_instance.main", Unit: k7f2Path("api/database"), ForcedBy: []string{"engine_version"}, HoldsData: true},
			{Level: seam.FlagLevelAmber, Kind: seam.FlagKindDestroy, Address: "aws_lb_listener_rule.legacy_redirect", Unit: k7f2Path("api/alb")},
			{Level: seam.FlagLevelAmber, Kind: seam.FlagKindDestroy, Address: "aws_route53_record.old_api", Unit: k7f2Path("api/dns")},
			{Level: seam.FlagLevelAmber, Kind: seam.FlagKindDrift, Address: "aws_security_group.db", Unit: k7f2Path("api/database")},
			{Level: seam.FlagLevelNote, Kind: seam.FlagKindImport, Address: "aws_s3_bucket.logs", Unit: k7f2Path("data/bucket")},
			{Level: seam.FlagLevelNote, Kind: seam.FlagKindNextRound, Unit: k7f2Path("data/etl"), Wait: &seam.Wait{Reason: seam.WaitReasonMockOutputs, From: []unit.Path{k7f2Path("data/stream")}}},
		},
	}
	for _, n := range k7f2Names() {
		if changes, ok := plan[n]; ok {
			sum.Units = append(sum.Units, seam.UnitChanges{Unit: k7f2Path(n), Changes: changes})
			if _, waits := k7f2Waits[n]; !waits {
				sum.Applies = append(sum.Applies, k7f2Path(n))
			}
		} else {
			sum.Unchanged = append(sum.Unchanged, k7f2Path(n))
		}
	}
	return sum
}

// k7f2ApplyBegins is round 1's apply begun, and its units applied and
// applying 6m 41s in.
func k7f2ApplyBegins(s *script) {
	plan := k7f2Plan()
	s.at(k7f2ApplyBegan, seam.ApplyStarted{Round: 1})
	finish := k7f2ApplyBegan
	for _, a := range k7f2Applied {
		finish = later(finish.Add(2*time.Second), k7f2ApplyBegan.Add(a.took))
		k7f2ApplyUnit(s, plan, a.unit, finish.Add(-a.took), a.took)
	}
	for _, r := range k7f2Applying {
		p := k7f2Path(r.unit)
		s.at(r.started, seam.UnitStarted{Unit: p, Phase: seam.PhaseApply, Round: 1})
		s.at(r.lineAt, seam.UnitOutput{Unit: p, Line: r.line})
	}
	s.at(K7F2Applying.Add(-time.Millisecond), seam.Progress{
		Phase: seam.PhaseApply, Round: 1, Done: 10, Total: 24, Running: 4, Queued: 9, Estimate: 5 * time.Minute,
	})
}

// k7f2ApplyUnit is a unit of k7f2's applied: started at start, taking
// took. A unit applying at 6m 41s has started already.
func k7f2ApplyUnit(s *script, plan map[string][]seam.Change, name string, start time.Time, took time.Duration) {
	k7f2Apply(s, plan, applying{name, start, start.Add(took), took})
}

// applying is a unit's apply: when it started and finished, and the time
// it says it took.
type applying struct {
	name          string
	start, finish time.Time
	took          time.Duration
}

// k7f2Apply is a unit of k7f2's applied. A unit applying at 6m 41s has
// started already.
func k7f2Apply(s *script, plan map[string][]seam.Change, a applying) {
	p := k7f2Path(a.name)
	if !k7f2RunningAt(a.name) {
		s.at(a.start, seam.UnitStarted{Unit: p, Phase: seam.PhaseApply, Round: 1})
	}
	s.at(a.finish, seam.UnitApplied{Unit: p, Round: 1, Changes: plan[a.name], Duration: a.took})
}

func k7f2RunningAt(name string) bool {
	for _, r := range k7f2Applying {
		if r.unit == name {
			return true
		}
	}
	return false
}

// k7f2ApplyAfter applies units one after another from from, a second
// apart, each in the order given, and is when the last finished. A unit
// not applying at 6m 41s starts after it; only the order and each unit's
// own time show in a frame.
func k7f2ApplyAfter(s *script, plan map[string][]seam.Change, units []timed, from time.Time) time.Time {
	at := from
	for _, u := range units {
		k7f2Apply(s, plan, applying{u.unit, at.Add(-500 * time.Millisecond), at, u.took})
		at = at.Add(time.Second)
	}
	return at
}

// k7f2ApplyRound1 is the rest of round 1, applied, and its finish.
func k7f2ApplyRound1(s *script) {
	plan := k7f2Plan()
	k7f2ApplyAfter(s, plan, append(append([]timed{}, k7f2Later...), k7f2Last...), At(14, 17, 58))
	var applied []unit.Path
	var totals seam.Totals
	for _, u := range append(append(append([]timed{}, k7f2Applied...), k7f2Later...), k7f2Last...) {
		applied = append(applied, k7f2Path(u.unit))
		totals = totals.Plus(seam.Count(plan[u.unit]))
	}
	s.at(At(14, 24, 26), seam.RoundFinished{
		Round: 1, Applied: applied, Totals: totals, Duration: 13*time.Minute + 26*time.Second,
		Waiting: []seam.UnitWait{{
			Unit: k7f2Path("data/etl"), Reason: seam.WaitReasonMockOutputs, From: []unit.Path{k7f2Path("data/stream")},
		}},
	})
}

// k7f2Round2 is data/etl planned again against data/stream's real
// outputs, approved and applied, and the run's close.
func k7f2Round2(s *script) {
	plan := k7f2Plan()
	etl := k7f2Path("data/etl")
	began := At(14, 24, 31.8)
	s.at(began, seam.UnitStarted{Unit: etl, Phase: seam.PhasePlan, Round: 2})
	s.at(At(14, 24, 40), seam.UnitOutput{Unit: etl, Line: "data.aws_iam_policy_document.glue_assume: Reading..."})
	s.at(K7F2Round2Planning.Add(-time.Millisecond), seam.Progress{
		Phase: seam.PhasePlan, Round: 2, Total: 1, Running: 1, Estimate: 30 * time.Second,
	})
	s.planned(began, seam.UnitPlanned{Unit: etl, Round: 2, Changes: plan["data/etl"], Duration: seconds(20.2)})
	planned := At(14, 24, 52)
	s.at(planned, seam.Summary{
		Round: 2, Rounds: 2, PlannedAt: planned, ExpiresAt: planned.Add(time.Hour), Needs: seam.NeedClick,
		Units: []seam.UnitChanges{{Unit: etl, Changes: plan["data/etl"]}}, Applies: []unit.Path{etl},
	})
	s.at(planned, seam.ApprovalWaiting{Round: 2, Needs: seam.NeedClick, ExpiresAt: planned.Add(time.Hour)})
	s.at(At(14, 25, 0), seam.Answered{
		Question: seam.Question{Round: 2, Seq: 2}, Answer: seam.AnswerApproved, By: seam.ByYou, Via: seam.ViaTerminal,
	})
	s.at(At(14, 25, 0), seam.ApplyStarted{Round: 2})
	s.at(At(14, 25, 0.5), seam.UnitStarted{Unit: etl, Phase: seam.PhaseApply, Round: 2})
	s.at(At(14, 25, 42.2), seam.UnitApplied{Unit: etl, Round: 2, Changes: plan["data/etl"], Duration: seconds(41.7)})
	s.at(At(14, 25, 42.2), seam.RoundFinished{Round: 2, Applied: []unit.Path{etl}, Totals: seam.Count(plan["data/etl"]), Duration: seconds(42.2)})
	s.at(At(14, 26, 2), k7f2Done(plan))
}

func k7f2Done(plan map[string][]seam.Change) seam.RunFinished {
	run := K7F2Started()
	done := seam.RunFinished{End: seam.StateDone, Round: 2, Rounds: 2, Duration: 15*time.Minute + 2*time.Second}
	for _, n := range k7f2Names() {
		changes, ok := plan[n]
		if !ok {
			done.Unchanged = append(done.Unchanged, k7f2Path(n))
			continue
		}
		round := 1
		if n == "data/etl" {
			round = 2
		}
		done.Results = append(done.Results, seam.Result{
			Unit: k7f2Path(n), Outcome: seam.OutcomeApplied, Round: round, Applied: len(changes), Planned: len(changes),
		})
		done.Totals = done.Totals.Plus(seam.Count(changes))
	}
	done.Next = seam.Steps(run, seam.StepKindShow)
	return done
}

// k7f2Fails is round 1 as api/database's replacement fails, 6m 12s into
// its apply: data/warehouse applies before it, its dependents don't run,
// round 1's other units apply, and the run closes failed.
func k7f2Fails(s *script) {
	plan := k7f2Plan()
	db := k7f2Path("api/database")
	k7f2ApplyAfter(s, plan, k7f2Later[:1], At(14, 17, 58))
	dbTook := 6*time.Minute + 12*time.Second
	failedAt := At(14, 12, 51).Add(dbTook)
	s.at(failedAt, seam.UnitFailed{
		Unit: db, Phase: seam.PhaseApply, Round: 1, Applied: 3, Planned: 4, Duration: dbTook,
		NotApplied: []seam.Change{plan["api/database"][0]},
		Standing:   []string{"aws_db_instance.main"},
		Diagnostic: k7f2Error,
	})
	for _, n := range []string{"api/service", "ops/alarms"} {
		s.at(failedAt.Add(time.Millisecond), seam.UnitSkipped{Unit: k7f2Path(n), Round: 1, Needs: db})
	}
	k7f2ApplyAfter(s, plan, k7f2Later[1:], failedAt.Add(time.Second))
	s.at(K7F2Failed, k7f2Failed(plan))
}

func k7f2Failed(plan map[string][]seam.Change) seam.RunFinished {
	run := K7F2Started()
	end := seam.RunFinished{End: seam.StateFailed, Round: 1, Rounds: 2, Duration: 11*time.Minute + 4*time.Second}
	applied := map[string]bool{}
	for _, u := range append(append([]timed{}, k7f2Applied...), k7f2Later...) {
		applied[u.unit] = true
	}
	db := plan["api/database"]
	for _, n := range k7f2Names() {
		changes, ok := plan[n]
		p := k7f2Path(n)
		switch {
		case !ok:
			end.Unchanged = append(end.Unchanged, p)
		case applied[n]:
			end.Results = append(end.Results, seam.Result{Unit: p, Outcome: seam.OutcomeApplied, Round: 1, Applied: len(changes), Planned: len(changes)})
			end.Totals = end.Totals.Plus(seam.Count(changes))
		case n == "api/database":
			end.Results = append(end.Results, seam.Result{Unit: p, Outcome: seam.OutcomeFailed, Round: 1, Applied: 3, Planned: 4,
				Duration:   6*time.Minute + 12*time.Second,
				NotApplied: db[:1], Standing: []string{"aws_db_instance.main"}, Diagnostic: k7f2Error})
			end.Totals = end.Totals.Plus(seam.Count(db[1:]))
		case n == "data/etl":
			end.Results = append(end.Results, seam.Result{Unit: p, Outcome: seam.OutcomeNotReached, Round: 2, Planned: len(changes), Unreached: seam.StateFailed})
		default:
			end.Results = append(end.Results, seam.Result{Unit: p, Outcome: seam.OutcomeSkipped, Round: 1, Planned: len(changes), Needs: k7f2Path("api/database")})
		}
	}
	end.Next = seam.Steps(run, seam.FailedKinds()...)
	return end
}
