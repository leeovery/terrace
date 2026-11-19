package plan

import (
	"slices"
	"strings"
)

// DataHolding says which resource types hold data (7.4): the list terrace
// ships, and the types terrace.hcl's data_holding adds to it (2.3.16). The
// zero DataHolding is the shipped list alone.
type DataHolding struct {
	// Added are the types terrace.hcl adds. One ending in * matches every
	// type it begins, as aws_fsx_* does; any other matches exactly.
	Added []string
}

// shipped are the AWS resource types that hold data (7.4.2), FSx's whole
// family among them: its file systems, and the volumes and backups that
// hold their data.
func shipped() []string {
	return []string{
		"aws_db_instance", "aws_rds_cluster", "aws_docdb_cluster", "aws_neptune_cluster",
		"aws_redshift_cluster", "aws_dynamodb_table", "aws_elasticache_cluster",
		"aws_elasticache_replication_group", "aws_opensearch_domain", "aws_msk_cluster",
		"aws_eks_cluster", "aws_s3_bucket", "aws_ebs_volume", "aws_efs_file_system", "aws_fsx_*",
		"aws_backup_vault", "aws_kinesis_stream", "aws_kms_key", "aws_secretsmanager_secret",
		"aws_route53_zone",
	}
}

// Holds reports whether a resource of type t holds data.
func (d DataHolding) Holds(t string) bool {
	matches := func(entry string) bool {
		if prefix, ok := strings.CutSuffix(entry, "*"); ok {
			return strings.HasPrefix(t, prefix)
		}
		return entry == t
	}
	return slices.ContainsFunc(shipped(), matches) || slices.ContainsFunc(d.Added, matches)
}
