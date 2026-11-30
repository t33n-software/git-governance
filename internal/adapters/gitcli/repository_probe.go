package gitcli

import (
	"context"
	"os"
	"path/filepath"
	"strings"

	"github.com/t33n-software/git-governance/internal/application/port"
	"github.com/t33n-software/git-governance/internal/domain/branch"
	"github.com/t33n-software/git-governance/internal/domain/problem"
)

// Version returns the installed Git version without requiring a repository.
func (repository *Repository) Version(ctx context.Context) (string, error) {
	result := repository.invoke(ctx, "", nil, "--version")
	if result.err != nil {
		return "", repository.commandProblem(problem.CodeGitCommandFailed, port.RepositoryIdentity{}, "read the Git version", result)
	}
	version := strings.TrimSpace(result.stdout)
	if version == "" {
		return "", problem.New(problem.Details{
			Code:        problem.CodeGitCommandFailed,
			Category:    problem.CategoryGit,
			Field:       "Git version",
			Expected:    "a non-empty version string from git --version",
			Rule:        "doctor must identify the installed Git executable",
			Remediation: "install or repair Git and retry doctor",
		})
	}
	return version, nil
}

// RemoteURL returns the configured URL for the selected remote.
func (repository *Repository) RemoteURL(ctx context.Context, identity port.RepositoryIdentity) (string, error) {
	result := repository.invoke(ctx, identity.Root, nil, "remote", "get-url", identity.Remote)
	if result.err != nil {
		return "", repository.commandProblem(problem.CodeGitCommandFailed, identity, "read the selected remote URL", result)
	}
	url := strings.TrimSpace(result.stdout)
	if url == "" {
		return "", problem.New(problem.Details{
			Code:        problem.CodeGitCommandFailed,
			Category:    problem.CategoryRepository,
			Field:       "remote",
			Actual:      identity.Remote,
			Expected:    "a configured remote URL",
			Rule:        "the selected remote must resolve to a configured URL",
			Remediation: "configure the remote or select an existing --remote",
		})
	}
	return url, nil
}

// doctorProbeRef is the reserved product-owned reference targeted by the
// transport authentication probe. It lives outside every branch and tag
// namespace, so no branch or tag ruleset evaluates it, and a dry-run creation
// is always a fast-forward: the outcome binds only to transport
// authentication and write authorization, never to repository-local branch
// state. The behavioral contract is documented in docs/usage/diagnostics.md.
const doctorProbeRef = "refs/git-governance/doctor-probe"

// CheckTransportAuthentication verifies that the selected Git transport can
// authenticate and authorize a dry-run creation of the reserved probe
// reference. The probe deliberately avoids the currently checked-out branch:
// a creation is always a fast-forward, so the result is independent of the
// checkout shape (a detached HEAD probes identically) and of a local shared
// line lagging its fetched remote-tracking reference, which the governed
// model declares expected and harmless. Git does not mutate refs for
// --dry-run, and the command disables terminal prompts so doctor remains
// non-interactive. The behavioral contract is documented in
// docs/usage/diagnostics.md.
func (repository *Repository) CheckTransportAuthentication(
	ctx context.Context,
	identity port.RepositoryIdentity,
) error {
	result := repository.invokeNoPrompt(
		ctx,
		identity.Root,
		nil,
		"push",
		"--dry-run",
		"--no-verify",
		"--porcelain",
		identity.Remote,
		"HEAD:"+doctorProbeRef,
	)
	if result.err != nil {
		return repository.gitAuthenticationProblem(identity, "perform an authenticated dry-run push", result)
	}
	return nil
}

// ActiveOperation reports an in-progress rebase, merge, or cherry-pick without
// mutating Git state.
func (repository *Repository) ActiveOperation(ctx context.Context, identity port.RepositoryIdentity) (string, bool, error) {
	for _, candidate := range []struct {
		name string
		path string
	}{
		{name: "rebase", path: "rebase-merge"},
		{name: "rebase", path: "rebase-apply"},
		{name: "merge", path: "MERGE_HEAD"},
		{name: "cherry-pick", path: "CHERRY_PICK_HEAD"},
	} {
		result := repository.invoke(ctx, identity.Root, nil, "rev-parse", "--git-path", candidate.path)
		if result.err != nil {
			return "", false, repository.commandProblem(problem.CodeGitCommandFailed, identity, "inspect active Git operations", result)
		}
		path := strings.TrimSpace(result.stdout)
		if path == "" {
			return "", false, problem.New(problem.Details{
				Code:        problem.CodeGitCommandFailed,
				Category:    problem.CategoryRepository,
				Field:       "Git operation state",
				Expected:    "a path returned by git rev-parse --git-path",
				Rule:        "doctor must locate Git operation state through Git",
				Remediation: "repair the repository metadata and retry doctor",
			})
		}
		if !filepath.IsAbs(path) {
			path = filepath.Join(identity.Root, path)
		}
		if _, err := os.Stat(path); err == nil {
			return candidate.name, true, nil
		} else if !os.IsNotExist(err) {
			return "", false, problem.Wrap(problem.Details{
				Code:        problem.CodeGitCommandFailed,
				Category:    problem.CategoryRepository,
				Field:       "Git operation state",
				Actual:      path,
				Expected:    "an accessible Git operation marker",
				Rule:        "doctor must inspect Git operation markers safely",
				Remediation: "check repository permissions and retry doctor",
			}, err)
		}
	}
	return "", false, nil
}

