package workflow

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/t33n-software/git-governance/internal/application/port"
	"github.com/t33n-software/git-governance/internal/domain/branch"
	"github.com/t33n-software/git-governance/internal/domain/problem"
	"github.com/t33n-software/git-governance/internal/domain/ticket"
)

// ticketStatusGit extends the shared workflow fake with the evidence surfaces the ticket status
// query measures and records the local allocation lookups. Cases that model an absent optional
// surface reuse the plain base fake so the honest degradation branches stay reachable.
type ticketStatusGit struct {
	*fakeGitRepository
	officials      []branch.BranchName
	officialsErr   error
	worktrees      []port.WorktreeEntry
	worktreeErr    error
	remoteBranches []branch.BranchName
	remoteErr      error
	remoteURL      string
	remoteURLErr   error
}

func (fake *ticketStatusGit) RemoteURL(context.Context, port.RepositoryIdentity) (string, error) {
	fake.calls = append(fake.calls, "remote-url")
	if fake.remoteURLErr != nil {
		return "", fake.remoteURLErr
	}
	if fake.remoteURL != "" {
		return fake.remoteURL, nil
	}
	return "https://example.invalid/repo.git", nil
}

func (fake *ticketStatusGit) OfficialBranchesForTicket(context.Context, port.RepositoryIdentity, ticket.ID) ([]branch.BranchName, error) {
	fake.calls = append(fake.calls, "official-branches")
	if fake.officialsErr != nil {
		return nil, fake.officialsErr
	}
	return fake.officials, nil
}

func (fake *ticketStatusGit) WorktreeList(context.Context, port.RepositoryIdentity) ([]port.WorktreeEntry, error) {
	fake.calls = append(fake.calls, "worktree-list")
	if fake.worktreeErr != nil {
		return nil, fake.worktreeErr
	}
	return fake.worktrees, nil
}

func (fake *ticketStatusGit) RemoteBranches(context.Context, port.RepositoryIdentity) ([]branch.BranchName, error) {
	fake.calls = append(fake.calls, "remote-branches")
	if fake.remoteErr != nil {
		return nil, fake.remoteErr
	}
	return fake.remoteBranches, nil
}

// ticketStatusNoLocalGit extends the shared fake with only the official-branch surface, modeling a
// composition whose Git adapter can neither list worktrees nor remote-tracking branches: the query
// then keeps the provider verdict and leaves the local evidence unproven instead of guessing it.
type ticketStatusNoLocalGit struct {
	*fakeGitRepository
	officials []branch.BranchName
}

func (fake *ticketStatusNoLocalGit) OfficialBranchesForTicket(context.Context, port.RepositoryIdentity, ticket.ID) ([]branch.BranchName, error) {
	fake.calls = append(fake.calls, "official-branches")
	return fake.officials, nil
}

// ticketStatusService composes the query service over one fake and one provider record surface.
func ticketStatusService(git port.GitRepository, records []port.PullRequestSummary) *TicketStatusService {
	return NewTicketStatusService(git).WithPullRequestInventory(&fakePullRequestInventory{records: records})
}

