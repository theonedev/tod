# Local branch stacks in tod

All commands operate solely on Git refs, objects, worktrees and stack metadata already in the clone. Each tracked branch has at most one recorded parent and may have any number of children. Linked worktrees share stack metadata, the base set and rebase recovery state in Git’s common directory. Stack changes are serialized across the clone. While a rebase is paused, `list`, `view` and `base list` remain available, and the rebase must be continued or aborted before another stack change.

## Base set and stack boundaries

The base set contains the local branches designated as stack boundaries. A stack has a configured base as its anchor and at least one layer. Each direct child of a configured base starts its own stack anchored at that base. Include the child and its descendants as layers, stopping each path after including the next configured base. A base can therefore be a terminal layer in an upstream stack and an anchor for downstream stacks. Every stack's parent chain must reach a configured base.

With only `main` in the base set, `main → core → api → web` is one stack. Running `tod stack base add api` splits it into `main → core → api` and `api → web`. If `api` also had a child `cli`, `api → cli` would be a third stack. Running `tod stack base remove api` unstacks `api → web` and `api → cli` by forgetting their layer relationships. The upstream stack is then `main → core → api`.

Removing a base unstacks every stack anchored there, stopping after detaching the next configured base on each path. A remaining base still anchors its own downstream stacks. Removing several bases in one command applies this rule using the original boundaries, regardless of argument order. Base removal edits stack metadata and keeps local branches, commits and worktree checkouts intact.

Adding a base requires a local branch with a commit. For example, `tod stack base add main release/2.x` configures two bases in one command.

## Commands

All commands below begin with `tod stack` and accept `--working-dir <directory>`. An optional positional branch argument defaults to the current branch. With a detached HEAD, `list` and `base list` work, and `view` and `unstack` accept an explicit branch.

| Command | Behavior |
| --- | --- |
| `base list` | List the configured bases in branch-name order. |
| `base add <branch> [branch...]` | Add one or more local branches to the base set and split stacks at the new boundaries. |
| `base remove <branch> [branch...]` | Remove one or more bases and unstack the stacks anchored there. |
| `add <branch> [--parent <branch>]` | Start a stack under a configured base or extend a stack under one of its other branches. Register the child and check it out if available here. The parent defaults to the child’s recorded parent, or the current branch for a new relationship. |
| `list` | Show every stack in the `view` format, with a blank line between trees. Sort by the first layer. |
| `view [branch]` (alias `show`) | Show the selected stack and its anchor. Sort siblings by name and mark the current branch with `*`. |
| `rebase [--upstack] [--downstack] [branch]` (alias `restack`) | Update the selected stack by default. Use `--upstack` for the selected branch and its descendants in that stack or `--downstack` for the path from the anchor to the selected branch. |
| `rebase --continue` | Resume the interrupted stack rebase with its original selection. |
| `rebase --abort` | Undo the interrupted stack rebase and restore the starting checkout. |
| `remove <branch>` | Remove a landed layer from its upstream stack and reconnect its children in that stack to its parent. |
| `unstack [branch]` | Forget the selected stack by removing the recorded parent links of its layers. |

### Selecting a stack

`view`, `rebase` and `unstack` select the stack where the named or current branch is a layer. For example, `tod stack view api` selects `main → core → api`, and `tod stack view web` selects `api → web`.

When the named or current branch has no recorded parent, a single stack anchored there is selected automatically. If it anchors several stacks, tod asks for a branch from one of them and lists the direct children that select them. If there is no stack there, tod reports the branch has no stack.

## Registration

Configure a base with `tod stack base add main`, then start a stack with `tod stack add core --parent main`. Extend it with `tod stack add api --parent core`. When the intended parent is the current branch, omit `--parent` for a new relationship.

When creating a relationship, `add` requires a local parent with a commit that is a configured base or already belongs to a stack. If the parent is outside both, tod asks the user to register it with `base add` to start a stack there. `add` uses an existing child’s tip or creates a new branch at its parent’s tip. A missing, already registered child must be restored before registration. Repeating a valid link preserves its parent and fork point. Assigning a different recorded parent, joining independent stacks or creating a cycle fails.

Older recorded relationships whose parent chain ends without a configured base are excluded from stack selection and listing. Registration and rebasing require a configured base for those relationships as well. Marking their root with `base add` makes them a stack again.

tod records the **fork point**, the last commit before the child’s own work. For a new branch this is its parent’s tip. For an existing branch, tod uses the parent’s tip when it is on the child’s first-parent path. Otherwise, it uses branch history, including the parent’s reflog when available, if that history identifies the boundary unambiguously.

If the boundary is uncertain, tod names the child and parent and asks the user to rebase the child onto its parent, keeping only the child’s own changes, then retry registration. For an already registered child, run `add <child>` after this manual rebase. Once the parent’s current tip is on the child’s first-parent path, tod can record it as the repaired fork point. For a child of a merged layer, use its active rebase destination for this repair and retain the recorded relationship. Otherwise, restore a missing parent before repairing the child.

Registration validates the request and any required checkout before creating the branch. `add` can register an existing branch checked out in another linked worktree. In that case, it reports the path of the worktree that owns the checkout. A failure preserves prior relationships and reports the checkout, any branch created and, when retryable, the command to retry with the original parent.

