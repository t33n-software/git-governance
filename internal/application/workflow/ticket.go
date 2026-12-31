// Package workflow composes branch and commit use cases into bounded,
// resumable Git workflows without spawning the CLI recursively.
package workflow

import (
	"context"

	branchapp "github.com/t33n-software/git-governance/internal/application/branch"
	"github.com/t33n-software/git-governance/internal/application/port"
	"github.com/t33n-software/git-governance/internal/domain/branch"
	"github.com/t33n-software/git-governance/internal/domain/ticket"
)

// TicketService owns the bounded ticket start and publish workflows. The
// publication surface lives in ticket_publish.go, the resume surface in
// ticket_publish_resume.go, the provider publication in ticket_publication.go,
// and the shared helpers in ticket_helpers.go.
type TicketService struct {
	branches              *branchapp.Service
	sync                  *branchapp.Synchronizer
	scratch               *branchapp.ScratchMerger
	git                   port.GitRepository
	quality               port.QualityRunner
	finalQuality          *branchapp.FinalQualityGate
	publisher             port.PullRequestPublisher
	// pullRequests carries the optional provider inventory capability behind the
	// merged-review-context push guard. Compositions without it keep publishing
	// under today's behavior; compositions with it refuse to continue a merged
	// review context instead of silently stacking commits onto it.
	pullRequests          port.PullRequestInventoryLister
	integrationLineReturn bool
	// transportAuthPreflight enables the non-interactive transport probe
	// before the first push of a publication. Local operator compositions
	// keep it enabled; server-side controller compositions with their own
	// credential lifecycle disable it explicitly.
	transportAuthPreflight bool
}

// NewTicketService creates the ticket workflow service.
func NewTicketService(
	branches *branchapp.Service,
	sync *branchapp.Synchronizer,
	git port.GitRepository,
	quality port.QualityRunner,
	publisher port.PullRequestPublisher,
) *TicketService {
	return &TicketService{
		branches:  branches,
		sync:      sync,
		git:       git,
		quality:   quality,
		publisher: publisher,
	}
}

// WithScratchMerger adds the reusable scratch-transfer use case to ticket
// publication without changing the regular ticket workflow composition.
func (service *TicketService) WithScratchMerger(merger *branchapp.ScratchMerger) *TicketService {
	service.scratch = merger
	return service
}

// WithFinalQualityGate ensures final publication quality is bound to the
// post-synchronization candidate before pre-push validation can reuse it.
func (service *TicketService) WithFinalQualityGate(gate *branchapp.FinalQualityGate) *TicketService {
	service.finalQuality = gate
	return service
}

// WithIntegrationLineReturn enables the governed post-publication transition
// of the local workspace back to the develop integration line. Server-side
// controller compositions leave it disabled so an ephemeral checkout is never
// switched after a publication.
func (service *TicketService) WithIntegrationLineReturn(enabled bool) *TicketService {
	service.integrationLineReturn = enabled
	return service
}

// WithTransportAuthPreflight enables or disables the non-interactive Git
// transport authentication probe before the first push of a publication. The
// composition root enables it for local operator work; compositions without
// an interactive credential lifecycle (server-side controllers) disable it and
// rely on the named transport-authentication verdict of the shared command
// seam instead.
func (service *TicketService) WithTransportAuthPreflight(enabled bool) *TicketService {
	service.transportAuthPreflight = enabled
	return service
}

// WithPullRequestInventory binds the optional provider inventory capability
// that measures the review outcome at the push boundary. The publication
// behavior of compositions without it stays unchanged.
func (service *TicketService) WithPullRequestInventory(lister port.PullRequestInventoryLister) *TicketService {
	service.pullRequests = lister
	return service
}

// StartTicketRequest describes normal ticket work from develop.
type StartTicketRequest struct {
	Repository    port.RepositoryIdentity
	Family        branch.Family
	Ticket        ticket.ID
	Slug          branch.Slug
	CreateScratch bool
	ScratchSlug   branch.Slug
	DryRun        bool
}

// StartTicketResult identifies the official and optional scratch branches.
type StartTicketResult struct {
	Official branchapp.CreateResult
	Scratch  *branchapp.CreateResult
	Active   branch.BranchName
}

// StartTicket creates one official regular ticket branch and, optionally, a
// private scratch branch from it. It ends at the active branch and deliberately
// does not continue into the development or pull-request phase.
func (service *TicketService) StartTicket(ctx context.Context, request StartTicketRequest) (StartTicketResult, error) {
	if service.branches == nil {
		return StartTicketResult{}, internalDependencyError("branch service")
	}
	if request.Family != branch.FamilyFeature &&
		request.Family != branch.FamilyFix &&
		request.Family != branch.FamilyDocs &&
		request.Family != branch.FamilyRefactor &&
		request.Family != branch.FamilyChore &&
		request.Family != branch.FamilyTest &&
		request.Family != branch.FamilyPerf {
		return StartTicketResult{}, invalidWorkflowInput(
			"regular ticket start accepts feature, fix, docs, refactor, chore, test, or perf",
			"select a regular ticket family or use the hotfix/release workflow",
		)
	}

	if err := service.requireTaskWorktree(ctx, request.Repository); err != nil {
		return StartTicketResult{}, err
	}

	switchToOfficial := true
	official, err := service.branches.Create(ctx, branchapp.CreateRequest{
		Repository: request.Repository,
		Family:     request.Family,
		Ticket:     request.Ticket,
		Slug:       request.Slug,
		Switch:     &switchToOfficial,
		DryRun:     request.DryRun,
	})
	if err != nil {
		return StartTicketResult{}, err
	}
	result := StartTicketResult{
		Official: official,
		Active:   official.Name,
	}
	if !request.CreateScratch {
		return result, nil
	}

	scratchSlug := request.ScratchSlug
	if scratchSlug.String() == "" {
		scratchSlug, err = branch.ParseSlug(request.Slug.String() + "-exploration")
		if err != nil {
			return StartTicketResult{}, err
		}
	}
	// official.Name was just created by the branch service and is therefore a
	// canonical local branch name. NewLocalBase cannot reject that invariant.
	localBase, _ := branch.NewLocalBase(official.Name)
	switchToScratch := true
	scratch, err := service.branches.Create(ctx, branchapp.CreateRequest{
		Repository: request.Repository,
		Family:     branch.FamilyScratch,
		Ticket:     request.Ticket,
		Slug:       scratchSlug,
		Base:       &localBase,
		Switch:     &switchToScratch,
		DryRun:     request.DryRun,
		SkipFetch:  true,
	})
	if err != nil {
		return StartTicketResult{}, err
	}
	result.Scratch = &scratch
	result.Active = scratch.Name
	return result, nil
}
