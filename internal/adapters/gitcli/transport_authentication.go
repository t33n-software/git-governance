package gitcli

import (
	"strings"

	"github.com/t33n-software/git-governance/internal/application/port"
	"github.com/t33n-software/git-governance/internal/domain/problem"
)

// transportAuthenticationSignals lists the lowercased stderr dialects Git
// emits when the transport credential for the selected remote is missing or
// rejected. The signals belong to the Git transport layer (SSH and the
// credential helper), never to a hosting provider, so the same classification
// serves GitHub, GitLab, and every future platform, and it is identical for
// implicit and explicit repository binding because every transport operation
// converges on the single commandProblem seam.
var transportAuthenticationSignals = []string{
	"permission denied (publickey)",
	"permission denied (password)",
	"could not read from remote repository",
	"authentication failed",
	"terminal prompts disabled",
	"could not read username",
	"could not read password",
	"no supported authentication methods",
}

// reportsTransportAuthenticationSignal reports whether the Git output of one
// failed operation carries a transport authentication signal.
func reportsTransportAuthenticationSignal(result processResult) bool {
	diagnostic := strings.ToLower(result.stderr)
	if diagnostic == "" {
		return false
	}
	for _, signal := range transportAuthenticationSignals {
		if strings.Contains(diagnostic, signal) {
			return true
		}
	}
	return false
}

// transportAuthenticationProblem is the single factory of the named
// transport-authentication verdict shared by the passive classification of
// every Git operation and the active pre-push probe, so both report the
// identical problem with and without --repo.
func transportAuthenticationProblem(
	identity port.RepositoryIdentity,
	action string,
	result processResult,
) error {
	return problem.Wrap(problem.Details{
		Code:        problem.CodeGitTransportAuthFailed,
		Category:    problem.CategoryGit,
		Field:       "Git transport authentication",
		Context:     strings.Join(commandSummary(identity, action), " "),
		Diagnostic:  commandDiagnostic(result),
		Expected:    "a non-interactive credential capable of authenticating the selected Git remote",
		Rule:        "Git transport operations must authenticate without an interactive prompt",
		Remediation: "authenticate Git transport with SSH or Git Credential Manager, verify with git-governance doctor, and retry",
	}, commandCause(result))
}
