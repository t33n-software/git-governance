# Publish ticket work

Publish after development:

```powershell
git governance --yes workflow ticket publish --push
```

When invoked from an official ticket branch, publication follows the normal
flow. When invoked from a `scratch/*` branch, the workflow first resolves the
same local official ticket branch, shows both branch names and the supplied
squash commit, and asks for confirmation. After confirmation it reuses the
same `branch merge-scratch` application component before validating and
optionally pushing the official branch:

```powershell
git governance message scaffold --kind commit-body
# the scaffold reports the absolute path of the pre-filled file; edit it in place
git governance workflow ticket publish `
  --type feat `
  --subject "add export button" `
  --commit-body-file "<reported absolute path>" `
  --push
```

The commit body crosses the CLI boundary through a message file: an absolute
path to an existing plain UTF-8 text file of at most 1 MiB (relative paths are
rejected); the content is carried verbatim. Message files originate from
`message scaffold`; hand-created message files are contract violations.

The workflow validates the commit series, checks base freshness, and
conditionally rebases only an unpublished branch. It then runs the configured
full local quality suite once on the final publish candidate and records a
short-lived, revision-bound local Git-metadata proof. Pre-push still validates
the actual ref update, branch policy, base freshness, and fast-forward safety,
and it verifies Git transport authentication through the same non-interactive
probe as `doctor` before the first push, so a missing credential fails closed
with the named `GIT_TRANSPORT_AUTH_FAILED` verdict before any remote mutation;
a credential lost later in the run reports the same verdict through the shared
Git operation boundary.
It reuses that proof only when its revision, base, quality configuration,
toolchain, gate selection, remote, and clean-worktree bindings still match;
otherwise it runs the full suite as a fallback. Interactive publication reports
whether a rebase happened or why it did not. After a push, it asks before
creating a pull request only when a provider was derived from the selected
remote. Without such a provider, it reports the provider-neutral pull-request
intent targeting `develop`.

The local proof is not committed, contains no credentials, and does not replace
remote CI, required checks, review, or protected-branch policy. Do not bypass
the structural hook with `--no-verify` or a hook-disable switch.

## Non-interactive publication

For non-interactive execution, use `--interactive never --yes` and provide
the commit family, the description, and the mandatory commit body when
publishing from scratch. Use `--target <official-branch>` only when a
manually created repository has more than one local official branch for the
ticket.

```powershell
git governance --interactive never --output json --yes workflow ticket publish `
  --push
```

```powershell
git governance --interactive never --output json --yes workflow ticket publish `
  --type feat `
  --subject "add export button" `
  --commit-body-file "<reported absolute path>" `
  --push
```

To create the GitHub pull request as part of the same explicit operation, log
in first with `auth login github` or configure the managed credential broker,
then add `--create-pull-request`; the provider is derived from the selected
remote:

```powershell
git governance --interactive never --output json --yes `
  workflow ticket publish `
  --push `
  --create-pull-request
```

The adapter derives the GitHub host, owner, and repository from the selected
remote. It resolves a short-lived GitHub App credential just in time, verifies
the exact App/user or broker/repository authorization, checks for an equivalent
open pull request, and creates one only when none exists.
`--create-pull-request` requires `--push`; the default remains an intent-only
result. Publication never starts browser login or accepts a GitHub token flag;
see [GitHub App authentication](../../authentication.md).

After an actually created pull request, a local invocation returns the
workspace to the `develop` integration line and reports the transition as
`integrationLineReturn`: `switched` when the checkout moved, `already-home`
when it already was on `develop`, `skipped-dirty-worktree` when uncommitted
changes are preserved instead, and `failed` when the switch itself failed —
the created pull request remains valid in every case. Server-side controller
invocations never switch their ephemeral checkout.

When the workspace is on the integration line after the transition, the
workflow additionally attempts a guarded refresh of the local `develop`
checkout against its fetched remote-tracking reference and reports it as
`integrationLineRefresh`: `updated` when the checkout fast-forwarded,
`already-current` when it already matched, `diverged` when a fast-forward was
impossible and the checkout was left untouched, and `failed` when the refresh
attempt itself failed — the transition and the created pull request remain
valid in every case. The refresh never creates a merge commit and never
forces a diverged line.

The returned-to local `develop` checkout may lag behind `origin/develop`. This
is expected and harmless: branch creation, base synchronization, pre-push
freshness, and every alignment or reconciliation step bind to the fetched
remote-tracking base, never to the local integration line. Do not treat the
lag as a defect, and do not repair it inside the governed flow. When a
downstream consumer reads the local tree directly and therefore needs the
fresh checkout, `git governance branch refresh-shared-lines` is the governed,
fail-closed refresh; outside the tool, a manual `git pull --ff-only origin
develop` remains the documented fallback.
