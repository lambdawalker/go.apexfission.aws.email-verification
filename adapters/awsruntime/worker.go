package awsruntime

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	awsconfig "github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/kms"
	"github.com/aws/aws-sdk-go-v2/service/secretsmanager"
	"github.com/aws/aws-sdk-go-v2/service/sesv2"
	v "github.com/lambdawalker/go.apexfission.aws.email-verification"
	store "github.com/lambdawalker/go.apexfission.aws.email-verification/adapters/dynamodb"
	"github.com/lambdawalker/go.apexfission.aws.email-verification/adapters/kmssigner"
	"github.com/lambdawalker/go.apexfission.aws.email-verification/adapters/sesmailer"
	"github.com/lambdawalker/go.apexfission.aws.email-verification/config"
	"github.com/lambdawalker/go.apexfission.aws.email-verification/worker"
)

type WorkerSettings struct {
	Task                                                    worker.Task
	Table, SecretARN, HostID, Issuer, KeyARN, KeyID, Sender string
	Policy                                                  config.Config
	AllowedRecipients                                       []string
	Render                                                  sesmailer.Renderer
	// Acceptance is supplied by the consuming application, with its own host
	// storage and trust policy. Only the acceptance Lambda receives this adapter.
	Acceptance func(*v.Processor) worker.Delivery
	Source     worker.Source
	MaxPages   int
}

type WorkerClients struct {
	Dynamo  store.API
	Secrets SecretAPI
	Mailer  v.Mailer
	Signer  v.Signer
}

// NewWorker constructs a single-purpose worker. Signing, acceptance and cleanup
// never read proof secrets; only email delivery decrypts the stored mail payload.
func NewWorker(ctx context.Context, s WorkerSettings, c WorkerClients) (*worker.Worker, error) {
	if err := s.Policy.Validate(); err != nil {
		return nil, err
	}
	if !s.Task.Valid() || s.Table == "" || s.HostID == "" || s.Issuer == "" || c.Dynamo == nil {
		return nil, v.ErrInvalid
	}
	if (s.Task == worker.Acceptance) != (s.Acceptance != nil) {
		return nil, v.ErrInvalid
	}
	switch s.Task {
	case worker.Email:
		if s.SecretARN == "" || c.Secrets == nil || c.Mailer == nil || c.Signer != nil {
			return nil, v.ErrInvalid
		}
	case worker.Signing:
		if c.Signer == nil || c.Mailer != nil || c.Secrets != nil {
			return nil, v.ErrInvalid
		}
	default:
		if c.Signer != nil || c.Mailer != nil || c.Secrets != nil {
			return nil, v.ErrInvalid
		}
	}
	source := s.Source
	if source == nil {
		scanner, ok := c.Dynamo.(store.ScanAPI)
		if !ok {
			return nil, v.ErrInvalid
		}
		source = store.Scanner{Client: scanner, Table: s.Table}
	}
	db := store.Store{Client: c.Dynamo, Table: s.Table}
	processor, err := v.NewProcessor(db, s.Policy, time.Now)
	if err != nil {
		return nil, err
	}
	settings := worker.Settings{Task: s.Task, Service: processor, Source: source, CursorStore: db, HostID: s.HostID, Issuer: s.Issuer, Policy: s.Policy, MaxPages: s.MaxPages}
	switch s.Task {
	case worker.Email:
		bounded, cancel := context.WithTimeout(ctx, time.Duration(s.Policy.TimeoutSeconds)*time.Second)
		defer cancel()
		secret, err := c.Secrets.GetSecretValue(bounded, &secretsmanager.GetSecretValueInput{SecretId: aws.String(s.SecretARN)})
		if err != nil {
			return nil, err
		}
		if secret == nil || secret.SecretString == nil {
			return nil, v.ErrInvalid
		}
		_, encryption, err := decodeKeys(*secret.SecretString)
		if err != nil {
			return nil, err
		}
		settings.Protector, err = v.NewAESProtector(encryption)
		if err != nil {
			return nil, err
		}
		settings.Mailer = c.Mailer
	case worker.Signing:
		settings.Signer = c.Signer
	case worker.Acceptance:
		settings.Deliver = s.Acceptance(processor)
	}
	return worker.New(settings)
}

func NewAWSWorker(ctx context.Context, c aws.Config, s WorkerSettings) (*worker.Worker, error) {
	clients := WorkerClients{Dynamo: dynamodb.NewFromConfig(c)}
	switch s.Task {
	case worker.Email:
		if s.Sender == "" {
			return nil, v.ErrInvalid
		}
		clients.Secrets = secretsmanager.NewFromConfig(c)
		clients.Mailer = sesmailer.Mailer{Client: sesv2.NewFromConfig(c), Sender: s.Sender, AllowedRecipients: s.AllowedRecipients, Render: s.Render}
	case worker.Signing:
		if s.KeyARN == "" || s.KeyID == "" {
			return nil, v.ErrInvalid
		}
		clients.Signer = kmssigner.Signer{Client: kms.NewFromConfig(c), ARN: s.KeyARN, ID: s.KeyID}
	}
	return NewWorker(ctx, s, clients)
}

func WorkerSettingsFromEnvironment(task worker.Task, get func(string) string) (WorkerSettings, error) {
	policy, err := config.Load(strings.NewReader(get("EMAIL_VERIFICATION_POLICY")))
	if err != nil {
		return WorkerSettings{}, err
	}
	s := WorkerSettings{Task: task, Table: get("VERIFIER_TABLE"), SecretARN: get("SECRET_ARN"), HostID: get("HOST_ID"), Issuer: get("ISSUER"), KeyARN: get("KEY_ARN"), KeyID: get("KEY_ID"), Sender: get("SENDER"), Policy: policy}
	if !task.Valid() || s.Table == "" || s.HostID == "" || s.Issuer == "" {
		return s, v.ErrInvalid
	}
	if raw := get("ALLOWED_RECIPIENTS"); raw != "" {
		if err := json.Unmarshal([]byte(raw), &s.AllowedRecipients); err != nil {
			return s, v.ErrInvalid
		}
	}
	return s, nil
}

// WorkerFromEnvironment is the reusable entry point for feature-owned tasks.
// Application acceptance must instead provide its adapter to NewAWSWorker.
func WorkerFromEnvironment(ctx context.Context, task worker.Task, get func(string) string) (*worker.Worker, error) {
	if task == worker.Acceptance {
		return nil, v.ErrInvalid
	}
	s, err := WorkerSettingsFromEnvironment(task, get)
	if err != nil {
		return nil, err
	}
	cfg, err := awsconfig.LoadDefaultConfig(ctx)
	if err != nil {
		return nil, err
	}
	return NewAWSWorker(ctx, cfg, s)
}
