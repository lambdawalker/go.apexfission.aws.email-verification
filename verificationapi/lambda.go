package verificationapi

import (
	"context"
	"encoding/json"
	"errors"
	"os"

	"github.com/aws/aws-lambda-go/events"
	v "github.com/lambdawalker/go.apexfission.aws.email-verification"
	"github.com/lambdawalker/go.apexfission.aws.email-verification/adapters/awsruntime"
	"github.com/lambdawalker/go.apexfission.aws.email-verification/worker"
)

// Access omits proof material. Operation is scoped to Subject for HTTP requests.
// Email is supplied only on start. Direct calls require explicit IAM opt-in.
type Access struct {
	Action, Subject, Operation, Email string
	Direct                            bool
}

// Hooks are application code compiled into the Lambda archive. Authorize must
// allow every API request explicitly. OnVerified must deduplicate by assertion ID.
type Hooks struct {
	Authorize   func(context.Context, Access) error
	OnVerified  v.VerifiedHandler
	AllowDirect bool
	// Subject can enforce another JWT profile. By default require token_use=access
	// and sub. Return a stable, nonempty, issuer-scoped identity or deny access.
	Subject func(map[string]string) string
}

type Handler func(context.Context, json.RawMessage) (any, error)

// NewHandler selects one of the seven fixed Lambda modes at startup.
func NewHandler(h Hooks) (Handler, error) {
	mode := os.Getenv("VERIFICATION_MODE")
	task := worker.Task(mode)
	if task.Valid() {
		return func(ctx context.Context, raw json.RawMessage) (any, error) {
			var w *worker.Worker
			var err error
			if task == worker.Acceptance {
				w, err = acceptanceFromEnvironment(ctx, h.OnVerified)
			} else {
				w, err = awsruntime.WorkerFromEnvironment(ctx, task, os.Getenv)
			}
			if err != nil {
				return nil, errors.New("worker initialization failed")
			}
			return w.Handle(ctx, raw)
		}, nil
	}
	return apiHandler(mode, os.Getenv("VERIFICATION_ROUTE_PREFIX"), h, func(ctx context.Context, in Input) (Output, error) {
		app, err := fromEnvironment(ctx, mode)
		if err != nil {
			return Output{}, errors.New("verification initialization failed")
		}
		return app.Handle(ctx, in)
	})
}

func apiHandler(action, prefix string, h Hooks, execute func(context.Context, Input) (Output, error)) (Handler, error) {
	if (action != "start" && action != "confirm" && action != "status") || execute == nil || h.Authorize == nil {
		return nil, v.ErrInvalid
	}
	if prefix == "" {
		prefix = "/v1/verification"
	}
	return func(ctx context.Context, raw json.RawMessage) (any, error) {
		var envelope struct {
			Version string `json:"version"`
		}
		if err := json.Unmarshal(raw, &envelope); err != nil {
			return nil, err
		}
		handle := func(ctx context.Context, in Input) (Output, error) {
			if in.Action != action || !validID(in.Operation) {
				return Output{Code: "invalid"}, nil
			}
			subject, _ := ctx.Value(subjectKey{}).(string)
			access := Access{Action: action, Operation: in.Operation, Subject: subject, Direct: subject == ""}
			if action == "start" {
				access.Email = in.Email
			}
			if (access.Direct && !h.AllowDirect) || h.Authorize(ctx, access) != nil {
				return Output{Code: "unauthorized"}, nil
			}
			return execute(ctx, in)
		}
		if envelope.Version == "2.0" {
			var event events.APIGatewayV2HTTPRequest
			if err := json.Unmarshal(raw, &event); err != nil {
				return nil, err
			}
			return mobile(ctx, event, prefix, h.Subject, handle), nil
		}
		if !h.AllowDirect || envelope.Version != "" {
			return Output{Code: "unauthorized"}, nil
		}
		var in Input
		if err := json.Unmarshal(raw, &in); err != nil {
			return nil, err
		}
		return handle(ctx, in)
	}, nil
}

type subjectKey struct{}
