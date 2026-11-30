package gitcli

import (
	"context"
	"errors"
	"io"
	"strings"
	"testing"

	"github.com/t33n-software/git-governance/internal/application/port"
	"github.com/t33n-software/git-governance/internal/domain/branch"
	"github.com/t33n-software/git-governance/internal/domain/problem"
)

// govAuthRunner is a self-contained process runner for the transport
// authentication classification surfaces. It records invocations and returns
type govAuthRunner struct {
	result processResult
}

func (runner *govAuthRunner) run(
	ctx context.Context,
	directory string,
	stdin io.Reader,
	arguments ...string,
) processResult {
	return runner.result
}

func newGovAuthRepository(result processResult) *Repository {
	return &Repository{
		runner:  &govAuthRunner{result: result},
		timeout: defaultTimeout,
	}
}

func govAuthIdentity() port.RepositoryIdentity {
	return port.RepositoryIdentity{Root: "/work/repository", Remote: "origin"}
}

func TestGovAuthSignalDetectionTable(t *testing.T) {
	cases := []struct {
		name     string
		stderr   string
		expected bool
	}{
		{"ssh publickey denied", "git@github.com: Permission denied (publickey).", true},
		{"uppercase dialect", "GIT@GITLAB.COM: PERMISSION DENIED (PublicKey)", true},
		{"remote read denied", "ERROR: Could not read from remote repository.", true},
		{"basic auth failed", "remote: Invalid username or password\nfatal: Authentication failed for 'https://github.com/o/r/'", true},
		{"prompts disabled", "fatal: could not read Username for 'https://github.com': terminal prompts disabled", true},
		{"credential read username", "fatal: could not read Username for 'https://example.com': No such device or address", true},
		{"generic git failure", "fatal: unable to access 'https://github.com/o/r/': Could not resolve host", false},
		{"hook rejection", "error: failed to push some refs", false},
		{"empty stderr", "", false},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			result := processResult{stderr: testCase.stderr, err: errors.New("git exited with status 1"), exitCode: 1}
			if got := reportsTransportAuthenticationSignal(result); got != testCase.expected {
				t.Fatalf("reportsTransportAuthenticationSignal() = %v, want %v", got, testCase.expected)
			}
		})
	}
}

func TestGovAuthPushReportsTransportAuthentication(t *testing.T) {
	repository := newGovAuthRepository(processResult{
		stderr:   "git@github.com: Permission denied (publickey).",
		err:      errors.New("exit status 255"),
		exitCode: 255,
	})
	name, err := branch.ParseName("feature/GOV-157-establish-the-transport-authentication-error-contract")
	if err != nil {
		t.Fatalf("branch name: %v", err)
	}
	reported := repository.Push(context.Background(), govAuthIdentity(), name, true)
	details, ok := problem.As(reported)
	if !ok {
		t.Fatalf("Push() error = %v, want classified problem", reported)
	}
	if details.Code != problem.CodeGitTransportAuthFailed {
		t.Fatalf("Code = %q, want GIT_TRANSPORT_AUTH_FAILED", details.Code)
	}
	if details.Category != problem.CategoryGit || problem.ExitCode(reported) != 5 {
		t.Fatalf("Category/exit = %q/%d, want git/5", details.Category, problem.ExitCode(reported))
	}
	if details.Field != "Git transport authentication" {
		t.Fatalf("Field = %q", details.Field)
	}
	if !strings.Contains(details.Context, "repository=/work/repository") || !strings.Contains(details.Context, "remote=origin") {
		t.Fatalf("Context lost identity binding: %q", details.Context)
	}
	if !strings.Contains(details.Diagnostic, "Permission denied (publickey)") {
		t.Fatalf("Diagnostic dropped stderr signal: %q", details.Diagnostic)
	}
	if !strings.Contains(details.Remediation, "doctor") {
		t.Fatalf("Remediation must name doctor: %q", details.Remediation)
	}
}

