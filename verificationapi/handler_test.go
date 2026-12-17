package verificationapi

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/aws/aws-lambda-go/events"
	v "github.com/lambdawalker/go.apexfission.aws.email-verification"
)

func TestAPIHandlerIsBoundToOneOperation(t *testing.T) {
	op, err := v.ID()
	if err != nil {
		t.Fatal(err)
	}
	for _, fixed := range []string{"start", "confirm", "status"} {
		t.Run(fixed, func(t *testing.T) {
			calls := 0
			handler, err := apiHandler(fixed, "", testHooks(), func(_ context.Context, in Input) (Output, error) {
				calls++
				return Output{Operation: in.Operation, State: fixed}, nil
			})
			if err != nil {
				t.Fatal(err)
			}
			for _, action := range []string{"start", "confirm", "status", "tick"} {
				calls = 0
				raw, _ := json.Marshal(Input{Action: action, Operation: op})
				out, err := handler(context.Background(), raw)
				if err != nil {
					t.Fatal(err)
				}
				if action == fixed {
					if calls != 1 || out.(Output).State != fixed {
						t.Fatal("bound action not executed")
					}
				} else if calls != 0 || out.(Output).Code != "invalid" {
					t.Fatal("direct event switched API operation")
				}
				calls = 0
				body, _ := json.Marshal(map[string]string{"operation": op})
				event := events.APIGatewayV2HTTPRequest{Version: "2.0", RouteKey: "POST /v1/verification/" + action, Headers: map[string]string{"content-type": "application/json"}, Body: string(body), RequestContext: events.APIGatewayV2HTTPRequestContext{Authorizer: &events.APIGatewayV2HTTPRequestContextAuthorizerDescription{JWT: &events.APIGatewayV2HTTPRequestContextAuthorizerJWTDescription{Claims: map[string]string{"token_use": "access", "sub": "demo-user"}}}}}
				raw, _ = json.Marshal(event)
				out, err = handler(context.Background(), raw)
				if err != nil {
					t.Fatal(err)
				}
				if action == fixed {
					if calls != 1 || out.(events.APIGatewayV2HTTPResponse).StatusCode != 200 {
						t.Fatal("bound route not executed")
					}
				} else if calls != 0 {
					t.Fatal("HTTP route switched API operation")
				}
			}
		})
	}
	for _, mode := range []string{"", "api", "worker", "signing"} {
		if _, err := apiHandler(mode, "", testHooks(), func(context.Context, Input) (Output, error) { return Output{}, nil }); err == nil {
			t.Fatal("invalid deployment mode accepted")
		}
	}
}

func testHooks() Hooks {
	return Hooks{AllowDirect: true, Authorize: func(context.Context, Access) error { return nil }}
}

func TestCustomJWTPolicyAndPrefix(t *testing.T) {
	op, _ := v.ID()
	execute := func(_ context.Context, in Input) (Output, error) {
		return Output{Operation: in.Operation, State: "pending"}, nil
	}
	if _, err := apiHandler("start", "", Hooks{}, execute); err == nil {
		t.Fatal("missing authorization")
	}
	var access Access
	hooks := Hooks{Subject: func(c map[string]string) string { return c["account"] },
		Authorize: func(_ context.Context, a Access) error {
			access = a
			if a.Subject != "approved" {
				return v.ErrInvalid
			}
			return nil
		}}
	handle, err := apiHandler("start", "/signup/mail", hooks, execute)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(Input{Action: "start", Operation: op})
	if out, _ := handle(t.Context(), raw); out.(Output).Code != "unauthorized" {
		t.Fatal("direct IAM bypass")
	}
	for _, user := range []string{"approved", "other"} {
		body, _ := json.Marshal(map[string]string{"operation": op, "email": "user@example.com"})
		event := events.APIGatewayV2HTTPRequest{Version: "2.0", RouteKey: "POST /signup/mail/start", Headers: map[string]string{"content-type": "application/json"}, Body: string(body), RequestContext: events.APIGatewayV2HTTPRequestContext{Authorizer: &events.APIGatewayV2HTTPRequestContextAuthorizerDescription{JWT: &events.APIGatewayV2HTTPRequestContextAuthorizerJWTDescription{Claims: map[string]string{"account": user}}}}}
		raw, _ = json.Marshal(event)
		out, err := handle(t.Context(), raw)
		if err != nil {
			t.Fatal(err)
		}
		want := 200
		if user != "approved" {
			want = 403
		}
		if out.(events.APIGatewayV2HTTPResponse).StatusCode != want || access.Direct || access.Subject != user || access.Operation == op || access.Email != "user@example.com" {
			t.Fatal(out, access)
		}
		event.RouteKey = "POST /v1/verification/start"
		raw, _ = json.Marshal(event)
		if out, _ := handle(t.Context(), raw); out.(events.APIGatewayV2HTTPResponse).StatusCode != 404 {
			t.Fatal("default route leaked")
		}
	}
}
