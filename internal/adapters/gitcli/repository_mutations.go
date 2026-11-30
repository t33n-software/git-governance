package gitcli

import (
	"context"
	"strings"

	"github.com/t33n-software/git-governance/internal/application/port"
	"github.com/t33n-software/git-governance/internal/domain/branch"
	"github.com/t33n-software/git-governance/internal/domain/commitmsg"
	"github.com/t33n-software/git-governance/internal/domain/problem"
)

// Fetch updates remote-tracking references while pruning deleted remote refs.
func (repository *Repository) Fetch(ctx context.Context, identity port.RepositoryIdentity) error {
	result := repository.invoke(ctx, identity.Root, nil, "fetch", "--prune", identity.Remote)
	if result.err != nil {
		return repository.commandProblem(problem.CodeGitCommandFailed, identity, "fetch the selected remote", result)
	}
	return nil
}

// Rebase reapplies local commits onto the target base. The application layer
// decides whether this mutation is policy-safe before calling the adapter.
func (repository *Repository) Rebase(ctx context.Context, identity port.RepositoryIdentity, base branch.TargetBase) error {
	result := repository.invoke(ctx, identity.Root, nil, "rebase", base.String())
	if result.err != nil {
		return repository.commandProblem(problem.CodeGitCommandFailed, identity, "rebase onto the target base", result)
	}
	return nil
}

// ContinueRebase advances an already started rebase after the user resolves
// and stages its conflicts. A non-interactive editor avoids blocking the retry
// interaction while preserving Git's existing commit message.
func (repository *Repository) ContinueRebase(ctx context.Context, identity port.RepositoryIdentity) error {
	result := repository.invoke(ctx, identity.Root, nil, "-c", "core.editor=true", "rebase", "--continue")
	if result.err != nil {
		return repository.commandProblem(problem.CodeGitCommandFailed, identity, "continue the resolved rebase", result)
	}
	return nil
}

// Merge merges the target base with an explicit governed merge message.
func (repository *Repository) Merge(ctx context.Context, identity port.RepositoryIdentity, base branch.TargetBase, message commitmsg.Message) error {
	result := repository.invoke(ctx, identity.Root, nil, "merge", "--no-ff", "--no-edit", "-m", message.String(), base.String())
	if result.err != nil {
		return repository.commandProblem(problem.CodeGitCommandFailed, identity, "merge the target base", result)
	}
	return nil
}

// ContinueMerge advances an already started merge after the resolver stages
// every conflicted path. A non-interactive editor preserves the governed merge
// message recorded when the merge began.
func (repository *Repository) ContinueMerge(ctx context.Context, identity port.RepositoryIdentity) error {
	result := repository.invoke(ctx, identity.Root, nil, "-c", "core.editor=true", "merge", "--continue")
	if result.err != nil {
		return repository.commandProblem(problem.CodeGitCommandFailed, identity, "continue the resolved merge", result)
	}
	return nil
}

// ActiveMergeTargetMatches verifies that the in-progress merge still targets
// the selected fetched remote-tracking base before it is continued.
func (repository *Repository) ActiveMergeTargetMatches(
	ctx context.Context,
	identity port.RepositoryIdentity,
	target branch.TargetBase,
) (bool, error) {
	mergeHead, err := repository.resolveRevision(ctx, identity, "MERGE_HEAD", "resolve the active merge target")
	if err != nil {
		return false, err
	}
	targetRevision, err := repository.resolveCommit(ctx, identity, target, "resolve the selected merge target")
	if err != nil {
		return false, err
	}
	return mergeHead == targetRevision, nil
}

// HeadIsMergeOf proves that HEAD is an exact two-parent merge with the
// delivered release ref as first parent and the pinned develop ref as second
// parent. It is used before privileged reconciliation publication accepts a
// resolution candidate prepared outside the controller runner.
func (repository *Repository) HeadIsMergeOf(
	ctx context.Context,
	identity port.RepositoryIdentity,
	release branch.TargetBase,
	develop branch.TargetBase,
) (bool, error) {
	releaseRevision, developRevision, err := repository.ResolveReconciliationBases(ctx, identity, release, develop)
	if err != nil {
		return false, err
	}
	result := repository.invoke(ctx, identity.Root, nil, "show", "-s", "--format=%P", "HEAD")
	if result.err != nil {
		return false, repository.commandProblem(problem.CodeGitCommandFailed, identity, "inspect reconciliation merge parents", result)
	}
	parents := strings.Fields(result.stdout)
	return len(parents) == 2 && parents[0] == releaseRevision && parents[1] == developRevision, nil
}

// ResolveReconciliationBases returns the immutable commit identities used by a
// conflict manifest and prepared-branch provenance check.
func (repository *Repository) ResolveReconciliationBases(
	ctx context.Context,
	identity port.RepositoryIdentity,
	release branch.TargetBase,
	develop branch.TargetBase,
) (string, string, error) {
	releaseRevision, err := repository.resolveCommit(ctx, identity, release, "resolve the delivered release base")
	if err != nil {
		return "", "", err
	}
	developRevision, err := repository.resolveCommit(ctx, identity, develop, "resolve the pinned develop base")
	if err != nil {
		return "", "", err
	}
	return releaseRevision, developRevision, nil
}

// resolveCommit preserves the GOV-25 commit-resolution contract for any
// remote-tracking target base that participates in governed merge recovery.
func (repository *Repository) resolveCommit(
	ctx context.Context,
	identity port.RepositoryIdentity,
	base branch.TargetBase,
	operation string,
) (string, error) {
	return repository.resolveRevision(ctx, identity, base.String(), operation)
}

