package gitcli

import (
	"context"

	"github.com/t33n-software/git-governance/internal/application/port"
	"github.com/t33n-software/git-governance/internal/domain/branch"
	"github.com/t33n-software/git-governance/internal/domain/problem"
)

// TargetBaseExists checks the fetched remote-tracking reference used to create
// or synchronize a branch. A missing base is a normal repository state, not a
// failed Git operation.
func (repository *Repository) TargetBaseExists(
	ctx context.Context,
	identity port.RepositoryIdentity,
	base branch.TargetBase,
) (bool, error) {
	if !base.IsRemoteTracking() {
		return false, problem.New(problem.Details{
			Code:        problem.CodeBranchBaseInvalid,
			Category:    problem.CategoryRepository,
			Field:       "target base",
			Actual:      base.String(),
			Expected:    "a remote-tracking target base",
			Rule:        "remote branch creation checks the fetched selected remote",
			Example:     identity.Remote + "/develop",
			Remediation: "select a canonical remote target base",
		})
	}
	result := repository.invoke(
		ctx,
		identity.Root,
		nil,
		"show-ref",
		"--verify",
		"--quiet",
		"refs/remotes/"+base.String(),
	)
	switch {
	case result.err == nil:
		return true, nil
	case result.exitCode == 1:
		return false, nil
	default:
		return false, repository.commandProblem(problem.CodeGitCommandFailed, identity, "verify the fetched target base", result)
	}
}

// CreateBranch creates a branch directly from its remote-tracking target base.
// It switches to the branch only when switchTo is true.
func (repository *Repository) CreateBranch(ctx context.Context, identity port.RepositoryIdentity, name branch.BranchName, base branch.TargetBase, switchTo bool) error {
	arguments := []string{"branch", name.String(), base.String()}
	action := "create the branch"
	if switchTo {
		arguments = []string{"switch", "-c", name.String(), base.String()}
		action = "create and switch to the branch"
	}
	result := repository.invoke(ctx, identity.Root, nil, arguments...)
	if result.err != nil {
		return repository.commandProblem(problem.CodeGitCommandFailed, identity, action, result)
	}
	return nil
}

// SwitchBranch switches to an existing canonical branch.
func (repository *Repository) SwitchBranch(ctx context.Context, identity port.RepositoryIdentity, name branch.BranchName) error {
	result := repository.invoke(ctx, identity.Root, nil, "switch", name.String())
	if result.err != nil {
		return repository.commandProblem(problem.CodeGitCommandFailed, identity, "switch branches", result)
	}
	return nil
}

// DeleteLocalBranch removes a completed local branch. Scratch branches may use
// force deletion because they are explicitly private and disposable.
func (repository *Repository) DeleteLocalBranch(ctx context.Context, identity port.RepositoryIdentity, name branch.BranchName, force bool) error {
	option := "-d"
	if force {
		option = "-D"
	}
	result := repository.invoke(ctx, identity.Root, nil, "branch", option, name.String())
	if result.err != nil {
		return repository.commandProblem(problem.CodeGitCommandFailed, identity, "delete the local branch", result)
	}
	return nil
}

// FastForwardBranch advances the checked-out local branch to its fetched
// remote-tracking base when — and only when — that update is a fast-forward.
// A diverged branch is reported and left untouched; no merge commit is ever
// created. The caller owns the preconditions: the branch is checked out and
// the worktree is clean.
func (repository *Repository) FastForwardBranch(
	ctx context.Context,
	identity port.RepositoryIdentity,
	name branch.BranchName,
	base branch.TargetBase,
) (port.FastForwardOutcome, error) {
	if !base.IsRemoteTracking() {
		return "", invalidFastForwardBase(base, identity.Remote)
	}
	localRevision, err := repository.ResolveRevision(ctx, identity, name.String())
	if err != nil {
		return "", err
	}
	baseRevision, err := repository.ResolveRevision(ctx, identity, base.String())
	if err != nil {
		return "", err
	}
	if localRevision == baseRevision {
		return port.FastForwardAlreadyCurrent, nil
	}
	ancestor, err := repository.canFastForward(ctx, identity, localRevision, baseRevision)
	if err != nil {
		return "", err
	}
	if !ancestor {
		return port.FastForwardDiverged, nil
	}
	result := repository.invoke(ctx, identity.Root, nil, "merge", "--ff-only", base.String())
	if result.err != nil {
		return "", repository.commandProblem(problem.CodeGitCommandFailed, identity, "fast-forward the local branch to its fetched base", result)
	}
	return port.FastForwardUpdated, nil
}

// FastForwardBranchReference advances a local branch reference to its fetched
// remote-tracking base when — and only when — that update is a fast-forward.
// The write is pinned to the resolved local revision, so a concurrent ref move
// rejects the update instead of silently losing it. The caller owns the
// preconditions: the branch exists locally and is not checked out in any
// worktree, so the reference update never touches a working tree.
func (repository *Repository) FastForwardBranchReference(
	ctx context.Context,
	identity port.RepositoryIdentity,
	name branch.BranchName,
	base branch.TargetBase,
) (port.FastForwardOutcome, error) {
	if !base.IsRemoteTracking() {
		return "", invalidFastForwardBase(base, identity.Remote)
	}
	localRevision, err := repository.ResolveRevision(ctx, identity, name.String())
	if err != nil {
		return "", err
	}
	baseRevision, err := repository.ResolveRevision(ctx, identity, base.String())
	if err != nil {
		return "", err
	}
	if localRevision == baseRevision {
		return port.FastForwardAlreadyCurrent, nil
	}
	ancestor, err := repository.canFastForward(ctx, identity, localRevision, baseRevision)
	if err != nil {
		return "", err
	}
	if !ancestor {
		return port.FastForwardDiverged, nil
	}
	result := repository.invoke(
		ctx,
		identity.Root,
		nil,
		"update-ref",
		"refs/heads/"+name.String(),
		baseRevision,
		localRevision,
	)
	if result.err != nil {
		return "", repository.commandProblem(problem.CodeGitCommandFailed, identity, "fast-forward the local branch reference to its fetched base", result)
	}
	return port.FastForwardUpdated, nil
}

// invalidFastForwardBase is the single rejection of a non remote-tracking
// fast-forward base shared by both guarded fast-forward capabilities.
func invalidFastForwardBase(base branch.TargetBase, remote string) error {
	return problem.New(problem.Details{
		Code:        problem.CodeBranchBaseInvalid,
		Category:    problem.CategoryRepository,
		Field:       "target base",
		Actual:      base.String(),
		Expected:    "a remote-tracking target base",
		Rule:        "a guarded fast-forward updates a local branch only from its fetched remote-tracking reference",
		Example:     remote + "/develop",
		Remediation: "fetch the selected remote and target the fetched remote-tracking base",
	})
}

// canFastForward reports whether the local revision is an ancestor of the
// fetched base revision, which is exactly the fast-forward condition.
func (repository *Repository) canFastForward(
	ctx context.Context,
	identity port.RepositoryIdentity,
	localRevision string,
	baseRevision string,
) (bool, error) {
	result := repository.invoke(ctx, identity.Root, nil, "merge-base", "--is-ancestor", localRevision, baseRevision)
	switch {
	case result.err == nil:
		return true, nil
	case result.exitCode == 1:
		return false, nil
	default:
		return false, repository.commandProblem(problem.CodeGitCommandFailed, identity, "check whether the local branch can fast-forward", result)
	}
}
