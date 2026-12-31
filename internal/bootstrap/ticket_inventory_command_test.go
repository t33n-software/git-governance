package bootstrap

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/t33n-software/git-governance/internal/application/port"
	"github.com/t33n-software/git-governance/internal/domain/branch"
	"github.com/t33n-software/git-governance/internal/domain/problem"
	"github.com/t33n-software/git-governance/internal/domain/ticket"
)

// statusEvidenceGit extends the shared command fake with the local allocation
// surfaces the ticket status query reports: the official branch list and the
// registered task worktree inventory.
type statusEvidenceGit struct {
	*commandGit
	officials []branch.BranchName
	entries   []port.WorktreeEntry
}

func (git *statusEvidenceGit) OfficialBranchesForTicket(context.Context, port.RepositoryIdentity, ticket.ID) ([]branch.BranchName, error) {
	return append([]branch.BranchName(nil), git.officials...), nil
}

func (git *statusEvidenceGit) WorktreeList(context.Context, port.RepositoryIdentity) ([]port.WorktreeEntry, error) {
	return git.entries, nil
}

var _ port.GitRepository = (*statusEvidenceGit)(nil)

func TestTicketInventoryCommand(t *testing.T) {
	t.Parallel()

	t.Run("reports the derived allocation inventory as JSON", func(t *testing.T) {
		t.Parallel()
		git := newCommandGit(t, "develop", nil)
		command := NewWithRuntime(BuildInfo{Version: "test"}, commandRuntime(git))
		args := []string{"--interactive", "never", "--output", "json", "workflow", "ticket", "inventory", "--key", "ABC"}

		output, err := executeBootstrapCommand(t, command, args...)
		if err != nil {
			t.Fatalf("inventory command error = %v; output=%q", err, output)
		}
		for _, expected := range []string{
			`"ok":true`,
			`"key":"ABC"`,
			`"nextFree":"1"`,
			`"surface":"branch refs","state":"scanned"`,
			`"surface":"commit envelopes","state":"scanned"`,
			`"surface":"hotfix release records","state":"scanned"`,
			`"surface":"pull request titles","state":"absent"`,
			`"surface":"protected-line request records","state":"absent"`,
		} {
			if !strings.Contains(output, expected) {
				t.Fatalf("inventory output missing %q: %q", expected, output)
			}
		}
	})

	t.Run("requires a ticket key in non-interactive runs", func(t *testing.T) {
		t.Parallel()
		git := newCommandGit(t, "develop", nil)
		command := NewWithRuntime(BuildInfo{Version: "test"}, commandRuntime(git))
		args := []string{"--interactive", "never", "--output", "json", "workflow", "ticket", "inventory"}

		output, err := executeBootstrapCommand(t, command, args...)
		if err == nil {
			t.Fatalf("inventory without a key unexpectedly succeeded: %q", output)
		}
		if !strings.Contains(err.Error(), "ticket key") {
			t.Fatalf("missing-key failure must name the ticket key input: %v", err)
		}
	})

	t.Run("reports held numbers with holder evidence", func(t *testing.T) {
		t.Parallel()
		git := newCommandGit(t, "feature/ABC-123-add-export", []string{"feat(ABC-123): add export"})
		command := NewWithRuntime(BuildInfo{Version: "test"}, commandRuntime(git))
		args := []string{"--interactive", "never", "--output", "json", "--yes", "workflow", "ticket", "inventory", "--key", "ABC"}

		output, err := executeBootstrapCommand(t, command, args...)
		if err != nil {
			t.Fatalf("inventory command error = %v; output=%q", err, output)
		}
		for _, expected := range []string{
			`"nextFree":"124"`,
			`"123"`,
			`local branch ref feature/ABC-123-add-export`,
			`feat(ABC-123): add export`,
		} {
			if !strings.Contains(output, expected) {
				t.Fatalf("holder evidence missing %q: %q", expected, output)
			}
		}
	})

	t.Run("skips the fetch in dry-run and still reports the inventory", func(t *testing.T) {
		t.Parallel()
		git := newCommandGit(t, "develop", nil)
		command := NewWithRuntime(BuildInfo{Version: "test"}, commandRuntime(git))
		args := []string{"--interactive", "never", "--output", "json", "--dry-run", "workflow", "ticket", "inventory", "--key", "ABC"}

		output, err := executeBootstrapCommand(t, command, args...)
		if err != nil {
			t.Fatalf("inventory command error = %v; output=%q", err, output)
		}
		for _, expected := range []string{
			`"ok":true`,
			`"key":"ABC"`,
			`"nextFree":"1"`,
		} {
			if !strings.Contains(output, expected) {
				t.Fatalf("dry-run inventory output missing %q: %q", expected, output)
			}
		}
	})

	t.Run("fails when the repository cannot be discovered", func(t *testing.T) {
		t.Parallel()
		git := newCommandGit(t, "develop", nil)
		git.discoverErr = errors.New("discover failed")
		command := NewWithRuntime(BuildInfo{Version: "test"}, commandRuntime(git))
		args := []string{"--interactive", "never", "--output", "json", "workflow", "ticket", "inventory", "--key", "ABC"}

		if _, err := executeBootstrapCommand(t, command, args...); err == nil {
			t.Fatal("inventory unexpectedly succeeded with a discovery failure")
		}
	})

	t.Run("fails when the freshness fetch fails", func(t *testing.T) {
		t.Parallel()
		git := newCommandGit(t, "develop", nil)
		git.fetchErr = errors.New("fetch failed")
		command := NewWithRuntime(BuildInfo{Version: "test"}, commandRuntime(git))
		args := []string{"--interactive", "never", "--output", "json", "workflow", "ticket", "inventory", "--key", "ABC"}

		if _, err := executeBootstrapCommand(t, command, args...); err == nil {
			t.Fatal("inventory unexpectedly succeeded with a fetch failure")
		}
	})

	t.Run("fails when the allocation inventory fails closed", func(t *testing.T) {
		t.Parallel()
		git := newCommandGit(t, "develop", nil)
		git.subjectsErr = errors.New("commit subject history unavailable")
		command := NewWithRuntime(BuildInfo{Version: "test"}, commandRuntime(git))
		args := []string{"--interactive", "never", "--output", "json", "workflow", "ticket", "inventory", "--key", "ABC"}

		if _, err := executeBootstrapCommand(t, command, args...); err == nil {
			t.Fatal("inventory unexpectedly succeeded with a closed inventory")
		}
	})
}

