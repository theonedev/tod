# Local branch stacks in tod

The local branch workflow follows `gh stack`. All commands operate solely on Git refs, objects, worktrees and stack metadata already in the clone. A stack is a tree of tracked branches. Its root has at least one child. Each other branch has one parent and may have any number of children. A branch belongs to at most one stack. Linked worktrees share stack metadata and rebase recovery state in Git’s common directory. Stack changes are serialized across the clone. While a rebase is paused, `list` and `view` remain available, and the rebase must be continued or aborted before another stack change.

## Commands

All commands below begin with `tod stack` and accept `--working-dir <directory>`. An optional positional branch argument defaults to the current branch. With a detached HEAD, `list` works, and `view` and `unstack` accept an explicit member.

| Command | Behavior |
| --- | --- |
| `init <branch> [branch...] [--base <branch>]` | Register a chain in order from the repository’s default branch or the branch named by `--base`. Check out the last branch if available here. |
| `add <branch> [--parent <branch>]` | Register a child and check it out if available here. The parent defaults to its recorded parent, or the current branch for a new relationship. |
| `list` | List stack roots in branch-name order. |
| `view [branch]` (alias `show`) | Show the tree containing the selected member. Sort siblings by name and mark the current branch with `*`. |
| `rebase [--upstack] [--downstack] [branch]` (alias `restack`) | Update the whole tree by default. Use `--upstack` for the selected branch and its descendants or `--downstack` for the path from the root to the selected branch. |
| `rebase --continue` | Resume the interrupted stack rebase with its original selection. |
| `rebase --abort` | Undo the interrupted stack rebase and restore the starting checkout. |
| `remove <branch>` | Remove a landed layer from the stack and reconnect its children to its parent. |
| `unstack [branch]` | Forget the entire stack containing the selected member. |

## Registration

When `--base` is omitted, `init` reads the local `refs/remotes/origin/HEAD` symbolic ref and uses the corresponding local branch. For example, `origin/main` selects the local `main` branch. If the ref is unavailable or the local branch is missing, `init` stops and asks for `--base <branch>`. This lookup works offline.

`init` and `add` require an existing local base or parent with a commit when creating relationships. They preserve existing branch tips and create new branches at their parent’s tip. A missing, already registered child must be restored before registration. Repeating a valid link preserves its parent and fork point. Assigning a different parent, joining two stacks or creating a cycle fails.

tod records the **fork point**, the last commit before the child’s own work. For a new branch this is its parent’s tip. For an existing branch, tod uses the parent’s tip when it is on the child’s first-parent path. Otherwise, it uses branch history, including the parent’s reflog when available, if that history identifies the boundary unambiguously.

If the boundary is uncertain, tod names the child and parent and asks the user to rebase the child onto its parent, keeping only the child’s own changes, then retry registration. For an already registered child, run `add <child>` after this manual rebase. Once the parent’s current tip is on the child’s first-parent path, tod can record it as the repaired fork point. For a child of a merged layer, use its active rebase destination for this repair and retain the recorded relationship. Otherwise, restore a missing parent before repairing the child.

Registration validates the whole request and any required checkout before creating branches. `init` and `add` can register an existing branch checked out in another linked worktree. If the final branch is checked out elsewhere, registration succeeds, reports that worktree’s path, and preserves both checkouts and their local edits. A failure preserves prior relationships and reports the checkout, any branches created and, when retryable, the command to retry with the original base or parent.

## Landed branches

Use the local commit graph to recognize a landed layer. If the child has commits beyond its recorded fork point and the destination contains the child’s tip, its work has landed. Record that tip and mark the layer `[merged]`. A new branch that still points to its fork point stays active. Evaluate ancestry before moving any branches in the run.

Squash and rebase merges can give the landed work different commit IDs. After verifying that `core` was squash-merged into the local `main`, run `tod stack remove core` and `tod stack rebase main`. The `remove` command treats the layer as landed, takes it out of the tree, reconnects its children to its parent, and preserves Git branches and checkouts. It records the child replay boundaries before changing the tree. If the branch was already deleted, use its recorded child fork points where they identify the replay boundaries unambiguously. If a boundary is uncertain, leave the tree intact and identify the child and destination for manual repair before retrying. The root is managed through `unstack`. Removing the last layer clears the stack registration.

