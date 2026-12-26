package main

import (
	"encoding/json"
	"fmt"
	"net/url"
	"strconv"
	"strings"

	"github.com/spf13/cobra"
)

var prCmd = &cobra.Command{
	Use:   "pr",
	Short: "Interact with OneDev pull requests",
}

var prListCmd = &cobra.Command{
	Use:   "list",
	Short: "Query pull requests in a project, or across projects outside a checkout",
	Args:  cobra.NoArgs,
	RunE: func(cmd *cobra.Command, args []string) error {
		project, _ := cmd.Flags().GetString("project")
		query, _ := cmd.Flags().GetString("query")
		offset, _ := cmd.Flags().GetInt("offset")
		count, _ := cmd.Flags().GetInt("count")

		currentProject, err := currentProjectFor(cmd)
		if err != nil {
			return err
		}
		body, err := queryEntities("query-pull-requests", project, currentProject, query, offset, count)
		if err != nil {
			return err
		}
		emitList(cmd, body, offset, count)
		return nil
	},
}

var prGetCmd = &cobra.Command{
	Use:   "get <pr-reference>",
	Short: "Get pull request details, including updates and reviews",
	Long: `Get pull request details without comments. Updates are ordered oldest to newest.
Update numbers start at 1. Save updates[-1].number when starting a review.
Each review's optional updateNumber identifies the last update reviewed.
Use tod pr get-diff with --for-code-review and --until-update set to the saved number.
For open PRs, save mergePlanToken as the second argument to tod pr merge.`,
	Args: cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		currentProject, err := currentProjectFor(cmd)
		if err != nil {
			return err
		}
		body, err := getEntityData("get-pull-request", args[0], currentProject)
		if err != nil {
			return err
		}
		emit(body)
		return nil
	},
}

var prGetDiffCmd = &cobra.Command{
	Use:   "get-diff <pr-reference>",
	Short: "Print the pull request diff as a unified patch",
	Long: `Print the same changes as the pull request Changes page.
By default, compare the PR base with the latest update. The starting update
is excluded and the ending update is included.`,
	Example: `  tod pr get-diff 42
  tod pr get-diff 42 --since-update 2 --until-update 3
  tod pr get-diff team/app#42 --for-code-review --until-update 3`,
	Args: cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		since, _ := cmd.Flags().GetInt("since-update")
		until, _ := cmd.Flags().GetInt("until-update")
		forCodeReview, _ := cmd.Flags().GetBool("for-code-review")
		if since < 0 {
			return fmt.Errorf("--since-update must be non-negative")
		}
		if cmd.Flags().Changed("until-update") && until <= since {
			return fmt.Errorf("--until-update must be greater than --since-update")
		}
		currentProject, err := currentProjectFor(cmd)
		if err != nil {
			return err
		}
		query := url.Values{
			"currentProject": {currentProject},
			"reference":      {args[0]},
		}
		if since != 0 {
			query.Set("sinceUpdate", strconv.Itoa(since))
		}
		if cmd.Flags().Changed("until-update") {
			query.Set("untilUpdate", strconv.Itoa(until))
		}
		if forCodeReview {
			query.Set("forCodeReview", "true")
		}
		body, err := apiGetBytes("get-pull-request-diff", query)
		if err != nil {
			return err
		}
		_, err = cmd.OutOrStdout().Write(body)
		return err
	},
}

var prGetCommentsCmd = &cobra.Command{
	Use:   "get-comments <pr-reference>",
	Short: "Get comments of a pull request",
	Args:  cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		currentProject, err := currentProjectFor(cmd)
		if err != nil {
			return err
		}
		body, err := getEntityData("get-pull-request-comments", args[0], currentProject)
		if err != nil {
			return err
		}
		emit(body)
		return nil
	},
}

