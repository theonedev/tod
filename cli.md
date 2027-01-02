# TOD CLI reference

Commands that need to talk to OneDev require a config file with
`server-url` and `access-token` set — `$XDG_CONFIG_HOME/tod/config` or
`~/.config/tod/config` (run `tod config set` to create one). Set the optional
`trust-certs-file` property to trust additional PEM certificates when
interacting with a OneDev server using a self-signed certificate or private
CA.

## Output formats

For scripts, use `--json` on any command that returns structured data.
The format stays the same in a terminal, a pipe or a redirected file.
Read results from stdout. Progress, live build logs, pagination hints,
warnings and diagnostics go to stderr.

| Default output | Commands | Effect of `--json` |
|---|---|---|
| JSON object or array | Entity `get` and `list`, comments, drafts, reviews, builds, reports, field and label lookups, and mutations returning identities | Same JSON and fields as the default |
| Human-readable summary | `pr stack`, `pr checkout`, `pr sync`, `pr rebase`, `issue checkout`, `build run`, `build check-spec` | One JSON object per invocation |
| Native value, text or bytes | References, branch names, timestamps, configuration, requirements, query descriptions, diffs, logs, schema YAML, downloads and artifacts | Unavailable |

Commands that produce no result, such as `issue unlink` and
`code-comment delete`, stay silent on success. Use their exit status.
For `build get-unit-test-report`, `--json` and `--artifact` are mutually
exclusive. Redirect artifact bytes directly to a file.

```bash
tod pr get 102 --json | jq .title
tod pr stack 102 --json | jq .mergePath
tod build run ci --branch main --json > build.json 2> build.log
```

Check the exit status and read any partial result even on failure.
A failure before a result is available can leave stdout empty.

## Mutation responses

Issue creation, edits, and state changes, and pull request creation, edits,
reviews, merges, and discards return `id`, `number`, `reference`, and
`link`. A successful merge can also return `rebaseErrors` for surviving PRs. Creating an issue/PR comment, code comment, reply, or work log returns
only `id` and `link`, since these records have no number or reference of their
own. Resolving or unresolving a code comment also returns its `id` and `link`.
Descriptions, comment text, and other entity fields are not echoed.

