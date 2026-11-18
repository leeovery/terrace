package plan

import (
	"slices"
	"strings"
)

// DataHolding says which resource types hold data (7.4): the list terrace
// ships, and the types terrace.hcl's data_holding adds to it (2.3.16). The
// zero DataHolding is the shipped list alone.
type DataHolding struct {
	// Added are the types terrace.hcl adds, each matched exactly.
	Added []string
}

// shippedTypes are the AWS resource types that hold data (7.4.2).
func shippedTypes() []string {
	return []string{
		"aws_db_instance", "aws_rds_cluster", "aws_docdb_cluster", "aws_neptune_cluster",
		"aws_redshift_cluster", "aws_dynamodb_table", "aws_elasticache_cluster",
		"aws_elasticache_replication_group", "aws_opensearch_domain", "aws_msk_cluster",
		"aws_eks_cluster", "aws_s3_bucket", "aws_ebs_volume", "aws_efs_file_system",
		"aws_backup_vault", "aws_kinesis_stream", "aws_kms_key", "aws_secretsmanager_secret",
		"aws_route53_zone",
	}
}

// shippedPrefixes name the families the shipped list holds whole: every FSx
// type, its file systems and the volumes and backups that hold their data.
func shippedPrefixes() []string { return []string{"aws_fsx_"} }

// Holds reports whether a resource of type t holds data.
func (d DataHolding) Holds(t string) bool {
	if slices.Contains(shippedTypes(), t) || slices.Contains(d.Added, t) {
		return true
	}
	return slices.ContainsFunc(shippedPrefixes(), func(p string) bool { return strings.HasPrefix(t, p) })
}
