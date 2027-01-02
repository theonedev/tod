# Server-backed stacked pull requests in tod

The CLI exposes stack operations through `tod pr`. OneDev supplies the
published relationships and executes rebases through the
[stacked PR API](#7-onedev-api-contract).

[CLI contract](#2-cli-contract) · [Inspect and merge](#3-inspect-a-stack-and-merge-a-pr) ·
[Publish](#4-create-and-publish) · [Update branches](#5-update-branches-on-onedev) ·
[Resolve](#resolve-conflicts) · [Sync](#6-check-out-and-synchronize) ·
[API](#7-onedev-api-contract) ·
[Skills](#8-agent-skills) · [Delivery](#9-implementation-and-release-checklist)

## 1. Goal and ownership

A developer can publish a series of dependent changes, respond to feedback on
an earlier PR, update the dependent branches, and resume work from any clone.
A reviewer can see exactly which changes belong to one PR and which PRs a
merge would land.

- **OneDev** owns published relationships, trunk boundaries, comparison bases,
  and merge readiness. It plans and executes merges and rebases, calculates
  conflicts, verifies resolutions and publishes the results.
- **Git** owns local branches, commits, worktrees, upstreams, and uncommitted work.
- **tod** resolves the selected PR, presents the server's plan, and performs
  the requested operation. A fresh clone with the same permissions sees the
  same published stack. Only `pr rebase` keeps temporary state in the
  current worktree when paused for conflicts.

Use `tod pr stack` to inspect the tree containing a PR. Checkout, sync and
rebase operate on one PR by default and can include related PRs with an
explicit scope flag. Keep creation, review and merge under `tod pr` as well.
Do not introduce a separate top-level command group, stack ID, stack
configuration file, commit trailer, background synchronization or a second
graph stored in the clone. Push branches with Git and open dependent PRs
with `tod pr create <title> --target-branch <parent-source-branch>`.

### Running example

```text
main
└── #101  core   Extract shared service
    ├── #102  api    Expose service over HTTP
    │   └── #103  web    Add settings page
    └── #104  cli    Add command-line client
```

| Request | Scope |
| --- | --- |
| `tod pr stack 102` | All four PRs, with #102 selected |
| Review #102 | The changes belonging to #102, with #101 available as context |
| Assess #102 under `MERGE_IF_ACCEPTABLE` | Assess the diff of #102 only. Check that the merge path includes #101 and rely on OneDev to enforce its merge requirements. |
| `tod pr rebase 102` | Rebase only `api` onto the current `core` tip. Leave #101, #103 and #104 untouched. |
| `tod pr rebase 102 --subtree` | Rebase `api` onto `core`, then `web` onto `api` as needed. Leave #101 and #104 untouched. |
| `tod pr rebase 102 --parents` | Follow the merge path. Rebase `core` onto `main`, then `api` onto `core` as needed. Leave #103 and #104 untouched. |
| `tod pr rebase 102 --all` | Consider all four PRs, starting at #101. Include #104 if it needs rebasing or #101 is scheduled for rebase. |
| `tod pr rebase --continue` after `--parents` pauses at #101 | Submit the edits for `core` against `main`, then resume the merge path to #102. |
| Merge #102 | Land #101 and #102 into `main` in that order. Retarget #103 and #104 to `main` and attempt to rebase them |
| Sync #103 after that merge | Refresh only the existing local `web` branch. Leave `main` untouched. Sync #104 separately. |

A stack is a tree of open PRs within one project. Each source branch targets
its immediate parent. A PR targeting a trunk starts a new tree. OneDev
considers a PR stacked only when its valid tree contains multiple PRs.
After #102 merges, #103 and #104 each stand alone in this example. The default
branch and additional project trunks define boundaries. When a source is
itself a trunk, traversal stops there. The PR into the upstream stack and
the PRs targeting that trunk belong to different trees. Siblings that only
share a trunk are independent. Never infer membership from commit ancestry,
an issue number, a branch prefix, or the list of branches in a clone.

## 2. CLI contract

| Command | Effect | Requires a checkout |
| --- | --- | --- |
| `tod pr stack [pr] [--json]` | Inspect the published tree | Only to infer context |
| `tod pr checkout <pr> [--for-write] [--subtree\|--parents\|--all] [--json]` | Check out a PR. Optionally prepare related tracking branches. See [checkout and sync](#6-check-out-and-synchronize) for closed PRs, forks and write permission. | Yes |
| `tod pr sync [pr] [--subtree\|--parents\|--all] [--rebase-local] [--json]` | Refresh existing local source branches in scope, optionally replaying divergent local commits. | Yes |
| `tod pr rebase [pr] [--subtree\|--parents\|--all] [--dry-run\|--ignore-local-changes] [--json]` | Preflight scheduled sources and rebase on OneDev. On success, sync existing local source branches in scope. | Only to infer context, check local commits, prepare conflicts or sync locally |
| `tod pr rebase --continue [--json]` | Submit the current resolution and resume the saved selection and scope | Same worktree |
| `tod pr rebase --abort [--json]` | Discard local resolution edits and restore the starting checkout offline | Same worktree |
| `tod pr create <title> --target-branch <branch>` | Open a PR targeting the specified branch | Only to infer context |
| `tod pr get <pr>` | Include the merge path and stack context | Only to infer context |
| `tod pr merge <pr> <merge-plan-token>` | Land the PR and its required ancestors. Warn about rebase failures. Suggest syncing surviving branches and cleaning up eligible merged branches. Never sync or delete local branches automatically. | Only to infer context or suggest local commands |

### Selection and output

- Use the normal configuration, authentication and server version check
  except for `pr rebase --abort`. Validate arguments and flags before
  aborting offline without loading configuration. All commands inherit
  `--working-dir` from `tod pr`.
- `pr rebase --continue` and `pr rebase --abort` read the saved operation
  in the current worktree. Reject a PR argument, any scope flag, `--dry-run`,
  `--ignore-local-changes` or both continuation flags together. Skip branch
  inference even on detached HEAD.
- Accept `--ignore-local-changes` only when starting a rebase. Reject it
  with `--dry-run` before any request. Never prompt or push local commits.
- Accept the existing PR reference formats, including `42`, `'#42'`,
  `team/app#42`, and `APP-42`. A qualified reference suffices for API-only
  operations outside a checkout. Bare numbers require a current project.
- When starting a command with an optional PR argument, resolve an omitted
  `[pr]` by matching the checked-out source branch to exactly
  one open same-project PR. Reuse the lookup logic of `pr current-reference`,
  filtering for the correct source project before deciding uniqueness.
  Keep the existing `pr current-reference` contract.
  On detached HEAD, no match, or ambiguity, tell the user to supply a PR.
  Never pick a child implicitly when on a trunk.
- `pr checkout`, `pr sync` and `pr rebase` default to the selected
  PR (`SINGLE`). Accept at most one of `--subtree`, `--parents` and `--all`.
  Reject combinations before any request. For checkout and sync,
  each in-scope PR contributes only its source branch (section 6).
- Only `pr stack` and expanded scopes require stack support and a configured
  trunk. A single-PR checkout or sync reads `GET get-pull-request`. Rebase
  requests a plan directly. Sync and rebase require an open same-project PR.
- Require a matching project remote for local operations. Only a single-PR
  checkout with `--for-write` may repoint a remote to a fork (section 6).
- `pr stack` defaults to a tree. Checkout, sync and rebase default to a
  readable summary. Each accepts `--json` for a single JSON object on
  stdout, including on preview, continuation and abort where applicable.
  `pr get`, `pr create` and `pr merge` already return JSON and accept
  `--json` without changing the payload. Keep `pr get-diff` as a raw patch.
  Follow the [CLI output rules](cli.md#output-formats) for all commands.
  Send warnings, Git diagnostics and errors to stderr.
- Exit zero for success, including inspection of an `INVALID` graph or an
  empty rebase plan with no local sync errors. `pr rebase` exits nonzero when
  paused for conflicts, even if the files are ready for editing.
  A successful abort exits zero. Exit nonzero on invalid input, inaccessible
  resources, an unsafe local update, or incomplete execution. After partial
  execution, emit the result before returning the error. Identify completed,
  failed and skipped actions individually. Never imply rollback of a
  successful branch update.
- `pr rebase --dry-run` reports the plan and local preflight findings
  without updating refs or queuing work. Local blockers alone do not fail
  a preview.

## 3. Inspect a stack and merge a PR

### `tod pr stack [pr]`

```text
$ tod pr stack 102
team/app  main
└── #101 core  Extract shared service
    ├── #102 api  Expose service over HTTP *
    │   └── #103 web  Add settings page [outdated]
    └── #104 cli  Add command-line client

Merge order for #102   #101 → #102
Remaining PRs          #103, #104
Pending rebase steps (whole stack)  #103
```

Mark the selected PR with `*` even when invoked outside a checkout. Show
target relationships in the tree, preserving the server's parent-first
order. Below the tree, display the selected PR's merge order exactly as
returned in `mergePath`, followed by the remaining PRs.

Read the tree from `GET get-pull-request-stack`. The only markers on
each PR are `[outdated]` and `*` when applicable. For an
invalid graph, show the errors with the implicated branches and references
and skip rebase planning.

For a valid tree, both `pr stack` and `pr stack --json` separately request
`GET get-pull-request-rebase-plan` with `scope=ENTIRE_STACK` for the
same selection. Show pending steps below the tree and label them as
applying to the whole stack. Never run local preflight for
inspection.

Check that `project` and `selected` match the snapshot. For each returned
step, find its `reference` in `members` and compare the source and target
branch names and both observed tips. Use the member's `headCommitHash`
for the source tip and the parent's `headCommitHash` or `trunkHead` for
the target tip. If a step has no matching member or any comparison fails,
omit the rebase indicators, report the change and ask the caller to refresh.

This check is best effort. Changes to members absent from the steps can
go undetected between the two reads. Accept an empty plan when the project
and selection match. No snapshot fingerprint or additional read is required.

`pr stack --json` returns the section 7 snapshot with `rebasePlan` added for
a valid tree. Omit `rebasePlanToken`. A single open same-project PR rooted
at a trunk forms a valid one-PR tree and can be checked out or synced by
itself. Report it as a single PR and show its pending rebase step if it
is outdated. A closed PR has no live membership. Tell the caller to
select a surviving open PR.

### Stack details in `tod pr get`

`tod pr merge` already supports stacked PRs. OneDev uses the saved
`mergePlanToken` to merge the selected PR and its required ancestors in
one request. The command syntax and merge endpoint stay unchanged.

For every open PR, OneDev returns a top-level `targetHeadCommitHash` containing the
full Git object ID of the immediate `targetBranch` tip at read time.
`updates[].targetHeadCommitHash` remains the tip recorded at each update.
The live tip can advance without a new source update.

OneDev includes a compact `stack` object for stacked or invalid requests.
Ordinary and closed PRs omit it. PR details retain `targetBranch`, `baseCommitHash`,
`headCommitHash`, `updates`, `reviews` and the open PR's `mergePlanToken`.
The following excerpt for #102 uses project-qualified PR references.

```json
{
  "targetBranch": "core",
  "targetHeadCommitHash": "2222222222222222222222222222222222222222",
  "headCommitHash": "3333333333333333333333333333333333333333",
  "stack": {
    "trunk": "main",
    "mergePath": ["team/app#101", "team/app#102"],
    "remaining": ["team/app#103", "team/app#104"],
    "blockingAncestor": null,
    "errors": []
  }
}
```

The immediate target remains `core` even though the final destination is
`main`. Obtain the path and token from the same server plan. The `mergePath`
array lists PRs in execution order, parent first. The list of survivors is
informational and can change independently of the token. For an invalid
graph, report errors, omit actionable paths, and block stack mutations.
Ordinary PRs keep their existing behavior.

### Conflicts blocking `tod pr merge`

When a conflict blocks landing, identify the affected PR, including a
blocking ancestor when applicable. Show its source and immediate target.
Choose the recovery command by the selected PR's stack membership,
regardless of the landing strategy.

- For an ordinary open same-project PR, suggest `tod pr rebase <pr>`.
- For a stacked PR, suggest `tod pr rebase <pr> --parents` using the
  selected PR even when an ancestor caused the conflict. Explain which
  ancestor branches may be rewritten and show how to preview the steps
  with `--dry-run`. For example, if #101 blocks #102, suggest
  `tod pr rebase 102 --parents` and warn that `core` may be rewritten.

Use the same guidance whether a stacked PR conflicts with its immediate
target or only with its parent's merge preview. No additional merge
calculation or conflict classification is needed. Never run the suggested
command or retry landing automatically. After a source changes, a later
merge requires a fresh merge plan and token and must satisfy current
review and build requirements.

### Post-merge warnings and suggestions in `tod pr merge`

When a successful response contains `rebaseErrors`, warn on stderr that
the merge succeeded and identify the surviving branches that failed to
rebase. Preserve the JSON on stdout and the zero exit status. Never retry
the merge to repair those branches. For a conflict, suggest
`tod pr rebase <surviving-pr>` against its new target as described in section 5.

After a successful merge in a matching checkout, print optional sync and
cleanup commands on stderr. Check each branch independently and omit any
suggestion whose eligibility cannot be verified. These lookups are best
effort. They must never block the merge, replace the supplied merge token,
change stdout or affect the exit status. Never run the suggested commands
automatically. Leave local refs, upstreams and the checkout untouched.

**Sync surviving branches.** Suggest `tod pr sync <pr>` for each surviving
open PR whose source branch exists locally. Use the pre-merge `stack.remaining`
list as candidates and confirm each PR's current status and source after the
merge. Check `refs/heads/<source>`. A remote-tracking ref alone does not count.

For example, after merging #102 with both `web` and `cli` present locally,
suggest the following commands. If only `web` exists, show only the first.

```text
tod pr sync 103
tod pr sync 104
```

If a survivor failed to rebase, keep its warning separate and explain that
sync only refreshes the local branch from the published tip.

**Clean up merged branches.** Consider only the selected PR and the ancestors
in its pre-merge `stack.mergePath`. For an ordinary PR, consider only that PR.
Suggest `git branch -d -- <source>` once per eligible local branch, quoting
the branch name safely for the shell. Apply the same checks to configured
trunks. Require all of the following:

- OneDev confirms the PR merged. A live check after the merge confirms that
  the remote source branch is gone. A missing remote-tracking ref or a
  failed lookup does not establish deletion.
- The local branch exists and its configured upstream matches that source
  branch on the correct project remote, even if the tracking ref is gone.
- The local tip equals or is an ancestor of the PR's final published source
  head, so the branch has no unpublished commits.
- The branch is not checked out in any worktree.

For example, if merging #102 removes both remote sources and both local
branches qualify, suggest these commands separately from the sync commands.

```text
git branch -d -- core
git branch -d -- api
```

Git may refuse deletion after a squash or rebase merge. Never suggest
force deletion or prune remote-tracking refs.

## 4. Create and publish

### Add one layer

```bash
git switch -c api core
# Implement and commit the API, then push the source branch.
git push -u origin api
tod pr create "Expose service over HTTP" --target-branch core
```

Set `--target-branch` to the parent PR's source branch. OneDev discovers
stack membership from open same-project PRs and the configured trunks.
If the parent closes before creation, the target remains the specified
branch and the new PR may be ordinary. To start a separate stack, target
a configured trunk directly.

Use the same source and target options for `pr create`,
`pr get-commit-message-requirement` and `pr get-title-and-description-requirement`.
The server evaluates requirements against the effective target branch.
Outside a checkout, specify both `--source-project` and `--source-branch`.

### Create a stack from existing local branches

Push the branches with Git, then open each PR after its parent. This
example assumes `origin` points to `team/app` and `main` is its default
branch and a configured trunk.

```bash
git push -u origin core api web cli
tod pr create "Extract shared service" --source-branch core
tod pr create "Expose service over HTTP" --source-branch api --target-branch core
tod pr create "Add settings page" --source-branch web --target-branch api
tod pr create "Add command-line client" --source-branch cli --target-branch core
```

If `team/app` is a fork, specify `--target-project team/app` on every PR
to keep the stack in that project. To start on another configured trunk,
pass `--target-branch release` on the root PR. Each child inherits the
trunk through its parent. Use the same target branch for siblings
such as `api` and `cli`.

## 5. Update branches on OneDev

Source updates always use rebase. OneDev can preview incoming changes
with a three-way merge without moving either branch. A clean preview
does not guarantee that every commit will replay cleanly.

### Rebase one PR

```bash
tod pr rebase 102              # Rebase api onto core
# If paused, edit the listed files, then run
tod pr rebase --continue       # Repeat for each conflicting commit
# To cancel while paused, run tod pr rebase --abort instead
```

Without scope flags, `tod pr rebase [pr]` accepts an ordinary open
same-project PR or a member of a valid stack. Reject a PR in an invalid graph.
OneDev rebases only its source branch onto its immediate target, regardless
of the PR's merge strategy. A clean rebase publishes immediately. If the
result already matches the source tip, OneDev leaves the remote branch unchanged.
In both cases, tod automatically syncs only the existing local source
branch under section 6's safety rules, even for a root PR.

On conflict, prepare the files automatically in a safe worktree as described
below. After the last `--continue`, stop at this PR. Never rebase its
descendants, land the PR or update a preview ref.

### Choose the rebase scope

```bash
tod pr rebase 102                     # Only #102
tod pr rebase 102 --subtree           # #102 and #103
tod pr rebase 102 --parents           # #101 and #102
tod pr rebase 102 --all               # #101, #102, #103 and #104
tod pr rebase 102 --parents --dry-run # Preview the merge path rebase
```

Every scope includes the selected PR, whether explicit or inferred.
`--subtree`, `--parents` and `--all` are mutually exclusive. Reject
combinations before submitting a request. All four scopes support
`--dry-run` and can be continued or aborted after a conflict.

- **Default (`SINGLE`)** updates only the selected PR, even at the root.
- **`--subtree` (`SUBTREE`)** includes all descendants. This and the default
  start at the selected PR's immediate target tip, even if that target is
  behind the trunk. For #102, `core` stays read-only in both cases.
- **`--parents` (`PARENTS`)** follows `mergePath` from the root down to
  the selected PR, inclusive. Start at the trunk tip. Exclude siblings,
  other side branches and descendants of the selection.
- **`--all` (`ENTIRE_STACK`)** starts at the trunk tip and visits the entire
  tree. Selecting the root with `--subtree` covers the same members.

For a valid one-PR tree, all four scopes select just the root. Each plans
one step against the trunk if the root needs rebasing and zero otherwise.

Rebasing never moves the remote trunk or changes other trees sharing it.
Scope does not change the merge path or automatic rebases after landing.

OneDev visits every in-scope PR parent first. Schedule a step if the PR
needs rebasing against its actual target or its parent has a scheduled
step in this scope. If only #103 is outdated, the default plan at #102 is
empty while `--subtree` schedules #103. If only #101 is behind `main`,
both the default and subtree plans at #102 are empty. `--parents` schedules
#101 followed by #102, and `--all` also includes #103 and #104.

For example, suppose `main` and `api` changed the same line while `core`
still has the original line. Rebasing #102 onto `core` alone can succeed
while its merge preview conflicts. With `--parents`, OneDev first brings
the change from `main` into `core`, then exposes the conflict while rebasing
`api` onto the updated `core`. Resolve it against that branch. Never write
to a preview ref.

- `--dry-run` returns the ordered steps with each PR, source, target and
  both observed tips, plus the local preflight findings. A later execution
  always reads and checks its own plan. No separate preview is required.
- `pr rebase` reads the scoped plan with `GET get-pull-request-rebase-plan`,
  checks scheduled sources and submits the token to `POST rebase-pull-request`.
  Submit even an empty plan for validation. It succeeds without moving refs.
- OneDev checks project permissions on submission and branch protections
  and expected tips as each step executes. Use the updated parent tip
  produced by a preceding successful step.
- Return each step as `updated`, `unchanged`, `failed` or `skipped`. Always
  use the planned `sourceTip` as `oldHead`. Set `newHead` to the resulting
  source tip on success or `null` for failed and skipped steps. Include the
  failure reason or blocking parent. Skip descendants of a failed step and continue with
  independent steps in scope. Omit out-of-scope PRs from the results.
  A failure is nonzero even when other branches moved.
- OneDev performs all rebases. Once the entire requested scope succeeds,
  tod automatically syncs existing local source branches in that scope as
  described in section 6. On conflict, report every step and
  automatically prepare the first conflicting PR in plan order for editing
  when the worktree is safe. Never start a local Git rebase.

### Check for unpublished commits before rebasing

`pr rebase` reads a fresh plan from OneDev before
submitting any rebase (section 7). In a matching checkout, check **all
scheduled source branches before the first update**, including steps
scheduled because a parent will move. Check local branch refs even when
another branch is checked out. Skip absent branches, unscheduled PRs
and targets unless they are themselves scheduled sources. Outside a
matching checkout, skip the local check and report that it was skipped.

Compare each local tip to the plan's `sourceTip`. Use Git ancestry and,
when needed, the same open PR's `updates[].headCommitHash` values or
equivalent server proof. A cached remote-tracking ref alone is insufficient.
If objects are missing, obtain the history needed for comparison without
moving refs or changing the checkout. Verify the fetched source against
the plan. Stop on a changed remote tip or a failed read.

| Local tip | Preflight decision |
| --- | --- |
| Equal to or an ancestor of the planned source tip | Proceed. |
| Proven previous published head of this same open PR | Proceed, even after a rewrite. Section 6 still governs local refresh. |
| Ahead of the planned source without that proof | Block. Suggest pushing the local commits first if intended for this PR. |
| Divergent or ancestry cannot be established, without that proof | Block. Ask the user to inspect and reconcile the histories first. Never suggest a force push. |

Collect every blocker and report each PR, branch and reason. On a
preview, return the findings and exit zero. If execution is blocked, exit
nonzero before submitting the plan. Do not update any branch, prepare
conflicts or run sync. Show the command to retry against published sources
with `--ignore-local-changes`, preserving the selection and scope. For
example, with a verified matching upstream and an ahead branch:

```text
$ tod pr rebase 102
Local api is ahead of the published source for team/app#102.
To include these commits, run git push origin api and retry.
To rebase only the published source, run tod pr rebase team/app#102 --ignore-local-changes.
```

`--ignore-local-changes` allows execution despite these local commit
blockers. Report them as warnings. It never pushes local work, changes
the server plan, bypasses plan validation, or relaxes conflict preparation
or sync safety. Uncommitted edits are handled by those worktree checks.
An ignored local branch can still diverge after publication and cause
automatic sync to exit nonzero. Conversely, an empty plan has no preflight
blockers, but sync still checks all in-scope sources under section 6.

Recheck the local tips before submitting, including any previously absent
source. If a tip changed, repeat the check against the plan. OneDev
validates the token before starting work. If the plan is stale, stop and
request a fresh invocation. Never silently replace the checked plan.

### Resolve conflicts

```bash
tod pr rebase 102 --all     # #101 succeeds, #102 and #104 conflict, #103 is skipped
# Edit the files prepared for #102
tod pr rebase --continue    # Publish #102, replan the whole stack, update #103, pause at #104
# Edit the files prepared for #104
tod pr rebase --continue    # Publish #104 and finish the whole stack
```

Keep the **original selection, scope and local override**
throughout the operation. Resolve one PR at a time against its actual target. OneDev calculates
the comparison base and performs the rebase. The user needs no previous
parent tip, local rebase, commit or force push.

If there is no suitable worktree, report the failed PR and target, explain
the blocker and leave the checkout and resolution state untouched. Print
the command to rerun in a safe checkout using the original qualified PR
and any original scope and override flags. This starts a fresh operation.
Without saved state, `--continue` cannot resume the operation.

| Start command | Operation | After `--continue` publishes the resolved source |
| --- | --- | --- |
| `tod pr rebase [pr]` | Rebase only the selected source onto the actual target | Finish and sync `SINGLE` scope under section 6. |
| `tod pr rebase [pr]` with `--subtree`, `--parents` or `--all` | Rebase the conflicting source onto its actual target | Replan and execute the original selection and scope. Refresh local branches under section 6 after the operation finishes. |

For `SUBTREE`, `PARENTS` and `ENTIRE_STACK`, read a fresh plan after each
publication with the saved selection and scope. Repeat the full preflight
with the saved override setting before submitting the new token. If blocked,
report the completed publication and the new blockers, finish local cleanup
and show how to restart the original command. Do not sync a partial result.
Use the new execution results to find the next conflict.
Independent branches may already have succeeded. Skip up-to-date branches
and never replay a saved list of failed steps. Repeat until the requested
scope succeeds or a failure requires separate action. Report any remaining
failures and keep every successful update.

For example, if `tod pr rebase 102 --parents` pauses at #101, keep #102
as the selection and `PARENTS` as the scope. After fixing #101, continue
through #102 only. If `--subtree` pauses at #103, resume with #102 and
`SUBTREE`. With `--all`, retain #102 and `ENTIRE_STACK` even when editing
#101 or #104.

If #102 has landed and #103 failed to rebase onto `main`, use
`tod pr rebase 103` for just `web`.
A successful rebase automatically syncs only `web` if present locally.
Use `tod pr sync 103` for the same local refresh without a rebase.
Leave local `main` and the now independent #104 alone.

#### Editing and recovery

1. **Start.** Use the first editable conflict in the
   [execution response](#rebase-execution-response) directly. Its
   `pendingResolution` identifies the failed PR, which can differ from the
   selection. Verify the fetched heads and apply section 6's checkout
   safety checks. Refuse a second resolution in the same worktree. Before
   changing the checkout, save the original branch or detached HEAD and
   tip, server, project, whether `--ignore-local-changes` was
   supplied, original qualified selection (including an inferred PR) and
   effective scope. Keep these fixed across pauses. Separately record the current
   conflicting PR, source and target branches and tips, managed
   paths, current token and ordered answers.
   Use `git rev-parse --git-path tod-resolution.json` to locate this state
   in the current worktree's Git directory.
2. **Edit.** Detach at `targetHead` in the current worktree. Apply
   `conflict.changes`, then install the supplied base, ours and theirs as
   Git index stages 1, 2 and 3 where present. Show conflict markers for
   text. For a missing side, leave the surviving file for the user to keep
   or delete. For binary conflicts, explain how to select a side or supply
   a replacement. Validate paths before writing and reject paths that
   escape the worktree, enter Git metadata or traverse symlinks.
   Leave local branch refs untouched. Show the affected commit, paths and
   exact continue and abort commands.
3. **Continue.** Run `tod pr rebase --continue` in the same worktree.
   Keep the saved operation fixed.
   Send the saved selection, scope and conflicting PR with every
   submission. OneDev checks membership during resolution. Skip the
   separate `GET get-pull-request-stack` membership check.
   Skip the local commit check when submitting answers. Apply it to each
   fresh rebase plan with the saved override after publication.
   Read the working files for the listed paths, including modes and
   intentional deletions. Reject leftover conflict markers and unrelated
   edits. No `git add` is required. Save the answer and resend all answers
   for this PR in order via the [resolution API](#conflict-resolution-api).
   Each submission can publish immediately. For another
   `CONFLICTS` response, rebuild the next step from `targetHead` and the
   new response, even if the same file conflicts again.
4. **Resume or finish.** On `COMPLETED`, record the published head and
   restore the starting checkout. For `SINGLE`, finish without replanning.
   For broader scopes, replan with the original selection and scope.
   If execution returns another conflict, repeat the checkout safety
   checks and prepare it with the new conflict token and empty answers.
   Never resubmit a completed resolution. Once no further
   conflict is pending, clear temporary state and report the final result
   and any local refresh separately.
5. **Abort.** Run `tod pr rebase --abort` and no PR argument.
   Use only the saved operation and local Git state. Make no network requests.
   Discard only the current resolution edits, restore the starting checkout
   and clear local state. Aborting never undoes published updates or
   schedules more work. If restoration would overwrite unrelated work
   during finish or abort, stop and retain recovery information.

Preserve the edits and local state across interruptions and rejected
submissions. If a response was lost, re-read the PR and both tips before
retrying. Never resubmit against changed inputs. On stale inputs, explain
how to save the edits, abort and restart. If publication succeeded but
local cleanup, rebasing or sync failed, report each outcome separately.

For an unsupported step or an `UNSUPPORTED` response during resolution,
show the server's reason, message, affected paths and historical merge
when available. Never prepare an unsupported step for editing. If already
editing, offer `--abort` after saving any useful edits. Tell the user to
rebase the source branch onto the target manually with Git, push the
rebased branch, then retry `tod pr rebase` with its saved selection and
scope. Never guess a comparison base or silently switch operations.

## 6. Check out and synchronize

```bash
tod pr checkout 102                      # Switch to api
tod pr checkout 102 --parents --for-write # Check access, prepare core and api, switch to api
tod pr sync 102                          # Refresh api only
tod pr sync 102 --rebase-local           # Replay unpublished api commits after divergence
tod pr sync 102 --subtree                # Refresh api and web
tod pr sync 102 --all                    # Refresh core, api, web and cli
# After #102 lands, select an open survivor in each resulting tree
tod pr sync 103                          # Refresh web only
tod pr sync 104                          # Refresh cli only
```

### Checkout eligibility and write access

Without a scope flag, `pr checkout <pr>` reads the PR directly. It accepts
closed PRs and cross-project PRs. For an open same-project PR use the
branch safety rules below. For closed PRs and forks, fetch the recorded
`headCommitHash` from the target project for review. Check out that commit
detached for a closed PR or when reviewing a fork PR from the target project.
From the source project, check out the open fork PR's source branch.
Leave unrelated local branches alone and update already retrieved submodules.

With `--for-write`, require write access to the source project via
`GET get-pull-request` with `forWrite=true` before any local update. For a
single PR, use the source project to fetch the head and check out the source
branch. When starting from a fork PR's target project, switch the remote to
its source project. Reject a missing source project or denied permission.

With `--parents`, `--subtree` or `--all`, require a valid stack of open
same-project PRs and a matching remote. Allow `--for-write` with any scope.
Check the selected PR's source project once because all members share it.
Never switch the remote or fall back to single-PR checkout on a stack error.

### Select local branches

For open same-project PRs, use the same scope for `pr checkout`, `pr sync`
and automatic sync after rebase. **Only source branches enter the local plan.**
A target branch, including a trunk, is in scope only if it is itself the
source of an in-scope PR. For example, `--parents` at #102 includes `core`
because it is the source of #101. The local `main` branch stays untouched
even with `--all`.

| Scope | PRs | Local branches at #102 | Local branches at #101 |
| --- | --- | --- | --- |
| Default (`SINGLE`) | Selection | `api` | `core` |
| `--subtree` (`SUBTREE`) | Selection and descendants | `api`, `web` | `core`, `api`, `web`, `cli` |
| `--parents` (`PARENTS`) | Merge path through selection | `core`, `api` | `core` |
| `--all` (`ENTIRE_STACK`) | Entire tree | `core`, `api`, `web`, `cli` | `core`, `api`, `web`, `cli` |

| Behavior | `checkout` | Standalone and automatic `sync` |
| --- | --- | --- |
| Missing source branch in scope | Create a tracking branch | Leave absent |
| Existing branch in scope | Refresh if safe | Refresh if safe |
| Known branch blocker | Preserve the blocked branch and continue | Preserve the blocked branch and continue |
| Final checkout | Switch to the selected PR source if safe, otherwise stay on the starting branch or detached HEAD | Preserve starting branch or detached HEAD |
| Branches outside scope | Leave untouched | Leave untouched |

### Automatic sync after rebase

In a checkout of the selected project, apply the `sync` rules once after
`pr rebase` succeeds, whether it finishes immediately
or through `--continue`. Restore the starting checkout first if resolving
conflicts. Use the original selection and scope, including an inferred
selection. Include branches that needed no server update, even when the
rebase plan was empty.

For `SINGLE`, read `GET get-pull-request` after the rebase.
Verify the fetched source and immediate target tips against the
top-level `headCommitHash` and `targetHeadCommitHash`, respectively.
Never use `updates[].targetHeadCommitHash` for this check. Sync only the
existing local source branch. Skip `GET get-pull-request-stack` even after
an empty plan.

Skip automatic sync outside a matching checkout, on `--dry-run`, while
paused, on `--abort` or after a partial or failed server rebase. If local
sync is incomplete, report it separately from the successful server
result. Preserve all published updates.

### Fetch and verify

For `SINGLE`, use `GET get-pull-request` and the live source and target
tips as for automatic sync above. For broader scopes, read a fresh snapshot
from `GET get-pull-request-stack` without a scope parameter. Apply the
requested scope locally using `members` and `mergePath`. Checkout and sync
never request a rebase plan. Its steps can omit up-to-date members.

For open same-project PRs, fetch the sources and immediate
targets of the in-scope PRs into remote-tracking refs. Verify their tips
against the observed heads. For example, `pr sync 102` refreshes
`origin/api` and `origin/core` for a remote named `origin`. With a local
`api` branch, the user can run `git diff origin/core...api` even if local
`core` is missing or stale.

Leave out-of-scope local targets and their upstreams untouched. Omit
them from the `branches` results. Their divergence or use in another
worktree does not block the operation.

Wait for pending PR updates as described in section 7 before fetching.
If the remote does not match, a shared fetch fails, or the graph or heads are
inconsistent or change during planning, stop before moving local branches
or switching the checkout. Fetches may already have refreshed
remote-tracking refs.

Never push, merge divergent histories, delete branches, stash work, or
change another existing worktree's checkout. Only standalone
`pr sync --rebase-local` can replay local commits.

### Decide each local update

Apply the same rules to every in-scope source branch, including configured
trunks. Use native tracking refs and PR update history. Inspect the local tip and
upstream before fetching. Fetching alone is never proof that the local
branch has no unpublished work.

| Observed state | Action |
| --- | --- |
| Local and remote tips equal, matching or absent upstream | Keep the tip. Connect an absent upstream on `checkout`. |
| Matching upstream and local tip behind | Fast-forward to the verified remote tip. |
| Matching upstream and remote tip behind | Preserve local commits. Report `ahead`. |
| Rewritten source branch with matching upstream and a local tip previously published on this same open PR | Refresh to the verified remote tip. Record the old tip in the result and Git reflog. |
| Divergent tracking branch with `--rebase-local` and a linear series of local commits based on a published head of this PR | Replay those commits onto the verified source tip and report `rebased`. |
| Different upstream, unverified divergence, or missing upstream on unequal tips | Mark this branch `blocked`, preserve its tip and report the reason. |
| Branch absent locally | Follow the command's creation rule above. |

Use the first matching rule. For each `ahead` branch, preserve its local
commits and warn on stderr. An `ahead` warning alone does not fail
`checkout` or `sync`. If the selected branch is ahead, `checkout` switches
to its existing local tip if the switch is safe.

On a rewrite, use the PR's `updates[].headCommitHash` values or equivalent
server proof.
Never reset a branch based solely on its name, an outdated remote-tracking
ref, patch similarity, or the disappearance of another branch.

For `--rebase-local`, walk the local side of the divergence back to the
nearest parent recorded as a head of this PR. Block if a merge or the
end of the local history is reached first. Use Git rebase with this
explicit base and the verified source tip. Keep other refs unchanged.
Rebase non-current branches in temporary worktrees and the current
branch last. On conflict, report `failed`, keep Git's rebase state, and
identify the worktree and commands to continue, abort and clean up.

Preflight all planned changes. Identify branches checked out elsewhere
with `git worktree list`. Block a move or switch that would affect another
worktree and give its path. Unrelated worktrees do not block the operation.
Before touching the current checkout require a clean index and worktree,
no unfinished Git operation, and no untracked or ignored file that would be
overwritten. Preserve edits on an untouched checkout. Follow the existing
checkout behavior for already retrieved submodules.

### Handle blocked branches

After the shared fetch and verification succeed, evaluate each branch
independently for `checkout` and both forms of `sync`. Preserve each blocked
branch and its upstream, report `blocked` with the reason and continue with
every other safe branch. A blocked parent does not block its descendants.

For `checkout`, include the switch in the selected branch's preflight.
Switch to that branch if safe, even if other branches are blocked or fail.
If the selected branch is blocked or its update fails, stay on the starting
branch or detached HEAD and still create or refresh other safe branches.
Sync preserves the starting checkout except while Git has paused a local
rebase of the current branch in detached HEAD mode.

Recheck expected local tips and worktree ownership when moving refs.
If a branch update or switch fails, report `failed` and continue where
safe. Stop on a repository-wide failure. On interruption or early exit,
identify completed and unattempted actions. Keep successful updates.
Return the per-branch results before exiting nonzero if any branch was
blocked or failed. Rerunning computes a fresh plan.

After a merge, a former stack can split into multiple independent trees.
Use the previously reported survivors as candidates and re-read membership
by open PR. A surviving single PR can still be synchronized. There is no
local registry of past stack members to prune.

## 7. OneDev API contract

These endpoints are implemented under `/~api/tod/` in the server source.
Release versions remain to be coordinated. Requests must qualify references
with a project path (`team/app#102`) or key (`APP-102`). Responses use the
project key when configured and the project path otherwise. The top-level
`project` is always the path.

### Stack inspection and planning

| Endpoint | Contract |
| --- | --- |
| `GET get-pull-request-stack` | Takes a qualified `reference`. Returns the full stack snapshot, including merge readiness and graph errors. Inspection takes no scope and computes no rebase plan or token. |
| `GET get-pull-request-rebase-plan` | Takes a qualified `reference` and optional `scope` (default `SINGLE`). Returns the ordered rebase plan and token for the requested scope. |

### PR endpoints

| Endpoint | Contract |
| --- | --- |
| `GET get-pull-request` | With `forWrite=true`, checks write permission in the source project. Returns the live `targetHeadCommitHash` for open PRs. The stack summary in section 3 and `mergePlanToken` use the same graph and merge plan. |
| `POST merge-pull-request` | Preserves the existing request and successful PR identity. Includes structured `rebaseErrors` when a post-merge rebase fails. |
| `POST rebase-pull-request` | Takes the same query parameters as the planning GET. Validates the token in the JSON body and returns ordered step results for every scope. |
| `POST resolve-pull-request-rebase-conflicts` | Takes the original `reference` and `scope` plus `conflictingReference`. Verifies conflict tokens and scope membership before publication. |
| `POST create-pull-request` | Takes `sourceBranch` and optional `targetBranch` in the JSON body or the multipart `data` JSON field. |
| `GET get-pull-request-commit-message-requirement` and `GET get-pull-request-title-and-description-requirement` | Take the same branches as query parameters and evaluate protection rules for the effective target. |

After pushing `api`, send the following JSON to
`POST create-pull-request?sourceProject=team%2Fapp` to target `core`.

```json
{
  "title": "Expose service over HTTP",
  "sourceBranch": "api",
  "targetBranch": "core"
}
```

### Existing endpoints reused without changes

| Endpoint | Use |
| --- | --- |
| `GET query-pull-requests` | Find open PRs for the checked-out source branch when the caller omits the PR reference. |
| `GET get-pull-request-diff` | Read the selected PR's diff through the saved update for review and merge assessment. |

### Post-merge results and local suggestions

Each entry in `rebaseErrors` carries the surviving PR's qualified `reference`,
`source` and `target` branch names, a machine-readable `reason` and a
human-readable `message`. Use `reason` to identify conflicts without parsing
the message. For example, a successful merge of #102 can include this field:

```json
{
  "rebaseErrors": [
    {
      "reference": "team/app#103",
      "source": "web",
      "target": "main",
      "reason": "CONFLICT",
      "message": "Rebasing web onto main produced conflicts."
    }
  ]
}
```

Omit `rebaseErrors` when no rebase failed. These warnings leave the merge
successful. Pass the response through on stdout and follow section 3 for
warnings and suggestions on stderr.

Use `GET get-pull-request` to recheck each candidate's status, source project
and source branch after the merge. Compare the local tip with the merged
PR's `headCommitHash`, the final published source head, as described in
section 3.

Check for deletion with `git ls-remote --exit-code --refs <remote> refs/heads/<source>`
against the verified source project remote. Only a no-match result (exit 2)
confirms absence. Skip cleanup on lookup failure. This read leaves local refs
untouched and requires no additional OneDev endpoint.

### Rebase scope and server planning

`pr rebase` uses `GET get-pull-request-rebase-plan` for planning and
`POST rebase-pull-request` for execution. Both endpoints accept a qualified
`reference` and optional `scope`. Omitted scope and explicit
`SINGLE` are equivalent. Reject unknown scopes before any write. Preview
stops after the GET and local preflight.

| Caller | Selected PR | `scope` |
| --- | --- | --- |
| `pr rebase` with or without `--dry-run` | Explicit or inferred PR | `SINGLE` |
| `pr rebase --subtree` with or without `--dry-run` | Explicit or inferred PR | `SUBTREE` |
| `pr rebase --parents` with or without `--dry-run` | Explicit or inferred PR | `PARENTS` |
| `pr rebase --all` with or without `--dry-run` | Explicit or inferred PR | `ENTIRE_STACK` |
| Rebase indicators in `pr stack` and `pr stack --json` (GET only) | Explicit or inferred PR | `ENTIRE_STACK` |
| Fresh rebase after `pr rebase --continue` publishes a resolution in a broader scope | Original saved PR | Original saved `SUBTREE`, `PARENTS` or `ENTIRE_STACK` |

Keep `selected` equal to the caller's PR in every scope. Call the planner
directly with the effective scope.

- `SINGLE` requires an open same-project PR, either ordinary or part of a
  valid stack. Ordinary PRs remain eligible when unrooted or when stacking
  is unavailable. OneDev checks eligibility during planning, execution and
  conflict resolution. The CLI needs no separate stack discovery request.
  The planner uses the source rebase's out-of-date check and schedules
  zero or one step against the immediate target.
- `SUBTREE`, `PARENTS` and `ENTIRE_STACK` require a valid stack snapshot
  on the server. OneDev validates the graph independently of any prior
  inspection and selects members before scheduling steps. Excluded
  ancestors cannot trigger rewrites. `PARENTS` uses the parent-first path
  to the selection. OneDev checks membership again at each step.

A snapshot with state `SINGLE` is valid for all four rebase scopes.
`PullRequestStack.isStacked()` stays false for a one-PR tree. Its sole
root participates in planning and execution under the requested scope.
The plan, token, execution and continuation all retain that scope.

### Rebase plan response

`GET get-pull-request-rebase-plan` is read-only. It returns `project`,
`selected`, `rebasePlan` and an opaque `rebasePlanToken` for every valid
plan, including an empty one. The plan contains the effective `scope` and
ordered `steps`. Stack inspection remains a separate request.

For an invalid graph in any scope, the planning GET returns `project`,
`selected`, `state: "INVALID"` and `errors` in the stack snapshot format.
It omits the plan and token. OneDev rejects execution and continuation
if the graph becomes invalid after planning.

For example, `tod pr rebase 102 --dry-run` requests
`GET get-pull-request-rebase-plan` for #102 with the default scope.
OneDev returns the following plan. The CLI shows the steps and local
preflight findings and omits the token.

```json
{
  "project": "team/app",
  "selected": "team/app#102",
  "rebasePlanToken": "<opaque token>",
  "rebasePlan": {
    "scope": "SINGLE",
    "steps": [
      {
        "reference": "team/app#102",
        "source": "api",
        "target": "core",
        "sourceTip": "3333333333333333333333333333333333333333",
        "targetTip": "2222222222222222222222222222222222222222"
      }
    ]
  }
}
```

### Validate the checked rebase plan

OneDev binds the token to the project, selected PR, effective scope, in-scope PR
identities and relationships, source and target branch names and observed
tips, and ordered scheduled steps. It includes the latest update ID of every
in-scope PR, including unscheduled members. A new PR update invalidates
the token even if both tips return to their observed values. These IDs stay
internal to OneDev. Both branches, both tips and the latest update ID are
covered even for an empty `SINGLE` plan with a target outside the scope.
All scopes use the same token contract. Merge and conflict tokens
are separate.

`POST rebase-pull-request` requires a JSON body of the form
`{"rebasePlanToken":"<token from the planning GET>"}`. The CLI submits
the token from its own fresh read even outside Git or with the local
override. Keep `--ignore-local-changes` entirely client-side. Never send
local commits or use a client-supplied list of steps.

OneDev checks the acting subject's access and recomputes the plan before
any ref update. Missing or malformed tokens return HTTP 400. A changed
plan or a token for another valid project, selection or scope returns
HTTP 409 with `{"code":"STALE_REBASE_PLAN"}`. Neither error runs any steps.
Permission failures retain their normal errors.

Before each scheduled step, OneDev checks the PR's latest update ID
against the one captured during planning. A mismatch fails that step
without rewriting its source. OneDev rechecks membership, branch protections
and expected tips, allowing a parent tip published by an earlier successful
step in this plan. The execution never inserts new steps.
An empty validated plan succeeds with `steps: []` and moves no refs.

### Rebase execution response

`POST rebase-pull-request` returns `project`, `selected`, the effective
`scope` and `steps` for every validated execution, including partial
execution. Return one result per scheduled step in plan order. A
`SINGLE` execution has zero or one result. For example,
`tod pr rebase 102` can produce this server
response for the plan above.

```json
{
  "project": "team/app",
  "selected": "team/app#102",
  "scope": "SINGLE",
  "steps": [
    {
      "reference": "team/app#102",
      "source": "api",
      "target": "core",
      "status": "updated",
      "oldHead": "3333333333333333333333333333333333333333",
      "newHead": "4444444444444444444444444444444444444444"
    }
  ]
}
```

Every step includes the fields shown above. Always set `oldHead` to the
step's `sourceTip` from the validated plan. Set `newHead` to the published
source tip for `updated`, to `oldHead` for `unchanged`, and to `null` for
`failed` and `skipped`.

| Step status | Meaning |
| --- | --- |
| `updated` | OneDev published the new source tip. |
| `unchanged` | The scheduled step completed with the same source tip. |
| `failed` | Includes `reason` and `message`. `CONFLICT` indicates an editable conflict. Unsupported rebases carry the specific reason and diagnostics from the resolution API. Other step failures use `STALE_REBASE_SCOPE`, `BRANCH_CHANGED`, `UPDATE_CHANGED` or `REBASE_FAILED`. |
| `skipped` | Returns `reason: "BLOCKED_BY_PARENT"` and the immediate blocking parent's qualified PR reference in `blockingParent`. |

Execution succeeds when every step is `updated` or `unchanged`, including
the empty plan. Report all failures and skips, even when independent
branches succeeded. Request errors such as a stale token remain HTTP
errors and never produce simulated step results.

For the first step in plan order with `reason: "CONFLICT"`, include a
top-level `pendingResolution` containing that PR's `CONFLICTS` result in the
[resolution API](#conflict-resolution-api) format. Use the actual target
head at that step, including any earlier parent update. Other conflicts
appear only as failed steps. Omit `pendingResolution` when no editable conflict
occurred. This lets tod prepare one conflict immediately
without fetching file contents for every failed branch.

### Conflict resolution API

`POST resolve-pull-request-rebase-conflicts` applies resolutions to one open same-project PR per
request. Use the original `reference` and `scope` from the rebase, plus
`conflictingReference` from the execution response's `pendingResolution.reference`.
Qualify both references. The default scope is
`SINGLE`, which requires both references to identify the same PR.
For example, when `tod pr rebase 102 --parents` pauses at #101, send
`reference=team/app%23102&scope=PARENTS&conflictingReference=team/app%23101`.

OneDev binds the original selection and scope to every conflict token,
starting with the token in the rebase execution response. It rejects
answers for a different selection or scope. For broader scopes, OneDev
locks the PRs on the paths to the selection and the conflicting PR, then
checks membership again before publication. If the conflicting PR
is no longer in scope, OneDev returns HTTP 409 with `{"code":"STALE_REBASE_SCOPE"}`
without moving any ref. tod preserves local edits and saved state and
explains how to abort and restart.

- `pr rebase` prepares the first conflict directly from the
  execution response's `pendingResolution`.
- `pr rebase --continue` sends a non-empty `resolutions` array containing
  all answers for the conflicting PR in order. Each answer uses a conflict
  token. Never submit a rebase plan token to this endpoint.
- After `COMPLETED`, `SINGLE` goes directly to automatic sync. For broader
  scopes, repeat `GET get-pull-request-rebase-plan`, local preflight and
  `POST rebase-pull-request` using the original selection and scope.

Each request recomputes the operation. OneDev keeps no resolution session
or temporary ref between requests. Every result includes the conflicting PR’s `reference`,
`sourceBranch`, `targetBranch`, `sourceHead`, `targetHead` and `status`.

| Status on `--continue` | Meaning and additional fields |
| --- | --- |
| `CONFLICTS` | A later commit in the same PR has conflicts. `conflict` contains an opaque `token`, the `commit` being replayed, `files` and `changes`. No branch moved. |
| `COMPLETED` | OneDev verified the answers and completed the source rebase. `newHead` is the resulting source tip, equal to `sourceHead` if unchanged. |
| `UNSUPPORTED` | No branch moved. Return `reason`, `message`, `fileCount`, `paths` and optional `originalMerge`. Label `paths` as a sample if shorter than `fileCount`. |

`conflict.changes` maps clean paths to files or deletions relative to
`targetHead`. `conflict.files` maps each conflicting path to `base`, `ours`
and `theirs`. Ours is the target or the tip after replaying earlier commits.
Theirs is the commit being replayed. A missing side is null. Each file
has a numeric Git `mode` (33188 for regular, 33261 for executable) and
base64 `content`.
An empty string represents an empty file. A null file means deletion.

Append one answer per step with exactly the paths from `conflict.files`.
Send the entire ordered list on each continuation. For example, a first
answer can keep an edited `api.txt` and delete `old.txt`.

```json
{
  "resolutions": [
    {
      "token": "<conflict.token>",
      "files": {
        "api.txt": {"mode": 33188, "content": "b2sK"},
        "old.txt": null
      }
    }
  ]
}
```

Only `CONFLICTS` offers an editable step when OneDev can supply file
stages for a replay conflict. Honor `UNSUPPORTED` for cases such as
`FILE_DIRECTORY_CONFLICT`, `UNSUPPORTED_FILE_MODE`, `UNSUPPORTED_INDEX`,
`RESOLUTION_TOO_LARGE`, `ORIGINAL_MERGE_CONFLICT`, `UNSUPPORTED_MERGE`, `BASE_CONFLICT`,
`VERIFICATION_CONFLICT`, `VERIFICATION_MISMATCH` and `UNRELATED`.
The server checks permissions, branch protections and both expected tips
before publication. Stale tokens, invalid answers and permission failures
are request errors. Preserve the diagnostic and never reinterpret them
as editable conflicts.

### Stack snapshot

`GET get-pull-request-stack` returns the full tree and the selected PR's
merge path. The following example shows a two-PR tree inspected at #102.
All nested PR references are qualified. Use full Git object IDs on the wire.

```json
{
  "project": "team/app",
  "selected": "team/app#102",
  "state": "STACKED",
  "trunk": "main",
  "trunkHead": "1111111111111111111111111111111111111111",
  "mergePath": ["team/app#101", "team/app#102"],
  "remaining": [],
  "errors": [],
  "members": [
    {
      "reference": "team/app#101",
      "title": "Extract shared service",
      "sourceBranch": "core",
      "targetBranch": "main",
      "headCommitHash": "2222222222222222222222222222222222222222",
      "sourceOutdated": true,
      "mergeBlocker": null,
      "blockingAncestor": null
    },
    {
      "reference": "team/app#102",
      "title": "Expose service over HTTP",
      "sourceBranch": "api",
      "targetBranch": "core",
      "headCommitHash": "3333333333333333333333333333333333333333",
      "sourceOutdated": false,
      "mergeBlocker": "Waiting for approvals",
      "blockingAncestor": null
    }
  ]
}
```

- `STACKED` means multiple valid members. State `SINGLE` means one eligible
  open root with a one-element path. `INVALID` has an empty `members` list
  and omits `mergePath`, `remaining` and `trunkHead`. Each error contains
  `message`, an array of qualified PR `references`, and a parallel `branches`
  array of objects with `source` and `target`. The same error format appears
  in PR details and the planning GET.
- Operations requiring a stack snapshot return an explanatory error for
  closed, cross-project or unrooted PRs and when stacking is unavailable.
  A `SINGLE` rebase requires no snapshot. It still requires an open
  same-project PR and rejects invalid graphs. Ordinary `tod pr` operations
  remain usable.
- Member targets define tree edges.
- Show `[outdated]` when the member's `sourceOutdated` is true. This matches
  the PR page. A rebase step can also be pending because an ancestor will move.
- Show each member's `mergeBlocker` and `blockingAncestor` only in
  `--json` output. Use `tod pr get <ref>` for review and build details.

### Missing branches and pending PR updates

The PR detail, stack snapshot and rebase plan GETs report inconsistent
branch data with HTTP 409. The JSON identifies the affected PR and branch.

```json
{"code":"PENDING_PR_UPDATE","reference":"team/app#102","branch":"api"}
```

- If a required remote source or target branch is missing, OneDev returns
  `MISSING_BRANCH`. tod fails immediately, including during polling.
- If the source branch exists but the latest PR update has yet to record
  its current tip, OneDev returns `PENDING_PR_UPDATE`.
  tod repeats the same GET once per second
  for up to 10 seconds. Continue as soon as the read returns consistent
  data. If the deadline expires, exit nonzero, identify the pending PR
  and branch, and ask the caller to retry.

Use one deadline per read, even if multiple PRs are pending. Never act on
an inconsistent snapshot, retry a POST or replace a stale plan while polling.

### Server integration

`TodResource` and `PullRequestHelper` use `PullRequestStackGraph`,
`getStack` and `planMerge` for inspection. Both rebase endpoints call
`PullRequestService.planStackRebase`. After token validation, `rebaseStack`
executes the scheduled steps in order for all four scopes. Each step uses
the same source rebase as a single PR, commits independently and releases
its locks before the next step. The service returns structured outcomes
and the first editable conflict. Landing commits before automatic survivor
rebases begin.

OneDev enforces authentication, subscription, project access, branch
protection and AI work checks. It validates mutations using the acting
subject. A token grants no permissions.

### Machine-readable operation results

Use stable keys for scripts and agents. For `pr rebase --dry-run`
return `scope`, planned `steps` and `preflight`. Omit plan tokens from
rebase output. For each preflight, include `preflight` with a `status`
of `passed`, `blocked`, `ignored` or `skipped` and a `blockers` array.
Each blocker carries `reference`, `branch`, `localHead`, `sourceTip` and
`reason` (`ahead` or `unverified_divergence`). Retain the array when
ignored and explain a skipped check. A blocked preview exits zero.
When preflight blocks execution, return `project`, `selected`, `scope`,
`preflight` and `steps: []` with no simulated server result. Exit nonzero.
Preserve any earlier publication separately. Surface `STALE_REBASE_PLAN`
or `STALE_REBASE_SCOPE` and exit nonzero without retrying.

For `pr rebase`, use the [execution response](#rebase-execution-response)
fields `project`, `selected`, `scope` and `steps`. Keep the original
selection and scope across calls. Include `preflight` only when the command
checks a plan and `sync` when it attempts automatic sync. Keep file contents and
tokens out of stdout.

When paused, summarize the current conflict under `pendingResolution`. Include
`reference`, `status` (`CONFLICTS`), source and
target branches and heads, `commit`, `paths` and the next command.
For `UNSUPPORTED`, preserve the structured diagnostics and exit nonzero.
Use `ABORTED` only for successful local cancellation.

On continuation, report a successful publication under
`completedResolution` with its PR, `status` (`COMPLETED`) and `newHead`.
For `SINGLE`, report the resolved step as `updated` or `unchanged` using
the original step's `oldHead` and the returned `newHead`. For broader scopes,
report the latest execution's steps and any new conflict separately.
Keep `completedResolution` even if replanning, preflight, execution or
sync fails. A failed follow-up exits nonzero.

For `checkout` and `sync`, including automatic sync, return `project`,
`selected`, `scope`, `checkout` (actual final branch name or null for detached HEAD)
and `branches`. A detached review checkout has `checkout: null` and
`branches: []`. Otherwise include one entry per in-scope source branch. Omit
remote-tracking refs and all other branches. Each entry carries `branch`,
`oldHead`, `newHead`, `action` and an optional `reason`. Actions are `created`,
`tracked`, `unchanged`, `fast-forwarded`, `refreshed`, `rebased`, `ahead`, `skipped`,
`blocked` or `failed`. Missing tips are null. Report absent branches on
sync as `skipped`. Missing branches alone do not cause sync to fail.
Give the reason for each blocked, failed or skipped action. For `blocked`
and `ahead`, `newHead` equals `oldHead`. Report the actual `checkout` even
on a nonzero exit when other branches were blocked or failed.

## 8. Agent skills

Update only [using-tod](skills/using-tod/SKILL.md). Leave all other skills
unchanged. Add concise guidance for server-backed stacks to the skill's
description and body. Keep the skill self-contained. Rely on `tod` for
graph discovery and Git safety and on `--help` for syntax and examples.

A workspace assignment covers one issue or PR. Related PRs provide context.
Preparation and review end at handoff. Publish only what the user or
automated prompt authorized. A push or merge does not authorize a separate
rebase, sync or branch cleanup.

### Direct operations

- Inspect relationships with `tod pr stack`. Checkout, sync and rebase default
  to one PR. Widen scope only as requested. Explain when `--for-write` can
  switch the remote for a fork and when checkout leaves HEAD detached.
  Use `tod pr rebase --dry-run` for previews. Read partial results even on
  failure and report published changes, local blockers and the final checkout.
- Starting or continuing a rebase can publish immediately. Check the saved
  selection and scope before continuing. For preparation only, edit a matching
  paused operation and hand off the worktree, PR, scope, paths and continue
  and abort commands. Pushing local commits or using `--ignore-local-changes`
  requires explicit authorization.
- To publish a stack, push with Git and open PRs parent first.
  Target the parent's source branch with `--target-branch`.

## 9. Implementation and release checklist

1. The server API in section 7 is implemented. Build tod's HTTP fixtures
   against that contract. Start with stack reads, PR summaries and
   PR creation. Exercise a branching tree and a nested trunk before
   connecting commands that move refs.
2. Register `stack`, `checkout`, `sync` and `rebase` under `tod pr` in
   [pr_commands.go](pr_commands.go). Use PR references as specified in
   section 2. In the root `PersistentPreRunE`, after required flag and
   flag group validation and before `LoadConfig()`, return early for
   `pr rebase` when `cmd.Flags().GetBool("abort")` is true.
   Keep the normal checks for `--continue` and `--abort=false`.
3. Add the server calls using the existing
   [API client](api_client.go) and shared [CLI helpers](cli_common.go).
   Read `GET get-pull-request-rebase-plan`, submit its token to
   `POST rebase-pull-request` and handle the ordered step response.
   Implement `SINGLE` first. Share local commit
   preflight, override handling, conflict handling, worktree state and
   recovery across all scopes. Use the saved worktree
   operation for `--continue` and `--abort` as described in section 5.
   Document the preflight and override in `pr rebase --help`.
   Add conflict recovery guidance to `pr merge` based on whether the
   selected PR is ordinary or stacked.
   Send the three broader scopes to the same endpoints. Use the same
   planner for preview and execution. Read the whole-stack plan separately
   for `pr stack` indicators. Share source branch selection across
   checkout, sync and automatic sync after rebase. Share section 6's per-branch
   checks and partial results. Only checkout creates branches and switches.
   Keep [pr_commands.go](pr_commands.go)
   responsible for PR flags. Reuse the repository, trusted fetch and
   submodule helpers from [utils.go](utils.go).
4. Cover the acceptance scenarios below and verify Unix and Windows builds.
   Do not read, import or delete `tod-stack.json` files, locks or
   `refs/tod/stack/*` left by older versions.
5. Update [readme.md](readme.md), [cli.md](cli.md), [skills/README.md](skills/README.md),
   help text and examples to cover API-only commands, partial outcomes and
   server-backed stacks. Explain that `pr rebase` supports offline
   abort. Update only the `using-tod` skill as described in section 8.
   In the release notes, advise users with a paused local stack rebase
   to finish or abort it with their older version of tod before upgrading.
   Coordinate the CLI version, minimum server version and server's minimum
   tod version with the release containing these APIs.

### Acceptance scenarios

Use HTTP fixtures for command contracts, temporary Git repositories with
a bare remote and linked worktrees for local effects, and a compatible
OneDev installation for end-to-end checks. Exercise `using-tod` scenarios
with real example prompts and verify the resulting actions.

| Scenario | Expected result |
| --- | --- |
| Fresh clone, explicit qualified reference outside Git, inferred PR inside Git | Same tree, order and merge path. Detached HEAD requires a reference. |
| Two roots targeting `main`, a fork PR, and a nested trunk | Independent trees stay separate. Cross-project PRs remain ordinary. |
| A stack operation encounters a cycle, a duplicate source or insufficient permission, or requires stacking when unavailable | Precise server diagnostic. No speculative write or fallback to a different target. |
| A required remote source or target branch is missing on the initial read or disappears during polling | Fail immediately, name the PR and branch and make no further polling requests. |
| A push advances `api` before OneDev records the update for #102 | Poll the same GET once per second. Proceed on the first consistent response within 10 seconds. |
| One or more PR updates remain pending after 10 seconds | Stop polling, identify the pending PRs and branches, suggest retrying and exit nonzero. Never use the stale data or repeat a write. |
| Create a child of an ordinary open root | Both PRs appear in one stack. Requirement queries and creation agree on the parent and effective protection. |
| Push `core`, `api`, `web` and `cli` with Git and open the PRs as in section 4 | `pr stack` shows `api` and `cli` under `core` and `web` under `api`. |
| The parent closes after a requirement query but its source branch remains | Creation still targets the specified branch. OneDev determines stack membership from the current open PRs. |
| Conflict-free stack rebase without a separate preview | Read the scoped plan, preflight all scheduled sources and submit one POST with that token. Automatically sync the existing local branches listed for each scope in section 6, preserving the starting branch or detached HEAD. |
| `pr rebase 102` schedules `api` with unpublished commits ahead of its observed source tip | Report `ahead`, suggest pushing first and show the explicit override. Exit nonzero without prompting, pushing, submitting a rebase, changing refs or starting sync. After a push, retry with a fresh plan. |
| `pr rebase 102 --all` schedules #101, #102, #103 and #104 with local `web` ahead and `cli` diverged without proof | Report both blockers before any POST. Even the safe parent #101 remains unchanged. Include descendants scheduled solely because their parent will move. |
| Only #103 needs rebasing under `pr rebase 102 --subtree` and local `api` is ahead | Check only `web` before submission. After success, sync both sources, preserving `api` with an `ahead` warning. |
| Empty single-PR or stack plan with a local source ahead | No scheduled source blocks preflight. Validate the empty plan, publish nothing and report `ahead` during sync. Exit zero if sync otherwise succeeds. |
| Scheduled local source absent, equal, behind or a previous published head of the same PR | Allow execution. Ignore stale remote-tracking refs as proof. Do not create missing local branches during automatic sync. |
| `pr rebase 102 --all --dry-run` with local blockers | Return the scoped steps and all blockers under `preflight`. Exit zero without updating refs, posting, preparing conflicts or syncing. |
| Start `pr rebase` with `--ignore-local-changes` and local commits ahead | Warn about ignored blockers. Submit the validated plan using only published commits. Preserve local commits and apply normal sync and worktree safety checks. |
| Supply `--ignore-local-changes` with `--dry-run`, `--continue` or `--abort` | Reject before any request or local change. |
| A scheduled local source is created or advances with unpublished work during preflight | Recheck before submission and report the blocker. No rebase POST is sent without the override. |
| Missing or malformed token on `POST rebase-pull-request` | Return HTTP 400 before any update. |
| Source or target tip, target branch, membership or scheduled steps change after the planning GET, including an empty plan gaining work | Reject the stale token with HTTP 409 and `STALE_REBASE_PLAN` before any update, even with the local override. Never retry automatically. |
| Between planning and submission, a push advances an in-scope source and a second push restores its original tip. OneDev records both PR updates. | Reject the original token with HTTP 409 and `STALE_REBASE_PLAN` before moving any ref, even for an unscheduled member with unchanged planned steps. |
| Plan an empty `SINGLE` rebase for #102. Record a new update on `api` and another restoring its original tip. Both tips and the empty step list match the first GET. | The latest update ID changed. Reject the original POST token with HTTP 409 and `STALE_REBASE_PLAN`. Do not sync. A fresh token for the empty plan succeeds without moving server refs. |
| During `pr rebase 102 --all`, #101 succeeds. Before #102 runs, OneDev records two pushes that advance `api` and restore its planned tip. | Fail #102 without rewriting `api`. Keep #101's published update and skip scheduled descendants of #102. |
| Reuse a valid token for a different project, PR or scope | Reject before moving refs. A token never grants permission. |
| `pr rebase 102 --subtree` has an empty plan but local `web` is behind | Fast-forward the matching local `web` even though no server branch moved. Leave `main`, `core` and `cli` alone and do not create a missing `api`. |
| Successful rebase with a qualified reference outside a matching checkout | Report skipped local preflight, still read and submit a validated plan and return the server result without attempting local sync. |
| `pr rebase 102 --all --ignore-local-changes` succeeds but local `api` has unverified divergence | Preserve `api` and all published updates. Refresh safe existing `core`, `web` and `cli`. Leave local `main` untouched. Report the server success and partial sync separately and exit nonzero. |
| Preview a rebase, then change a member tip before execution | The preview performs no writes. Execution plans from the current tip and reports the actual steps. |
| Rebase #102 explicitly or from the checked-out `api` branch without a scope flag | Preview and execution use `SINGLE`. Only `api` can move. Omit #101, #103 and #104 even when outdated. |
| `pr rebase 102 --subtree` | Rebase `api` onto the observed `core` tip, then `web` onto the resulting `api` tip as needed. Omit #101 and #104. |
| Only #101 is behind `main` | At #102 the default and subtree plans are empty. `--parents` schedules #101 then #102. `--all` covers all four PRs. At #101 the default considers only #101 and `--subtree` covers the whole tree. |
| #102 is current and only #103 needs rebasing | The default and parent plans at #102 are empty. `--subtree` at #102 schedules only #103, as does selecting #103 directly. |
| #102 conflicts only with #101's merge preview | Suggest `tod pr rebase 102 --parents`. Preview and execution consider #101 then #102, using the updated `core` tip for #102 during execution. Never update #103 or #104. |
| Inspect #102 with `GET get-pull-request-stack` | Return all members, merge path and readiness without invoking the rebase planner. Omit `rebasePlan` and `rebasePlanToken`. |
| Run `pr stack 102` with and without `--json` | Inspect first, then request an `ENTIRE_STACK` plan for a valid tree. Show pending steps without exposing the token. Skip planning for an invalid graph and display its errors. |
| During `pr stack`, the project or selection differs, a returned step has no matching member, or its branch names or tips disagree with the snapshot | Report the change and request a refresh. Do not display mismatched rebase indicators. |
| Another developer rebases the only outdated PR between the two `pr stack` reads | Accept the empty plan when the project and selection match. Show no pending steps and return `steps: []` in `rebasePlan` with `--json`. |
| During `pr stack 102 --json`, #104 is retargeted to `main` after the snapshot. The plan for #102 has no steps. | Keep the original snapshot, including #104, and attach the empty plan. Make no third read. Repeat with a plan for #101 instead and report a selection mismatch even though the plan is empty. |
| An unscheduled sibling changes between reads while all returned steps still match | Display the matching steps without fetching another snapshot or requiring a fingerprint. |
| Run `pr checkout 102 --parents` or `pr sync 102 --parents` | Read the unscoped snapshot and select `core` and `api` locally. Never call a rebase planner. |
| Request all four scopes from `GET get-pull-request-rebase-plan` and `POST rebase-pull-request` at #102 | Both default to `SINGLE`, echo the effective scope and reject unknown scopes without writes. Planning requires no prior inspection and returns no tree. |
| After #102 lands, #103 stands alone and `web` is behind `main`. Run `pr rebase 103` with each scope from identical inputs. | Each scope plans and executes only #103 against `main`. Preserve the requested scope. Once `web` is current, all four plans are empty. |
| Inspect the outdated one-PR tree at #103 with `pr stack 103` and `pr stack 103 --json` | Both show a single PR needing rebase. JSON reports state `SINGLE` and an `ENTIRE_STACK` plan with one step for #103. |
| Open #105 from `docs` to `main` with no children. Advance `main` so rebasing `docs` conflicts. From identical inputs, preview and run `pr rebase 105` with each of `--parents`, `--subtree` and `--all`. | Each preview schedules exactly #105 against the new `main` tip. Execution pauses on #105. After editing, `--continue` sends `team/app#105` for both references and keeps the original scope, then replans that scope after publication. Leave the separate tree rooted at #101 untouched. |
| A broader stack rebase continues after a conflict | Submit answers to `POST resolve-pull-request-rebase-conflicts` with the original `reference` and `scope` plus `conflictingReference` on every continuation. Skip the client membership GET. After publication, get a fresh plan for the original selection and scope before preflight and execution. |
| A continuation omits or changes the selection or scope bound to a conflict token | Reject the answers without publishing, even if the conflicting PR also belongs to the supplied scope. |
| `pr rebase 102 --parents` pauses at #101 and #102 is retargeted directly to `main` before continuation | Return HTTP 409 with `STALE_REBASE_SCOPE` even if both tips of #101 are unchanged. Leave `core` untouched, preserve edits and saved state, and exit nonzero without retrying or syncing. |
| Retargeting #102 races with publication of the #101 resolution under `--parents` | Either publish while #101 is still on the merge path or reject with `STALE_REBASE_SCOPE` if the retarget takes effect first. |
| `pr rebase 102 --all` pauses on #104. The first `--continue` returns another conflict on #104. Retarget #102 to `main`, splitting the tree without changing `cli` or `core`, then continue again. | Recheck membership for the second submission. #104 is outside #102's tree. Return HTTP 409 with `STALE_REBASE_SCOPE` before publishing. Preserve prior published updates, saved answers and current edits. Do not replan, sync or retry. |
| Combine any two of `--subtree`, `--parents` and `--all` on `pr checkout`, `pr sync` or `pr rebase` | Reject before any request or local change, including with `pr rebase --dry-run`. |
| A planned PR leaves the selected subtree or merge path, or the immediate target advances during execution | Reject the stale membership or fail the affected step before rewriting that branch. Never widen the requested scope. |
| Rebase conflicts on #102 | Report #102 as `failed` with reason `CONFLICT`. Omit #103 by default. With `--subtree`, return #103 as `skipped` with `blockingParent` set to `team/app#102`. Each failed or skipped step returns its own planned `sourceTip` as `oldHead` and `null` as `newHead`. Prepare #102 in a safe worktree, exit nonzero and show `tod pr rebase --continue` and `tod pr rebase --abort`. Keep successful updates. |
| Start a rebase outside a checkout or with an unsafe worktree | On conflict, leave local files and resolution state untouched. Report the failed PR and the exact retry command with the original qualified selection and scope. |
| A conflict blocks `pr merge` for an ordinary open same-project PR | Suggest `tod pr rebase <pr>` under every landing strategy. Never publish a fix or retry automatically. |
| A conflict between `api` and `core` or a conflict on #101 blocks merging stacked #102 | Identify the conflicting PR and suggest `tod pr rebase 102 --parents` in both cases. Warn that `core` may be rewritten and show `tod pr rebase 102 --parents --dry-run`. Run neither command and do not retry the merge. |
| A conflict blocks merging #101 while #102 and #104 still target `core`. The merge path contains only #101 and the response gives no conflict classification. | Identify #101, `core` and `main`. Use its stacked membership to suggest `tod pr rebase 101 --parents` and its `--dry-run` preview. Do not include descendants, request another merge calculation or execute the suggestion. |
| Run `tod pr rebase 102` twice | Both runs use the planning GET and execution POST with `SINGLE`. A clean update returns one `updated` step with `oldHead` and `newHead`. Sync only existing local `api`. A repeat validates the empty plan and returns `steps: []`. |
| Omit `scope` on the planning GET and pass `SINGLE` on the execution POST, or vice versa | Accept the token for identical inputs. Both responses use the effective scope `SINGLE`. |
| `pr rebase` updates an ordinary open same-project PR with `SINGLE` | Use the shared planner and token, with the same local preflight. The CLI skips `GET get-pull-request-stack` during planning, execution, continuation and automatic sync. |
| Run `pr rebase` on an unrooted ordinary open same-project PR | Rebase the source onto its immediate target. Broader scopes require a rooted tree. |
| Run `pr rebase` on an ordinary open same-project PR while stacking is unavailable | Complete a `SINGLE` rebase and automatic sync. Operations requiring a stack snapshot report that stacking is unavailable. |
| With stacking unavailable, try `pr rebase` on a closed same-project PR and on an open PR from a fork. | Reject each `SINGLE` planning request with the eligibility reason. Return no plan or token. Make no stack lookup, execution POST or local change. |
| `pr rebase` selects a PR in an invalid graph with `SINGLE` | Return structured graph errors without a plan or token. If the graph becomes invalid before execution or during a pause, reject publication and preserve any resolution edits. |
| `pr rebase` encounters add/add and modify/delete conflicts in `SINGLE` | Return one `failed` step with reason `CONFLICT` and the editable `pendingResolution`. Prepare the files without a second inspection. Keep an empty file, preserve an executable and submit a deletion via `pr rebase --continue`. Send `scope=SINGLE` with the same PR in `reference` and `conflictingReference`. Publish and refresh only `api`. |
| Pause `pr rebase 102 --parents` and run `pr rebase --continue` or `pr rebase --abort` from another worktree | Leave the paused operation and its edits intact. Run recovery in the original worktree, without a PR argument or scope flag. |
| Two replayed commits conflict on the same path | Rebuild the second conflict from the server response. Resend both answers in order. Publish only on `COMPLETED`. |
| Local source gains unpublished commits while editing a conflict without the override | Submit answers on `--continue` without a local commit check. Preserve the local commits during sync or abort. |
| Start with `--ignore-local-changes`, pause and continue after restarting tod | Retain the original override for subsequent plans. Still refuse to overwrite unrelated edits. |
| `pr rebase 102 --parents` publishes a resolution for #101 and the new plan schedules #102 with unverified local divergence | Report #101 under `completedResolution` and the new blocker. Do not submit the new plan, resubmit #101 or sync. Restore the checkout and show the restart command. |
| `pr rebase 102` pauses and finishes through `--continue` | Retain `SINGLE` and publish and refresh only `api`. Never start a broader rebase. |
| Infer #102 from `api` with `pr rebase --subtree`, pause on #103 and run `pr rebase --continue` from detached HEAD | Resolve #103 and replan #102 with `SUBTREE`. Refresh only existing local `api` and `web` branches. Leave #101 and #104 alone. |
| `pr rebase 102 --parents` pauses on #101 | After `--continue`, replan #102 with `PARENTS` and resolve #102 if necessary. On success, refresh only existing local `core` and `api`. Aborting at #102 retains the published #101 update. |
| `pr rebase 102 --all` conflicts on both #102 and #104 | Return both failed steps and only #102's editable `pendingResolution`. Prepare #102 without a second inspection. After publication, replan #102 with `ENTIRE_STACK`, update #103 as needed and prepare #104 with fresh answers. A second `--continue` publishes #104 and replans the same scope to completion. |
| #104 succeeds independently while #102 conflicts under `--all` | The fresh plan skips an up-to-date #104. Report any later failure separately from the published fix. |
| Abort a paused `pr rebase` with no tod configuration or with OneDev unreachable | Restore the starting checkout, clear local state, report `ABORTED` and exit zero. Make no network requests, including `GET check-version`. |
| With a paused resolution and no tod configuration, run `pr rebase --continue --abort`. | Report the incompatible flags before loading configuration or contacting OneDev. Exit nonzero and preserve the checkout, index, edits and saved operation. Retrying with only `--abort` succeeds offline. |
| Run `pr rebase` with `--continue` or start it with `--abort=false` | Require the usual configuration and server version check. |
| Abort offline at #104 after publishing #102 | Restore the original checkout, clear local state and retain all published updates. |
| Continue without saved state or supply a PR, any scope flag, `--dry-run` or `--ignore-local-changes` with `--continue` or `--abort` | Reject the command before changing the checkout or publishing anything. |
| Start with a dirty checkout, an obstructing ignored file or an active resolution | Refuse to overwrite files or state. A linked worktree has its own resolution state. |
| Interrupt editing and restart tod | Continue online from saved decisions or abort offline to the original branch or detached HEAD. Preserve unrelated edits and published refs. |
| The target moves, the PR is retargeted or a submission response is lost | Preserve edits, check live inputs before retrying and never replay stale answers or claim an unconfirmed publication. |
| File/directory conflict, unsupported mode or historical merge failure | Show structured diagnostics, path sample and manual recovery guidance. No speculative publication or replacement of a directory. |
| Agent prepares a single-PR conflict fix for review | Hand off edits from a matching paused operation without `--continue`. Without a paused operation, obtain authorization before starting a command that can publish. |
| Agent encounters unpublished commits during an authorized rebase | Report the blockers and options. Never push or add the override without explicit authorization. |
| Run `pr checkout 102` or `pr sync 102` without a trunk or stack subscription | Use ordinary PR details and avoid the stack endpoint. Checkout creates the missing source branch. Sync leaves a missing branch absent. |
| Check out a closed PR after its source branch was deleted | Fetch the recorded PR head from the target, check it out detached and report an empty branch list. |
| Check out an open fork PR from the target project | Default checkout leaves the remote unchanged and detaches at the PR head. With `--for-write` verify access, switch the remote and check out the source branch. |
| Add a scope flag to checkout of a closed PR or fork PR | Report the stack eligibility error before changing any local branch, checkout or remote. |
| Run `pr checkout 102 --for-write --parents` | Check write permission once in the shared project before updating any branch. If denied, keep all refs and the checkout unchanged. If allowed, prepare `core` and `api` and switch to `api` when safe. |
| Run `pr checkout` and `pr sync` at #102 and #101 with each scope | Match section 6's branch sets, including when the rebase plan is empty. Checkout creates missing tracking branches and switches to the selection. Sync creates none and preserves the starting checkout. |
| `pr checkout 102` with local `api` ahead of its matching upstream `origin/api` and all other checks passing | Warn on stderr, report `ahead` with identical `oldHead` and `newHead`, switch to `api` with all local commits intact and exit zero. |
| Infer #102 from `api` with `pr sync --subtree` | Refresh existing `api` and `web` only. Ignore blockers on `main`, `core` and `cli`. |
| `pr sync 102 --all` or `pr checkout 102 --all` with unverified divergence on `api` and `cli` checked out elsewhere needing an update | Preserve `api` and `cli`, report both as blocked with reasons, refresh safe existing `core` and `web`, stay on the starting branch or detached HEAD and exit nonzero. |
| `pr checkout 102 --parents` with unverified divergence on `core` and no local `api` | Preserve `core` and its upstream, report it as blocked, create tracking branch `api` and switch to it. Report `checkout` as `api` and exit nonzero. |
| `pr checkout 102 --parents` with no local `main` | Create missing tracking branches for `core` and `api`, switch to `api` and leave `main` absent. Refresh `origin/main` and omit it from `branches`. |
| `pr sync 102 --parents` with divergent local `main` | Refresh safe existing `core` and `api`. Preserve `main` and its upstream, omit it from `branches` and succeed. |
| `pr checkout 102`, `pr sync 102` or automatic sync after rebasing #102 alone with divergent local `core` checked out elsewhere | Refresh `origin/core` and `origin/api`. Only `api` appears in `branches`. Leave local `core` and its worktree untouched. |
| `core` advances after a successful `SINGLE` rebase of #102 and before the automatic sync reads PR details. `api` stays unchanged. | Top-level `targetHeadCommitHash` reports the new `core` tip. The latest update retains the old tip. Verify `origin/core` against the new tip and sync only local `api`. |
| `core` advances between the PR detail read and the automatic sync fetch for #102 | Report the target tip mismatch and stop before moving local branches. Report the successful server rebase separately. |
| After an empty `SINGLE` rebase of #102, PR details report live `core` tip B and historical tip A. The fetch returns A for `origin/core` and the expected source tip for `origin/api`. Local `api` is behind. | Compare against top-level `targetHeadCommitHash` B. Report the successful empty rebase and failed sync separately, exit nonzero and leave local `api` and the checkout untouched even though the fetched target matches the historical tip. |
| Root rebase with `pr rebase 101` | Sync only existing local `core`. Refresh `origin/main` without creating or advancing local `main`. A divergent local `main` does not fail automatic sync. |
| An in-scope PR source is a configured trunk with a matching upstream | Fast-forward when behind. After a rewrite, refresh a divergent tip proven to be a previous head of the same open PR. Block unverified divergence and preserve ahead commits. |
| Wrong project remote or inconsistent snapshot during checkout or sync | Stop before creating, tracking or moving any local branch. Preserve the checkout. |
| Sync a clean previous PR head after a rewrite | Local branch follows OneDev. An unpublished divergent tip, blocked file or other worktree is preserved and identified. |
| Inspect #102 before merging | `pr get` lists #101 and #102 in `stack.mergePath` and #103 and #104 in `stack.remaining` alongside the existing `mergePlanToken`. |
| Merge #102 with local `web` and `cli` | Suggest `tod pr sync 103` and `tod pr sync 104` on stderr. Run neither command. Preserve local refs, checkout, server JSON on stdout and zero exit status. |
| Merge #102 with local `web` and only `origin/cli` | Suggest sync only for #103. With neither surviving source present locally, omit sync suggestions. Outside a matching checkout, omit both sync and cleanup suggestions. |
| Merge #102 and delete remote `core` and `api` with both local branches eligible | Suggest `git branch -d -- core` and `git branch -d -- api` on stderr alongside any survivor sync commands. Preserve local refs, upstreams, checkout, stdout and zero exit status. |
| A merged source still exists remotely, or the remote check fails despite a missing tracking ref | Omit cleanup for that source. Still suggest cleanup for other eligible branches. |
| A merged PR's source `release` is a configured trunk. Remote deletion is confirmed and the local branch passes all cleanup checks. | Suggest `git branch -d -- release` on stderr. Leave the local branch untouched. |
| A deleted remote source has no local branch, a missing or mismatched upstream, unpublished or unverifiable commits or a checkout in any worktree | Omit cleanup for that source. Never suggest force deletion. |
| Merge #102 successfully but fail to rebase #103 | `pr merge` warns on stderr about #103's branch, keeps any sync suggestion separate from rebase recovery, preserves the server JSON on stdout and exits zero without retrying. |
| Rebase the surviving #103 after that merge | `pr rebase 103` rebases `web` against `main` for the `SINGLE` survivor. Sync only existing local `web` on success. Never repeat the merge or touch #104. |
| Sync #103 after merging #102 | #103 and #104 are independent PRs targeting `main`. Syncing #103 refreshes only existing local `web`. Leave local `main` and `cli` untouched. |
| The head of ancestor #101 changes after OneDev issues a merge token for #102 | OneDev rejects the stale merge token. |
| Run from linked worktrees or a clone with old stack files | Results depend on OneDev and ordinary Git state. Legacy files and refs remain untouched. |