## Landed branches

Use the local commit graph to recognize a landed layer. If the child has commits beyond its recorded fork point and the destination contains the child’s tip, its work has landed. Record that tip and mark the layer `[merged]`. A new branch that still points to its fork point stays active. Evaluate ancestry before moving any branches in the run.

Squash and rebase merges can give the landed work different commit IDs. If `api` is stacked on `core` and `core` was squash-merged into the local `main`, run `tod stack remove core` and `tod stack rebase api`. The `remove` command treats the branch as landed in its upstream stack, removes its parent link, and reconnects its children in that stack to its parent. For a terminal layer that is also a base, this detaches the base from the upstream stack. The command records the affected child replay boundaries before changing the links. If the branch was already deleted, use its recorded child fork points where they identify the replay boundaries unambiguously. If a boundary is uncertain, identify the child and destination for manual repair before retrying. Removing the last layer clears the stack registration.

Keep layers recognized as merged by ancestry visible in the stack until removed, even when their local Git branches are deleted. Rebase skips them. Each active child of a merged layer rebases onto its nearest active ancestor in the stack or onto the anchor. For example, if `api` and `cli` both depend on `core` and `core` lands on `main`, both children now rebase onto the local `main`. For each child, validate its replay boundary using the landed tip and its recorded fork point so only that child’s work is replayed. A later change to the landed branch does not change that boundary. If a boundary is uncertain, identify the affected child and its active destination before moving any branch. When a branch marked merged in its upstream stack anchors a downstream stack, use its local tip as the destination for its downstream children.

## Rebase

Rebase works within the selected stack. For `main → core → api` and `api → web`, running `tod stack rebase` from `main` rebases `core` onto `main` and `api` onto `core`. Run `tod stack rebase web` to rebase `web` onto `api`.

Both scope flags include the named branch when it is a layer. With both flags, only that layer is selected. When selecting a stack by its anchor, `--upstack` updates the whole stack and `--downstack` has nothing to rebase.

Before moving any branch, tod identifies the original replay ranges and records the starting checkout, selection, active destinations, branch tips and fork points needed to resume or undo the run. Only selected active branches and their rebase destinations must exist locally. A missing required branch or an ambiguous selected range blocks the run. If the selection starts below the anchor, use the current local tip of its first active branch’s destination, even if that destination itself needs rebasing.

Update each checked-out branch in the worktree that owns it, including its index and working files. Use the initiating worktree for branches without a checkout. Before moving any branch, check the worktrees needed for the run and record their paths and branch ownership. Each worktree used for an update must be clean, including staged, unstaged and untracked files, and free of other Git operations. If a required worktree is unavailable or its ownership changes unexpectedly, stop and identify the branch and worktree. Unrelated worktrees do not affect the run. Use the existing worktrees without automatically stashing edits, creating or removing worktrees, or switching another worktree to a different branch.

Process parents before children. For each active child, use its rebase destination as the parent in the following rules and apply the first matching rule.

1. If the parent contains the child tip, move the child to the parent tip.
2. If the parent tip lies on the child’s first-parent path from fork point through tip, inclusive, keep the child tip.
3. Otherwise, the fork point must lie on the child’s first-parent path. Replay the child with native Git using `git rebase --onto <updated-parent-tip> <fork-point> <child>`. Git selects and replays the commits in that range. By default it linearizes merged side branches and omits the merge commits themselves. Changes made only in a merge resolution may need to be reapplied.

Each completed child update establishes the parent tip used as its new fork point. Only selected children may move. Success restores the starting checkout. Repeating a successful rebase with unchanged tips leaves every branch in place.

## Status and recovery

`view` computes status within the selected stack, using the current tip of its anchor. It marks an outdated active branch or its active descendants with `[needs rebase]`, including when an ancestor in that stack still needs rebasing after an `--upstack` rebase. `[missing]` and `[parent missing]` identify an absent required branch or rebase destination. `[check ancestry]` identifies an uncertain replay range, and `[check ancestor]` directs attention to an ancestor.

- `add` and starting a new stack rebase require any active Git merge, rebase, cherry-pick or revert in the worktree to finish or abort first. Registration must preserve staged and unstaged edits. Starting a rebase requires a checked-out local branch with a commit, a clean index and clean tracked files.
- Every checkout and replay must preserve untracked and ignored files. A blocking path is reported before the operation.
- On a conflict, tod reports the branch, worktree path, conflicted files and both recovery commands. Resolve and stage the files in the reported worktree. Run `tod stack rebase --continue` from any linked worktree to continue the active Git rebase in its recorded worktree and process the remaining branches in parent-first order.
- Run `tod stack rebase --abort` from any linked worktree to abort the active Git rebase in its recorded worktree and restore every branch the run updated, including branches completed before the conflict. Restore their original tips and fork points, update affected checkouts in their owning worktrees, and return the initiating worktree to its starting branch.
- If a child moves before its progress can be recorded, tod stops before updating another branch. Recovery checks the saved state against the actual branch tips and stack relationships. If it cannot identify the run’s changes safely, it names the affected branch and preserves subsequent edits. Recovery state is retained until continuation or rollback finishes, including restoration of the starting checkout.
