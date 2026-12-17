package verificationapi

import (
	"context"
	"os"
	"strings"
	"time"

	awsconfig "github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/kms"
	v "github.com/lambdawalker/go.apexfission.aws.email-verification"
	"github.com/lambdawalker/go.apexfission.aws.email-verification/adapters/awsruntime"
	store "github.com/lambdawalker/go.apexfission.aws.email-verification/adapters/dynamodb"
	"github.com/lambdawalker/go.apexfission.aws.email-verification/adapters/kmstrust"
	"github.com/lambdawalker/go.apexfission.aws.email-verification/config"
	"github.com/lambdawalker/go.apexfission.aws.email-verification/worker"
)

func fromEnvironment(ctx context.Context, action string) (*application, error) {
	if action != "start" && action != "confirm" && action != "status" {
		return nil, v.ErrInvalid
	}
	policy, err := config.Load(strings.NewReader(os.Getenv("EMAIL_VERIFICATION_POLICY")))
	if err != nil {
		return nil, err
	}
	hostTable, table, hostID := os.Getenv("HOST_TABLE"), os.Getenv("VERIFIER_TABLE"), os.Getenv("HOST_ID")
	if hostTable == "" || table == "" || hostTable == table || hostID == "" {
		return nil, v.ErrInvalid
	}
	cfg, err := awsconfig.LoadDefaultConfig(ctx)
	if err != nil {
		return nil, err
	}
	client := dynamodb.NewFromConfig(cfg)
	hostStore := store.Store{Client: client, Table: hostTable}
	host, err := v.NewHost(hostStore, policy, time.Now)
	if err != nil {
		return nil, err
	}
	app := &application{Host: host, Store: hostStore, Policy: policy, HostID: hostID, Now: time.Now}
	if action == "status" {
		app.Reader, err = v.NewProcessor(store.Store{Client: client, Table: table}, policy, time.Now)
		return app, err
	}
	runtime, err := awsruntime.NewAWS(ctx, awsruntime.Settings{Table: table, SecretARN: os.Getenv("SECRET_ARN"), Policy: policy}, cfg)
	if err != nil {
		return nil, err
	}
	app.Service, app.Reader = runtime.Service, runtime.Service
	if action == "start" {
		app.Protector = runtime.Protector
	}
	return app, nil
}

func acceptanceFromEnvironment(ctx context.Context, onVerified v.VerifiedHandler) (*worker.Worker, error) {
	s, err := awsruntime.WorkerSettingsFromEnvironment(worker.Acceptance, os.Getenv)
	if err != nil {
		return nil, err
	}
	hostTable := os.Getenv("HOST_TABLE")
	if hostTable == "" || hostTable == s.Table || s.KeyARN == "" {
		return nil, v.ErrInvalid
	}
	cfg, err := awsconfig.LoadDefaultConfig(ctx)
	if err != nil {
		return nil, err
	}
	host, err := v.NewHost(store.Store{Client: dynamodb.NewFromConfig(cfg), Table: hostTable}, s.Policy, time.Now)
	if err != nil {
		return nil, err
	}
	host = host.WithVerifiedHandler(onVerified)
	s.Acceptance = func(processor *v.Processor) worker.Delivery {
		return worker.InProcess(processor, host, s.Issuer, func(ctx context.Context) (v.Trust, error) {
			return kmstrust.Load(ctx, kms.NewFromConfig(cfg), s.KeyARN, s.Issuer, s.Policy)
		})
	}
	return awsruntime.NewAWSWorker(ctx, cfg, s)
}