var prGetCodeCommentsCmd = &cobra.Command{
	Use:   "get-code-comments <pr-reference>",
	Short: "List pull request code comments at their original commits in JSON",
	Long: `List published pull request code comments and replies in JSON.
Each comment includes id, commitHash, filePath, fromLineNumber, toLineNumber, user, date, content, resolved, and replies.
The one-based, inclusive line range refers to filePath at commitHash, which may differ from the PR head.`,
	Args: cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		currentProject, err := currentProjectFor(cmd)
		if err != nil {
			return err
		}
		body, err := getEntityData("get-pull-request-code-comments", args[0], currentProject)
		if err != nil {
			return err
		}
		emit(body)
		return nil
	},
}

var prGetDraftsCmd = &cobra.Command{
	Use:   "get-drafts <pr-reference>",
	Short: "List your draft code comments and replies in publication order",
	Long: `List your drafts with their content and original file locations.
A draft comment has a commentId. A draft reply also has a replyId and its
commentId identifies the parent thread.`,
	Args: cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		currentProject, err := currentProjectFor(cmd)
		if err != nil {
			return err
		}
		body, err := getEntityData("get-pull-request-drafts", args[0], currentProject)
		if err != nil {
			return err
		}
		emit(body)
		return nil
	},
}

var prGetBuildsCmd = &cobra.Command{
	Use:   "get-builds <pr-reference>",
	Short: "Get builds of a pull request",
	Args:  cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		currentProject, err := currentProjectFor(cmd)
		if err != nil {
			return err
		}
		body, err := getEntityData("get-pull-request-builds", args[0], currentProject)
		if err != nil {
			return err
		}
		emit(body)
		return nil
	},
}

var prCreateCmd = &cobra.Command{
	Use:   "create <title>",
	Short: "Create a new pull request",
	Args:  cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		title := args[0]
		sourceBranch, _ := cmd.Flags().GetString("source-branch")
		targetBranch, _ := cmd.Flags().GetString("target-branch")
		description, err := readMarkdownFlag(cmd, "description")
		if err != nil {
			return err
		}
		sourceProject, _ := cmd.Flags().GetString("source-project")
		targetProject, _ := cmd.Flags().GetString("target-project")
		assignees, _ := cmd.Flags().GetStringArray("assignee")
		reviewers, _ := cmd.Flags().GetStringArray("reviewer")
		labels, _ := cmd.Flags().GetStringArray("label")
		mergeStrategy, _ := cmd.Flags().GetString("merge-strategy")

		payload := map[string]interface{}{}
		payload["title"] = title

		if sourceBranch == "" {
			branch, err := currentBranch(workingDirOf(cmd))
			if err != nil {
				return err
			}
			if branch == "" {
				return fmt.Errorf("--source-branch is required: could not detect current branch (detached HEAD)")
			}
			sourceBranch = branch
		}
		payload["sourceBranch"] = sourceBranch

		if targetBranch != "" {
			payload["targetBranch"] = targetBranch
		}
		if description != "" || cmd.Flags().Changed("attach") && (cmd.Flags().Changed("description") || cmd.Flags().Changed("description-file")) {
			payload["description"] = description
		}
		if mergeStrategy != "" {
			payload["mergeStrategy"] = mergeStrategy
		}
		if len(assignees) > 0 {
			payload["assignees"] = assignees
		}
		if len(reviewers) > 0 {
			payload["reviewers"] = reviewers
		}
		if len(labels) > 0 {
			payload["labels"] = labels
		}

		currentProject, err := currentProjectFor(cmd)
		if err != nil {
			return err
		}

		body, err := postDescription(cmd, "create-pull-request", url.Values{
			"sourceProject":  {sourceProject},
			"targetProject":  {targetProject},
			"currentProject": {currentProject},
		}, payload)
		if err != nil {
			return err
		}
		emit(body)
		return nil
	},
}

