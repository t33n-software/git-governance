package workflow

import (
	"context"

	"github.com/t33n-software/git-governance/internal/application/port"
	"github.com/t33n-software/git-governance/internal/application/ticketalloc"
	"github.com/t33n-software/git-governance/internal/domain/branch"
	"github.com/t33n-software/git-governance/internal/domain/problem"
	"github.com/t33n-software/git-governance/internal/domain/ticket"
)

// TicketStatusService owns the governed ticket-status query: the read-only answer to whether a
// ticket's newest pull request still permits continuation. It measures the provider review outcome
// through the shared pull-request inventory capability and never decides completion from the local
// plane alone. The completion classification itself is the same measurement the branch and worktree
// hygiene consume, so this query adds an exposure surface, not a second truth.
type TicketStatusService struct {
	git port.GitRepository
	// pullRequests carries the provider inventory capability whose records carry the review
	// outcome of a ticket. The query fails closed without it: a missing evidence surface is a
	// named verdict, never a silent "no pull request".
	pullRequests port.PullRequestInventoryLister
}

// NewTicketStatusService creates the ticket-status workflow service.
func NewTicketStatusService(git port.GitRepository) *TicketStatusService {
	return &TicketStatusService{git: git}
}

// WithPullRequestInventory binds the provider capability whose pull-request records carry the
// review-outcome evidence of the ticket status query.
func (service *TicketStatusService) WithPullRequestInventory(lister port.PullRequestInventoryLister) *TicketStatusService {
	service.pullRequests = lister
	return service
}

// TicketStatusRequest identifies one ticket whose governed review context is queried.
type TicketStatusRequest struct {
	Repository port.RepositoryIdentity
	Ticket     ticket.ID
}

// TicketStatusResult reports the measured review context of one ticket. PullRequestState is the
// closed lifecycle vocabulary of the provider inventory ("open", "merged", "closed") or "none" when
// the surface was readable and carries no record for the ticket. The reason carries the evidence
// basis of that state, so a consumer never infers continuation legality from an unexplained value.
type TicketStatusResult struct {
	Ticket              string   `json:"ticket"`
	PullRequestState    string   `json:"pullRequestState"`
	PullRequestNumber   string   `json:"pullRequestNumber,omitempty"`
	PullRequestTitle    string   `json:"pullRequestTitle,omitempty"`
	OfficialBranches    []string `json:"officialBranches,omitempty"`
	RecordedBase        string   `json:"recordedBase,omitempty"`
	WorktreePath        string   `json:"worktreePath,omitempty"`
	RemoteBranchPresent bool     `json:"remoteBranchPresent"`
	Reason              string   `json:"reason"`
}

// Status measures one ticket against the provider pull-request inventory and the local allocation
// surfaces. It mutates nothing, fetches nothing, and asks nothing: the provider state is the
// answer, while the local surfaces only report where that ticket's work currently lives. Genuine
// provider read failures propagate fail-closed; they are never degraded into "none".
func (service *TicketStatusService) Status(
	ctx context.Context,
	request TicketStatusRequest,
) (TicketStatusResult, error) {
	if service.git == nil {
		return TicketStatusResult{}, internalDependencyError("ticket status services")
	}
	if service.pullRequests == nil {
		return TicketStatusResult{}, ticketStatusCapabilityProblem("pull-request state evidence")
	}
	repository := normalizeRepositoryIdentity(request.Repository)
	remoteURL, err := service.git.RemoteURL(ctx, repository)
	if err != nil {
		return TicketStatusResult{}, err
	}
	inventory, err := service.pullRequests.ListPullRequests(ctx, port.PullRequestInventoryQuery{
		Repository: repository,
		RemoteURL:  remoteURL,
	})
	if err != nil {
		return TicketStatusResult{}, err
	}
	result := TicketStatusResult{Ticket: request.Ticket.String()}
	newest, found := newestPullRequestForTicket(inventory, request.Ticket)
	if found {
		result.PullRequestState = string(newest.State)
		result.PullRequestNumber = newest.Number
		result.PullRequestTitle = newest.Title
	} else {
		result.PullRequestState = ticketStatusStateNone
	}
	officials, err := service.git.OfficialBranchesForTicket(ctx, repository, request.Ticket)
	if err != nil {
		return TicketStatusResult{}, err
	}
	names := make([]string, 0, len(officials))
	for _, name := range officials {
		names = append(names, name.String())
	}
	result.OfficialBranches = names
	if len(officials) == 1 {
		base, baseFound, err := service.git.WorkflowBase(ctx, repository, officials[0])
		if err != nil {
			return TicketStatusResult{}, err
		}
		if baseFound {
			result.RecordedBase = base.String()
		}
		result.WorktreePath = service.taskWorktreePath(ctx, repository, request.Ticket)
		result.RemoteBranchPresent = service.branchOnRemoteSurface(ctx, repository, officials[0])
	}
	result.Reason = ticketStatusReason(&result, found)
	return result, nil
}

