package workflow

import (
	"context"

	branchapp "github.com/t33n-software/git-governance/internal/application/branch"
	"github.com/t33n-software/git-governance/internal/application/port"
	"github.com/t33n-software/git-governance/internal/domain/branch"
)

// ResumeTicketPublishRequest identifies a ticket publication that paused on a
// rebase conflict. The branch must be the official branch being published; a
// scratch transfer is completed before the rebase can start. Body carries the
// mandatory pull-request description required by
// docs/conventions/pull-requests/description-mandate.md for the continued
// publication.
type ResumeTicketPublishRequest struct {
	Repository      port.RepositoryIdentity
	Branch          branch.BranchName
	Base            *branch.TargetBase
	Target          *branch.BranchName
	WorkflowManaged bool
	Draft           bool
	Body            string
}

// ResumeTicketPublish continues an already resolved rebase and revalidates the
// resulting branch before the caller offers the next publication step.
func (service *TicketService) ResumeTicketPublish(ctx context.Context, request ResumeTicketPublishRequest) (PublishTicketResult, error) {
	if service.branches == nil || service.sync == nil || service.git == nil {
		return PublishTicketResult{}, internalDependencyError("ticket workflow services")
	}
	if request.Branch.IsZero() || !request.Branch.Family().IsOfficialWorkingBranch() {
		return PublishTicketResult{}, invalidWorkflowInput(
			"rebase resumption requires an official ticket branch",
			"resolve the active rebase on the official ticket branch, then select Retry",
		)
	}
	repository := request.Repository
	if repository.Remote == "" {
		repository.Remote = "origin"
	}
	if repository.Root == "" {
		return PublishTicketResult{}, repositoryRequired()
	}

	validation, err := service.branches.Validate(ctx, branchapp.ValidateRequest{
		Repository: repository,
		Name:       request.Branch,
	})
	if err != nil {
		return PublishTicketResult{}, err
	}
	baseInput := request.Base
	if baseInput == nil && validation.Name.Family().MayUseWorkflowBase() {
		storedBase, found, err := service.git.WorkflowBase(ctx, repository, validation.Name)
		if err != nil {
			return PublishTicketResult{}, err
		}
		if found {
			baseInput = &storedBase
		}
	}
	base, err := resolveTicketBase(validation.Name, repository, baseInput, request.WorkflowManaged)
	if err != nil {
		return PublishTicketResult{}, err
	}
	target, err := resolvePullRequestTarget(validation.Name, base, request.Target, request.WorkflowManaged)
	if err != nil {
		return PublishTicketResult{}, err
	}
	syncResult, err := service.sync.ResumeRebase(ctx, branchapp.ResumeRebaseRequest{
		Repository:               repository,
		Name:                     validation.Name,
		Base:                     &base,
		WorkflowManaged:          request.WorkflowManaged,
		DeferPostMutationQuality: true,
	})
	if err != nil {
		return PublishTicketResult{}, err
	}
	if err := service.validateCommitSeries(ctx, repository, validation.Name, base); err != nil {
		return PublishTicketResult{}, err
	}
	quality, err := service.runFinalQuality(ctx, repository, validation.Name, base)
	if err != nil {
		return PublishTicketResult{}, err
	}
	result := PublishTicketResult{
		Branch:              validation.Name,
		Sync:                syncResult,
		PullRequest:         newTicketPullRequest(validation.Name, target, request.Draft, request.Body),
		Quality:             quality,
		PostMutationQuality: &quality,
	}
	return result, nil
}
