// Package-level branch inventory reads. Revision and message analysis lives
// in repository_revision_analysis.go; transport probes in repository_probe.go.
package gitcli

import (
	"context"
	"sort"
	"strings"

	"github.com/t33n-software/git-governance/internal/application/port"
	"github.com/t33n-software/git-governance/internal/domain/branch"
	"github.com/t33n-software/git-governance/internal/domain/problem"
	"github.com/t33n-software/git-governance/internal/domain/ticket"
)

// CurrentBranch resolves the current branch and parses the product's canonical
// branch taxonomy.
func (repository *Repository) CurrentBranch(ctx context.Context, identity port.RepositoryIdentity) (branch.BranchName, error) {
	result := repository.invoke(ctx, identity.Root, nil, "branch", "--show-current")
	if result.err != nil {
		return branch.BranchName{}, repository.commandProblem(problem.CodeGitCommandFailed, identity, "read the current branch", result)
	}

	raw := strings.TrimSpace(result.stdout)
	if raw == "" {
		return branch.BranchName{}, problem.New(problem.Details{
			Code:        problem.CodeBranchNameInvalid,
			Category:    problem.CategoryRepository,
			Field:       "current branch",
			Expected:    "a checked-out canonical branch",
			Rule:        "detached HEAD cannot satisfy governed branch workflows",
			Example:     "feature/ABC-123-add-export-button",
			Remediation: "switch to a canonical branch before continuing",
		})
	}
	return branch.ParseName(raw)
}

// ValidateBranchRef delegates Git's ref-format validation after domain parsing.
func (repository *Repository) ValidateBranchRef(ctx context.Context, identity port.RepositoryIdentity, name branch.BranchName) error {
	result := repository.invoke(ctx, identity.Root, nil, "check-ref-format", "--branch", name.String())
	if result.err == nil {
		return nil
	}
	return problem.Wrap(problem.Details{
		Code:        problem.CodeBranchRefInvalid,
		Category:    problem.CategoryGovernance,
		Field:       "branch",
		Actual:      name.String(),
		Expected:    "a Git-valid branch reference",
		Rule:        "branch names must pass git check-ref-format --branch",
		Example:     "feature/ABC-123-add-export-button",
		Remediation: "use a canonical name without Git-reserved ref syntax",
	}, commandCause(result))
}

// BranchExists reports whether a local branch exists.
func (repository *Repository) BranchExists(ctx context.Context, identity port.RepositoryIdentity, name branch.BranchName) (bool, error) {
	result := repository.invoke(ctx, identity.Root, nil, "show-ref", "--verify", "--quiet", "refs/heads/"+name.String())
	switch {
	case result.err == nil:
		return true, nil
	case result.exitCode == 1:
		return false, nil
	default:
		return false, repository.commandProblem(problem.CodeGitCommandFailed, identity, "check whether the branch exists", result)
	}
}

// OfficialBranchesForTicket finds canonical official working branches carrying
// the requested ticket in either local or selected remote-tracking refs. It
// intentionally ignores noncanonical user branches because they are outside the
// product's governed namespace.
func (repository *Repository) OfficialBranchesForTicket(
	ctx context.Context,
	identity port.RepositoryIdentity,
	id ticket.ID,
) ([]branch.BranchName, error) {
	result := repository.invoke(
		ctx,
		identity.Root,
		nil,
		"for-each-ref",
		"--format=%(refname)",
		"refs/heads",
		"refs/remotes/"+identity.Remote,
	)
	if result.err != nil {
		return nil, repository.commandProblem(problem.CodeGitCommandFailed, identity, "find official branches for the ticket", result)
	}

	localPrefix := "refs/heads/"
	remotePrefix := "refs/remotes/" + identity.Remote + "/"
	found := make(map[string]branch.BranchName)
	for _, raw := range strings.Split(strings.TrimSpace(result.stdout), "\n") {
		ref := strings.TrimSpace(raw)
		if ref == "" {
			continue
		}

		var candidate string
		switch {
		case strings.HasPrefix(ref, localPrefix):
			candidate = strings.TrimPrefix(ref, localPrefix)
		case strings.HasPrefix(ref, remotePrefix):
			candidate = strings.TrimPrefix(ref, remotePrefix)
		default:
			continue
		}
		if candidate == "HEAD" {
			continue
		}

		name, err := branch.ParseName(candidate)
		if err != nil {
			continue
		}
		branchTicket, ticketScoped := name.Ticket()
		if !ticketScoped || !name.Family().IsOfficialWorkingBranch() || branchTicket.String() != id.String() {
			continue
		}
		found[name.String()] = name
	}

	names := make([]string, 0, len(found))
	for name := range found {
		names = append(names, name)
	}
	sort.Strings(names)

	resultBranches := make([]branch.BranchName, 0, len(names))
	for _, name := range names {
		resultBranches = append(resultBranches, found[name])
	}
	return resultBranches, nil
}

