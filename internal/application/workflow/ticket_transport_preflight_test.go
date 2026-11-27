package workflow

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/t33n-software/git-governance/internal/application/port"
	"github.com/t33n-software/git-governance/internal/domain/branch"
)

// govProbeGit adds the optional Git transport authentication capability to
// the shared fake repository and records the probe order against the same
// call log so the preflight-before-push invariant is provable.
type govProbeGit struct {
	*fakeGitRepository
	probeCalls int
	probeErr   error
}

func (git *govProbeGit) CheckTransportAuthentication(context.Context, port.RepositoryIdentity) error {
	git.probeCalls++
	git.calls = append(git.calls, "transport-auth")
	return git.probeErr
}

func govPushReadyProbe() *govProbeGit {
	return &govProbeGit{fakeGitRepository: &fakeGitRepository{
		publication: branch.PublicationUnpublished,
	}}
}

func TestPushPreparedTicketPreflightsTransportBeforePush(t *testing.T) {
	git := govPushReadyProbe()
	service := newTicketServiceWithGit(git, nil, nil).WithTransportAuthPreflight(true)
	name := mustBranch("feature/ABC-123-add-export")
	base := mustBase("origin", "develop")

	if err := service.PushPreparedTicket(context.Background(), testRepository(), name, &base, false); err != nil {
		t.Fatal(err)
	}
	if git.probeCalls != 1 || len(git.pushed) != 1 {
		t.Fatalf("probe=%d pushed=%v", git.probeCalls, git.pushed)
	}
	joined := strings.Join(git.calls, ",")
	probeIndex := strings.Index(joined, "transport-auth")
	pushIndex := strings.Index(joined, "push")
	if probeIndex < 0 || pushIndex < 0 || probeIndex > pushIndex {
		t.Fatalf("transport probe must precede the push: %v", git.calls)
	}
}

func TestPushPreparedTicketStopsOnFailedTransportProbe(t *testing.T) {
	probeErr := errors.New("transport authentication missing")
	git := govPushReadyProbe()
	git.probeErr = probeErr
	service := newTicketServiceWithGit(git, nil, nil).WithTransportAuthPreflight(true)
	base := mustBase("origin", "develop")

	err := service.PushPreparedTicket(context.Background(), testRepository(), mustBranch("feature/ABC-123-add-export"), &base, false)
	if !errors.Is(err, probeErr) {
		t.Fatalf("error = %v, want the probe verdict verbatim", err)
	}
	if len(git.pushed) != 0 || strings.Contains(strings.Join(git.calls, ","), "push") {
		t.Fatalf("a failed probe must stop before any push: %v", git.calls)
	}
}

func TestPushPreparedTicketSkipsPreflightWithoutCapability(t *testing.T) {
	git := &fakeGitRepository{publication: branch.PublicationUnpublished}
	service := newTicketService(git, nil, nil).WithTransportAuthPreflight(true)
	base := mustBase("origin", "develop")

	if err := service.PushPreparedTicket(context.Background(), testRepository(), mustBranch("feature/ABC-123-add-export"), &base, false); err != nil {
		t.Fatal(err)
	}
	if len(git.pushed) != 1 {
		t.Fatalf("composition without the optional capability must keep pushing: %v", git.calls)
	}
}

func TestPushPreparedTicketWithoutPreflightBindingNeverProbes(t *testing.T) {
	git := govPushReadyProbe()
	service := newTicketServiceWithGit(git, nil, nil)
	base := mustBase("origin", "develop")

	if err := service.PushPreparedTicket(context.Background(), testRepository(), mustBranch("feature/ABC-123-add-export"), &base, false); err != nil {
		t.Fatal(err)
	}
	if git.probeCalls != 0 || len(git.pushed) != 1 {
		t.Fatalf("default composition must not probe: probe=%d calls=%v", git.probeCalls, git.calls)
	}
}

func TestVerifyTransportAuthenticationCapabilitySkip(t *testing.T) {
	plain := &fakeGitRepository{}
	if err := verifyTransportAuthentication(context.Background(), plain, testRepository()); err != nil {
		t.Fatalf("verifyTransportAuthentication(plain) = %v, want nil", err)
	}
	git := govPushReadyProbe()
	if err := verifyTransportAuthentication(context.Background(), git, testRepository()); err != nil {
		t.Fatalf("verifyTransportAuthentication(ok probe) = %v", err)
	}
	git.probeErr = errors.New("refused")
	if err := verifyTransportAuthentication(context.Background(), git, testRepository()); err == nil {
		t.Fatal("verifyTransportAuthentication must propagate the probe verdict")
	}
}
