package gitcli

import (
	"context"
	"strconv"
	"strings"

	"github.com/t33n-software/git-governance/internal/application/port"
	"github.com/t33n-software/git-governance/internal/domain/branch"
	"github.com/t33n-software/git-governance/internal/domain/problem"
)

// CommitSubjects returns the complete subject history across every reachable
// reference using explicit control separators. An unborn repository carries
// no subject history.
func (repository *Repository) CommitSubjects(ctx context.Context, identity port.RepositoryIdentity) ([]string, error) {
	result := repository.invoke(ctx, identity.Root, nil, "log", "--all", "--format=%x1e%s%x00")
	if result.err != nil {
		return nil, repository.commandProblem(problem.CodeGitCommandFailed, identity, "read the commit subject history", result)
	}
	return parseCommitMessages(result.stdout)
}

// PublicationState uses the fetched remote-tracking ref as the local,
// network-free publication signal. Callers must fetch before relying on it.
func (repository *Repository) PublicationState(ctx context.Context, identity port.RepositoryIdentity, name branch.BranchName) (branch.PublicationState, error) {
	result := repository.invoke(ctx, identity.Root, nil, "show-ref", "--verify", "--quiet", "refs/remotes/"+identity.Remote+"/"+name.String())
	switch {
	case result.err == nil:
		return branch.PublicationPublished, nil
	case result.exitCode == 1:
		return branch.PublicationUnpublished, nil
	default:
		return branch.PublicationUnknown, repository.commandProblem(problem.CodeBranchPublicationUnknown, identity, "determine branch publication state", result)
	}
}

// HasMissingBaseCommits reports whether the current HEAD lacks commits from
// the selected remote-tracking base.
func (repository *Repository) HasMissingBaseCommits(ctx context.Context, identity port.RepositoryIdentity, base branch.TargetBase) (bool, error) {
	result := repository.invoke(ctx, identity.Root, nil, "rev-list", "--count", "HEAD.."+base.String())
	if result.err != nil {
		return false, repository.commandProblem(problem.CodeBranchBaseInvalid, identity, "compare the current branch with its target base", result)
	}

	count, err := strconv.ParseInt(strings.TrimSpace(result.stdout), 10, 64)
	if err != nil || count < 0 {
		return false, problem.Wrap(problem.Details{
			Code:        problem.CodeBranchBaseInvalid,
			Category:    problem.CategoryRepository,
			Field:       "target base",
			Actual:      base.String(),
			Expected:    "a comparable remote-tracking base",
			Rule:        "Git must return a non-negative missing-commit count",
			Example:     "origin/develop",
			Remediation: "fetch the remote and verify the selected target base exists",
		}, err)
	}
	return count > 0, nil
}

// CommitMessagesSince returns complete commit messages in the range from base
// (exclusive) to HEAD. Control separators are safe because commit validation
// forbids them in governed messages.
func (repository *Repository) CommitMessagesSince(ctx context.Context, identity port.RepositoryIdentity, base branch.TargetBase) ([]string, error) {
	result := repository.invoke(ctx, identity.Root, nil, "log", "--format=%x1e%B%x00", base.String()+"..HEAD")
	if result.err != nil {
		return nil, repository.commandProblem(problem.CodeGitCommandFailed, identity, "read commit messages for the branch", result)
	}
	return parseCommitMessages(result.stdout)
}

// CountBranchAheadCommits counts the commits the named local branch carries
// that the selected remote-tracking base does not. The branch-hygiene guards
// derive the null-ahead class from the count: zero commits mean the branch
// holds nothing its base lacks, so a deletion cannot lose work the base is
// missing.
func (repository *Repository) CountBranchAheadCommits(ctx context.Context, identity port.RepositoryIdentity, name branch.BranchName, base branch.TargetBase) (int, error) {
	result := repository.invoke(ctx, identity.Root, nil, "rev-list", "--count", base.String()+".."+name.String())
	if result.err != nil {
		return 0, repository.commandProblem(problem.CodeBranchBaseInvalid, identity, "compare the branch with its target base", result)
	}
	count, err := strconv.Atoi(strings.TrimSpace(result.stdout))
	if err != nil || count < 0 {
		return 0, problem.Wrap(problem.Details{
			Code:        problem.CodeBranchBaseInvalid,
			Category:    problem.CategoryRepository,
			Field:       "target base",
			Actual:      base.String(),
			Expected:    "a comparable remote-tracking base",
			Rule:        "Git must return a non-negative ahead-commit count",
			Example:     "origin/develop",
			Remediation: "fetch the remote and verify the selected target base exists",
		}, err)
	}
	return count, nil
}

