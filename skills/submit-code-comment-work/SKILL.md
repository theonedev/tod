---
name: submit-code-comment-work
description: Submit prepared work for a standalone OneDev code comment. Publish changes, create or update a pull request, reply and resolve the thread after a successful fix.
---

# Submit standalone code comment work

Use configured `tod` in the comment project's checkout. Take the thread ID,
requested actions and prepared work from the prompt or
`<saved-code-comment-work>` in the session. Skip completed actions.
Use the original thread ID for replies.

For discussion, clarification, or a blocked implementation, go directly to
**Reply**. Preserve local work. With no outstanding action, finish silently
for an automated task or report that result to the user.

## Publish code

1. Verify `tod project current`, `tod remote`, and the intended project and
   branch on each side. For a PR from an already pushed branch, verify the
   remote commits and skip the local commit and push steps. For local code
   changes, check `git symbolic-ref --short HEAD`, the diff, status, upstream
   and outstanding commits. Never push from a detached HEAD, to an ambiguous
   destination or after an unexpected branch change.
2. For PR work, verify any linked PR with `tod pr get <pr>`. Before creating
   one, look for an open PR using
   `tod pr list --project <target-project> --query 'open and "Source Branch" is "<work-branch>"'`.
   Verify both projects and branches. Reuse a matching open PR for this work.
   If several match or the branch belongs to unrelated work, report the
   conflict. Use explicit `--source-project` and `--source-branch` on the PR
   requirement and creation commands when the checkout differs from the
   source or HEAD is detached.
3. For a direct push, use the verified remote destination branch even if
   the local work branch has a different name. For PR work, the push
   destination is the PR source branch. Before committing or pushing
   existing commits, run
   `tod get-commit-message-requirement --branch <destination-branch>`.
   For PR work, also run
   `tod pr get-commit-message-requirement --target-project <project> --target-branch <branch>`.
   Stage and commit any intended changes. Check the worktree and verify
   that all outgoing commit messages meet the non-empty requirements.
   Push only the intended outstanding commits with
   `git push -u <remote> HEAD:refs/heads/<destination-branch>`. Never force-push.
4. Open a new PR only when requested. Read
   `tod pr get-title-and-description-requirement --target-project <project> --target-branch <branch>`.
   Describe the changes and checks and link the original comment using
   `link`. Run `tod pr create '<title>' --description-file <file> --target-project <project> --target-branch <branch>`
   with the verified source. Verify the result with `tod pr get <pr>`.
   Pushing to an existing PR's source branch updates it directly.

## Reply

Use `tod code-comment add-reply <id> --file <file>` with Markdown in a
temporary file outside the repository. Repeat `--attach <path>` in order for
attachments. Keep the prepared response intact. For an automated submission,
include the outcome, checks and the PR reference and link, or the branch and
commit if only code was published. Respect explicit instructions to omit a
reply.

## Resolve the thread

As the final step, automatically run `tod code-comment resolve <id>` on the
original thread when the requested fix is complete, the push and any
requested PR creation or update succeeded, and any required reply was
posted. A PR need not be merged.

Skip automatic resolution for discussion or clarification alone, incomplete
or blocked work, any failed submission step, or a request to keep the thread
open or reopen it. Honor explicit resolution requests even for discussion-only
work. Reopen only when requested with `tod code-comment unresolve <id>`.
Check `tod code-comment get <id>` first and skip a status change if the
thread already has the intended status.

## On failure

Stop dependent actions. Check remote state before retrying an uncertain
push, PR creation, reply or resolution. Report partial success accurately.
For an automated AI task, post the blocker or needed decision to the thread
if accessible. For interactive work, report it to the user.
