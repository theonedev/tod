---
name: submit-pull-request-work
description: Submit work on a OneDev pull request, push code, create and publish code comment and reply drafts together with any review, or merge the PR.
---

# Submit work on a OneDev pull request

Use configured `tod` in a checkout of the source or target project. Use the
PR reference supplied by the prompt or session, or run `tod pr current-reference`.
If the reference cannot be resolved, report the error and stop.

Take PR actions from the prompt or `<saved-pr-actions>` in the session.
Preserve the exact text, parameters and order. Create drafts for all new
code comments and replies during submission, then publish them together
at the end of the discussion, before any merge.
For discussion-only, review-only, merge-only, or no-code work, or a detached
HEAD, go straight to **Apply PR actions** and leave the checkout as it is.

## Verify the source branch

Read `tod pr get <pr>` for status, source and target projects and branches,
and PR reference and URL. Check `tod project current`, `tod remote`, and
`git symbolic-ref --short HEAD`. Require an open PR, its source project and
branch, and upstream `<remote>/<source-branch>` (check with
`git rev-parse --abbrev-ref @{upstream}`). Stop on a mismatch. Fetch with
`git fetch --no-recurse-submodules <remote> <source-branch>`.

## Commit and push

Inspect the worktree and commit retrieved, changed submodules deepest first.
For each submodule, inspect its diff, verify its default branch and upstream,
and use `tod get-commit-message-requirement` to write the commit message.
Commit its changes, check that it is clean, and push outstanding commits
before committing its gitlink in the parent. On non-fast-forward only, use
`git pull --no-rebase --no-recurse-submodules <upstream-remote> <upstream-branch>`,
resolve conflicts, complete the merge commit, verify a clean worktree, and
retry the push once. Stop on other failures and avoid force-pushing.

Inspect the final source diff. For a commit, satisfy every non-empty
requirement from `tod get-commit-message-requirement` and
`tod pr get-commit-message-requirement --target-project <project> --target-branch <branch>`.
Write the message here. Stage and commit the completed changes, including
any resolved merge in progress. Verify `git status --porcelain` is empty
and push with `git push <remote> <source-branch>`. Stop on failure.

## Apply PR actions

Every review requires a decision (`APPROVE` or `REQUEST_CHANGES`) and a
non-empty PR comment explaining it. If either is missing, stop before
creating drafts or publishing feedback.

If code needs to be pushed, wait for the push to succeed before creating
drafts or applying other PR actions. With no code or actions, report that
there is nothing to submit.

Pass exact Markdown via temporary files outside the checkout or quoted
heredocs with `--file -` or `--comment-file -`. Pass one
`--attach <path>` per attachment in the saved order. Use OneDev references
such as `PR #42`, `issue team/app#7`, and `build APP-9`. Shell-quote commit
messages so the shell preserves them literally.

### Create the drafts

Create every new code comment and reply as a draft in the saved order,
even when there is only one. Attach each item's files when creating it.
Immediately record the returned `id` in the session as a comment ID or
reply ID for this submission.

- Use `tod pr add-code-comment <pr> --draft --update-number <saved-number> --on-file <path> --from-line <line> [--to-line <line>] [--file <markdown>]` for a finding. Use the update whose lines were inspected, even after a push.
- Use `tod code-comment add-reply <comment-id> --draft [--file <markdown>]` for a reply, including any explanation of a status change.

If any draft creation fails, stop without publishing a partial set or merging.
When resuming an interrupted submission, check the recorded IDs against
`tod pr get-drafts <pr>`. For a reply, `replyId` identifies the draft and
`commentId` identifies its parent. Reuse confirmed drafts and their attachments.
If an ID is missing or a write had an uncertain outcome, also check the
published discussion and review status. Stop if the intended set is unclear.

### Publish feedback once

Apply status changes with `tod code-comment resolve <id>` or
`tod code-comment unresolve <id>`. Status commands take only the thread ID.

For a review, use the update number saved when the review began. Submit
the decision and comment together before any merge.

- With drafts, run `tod pr publish-drafts <pr> --action <decision> --update-number <saved-number> --comment-file <file>` with the draft IDs below.
- Without drafts, run `tod pr approve <pr> <update-number> --comment-file <file>` or `tod pr request-changes <pr> <update-number> --comment-file <file>`.

For discussion only, run `tod pr publish-drafts <pr>` with the draft IDs,
adding `--comment-file <file>` if needed. Use
`tod pr add-comment <pr> [--file <markdown>]` for standalone comments.

Publish all drafts for this submission together. Select each draft comment
with `--comment-id <id>` and each draft reply with `--reply-id <id>`. Include
draft parents. Never omit both flags, as that publishes unrelated drafts too.

If publication fails, stop and report the error unless OneDev rejected
a stale review and the user or automated prompt explicitly requested a
retry. In that case, follow the recovery steps below before continuing.

### Recover from a stale review

Review the full diff through the latest update before using its number.
Match `tod pr get-drafts <pr>` against this submission’s saved IDs.
Leave other drafts untouched.

Reuse valid drafts. Delete obsolete drafts with `tod code-comment delete <comment-id>`
or `tod code-comment delete-reply <reply-id>`. Stop if cleanup fails.
Recreate drafts needing new text or anchors, retaining relevant attachments.
Add new findings and update the saved IDs. Submit a fresh decision and
comment with the resulting drafts, or without drafts if none remain.

### Merge

Run `tod pr get <pr>` immediately before each merge. For `MERGE_IF_ACCEPTABLE`,
skip and report unless you are still an assignee and `status` is
`OPEN (ready to merge)`.

Run `tod pr merge <pr> <merge-plan-token>` with the saved `mergePlanToken`.
Stop and report if a saved action lacks a token. For a direct, explicit
merge request without a saved action, use the token from the pre-merge read.

If OneDev rejects a changed plan, stop and report unless the merge is
under `MERGE_IF_ACCEPTABLE` and the user or automated prompt explicitly
requested a retry. Repeat the checks above and save the new token before
reassessing the full diff. If acceptable, retry with that token. Otherwise,
post a PR comment mentioning the submitter and explaining the changes needed.

For `SQUASH_SOURCE_BRANCH_COMMITS`, first read:

```bash
tod pr get-commit-message-requirement --target-project <project> --target-branch <branch>
tod issue list --query 'fixed in pull request "<pr>"'
```

Compose a compliant message from the PR and its fixed issues, then add
`--commit-message '<message>'` to the same merge command.

## Restore the checkout after code submission

If `git rev-parse --abbrev-ref @{-1}` identifies a previous branch different
from the submitted branch, check it out and delete the local submitted branch
with `git branch -d`. Run `git submodule update --recursive` to restore
retrieved submodules, without initializing others. Verify a clean worktree.
If no previous branch can be identified, leave the current checkout in place.

## If blocked

Report the reason and any failing command or error. If the prompt identifies
you as an AI user and the PR reference is known, post a concise PR comment
explaining the blocker or needed decision, then stop without asking for
direction. For a human user, ask when a decision is needed.
