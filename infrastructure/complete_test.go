package infrastructure

import (
	"strings"
	"testing"

	"github.com/pulumi/pulumi-aws/sdk/v6/go/aws/apigatewayv2"
	"github.com/pulumi/pulumi/sdk/v3/go/pulumi"
)

func TestCompleteAPIRejectsUnsafeGatewayBeforeRegistration(t *testing.T) {
	for _, g := range []Gateway{{}, {API: &apigatewayv2.Api{}}, {API: &apigatewayv2.Api{}, Authorizer: &apigatewayv2.Authorizer{}, Prefix: "/foo/*"}, {API: &apigatewayv2.Api{}, Authorizer: &apigatewayv2.Authorizer{}, Stage: "*"}} {
		m := &monitor{}
		err := pulumi.RunErr(func(ctx *pulumi.Context) error {
			_, err := NewCompleteAPI(ctx, "verify", CompleteAPIArgs{RuntimeArgs: runtimeArgs(), Gateway: &g})
			return err
		}, pulumi.WithMocks("app", "dev", m))
		if err == nil || len(m.calls) != 0 {
			t.Fatal("gateway accepted or partial registration", err, len(m.calls))
		}
	}
}

func TestCompleteAPIIndependentConsumer(t *testing.T) {
	m := &monitor{}
	err := pulumi.RunErr(func(ctx *pulumi.Context) error {
		api, err := apigatewayv2.NewApi(ctx, "shared", &apigatewayv2.ApiArgs{ProtocolType: pulumi.String("HTTP")})
		if err != nil {
			return err
		}
		auth, err := apigatewayv2.NewAuthorizer(ctx, "existingAuth", &apigatewayv2.AuthorizerArgs{AuthorizerType: pulumi.String("JWT"), ApiId: api.ID()})
		if err != nil {
			return err
		}
		a := runtimeArgs()
		a.SecretARN = pulumi.String("arn:secret")
		a.SenderARN = pulumi.String("arn:sender")
		_, err = NewCompleteAPI(ctx, "accounts", CompleteAPIArgs{RuntimeArgs: a, Gateway: &Gateway{API: api, Authorizer: auth, Stage: "beta", Prefix: "/accounts/email"}})
		return err
	}, pulumi.WithMocks("app", "dev", m))
	if err != nil {
		t.Fatal(err)
	}
	var functions, routes, grants, tables int
	for _, r := range m.calls {
		if strings.Contains(r.Name, "demo") || strings.Contains(r.Name, "testhost") {
			t.Fatalf("demo dependency %s", r.Name)
		}
		switch r.TypeToken {
		case "aws:dynamodb/table:Table":
			tables++
			if !r.RegisterRPC.GetProtect() || r.Inputs["hashKey"].StringValue() != "pk" {
				t.Fatal("unprotected host store")
			}
		case "aws:lambda/function:Function":
			functions++
			env := r.Inputs["environment"].ObjectValue()["variables"].ObjectValue()
			if validAPIAction(env["VERIFICATION_MODE"].StringValue()) && env["VERIFICATION_ROUTE_PREFIX"].StringValue() != "/accounts/email" {
				t.Fatal("missing route prefix")
			}
		case "aws:apigatewayv2/route:Route":
			routes++
			if !strings.HasPrefix(r.Inputs["routeKey"].StringValue(), "POST /accounts/email/") || r.Inputs["authorizerId"].StringValue() != "existingAuth-id" || r.Inputs["authorizationType"].StringValue() != "JWT" {
				t.Fatal(r.Inputs)
			}
		case "aws:lambda/permission:Permission":
			if r.Inputs["principal"].StringValue() == "apigateway.amazonaws.com" {
				grants++
				if !strings.Contains(r.Inputs["sourceArn"].StringValue(), "/beta/POST/accounts/email/") {
					t.Fatal("incorrect grant")
				}
			}
		}
	}
	if tables != 1 || functions != 7 || routes != 3 || grants != 3 {
		t.Fatal(tables, functions, routes, grants)
	}
}
