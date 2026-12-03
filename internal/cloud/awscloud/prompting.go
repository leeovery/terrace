package awscloud

import (
	"context"
	"slices"
	"sync"

	"github.com/aws/aws-sdk-go-v2/aws"
	awsconfig "github.com/aws/aws-sdk-go-v2/config"
)

// prompting is the environment's config, kept where its credentials come
// from a credential_process (environmentConfig).
type prompting struct {
	mu  sync.Mutex
	cfg *aws.Config
}

// environmentConfig is the environment's config, as the SDK loads it.
// Where its credentials come from a credential_process, a program of the
// person's that the SDK runs with the terminal's input, the config is kept
// for the process's life, so the program runs once, and again only once
// the credentials it gave expire, as the SDK's cache of them has it: what
// it asked the person stands.
func (a *AWS) environmentConfig(ctx context.Context, client aws.HTTPClient) (aws.Config, error) {
	a.prompting.mu.Lock()
	defer a.prompting.mu.Unlock()
	if kept := a.prompting.cfg; kept != nil {
		return *kept, nil
	}
	cfg, err := awsconfig.LoadDefaultConfig(ctx, awsconfig.WithHTTPClient(client), awsconfig.WithRetryMaxAttempts(a.retries))
	if err != nil {
		return aws.Config{}, err
	}
	if runsProcess(cfg.Credentials) {
		a.prompting.cfg = &cfg
	}
	return cfg, nil
}

// runsProcess reports whether creds come from a credential_process, as the
// SDK says it resolved them.
func runsProcess(creds aws.CredentialsProvider) bool {
	src, ok := creds.(aws.CredentialProviderSource)
	return ok && slices.Contains(src.ProviderSources(), aws.CredentialSourceProcess)
}

// AskPromptingFirst asks for the environment's credentials now, where they
// come from a credential_process: the program may ask the person something
// on the terminal, such as an MFA code, so a command asks before it takes
// the terminal, with the terminal as the person left it. What the program
// answers stands for the process (environmentConfig), its failure too, so
// the command's checks don't run it again with the terminal taken. Where
// the environment's credentials come from anywhere else, it asks nothing.
func (a *AWS) AskPromptingFirst(ctx context.Context) {
	client, err := a.client(a.cfg.CABundle)
	if err != nil {
		return
	}
	cfg, err := a.environmentConfig(ctx, client)
	if err != nil || !runsProcess(cfg.Credentials) {
		return
	}
	if _, err := cfg.Credentials.Retrieve(ctx); err != nil {
		a.prompting.mu.Lock()
		defer a.prompting.mu.Unlock()
		a.prompting.cfg.Credentials = aws.CredentialsProviderFunc(func(context.Context) (aws.Credentials, error) {
			return aws.Credentials{}, err
		})
	}
}