var prEditCmd = &cobra.Command{
	Use:   "edit <pr-reference>",
	Short: "Edit a pull request",
	Args:  cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		title, _ := cmd.Flags().GetString("title")
		description, err := readMarkdownFlag(cmd, "description")
		if err != nil {
			return err
		}
		assignees, _ := cmd.Flags().GetStringArray("assignee")
		addReviewers, _ := cmd.Flags().GetStringArray("add-reviewer")
		removeReviewers, _ := cmd.Flags().GetStringArray("remove-reviewer")
		mergeStrategy, _ := cmd.Flags().GetString("merge-strategy")
		labels, _ := cmd.Flags().GetStringArray("label")

		payload := map[string]interface{}{}

		if title != "" {
			payload["title"] = title
		}
		if description != "" || cmd.Flags().Changed("attach") && (cmd.Flags().Changed("description") || cmd.Flags().Changed("description-file")) {
			payload["description"] = description
		}
		if mergeStrategy != "" {
			payload["mergeStrategy"] = mergeStrategy
		}
		if len(assignees) > 0 {
			payload["assignees"] = assignees
		}
		if len(addReviewers) > 0 {
			payload["addReviewers"] = addReviewers
		}
		if len(removeReviewers) > 0 {
			payload["removeReviewers"] = removeReviewers
		}
		if len(labels) > 0 {
			payload["labels"] = labels
		}
		if cmd.Flags().Changed("auto-merge") {
			autoMerge, _ := cmd.Flags().GetBool("auto-merge")
			payload["autoMerge"] = autoMerge
		}
		if cmd.Flags().Changed("auto-merge-commit-message") {
			autoMergeCommitMessage, _ := cmd.Flags().GetString("auto-merge-commit-message")
			payload["autoMergeCommitMessage"] = autoMergeCommitMessage
		}

		currentProject, err := currentProjectFor(cmd)
		if err != nil {
			return err
		}

		body, err := postDescription(cmd, "edit-pull-request", url.Values{
			"currentProject": {currentProject},
			"reference":      {args[0]},
		}, payload)
		if err != nil {
			return err
		}
		emit(body)
		return nil
	},
}

func runPullRequestOperation(cmd *cobra.Command, endpointSuffix, reference, body string, query url.Values) error {
	currentProject, err := currentProjectFor(cmd)
	if err != nil {
		return err
	}
	query.Set("currentProject", currentProject)
	query.Set("reference", reference)
	respBody, err := postText(endpointSuffix, query, body)
	if err != nil {
		return err
	}
	emit(respBody)
	return nil
}

func reviewPullRequest(cmd *cobra.Command, endpoint string, args []string) error {
	number, err := strconv.ParseInt(args[1], 10, 32)
	if err != nil || number <= 0 {
		return fmt.Errorf("<update-number> must be a positive integer. Use updates[-1].number saved from tod pr get at review time")
	}
	return postPullRequestFeedback(cmd, endpoint, args[0], url.Values{"updateNumber": {args[1]}})
}

func postPullRequestFeedback(cmd *cobra.Command, endpoint, reference string, query url.Values) error {
	currentProject, err := currentProjectFor(cmd)
	if err != nil {
		return err
	}
	comment, err := readMarkdownFlag(cmd, "comment")
	if err != nil {
		return err
	}
	query.Set("currentProject", currentProject)
	query.Set("reference", reference)
	body, err := postComment(cmd, endpoint, query, comment)
	if err != nil {
		return err
	}
	emit(body)
	return nil
}

var prApproveCmd = &cobra.Command{
	Use:   "approve <pr-reference> <update-number>",
	Short: "Approve the reviewed update using the update number saved from tod pr get",
	Args:  cobra.ExactArgs(2),
	RunE: func(cmd *cobra.Command, args []string) error {
		return reviewPullRequest(cmd, "approve-pull-request", args)
	},
}

var prRequestChangesCmd = &cobra.Command{
	Use:     "request-changes <pr-reference> <update-number>",
	Aliases: []string{"request-for-changes"},
	Short:   "Request changes using the update number saved from tod pr get",
	Args:    cobra.ExactArgs(2),
	RunE: func(cmd *cobra.Command, args []string) error {
		return reviewPullRequest(cmd, "request-changes-on-pull-request", args)
	},
}