Keep layers recognized as merged by ancestry visible in the tree until removed, even when their local Git branches are deleted. Rebase skips them. Each active child of a merged layer rebases onto its nearest active ancestor or the root. For example, if `api` and `cli` both depend on `core` and `core` lands on `main`, both children now rebase onto the local `main`. For each child, validate its replay boundary using the landed tip and its recorded fork point so only that child’s work is replayed. A later change to the landed branch does not change that boundary. If a boundary is uncertain, identify the affected child and its active destination before moving any branch.

## Rebase

Both scope flags include the named branch, which defaults to the current branch. With both flags, only that branch is selected. The root serves as the base for its children, so `--upstack` at the root updates the whole tree and `--downstack` at the root has nothing to rebase.

Before moving any branch, tod identifies the original replay ranges and records the starting checkout, selection, active destinations, branch tips and fork points needed to resume or undo the run. Only selected active branches and their rebase destinations must exist locally. A missing required branch or an ambiguous selected range blocks the run. If the selection starts below the root, use the current local tip of its first active branch’s destination, even if that destination itself needs rebasing.

Update each checked-out branch in the worktree that owns it, including its index and working files. Use the initiating worktree for branches without a checkout. Before moving any branch, check the worktrees needed for the run and record their paths and branch ownership. Each worktree used for an update must be clean, including staged, unstaged and untracked files, and free of other Git operations. If a required worktree is unavailable or its ownership changes unexpectedly, stop and identify the branch and worktree. Unrelated worktrees do not affect the run. Use the existing worktrees without automatically stashing edits, creating or removing worktrees, or switching another worktree to a different branch.

Process parents before children. For each active child, use its rebase destination as the parent in the following rules and apply the first matching rule.

1. If the parent contains the child tip, move the child to the parent tip.
2. If the parent tip lies on the child’s first-parent path from fork point through tip, inclusive, keep the child tip.
3. Otherwise, the fork point must lie on the child’s first-parent path. Replay the child with native Git using `git rebase --onto <updated-parent-tip> <fork-point> <child>`. Git selects and replays the commits in that range. By default it linearizes merged side branches and omits the merge commits themselves. Changes made only in a merge resolution may need to be reapplied.

Each completed child update establishes the parent tip used as its new fork point. Only selected children may move. Success restores the starting checkout. Repeating a successful rebase with unchanged tips leaves every branch in place.

## Status and recovery

`view` marks an outdated active branch or its active descendants with `[needs rebase]`, including when an ancestor still needs rebasing after an `--upstack` rebase. `[missing]` and `[parent missing]` identify an absent required branch or rebase destination. `[check ancestry]` identifies an uncertain replay range, and `[check ancestor]` directs attention to an ancestor.

- `init`, `add` and starting a new stack rebase require any active Git merge, rebase, cherry-pick or revert in the worktree to finish or abort first. Registration must preserve staged and unstaged edits. Starting a rebase requires a checked-out local branch with a commit, a clean index and clean tracked files.
- Every checkout and replay must preserve untracked and ignored files. A blocking path is reported before the operation.
- On a conflict, tod reports the branch, worktree path, conflicted files and both recovery commands. Resolve and stage the files in the reported worktree. Run `tod stack rebase --continue` from any linked worktree to continue the active Git rebase in its recorded worktree and process the remaining branches in parent-first order.
- Run `tod stack rebase --abort` from any linked worktree to abort the active Git rebase in its recorded worktree and restore every branch the run updated, including branches completed before the conflict. Restore their original tips and fork points, update affected checkouts in their owning worktrees, and return the initiating worktree to its starting branch.
- If a child moves before its progress can be recorded, tod stops before updating another branch. Recovery checks the saved state against the actual branch tips and stack relationships. If it cannot identify the run’s changes safely, it names the affected branch and preserves subsequent edits. Recovery state is retained until continuation or rollback finishes, including restoration of the starting checkout.
