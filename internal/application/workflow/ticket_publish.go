package workflow

import (
	"context"
	"strings"

	branchapp "github.com/t33n-software/git-governance/internal/application/branch"
	"github.com/t33n-software/git-governance/internal/application/port"
	"github.com/t33n-software/git-governance/internal/domain/branch"
	"github.com/t33n-software/git-governance/internal/domain/commitmsg"
	"github.com/t33n-software/git-governance/internal/domain/problem"
)

// PublishTicketRequest describes the handoff from completed local work to a
// push and provider-neutral pull request. Body carries the mandatory
// pull-request description required by
// docs/conventions/pull-requests/description-mandate.md whenever
// CreatePullRequest is set.
type PublishTicketRequest struct {
	Repository        port.RepositoryIdentity
	Branch            branch.BranchName
	Base              *branch.TargetBase
	Target            *branch.BranchName
	ScratchTarget     *branch.BranchName
	ScratchMessage    *commitmsg.Message
	WorkflowManaged   bool
	Push              bool
	CreatePullRequest bool
	Draft             bool
	Body              string
	DryRun            bool
}

// PublishTicketResult contains the push status and provider-neutral PR intent.
type PublishTicketResult struct {
	Branch                branch.BranchName
	Sync                  branchapp.SyncResult
	Pushed                bool
	PullRequest           port.PullRequest
	PublishedURL          string
	IntegrationLineReturn *IntegrationLineReturn
	DryRun                bool
	ScratchMerge          *branchapp.ScratchMergeResult
	Quality               port.QualityResult
	PostMutationQuality   *port.QualityResult
}

