package teststack

import (
	"fmt"
	"regexp"
	"strings"

	"github.com/lambdawalker/go.infra.composer/adapters/pulumi/awsnames"
	names "github.com/lambdawalker/go.infra.composer/awsnames"
	"github.com/pulumi/pulumi-aws/sdk/v6/go/aws/apigatewayv2"
	"github.com/pulumi/pulumi-aws/sdk/v6/go/aws/cognito"
	"github.com/pulumi/pulumi-aws/sdk/v6/go/aws/lambda"
	"github.com/pulumi/pulumi/sdk/v3/go/pulumi"
)

type MobileSettings struct {
	Named                                                                  bool
	PrimaryHostname, Hostname, BaseDomain, DNSProvider, DNSZone, DNSZoneID string
}

// withOwnershipDefaults fills the hostname and zone for a mobile-enabled stack.
// Explicit Pulumi hostname and zone settings retain precedence.
func (s MobileSettings) withOwnershipDefaults(domain string) MobileSettings {
	if s.DNSProvider != "" && s.BaseDomain == "" {
		s.BaseDomain = "components.email-verification." + strings.ToLower(domain)
	}
	if s.BaseDomain != "" && s.DNSZone == "" {
		s.DNSZone = strings.ToLower(domain)
	}
	return s
}

var cloudflareZoneID = regexp.MustCompile(`^[a-f0-9]{32}$`)

var demoEnvironment = regexp.MustCompile(`^[a-z](?:[a-z0-9-]{0,29}[a-z0-9])?$`)

func (s MobileSettings) hostname(stack string) (string, error) {
	host := s.Hostname
	if host == "" {
		environment, ok := strings.CutPrefix(stack, "test-")
		if !ok || !demoEnvironment.MatchString(environment) || environment == "prod" || environment == "production" {
			return "", fmt.Errorf("mobile endpoint requires a non-production test-<environment> stack")
		}
		host = environment + "." + s.BaseDomain
	}
	for _, name := range []string{host, s.DNSZone} {
		if err := names.Validate(names.DNSHostname, name); err != nil {
			return "", err
		}
		if name != strings.ToLower(name) {
			return "", fmt.Errorf("mobile DNS name %q must be lowercase", name)
		}
	}
	if !strings.HasSuffix(host, "."+s.DNSZone) {
		return "", fmt.Errorf("mobile hostname must be within the configured DNS zone")
	}
	switch s.DNSProvider {
	case "route53":
	case "cloudflare":
		if s.DNSZoneID != "" && !cloudflareZoneID.MatchString(s.DNSZoneID) {
			return "", fmt.Errorf("mobileDNSZoneID must be the Cloudflare zone ID")
		}
	default:
		return "", fmt.Errorf("mobileDNSProvider must be route53 or cloudflare")
	}
	return host, nil
}

