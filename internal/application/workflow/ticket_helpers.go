package workflow

import (
	"context"

	branchapp "github.com/t33n-software/git-governance/internal/application/branch"
	"github.com/t33n-software/git-governance/internal/application/port"
	"github.com/t33n-software/git-governance/internal/domain/branch"
	"github.com/t33n-software/git-governance/internal/domain/problem"
)

func (service *TicketService) validateCommitSeries(ctx context.Context, repository port.RepositoryIdentity, name branch.BranchName, base branch.TargetBase) error {
	messages, err := service.git.CommitMessagesSince(ctx, repository, base)
	if err != nil {
		return err
	}
	return branchapp.ValidateCommitSeries(name, messages)
}

func (service *TicketService) runFinalQuality(
	ctx context.Context,
	repository port.RepositoryIdentity,
	name branch.BranchName,
	base branch.TargetBase,
) (port.QualityResult, error) {
	if service.finalQuality != nil {
		return service.finalQuality.RunAndRecord(ctx, repository, name, base)
	}
	if service.quality == nil {
		return port.QualityResult{
			Status: port.QualityUnconfigured,
			Detail: "no quality runner is configured",
		}, nil
	}
	return service.quality.Run(ctx, repository, port.QualityRequest{
		Families: []branch.Family{name.Family()},
	})
}

func resolveTicketBase(
	name branch.BranchName,
	repository port.RepositoryIdentity,
	explicit *branch.TargetBase,
	workflowManaged bool,
) (branch.TargetBase, error) {
	if base, found, err := name.Family().DefaultTargetBase(repository.Remote); err != nil {
		return branch.TargetBase{}, err
	} else if found {
		if explicit != nil && explicit.String() != base.String() {
			if workflowManaged && isWorkflowManagedTicketBase(name.Family(), *explicit) {
				return *explicit, nil
			}
			return branch.TargetBase{}, invalidWorkflowInput(
				"regular ticket publication uses origin/develop unless a dedicated workflow selected another active line",
				"remove --base or use the dedicated stabilization or propagation workflow",
			)
		}
		return base, nil
	}
	if explicit != nil {
		if name.Family() == branch.FamilyHotfix && !isHotfixBase(*explicit) {
			return branch.TargetBase{}, invalidWorkflowInput(
				"a hotfix publish target must be main, release/<semver>, or support/<major.minor>",
				"provide the same active line from which the hotfix branch was created",
			)
		}
		return *explicit, nil
	}
	return branch.TargetBase{}, invalidWorkflowInput(
		"this ticket branch family requires an explicit target base",
		"provide --base for the actual hotfix target line",
	)
}

func resolvePullRequestTarget(
	name branch.BranchName,
	base branch.TargetBase,
	explicit *branch.BranchName,
	workflowManaged bool,
) (branch.BranchName, error) {
	target := mustDevelop()
	if name.Family() == branch.FamilyHotfix ||
		(workflowManaged &&
			(name.Family() == branch.FamilyFix ||
				name.Family() == branch.FamilyDocs ||
				name.Family() == branch.FamilyChore) &&
			base.Branch().Family() != branch.FamilyDevelop) {
		target = base.Branch()
	}
	if explicit != nil && explicit.String() != target.String() {
		return branch.BranchName{}, invalidWorkflowInput(
			"the pull request target must match the branch workflow target line",
			"remove --target or supply the actual affected or integration line",
		)
	}
	return target, nil
}

func isHotfixBase(base branch.TargetBase) bool {
	switch base.Branch().Family() {
	case branch.FamilyMain, branch.FamilyRelease, branch.FamilySupport:
		return true
	default:
		return false
	}
}

func isSharedLineBase(base branch.TargetBase) bool {
	switch base.Branch().Family() {
	case branch.FamilyMain, branch.FamilyDevelop, branch.FamilyRelease, branch.FamilySupport:
		return true
	default:
		return false
	}
}

func isWorkflowManagedTicketBase(family branch.Family, base branch.TargetBase) bool {
	switch family {
	case branch.FamilyFix:
		return isSharedLineBase(base)
	case branch.FamilyDocs, branch.FamilyChore:
		return base.Branch().Family() == branch.FamilyRelease
	default:
		return false
	}
}

func mustDevelop() branch.BranchName {
	// This literal is part of the product's fixed branch taxonomy and is
	// independently validated by the branch domain tests.
	name, _ := branch.ParseName("develop")
	return name
}

func invalidWorkflowInput(rule, remediation string) error {
	return problem.New(problem.Details{
		Code:        problem.CodeInvalidInput,
		Category:    problem.CategoryGovernance,
		Field:       "workflow",
		Expected:    "a valid workflow request",
		Rule:        rule,
		Remediation: remediation,
	})
}

func repositoryRequired() error {
	return problem.New(problem.Details{
		Code:        problem.CodeRepositoryNotFound,
		Category:    problem.CategoryRepository,
		Field:       "repository",
		Expected:    "a discovered local Git repository",
		Rule:        "workflow operations require a repository root",
		Remediation: "run from a Git repository or pass --repo",
	})
}

func internalDependencyError(name string) error {
	return problem.New(problem.Details{
		Code:        problem.CodeInternal,
		Category:    problem.CategoryInternal,
		Field:       "dependency",
		Actual:      name,
		Expected:    "a configured workflow dependency",
		Rule:        "workflow services are composed with required use cases and adapters",
		Remediation: "fix the composition root",
	})
}