// taskWorktreePath resolves the registered task worktree of the ticket from the local worktree
// inventory. A composition without the listing capability reports the absence honestly by leaving
// the field empty: the review outcome never depends on this surface.
func (service *TicketStatusService) taskWorktreePath(
	ctx context.Context,
	repository port.RepositoryIdentity,
	id ticket.ID,
) string {
	lister, ok := service.git.(port.WorktreeInventoryLister)
	if !ok {
		return ""
	}
	entries, err := lister.WorktreeList(ctx, repository)
	if err != nil {
		return ""
	}
	for _, entry := range entries {
		parsed, isTask := ticketalloc.TicketFromWorktreePath(entry.Path)
		if isTask && parsed.String() == id.String() {
			return entry.Path
		}
	}
	return ""
}

// branchOnRemoteSurface reports whether the ticket branch still exists on the fetched
// remote-tracking surface, the cleanup obligation that follows a merge. A composition without the
// remote listing capability, or an unmeasurable surface, reports false with the obligation simply
// unproven; the review-outcome state stays untouched by it.
func (service *TicketStatusService) branchOnRemoteSurface(
	ctx context.Context,
	repository port.RepositoryIdentity,
	name branch.BranchName,
) bool {
	lister, ok := service.git.(port.RemoteBranchLister)
	if !ok {
		return false
	}
	refs, err := lister.RemoteBranches(ctx, repository)
	if err != nil {
		return false
	}
	return branchOnRemote(refs, name.String())
}

// ticketStatusReason binds the evidence-basis wording of every measured state. The vocabulary
// matches the branch-hygiene classes so one lifecycle fact has one name across the endpoints.
func ticketStatusReason(result *TicketStatusResult, found bool) string {
	if !found {
		return "no pull request records the review outcome of the ticket"
	}
	switch result.PullRequestState {
	case ticketStatusStateOpen:
		return "the newest pull request of the ticket is open; the branch is the review continuation context"
	case ticketStatusStateMerged:
		if result.RemoteBranchPresent {
			return "the newest pull request of the ticket is merged; the branch-cleanup obligation is still open"
		}
		return "the newest pull request of the ticket is merged; the branch is a completed handoff"
	case ticketStatusStateClosed:
		return "the newest pull request of the ticket is closed without a merge; the boundary decision belongs to the actor"
	default:
		return "the newest pull request of the ticket carries an unclassified state"
	}
}

// ticketStatusCapabilityProblem is the fail-closed record of a composition whose adapter surface
// cannot measure the review outcome of the ticket status query.
func ticketStatusCapabilityProblem(capability string) error {
	return problem.New(problem.Details{
		Code:        problem.CodeConfigurationUnavailable,
		Category:    problem.CategoryConfig,
		Field:       "ticket status",
		Actual:      capability,
		Expected:    "the evidence capabilities of the ticket status query",
		Rule:        "the ticket status query measures the provider review outcome and fails closed when one capability is missing",
		Remediation: "fix the composition so the ticket status service receives the " + capability + " capability",
	})
}

// Closed vocabulary of the ticket status query. The three measured values mirror
// port.PullRequestState; "none" reports a readable inventory surface without any record for the
// ticket, which is a different fact from an unmeasurable surface.
const (
	ticketStatusStateOpen   = "open"
	ticketStatusStateMerged = "merged"
	ticketStatusStateClosed = "closed"
	ticketStatusStateNone   = "none"
)
