package childenv

import (
	"slices"
	"strings"
)

// serviceEndpointPrefix begins the variable naming each AWS service's own
// endpoint, AWS_ENDPOINT_URL_<SERVICE>.
const serviceEndpointPrefix = "AWS_ENDPOINT_URL_"

// StrayCredentialVariables are spec 6.2.5's stray credential variables, by
// name: every AWS variable that selects or supplies credentials, a profile,
// a role, a config file or an endpoint, the endpoint names OpenTofu's AWS
// backend reads, and Terragrunt's IAM-role variables, deprecated names
// too. Every AWS_ENDPOINT_URL_<SERVICE> is one too, which no list can
// hold: IsStrayCredentialVariable matches them.
func StrayCredentialVariables() []string {
	return []string{
		"AWS_ACCESS_KEY_ID", "AWS_SECRET_ACCESS_KEY", "AWS_ACCESS_KEY", "AWS_SECRET_KEY",
		"AWS_SESSION_TOKEN", "AWS_SECURITY_TOKEN", "AWS_CREDENTIAL_EXPIRATION",
		"AWS_PROFILE", "AWS_DEFAULT_PROFILE",
		"AWS_CONFIG_FILE", "AWS_SHARED_CREDENTIALS_FILE", "AWS_SDK_LOAD_CONFIG",
		"AWS_ROLE_ARN", "AWS_ROLE_SESSION_NAME", "AWS_WEB_IDENTITY_TOKEN_FILE",
		"AWS_CONTAINER_CREDENTIALS_RELATIVE_URI", "AWS_CONTAINER_CREDENTIALS_FULL_URI",
		"AWS_CONTAINER_AUTHORIZATION_TOKEN", "AWS_CONTAINER_AUTHORIZATION_TOKEN_FILE",
		"AWS_EC2_METADATA_SERVICE_ENDPOINT", "AWS_EC2_METADATA_SERVICE_ENDPOINT_MODE", "AWS_METADATA_URL",
		"AWS_LOGIN_CACHE_DIRECTORY",
		"AWS_ENDPOINT_URL", "AWS_IGNORE_CONFIGURED_ENDPOINT_URLS",
		"AWS_ENDPOINT_URL_STS", "AWS_ENDPOINT_URL_SSO", "AWS_ENDPOINT_URL_SSO_OIDC", "AWS_ENDPOINT_URL_IAM",
		// The older endpoint names OpenTofu's AWS backend still reads.
		"AWS_STS_ENDPOINT", "AWS_IAM_ENDPOINT", "AWS_S3_ENDPOINT", "AWS_DYNAMODB_ENDPOINT",
		"TG_IAM_ASSUME_ROLE", "TG_IAM_ASSUME_ROLE_DURATION", "TG_IAM_ASSUME_ROLE_SESSION_NAME",
		"TG_IAM_ASSUME_ROLE_WEB_IDENTITY_TOKEN", "TG_AUTH_PROVIDER_CMD",
		// The deprecated names Terragrunt still reads.
		"TERRAGRUNT_IAM_ROLE", "TERRAGRUNT_IAM_ASSUME_ROLE_DURATION", "TERRAGRUNT_IAM_ASSUME_ROLE_SESSION_NAME",
		"TERRAGRUNT_IAM_WEB_IDENTITY_TOKEN", "TERRAGRUNT_IAM_ASSUME_ROLE_WEB_IDENTITY_TOKEN", "TERRAGRUNT_AUTH_PROVIDER_CMD",
	}
}

// IsStrayCredentialVariable reports whether the variable called name is a
// stray credential variable: one StrayCredentialVariables names, or any
// AWS_ENDPOINT_URL_<SERVICE>.
func IsStrayCredentialVariable(name string) bool {
	return strings.HasPrefix(name, serviceEndpointPrefix) || slices.Contains(StrayCredentialVariables(), name)
}