// TestTicketStatusCommand pins the pure-query contract of workflow ticket status:
// the measured provider state drives the report, no confirmation gate is ever
// required, and compositions without the pull-request evidence capability fail
// closed instead of degrading to an invented state.
func TestTicketStatusCommand(t *testing.T) {
	t.Parallel()

	const recordTitle = "GOV-129: revalidate-merged-pr-continuation"
	mergedRecord := port.PullRequestSummary{Number: "210", Title: recordTitle, State: port.PullRequestStateMerged}
	openRecord := port.PullRequestSummary{Number: "211", Title: recordTitle, State: port.PullRequestStateOpen}

	t.Run("reports the merged review context as JSON without any confirmation", func(t *testing.T) {
		t.Parallel()
		git := newCommandGit(t, "develop", nil)
		command := NewWithRuntime(BuildInfo{Version: "test"}, pruneCommandRuntime(git, []port.PullRequestSummary{mergedRecord}))
		args := []string{"--interactive", "never", "--output", "json", "workflow", "ticket", "status", "--key", "GOV", "--ticket", "129"}

		output, err := executeBootstrapCommand(t, command, args...)
		if err != nil {
			t.Fatalf("ticket status error = %v; output=%q", err, output)
		}
		for _, expected := range []string{
			`"ok":true`,
			`"operation":"workflow.ticket.status"`,
			`"ticket":"GOV-129"`,
			`"pullRequestState":"merged"`,
			`"pullRequestNumber":"210"`,
			`"remoteBranch":"false"`,
			`"reason":"the newest pull request of the ticket is merged; the branch is a completed handoff"`,
		} {
			if !strings.Contains(output, expected) {
				t.Fatalf("status output missing %q: %q", expected, output)
			}
		}
	})

	t.Run("reports the open review continuation context", func(t *testing.T) {
		t.Parallel()
		git := newCommandGit(t, "develop", nil)
		command := NewWithRuntime(BuildInfo{Version: "test"}, pruneCommandRuntime(git, []port.PullRequestSummary{openRecord}))
		args := []string{"--interactive", "never", "--output", "json", "workflow", "ticket", "status", "--key", "GOV", "--ticket", "129"}

		output, err := executeBootstrapCommand(t, command, args...)
		if err != nil {
			t.Fatalf("ticket status error = %v; output=%q", err, output)
		}
		for _, expected := range []string{
			`"pullRequestState":"open"`,
			`"pullRequestNumber":"211"`,
		} {
			if !strings.Contains(output, expected) {
				t.Fatalf("status output missing %q: %q", expected, output)
			}
		}
	})

	t.Run("distinguishes a readable surface without any record", func(t *testing.T) {
		t.Parallel()
		git := newCommandGit(t, "develop", nil)
		command := NewWithRuntime(BuildInfo{Version: "test"}, pruneCommandRuntime(git, []port.PullRequestSummary{
			{Number: "9", Title: "GOV-999: unrelated", State: port.PullRequestStateMerged},
		}))
		args := []string{"--interactive", "never", "--output", "json", "workflow", "ticket", "status", "--key", "GOV", "--ticket", "129"}

		output, err := executeBootstrapCommand(t, command, args...)
		if err != nil {
			t.Fatalf("ticket status error = %v; output=%q", err, output)
		}
		for _, expected := range []string{
			`"pullRequestState":"none"`,
			`"reason":"no pull request records the review outcome of the ticket"`,
		} {
			if !strings.Contains(output, expected) {
				t.Fatalf("status output missing %q: %q", expected, output)
			}
		}
	})

	t.Run("fails closed without the pull-request state evidence capability", func(t *testing.T) {
		t.Parallel()
		git := newCommandGit(t, "develop", nil)
		command := NewWithRuntime(BuildInfo{Version: "test"}, commandRuntime(git))
		args := []string{"--interactive", "never", "--output", "json", "workflow", "ticket", "status", "--key", "GOV", "--ticket", "129"}

		_, err := executeBootstrapCommand(t, command, args...)
		assertProblemCode(t, err, problem.CodeConfigurationUnavailable)
	})

	t.Run("requires a ticket key in non-interactive runs", func(t *testing.T) {
		t.Parallel()
		git := newCommandGit(t, "develop", nil)
		command := NewWithRuntime(BuildInfo{Version: "test"}, pruneCommandRuntime(git, nil))
		args := []string{"--interactive", "never", "--output", "json", "workflow", "ticket", "status", "--ticket", "129"}

		_, err := executeBootstrapCommand(t, command, args...)
		if err == nil || !strings.Contains(err.Error(), "ticket key") {
			t.Fatalf("missing-key failure must name the ticket key input: %v", err)
		}
	})

	t.Run("requires a ticket number in non-interactive runs", func(t *testing.T) {
		t.Parallel()
		git := newCommandGit(t, "develop", nil)
		command := NewWithRuntime(BuildInfo{Version: "test"}, pruneCommandRuntime(git, nil))
		args := []string{"--interactive", "never", "--output", "json", "workflow", "ticket", "status", "--key", "GOV"}

		_, err := executeBootstrapCommand(t, command, args...)
		if err == nil || !strings.Contains(err.Error(), "Ticket number") {
			t.Fatalf("missing-number failure must name the ticket number input: %v", err)
		}
	})

	t.Run("fails when the repository cannot be discovered", func(t *testing.T) {
		t.Parallel()
		git := newCommandGit(t, "develop", nil)
		git.discoverErr = errors.New("discover failed")
		command := NewWithRuntime(BuildInfo{Version: "test"}, pruneCommandRuntime(git, []port.PullRequestSummary{mergedRecord}))
		args := []string{"--interactive", "never", "--output", "json", "workflow", "ticket", "status", "--key", "GOV", "--ticket", "129"}

		if _, err := executeBootstrapCommand(t, command, args...); err == nil {
			t.Fatal("ticket status unexpectedly succeeded with a discovery failure")
		}
	})

	t.Run("reports the full local evidence fields of the merged completed handoff", func(t *testing.T) {
		t.Parallel()
		inner := newCommandGit(t, "develop", nil)
		base, err := parseBase("origin/develop", "origin")
		if err != nil {
			t.Fatal(err)
		}
		official, err := branch.ParseName("feature/GOV-129-add-export")
		if err != nil {
			t.Fatal(err)
		}
		inner.workflowBases = map[string]branch.TargetBase{official.String(): *base}
		git := &statusEvidenceGit{
			commandGit: inner,
			officials:  []branch.BranchName{official},
			entries:    []port.WorktreeEntry{{Path: "C:/repo-GOV-129", Head: "def", Branch: official.String()}},
		}
		command := NewWithRuntime(BuildInfo{Version: "test"}, pruneCommandRuntime(git, []port.PullRequestSummary{mergedRecord}))
		args := []string{"--interactive", "never", "--output", "json", "workflow", "ticket", "status", "--key", "GOV", "--ticket", "129"}

		output, err := executeBootstrapCommand(t, command, args...)
		if err != nil {
			t.Fatalf("ticket status error = %v; output=%q", err, output)
		}
		for _, expected := range []string{
			`"pullRequestState":"merged"`,
			`"pullRequestNumber":"210"`,
			`"officialBranches":"feature/GOV-129-add-export"`,
			`"worktreePath":"C:/repo-GOV-129"`,
			`"recordedBase":"origin/develop"`,
			`"remoteBranch":"false"`,
		} {
			if !strings.Contains(output, expected) {
				t.Fatalf("status evidence output missing %q: %q", expected, output)
			}
		}
	})
}
