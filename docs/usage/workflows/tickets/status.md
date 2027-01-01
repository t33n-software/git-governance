# Ticket status

`workflow ticket status` answers one question with live evidence: does the
newest pull request of an allocated ticket still permit continuing work on
its branch? It is the governed revalidation surface for a follow-up request
in the same context window after the pull request was created, and the
polling surface for automation above the agent.

The endpoint is a pure read: it never fetches, never stages, never commits,
and never asks for confirmation, so no `--yes` flag applies. Its authority is
the provider pull-request inventory — the same measurement the branch and
worktree hygiene already use — combined with the local allocation surfaces
reported as evidence.

Non-interactive:

```powershell
git governance --interactive never --output json workflow ticket status `
  --key GOV `
  --ticket 167
```

The report carries `ticket`, `pullRequestState` (`open`, `merged`, `closed`,
or `none`), `pullRequestNumber`, the ticket's official branches,
`worktreePath`, `remoteBranchPresent`, `recordedBase`, and an evidence-basis
`reason`. The value `none` is a different fact from a failure: the inventory
surface was readable and carries no record for the ticket. A composition
without provider pull-request evidence fails closed with
`CONFIGURATION_UNAVAILABLE` instead of inventing a state.

Interpretation for continuation:

- `open` — the review context is live; further commits to the branch are
  legitimate.
- `merged` — the review context is terminal; start follow-up work as a fresh
  ticket through `workflow worktree start` and `workflow ticket start`, and
  retire the completed worktree through the governed branch-hygiene path.
- `closed` without a merge — the boundary decision (continue, close, or
  restart) belongs to the actor.

The governed publication path refuses to push a ticket branch whose newest
pull request record is merged with `BRANCH_PULL_REQUEST_MERGED`; this query
is the read-only counterpart of that refusal, so the agent and the
orchestration layer observe one shared measurement before deciding.