func TestTicketStatus(t *testing.T) {
	t.Parallel()

	const taskBranch = "feature/GOV-167-revalidate-merged-pr-continuation"
	const taskWorktree = "C:/repo-GOV-167"
	id := mustTicket("GOV-167")
	official := mustBranch(taskBranch)

	merged := port.PullRequestSummary{Number: "210", Title: "GOV-167: revalidate-merged-pr-continuation", State: port.PullRequestStateMerged}
	open := port.PullRequestSummary{Number: "211", Title: "GOV-167: revalidate-merged-pr-continuation", State: port.PullRequestStateOpen}
	closed := port.PullRequestSummary{Number: "212", Title: "GOV-167: revalidate-merged-pr-continuation", State: port.PullRequestStateClosed}

	t.Run("reports the completed handoff of a merged ticket with its full evidence", func(t *testing.T) {
		t.Parallel()
		git := &ticketStatusGit{
			fakeGitRepository: &fakeGitRepository{
				workflowBases: map[string]branch.TargetBase{taskBranch: mustBase("origin", "develop")},
			},
			officials: []branch.BranchName{official},
			worktrees: []port.WorktreeEntry{{Path: taskWorktree, Head: "def", Branch: taskBranch}},
		}
		result, err := ticketStatusService(git, []port.PullRequestSummary{merged}).Status(context.Background(), TicketStatusRequest{
			Repository: testRepository(),
			Ticket:     id,
		})
		if err != nil {
			t.Fatal(err)
		}
		if result.Ticket != "GOV-167" || result.PullRequestState != "merged" ||
			result.PullRequestNumber != "210" || result.PullRequestTitle != merged.Title {
			t.Fatalf("merged status = %#v", result)
		}
		if !slices.Contains(result.OfficialBranches, taskBranch) || result.RecordedBase != "origin/develop" {
			t.Fatalf("local branch evidence = %#v", result)
		}
		if result.WorktreePath != taskWorktree || result.RemoteBranchPresent {
			t.Fatalf("worktree and remote evidence = %#v", result)
		}
		if result.Reason != "the newest pull request of the ticket is merged; the branch is a completed handoff" {
			t.Fatalf("reason = %q", result.Reason)
		}
	})

	t.Run("names the open branch-cleanup obligation of a merged ticket", func(t *testing.T) {
		t.Parallel()
		git := &ticketStatusGit{
			fakeGitRepository: &fakeGitRepository{},
			officials:         []branch.BranchName{official},
			remoteBranches:    []branch.BranchName{official},
		}
		result, err := ticketStatusService(git, []port.PullRequestSummary{merged}).Status(context.Background(), TicketStatusRequest{
			Repository: testRepository(),
			Ticket:     id,
		})
		if err != nil {
			t.Fatal(err)
		}
		if !result.RemoteBranchPresent ||
			result.Reason != "the newest pull request of the ticket is merged; the branch-cleanup obligation is still open" {
			t.Fatalf("obligation status = %#v", result)
		}
	})

	t.Run("reports the open review continuation context", func(t *testing.T) {
		t.Parallel()
		git := &ticketStatusGit{fakeGitRepository: &fakeGitRepository{}, officials: []branch.BranchName{official}}
		result, err := ticketStatusService(git, []port.PullRequestSummary{open}).Status(context.Background(), TicketStatusRequest{
			Repository: testRepository(),
			Ticket:     id,
		})
		if err != nil {
			t.Fatal(err)
		}
		if result.PullRequestState != "open" || result.PullRequestNumber != "211" {
			t.Fatalf("open status = %#v", result)
		}
		if result.Reason != "the newest pull request of the ticket is open; the branch is the review continuation context" {
			t.Fatalf("reason = %q", result.Reason)
		}
	})

	t.Run("reports the closed boundary decision", func(t *testing.T) {
		t.Parallel()
		git := &ticketStatusGit{fakeGitRepository: &fakeGitRepository{}, officials: []branch.BranchName{official}}
		result, err := ticketStatusService(git, []port.PullRequestSummary{closed}).Status(context.Background(), TicketStatusRequest{
			Repository: testRepository(),
			Ticket:     id,
		})
		if err != nil {
			t.Fatal(err)
		}
		if result.PullRequestState != "closed" ||
			result.Reason != "the newest pull request of the ticket is closed without a merge; the boundary decision belongs to the actor" {
			t.Fatalf("closed status = %#v", result)
		}
	})

	t.Run("distinguishes a readable surface without any record", func(t *testing.T) {
		t.Parallel()
		git := &ticketStatusGit{fakeGitRepository: &fakeGitRepository{}, officials: []branch.BranchName{official}}
		result, err := ticketStatusService(git, []port.PullRequestSummary{
			{Number: "9", Title: "GOV-1: unrelated", State: port.PullRequestStateMerged},
		}).Status(context.Background(), TicketStatusRequest{Repository: testRepository(), Ticket: id})
		if err != nil {
			t.Fatal(err)
		}
		if result.PullRequestState != "none" || result.PullRequestNumber != "" {
			t.Fatalf("none status = %#v", result)
		}
		if result.Reason != "no pull request records the review outcome of the ticket" {
			t.Fatalf("reason = %q", result.Reason)
		}
	})

	t.Run("labels an unclassified provider state honestly", func(t *testing.T) {
		t.Parallel()
		git := &ticketStatusGit{fakeGitRepository: &fakeGitRepository{}, officials: []branch.BranchName{official}}
		result, err := ticketStatusService(git, []port.PullRequestSummary{
			{Number: "3", Title: "GOV-167: revalidate-merged-pr-continuation", State: port.PullRequestState("unknown")},
		}).Status(context.Background(), TicketStatusRequest{Repository: testRepository(), Ticket: id})
		if err != nil {
			t.Fatal(err)
		}
		if result.Reason != "the newest pull request of the ticket carries an unclassified state" {
			t.Fatalf("unclassified reason = %q", result.Reason)
		}
	})

	t.Run("keeps the review outcome when optional local surfaces degrade", func(t *testing.T) {
		t.Parallel()
		cases := []struct {
			name string
			git  *ticketStatusGit
		}{
			{
				name: "empty worktree inventory",
				git:  &ticketStatusGit{fakeGitRepository: &fakeGitRepository{}, officials: []branch.BranchName{official}},
			},
			{
				name: "worktree listing fails",
				git: &ticketStatusGit{
					fakeGitRepository: &fakeGitRepository{}, officials: []branch.BranchName{official},
					worktreeErr: errors.New("worktrees failed"),
				},
			},
			{
				name: "remote listing fails",
				git: &ticketStatusGit{
					fakeGitRepository: &fakeGitRepository{}, officials: []branch.BranchName{official},
					remoteErr: errors.New("remote failed"),
				},
			},
			{
				name: "foreign worktree path only",
				git: &ticketStatusGit{
					fakeGitRepository: &fakeGitRepository{}, officials: []branch.BranchName{official},
					worktrees: []port.WorktreeEntry{{Path: "C:/repo-GOV-999"}},
				},
			},
		}
		for _, testCase := range cases {
			testCase := testCase
			t.Run(testCase.name, func(t *testing.T) {
				t.Parallel()
				result, err := ticketStatusService(testCase.git, []port.PullRequestSummary{merged}).Status(
					context.Background(),
					TicketStatusRequest{Repository: testRepository(), Ticket: id},
				)
				if err != nil {
					t.Fatal(err)
				}
				if result.PullRequestState != "merged" || result.WorktreePath != "" || result.RemoteBranchPresent {
					t.Fatalf("degraded status = %#v", result)
				}
			})
		}
	})

	t.Run("keeps the provider verdict when the local surfaces carry no capability", func(t *testing.T) {
		t.Parallel()
		git := &ticketStatusNoLocalGit{
			fakeGitRepository: &fakeGitRepository{
				workflowBases: map[string]branch.TargetBase{taskBranch: mustBase("origin", "develop")},
			},
			officials: []branch.BranchName{official},
		}
		result, err := ticketStatusService(git, []port.PullRequestSummary{merged}).Status(context.Background(), TicketStatusRequest{
			Repository: testRepository(),
			Ticket:     id,
		})
		if err != nil {
			t.Fatal(err)
		}
		if result.PullRequestState != "merged" || result.RecordedBase != "origin/develop" {
			t.Fatalf("provider verdict = %#v", result)
		}
		if result.WorktreePath != "" || result.RemoteBranchPresent {
			t.Fatalf("uncapable composition must not invent local evidence: %#v", result)
		}
		if result.Reason != "the newest pull request of the ticket is merged; the branch is a completed handoff" {
			t.Fatalf("reason = %q", result.Reason)
		}
	})

	t.Run("reports empty branch evidence for a ticket without official branches", func(t *testing.T) {
		t.Parallel()
		git := &ticketStatusGit{fakeGitRepository: &fakeGitRepository{}, officials: []branch.BranchName{}}
		result, err := ticketStatusService(git, []port.PullRequestSummary{merged}).Status(context.Background(), TicketStatusRequest{
			Repository: testRepository(),
			Ticket:     id,
		})
		if err != nil {
			t.Fatal(err)
		}
		if len(result.OfficialBranches) != 0 || result.RecordedBase != "" || result.WorktreePath != "" {
			t.Fatalf("branchless status = %#v", result)
		}
	})

	t.Run("reports multiple official branches without a single lane base", func(t *testing.T) {
		t.Parallel()
		git := &ticketStatusGit{
			fakeGitRepository: &fakeGitRepository{
				workflowBases: map[string]branch.TargetBase{taskBranch: mustBase("origin", "main")},
			},
			officials: []branch.BranchName{official, mustBranch("fix/GOV-167-reopen-continuation")},
		}
		result, err := ticketStatusService(git, []port.PullRequestSummary{merged}).Status(context.Background(), TicketStatusRequest{
			Repository: testRepository(),
			Ticket:     id,
		})
		if err != nil {
			t.Fatal(err)
		}
		if len(result.OfficialBranches) != 2 || result.RecordedBase != "" {
			t.Fatalf("multi-branch status = %#v", result)
		}
	})

	t.Run("fails closed when the provider evidence capability is missing", func(t *testing.T) {
		t.Parallel()
		_, err := NewTicketStatusService(&ticketStatusGit{fakeGitRepository: &fakeGitRepository{}}).Status(
			context.Background(),
			TicketStatusRequest{Repository: testRepository(), Ticket: id},
		)
		assertProblemCode(t, err, problem.CodeConfigurationUnavailable)
		classified, _ := problem.As(err)
		if classified.Actual != "pull-request state evidence" || classified.Field != "ticket status" {
			t.Fatalf("capability refusal = %#v", classified)
		}
	})

	t.Run("fails closed without the git surface", func(t *testing.T) {
		t.Parallel()
		_, err := ticketStatusService(nil, nil).Status(context.Background(), TicketStatusRequest{
			Repository: testRepository(),
			Ticket:     id,
		})
		assertProblemCode(t, err, problem.CodeInternal)
	})

	t.Run("propagates every measured evidence failure", func(t *testing.T) {
		t.Parallel()
		cases := []struct {
			name  string
			git   *ticketStatusGit
			cause string
		}{
			{"remote url", &ticketStatusGit{fakeGitRepository: &fakeGitRepository{}, remoteURLErr: errors.New("remote-url failed")}, "remote-url failed"},
			{"official branches", &ticketStatusGit{fakeGitRepository: &fakeGitRepository{}, officialsErr: errors.New("officials failed")}, "officials failed"},
			{"workflow base", &ticketStatusGit{
				fakeGitRepository: &fakeGitRepository{workflowBaseErr: errors.New("base metadata failed")},
				officials:         []branch.BranchName{official},
			}, "base metadata failed"},
		}
		for _, testCase := range cases {
			testCase := testCase
			t.Run(testCase.name, func(t *testing.T) {
				t.Parallel()
				_, err := ticketStatusService(testCase.git, []port.PullRequestSummary{merged}).Status(
					context.Background(),
					TicketStatusRequest{Repository: testRepository(), Ticket: id},
				)
				if err == nil || !strings.Contains(err.Error(), testCase.cause) {
					t.Fatalf("failure %q not reported: %v", testCase.cause, err)
				}
			})
		}
	})

	t.Run("propagates the provider inventory failure", func(t *testing.T) {
		t.Parallel()
		service := NewTicketStatusService(&ticketStatusGit{fakeGitRepository: &fakeGitRepository{}}).
			WithPullRequestInventory(&fakePullRequestInventory{err: errors.New("provider failed")})
		_, err := service.Status(context.Background(), TicketStatusRequest{Repository: testRepository(), Ticket: id})
		if err == nil || !strings.Contains(err.Error(), "provider failed") {
			t.Fatalf("provider failure = %v", err)
		}
	})
}

