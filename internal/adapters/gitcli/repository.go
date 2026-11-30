// Package gitcli adapts the installed Git executable to application-owned
// repository contracts. It never builds shell command strings.
package gitcli

import (
	"context"
	"regexp"
	"strings"
	"time"

	"github.com/t33n-software/git-governance/internal/application/port"
	"github.com/t33n-software/git-governance/internal/domain/branch"
	"github.com/t33n-software/git-governance/internal/domain/problem"
)

const defaultTimeout = 30 * time.Second

var noPromptGitEnvironment = []string{
	"GIT_TERMINAL_PROMPT=0",
	"GCM_INTERACTIVE=Never",
	"SSH_ASKPASS_REQUIRE=never",
}

var commitObjectIDPattern = regexp.MustCompile(`^(?:[0-9a-fA-F]{40}|[0-9a-fA-F]{64})$`)

// Options configures the Git process adapter.
type Options struct {
	Binary         string
	Timeout        time.Duration
	MaxOutputBytes int
	// RequireSignedCommits makes every commit the adapter creates verify its
	// signature fail-closed. The composition root binds it from the active
	// policy contract.
	RequireSignedCommits bool
}

// Repository executes the Git commands needed by the application layer.
type Repository struct {
	runner               processRunner
	timeout              time.Duration
	requireSignedCommits bool
	programRunner        func(binary string) processRunner
}

// New constructs a Git CLI adapter with safe defaults.
func New(options Options) *Repository {
	binary := options.Binary
	if binary == "" {
		binary = "git"
	}
	timeout := options.Timeout
	if timeout <= 0 {
		timeout = defaultTimeout
	}
	return &Repository{
		runner: execRunner{
			binary:         binary,
			maxOutputBytes: options.MaxOutputBytes,
		},
		timeout:              timeout,
		requireSignedCommits: options.RequireSignedCommits,
		programRunner: func(program string) processRunner {
			return execRunner{
				binary:         program,
				maxOutputBytes: options.MaxOutputBytes,
			}
		},
	}
}

// WithOperationTimeout returns a repository copy whose external Git processes
// run under the supplied per-process timeout. The application derives the
// genesis mutation budget from the proven preflight corpus size; the copy
// carries that budget without mutating the shared adapter instance. A
// non-positive timeout keeps the configured budget.
func (repository *Repository) WithOperationTimeout(timeout time.Duration) port.GitRepository {
	scoped := *repository
	if timeout > 0 {
		scoped.timeout = timeout
	}
	return &scoped
}

// Discover resolves a working directory to its Git top-level directory.
func (repository *Repository) Discover(ctx context.Context, directory string) (port.RepositoryIdentity, error) {
	result := repository.invoke(ctx, directory, nil, "rev-parse", "--show-toplevel")
	if result.err != nil {
		return port.RepositoryIdentity{}, problem.Wrap(problem.Details{
			Code:        problem.CodeRepositoryNotFound,
			Category:    problem.CategoryRepository,
			Field:       "repository",
			Actual:      directory,
			Expected:    "a directory inside a Git worktree",
			Rule:        "Git operations require a local repository",
			Example:     "C:\\work\\repository",
			Remediation: "run the command inside a Git repository or pass --repo",
		}, commandCause(result))
	}

	root := strings.TrimSpace(result.stdout)
	if root == "" {
		return port.RepositoryIdentity{}, problem.New(problem.Details{
			Code:        problem.CodeRepositoryNotFound,
			Category:    problem.CategoryRepository,
			Field:       "repository",
			Actual:      directory,
			Expected:    "a Git worktree with a top-level directory",
			Rule:        "Git must resolve the repository root",
			Example:     "C:\\work\\repository",
			Remediation: "run the command inside an initialized repository",
		})
	}

	return port.RepositoryIdentity{Root: root, Remote: "origin"}, nil
}

// InspectPushUpdate evaluates the exact object IDs supplied by Git's pre-push
// hook. It never substitutes HEAD for the update's local object ID, so pushes
// such as HEAD:main and multi-ref pushes remain correctly attributable.
func (repository *Repository) InspectPushUpdate(
	ctx context.Context,
	identity port.RepositoryIdentity,
	base branch.TargetBase,
	localObjectID string,
	remoteObjectID string,
) (port.PushUpdateInspection, error) {
	missingBaseCommits, err := repository.hasMissingBaseCommitsForRevision(ctx, identity, base, localObjectID)
	if err != nil {
		return port.PushUpdateInspection{}, err
	}
	commitMessages, err := repository.commitMessagesSinceRevision(ctx, identity, base, localObjectID)
	if err != nil {
		return port.PushUpdateInspection{}, err
	}

	fastForward := true
	if !zeroObjectID(remoteObjectID) {
		fastForward, err = repository.isAncestor(ctx, identity, remoteObjectID, localObjectID)
		if err != nil {
			return port.PushUpdateInspection{}, err
		}
	}
	return port.PushUpdateInspection{
		MissingBaseCommits: missingBaseCommits,
		FastForward:        fastForward,
		CommitMessages:     commitMessages,
	}, nil
}

var _ port.GitRepository = (*Repository)(nil)
var _ port.GitTransportAuthenticator = (*Repository)(nil)
var _ port.RevisionResolver = (*Repository)(nil)
var _ port.FinalQualityEvidenceStore = (*Repository)(nil)
var _ port.MergeContinuator = (*Repository)(nil)
var _ port.ActiveMergeTargetInspector = (*Repository)(nil)
var _ port.PausedRebaseBranchInspector = (*Repository)(nil)
var _ port.LocalBranchLister = (*Repository)(nil)
var _ port.BranchReferenceFastForwarder = (*Repository)(nil)
var _ port.BranchAheadCounter = (*Repository)(nil)
var _ port.RemoteBranchLister = (*Repository)(nil)
var _ port.CommitSubjectLister = (*Repository)(nil)
var _ port.OperationTimeoutScoper = (*Repository)(nil)
