# One-time email verifier reset

Use this branch in the **original deployment checkout**. Close the wizard and stop
other deployments first. The reset reads the checkout binding and the corresponding
records under `~/.infra-composer`. It works independently of the current manifest,
Go launcher and workspace conversion helper. No mode argument is needed.

Use [uv](https://docs.astral.sh/uv/getting-started/installation/), AWS CLI v2, the original AWS SSO profile and Pulumi CLI v3.
On first use,
`uv` selects a compatible Python and installs the locked vault dependency
in the project’s virtual environment. The GitHub CLI with environment administration
access is needed only if the deployment has completed GitHub setup receipts.

```powershell
uv run --locked scripts/reset_verifier.py
uv run --locked scripts/reset_verifier.py --apply
```

The first command inventories the deployment. The second repeats the checks
and asks you to type the exact deletion phrase including the AWS account.
There is no countdown or automatic approval. Do not proceed if anything else
uses these stacks or the GitHub environments shown.

## Authentication

The script checks the AWS identity for each saved profile. When an SSO
session is missing or expired it starts `aws sso login` for that profile.
Complete the browser prompt. The script rechecks the AWS account and stops
if login fails or the account differs. It never retries a destructive
command automatically.

Cloudflare requires a separate API token. Before unprotecting resources,
the apply step checks DNS access for each zone in the stack. If the token
is missing or rejected, enter a token with DNS Edit on the affected zone
at the hidden prompt. The replacement is used only for this run. A read
check cannot guarantee that Cloudflare will authorize deletion.

## Automatic index discovery

Named deployments use the saved index. On a legacy checkout the script first
checks the shared stack receipt and any reset retry record. Otherwise it uses
the saved AWS profile to search the environment backends, Pulumi S3 login
history, `PULUMI_BACKEND_URL` and likely state buckets in the same account.
Discovery uses read-only AWS and Pulumi commands. It checks the project and
stack identity and matches the saved directory URL or, if no URL was saved,
the local Pulumi encryption salt. It never prints the salt or login tokens.

If the search completes without any index evidence, the plan explicitly lists
environment cleanup only. This cannot rule out an unrecorded backend under
an unrelated bucket or prefix. Review the plan before confirming.
For ambiguous or incomplete results the script stops and lists candidates.
Use `--index-backend s3://bucket/prefix` with the original Pulumi backend
if necessary, or `--no-index` only if the legacy deployment never had an index.
These flags are optional. No backend prompt is required.

Use the original Composer vault password when asked. An independently managed
legacy index may also require its Pulumi passphrase and a Cloudflare token.

## Scope

- The reset verifies the AWS account and Pulumi identities, removes protection
  from managed resources and destroys the saved test environments before their
  dedicated discovery stack. It verifies each stack is empty before removing it.
  This deletes test data, user pools, API domains, DNS records and other managed
  resources. Provider recovery windows such as KMS scheduled deletion still apply.
- It removes matching GitHub deployment environments with completed receipts,
  including secrets and protections. It leaves externally provisioned IAM roles,
  OIDC providers, DNS zones, domains and SSO profiles alone.
- It empties and deletes dedicated Composer-created state buckets with matching
  receipts and recognized contents, including historical versions. It retains
  externally supplied buckets and their history. It never sweeps the account for
  orphans or deletes other deployment registrations.
- After remote cleanup, it deletes the listed local vaults, settings, reports,
  checkout binding, generated test-host files and matching registry entry.
  Back up anything you need before confirming. On failure, stop and resolve the
  reported problem before retrying. Never discard the records to bypass checks.

After success switch back with `git switch main`. If you previously generated
the legacy manifest, review `git diff -- deploy.json` and restore that file with
`git restore -- deploy.json` only if it contains just the generated legacy changes.
Run `.\\deploy.bat --server` or `./deploy.sh --server` to start fresh.