// TestTicketPublishMergedReviewGuard covers the fail-closed push-boundary guard
// of ticket_publish.go: every refusal branch, every pass-through branch, and the
// publication integration that must stop before git.Push ever runs.
func TestTicketPublishMergedReviewGuard(t *testing.T) {
	t.Parallel()

	feature := mustBranch("feature/ABC-123-add-export")
	merged := port.PullRequestSummary{Number: "77", Title: "ABC-123: add export", State: port.PullRequestStateMerged}
	openReview := port.PullRequestSummary{Number: "78", Title: "ABC-123: add export", State: port.PullRequestStateOpen}
	closedReview := port.PullRequestSummary{Number: "79", Title: "ABC-123: add export", State: port.PullRequestStateClosed}

	guardService := func(git port.GitRepository, records []port.PullRequestSummary) *TicketService {
		return (&TicketService{git: git}).WithPullRequestInventory(&fakePullRequestInventory{records: records})
	}

	t.Run("keeps compositions without the provider capability unguarded", func(t *testing.T) {
		t.Parallel()
		service := &TicketService{git: &ticketStatusGit{fakeGitRepository: &fakeGitRepository{}}}
		if err := service.refuseMergedReviewContext(context.Background(), testRepository(), feature); err != nil {
			t.Fatalf("unguarded composition error = %v", err)
		}
	})

	t.Run("skips branch names without ticket grammar before any provider read", func(t *testing.T) {
		t.Parallel()
		git := &ticketStatusGit{fakeGitRepository: &fakeGitRepository{}}
		service := guardService(git, []port.PullRequestSummary{merged})
		if err := service.refuseMergedReviewContext(context.Background(), testRepository(), mustBranch("develop")); err != nil {
			t.Fatalf("shared-line error = %v", err)
		}
		for _, call := range git.calls {
			if call == "remote-url" {
				t.Fatalf("shared-line guard must not read the provider: %v", git.calls)
			}
		}
	})

	t.Run("refuses the continuation push of a merged review context", func(t *testing.T) {
		t.Parallel()
		service := guardService(&ticketStatusGit{fakeGitRepository: &fakeGitRepository{}}, []port.PullRequestSummary{merged})
		err := service.refuseMergedReviewContext(context.Background(), testRepository(), feature)
		assertProblemCode(t, err, problem.CodeBranchPullRequestMerged)
		classified, _ := problem.As(err)
		if classified.Field != "pull request continuation" || classified.Actual != feature.String() {
			t.Fatalf("guard refusal = %#v", classified)
		}
		if !strings.Contains(classified.Remediation, "worktree start") {
			t.Fatalf("remediation = %q", classified.Remediation)
		}
	})

	t.Run("allows an open review context", func(t *testing.T) {
		t.Parallel()
		service := guardService(&ticketStatusGit{fakeGitRepository: &fakeGitRepository{}}, []port.PullRequestSummary{openReview})
		if err := service.refuseMergedReviewContext(context.Background(), testRepository(), feature); err != nil {
			t.Fatalf("open review error = %v", err)
		}
	})

	t.Run("leaves closed review contexts to the actor boundary", func(t *testing.T) {
		t.Parallel()
		service := guardService(&ticketStatusGit{fakeGitRepository: &fakeGitRepository{}}, []port.PullRequestSummary{closedReview})
		if err := service.refuseMergedReviewContext(context.Background(), testRepository(), feature); err != nil {
			t.Fatalf("closed review error = %v", err)
		}
	})

	t.Run("allows tickets without any provider record", func(t *testing.T) {
		t.Parallel()
		service := guardService(&ticketStatusGit{fakeGitRepository: &fakeGitRepository{}}, nil)
		if err := service.refuseMergedReviewContext(context.Background(), testRepository(), feature); err != nil {
			t.Fatalf("recordless ticket error = %v", err)
		}
	})

	t.Run("propagates the remote lookup failure", func(t *testing.T) {
		t.Parallel()
		git := &ticketStatusGit{fakeGitRepository: &fakeGitRepository{}, remoteURLErr: errors.New("remote-url failed")}
		service := guardService(git, []port.PullRequestSummary{merged})
		err := service.refuseMergedReviewContext(context.Background(), testRepository(), feature)
		if err == nil || !strings.Contains(err.Error(), "remote-url failed") {
			t.Fatalf("remote lookup failure = %v", err)
		}
	})

	t.Run("propagates the provider inventory failure", func(t *testing.T) {
		t.Parallel()
		service := (&TicketService{git: &ticketStatusGit{fakeGitRepository: &fakeGitRepository{}}}).
			WithPullRequestInventory(&fakePullRequestInventory{err: errors.New("provider failed")})
		err := service.refuseMergedReviewContext(context.Background(), testRepository(), feature)
		if err == nil || !strings.Contains(err.Error(), "provider failed") {
			t.Fatalf("provider inventory failure = %v", err)
		}
	})

	t.Run("blocks a publishing push into a merged review context", func(t *testing.T) {
		t.Parallel()
		git := newTicketCoverageGit()
		service := newTicketServiceWithGit(git, nil, nil).
			WithPullRequestInventory(&fakePullRequestInventory{records: []port.PullRequestSummary{merged}})
		_, err := service.PublishTicket(context.Background(), PublishTicketRequest{
			Repository: testRepository(),
			Branch:     feature,
			Push:       true,
		})
		assertProblemCode(t, err, problem.CodeBranchPullRequestMerged)
		if len(git.pushed) != 0 {
			t.Fatalf("the guard must refuse before any push: %#v", git.pushed)
		}
	})
}

var _ port.GitRepository = (*ticketStatusGit)(nil)
var _ port.GitRepository = (*ticketStatusNoLocalGit)(nil)