// LocalBranches enumerates the local canonical branches in deterministic
// order. Noncanonical local names are outside the product's governed namespace
// and are intentionally ignored.
func (repository *Repository) LocalBranches(ctx context.Context, identity port.RepositoryIdentity) ([]branch.BranchName, error) {
	result := repository.invoke(ctx, identity.Root, nil, "for-each-ref", "--format=%(refname)", "refs/heads")
	if result.err != nil {
		return nil, repository.commandProblem(problem.CodeGitCommandFailed, identity, "list local branches", result)
	}

	byName := make(map[string]branch.BranchName)
	names := make([]string, 0)
	for _, raw := range strings.Split(strings.TrimSpace(result.stdout), "\n") {
		ref := strings.TrimSpace(raw)
		if ref == "" {
			continue
		}
		name, err := branch.ParseName(strings.TrimPrefix(ref, "refs/heads/"))
		if err != nil {
			continue
		}
		if _, found := byName[name.String()]; found {
			continue
		}
		byName[name.String()] = name
		names = append(names, name.String())
	}
	sort.Strings(names)

	branches := make([]branch.BranchName, 0, len(names))
	for _, name := range names {
		branches = append(branches, byName[name])
	}
	return branches, nil
}

// RemoteBranches enumerates the fetched remote-tracking canonical branches of
// the selected remote in deterministic order. Noncanonical names are outside
// the product's governed namespace and are intentionally ignored.
func (repository *Repository) RemoteBranches(ctx context.Context, identity port.RepositoryIdentity) ([]branch.BranchName, error) {
	remotePrefix := "refs/remotes/" + identity.Remote + "/"
	result := repository.invoke(ctx, identity.Root, nil, "for-each-ref", "--format=%(refname)", remotePrefix)
	if result.err != nil {
		return nil, repository.commandProblem(problem.CodeGitCommandFailed, identity, "list remote-tracking branches", result)
	}

	byName := make(map[string]branch.BranchName)
	names := make([]string, 0)
	for _, raw := range strings.Split(strings.TrimSpace(result.stdout), "\n") {
		ref := strings.TrimSpace(raw)
		if ref == "" {
			continue
		}
		candidate := strings.TrimPrefix(ref, remotePrefix)
		if candidate == "HEAD" {
			continue
		}
		name, err := branch.ParseName(candidate)
		if err != nil {
			continue
		}
		if _, found := byName[name.String()]; found {
			continue
		}
		byName[name.String()] = name
		names = append(names, name.String())
	}
	sort.Strings(names)

	branches := make([]branch.BranchName, 0, len(names))
	for _, name := range names {
		branches = append(branches, byName[name])
	}
	return branches, nil
}

// ReleaseTagsAt lists local release tags pointing at a fetched revision.
// ReleaseTagsAt lists local release tags pointing at a fetched revision.
func (repository *Repository) ReleaseTagsAt(ctx context.Context, identity port.RepositoryIdentity, revision string) ([]string, error) {
	result := repository.invoke(ctx, identity.Root, nil, "tag", "--points-at", revision)
	if result.err != nil {
		return nil, repository.commandProblem(problem.CodeGitCommandFailed, identity, "inspect release tags for a revision", result)
	}
	lines := strings.Split(strings.TrimSpace(result.stdout), "\n")
	tags := make([]string, 0, len(lines))
	for _, line := range lines {
		tag := strings.TrimSpace(line)
		if tag != "" {
			tags = append(tags, tag)
		}
	}
	return tags, nil
}
