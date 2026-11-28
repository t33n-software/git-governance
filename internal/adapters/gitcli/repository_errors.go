package gitcli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"regexp"
	"strings"

	"github.com/t33n-software/git-governance/internal/application/port"
	"github.com/t33n-software/git-governance/internal/domain/problem"
)

const maxDiagnosticBytes = 4096

var (
	urlCredentialsPattern   = regexp.MustCompile(`([A-Za-z][A-Za-z0-9+.-]*://)[^/\s@]+@`)
	secretAssignmentPattern = regexp.MustCompile(`(?i)\b(token|password|secret|authorization)=\S+`)
)

func (repository *Repository) invoke(ctx context.Context, directory string, stdin io.Reader, arguments ...string) processResult {
	if ctx == nil {
		ctx = context.Background()
	}
	contextWithTimeout, cancel := context.WithTimeout(ctx, repository.timeout)
	defer cancel()
	return repository.runner.run(contextWithTimeout, directory, stdin, arguments...)
}

func (repository *Repository) invokeNoPrompt(ctx context.Context, directory string, stdin io.Reader, arguments ...string) processResult {
	if ctx == nil {
		ctx = context.Background()
	}
	contextWithTimeout, cancel := context.WithTimeout(ctx, repository.timeout)
	defer cancel()
	if runner, ok := repository.runner.(environmentProcessRunner); ok {
		return runner.runWithEnvironment(contextWithTimeout, directory, stdin, noPromptGitEnvironment, arguments...)
	}
	return repository.runner.run(contextWithTimeout, directory, stdin, arguments...)
}

// gitAuthenticationProblem reports the outcome of the authenticated dry-run
// transport probe. A transport authentication signal yields the shared named
// transport-authentication verdict; cancellation and timeout stay external.
func (repository *Repository) gitAuthenticationProblem(
	identity port.RepositoryIdentity,
	action string,
	result processResult,
) error {
	if result.err != nil && isContextError(result.err) {
		return problem.Wrap(problem.Details{
			Code:        problem.CodeExternalCommandFailed,
			Category:    problem.CategoryExternal,
			Field:       "Git authentication",
			Context:     strings.Join(commandSummary(identity, action), " "),
			Expected:    "a non-interactive credential capable of an authenticated dry-run push",
			Rule:        "doctor verifies Git transport authentication without mutating remote references",
			Remediation: "authenticate Git transport with SSH or Git Credential Manager and retry doctor",
		}, commandCause(result))
	}
	if reportsTransportAuthenticationSignal(result) {
		return transportAuthenticationProblem(identity, action, result)
	}
	return problem.Wrap(problem.Details{
		Code:        problem.CodeGitCommandFailed,
		Category:    problem.CategoryGit,
		Field:       "Git authentication",
		Context:     strings.Join(commandSummary(identity, action), " "),
		Expected:    "a non-interactive credential capable of an authenticated dry-run push",
		Rule:        "doctor verifies Git transport authentication without mutating remote references",
		Remediation: "authenticate Git transport with SSH or Git Credential Manager and retry doctor",
	}, commandCause(result))
}

// commandProblem is the single shared seam that every Git operation failure
// passes through. Transport authentication signals are classified into the
// named GIT_TRANSPORT_AUTH_FAILED verdict before the generic fallback, so the
// diagnosis is identical for every endpoint and identical with and without
// the --repo flag, because the flag only selects the discovery directory.
func (repository *Repository) commandProblem(code problem.Code, identity port.RepositoryIdentity, action string, result processResult) error {
	category := problem.CategoryGit
	if code == problem.CodeBranchPublicationUnknown || code == problem.CodeBranchBaseInvalid {
		category = problem.CategoryRepository
	}
	if result.err != nil && isContextError(result.err) {
		category = problem.CategoryExternal
		code = problem.CodeExternalCommandFailed
	}
	if code == problem.CodeGitCommandFailed && reportsTransportAuthenticationSignal(result) {
		return transportAuthenticationProblem(identity, action, result)
	}

	return problem.Wrap(problem.Details{
		Code:        code,
		Category:    category,
		Field:       "git operation",
		Context:     strings.Join(commandSummary(identity, action), " "),
		Diagnostic:  commandDiagnostic(result),
		Expected:    "a successful Git operation",
		Rule:        "Git operations must complete successfully before the workflow can continue",
		Example:     "git fetch --prune origin",
		Remediation: "review the Git diagnostic, correct the repository state, and retry",
	}, commandCause(result))
}

func commandDiagnostic(result processResult) string {
	diagnostic := strings.TrimSpace(result.stderr)
	if diagnostic == "" {
		diagnostic = strings.TrimSpace(result.stdout)
	}
	if diagnostic == "" && result.truncated {
		return "[Git diagnostic output was truncated]"
	}
	diagnostic = urlCredentialsPattern.ReplaceAllString(diagnostic, "${1}[redacted]@")
	diagnostic = secretAssignmentPattern.ReplaceAllString(diagnostic, "$1=[redacted]")
	if len(diagnostic) > maxDiagnosticBytes {
		diagnostic = diagnostic[:maxDiagnosticBytes] + "\n[Git diagnostic output truncated]"
	} else if result.truncated {
		diagnostic += "\n[Git diagnostic output truncated]"
	}
	return diagnostic
}

func commandSummary(identity port.RepositoryIdentity, action string) []string {
	parts := []string{"action=" + action}
	if identity.Root != "" {
		parts = append(parts, "repository="+identity.Root)
	}
	if identity.Remote != "" {
		parts = append(parts, "remote="+identity.Remote)
	}
	return parts
}

func commandCause(result processResult) error {
	if result.err == nil {
		return nil
	}
	if result.exitCode >= 0 {
		return fmt.Errorf("git exited with status %d", result.exitCode)
	}
	return fmt.Errorf("git process could not be started")
}

func isContextError(err error) bool {
	return errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded)
}