func (repository *Repository) resolveRevision(
	ctx context.Context,
	identity port.RepositoryIdentity,
	reference string,
	operation string,
) (string, error) {
	result := repository.invoke(ctx, identity.Root, nil, "rev-parse", "--verify", reference+"^{commit}")
	if result.err != nil {
		return "", repository.commandProblem(problem.CodeGitCommandFailed, identity, operation, result)
	}
	revision := strings.TrimSpace(result.stdout)
	if revision == "" {
		return "", problem.New(problem.Details{
			Code:        problem.CodeGitCommandFailed,
			Category:    problem.CategoryGit,
			Field:       "Git revision",
			Expected:    "a non-empty commit revision",
			Rule:        "governed merge recovery requires immutable target commit identities",
			Remediation: "fetch the selected remote and verify the recovery input refs before retrying",
		})
	}
	return revision, nil
}

// SquashMerge stages the net changes from a private branch without preserving
// its individual commits. The application validates and creates the resulting
// governed commit separately.
func (repository *Repository) SquashMerge(ctx context.Context, identity port.RepositoryIdentity, source branch.BranchName) error {
	result := repository.invoke(ctx, identity.Root, nil, "merge", "--squash", "--no-commit", source.String())
	if result.err != nil {
		return repository.commandProblem(problem.CodeGitCommandFailed, identity, "squash merge the scratch branch", result)
	}
	return nil
}

// CherryPick applies one explicitly supplied commit and preserves its source
// commit ID in the generated message through Git's -x trailer.
func (repository *Repository) CherryPick(ctx context.Context, identity port.RepositoryIdentity, commitID string) error {
	result := repository.invoke(ctx, identity.Root, nil, "cherry-pick", "-x", commitID)
	if result.err != nil {
		return repository.commandProblem(problem.CodeGitCommandFailed, identity, "cherry-pick the requested source commit", result)
	}
	return nil
}

// ContinueCherryPick advances an already started cherry-pick after the user
// resolves and stages its conflicts. A non-interactive editor preserves the
// original Git message while keeping automated continuation non-blocking.
func (repository *Repository) ContinueCherryPick(ctx context.Context, identity port.RepositoryIdentity) error {
	result := repository.invoke(ctx, identity.Root, nil, "-c", "core.editor=true", "cherry-pick", "--continue")
	if result.err != nil {
		return repository.commandProblem(problem.CodeGitCommandFailed, identity, "continue the resolved cherry-pick", result)
	}
	return nil
}

// HasUnmergedConflicts reports whether the index contains unresolved conflict
// entries left by an interrupted merge, squash merge, rebase, or cherry-pick.
func (repository *Repository) HasUnmergedConflicts(ctx context.Context, identity port.RepositoryIdentity) (bool, error) {
	result := repository.invoke(ctx, identity.Root, nil, "diff", "--name-only", "--diff-filter=U")
	if result.err != nil {
		return false, repository.commandProblem(problem.CodeGitCommandFailed, identity, "inspect unresolved Git conflicts", result)
	}
	return strings.TrimSpace(result.stdout) != "", nil
}

// HasStagedChanges reports whether the Git index contains changes.
func (repository *Repository) HasStagedChanges(ctx context.Context, identity port.RepositoryIdentity) (bool, error) {
	result := repository.invoke(ctx, identity.Root, nil, "diff", "--cached", "--quiet")
	switch {
	case result.err == nil:
		return false, nil
	case result.exitCode == 1:
		return true, nil
	default:
		return false, repository.commandProblem(problem.CodeGitCommandFailed, identity, "inspect staged changes", result)
	}
}

// Stage explicitly stages only the supplied paths.
func (repository *Repository) Stage(ctx context.Context, identity port.RepositoryIdentity, paths []string) error {
	if len(paths) == 0 {
		return problem.New(problem.Details{
			Code:        problem.CodeInvalidInput,
			Category:    problem.CategoryUsage,
			Field:       "stage paths",
			Expected:    "at least one explicit path",
			Rule:        "the CLI never stages all files implicitly",
			Example:     "--stage cmd/git-governance/main.go",
			Remediation: "supply each path to stage explicitly or stage files with Git before invoking the command",
		})
	}

	arguments := make([]string, 0, len(paths)+2)
	arguments = append(arguments, "add", "--")
	arguments = append(arguments, paths...)
	result := repository.invoke(ctx, identity.Root, nil, arguments...)
	if result.err != nil {
		return repository.commandProblem(problem.CodeGitCommandFailed, identity, "stage the requested paths", result)
	}
	return nil
}

// Commit creates a commit by streaming its validated message to Git. When the
// composition requires signed commits, the created object must carry a valid,
// trusted signature or the operation fails closed.
func (repository *Repository) Commit(ctx context.Context, identity port.RepositoryIdentity, message commitmsg.Message) error {
	stdin := strings.NewReader(message.String() + "\n")
	result := repository.invoke(ctx, identity.Root, stdin, "commit", "--file=-")
	if result.err != nil {
		return repository.commandProblem(problem.CodeGitCommandFailed, identity, "create the commit", result)
	}
	if !repository.requireSignedCommits {
		return nil
	}
	return repository.verifyCreatedCommitSignature(ctx, identity)
}

// Push pushes the named branch, optionally configuring its upstream.
func (repository *Repository) Push(ctx context.Context, identity port.RepositoryIdentity, name branch.BranchName, setUpstream bool) error {
	arguments := []string{"push"}
	if setUpstream {
		arguments = append(arguments, "--set-upstream")
	}
	arguments = append(arguments, identity.Remote, name.String())
	result := repository.invoke(ctx, identity.Root, nil, arguments...)
	if result.err != nil {
		return repository.commandProblem(problem.CodeGitCommandFailed, identity, "push the branch", result)
	}
	return nil
}
