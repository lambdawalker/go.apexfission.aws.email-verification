// This module pins the Infra Composer CLI used by the root deployment
// launchers. Its reporting tests use the same dependency versions as the
// wizard.

module github.com/lambdawalker/go.apexfission.aws.email-verification/demo/tools/deploy

go 1.27.3

tool github.com/lambdawalker/go.infra.composer/deploycli/cmd/infra-deploy

require github.com/lambdawalker/go.infra.composer v0.0.0-20261214212145-21ed6b45dd69

require (
	github.com/aws/aws-sdk-go-v2 v1.36.3 // indirect
	github.com/aws/aws-sdk-go-v2/config v1.29.9 // indirect
	github.com/aws/aws-sdk-go-v2/credentials v1.17.62 // indirect
	github.com/aws/aws-sdk-go-v2/feature/ec2/imds v1.16.30 // indirect
	github.com/aws/aws-sdk-go-v2/internal/configsources v1.3.34 // indirect
	github.com/aws/aws-sdk-go-v2/internal/endpoints/v2 v2.6.34 // indirect
	github.com/aws/aws-sdk-go-v2/internal/ini v1.8.3 // indirect
	github.com/aws/aws-sdk-go-v2/service/internal/accept-encoding v1.12.3 // indirect
	github.com/aws/aws-sdk-go-v2/service/internal/presigned-url v1.12.15 // indirect
	github.com/aws/aws-sdk-go-v2/service/sso v1.25.1 // indirect
	github.com/aws/aws-sdk-go-v2/service/ssooidc v1.29.1 // indirect
	github.com/aws/aws-sdk-go-v2/service/sts v1.33.17 // indirect
	github.com/aws/smithy-go v1.22.2 // indirect
	github.com/charmbracelet/x/term v0.2.2 // indirect
	github.com/gofrs/flock v0.12.1 // indirect
	github.com/lambdawalker/go.infra.composer/deploycli v0.0.0-20261217040010-c57d97d68070 // indirect
	github.com/lambdawalker/go.infra.composer/standardindex v0.0.0-20261214221635-0d7d05b2f520 // indirect
	golang.org/x/sys v0.49.0 // indirect
	gopkg.in/yaml.v3 v3.0.1 // indirect
)