// PublishTicket validates the complete local commit series, runs quality
// gates, synchronizes the base safely, and emits a pull request intent.
// Programmatic callers may explicitly request its push and provider publication.
func (service *TicketService) PublishTicket(ctx context.Context, request PublishTicketRequest) (PublishTicketResult, error) {
	if service.branches == nil || service.sync == nil || service.git == nil {
		return PublishTicketResult{}, internalDependencyError("ticket workflow services")
	}
	if request.Branch.IsZero() {
		return PublishTicketResult{}, invalidWorkflowInput(
			"ticket publish requires a canonical ticket branch",
			"run this workflow from a scratch or official ticket branch",
		)
	}
	if request.Branch.Family() != branch.FamilyScratch && !request.Branch.Family().IsOfficialWorkingBranch() {
		return PublishTicketResult{}, invalidWorkflowInput(
			"ticket publish requires an official ticket branch",
			"run this workflow from feature, fix, docs, refactor, chore, test, perf, or hotfix work",
		)
	}
	if request.CreatePullRequest && !request.Push {
		return PublishTicketResult{}, invalidWorkflowInput(
			"pull-request creation requires an explicit branch push",
			"set Push before requesting provider pull-request creation",
		)
	}
	if request.CreatePullRequest && strings.TrimSpace(request.Body) == "" {
		return PublishTicketResult{}, pullRequestBodyRequired()
	}

	repository := request.Repository
	if repository.Remote == "" {
		repository.Remote = "origin"
	}
	if repository.Root == "" {
		return PublishTicketResult{}, repositoryRequired()
	}

	var scratchMerge *branchapp.ScratchMergeResult
	if request.Branch.Family() == branch.FamilyScratch {
		if service.scratch == nil {
			return PublishTicketResult{}, internalDependencyError("scratch merger")
		}
		if request.ScratchMessage == nil {
			return PublishTicketResult{}, invalidWorkflowInput(
				"publishing from scratch requires a validated squash commit message",
				"provide a Conventional Commit message for the transfer into the official branch",
			)
		}
		merged, err := service.scratch.Merge(ctx, branchapp.ScratchMergeRequest{
			Repository: repository,
			Source:     request.Branch,
			Target:     request.ScratchTarget,
			Message:    *request.ScratchMessage,
			DryRun:     request.DryRun,
		})
		if err != nil {
			return PublishTicketResult{}, err
		}
		scratchMerge = &merged
		request.Branch = merged.Target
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
	pullRequest := newTicketPullRequest(validation.Name, target, request.Draft, request.Body)
	if scratchMerge != nil && request.DryRun {
		return PublishTicketResult{
			Branch:       validation.Name,
			PullRequest:  pullRequest,
			DryRun:       true,
			ScratchMerge: scratchMerge,
			Sync: branchapp.SyncResult{
				Name:              validation.Name,
				RecommendedAction: "planned",
			},
			Quality: port.QualityResult{
				Status: port.QualitySkipped,
				Detail: "quality gates are not executed during dry-run",
			},
		}, nil
	}

	if !request.DryRun {
		if err := service.git.Fetch(ctx, repository); err != nil {
			return PublishTicketResult{}, err
		}
	}
	if err := service.validateCommitSeries(ctx, repository, validation.Name, base); err != nil {
		return PublishTicketResult{}, err
	}
	syncResult, err := service.sync.Sync(ctx, branchapp.SyncRequest{
		Repository:               repository,
		Name:                     validation.Name,
		Base:                     &base,
		Strategy:                 branchapp.SyncAuto,
		DryRun:                   request.DryRun,
		SkipFetch:                true,
		WorkflowManaged:          request.WorkflowManaged,
		DeferPostMutationQuality: true,
	})
	if err != nil {
		return PublishTicketResult{}, err
	}
	if syncResult.Mutated {
		if err := service.validateCommitSeries(ctx, repository, validation.Name, base); err != nil {
			return PublishTicketResult{}, err
		}
	}
	quality := port.QualityResult{
		Status: port.QualitySkipped,
		Detail: "quality gates are not executed during dry-run",
	}
	if !request.DryRun {
		quality, err = service.runFinalQuality(ctx, repository, validation.Name, base)
		if err != nil {
			return PublishTicketResult{}, err
		}
	}

	result := PublishTicketResult{
		Branch:       validation.Name,
		Sync:         syncResult,
		PullRequest:  pullRequest,
		DryRun:       request.DryRun,
		ScratchMerge: scratchMerge,
		Quality:      quality,
	}
	if syncResult.Mutated {
		result.PostMutationQuality = &quality
	}
	if request.DryRun {
		return result, nil
	}
	if request.Push {
		if err := service.PushPreparedTicket(ctx, repository, validation.Name, &syncResult.Base, request.WorkflowManaged); err != nil {
			return PublishTicketResult{}, err
		}
		result.Pushed = true
	}
	if request.CreatePullRequest {
		publication, err := service.PublishPullRequest(ctx, repository, pullRequest)
		if err != nil {
			return PublishTicketResult{}, err
		}
		result.PublishedURL = publication.URL
		result.IntegrationLineReturn = publication.IntegrationLineReturn
	}
	return result, nil
}

// PushPreparedTicket performs the final pre-push validation, verifies the Git
// transport authentication of the selected repository when the composition
// enables the preflight, and configures the upstream only when the branch has
// not yet been published.
func (service *TicketService) PushPreparedTicket(
	ctx context.Context,
	repository port.RepositoryIdentity,
	name branch.BranchName,
	base *branch.TargetBase,
	workflowManaged bool,
) error {
	if service.sync == nil || service.git == nil {
		return internalDependencyError("ticket publication services")
	}
	if !name.Family().IsOfficialWorkingBranch() {
		return invalidWorkflowInput(
			"only official ticket branches can be pushed by ticket publication",
			"complete any scratch transfer before publishing",
		)
	}
	if err := service.refuseMergedReviewContext(ctx, repository, name); err != nil {
		return err
	}
	validation, err := service.sync.ValidatePrePush(ctx, branchapp.PrePushRequest{
		Repository:      repository,
		Name:            name,
		Base:            base,
		WorkflowManaged: workflowManaged,
	})
	if err != nil {
		return err
	}
	if service.transportAuthPreflight {
		if err := verifyTransportAuthentication(ctx, service.git, repository); err != nil {
			return err
		}
	}
	return service.git.Push(ctx, repository, name, validation.Publication == branch.PublicationUnpublished)
}

// refuseMergedReviewContext closes the push boundary for a ticket branch whose
// newest pull request record is merged. The merged review context is terminal:
// continuation work belongs to a fresh ticket through the governed worktree
// and ticket start chain. Compositions without the provider inventory keep the
// documented legacy behavior; provider read failures propagate fail-closed.
func (service *TicketService) refuseMergedReviewContext(
	ctx context.Context,
	repository port.RepositoryIdentity,
	name branch.BranchName,
) error {
	if service.pullRequests == nil {
		return nil
	}
	id, isTicket := name.Ticket()
	if !isTicket {
		return nil
	}
	remoteURL, err := service.git.RemoteURL(ctx, repository)
	if err != nil {
		return err
	}
	inventory, err := service.pullRequests.ListPullRequests(ctx, port.PullRequestInventoryQuery{
		Repository: repository,
		RemoteURL:  remoteURL,
	})
	if err != nil {
		return err
	}
	newest, found := newestPullRequestForTicket(inventory, id)
	if found && string(newest.State) == ticketStatusStateMerged {
		return problem.New(problem.Details{
			Code:        problem.CodeBranchPullRequestMerged,
			Category:    problem.CategoryGovernance,
			Field:       "pull request continuation",
			Actual:      name.String(),
			Expected:    "an open review context for the official ticket branch",
			Rule:        "a ticket branch whose newest pull request is merged never continues with further pushes",
			Remediation: "start a fresh ticket through the governed worktree start and ticket start chain",
		})
	}
	return nil
}