func parseCommitMessages(raw string) ([]string, error) {
	if raw == "" {
		return nil, nil
	}
	records := strings.Split(raw, "\x00")
	messages := make([]string, 0, len(records))
	for _, record := range records {
		record = strings.TrimLeft(record, "\n")
		if record == "" {
			continue
		}
		if !strings.HasPrefix(record, "\x1e") {
			return nil, problem.New(problem.Details{
				Code:        problem.CodeGitCommandFailed,
				Category:    problem.CategoryGit,
				Field:       "git log output",
				Expected:    "record-separated complete commit messages",
				Rule:        "commit history parsing uses explicit control separators",
				Remediation: "rerun the command with a supported Git version",
			})
		}
		message := strings.TrimPrefix(record, "\x1e")
		message = strings.TrimSuffix(message, "\n")
		messages = append(messages, message)
	}
	return messages, nil
}

func (repository *Repository) hasMissingBaseCommitsForRevision(
	ctx context.Context,
	identity port.RepositoryIdentity,
	base branch.TargetBase,
	revision string,
) (bool, error) {
	result := repository.invoke(ctx, identity.Root, nil, "rev-list", "--count", revision+".."+base.String())
	if result.err != nil {
		return false, repository.commandProblem(problem.CodeBranchBaseInvalid, identity, "compare the pushed revision with its target base", result)
	}
	count, err := strconv.ParseInt(strings.TrimSpace(result.stdout), 10, 64)
	if err != nil || count < 0 {
		return false, problem.Wrap(problem.Details{
			Code:        problem.CodeBranchBaseInvalid,
			Category:    problem.CategoryRepository,
			Field:       "target base",
			Actual:      base.String(),
			Expected:    "a comparable remote-tracking base",
			Rule:        "Git must return a non-negative missing-commit count",
			Example:     "origin/develop",
			Remediation: "fetch the remote and verify the selected target base exists",
		}, err)
	}
	return count > 0, nil
}

func (repository *Repository) commitMessagesSinceRevision(
	ctx context.Context,
	identity port.RepositoryIdentity,
	base branch.TargetBase,
	revision string,
) ([]string, error) {
	result := repository.invoke(ctx, identity.Root, nil, "log", "--format=%x1e%B%x00", base.String()+".."+revision)
	if result.err != nil {
		return nil, repository.commandProblem(problem.CodeGitCommandFailed, identity, "read commit messages for the pushed revision", result)
	}
	return parseCommitMessages(result.stdout)
}

func (repository *Repository) isAncestor(
	ctx context.Context,
	identity port.RepositoryIdentity,
	ancestor string,
	descendant string,
) (bool, error) {
	result := repository.invoke(ctx, identity.Root, nil, "merge-base", "--is-ancestor", ancestor, descendant)
	switch {
	case result.err == nil:
		return true, nil
	case result.exitCode == 1:
		return false, nil
	default:
		return false, repository.commandProblem(problem.CodeGitCommandFailed, identity, "check whether the pushed update is fast-forward", result)
	}
}

func zeroObjectID(value string) bool {
	return value != "" && strings.Trim(value, "0") == ""
}

// ResolveRevision resolves a ref to the exact commit object used by local
// quality evidence. It never reads a revision from untrusted metadata.
func (repository *Repository) ResolveRevision(
	ctx context.Context,
	identity port.RepositoryIdentity,
	revision string,
) (string, error) {
	result := repository.invoke(ctx, identity.Root, nil, "rev-parse", "--verify", "--quiet", revision+"^{commit}")
	if result.err != nil {
		return "", repository.commandProblem(problem.CodeGitCommandFailed, identity, "resolve a commit revision", result)
	}
	resolved := strings.ToLower(strings.TrimSpace(result.stdout))
	if !commitObjectIDPattern.MatchString(resolved) {
		return "", problem.New(problem.Details{
			Code:        problem.CodeGitCommandFailed,
			Category:    problem.CategoryGit,
			Field:       "Git revision",
			Actual:      resolved,
			Expected:    "a complete hexadecimal commit object ID",
			Rule:        "revision-bound quality evidence uses an exact commit object",
			Remediation: "repair the repository metadata and retry the publish validation",
		})
	}
	return resolved, nil
}