var prPublishDraftsCmd = &cobra.Command{
	Use:   "publish-drafts <pr-reference>",
	Short: "Publish draft code comments and replies together with an optional review",
	Long: `Publish all your drafts on this pull request, or only the specified IDs.
To submit a review, pass --action and --update-number together. Use the number
saved from tod pr get when the review began. It must still be the latest update.
Use --comment or --comment-file to post a PR comment with the drafts,
with or without a review decision.`,
	Example: `  tod pr publish-drafts 42
  tod pr publish-drafts 42 --comment-id 17 --reply-id 29 --action REQUEST_CHANGES --update-number 3 --comment-file comment.md`,
	Args: cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		query := url.Values{}
		if cmd.Flags().Changed("action") {
			action, _ := cmd.Flags().GetString("action")
			if action != "APPROVE" && action != "REQUEST_CHANGES" {
				return fmt.Errorf("--action must be APPROVE or REQUEST_CHANGES")
			}
			updateNumber, _ := cmd.Flags().GetInt("update-number")
			if updateNumber <= 0 {
				return fmt.Errorf("--update-number must be a positive integer")
			}
			query.Set("action", action)
			query.Set("updateNumber", strconv.Itoa(updateNumber))
		}
		for flag, param := range map[string]string{"comment-id": "commentId", "reply-id": "replyId"} {
			ids, _ := cmd.Flags().GetInt64Slice(flag)
			for _, id := range ids {
				if id <= 0 {
					return fmt.Errorf("--%s must be a positive integer", flag)
				}
				query.Add(param, strconv.FormatInt(id, 10))
			}
		}
		return postPullRequestFeedback(cmd, "publish-pull-request-drafts", args[0], query)
	},
}

var prMergeCmd = &cobra.Command{
	Use:   "merge <pr-reference> <merge-plan-token>",
	Short: "Merge a pull request",
	Long: `Merge a pull request using the mergePlanToken saved from tod pr get
when the review began. OneDev rejects changes to the merge plan, including
earlier layers of a stacked PR. Review any changes before trying again.`,
	Args: cobra.ExactArgs(2),
	RunE: func(cmd *cobra.Command, args []string) error {
		if strings.TrimSpace(args[1]) == "" {
			return fmt.Errorf("<merge-plan-token> must not be blank. Use the mergePlanToken saved from tod pr get")
		}
		commitMessage, _ := cmd.Flags().GetString("commit-message")
		return runPullRequestOperation(cmd, "merge-pull-request", args[0], commitMessage, url.Values{
			"mergePlanToken": {args[1]},
		})
	},
}

var prDiscardCmd = &cobra.Command{
	Use:   "discard <pr-reference>",
	Short: "Discard (close without merging) a pull request",
	Args:  cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		comment, err := readMarkdownFlag(cmd, "comment")
		if err != nil {
			return err
		}
		return runPullRequestOperation(cmd, "discard-pull-request", args[0], comment, url.Values{})
	},
}

var prEditCommentCmd = editCommentCommand("a pull request", "edit-pull-request-comment")

var prAddCommentCmd = &cobra.Command{
	Use:   "add-comment <pr-reference> [content]",
	Short: "Add a Markdown comment to a pull request",
	Args:  markdownContentArgs("file"),
	RunE: func(cmd *cobra.Command, args []string) error {
		content, err := readMarkdownContent(cmd, args, "file")
		if err != nil {
			return err
		}

		currentProject, err := currentProjectFor(cmd)
		if err != nil {
			return err
		}
		body, err := postComment(cmd, "add-pull-request-comment", url.Values{
			"currentProject": {currentProject},
			"reference":      {args[0]},
		}, content)
		if err != nil {
			return err
		}
		emit(body)
		return nil
	},
}