func TestGovAuthFetchKeepsGenericProblemForNonAuthFailure(t *testing.T) {
	repository := newGovAuthRepository(processResult{
		stderr:   "fatal: unable to access 'https://github.com/o/r/': Failed to connect",
		err:      errors.New("exit status 128"),
		exitCode: 128,
	})
	reported := repository.Fetch(context.Background(), govAuthIdentity())
	details, ok := problem.As(reported)
	if !ok || details.Code != problem.CodeGitCommandFailed {
		t.Fatalf("Fetch() error = %#v, want generic GIT_COMMAND_FAILED", reported)
	}
}

func TestGovAuthContextCancelStaysExternalEvenWithSignal(t *testing.T) {
	repository := newGovAuthRepository(processResult{
		stderr:   "git@github.com: Permission denied (publickey).",
		err:      context.DeadlineExceeded,
		exitCode: -1,
	})
	reported := repository.Fetch(context.Background(), govAuthIdentity())
	details, ok := problem.As(reported)
	if !ok || details.Code != problem.CodeExternalCommandFailed || details.Category != problem.CategoryExternal {
		t.Fatalf("Fetch() error = %#v, want external precedence over auth signal", reported)
	}
}

func TestGovAuthTransportProblemCarriesRedactedDiagnosticCap(t *testing.T) {
	noisy := "git@github.com: Permission denied (publickey).\n" + strings.Repeat("x", maxDiagnosticBytes)
	repository := newGovAuthRepository(processResult{stderr: noisy, err: errors.New("exit status 255"), exitCode: 255})
	details, ok := problem.As(repository.Push(context.Background(), govAuthIdentity(), mustGovBranch(t), false))
	if !ok || !strings.Contains(details.Diagnostic, "truncated") {
		t.Fatalf("diagnostic bound missing: %q", details.Diagnostic)
	}
}

func TestGovAuthProbeReportsNamedTransportAuthentication(t *testing.T) {
	repository := newGovAuthRepository(processResult{
		stderr:   "git@codeberg.org: Permission denied (publickey).",
		err:      errors.New("exit status 255"),
		exitCode: 255,
	})
	reported := repository.CheckTransportAuthentication(context.Background(), govAuthIdentity())
	details, ok := problem.As(reported)
	if !ok {
		t.Fatalf("probe error = %v", reported)
	}
	if details.Code != problem.CodeGitTransportAuthFailed {
		t.Fatalf("probe verdict = %q, want shared GIT_TRANSPORT_AUTH_FAILED", details.Code)
	}
	if details.Field != "Git transport authentication" {
		t.Fatalf("probe field = %q", details.Field)
	}
}

func TestGovAuthProbeKeepsDoctorVerdictForNonSignalFailure(t *testing.T) {
	repository := newGovAuthRepository(processResult{
		stderr:   "remote: error: proc-receive exited abnormally",
		err:      errors.New("exit status 1"),
		exitCode: 1,
	})
	reported := repository.CheckTransportAuthentication(context.Background(), govAuthIdentity())
	details, ok := problem.As(reported)
	if !ok || details.Code != problem.CodeGitCommandFailed || details.Field != "Git authentication" {
		t.Fatalf("probe error = %#v, want generic doctor-shaped verdict", reported)
	}
}

func TestGovAuthProbeContextStaysExternal(t *testing.T) {
	repository := newGovAuthRepository(processResult{stderr: "killed", err: context.Canceled, exitCode: -1})
	reported := repository.CheckTransportAuthentication(context.Background(), govAuthIdentity())
	details, ok := problem.As(reported)
	if !ok || details.Category != problem.CategoryExternal {
		t.Fatalf("probe cancel = %#v, want external", reported)
	}
}

func mustGovBranch(t *testing.T) branch.BranchName {
	t.Helper()
	name, err := branch.ParseName("fix/GOV-157-guard")
	if err != nil {
		t.Fatalf("branch: %v", err)
	}
	return name
}
