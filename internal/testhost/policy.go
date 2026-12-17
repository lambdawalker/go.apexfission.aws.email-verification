// Package testhost supplies the isolated demo's access policy.
package testhost

import (
	"context"

	"github.com/lambdawalker/go.apexfission.aws.email-verification/verificationapi"
)

// The demo permits invited Cognito testers and IAM operators. It performs
// no account action after durable host acceptance.
func Hooks() verificationapi.Hooks {
	return verificationapi.Hooks{AllowDirect: true, Authorize: func(context.Context, verificationapi.Access) error { return nil }}
}