`tod build cancel` returns the build identity. `tod build run --json`
adds the final `status` to that identity. See [build output](#build-output).

Use the corresponding `get`, `get-comments`, or `get-code-comments` command
when you need full details.

## Comment authors

For an AI user, `tod issue get-comments`, `tod pr get-comments`,
`tod pr get-code-comments` and `tod code-comment get` include a boolean
`authorEntitledToAi` on each comment and each published reply. It reports
whether the author is entitled to interact with the calling AI at read time.
For issue mail posted by the system on behalf of an external sender, the
project's entitlement applies. OneDev omits the field for non-AI callers.

## List pagination

`tod issue list`, `tod pr list`, and `tod build list` return up to `--count`
results (25 by default, maximum 100), starting at `--offset` (0 by default).
When a page contains `--count` results, the command prints a hint to stderr:

```text
Showing 25 results; more may exist. Use --offset 25 to continue.
```

Repeat the same query with the suggested offset to fetch the next page. A full
page does not guarantee more results; continue until a page contains fewer
than `--count` results. Stdout remains the raw JSON array from the server.

## Project and repository context

Commands infer the current project from the working directory when available.
For commands supporting `--working-dir`, that flag selects the local directory
used for inference or file operations; it does not specify a server project.
Use `--project` where supported, or a qualified entity reference, to select a
project explicitly.

Issue, pull request, and build API commands can run outside a checkout:

- Use a qualified reference such as `myproject#123` or `PROJ-123` for an
  existing issue, pull request, or build. Bare numbers and `#123` require a
  current project.
- List commands use `--project`, the inferred current project, or all
  accessible projects when neither is available. When listing globally,
  references inside `--query` must also be qualified, for example
  `fixed in pull request "myproject#42"`.
- Creating an issue requires `--project` when no current project is available.
- Creating a pull request or querying its title/description or commit message
  requirements requires `--source-project` and `--source-branch` outside a
  checkout. The target defaults to the source project's upstream project for
  forks, or the source project otherwise.
- Running a build against a branch or tag accepts `--project` and requires it
  when no current project is available. `--project` cannot be combined with
  `--local`.

Use a qualified PR with `tod pr stack` or `tod pr rebase` outside a
checkout. Without a matching checkout, rebase skips local checks and sync.
Use a matching checkout to edit conflicts.

These commands always require a local repository:

| Command | Required repository context |
|---------|-----------------------------|
| `tod issue checkout <ref>` | The issue's project. |
| `tod pr checkout <ref>` | The PR's source or target project. For a fork, `--for-write` can switch the remote to the source project. |
| `tod pr checkout` with a scope flag, `tod pr sync` | A remote for the selected project on the configured server. |
| `tod pr rebase --continue` | The same worktree and server as the paused operation. |
| `tod pr rebase --abort` | The same worktree. No configuration or network required. |
| `tod issue current-reference` | A Git branch whose name identifies the issue number. |
| `tod pr current-reference` | The current OneDev project and Git branch. |
| `tod project current`, `tod remote` | A Git remote from which the OneDev project can be inferred. |
| `tod build run --local` | The local OneDev repository and changes to submit. |
| `tod build check-spec` | The OneDev repository containing `.onedev-buildspec.yml`. |
| `tod get-commit-message-requirement` | The current OneDev project, even when `--branch` is supplied. |

`tod issue create-branch` only creates or finds the server branch, so it can
run outside a checkout or target another project with a qualified reference.
`tod issue checkout` also creates the server branch when needed. Add
`--for-write` to check project write permission before checkout.

Both commands accept `--from <revision>` to start a new issue branch at a
branch, tag, or commit on the server. If omitted, OneDev uses the issue's
commit or build when available, then the project's default branch. If the
issue branch already exists, OneDev reuses it and ignores `--from`.

The CLI expands short entity references before sending a request. For
example, in a checkout of `team/app`, both `tod issue get 42` and
`tod issue get '#42'` send `team/app#42`. The API returns qualified
references such as `APP-42` when the project has a key or `team/app#42`
otherwise. These references can be reused outside the checkout.

### Command syntax

Use `tod build run` and `tod pr checkout`. The former top-level `tod run` and
`tod checkout` aliases have been removed.

Top-level groups:

- [`tod issue`](#tod-issue)
- [`tod pr`](#tod-pr)
  - [Stacked pull requests](#stacked-pull-requests)
- [`tod code-comment`](#tod-code-comment)
- [`tod build`](#tod-build)
- [`tod project`](#tod-project)
- [`tod config`](#tod-config)
- [misc: `get-login-name`, `get-unix-timestamp`, `remote`, `get-valid-labels`, `get-commit-message-requirement`, `download`, `version`](#miscellaneous)

Commands that take a `<ref>`/`<source ref>`/`<target ref>` argument accept
`<n>`, `#<n>`, `<project>#<n>`, or `<project-key>-<n>` (e.g. `123`, `#123`,
`myproject#123`, `PROJ-123`). The subcommand (`issue`, `pr`, or `build`)
determines the entity type.

### Markdown input

Use the matching file-input flag with a path to read Markdown from a file, or
with `-` to read stdin (for example, `--description-file -`):

| Content | Inline input | File/stdin flag | Commands |
|---------|--------------|-----------------|----------|
| Description | `--description` | `--description-file` | `issue create`, `issue edit`, `pr create`, `pr edit` |
| Comment | `--comment` | `--comment-file` | `issue change-state`, `issue log-work`, `pr discard` |
| PR comment | `--comment` | `--comment-file` | `pr approve`, `pr request-changes`, `pr publish-drafts` |
| Comment or reply | `<content>` argument | `--file` | `issue add-comment`, `issue edit-comment`, `pr add-comment`, `pr edit-comment`, `pr add-code-comment`, `code-comment add-reply` |

The commands with named inline flags no longer accept the old `--file` flag.

For `pr add-code-comment`, `--on-file <path>` selects the source file.
Use `--update-number <n>` to anchor the comment to the head of a specific
update from `tod pr get`. The path and line numbers refer to that revision.
Omit the flag to use the latest update.

File/stdin input replaces the inline `<content>` argument or the corresponding
`--description` or `--comment` flag. Supplying both is an error even if the
inline value is empty. Commands that add a comment or reply accept attachments
alone or nonblank content from either source. Descriptions and comments on
other operations remain optional. An inline `-` is literal text. The CLI
reads stdin only when you pass `-` to the matching file-input flag.

Content is sent unchanged, including line endings, indentation, and trailing
newlines. Relative input file paths are resolved from the process's current
directory, independently of `--working-dir`.

```bash
tod issue create 'Support Markdown files' --description-file description.md
tod issue edit TOD-17 --description-file - < description.md
tod pr create 'Support Markdown files' --description-file description.md
tod pr edit 42 --description-file description.md
tod issue add-comment TOD-17 --file report.md
tod pr add-comment 42 --file - < report.md
tod issue change-state TOD-17 Closed --comment-file resolution.md
tod issue log-work TOD-17 2 --comment-file work-log.md
tod pr approve 42 3 --comment-file comment.md
tod pr request-changes 42 3 --comment-file comment.md
tod pr discard 42 --comment-file reason.md
tod pr add-code-comment 42 --on-file src/main.go --from-line 10 --file review.md
tod code-comment add-reply 123 --file - <<'MARKDOWN'
The example still expands `$HOME` and `$(command)`.

Please preserve this text literally.
MARKDOWN
```

### Attachments

Use repeatable `--attach <path>` with issue and PR creation, description edits,
general comment creation and edits, PR code comments and replies (including
drafts), and PR comments submitted with reviews or drafts.
The path is relative to the current directory or absolute, just like `--file`.

```bash
tod issue create 'Login fails' --description 'See ![Login form](attachment:screenshot.png).' --attach screenshot.png
tod pr add-code-comment 42 --on-file app.go --from-line 12 --file review.md --attach trace.log
tod issue edit-comment 17 --attach 'console output.txt'
tod code-comment add-reply 123 --file reply.md --attach screenshot.png
tod pr request-changes 42 3 --comment-file comment.md --attach test-results.txt
```

Use the exact flag path in a Markdown destination. For spaces, use angle brackets,
such as `[Log](<attachment:console output.txt>)`. A file can appear several times.
Files with no matching destination are appended in flag order. JPEG, GIF and PNG
files are embedded by default. On edits, passing only attachments appends them
to the existing description or comment. To choose their placement, supply the
replacement Markdown.

## `tod issue`

| Command | Description |
|---------|-------------|
| `tod issue list` | Query issues. Flags: `--project`, `--query`, `--offset`, `--count`. |
| `tod issue get <ref>` | Detail information of a issue except comments. |
| `tod issue get-comments <ref>` | List comments on an issue. |
| `tod issue create <title>` | Create a new issue. Flags: `--description` or `--description-file` (use `-` for stdin), `--project`, `--field key=value` (repeatable), `--iteration` (repeatable), `--own-estimated-time`, `--confidential`. |
| `tod issue edit <ref>` | Edit an existing issue. Flags: `--title`, `--description` or `--description-file` (use `-` for stdin), `--field key=value` (repeatable), `--iteration` (repeatable), `--own-estimated-time`, `--confidential`. |
| `tod issue change-state <ref> <state>` | Change state. Flags: `--comment` (Markdown) or `--comment-file` (use `-` for stdin), `--field key=value` (repeatable). |
| `tod issue link <source ref> <link-name> <target ref>` | Add `<target ref>` as `<link-name>` of `<source ref>` (run `tod issue get-valid-links` for valid link names). |
| `tod issue unlink <source ref> <link-name> <target ref>` | Remove `<target ref>` as `<link-name>` of `<source ref>` (run `tod issue get-valid-links` for valid link names). Fails if the link does not exist. |
| `tod issue add-comment <ref> [content]` | Add a Markdown comment inline or with `--file` (use `-` for stdin). |
| `tod issue edit-comment <comment-id> [content]` | Edit a comment by ID from `tod issue get-comments`. Accepts inline Markdown, `--file`, and repeatable `--attach`. |
| `tod issue log-work <ref> <hours>` | Record time spent (`<hours>` must be a positive integer). Flags: `--comment` (Markdown) or `--comment-file` (use `-` for stdin). |
| `tod issue create-branch <ref> [--from <revision>]` | Create or find the issue branch on the server and print its name. `--from` applies only when creating the branch. |
| `tod issue checkout <ref> [--from <revision>] [--for-write] [--json]` | Check out the issue branch, set up tracking and update retrieved submodules. `--from` applies only when creating the branch. JSON includes `project`, `reference` and the server `branch`. If the local checkout fails after ensuring the branch, the result also includes `error`. |
| `tod issue current-reference` | Print the issue number inferred from the current branch (matched against `[<prefix>/]issue-<n>[-<suffix>]`). Fails if no issue number can be inferred. |
| `tod issue get-query-description` | Print the OneDev issue query DSL description (syntax reference for `--query` of `issue list`). |
| `tod issue get-valid-fields` | Print valid issue fields and allowed values. Uses `--project` or the current project to mark fields required for `issue create` with `requiredOnCreate: true`. Outside a checkout, omit `--project` for all server fields. |
| `tod issue get-valid-links` | Print valid issue link names (use as the `<link-name>` argument to `issue link` or `issue unlink`). |

When `create`, `edit`, or `change-state` rejects a choice supplied with `--field`,
the server error includes the field name, invalid value, and valid choices. For
example, `--field Type=Taks` might report
`Invalid choice value "Taks" for "Type"; valid values: Bug, Task, Improvement`.
For fields that accept multiple values, the error lists the invalid entries and
the valid choices.

## `tod pr`

`tod pr get <ref>` lists `updates` from oldest to newest. Each entry contains
a one-based `number`, `date`, `headCommitHash` and `targetHeadCommitHash`. In `reviews`,
`updateNumber` identifies the reviewer's last reviewed update. It remains available
when another review is pending and is omitted if the reviewer has no recorded
update.

Use `tod pr get-diff <ref>` for a unified diff from the PR comparison base
to the latest update. The range excludes `--since-update` (default `0`, the
base) and includes `--until-update` (default latest). For example,
`tod pr get-diff 42 --since-update 2 --until-update 4` shows updates 3 and 4.

For a review, save `updates[-1].number` and `headCommitHash` from the same
`tod pr get <ref>` response. Run
`tod pr get-diff <ref> --for-code-review --until-update <saved-number>` to
review the full diff through that update. The server applies the project's
inherited AI review exclusions and skips renames if either path is excluded.
Use the saved update number when submitting the decision.

For open PRs, save `mergePlanToken` from the same `tod pr get` response.
Pass it immediately after the PR reference in `tod pr merge <ref> <merge-plan-token>`.
OneDev checks the ordered PRs, source heads, target branch names and merge
strategies under lock, including earlier layers of a stack. If the plan
changed, review it again before merging.

For open PRs, top-level `targetHeadCommitHash` is the current immediate
target tip. Each update preserves its historical target. For a stacked PR,
`stack.mergePath` lists the PRs that will land, parent first, and
`stack.remaining` lists potential survivors. Check `stack.blockingAncestor`
and `stack.errors` before acting. Review the selected PR's own diff.
OneDev checks each ancestor's merge requirements.

When a conflict blocks merging a stack, preview
`tod pr rebase <ref> --parents --dry-run`. The corresponding rebase
can rewrite ancestor branches. Use `tod pr rebase <ref>` for an ordinary PR.
After changes, review again with a fresh merge plan and token.

A successful merge can still report survivor rebase failures. Check
`rebaseErrors` and stderr. For a conflicting survivor, use
`tod pr rebase <surviving-pr>` against its new target. Never retry the
merge to repair survivors. In a matching checkout tod may suggest separate
sync and local branch deletion commands. It runs neither command.

### Draft feedback

Use `--draft` to save private code comments and replies on OneDev. Without
it, feedback is published immediately unless the parent comment is a draft.
The following example publishes one finding and one reply with a review
of update 3. Replace `17` and `29` with the `id` returned by each creation
command. The reply ID differs from the parent thread ID (`12` here).

```bash
tod pr add-code-comment 42 --draft --update-number 3 --on-file app.go --from-line 12 --file finding.md
tod code-comment add-reply 12 --draft --file reply.md
tod pr get-drafts 42
tod pr publish-drafts 42 --comment-id 17 --reply-id 29 --action REQUEST_CHANGES --update-number 3 --comment-file comment.md
```

`tod pr publish-drafts 42` publishes **all your drafts on PR 42** without
a review decision. To select drafts, repeat `--comment-id` and `--reply-id`.
When publishing a reply to a draft comment, include the parent too.
If a selected ID is missing or there are no drafts, nothing is published.
For a review decision, pass `--action` and `--update-number` together.
The reviewed update must still be the latest.
Use `--comment` or `--comment-file` to post a PR comment in the same activity.

### Commands

| Command | Description |
|---------|-------------|
| `tod pr list` | Query pull requests. Flags: `--project`, `--query`, `--offset`, `--count`. |
| `tod pr get <ref>` | Pull request details, including updates, reviews, the comparison base and head. Fetch comments separately. |
| `tod pr get-diff <ref> [--since-update <n>] [--until-update <n>] [--for-code-review]` | Print a unified diff. Use `--for-code-review` to omit excluded files. |
| `tod pr get-comments <ref>` | List general comments on a pull request. |
| `tod pr get-code-comments <ref>` | List published code comments and replies. Each comment's `filePath` and one-based, inclusive range from `fromLineNumber` to `toLineNumber` refer to its original `commitHash`, which may differ from the PR head. |
| `tod pr get-drafts <ref>` | List your draft code comments and replies in publication order, including `commentId`, `replyId` for replies, original location and content. |
| `tod pr publish-drafts <ref>` | Publish drafts together. Select with repeatable `--comment-id` and `--reply-id` or omit both for all your drafts. To review, pass `--action APPROVE` or `--action REQUEST_CHANGES` with `--update-number <n>`. Include a PR comment with `--comment` or `--comment-file` and repeatable `--attach`. |
| `tod pr get-builds <ref>` | List builds of a pull request. |
| `tod pr create <title>` | Use `--wip` to block merging until the PR is ready for review. Other flags include `--source-branch` (defaults to current git branch), `--target-branch`, `--description` or `--description-file` (use `-` for stdin), `--source-project`, `--target-project`, `--assignee`, `--reviewer`, `--label`, `--merge-strategy`. |
| `tod pr get-title-and-description-requirement` | Get pull request title and description requirement. Flags include `--source-branch` (defaults to current git branch), `--target-branch`, `--source-project`, `--target-project`. |
| `tod pr get-commit-message-requirement` | Get pull request commit message requirement. Flags include `--source-branch` (defaults to current git branch), `--target-branch`, `--source-project`, `--target-project`. |
| `tod pr edit <ref>` | Use `--wip` to mark the PR as work in progress or `--wip=false` to mark it ready for review. Other flags include `--title`, `--description` or `--description-file` (use `-` for stdin), `--assignee`, `--add-reviewer`, `--remove-reviewer`, `--label`, `--merge-strategy`, `--auto-merge`, `--auto-merge-commit-message`. |
| `tod pr approve <ref> <update-number>` | Approve the reviewed update using the saved `updates[-1].number`. Include a PR comment with `--comment` or `--comment-file` (use `-` for stdin). |
| `tod pr request-changes <ref> <update-number>` | Request changes using the saved `updates[-1].number`. Also accepts `tod pr request-for-changes <ref> <update-number>`. Include a PR comment with `--comment` or `--comment-file` (use `-` for stdin). |
| `tod pr stack [ref] [--json]` | Show the [published tree](#stacked-pull-requests), selected PR, merge order, survivors, and pending whole-stack rebase steps. |
| `tod pr rebase [ref] [--json]` | Rebase published sources on OneDev. Preview with `--dry-run`. See [rebase and recovery](#rebase-and-recovery) for scope, `--ignore-local-changes`, `--continue` and offline `--abort`. |
| `tod pr merge <ref> <merge-plan-token>` | Merge the reviewed plan. Optionally supply `--commit-message <message>`. |
| `tod pr discard <ref>` | Discard (close without merging) a pull request. Flags: `--comment` (Markdown) or `--comment-file` (use `-` for stdin). |
| `tod pr add-comment <ref> [content]` | Add a Markdown comment inline or with `--file` (use `-` for stdin). |
| `tod pr edit-comment <comment-id> [content]` | Edit a comment by ID from `tod pr get-comments`. Accepts inline Markdown, `--file`, and repeatable `--attach`. |
| `tod pr add-code-comment <ref> [content]` | Comment on any text file, including unchanged files. Use `--update-number <n>` to select a PR update (1-based, defaults to latest). Specify `--on-file` and `--from-line` (required, 1-based), `--to-line` (defaults to `--from-line`), `--file` (Markdown input, `-` for stdin), and `--draft` to save privately. |
| `tod pr checkout <ref> [--for-write] [--json]` | Check out a PR and update already retrieved submodules. Optionally prepare [related branches](#checkout-and-sync). |
| `tod pr sync [ref] [--rebase-local] [--json]` | Refresh [existing local source branches](#checkout-and-sync). Optionally replay local commits after divergence. |
| `tod pr current-reference` | Print the number of the single open pull request whose source branch is the current git branch. Fails if zero or multiple pull requests match. |
| `tod pr get-query-description` | Print the OneDev pull request query DSL description (syntax reference for `--query` of `pr list`). |

### Stacked pull requests

OneDev groups open same-project PRs by immediate targets up to a configured
trunk. Two roots that only share a trunk belong to separate trees. A single
eligible root is a valid tree. A closed PR has no live tree, so select an
open survivor after landing.

```bash
git push -u origin core api web cli
tod pr create "Extract shared service" --source-branch core
tod pr create "Expose HTTP API" --source-branch api --target-branch core
tod pr create "Add settings page" --source-branch web --target-branch api
tod pr create "Add client" --source-branch cli --target-branch core
tod pr stack team/app#102 --json
```

Target the parent's source branch with `--target-branch`. OneDev discovers
the stack from open PRs in the same project. Use the same branch flags for
`pr get-commit-message-requirement` and `pr get-title-and-description-requirement`.
In a fork, pass `--target-project` with the fork's path for every PR in the
stack. Replace `team/app#102` with the reference returned for the API PR.

The tree marks the selected PR with `*` and sources behind their immediate
targets with `[outdated]`. Pending rebase steps can include up-to-date
descendants whose targets would move. Use `--json` to see merge blockers and
`tod pr get <ref>` for reviews and builds. An invalid graph shows its errors.

`tod pr stack`, `tod pr sync` and `tod pr rebase` can infer the PR from a
branch with exactly one matching open same-project PR. Checkout requires
an explicit PR. Use `--working-dir` to choose another checkout.

Checkout, sync and rebase accept at most one scope flag. In this example,
the selected PR is #102. Only inspection and expanded scopes need stack
support and a tree rooted at a configured trunk.

| Flag | Scope | Sources |
| --- | --- | --- |
| none | Selected PR | api |
| `--subtree` | Selection and descendants | api, web |
| `--parents` | Merge path through the selection | core, api |
| `--all` | Whole tree | core, api, web, cli |

### Checkout and sync

```bash
tod pr checkout 102 --for-write
tod pr checkout 102 --parents --for-write
tod pr sync 102 --subtree
tod pr sync 102 --rebase-local
```

`tod pr checkout` creates missing tracking branches and switches to the
selected source if safe. `tod pr sync` refreshes existing branches and
keeps your current checkout. Sync requires an open same-project PR.

Without a scope flag, checkout also accepts closed PRs and PRs from forks.
A closed PR or a fork PR viewed from its target project opens at the recorded
head in detached HEAD mode. From the source project, an open fork PR uses
its source branch. `--for-write` checks write access to the source project
and uses the source branch, switching the remote to that project if needed.

For an open same-project PR, checkout and sync fetch and verify source
and target tracking refs. Only in-scope **source** branches can move locally.
With a scope flag, checkout requires a valid stack and keeps the remote
unchanged. `--for-write` checks the shared project once before any updates.
Matching upstreams allow fast-forwards and refreshes of a rewritten head
proven to have been published on the same PR. Ahead commits are preserved
with a warning. A different upstream, unverified divergence, another worktree
or unsafe checkout can block individual branches. Safe branches still proceed.

If the PR was rewritten while you had unpublished commits, use
`tod pr sync --rebase-local`. For each divergent source in scope, tod finds
the nearest previous head of that PR in the local history and replays
only the commits after it onto the verified source tip. For example, if
`C` was published and your branch ends in `C-D-E`, only `D` and `E` are
replayed. Success reports `rebased`. A missing published base or a merge
in the local commits blocks that branch. This never pushes or stashes.

Commit or stash changes before rebasing the current branch. Other branches
use temporary Git worktrees. If Git pauses, tod exits nonzero and reports
the worktree. There, resolve conflicts, stage the files and run
`git rebase --continue`, or run `git rebase --abort` to restore the branch.
For a temporary worktree, run the reported `git worktree remove` command
from your original checkout afterwards.

### Rebase and recovery

```bash
tod pr rebase 102 --subtree --dry-run
tod pr rebase 102 --subtree
# If paused, edit the reported paths, then submit the resolution.
tod pr rebase --continue
# To cancel while paused instead, use tod pr rebase --abort.
```

By default, `tod pr rebase 102` updates only `api` against `core`.
Rebase requires an open same-project PR. OneDev plans each invocation
afresh and can publish immediately. In a matching checkout, tod checks all
scheduled local sources before submission.
A blocked preview succeeds and lists the blockers. For execution, push
intended commits first or inspect and reconcile divergent histories.
`--ignore-local-changes` uses only published commits and keeps local safety
checks for resolution and sync. It cannot be combined with `--dry-run`.

On conflict, tod can detach at the actual target in a clean matching
worktree and prepare Git index stages and working files. Edit only the
listed paths. Keep or delete a file to resolve a missing side. No local
commit or staging is required. In the same worktree, run
`tod pr rebase --continue` to submit the resolution or
`tod pr rebase --abort` to restore the checkout offline. The saved operation
retains the original PR and scope. Submitting a resolution skips the local
commit check and can publish immediately. Broader scopes replan after each
publication and check scheduled local sources again. If inputs
changed, save useful edits, abort and restart. Without saved state, rerun
the reported start command in a safe checkout.

### Output

`tod pr stack`, `tod pr checkout`, `tod pr sync` and `tod pr rebase` print
human-readable results by default. Add `--json` for one JSON object on stdout,
including with `--dry-run`, `--continue` or offline `--abort`. Pass the flag
on each invocation that needs JSON. Warnings and errors go to stderr.

```bash
tod pr rebase 102 --parents --dry-run --json
tod pr rebase 102 --json
tod pr sync 102 --json
```

Read the result even on a nonzero exit. A pause or partial execution
preserves completed work. In JSON, inspect `preflight.blockers`, `steps`,
`pendingResolution` and `completedResolution`. Only full rebase success triggers
automatic `sync` in a matching checkout, including on an empty plan. Check
`branches` and `checkout` in each local result. Local failure leaves published
updates intact. Abort discards only the current resolution edits.

## `tod code-comment`

Resolving or reopening a thread changes its status only. Use `add-reply` for
messages and attachments.

Use the numeric thread ID from a standalone code comment task or the `id`
returned by `tod pr get-code-comments <pr-reference>`. These commands work
without a checkout. Reply IDs identify individual messages within a thread.

Deletion applies to both published messages and drafts and prints nothing
on success. For a published reply, use its `id` in the thread's `replies`.
For drafts, use `tod pr get-drafts <pr-reference>`. On a draft reply,
`replyId` identifies the reply and `commentId` identifies the entire thread.

Pass multiple IDs as separate arguments, for example
`tod code-comment delete 12 15` or `tod code-comment delete-reply 31 42`.
Both commands validate all IDs first, then delete each distinct ID in order.
If a request fails, the command stops and reports how many deletions succeeded.
Earlier deletions remain in effect.

| Command | Description |
|---------|-------------|
| `tod code-comment get <comment-id>` | Read a published thread, including project, link, content, author, resolution status and published replies with IDs. As in `tod pr get-code-comments`, the file path and line range refer to the original `commitHash`. |
| `tod code-comment add-reply <comment-id> [content]` | Add a Markdown reply inline or with `--file` (use `-` for stdin). Use `--draft` for a private PR reply. Standalone threads require immediate replies. |
| `tod code-comment delete <comment-id> [comment-id...]` | Delete the specified threads, including all replies. |
| `tod code-comment delete-reply <reply-id> [reply-id...]` | Delete only the specified replies, leaving their parent comments intact. |
| `tod code-comment resolve <comment-id>` | Mark a code comment as resolved. |
| `tod code-comment unresolve <comment-id>` | Mark a code comment as unresolved. |

## `tod build`

| Command | Description |
|---------|-------------|
| `tod build list` | Query builds. Flags: `--project`, `--query`, `--offset`, `--count`. |
| `tod build get <ref>` | Detail information of a build. |
| `tod build get-log <ref>` | Build log. |
| `tod build get-code-problems <ref> <report-name> <severity-level>` | Found code problems for a build with or higher than the specified severity. Severity level must be one of `CRITICAL`, `HIGH`, `MEDIUM`, or `LOW`. |
| `tod build get-unit-test-report <ref> <report-name>` | Unit test report JSON. Use `--artifact <path>` alone to write the exact artifact bytes to stdout. |
| `tod build get-changes-since-success <ref>` | Patch between the build's commit and the previous successful similar build. |
| `tod build run <job-name> [--json]` | Run a job with exactly one of `--branch`, `--tag` or `--local`. Use `--project` for a branch or tag and `-p key=value` for parameters. Streams the log to stderr. |
| `tod build cancel <ref>` | Request cancellation of an unfinished build. Requires permission to run its job. If the build has already finished, the command succeeds and returns its identity. |
| `tod build get-spec-schema` | Print the build spec YAML definition. |
| `tod build check-spec [--json]` | Validate and upgrade `.onedev-buildspec.yml` in the working directory. |
| `tod build get-query-description` | Print the OneDev build query DSL description (syntax reference for `--query` of `build list`). |

### Build output

`tod build run` waits for completion in either format. With `--json`,
stdout contains `id`, `number`, `reference`, `link` and `status`.
Check `status` for `SUCCESSFUL`, `FAILED`, `CANCELLED` or `TIMED_OUT`.
A completed build can have a failing status even when the CLI exits zero.
If streaming fails after submission, the CLI exits nonzero and returns the
build identity, an `error` and the last known `status` if available.

`tod build check-spec --json` returns the file `path`, whether the spec
is `valid` and whether tod `updated` the file. A rejected spec produces
`valid: false`, an `error` and a nonzero exit. A valid spec can still
fail to save. Check `error` and the exit status before using the file.

## `tod project`

| Command | Description |
|---------|-------------|
| `tod project list` | Query accessible projects. Flags: `--query`, `--offset`, `--count`. |
| `tod project current` | Print the OneDev project inferred from the working directory. |
| `tod project get <project-path>` | Print info of the specified project. |
| `tod project get-query-description` | Print the OneDev project query DSL description (syntax reference for `--query` of `project list`). |

## `tod config`

Create or inspect the tod config file (`server-url`, `access-token`, and
optional `trust-certs-file`). The `ONEDEV_SERVER_URL`, `ONEDEV_ACCESS_TOKEN`,
and `ONEDEV_TRUST_CERTS_FILE` environment variables override these properties.
These commands run even when the config file is missing or invalid.

| Command | Description |
|---------|-------------|
| `tod config set` | Create or update the config file interactively. You are prompted for each property in turn: the current server URL is shown in `[brackets]` as a default (press Enter to keep, or type to replace), and the access-token prompt is always blank (press Enter to keep the existing token, or type a new one). For non-interactive single-property updates, use `tod config set <property name> <property value>`. The file is written with mode `0600` to whichever of `$XDG_CONFIG_HOME/tod/config` or `~/.config/tod/config` already exists, otherwise to `~/.config/tod/config` (or `$XDG_CONFIG_HOME/tod/config` when set). |
| `tod config set <property name> <property value>` | Set one config property. Property name must be `server-url`, `access-token`, or `trust-certs-file`. The trust certs file contains one or more Base64 encoded PEM certificates beginning with `-----BEGIN CERTIFICATE-----` and ending with `-----END CERTIFICATE-----`. |
| `tod config get [property name]` | Print the active configuration or one config property. The access token is always redacted. |
| `tod config path` | Print the path of the config file (the first match in the search order, or the default destination if no file exists yet). |

## Miscellaneous

| Command | Description |
|---------|-------------|
| `tod get-login-name [--user <name>]` | Print the login name of the current user (or `--user`). |
| `tod get-unix-timestamp <description>` | Convert a natural-language description (e.g. `today`, `next month`, `2025-01-01 12:00:00`) to a Unix timestamp in milliseconds. |
| `tod remote` | Print the git remote that points at the inferred OneDev project. |
| `tod get-valid-labels` | Print valid label names for this OneDev server (use with `--label` in `tod pr create`). |
| `tod get-commit-message-requirement [--branch <branch>]` | Print the commit message requirement for a branch in current project (inferred from the working directory). Branch defaults to the current git branch. Prints nothing when the branch has no commit message requirement configured. |
| `tod download <resource-url> <output-file>` | Download a resource (image, file, etc.) referenced in markdown. The resource URL is the original URL from the markdown without modification. Relative URLs are resolved against `server-url`; authentication uses `access-token`. |
| `tod version` | Print the tod version. |
