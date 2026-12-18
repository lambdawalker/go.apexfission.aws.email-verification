// Package testhost defines access for invited Cognito testers and IAM
// operators. The demo accepts verification evidence without running an account
// action.
package testhost

import (
	"context"

	"github.com/lambdawalker/go.apexfission.aws.email-verification/verificationapi"
)

// Hooks enables direct IAM invocation alongside authenticated mobile requests.
func Hooks() verificationapi.Hooks {
	return verificationapi.Hooks{AllowDirect: true, Authorize: func(context.Context, verificationapi.Access) error { return nil }}
}