var prAddCodeCommentCmd = &cobra.Command{
	Use:   "add-code-comment <pr-reference> [content]",
	Short: "Add a Markdown code comment to a pull request",
	Long: `Add a Markdown comment to a line range in a text file at a pull request update.
Use --update-number with the number saved from tod pr get to anchor the comment
to the code you reviewed. By default, use the latest update. The file and lines
can be unchanged.`,
	Example: `  tod pr add-code-comment 42 --update-number 3 --on-file app.go --from-line 12 --draft --file finding.md`,
	Args:    markdownContentArgs("file"),
	RunE: func(cmd *cobra.Command, args []string) error {
		updateNumber, _ := cmd.Flags().GetInt("update-number")
		filePath, _ := cmd.Flags().GetString("on-file")
		fromLine, _ := cmd.Flags().GetInt("from-line")
		toLine, _ := cmd.Flags().GetInt("to-line")

		if cmd.Flags().Changed("update-number") && updateNumber <= 0 {
			return fmt.Errorf("--update-number must be a positive integer")
		}
		if filePath == "" {
			return fmt.Errorf("--on-file is required")
		}
		if fromLine <= 0 {
			return fmt.Errorf("--from-line must be greater than 0")
		}
		if !cmd.Flags().Changed("to-line") {
			toLine = fromLine
		}

		content, err := readMarkdownContent(cmd, args, "file")
		if err != nil {
			return err
		}

		currentProject, err := currentProjectFor(cmd)
		if err != nil {
			return err
		}
		query := url.Values{
			"currentProject": {currentProject},
			"reference":      {args[0]},
			"filePath":       {filePath},
			"fromLineNumber": {fmt.Sprintf("%d", fromLine)},
			"toLineNumber":   {fmt.Sprintf("%d", toLine)},
		}
		if updateNumber != 0 {
			query.Set("updateNumber", strconv.Itoa(updateNumber))
		}
		if draft, _ := cmd.Flags().GetBool("draft"); draft {
			query.Set("draft", "true")
		}
		body, err := postComment(cmd, "add-pull-request-code-comment", query, content)
		if err != nil {
			return err
		}
		emit(body)
		return nil
	},
}

var prGetTitleAndDescriptionRequirementCmd = &cobra.Command{
	Use:   "get-title-and-description-requirement",
	Short: "Get pull request title and description requirement",
	Args:  cobra.NoArgs,
	RunE: func(cmd *cobra.Command, args []string) error {
		sourceBranch, _ := cmd.Flags().GetString("source-branch")
		targetBranch, _ := cmd.Flags().GetString("target-branch")
		sourceProject, _ := cmd.Flags().GetString("source-project")
		targetProject, _ := cmd.Flags().GetString("target-project")

		if sourceBranch == "" {
			branch, err := currentBranch(workingDirOf(cmd))
			if err != nil {
				return err
			}
			if branch == "" {
				return fmt.Errorf("--source-branch is required: could not detect current branch (detached HEAD)")
			}
			sourceBranch = branch
		}

		currentProject, err := currentProjectFor(cmd)
		if err != nil {
			return err
		}

		query := url.Values{
			"sourceProject":  {sourceProject},
			"targetProject":  {targetProject},
			"currentProject": {currentProject},
			"sourceBranch":   {sourceBranch},
			"targetBranch":   {targetBranch},
		}

		body, err := apiGetBytes("get-pull-request-title-and-description-requirement", query)
		if err != nil {
			return err
		}
		emit(body)
		return nil
	},
}

var prGetCommitMessageRequirementCmd = &cobra.Command{
	Use:   "get-commit-message-requirement",
	Short: "Get pull request commit message requirement",
	Args:  cobra.NoArgs,
	RunE: func(cmd *cobra.Command, args []string) error {
		sourceBranch, _ := cmd.Flags().GetString("source-branch")
		targetBranch, _ := cmd.Flags().GetString("target-branch")
		sourceProject, _ := cmd.Flags().GetString("source-project")
		targetProject, _ := cmd.Flags().GetString("target-project")

		if sourceBranch == "" {
			branch, err := currentBranch(workingDirOf(cmd))
			if err != nil {
				return err
			}
			if branch == "" {
				return fmt.Errorf("--source-branch is required: could not detect current branch (detached HEAD)")
			}
			sourceBranch = branch
		}

		currentProject, err := currentProjectFor(cmd)
		if err != nil {
			return err
		}

		query := url.Values{
			"sourceProject":  {sourceProject},
			"targetProject":  {targetProject},
			"currentProject": {currentProject},
			"sourceBranch":   {sourceBranch},
			"targetBranch":   {targetBranch},
		}

		body, err := apiGetBytes("get-pull-request-commit-message-requirement", query)
		if err != nil {
			return err
		}
		emit(body)
		return nil
	},
}

