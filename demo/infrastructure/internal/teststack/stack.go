// Package teststack composes the demo application with the reusable
// verification feature. Deploy declares both components and binds their
// contract. The host factory supplies the records table and optional mobile
// gateway to the Complete API.
package teststack

import (
	"archive/zip"
	"crypto/sha256"
	"fmt"
	"net/mail"
	"regexp"
	"strings"

	"github.com/lambdawalker/go.apexfission.aws.email-verification/config"
	"github.com/lambdawalker/go.apexfission.aws.email-verification/feature"
	infra "github.com/lambdawalker/go.apexfission.aws.email-verification/infrastructure"
	composer "github.com/lambdawalker/go.infra.composer"
	adapter "github.com/lambdawalker/go.infra.composer/adapters/pulumi"
	"github.com/lambdawalker/go.infra.composer/adapters/pulumi/awslabels"
	"github.com/lambdawalker/go.infra.composer/ownership"
	"github.com/pulumi/pulumi/sdk/v3/go/pulumi"
)

const kind = "apexfission:email-verification:TestHost"

type Settings struct {
	Project, Environment    string
	Domain, Sender, Archive string
	Policy                  config.Config
	Mobile                  MobileSettings
}

func (s Settings) Validate() error {
	if err := s.Policy.Validate(); err != nil {
		return err
	}
	if s.Policy.TimeoutSeconds > 30 {
		return fmt.Errorf("test host timeout must be at most 30 seconds")
	}
	if a, err := mail.ParseAddress(s.Sender); err != nil || a.Address != s.Sender {
		return fmt.Errorf("sender must be a plain email address")
	}
	if s.Archive == "" {
		return fmt.Errorf("Lambda archive required")
	}
	archive, err := zip.OpenReader(s.Archive)
	if err != nil {
		return fmt.Errorf("readable Lambda ZIP required")
	}
	defer archive.Close()
	for _, entry := range archive.File {
		if entry.Name == "bootstrap" && entry.UncompressedSize64 > 0 {
			return nil
		}
	}
	return fmt.Errorf("Lambda ZIP must contain bootstrap")
}

var deploymentName = regexp.MustCompile(`^[a-z][a-z0-9]*(?:[.-][a-z0-9]+)*$`)

// Match the pinned Composer deployment registry. Never adopt a stack just
// because its suffix happens to match the requested environment.
func (s Settings) scope(project, stack string) (ownership.Metadata, error) {
	m := ownership.Metadata{Application: project, Feature: "verification"}
	if s.Mobile.PrimaryHostname != "" && (!s.Mobile.Named || s.Mobile.PrimaryHostname != s.Mobile.BaseDomain || s.Mobile.Hostname != s.Environment+"."+s.Mobile.BaseDomain) {
		return m, fmt.Errorf("primary hostname must be the named deployment base domain")
	}
	if s.Project == "" && s.Environment == "" && !s.Mobile.Named && s.Mobile.Hostname == "" && strings.HasPrefix(stack, "test-") {
		m.Environment, m.Domain, m.Deployment, m.Owner = stack, s.Domain, project+"-"+stack, "email-verification-testhost"
		return m, m.Validate()
	}
	if len(s.Project) > 120 || !deploymentName.MatchString(s.Project) || !demoEnvironment.MatchString(s.Environment) || s.Environment == "prod" || s.Environment == "production" {
		return m, fmt.Errorf("test host requires a dedicated test-* stack or a named non-production deployment")
	}
	suffix := s.Project[strings.LastIndexAny(s.Project, ".-")+1:]
	digest := sha256.Sum256([]byte(s.Project))
	slug := fmt.Sprintf("%s-%x", suffix[:min(12, len(suffix))], digest[:6])
	legacyHost := "env-" + s.Environment + "-" + slug + "." + s.Mobile.BaseDomain
	shortHost := s.Mobile.Named && s.Mobile.Hostname == s.Environment+"."+s.Mobile.BaseDomain
	if stack != slug+"-"+s.Environment || (!shortHost && s.Mobile.Hostname != legacyHost) || s.Mobile.DNSZone != s.Mobile.BaseDomain {
		return m, fmt.Errorf("stack or API hostname does not match the named deployment")
	}
	// Composer supplies the full repository owner through AWS default tags.
	m.Environment, m.Domain, m.Deployment = s.Environment, s.Mobile.BaseDomain, stack
	return m, m.Validate()
}