// PausedRebaseBranch resolves the canonical branch carried by a paused rebase
// in the addressed worktree. Git detaches HEAD while a rebase is paused, so
// the branch survives only in the operation state: rebase-merge/head-name for
// a merge-backend rebase, rebase-apply/head-name for an am-backend rebase. An
// absent marker or a noncanonical recorded reference reports "not found" so
// the caller keeps its own fail-closed resume preflight instead of guessing.
// Canonical convention: docs/conventions/branches/resume-branch-derivation.md.
func (repository *Repository) PausedRebaseBranch(
	ctx context.Context,
	identity port.RepositoryIdentity,
) (branch.BranchName, bool, error) {
	for _, candidate := range []string{"rebase-merge/head-name", "rebase-apply/head-name"} {
		result := repository.invoke(ctx, identity.Root, nil, "rev-parse", "--git-path", candidate)
		if result.err != nil {
			return branch.BranchName{}, false, repository.commandProblem(
				problem.CodeGitCommandFailed,
				identity,
				"inspect the paused rebase state",
				result,
			)
		}
		path := strings.TrimSpace(result.stdout)
		if path == "" {
			return branch.BranchName{}, false, problem.New(problem.Details{
				Code:        problem.CodeGitCommandFailed,
				Category:    problem.CategoryRepository,
				Field:       "Git operation state",
				Expected:    "a path returned by git rev-parse --git-path",
				Rule:        "a paused rebase is located through Git's own operation-state path",
				Remediation: "repair the repository metadata and retry the resume",
			})
		}
		if !filepath.IsAbs(path) {
			path = filepath.Join(identity.Root, path)
		}
		raw, err := os.ReadFile(path)
		if err != nil {
			if os.IsNotExist(err) {
				continue
			}
			return branch.BranchName{}, false, problem.Wrap(problem.Details{
				Code:        problem.CodeGitCommandFailed,
				Category:    problem.CategoryRepository,
				Field:       "Git operation state",
				Actual:      path,
				Expected:    "a readable paused rebase head reference",
				Rule:        "a paused rebase branch is read from the operation-state file Git recorded",
				Remediation: "check repository permissions and retry the resume",
			}, err)
		}
		ref := strings.TrimSpace(string(raw))
		if !strings.HasPrefix(ref, "refs/heads/") {
			return branch.BranchName{}, false, nil
		}
		name, err := branch.ParseName(strings.TrimPrefix(ref, "refs/heads/"))
		if err != nil {
			return branch.BranchName{}, false, nil
		}
		return name, true, nil
	}
	return branch.BranchName{}, false, nil
}

// HasCommits reports whether HEAD resolves to at least one commit.
func (repository *Repository) HasCommits(ctx context.Context, identity port.RepositoryIdentity) (bool, error) {
	result := repository.invoke(ctx, identity.Root, nil, "rev-parse", "--verify", "--quiet", "HEAD")
	switch {
	case result.err == nil:
		return true, nil
	case result.exitCode == 1:
		return false, nil
	default:
		return false, repository.commandProblem(problem.CodeGitCommandFailed, identity, "determine whether HEAD exists", result)
	}
}

// IsWorktreeClean reports whether tracked and untracked files are unchanged.
func (repository *Repository) IsWorktreeClean(ctx context.Context, identity port.RepositoryIdentity) (bool, error) {
	result := repository.invoke(ctx, identity.Root, nil, "status", "--porcelain=v1", "--untracked-files=normal")
	if result.err != nil {
		return false, repository.commandProblem(problem.CodeGitCommandFailed, identity, "inspect the worktree", result)
	}
	return strings.TrimSpace(result.stdout) == "", nil
}