var prGetQueryDescriptionCmd = &cobra.Command{
	Use:   "get-query-description",
	Short: "Get the OneDev pull request query DSL description (DSL for `--query` of `pr list`)",
	Long: `Get the OneDev pull request query DSL description so you know what syntax
'tod pr list --query' accepts (operators, ordering, fuzzy matching, the
set of supported field/criteria keys, etc.).

The description is fetched from the OneDev server endpoint
/~api/tod/get-pull-request-query-description, which returns the canonical
pull request query syntax reference for this server.`,
	Args: cobra.NoArgs,
	RunE: func(cmd *cobra.Command, args []string) error {
		body, err := apiGetBytes("get-pull-request-query-description", nil)
		if err != nil {
			return err
		}
		emit(body)
		return nil
	},
}

var prCurrentReferenceCmd = &cobra.Command{
	Use:           "current-reference",
	Short:         "Print the pull request number inferred from the current branch",
	SilenceErrors: true,
	Long: `Print the pull request number inferred from the current git branch in
the working directory.

The current branch is used as the source branch in this pull request query:
open and "Source Branch" is "<source branch>"

Exactly one pull request must match. The matching pull request number is
printed to stdout. If no pull request or multiple pull requests match, the
command prints an error and exits non-zero.`,
	Args: cobra.NoArgs,
	RunE: func(cmd *cobra.Command, args []string) error {
		wd := workingDirOf(cmd)
		sourceBranch, err := currentBranch(wd)
		if err != nil {
			return currentReferenceError(cmd, err)
		}
		if sourceBranch == "" {
			return currentReferenceError(cmd, fmt.Errorf("could not detect current branch (detached HEAD)"))
		}

		currentProject, err := requireCurrentProjectFor(cmd)
		if err != nil {
			return currentReferenceError(cmd, err)
		}

		query := fmt.Sprintf(`open and "Source Branch" is "%s"`, escapeQueryStringValue(sourceBranch))
		body, err := queryEntities("query-pull-requests", "", currentProject, query, 0, 2)
		if err != nil {
			return currentReferenceError(cmd, err)
		}

		var pullRequests []map[string]interface{}
		if err := json.Unmarshal(body, &pullRequests); err != nil {
			return currentReferenceError(cmd, fmt.Errorf("failed to parse pull request query response: %v", err))
		}
		if len(pullRequests) != 1 {
			return currentReferenceError(cmd, fmt.Errorf("expected exactly one open pull request with source branch %q, found %d", sourceBranch, len(pullRequests)))
		}

		number, err := pullRequestNumberString(pullRequests[0])
		if err != nil {
			return currentReferenceError(cmd, err)
		}
		fmt.Println(number)
		return nil
	},
}

var prCheckoutCmd = &cobra.Command{
	Use:   "checkout <pr-reference>",
	Short: "Checkout a pull request into the working directory",
	Args:  cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		wd := workingDirOf(cmd)
		forWrite, _ := cmd.Flags().GetBool("for-write")
		logger := cliLogger("[checkout] ")
		if err := checkoutPullRequest(wd, args[0], forWrite, logger); err != nil {
			return fmt.Errorf("failed to checkout pull request: %v", err)
		}
		logger.Printf("Checked out pull request %s successfully", args[0])
		return nil
	},
}

