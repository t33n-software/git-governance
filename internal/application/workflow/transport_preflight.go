package workflow

import (
	"context"

	"github.com/t33n-software/git-governance/internal/application/port"
)

// verifyTransportAuthentication runs the optional non-interactive Git
// transport probe before the first remote-mutating push of a governed
// workflow, so a missing credential fails closed before any partial
// publication work. An adapter without the capability keeps its existing
// behavior; the classifier in the Git adapter names an authentication
// failure that slips through the probe window with the identical verdict,
// and the verdict is independent of the repository binding mode (with or
// without --repo).
func verifyTransportAuthentication(
	ctx context.Context,
	git port.GitRepository,
	repository port.RepositoryIdentity,
) error {
	authenticator, ok := git.(port.GitTransportAuthenticator)
	if !ok {
		return nil
	}
	return authenticator.CheckTransportAuthentication(ctx, repository)
}