func deployMobile(ctx *pulumi.Context, name string, s MobileSettings, host string, functions map[string]*lambda.Function, opts []pulumi.ResourceOption) error {
	pool, err := awsnames.NewAutoNamed(ctx, names.CognitoUserPool, cognito.NewUserPool, name+"-demo-users", &cognito.UserPoolArgs{
		AdminCreateUserConfig: &cognito.UserPoolAdminCreateUserConfigArgs{AllowAdminCreateUserOnly: pulumi.Bool(true)},
	}, opts...)
	if err != nil {
		return err
	}
	client, err := awsnames.NewAutoNamed(ctx, names.CognitoAppClient, cognito.NewUserPoolClient, name+"-demo-android", &cognito.UserPoolClientArgs{
		UserPoolId: pool.ID(), GenerateSecret: pulumi.Bool(false),
		ExplicitAuthFlows:          pulumi.ToStringArray([]string{"ALLOW_USER_SRP_AUTH", "ALLOW_REFRESH_TOKEN_AUTH"}),
		PreventUserExistenceErrors: pulumi.String("ENABLED"),
	}, opts...)
	if err != nil {
		return err
	}
	issuer := pulumi.Sprintf("https://%s", pool.Endpoint)
	api, err := awsnames.NewAutoNamed(ctx, names.APIGatewayAPI, apigatewayv2.NewApi, name+"-demo-api", &apigatewayv2.ApiArgs{
		ProtocolType: pulumi.String("HTTP"), DisableExecuteApiEndpoint: pulumi.Bool(true),
	}, opts...)
	if err != nil {
		return err
	}
	stageName, err := awsnames.Input(names.APIGatewayStage, pulumi.String("$default"))
	if err != nil {
		return err
	}
	stage, err := apigatewayv2.NewStage(ctx, name+"-demo-stage", &apigatewayv2.StageArgs{
		ApiId: api.ID(), Name: stageName, AutoDeploy: pulumi.Bool(true),
		DefaultRouteSettings: &apigatewayv2.StageDefaultRouteSettingsArgs{
			ThrottlingBurstLimit: pulumi.Int(10), ThrottlingRateLimit: pulumi.Float64(5),
		},
	}, opts...)
	if err != nil {
		return err
	}
	auth, err := awsnames.NewAutoNamed(ctx, names.APIGatewayAuth, apigatewayv2.NewAuthorizer, name+"-demo-auth", &apigatewayv2.AuthorizerArgs{
		ApiId: api.ID(), AuthorizerType: pulumi.String("JWT"),
		IdentitySources: pulumi.ToStringArray([]string{"$request.header.Authorization"}),
		JwtConfiguration: &apigatewayv2.AuthorizerJwtConfigurationArgs{
			Issuer: issuer, Audiences: pulumi.StringArray{client.ID().ToStringOutput()},
		},
	}, opts...)
	if err != nil {
		return err
	}
	for _, action := range []string{"start", "confirm", "status"} {
		function := functions[action]
		integrationOptions := append([]pulumi.ResourceOption{}, opts...)
		if action == "start" {
			integrationOptions = append(integrationOptions, pulumi.Aliases([]pulumi.Alias{{Name: pulumi.String(name + "-demo-invoke")}}))
		}
		integration, err := apigatewayv2.NewIntegration(ctx, name+"-demo-invoke-"+action, &apigatewayv2.IntegrationArgs{ApiId: api.ID(), IntegrationType: pulumi.String("AWS_PROXY"), IntegrationUri: function.InvokeArn, PayloadFormatVersion: pulumi.String("2.0")}, integrationOptions...)
		if err != nil {
			return err
		}
		route := "/v1/verification/" + action
		routeKey := "POST " + route
		if err := names.Validate(names.APIGatewayRoute, routeKey); err != nil {
			return err
		}
		permission, err := newDemoAPIPermission(ctx, name, action, &lambda.PermissionArgs{
			Action: pulumi.String("lambda:InvokeFunction"), Function: function.Name,
			Principal: pulumi.String("apigateway.amazonaws.com"),
			SourceArn: pulumi.Sprintf("%s/$default/POST%s", api.ExecutionArn, route),
		}, opts...)
		if err != nil {
			return err
		}
		routeOptions := append(append([]pulumi.ResourceOption{}, opts...), pulumi.DependsOn([]pulumi.Resource{permission}))
		_, err = apigatewayv2.NewRoute(ctx, name+"-demo-"+action, &apigatewayv2.RouteArgs{
			ApiId: api.ID(), RouteKey: pulumi.String(routeKey), AuthorizationType: pulumi.String("JWT"),
			AuthorizerId: auth.ID(), Target: pulumi.Sprintf("integrations/%s", integration.ID()),
		}, routeOptions...)
		if err != nil {
			return err
		}
	}
	if err := deployMobileDomain(ctx, name, s, host, api, stage, opts); err != nil {
		return err
	}
	if s.PrimaryHostname != "" {
		if err := deployMobileDomain(ctx, name+"-primary", s, s.PrimaryHostname, api, stage, opts); err != nil {
			return err
		}
		ctx.Export("testHostMobilePrimaryURL", pulumi.String("https://"+s.PrimaryHostname))
	}
	ctx.Export("testHostMobileURL", pulumi.String("https://"+host))
	ctx.Export("testHostMobileUserPoolID", pool.ID())
	ctx.Export("testHostMobileClientID", client.ID())
	ctx.Export("testHostMobileIssuer", issuer)
	return nil
}
