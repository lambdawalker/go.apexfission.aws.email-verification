// Command testhost is packaged once and deployed as separate, fixed-purpose
// Lambda functions. Invocation payloads cannot switch a function's task.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"os"

	"github.com/aws/aws-lambda-go/lambda"
	"github.com/lambdawalker/go.apexfission.aws.email-verification/adapters/awsruntime"
	"github.com/lambdawalker/go.apexfission.aws.email-verification/internal/testhost"
	"github.com/lambdawalker/go.apexfission.aws.email-verification/worker"
)

func main() {
	mode := os.Getenv("VERIFICATION_MODE")
	task := worker.Task(mode)
	if task.Valid() {
		lambda.Start(func(ctx context.Context, raw json.RawMessage) (map[string]string, error) {
			var w *worker.Worker
			var err error
			if task == worker.Acceptance {
				w, err = testhost.AcceptanceFromEnvironment(ctx)
			} else {
				w, err = awsruntime.WorkerFromEnvironment(ctx, task, os.Getenv)
			}
			if err != nil {
				return nil, errors.New("worker initialization failed")
			}
			return w.Handle(ctx, raw)
		})
		return
	}
	handle, err := testhost.APIHandler(mode, func(ctx context.Context, in testhost.Input) (testhost.Output, error) {
		app, err := testhost.FromEnvironment(ctx, mode)
		if err != nil {
			return testhost.Output{}, errors.New("test host initialization failed")
		}
		return app.Handle(ctx, in)
	})
	if err != nil {
		log.Fatal("invalid VERIFICATION_MODE")
	}
	lambda.Start(handle)
}