func Deploy(ctx *pulumi.Context, s Settings) error {
	meta, err := s.scope(ctx.Project(), ctx.Stack())
	if err != nil {
		return err
	}
	if err := s.Validate(); err != nil {
		return err
	}
	s.Mobile = s.Mobile.withOwnershipDefaults(meta.Domain)
	var mobileHost string
	if s.Mobile.BaseDomain != "" {
		var err error
		mobileHost, err = s.Mobile.hostname(ctx.Stack())
		if err != nil {
			return err
		}
		s.Mobile, err = s.Mobile.resolveDNSZone(ctx, mobileHost)
		if err != nil {
			return err
		}
	}
	// Exact scope is explicit in the program configuration; this is never the
	// parent application's default stack entry point.
	vf, e := feature.Declare("verification", s.Policy)
	if e != nil {
		return e
	}
	inputs := map[string]composer.Value{}
	for field := range feature.Contract().Fields {
		inputs[field] = composer.RequirementRef("testhost", "verification", field)
	}
	host := &composer.Feature{ID: "testhost", Requirements: []composer.Requirement{{ID: "verification", Contract: feature.Contract()}}, Resources: []composer.Resource{{ID: "app", Kind: kind, Inputs: inputs}}}
	app := composer.NewApplication(ctx.Project(), vf, host)
	if e = app.Inject("testhost", "verification", "verification", "infrastructure"); e != nil {
		return e
	}
	plan, e := app.Plan(composer.Environment{Name: meta.Environment})
	if e != nil {
		return e
	}
	if _, e = feature.Configuration(meta.Environment, "testhost", "testhost-role", "deployment-role", s.Policy); e != nil {
		return e
	}
	group, e := infra.NewFeatureGroup(ctx, "email-verification")
	if e != nil {
		return e
	}
	_, e = infra.Deploy(ctx, plan, meta, adapter.Registry{kind: factory(s, mobileHost, group)}, group.ChildOptions()...)
	if e == nil && s.Project != "" {
		ctx.Export("deploymentIdentity", pulumi.String(s.Project+"-"+s.Environment))
	}
	return e
}

func factory(s Settings, mobileHost string, group *infra.FeatureGroup) adapter.Factory {
	return func(ctx *pulumi.Context, name string, in pulumi.Map, opts ...pulumi.ResourceOption) (adapter.Registered, error) {
		ctx, err := awslabels.ForFeature(ctx, "testhost")
		if err != nil {
			return adapter.Registered{}, err
		}
		component := &pulumi.ResourceState{}
		if err = ctx.RegisterComponentResource(kind, name, component, opts...); err != nil {
			return adapter.Registered{}, err
		}
		child := []pulumi.ResourceOption{pulumi.Parent(component), awslabels.Option(ctx)}
		table, err := infra.NewHostTable(ctx, name+"-records", child...)
		if err != nil {
			return adapter.Registered{}, err
		}
		hostID := ctx.Project() + "-" + ctx.Stack()
		issuer := "urn:email-verification:test:" + hostID
		backend := infra.Backend{TableName: in["table_name"].(pulumi.StringOutput), TableARN: in["table_arn"].(pulumi.StringOutput), KeyID: in["key_id"].(pulumi.StringOutput), KeyARN: in["key_arn"].(pulumi.StringOutput)}
		verificationScope, err := awslabels.ForFeature(ctx, "verification")
		if err != nil {
			return adapter.Registered{}, err
		}
		var gateway *infra.Gateway
		if mobileHost != "" {
			gateway = &infra.Gateway{}
			if err := deployMobile(ctx, name, s.Mobile, mobileHost, gateway, child); err != nil {
				return adapter.Registered{}, err
			}
		}
		complete, err := infra.NewCompleteAPI(verificationScope, "verification", infra.CompleteAPIArgs{
			HostTable: table, Gateway: gateway,
			RuntimeArgs: infra.RuntimeArgs{Backend: backend, Policy: s.Policy, Sender: s.Sender, WorkerCode: pulumi.NewFileArchive(s.Archive), HostID: hostID, Issuer: issuer, Migration: &infra.Migration{Parent: component, Prefix: name}},
		}, group.ChildOptions(awslabels.Option(verificationScope))...)
		if err != nil {
			return adapter.Registered{}, err
		}
		runtime := complete.Runtime
		for _, task := range []struct {
			name    string
			runtime *infra.TaskRuntime
		}{{"Email", runtime.Email}, {"Signing", runtime.Signing}, {"Cleanup", runtime.Cleanup}, {"Acceptance", complete.Acceptance}, {"Start", complete.Start}, {"Confirm", complete.Confirm}, {"Status", complete.Status}} {
			ctx.Export("testHost"+task.name+"Function", task.runtime.Function.Name)
			ctx.Export("testHost"+task.name+"FunctionArn", task.runtime.Function.Arn)
			ctx.Export("testHost"+task.name+"Logs", task.runtime.Logs.Name)
		}
		ctx.Export("testHostTable", table.Name)
		ctx.Export("senderVerificationRequired", pulumi.String(s.Sender))
		return adapter.Registered{Resource: component}, nil
	}
}