func initPullRequestCommands() {
	prCmd.PersistentFlags().String("working-dir", "", "Working directory used to infer the OneDev project (defaults to current directory)")

	prListCmd.Flags().String("project", "", "Project to query pull requests in (defaults to current project, or all accessible projects outside a checkout)")
	prListCmd.Flags().String("query", "", "OneDev pull request query string (run 'tod pr get-query-description' for the supported query DSL)")
	prListCmd.Flags().Int("offset", 0, "start position for the query (optional, defaults to 0)")
	prListCmd.Flags().Int("count", DefaultQueryCount, fmt.Sprintf("number of pull requests to return (optional, defaults to %d, max %d)", DefaultQueryCount, MaxQueryCount))

	prCheckoutCmd.Flags().Bool("for-write", false, "Test whether the user has write permission to the pull request source branch")

	prGetDiffCmd.Flags().Int("since-update", 0, "Start after this update number (default 0, the PR base)")
	prGetDiffCmd.Flags().Int("until-update", 0, "Include changes through this update number (defaults to the latest)")
	prGetDiffCmd.Flags().Bool("for-code-review", false, "Omit files excluded by the project's AI review settings")

	prCreateCmd.Flags().String("source-branch", "", "Source branch (defaults to the current git branch)")
	prCreateCmd.Flags().String("target-branch", "", "Target branch (defaults to the target project's default branch)")
	prCreateCmd.Flags().String("description", "", "Pull request description")
	prCreateCmd.Flags().String("description-file", "", "Read the Markdown description from a file (use - for stdin); cannot be combined with --description")
	prCreateCmd.Flags().String("source-project", "", "Source project (defaults to current project; required outside a checkout)")
	prCreateCmd.Flags().String("target-project", "", "Target project (defaults to source project, or forked from project for forks)")
	prCreateCmd.Flags().StringArray("assignee", nil, "Assignee login name (repeatable)")
	prCreateCmd.Flags().StringArray("reviewer", nil, "Reviewer login name (repeatable)")
	prCreateCmd.Flags().StringArray("label", nil, "Label name (repeatable; run 'tod get-valid-labels' for accepted values)")
	prCreateCmd.Flags().String("merge-strategy", "", "CREATE_MERGE_COMMIT | CREATE_MERGE_COMMIT_IF_NECESSARY | SQUASH_SOURCE_BRANCH_COMMITS | REBASE_SOURCE_BRANCH_COMMITS. Leave empty to use the project's default merge strategy")

	prGetTitleAndDescriptionRequirementCmd.Flags().String("source-branch", "", "Source branch (defaults to the current git branch)")
	prGetTitleAndDescriptionRequirementCmd.Flags().String("target-branch", "", "Target branch (defaults to the target project's default branch)")
	prGetTitleAndDescriptionRequirementCmd.Flags().String("source-project", "", "Source project (defaults to current project; required outside a checkout)")
	prGetTitleAndDescriptionRequirementCmd.Flags().String("target-project", "", "Target project (defaults to source project, or forked from project for forks)")

	prGetCommitMessageRequirementCmd.Flags().String("source-branch", "", "Source branch (defaults to the current git branch)")
	prGetCommitMessageRequirementCmd.Flags().String("target-branch", "", "Target branch (defaults to the target project's default branch)")
	prGetCommitMessageRequirementCmd.Flags().String("source-project", "", "Source project (defaults to current project; required outside a checkout)")
	prGetCommitMessageRequirementCmd.Flags().String("target-project", "", "Target project (defaults to source project, or forked from project for forks)")

	prEditCmd.Flags().String("title", "", "New pull request title")
	prEditCmd.Flags().String("description", "", "New pull request description")
	prEditCmd.Flags().String("description-file", "", "Read the Markdown description from a file (use - for stdin); cannot be combined with --description")
	prEditCmd.Flags().StringArray("assignee", nil, "Assignee login name (repeatable)")
	prEditCmd.Flags().StringArray("add-reviewer", nil, "Reviewer login name to add (repeatable)")
	prEditCmd.Flags().StringArray("remove-reviewer", nil, "Reviewer login name to remove (repeatable)")
	prEditCmd.Flags().StringArray("label", nil, "Label name (repeatable; run 'tod get-valid-labels' for accepted values)")
	prEditCmd.Flags().String("merge-strategy", "", "Merge strategy")
	prEditCmd.Flags().Bool("auto-merge", false, "Whether or not to enable auto-merge")
	prEditCmd.Flags().String("auto-merge-commit-message", "", "Preset commit message for auto merge")

	prPublishDraftsCmd.Flags().String("action", "", "Submit a review decision (APPROVE or REQUEST_CHANGES)")
	prPublishDraftsCmd.Flags().Int("update-number", 0, "Reviewed PR update number (1-based, required with --action)")
	prPublishDraftsCmd.MarkFlagsRequiredTogether("action", "update-number")
	prPublishDraftsCmd.Flags().Int64Slice("comment-id", nil, "Select a draft comment by ID (repeatable)")
	prPublishDraftsCmd.Flags().Int64Slice("reply-id", nil, "Select a draft reply by reply ID (repeatable)")
	for _, cmd := range []*cobra.Command{prApproveCmd, prRequestChangesCmd, prPublishDraftsCmd} {
		cmd.Flags().String("comment", "", "Post a PR comment in Markdown")
		cmd.Flags().String("comment-file", "", "Read the PR comment from a Markdown file (use - for stdin); cannot be combined with --comment")
	}
	prMergeCmd.Flags().String("commit-message", "", "Optional merge commit message (must satisfy server-side validation if provided)")
	prDiscardCmd.Flags().String("comment", "", "Optional Markdown comment explaining the discard")
	prDiscardCmd.Flags().String("comment-file", "", "Read the Markdown comment from a file (use - for stdin); cannot be combined with --comment")

	prAddCommentCmd.Flags().String("file", "", "Read the Markdown comment from a file (use - for stdin) instead of <content>")
	prAddCodeCommentCmd.Flags().String("on-file", "", "Path of the file to comment on (required)")
	prAddCodeCommentCmd.Flags().Int("update-number", 0, "Anchor the comment to this PR update (1-based, defaults to the latest)")
	prAddCodeCommentCmd.Flags().Bool("draft", false, "Save a private comment for tod pr publish-drafts")
	prAddCodeCommentCmd.Flags().String("file", "", "Read the Markdown code comment from a file (use - for stdin) instead of <content>")
	prAddCodeCommentCmd.Flags().Int("from-line", 0, "Start line number of the comment range, 1-based (required)")
	prAddCodeCommentCmd.Flags().Int("to-line", 0, "End line number of the comment range, 1-based (defaults to --from-line)")

	addAttachmentFlag(prCreateCmd, prEditCmd, prAddCommentCmd, prEditCommentCmd, prAddCodeCommentCmd, prApproveCmd, prRequestChangesCmd, prPublishDraftsCmd)
	prCmd.AddCommand(
		prListCmd,
		prGetCmd,
		prGetDiffCmd,
		prGetCommentsCmd,
		prGetCodeCommentsCmd,
		prGetDraftsCmd,
		prGetBuildsCmd,
		prCreateCmd,
		prGetTitleAndDescriptionRequirementCmd,
		prGetCommitMessageRequirementCmd,
		prEditCmd,
		prApproveCmd,
		prRequestChangesCmd,
		prPublishDraftsCmd,
		prMergeCmd,
		prDiscardCmd,
		prAddCommentCmd,
		prEditCommentCmd,
		prAddCodeCommentCmd,
		prCheckoutCmd,
		prCurrentReferenceCmd,
		prGetQueryDescriptionCmd,
	)
}

func escapeQueryStringValue(value string) string {
	escaped := ""
	for _, r := range value {
		if r == '\\' || r == '"' {
			escaped += "\\"
		}
		escaped += string(r)
	}
	return escaped
}

func pullRequestNumberString(pullRequest map[string]interface{}) (string, error) {
	number, ok := pullRequest["number"]
	if !ok {
		number, ok = pullRequest["Number"]
	}
	if !ok {
		return "", fmt.Errorf("pull request query response does not include number")
	}

	switch n := number.(type) {
	case float64:
		if n != float64(int64(n)) {
			return "", fmt.Errorf("pull request query response has non-integer number %v", n)
		}
		return strconv.FormatInt(int64(n), 10), nil
	case string:
		if n == "" {
			return "", fmt.Errorf("pull request query response has empty number")
		}
		return n, nil
	default:
		return "", fmt.Errorf("pull request query response has unsupported number type %T", number)
	}
}
