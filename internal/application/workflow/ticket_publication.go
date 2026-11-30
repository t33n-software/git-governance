package workflow

import (
	"context"
	"strings"

	"github.com/t33n-software/git-governance/internal/application/port"
	"github.com/t33n-software/git-governance/internal/domain/branch"
	"github.com/t33n-software/git-governance/internal/domain/problem"
)

// HasPullRequestPublisher reports whether this process can create a real
// provider-specific pull request rather than only emit its portable intent.
func (service *TicketService) HasPullRequestPublisher() bool {
	return service != nil && service.publisher != nil
}

// PublishPullRequest invokes the configured provider adapter for an already
// prepared pull-request intent and the selected Git remote. A successful
// publication also returns the local workspace to the develop integration
// line when that transition is enabled for the current context.
func (service *TicketService) PublishPullRequest(
	ctx context.Context,
	repository port.RepositoryIdentity,
	request port.PullRequest,
) (PublicationResult, error) {
	if service == nil {
		return PublicationResult{}, pullRequestPublisherUnavailable()
	}
	return publishPullRequest(ctx, service.git, service.publisher, repository, request, service.integrationLineReturn)
}

func publishPullRequest(
	ctx context.Context,
	git port.GitRepository,
	publisher port.PullRequestPublisher,
	repository port.RepositoryIdentity,
	request port.PullRequest,
	returnHome bool,
) (PublicationResult, error) {
	if publisher == nil || git == nil {
		return PublicationResult{}, pullRequestPublisherUnavailable()
	}
	publication, err := pullRequestPublication(ctx, git, repository, request)
	if err != nil {
		return PublicationResult{}, err
	}
	published, err := publisher.Publish(ctx, publication)
	if err != nil {
		return PublicationResult{}, err
	}
	result := PublicationResult{URL: published.URL}
	if returnHome {
		transition := returnToIntegrationLine(ctx, git, repository)
		result.IntegrationLineReturn = &transition
	}
	return result, nil
}

// PreflightPullRequest validates optional hosting configuration before a
// publication-affecting Git push. Adapters without a preflight capability
// remain supported and are invoked only during actual publication.
func (service *TicketService) PreflightPullRequest(
	ctx context.Context,
	repository port.RepositoryIdentity,
	request port.PullRequest,
) error {
	if service == nil || service.publisher == nil || service.git == nil {
		return pullRequestPublisherUnavailable()
	}
	publication, err := pullRequestPublication(ctx, service.git, repository, request)
	if err != nil {
		return err
	}
	validator, ok := service.publisher.(port.PullRequestPublisherPreflight)
	if !ok {
		return nil
	}
	return validator.Validate(ctx, publication)
}

func pullRequestPublication(
	ctx context.Context,
	git port.GitRepository,
	repository port.RepositoryIdentity,
	request port.PullRequest,
) (port.PullRequestPublication, error) {
	// The pull-request description is mandatory for every provider
	// publication; see docs/conventions/pull-requests/description-mandate.md.
	if strings.TrimSpace(request.Body) == "" {
		return port.PullRequestPublication{}, pullRequestBodyRequired()
	}
	remoteURL, err := git.RemoteURL(ctx, repository)
	if err != nil {
		return port.PullRequestPublication{}, err
	}
	return port.PullRequestPublication{
		Repository:  repository,
		RemoteURL:   remoteURL,
		PullRequest: request,
	}, nil
}

func pullRequestPublisherUnavailable() error {
	return problem.New(problem.Details{
		Code:        problem.CodeExternalCommandFailed,
		Category:    problem.CategoryExternal,
		Field:       "pull request publisher",
		Expected:    "a configured hosting-provider adapter",
		Rule:        "a real pull request can be created only through an explicit provider adapter",
		Remediation: "configure a supported hosting-provider adapter or create the displayed provider-neutral pull-request intent manually",
	})
}

// pullRequestBodyRequired enforces the mandatory pull-request description
// owned by docs/conventions/pull-requests/description-mandate.md. The layout
// canon is rendered by the endpoint help from the validator's section
// register; this error never copies it.
func pullRequestBodyRequired() error {
	return problem.New(problem.Details{
		Code:        problem.CodeInvalidInput,
		Category:    problem.CategoryGovernance,
		Field:       "pull request body",
		Expected:    "a non-empty pull-request description",
		Rule:        "every governed pull request carries a mandatory description",
		Example:     "run the publish endpoint with --help; it renders the canonical five-section skeleton verbatim",
		Remediation: "compose the description from the layout block in the endpoint help and pass it via --body-file",
	})
}

func newTicketPullRequest(name, target branch.BranchName, draft bool, body string) port.PullRequest {
	branchTicket, _ := name.Ticket()
	branchSlug, _ := name.Slug()
	return port.PullRequest{
		Source: name,
		Target: target,
		Ticket: branchTicket,
		Title:  branchTicket.String() + ": " + branchSlug.String(),
		Body:   body,
		Draft:  draft,
	}
}
