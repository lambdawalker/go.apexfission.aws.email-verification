# Test-host deployment wizard

Use the wizard to configure AWS access, deploy the shared index and manage the
demo environments that publish to it.

[Design index](../../docs/design/README.md)

Upgrading an existing checkout? Check [local stack settings](../README.md#existing-checkouts) before opening the wizard.

The root `deploy.sh` and `deploy.bat` run the shared [Infra Composer CLI](https://github.com/lambdawalker/go.infra.composer/tree/c57d97d680705dbc29891424e06c6d8ee059a6ff/deploycli), pinned in `demo/tools/deploy/go.mod`. The target and feature inputs are declared in `deploy.json`. The CLI deploys only the isolated
email-verification test host. The library and Composer integration remain usable
without this wizard. The test host has its own authenticated Android demo API.

## Named deployments

Install Go 1.27.3+, AWS CLI v2 and Pulumi CLI v3. Run `./deploy.sh --server`
or `deploy.bat --server`. For a local build without AWS, run `./deploy.sh --action build`.

1. Choose a deployment or accept a new suggested name. The checkout stores
   the selection in `.deploy/deployment.json`. Keep the matching registry entry,
   settings and vault under `~/.infra-composer/`.
2. Choose Route 53 or Cloudflare and enter a base domain you control. Supply a
   zone ID for an ambiguous zone. Cloudflare needs a token with zone read
   and DNS edit permissions. Open **Settings → Domain → Edit domain settings**
   on the index or an environment to revise these settings. The test host
   requires the domain to derive its sender address and API hostnames.
3. Open **Shared index**, select the AWS account, region and index state
   backend, then preview and deploy Composer's standard index. Confirm that the artifact tree shows one `shared-index` group and
   the directory responds at `https://index-<slug>.<domain>/v1/environments`.
4. Create a non-production environment such as `dev`. Enter a sender mailbox name or full
   address. Testers supply the destination when starting verification. Choose a distinct sender mailbox for
   each stack and complete SES verification. Sandbox recipients also need
   verification. Preview, check the target and approve the saved plan.
5. The stack is `<slug>-<environment>`. The wizard verifies the API's
   unauthenticated status request returns HTTP 401 and publishes its URL
   and Cognito details to discovery. Use the published origin in Android.

**Global report** shows the shared index and environments for the selected
deployment. Check the name above the stacks before refreshing or downloading
a report. Other deployments of the test host have separate reports.

If preview cannot find a public DNS zone, open **Shared index → Actions →
Configure domain and credentials**. Replace any sample domain such as
`demo.email-verification.example.com` with a domain under your public zone.
Check the Route 53 account or Cloudflare token has access to that zone.
Clear a stale zone ID for automatic lookup or enter the matching parent
zone ID. Save and retry the shared index preview in the same deployment.
A failed preview requires no teardown. On retry, Composer updates the saved
`ic:domain` tag on its state bucket after verifying the bucket receipt and
ownership tags. Keep the existing backend and deployment selected.

Deployment reports are self-contained HTML files with the multi-level
topology. Treat downloaded reports as private infrastructure inventories.

Composer derives the slug from the deployment name. Each environment exports
`deploymentIdentity` so a different project cannot silently adopt its stack.
Remove environments before tearing down their shared index.

### Project policies in the wizard

The test host's [deploy.json](../../deploy.json) sets the effective policies
for both the shared index and the environment stacks.

| Policy | Effective value | Where to see it |
| --- | --- | --- |
| `DeploymentDomain` | Required for the sender address and API hostnames | **Settings → Domain → Edit domain settings** shows **Enable custom domain** checked and read-only. Edit the provider, base domain, and zone in the same form. |
| `EnvironmentHostnames` | On | **Domain** shows the stack hostname and **Primary environment**. Environment hostnames use `<environment>.<base-domain>` and the selected primary also serves the base domain. |
| `AllowProduction` | Off by default | **New Environment** accepts nonproduction names. The wizard reports the restriction if you submit `prod` or `production`. |
| `GitHub.Prompt` | Off by default | Use **Actions → Configure GitHub deployment** once the index is ready. |

Some project policies still need an effective-value indicator in the browser.
[Composer visibility audit](https://github.com/lambdawalker/go.infra.composer/blob/a7d7c3184b0795422798044f835c5393f58bcec2/deploycli/docs/wizard-option-visibility-audit.md)

### Named GitHub Actions

Use GitHub setup in the wizard to reconcile the protected environment and
OIDC role. Creating a role requires a reviewed policy. Grant the role read
access to the index backend and permission to invoke the environment's
begin, publish and retire routes. Keep the Pulumi passphrase and Cloudflare
token in secrets. In the same protected environment set these two additional
variables from `~/.infra-composer/<deployment>/` after index verification.

| Variable | JSON file |
| --- | --- |
| `BENCH_DOMAIN_RECORD` | `domain.json` |
| `BENCH_INDEX_RECORD` | `shared/index.json` |

Refresh the variables after a domain or index change. Only copy these two
nonsecret records. Dispatch **Deploy email verification test host** with
layout **named**, the matching target and **preview** first. The runner
checks the account and deployment and Composer verifies the remote index.

## Existing test stacks

A new name creates a separate stack. To keep managing an existing `test-*`
stack in its original checkout, run `uv run demo/scripts/testhost_workspace.py legacy` before launching the wizard.
This rewrites the tracked `deploy.json` locally with the old inputs and discovery
program. Keep that change local. Use a separate clean checkout for named
deployments. No state, vault or DNS records are moved. For existing GitHub
environments select **legacy** and retain the old domain and provider variables.

Both layouts use the same launcher. Legacy settings apply only to `test-*` stacks.

## First run and reruns

Install Go 1.27.3+, AWS CLI v2,
Pulumi CLI v3 and an AWS IAM Identity Center profile. Start the terminal wizard
from the repository:

```sh
./deploy.sh
# Windows:
# deploy.bat
```

When started from a desktop terminal, the wizard first asks whether to stay
in the terminal or launch the web interface. Press Enter or wait 15 seconds
to stay in the terminal. Headless and SSH sessions go straight to the terminal
wizard. To open the web interface directly, run `./deploy.sh --server` or
`.\deploy.bat --server` on Windows. Select a target with a saved deployment
and open **Topology** to see its AWS resources as 3D models. The ACM certificate
for the Android demo endpoint appears as an engraved glass plaque with a sapphire-blue frame, TLS letters and ribbon.
Open **Icon settings** (the gear in the Topology toolbar) and choose **TLS shield** beside the certificate to use its ruby shield. The table lists only artifacts in the current inventory with alternative 3D icons. Each row controls one artifact. Icon choices and the Arrows, Selection focus, Platform opacity and Icon glass transparency settings are saved for the project and restored when the wizard reopens.
The API Gateway uses a forward-facing violet aperture. The custom domain (`testhost.app-demo-domain`) appears as a hanging amethyst sign engraved with `www`. Its API mapping (`testhost.app-demo-mapping`) uses a level three-port glass valve with a teal L-shaped passage. The `start`, `confirm`, and `status` routes use violet glass sextants with graphite nickel telescopes and index arms matching the domain sign. Each route has its own Lambda integration, `testhost.app-demo-invoke-<action>`, which uses a rounded violet glass clevis and orange glass tongue joined by a graphite nickel pin.
The default API stage uses a three-arm signpost with engraved dev, qa and prod signs. The Cognito Android app client uses an indigo plaque with a person silhouette and a gear. Each EventBridge worker rule uses the forked bridge, and its target uses the raspberry mail slot with an amber envelope.

Both RandomBytes resources (`verification.runtime-hmac` and `verification.runtime-encryption`) use a tipped teal cup with three amber dice, including one inside the cup.

The Secrets Manager secret (`verification.runtime-secrets`) appears as a ruby glass vault with an open door and a cyan cartridge. Its secret version (`verification.runtime-secret-values`) appears as a scratched glass manuscript with translucent garnet edges, a woven teal tie and a ruby wax seal. The SES sender identity appears as an engraved glass certificate with a plum frame, envelope and ribbon. Each Lambda invocation permission uses the same engraved plaque with a mandarin-orange frame, λ and ribbon. The function itself uses the standalone orange λ.

The IAM execution role has a ruby person silhouette, ACM certificate validation has emerald ACM lettering, and the API Gateway JWT authorizer has teal JWT lettering. All three share the engraved certificate shape and matching frame and ribbon.

The artifact tree keeps Pulumi components as expandable groups. Expand `verification.backend` to see the DynamoDB transactions table and KMS signing key. Each component appears as an orbital glass sphere on a hexagonal shelf. Each parent sits directly above the center of its children’s hexagonal floor. Siblings with no children share a central tile. Branching siblings occupy separate tiles around it, spaced to fit their descendants. Every tower’s lowest shelf sits at ground level. On startup, the wizard also restores the verifier and test-host groups in older saved inventories using their children’s Pulumi identities.

Selecting an artifact traces its visible silhouette in pale blue. Amber conduits show Pulumi parentage. Cyan conduits show AWS attachments, such as invocation permissions under the Lambda function and the inline policy under the IAM role. An attachment’s details identify both its AWS host and its Pulumi group. Connections between levels curve downward and terminate above the child model. The **Arrows** switch shows or hides both kinds of connection. A thin perimeter follows the outside edges of each group’s lowest leaf platforms and spans the gaps between them.

**Selection focus** keeps the selected artifact, its ancestors and its descendants at full visibility. The surrounding artifacts and their platforms appear at 35% strength. Switch it off to see the whole topology at full strength. **Platform opacity** starts at 4.75%. **Icon glass transparency** adjusts glass across the model catalog, with 0% for opaque glass, 50% for the original finish and 100% for fully clear glass. Metal and other solid parts retain their finish.

The glass bodies use the tinted finish of the certificate plaques. You can see other icons through overlapping glass. Metal hardware uses the domain sign’s satin graphite nickel finish. The CloudWatch ticker has recessed marks in darker ivory glass. The Cloudflare DNS and Route 53 signposts use taller nickel arrows and violet glass badges.

In the topology viewport, drag to orbit, drag with the middle mouse button to pan, and scroll to zoom. Press **Ctrl+B** and drag a rectangle to frame that area, or press **Esc** to cancel. The upper-right controls include six axis views, pan, zoom, and box zoom. Click the **Home** icon or press **Home** in the viewport to restore the opening angle, center, and zoom. **Fit view** frames the visible artifacts at the current angle. Press **F** or click **Frame selection** to frame the selected floor and its branch. Use **Collapse branch** and **Expand branch** to change visibility while keeping the layout stable. Click an ancestor in the viewport breadcrumb to select it.

After choosing an interface, enter the local vault passphrase. The wizard
collects settings and displays them for review before AWS or GitHub sign-in.
In terminal mode,
use Tab and Enter to edit a field, or the numbered menu in a smaller terminal.
Ctrl+Q exits a prompt or review. At a text prompt with a default, typing stops
the 15-second countdown and Enter submits the current answer.

In legacy mode, project and environment select the saved deployment scope. The wizard suggests
`test-host` for a new setup and reuses the saved project name on later runs.
Use dev, qa, or a custom test environment. The Pulumi project is `email-verification-testhost`,
with stacks named `test-<environment>`. For first setup, enter an S3 state URL
or select `new` to create an encrypted, versioned bucket. Existing targets
are checked against the signed-in account and verified S3 state.

Nonsecret records live under `~/.infra-composer/<project>/environments/<environment>/`.
Legacy checkouts keep local settings and vault files in `.deploy/`. Named
deployments keep their vault under `~/.infra-composer/`.
In the browser, **Settings → Deployment folders** opens those locations for the
selected environment, along with its reports, builds, and Pulumi project folders.
The vault uses PBKDF2 and AES-GCM with random salt/nonce; its unlock password is
never saved. The Pulumi passphrase is passed through the process environment.
Keep backups of the vault, unlock password, state URL and Pulumi passphrase.
S3 encryption, Pulumi secret encryption and the local vault are distinct protections.

The wizard remembers the sender per environment. In a named deployment, entering
`verify` in `dev` with base domain `demo.email-verification.apexfission.com` previews
`verify@dev.demo.email-verification.apexfission.com`. The preview updates
as you type. A saved mailbox name follows changes to the shared domain.
A saved full address stays unchanged. In legacy mode the same local part resolves to
`verify@dev.components.email-verification.apexfission.com` for ownership domain
`apexfission.com`. The domain and provider flags below apply only to legacy deployments.

| Prompt | Example | What to do |
| --- | --- | --- |
| SES From address (`--sender`) | `verify` or `verify-demo@example.com` | A local part uses `<environment>.<base-domain>` or just `<base-domain>` for the primary. The interactive default is `verify`. An explicit full address can use a different domain. Use an inbox you can access to confirm the SES email identity. |
| Ownership domain (`--domain`) | `apexfission.com` | Enter the base domain. It also supplies tags, reports, and the default Android API hostname. |
| Public DNS provider (`--dnsprovider`) | `route53` or `cloudflare` | Select the provider serving the sender domain. The mobile API uses it by default. |

The demo accepts one plain email address per verification request. Redeploy
existing environments to update the Start function, email worker and IAM
policy. The old recipient setting and `BENCH_RECIPIENT` variable are ignored.
Use inboxes you control. To deliver to unverified addresses outside verified
domains, the sending region needs [SES production access](https://docs.aws.amazon.com/ses/latest/dg/request-production-access.html).

The test stack creates an SES email-address identity. The chosen address must
be able to receive the SES verification email. Provision a mailbox or forwarding
for the suggested address, or enter an existing full address you can verify.
The DNS provider choice is saved for domain setup. If you separately
set up an SES domain identity with Easy DKIM, add the CNAME records SES provides
in the delegated Route 53 public hosted zone or in Cloudflare DNS with proxying
disabled. The wizard displays provider guidance and saves the selection.
See [SES identity verification](https://docs.aws.amazon.com/ses/latest/dg/creating-identities.html)
and the [test client instructions](test-host.md#run-an-email-verification).

## Browser mode

```sh
./deploy.sh --server
# Windows:
# deploy.bat --server
```

Use `--server` to open the browser directly or `--terminal` to go straight
to the terminal wizard. The same flags work on both launchers.

The wizard reserves a loopback port for this repository in
`~/.infra-composer/.ports/index.yaml`. Named deployments and checkouts share
that reservation. Running plain `--server` again in the same checkout reopens
the active browser session. If another process occupies the port, Composer
uses a temporary one and retries the saved port on the next launch.

Use these arguments with either launcher. Choose an available port that
another repository has not reserved.

| Arguments | Effect |
| --- | --- |
| `--server --wizard-port 18510` | Use port 18510 for one session. |
| `--server --reserve-port 18510` | Save port 18510 for future launches. |
| `--release-port` | Release the idle reservation and exit. |

Each new session gets a fresh private URL. Use the URL printed by the launcher.

The browser opens a local website. Use **Theme** in the header to choose
**System**, **Light**, or **Dark**. New wizard sessions follow your system
appearance. Your selection survives reloads in the current browser tab.

On a fresh checkout, create and confirm the local vault password in the browser.
If a vault already exists, unlock it with its existing password.

When you start without `--action`, each available action has a card that
explains what it does. Preview is selected by default.

Use the **Main menu** in the header to choose the environment.
**New Environment** starts a draft, while **Open Environment** lists the
project's recorded deployments and saved setups. Open environments appear
as tabs in the header. Switch tabs between operations to load the selected
environment's settings and artifacts. The cards in **Actions** apply to
that environment. The project-wide **Remove All Environments and Index**
command is in the main menu.

In the artifact tree and details, `email-verification` identifies the
verifier backend, runtime, API and acceptance resources. `host-app` identifies
the demo's infrastructure, including its shared gateway, Cognito pool and deployment state bucket.
Click an owner badge to filter both the artifact tree and proposed changes.
The owner filters show artifact totals and the number of proposed operations.

**Overview** shows the most recent successful deployment and failed attempt for
the selected environment and target. Download a report from either entry.
Use **Check drift** on a saved deployment to verify its managed resources.
The check records when it ran and lists external changes, missing resources,
and resources it could not verify. It previews a refresh without updating the
Pulumi stack.

In **Proposed changes**, deletion and replacement steps appear first. Selecting
a change shows before-and-after values for supported settings and replacement
fields when Pulumi reports them. **Depends on** and **Used by** in Artifact
details let you navigate between resources linked in recorded state or the
current preview.

Both browser removal actions ask you to confirm your intent, acknowledge what
will be removed, and type the exact name shown. Enter the stack name for one
environment or the project name for all environments and the shared index.
Close the dialog or press Esc to cancel before the final confirmation.
See [discovery and teardown](test-host-discovery.md#publish-test-hosts).

In **Settings**, review the SES From address and AWS settings.
Named deployments reuse the shared domain and DNS provider. Edit the sender
to preview the resolved address before continuing. Previously saved full sender
addresses are carried forward. The wizard highlights invalid fields as you edit.
Continue validates the complete form and checks the AWS profile, account, and
any existing S3 state location. If a check fails, the wizard returns to the
form with your entries intact and shows the issue next to the relevant field.
The wizard saves the project defaults after you confirm the verified account.
It displays sign-in instructions when needed and then shows deployment
progress. Applying a saved Pulumi plan requires an explicit click. Add
`--no-open` to print the URL without opening the browser.

The bottom action bar stays visible as you scroll the form or Pulumi plan.
The plan groups artifacts by service and shows a type, logical name, operation,
and purpose where known. Expand a name to see the full Pulumi URN.

Routine browser defaults have a 15-second countdown. A form with valid,
resolved defaults has 30 seconds. Interacting with the page pauses the
countdown, and applying the saved plan requires an explicit click.

Use **Credentials** to enter the Cloudflare API token or GitHub token when
needed. The wizard encrypts entered tokens with the local vault passphrase
after AWS account confirmation. A later run shows `*****` for a configured
token. Leave its field blank to keep it. The GitHub token is used by the
local GitHub CLI during setup.

Choose **Add AWS SSO profile** in the settings form to start AWS CLI setup in
the launching terminal. The wizard reloads the list and keeps your form edits
when you finish. Without an attached terminal, run `aws configure sso`
separately and choose **Refresh AWS profiles**.

After an action completes, fails, or stops, choose **Back to main page** to
open the action cards in the same tab. The wizard releases the action's local
locks before showing its result. Choose **Copy diagnostics** on a failed or
stopped result to copy the action, stage, reported error, and recent failed
command output. The wizard redacts known secrets and common credential
formats. The active vault unlock is reused across actions.

```mermaid
flowchart TD
    Vault["Create or unlock vault"] --> Menu["Choose environment and action"]
    Menu --> Run["Review settings and run action"]
    Run --> Result["Review completed, failed, or stopped action"]
    Result -->|Back to main page| Menu
    Menu --> Close["Close wizard"]
    Result --> Close
```

After 20 minutes of inactivity, the browser wizard locks and asks for the vault
password again. Choose **Close wizard** from Actions or a result, or press
Ctrl+C in the terminal to end it. The running browser session records its
loopback port under `~/.infra-composer/_wizards/`. Use the private URL printed
in the terminal to reopen the session while the launcher is running.

## AWS artifact names

Infra Composer checks the names supplied by the verifier, demo stack, and
discovery index. This covers Lambda functions and permissions, DynamoDB
tables, IAM roles and policies, logs, secrets, EventBridge, API Gateway,
Cognito, DNS, and SES identities. The wizard also checks the generated
state bucket name before trying to create it.

The checks cover configured names and the bases used for default auto-naming.
AWS and Pulumi still validate generated suffixes, provider-assigned IDs,
custom auto-naming rules, and name availability.

## Android demo endpoint

Each named environment publishes `https://<environment>.<base-domain>`.
Use a distinct shared base domain per deployment group. The shared index keeps
its deployment-specific hostname. On the first upgrade, review the planned
replacement of older slug-based API domains and certificates. Refresh any
clients that store their old URL.

In **Shared index → Actions → Configure domain and credentials**, choose
**Primary environment** (default **None**). The selected environment also
publishes the base domain on the same authenticated API stage. For example,
with `dev` selected and `demo.email-verification.apexfission.com` as the base,
both `dev.demo.email-verification.apexfission.com` and
`demo.email-verification.apexfission.com` serve the API. The suggested sender
becomes `verify@demo.email-verification.apexfission.com`. Explicit full
addresses remain unchanged. Named test stacks reject `prod` and `production` even when selecting a primary.

Confirm changes by typing the deployment name. Update `BENCH_DOMAIN_RECORD`
for affected CI environments. Deploy the former primary first to release its
alias before deploying the new primary. Check that the base hostname is free
and the suggested sender mailbox can receive SES verification mail.

## Actions

```sh
./deploy.sh --action build
./deploy.sh --action setup
./deploy.sh --action preview
./deploy.sh --action deploy
./deploy.sh --action status
./deploy.sh --action report
./deploy.sh --action report --refresh-report
./deploy.sh --reconfigure --action setup
```

A plain terminal invocation defaults to deploy: build, successful preview, then
“Deploy the previewed changes? [Y/n]”. Enter/yes applies immediately; 15 seconds
without input applies that saved plan. No/Escape/Ctrl+C/EOF cancels. Required text,
secret entry and destructive confirmations never receive timeout approval.
Deletion/replacement additionally requires typing the exact stack name. Explicit
setup/build/status/preview/report never become deploy. Build needs no AWS session.

Builds create a Linux ARM64 Lambda ZIP and cache input/artifact hashes under
`dist/testhost/`. Unchanged verified artifacts are reused; `--force-rebuild`
invalidates reuse. Every preview/apply still queries Pulumi. Encrypted stack config
is refreshed before updates, preserving generated secret values and keys.

Operation locks prevent concurrent same-environment runs. Interrupted bootstrap
and stack discovery retain receipts. A missing previously initialized stack or a
failed remote lookup stops for recovery. Do not remove a lock until you have
verified that its owner is no longer running. Restore state/vault backups rather
than deleting settings to bypass recovery checks. Rerun the same command after
resolving the cause. To adopt a stack created with the older helper, use its exact
S3 backend and environment; do not initialize a new backend over existing resources.

Preview and deployment attempts produce JSON, Markdown and HTML reports,
including partial results. Open **Settings → Deployment folders** for the
selected scope. Legacy reports live under `.deploy/reports/`. State inventory means recorded;
read-only refresh evidence has its own timestamp. Reports omit raw policies,
environment maps, state payloads and credentials.

```mermaid
flowchart TD
    I["Enter vault passphrase"] --> F["Collect settings and DNS provider"]
    F --> V["Review and edit settings"]
    V --> A["SSO and target verification"]
    A --> S["Verify S3 state"]
    S --> R["Discover stack and restore configuration"]
    R --> B["Build or reuse verified ZIP"]
    B --> P["Preview and save plan"]
    P --> D{"Deploy requested?"}
    D -->|"No"| O["Report only"]
    D -->|"Yes"| C["Confirm exact preview"]
    C --> U["Apply saved plan and report"]
```

## GitHub Actions

The manual `testhost-deploy.yml` workflow calls the same executable with explicit
inputs, OIDC and a concurrency group. It does not run on pushes. Create a protected
GitHub environment and an AWS OIDC deployment role scoped to that repository and
environment first. The wizard can create a role with a reviewed policy and preserves existing protections. The role needs the reviewed provisioning rights
for this test stack and its S3 state; the runtime role is separately least-privilege.

```sh
./deploy.sh --action github-setup --github-repository lambdawalker/go.apexfission.aws.email-verification --github-environment testhost-dev --github-role arn:aws:iam::ACCOUNT:role/ROLE
```

Authenticate `gh` with environment administration rights. Setup verifies the
repository/session, checks the existing environment, reconciles managed variables
and transfers `PULUMI_CONFIG_PASSPHRASE` via stdin. It preserves protections and
unrelated settings. Permission failures report incomplete setup. Secret delivery
cannot be read back. Change `--github-secret-version` or use `--force-reconcile`
to redeliver the existing passphrase. Nothing dispatches a deployment automatically.

Managed variables: `BENCH_PROJECT`, `BENCH_ACCOUNT`, `BENCH_REGION`, `BENCH_BACKEND`,
`BENCH_ENVIRONMENT`, `BENCH_ROLE_ARN`, `BENCH_SENDER`, `BENCH_DOMAIN`,
and `BENCH_DNS_PROVIDER`. For an existing GitHub environment, rerun GitHub setup
once to set the DNS provider before preview or deploy. Select the matching
protected environment and target in Actions. Inputs must match its saved scope.
Select the approval checkbox when choosing the deploy action.
Noninteractive deploy requires explicit `--action deploy --approve`; omitted action
is preview. CI requires complete settings and never starts SSO or bootstraps state.

## Validation and remaining boundaries

Tests use fake commands for cached builds, artifact tampering, bootstrap recovery,
stack discovery, saved settings, scope mismatches, approval responses and safe
reports. Windows is cross-compiled; actual Windows console/ACL behavior still
needs an operator test. No real AWS/GitHub environment setup or deployment is run
merely to verify this tooling. The existing test-host limitations around scan-based
scheduling, pinned-key trust and safe cleanup still apply.

## API and worker resources

See [AWS request and worker diagrams](../../docs/design/aws/topology.md#aws-test-host).

The verification runtime group owns its secrets, sender and dedicated email,
signing and cleanup Lambdas. The API group owns Start, Confirm, Status and their routes.
The Acceptance group owns the fourth scheduled task. Each function has its own role
and log group; each background task has its own schedule. One shared ZIP uses a
fixed deployment mode per function.

Outputs use `testHost{Start,Confirm,Status,Email,Signing,Cleanup,Acceptance}` plus
`Function`, `FunctionArn` and `Logs`. See the [migration notes](../../docs/design/aws/reusable-feature.md#existing-demo-migration).

The artifact tree and topology now put `verification.backend`, `verification.api`,
`verification.acceptance` and `verification.runtime` beneath the common `email-verification` module ancestor.
The `testhost.app` group and deployment-state bucket remain outside it. Run a new
preview to regenerate reports with this hierarchy.
