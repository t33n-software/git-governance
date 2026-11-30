package gitcli

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/t33n-software/git-governance/internal/application/port"
	"github.com/t33n-software/git-governance/internal/domain/branch"
	"github.com/t33n-software/git-governance/internal/domain/problem"
)

// Workflow-base metadata storage for specialized lanes. Quality evidence and
// hotfix manifest cursors live in repository_state_records.go.

const workflowBasesConfigKey = "git-governance.workflow-bases"

// StoreWorkflowBase records the actual remote base selected by a specialized
// workflow in local Git configuration. Later hook and sync validation can use
// this value without guessing from the branch name.
func (repository *Repository) StoreWorkflowBase(ctx context.Context, identity port.RepositoryIdentity, name branch.BranchName, base branch.TargetBase) error {
	if !base.IsRemoteTracking() {
		return problem.New(problem.Details{
			Code:        problem.CodeBranchBaseInvalid,
			Category:    problem.CategoryRepository,
			Field:       "workflow base",
			Actual:      base.String(),
			Expected:    "a remote-tracking workflow base",
			Rule:        "specialized workflow bases must be reproducible by local hook validation",
			Remediation: "use a remote main, develop, release, or support base",
		})
	}
	bases, err := repository.workflowBases(ctx, identity)
	if err != nil {
		return err
	}
	bases[name.String()] = base.String()
	encoded := encodeWorkflowBases(bases)
	result := repository.invoke(ctx, identity.Root, nil, "config", "--local", workflowBasesConfigKey, string(encoded))
	if result.err != nil {
		return repository.commandProblem(problem.CodeGitCommandFailed, identity, "store workflow base metadata", result)
	}
	return nil
}

// ClearWorkflowBase removes the local base metadata for a branch after local
// cleanup. An absent entry is already clear and therefore succeeds.
func (repository *Repository) ClearWorkflowBase(
	ctx context.Context,
	identity port.RepositoryIdentity,
	name branch.BranchName,
) error {
	bases, err := repository.workflowBases(ctx, identity)
	if err != nil {
		return err
	}
	if _, found := bases[name.String()]; !found {
		return nil
	}
	delete(bases, name.String())
	encoded := encodeWorkflowBases(bases)
	result := repository.invoke(ctx, identity.Root, nil, "config", "--local", workflowBasesConfigKey, string(encoded))
	if result.err != nil {
		return repository.commandProblem(problem.CodeGitCommandFailed, identity, "clear workflow base metadata", result)
	}
	return nil
}

// WorkflowBase loads a recorded specialized workflow base for a branch.
func (repository *Repository) WorkflowBase(ctx context.Context, identity port.RepositoryIdentity, name branch.BranchName) (branch.TargetBase, bool, error) {
	bases, err := repository.workflowBases(ctx, identity)
	if err != nil {
		return branch.TargetBase{}, false, err
	}
	raw, found := bases[name.String()]
	if !found {
		return branch.TargetBase{}, false, nil
	}
	base, err := parseWorkflowBase(identity.Remote, raw)
	if err != nil {
		return branch.TargetBase{}, false, err
	}
	return base, true, nil
}

// LoadFinalQualityEvidence reads the single short-lived quality record from
// repository-local Git metadata. An absent record is a normal cache miss.
// encodeWorkflowBases cannot fail because the workflow metadata is restricted
func encodeWorkflowBases(bases map[string]string) []byte {
	encoded, _ := json.Marshal(bases)
	return encoded
}

func (repository *Repository) workflowBases(ctx context.Context, identity port.RepositoryIdentity) (map[string]string, error) {
	result := repository.invoke(ctx, identity.Root, nil, "config", "--local", "--get", workflowBasesConfigKey)
	switch {
	case result.err == nil:
		var bases map[string]string
		if err := json.Unmarshal([]byte(strings.TrimSpace(result.stdout)), &bases); err != nil {
			return nil, problem.Wrap(problem.Details{
				Code:        problem.CodeConfigurationInvalid,
				Category:    problem.CategoryConfig,
				Field:       "workflow base metadata",
				Expected:    "a valid local JSON workflow-base map",
				Rule:        "specialized workflow bases must be stored in canonical local Git metadata",
				Remediation: "remove or correct git-governance.workflow-bases in local Git configuration",
			}, err)
		}
		if bases == nil {
			bases = make(map[string]string)
		}
		return bases, nil
	case result.exitCode == 1:
		return make(map[string]string), nil
	default:
		return nil, repository.commandProblem(problem.CodeGitCommandFailed, identity, "read workflow base metadata", result)
	}
}

func parseWorkflowBase(remote, raw string) (branch.TargetBase, error) {
	prefix := remote + "/"
	if !strings.HasPrefix(raw, prefix) {
		return branch.TargetBase{}, problem.New(problem.Details{
			Code:        problem.CodeBranchBaseInvalid,
			Category:    problem.CategoryRepository,
			Field:       "workflow base metadata",
			Actual:      raw,
			Expected:    prefix + "<canonical-branch>",
			Rule:        "stored workflow bases must use the selected remote",
			Remediation: "recreate the specialized branch through git-governance",
		})
	}
	name, err := branch.ParseName(strings.TrimPrefix(raw, prefix))
	if err != nil {
		return branch.TargetBase{}, err
	}
	return branch.NewTargetBase(remote, name)
}
