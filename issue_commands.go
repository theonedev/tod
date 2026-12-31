package main

import (
	"fmt"
	"net/url"
	"regexp"

	"github.com/spf13/cobra"
)

// issueBranchPattern matches a branch ending with
// '[<optional-prefix>/]issue-<number>[-<optional-suffix>]'. The capture group
// is the issue number.
var issueBranchPattern = regexp.MustCompile(`(?:^|/)issue-(\d+)(?:-[^/]*)?$`)

var issueCmd = &cobra.Command{
	Use:   "issue",
	Short: "Interact with OneDev issues",
}

var issueListCmd = &cobra.Command{
	Use:   "list",
	Short: "Query issues in a project, or across projects outside a checkout",
	Args:  cobra.NoArgs,
	RunE: func(cmd *cobra.Command, args []string) error {
		return listEntities(cmd, "query-issues")
	},
}

var issueGetCmd = &cobra.Command{
	Use:   "get <issue-reference>",
	Short: "Get detail information of a single issue except comments",
	Args:  cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		return showEntity(cmd, "get-issue", args[0])
	},
}

var issueGetCommentsCmd = &cobra.Command{
	Use:   "get-comments <issue-reference>",
	Short: "Get comments of an issue",
	Args:  cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		return showEntity(cmd, "get-issue-comments", args[0])
	},
}

var issueCreateCmd = &cobra.Command{
	Use:   "create <title>",
	Short: "Create a new issue",
	Long: `Create a new issue. Run 'tod issue get-valid-fields' from the
target project's checkout to see which custom fields to supply with --field.
When targeting another project, pass the same --project to both commands.
Fields marked requiredOnCreate need a value.`,
	Args: cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		description, err := readMarkdownFlag(cmd, "description")
		if err != nil {
			return err
		}
		fields, _ := cmd.Flags().GetStringArray("field")
		iterations, _ := cmd.Flags().GetStringArray("iteration")
		ownEstimatedTime, _ := cmd.Flags().GetFloat64("own-estimated-time")
		confidential, _ := cmd.Flags().GetBool("confidential")

		payload, err := collectFieldFlags(fields)
		if err != nil {
			return err
		}
		payload["title"] = args[0]
		if description != "" || cmd.Flags().Changed("attach") && (cmd.Flags().Changed("description") || cmd.Flags().Changed("description-file")) {
			payload["description"] = description
		}
		if len(iterations) > 0 {
			payload["iterations"] = iterations
		}
		if cmd.Flags().Changed("own-estimated-time") {
			payload["ownEstimatedTime"] = ownEstimatedTime
		}
		if cmd.Flags().Changed("confidential") {
			payload["confidential"] = confidential
		}

		project, err := requireProjectFor(cmd)
		if err != nil {
			return err
		}

		body, err := postDescription(cmd, "create-issue", url.Values{"project": {project}}, payload)
		if err != nil {
			return err
		}
		return emit(cmd, body)
	},
}

var issueEditCmd = &cobra.Command{
	Use:   "edit <issue-reference>",
	Short: "Edit an existing issue",
	Args:  cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		title, _ := cmd.Flags().GetString("title")
		description, err := readMarkdownFlag(cmd, "description")
		if err != nil {
			return err
		}
		fields, _ := cmd.Flags().GetStringArray("field")
		iterations, _ := cmd.Flags().GetStringArray("iteration")
		ownEstimatedTime, _ := cmd.Flags().GetFloat64("own-estimated-time")
		confidential, _ := cmd.Flags().GetBool("confidential")

		payload, err := collectFieldFlags(fields)
		if err != nil {
			return err
		}
		if title != "" {
			payload["title"] = title
		}
		if description != "" || cmd.Flags().Changed("attach") && (cmd.Flags().Changed("description") || cmd.Flags().Changed("description-file")) {
			payload["description"] = description
		}
		if len(iterations) > 0 {
			payload["iterations"] = iterations
		}
		if cmd.Flags().Changed("own-estimated-time") {
			payload["ownEstimatedTime"] = ownEstimatedTime
		}
		if cmd.Flags().Changed("confidential") {
			payload["confidential"] = confidential
		}

		ref, err := referenceFor(cmd, args[0])
		if err != nil {
			return err
		}

		body, err := postDescription(cmd, "edit-issue", url.Values{"reference": {ref}}, payload)
		if err != nil {
			return err
		}
		return emit(cmd, body)
	},
}

var issueChangeStateCmd = &cobra.Command{
	Use:   "change-state <issue-reference> <state>",
	Short: "Change the state of an issue",
	Args:  cobra.ExactArgs(2),
	RunE: func(cmd *cobra.Command, args []string) error {
		comment, err := readMarkdownFlag(cmd, "comment")
		if err != nil {
			return err
		}
		fields, _ := cmd.Flags().GetStringArray("field")

		payload, err := collectFieldFlags(fields)
		if err != nil {
			return err
		}
		payload["state"] = args[1]
		if comment != "" {
			payload["comment"] = comment
		}

		ref, err := referenceFor(cmd, args[0])
		if err != nil {
			return err
		}

		body, err := postJSON("change-issue-state", url.Values{"reference": {ref}}, payload)
		if err != nil {
			return err
		}
		return emit(cmd, body)
	},
}

func issueLinkQuery(cmd *cobra.Command, args []string) (url.Values, error) {
	var project string
	if shortReference.MatchString(args[0]) || shortReference.MatchString(args[2]) {
		var err error
		project, err = currentProjectFor(cmd)
		if err != nil {
			return nil, err
		}
	}
	source, err := qualifyReference(args[0], project)
	if err != nil {
		return nil, err
	}
	target, err := qualifyReference(args[2], project)
	if err != nil {
		return nil, err
	}
	return url.Values{"sourceReference": {source}, "linkName": {args[1]}, "targetReference": {target}}, nil
}

var issueLinkCmd = &cobra.Command{
	Use:   "link <source-issue-reference> <link-name> <target-issue-reference>",
	Short: "Add <target-issue-reference> as <link-name> of <source-issue-reference>",
	Long: `Add <target-issue-reference> as <link-name> of <source-issue-reference>.

Run 'tod issue get-valid-links' for valid link names.`,
	Args: cobra.ExactArgs(3),
	RunE: func(cmd *cobra.Command, args []string) error {
		query, err := issueLinkQuery(cmd, args)
		if err != nil {
			return err
		}
		body, err := apiGetBytes("link-issues", query)
		if err != nil {
			return err
		}
		return emit(cmd, body)
	},
}

var issueUnlinkCmd = &cobra.Command{
	Use:   "unlink <source-issue-reference> <link-name> <target-issue-reference>",
	Short: "Remove <target-issue-reference> as <link-name> of <source-issue-reference>",
	Long: `Remove <target-issue-reference> as <link-name> of <source-issue-reference>.

Run 'tod issue get-valid-links' for valid link names.`,
	Args: cobra.ExactArgs(3),
	RunE: func(cmd *cobra.Command, args []string) error {
		query, err := issueLinkQuery(cmd, args)
		if err != nil {
			return err
		}
		body, err := apiPostBytes("unlink-issues", query)
		if err != nil {
			return err
		}
		return emit(cmd, body)
	},
}

var issueEditCommentCmd = editCommentCommand("an issue", "edit-issue-comment")

var issueAddCommentCmd = &cobra.Command{
	Use:   "add-comment <issue-reference> [content]",
	Short: "Add a Markdown comment to an issue",
	Args:  markdownContentArgs("file"),
	RunE: func(cmd *cobra.Command, args []string) error {
		content, err := readMarkdownContent(cmd, args, "file")
		if err != nil {
			return err
		}

		ref, err := referenceFor(cmd, args[0])
		if err != nil {
			return err
		}
		body, err := postComment(cmd, "add-issue-comment", url.Values{"reference": {ref}}, content)
		if err != nil {
			return err
		}
		return emit(cmd, body)
	},
}

var issueGetQueryDescriptionCmd = &cobra.Command{
	Use:   "get-query-description",
	Short: "Get the OneDev issue query DSL description (DSL for `--query` of `issue list`)",
	Long: `Get the OneDev issue query DSL description so you know what syntax
'tod issue list --query' accepts (operators, ordering, fuzzy matching, the
set of supported field/criteria keys, etc.).

The description is fetched from the OneDev server endpoint
/~api/tod/get-issue-query-description, which returns the canonical issue
query syntax reference for this server.`,
	Args: cobra.NoArgs,
	RunE: func(cmd *cobra.Command, args []string) error {
		body, err := apiGetBytes("get-issue-query-description", nil)
		if err != nil {
			return err
		}
		return emit(cmd, body)
	},
}

var issueGetValidFieldsCmd = &cobra.Command{
	Use:   "get-valid-fields",
	Short: "Get valid issue fields, allowed values, and creation requirements",
	Long: `Get issue field names and values accepted by --field for
'tod issue create', 'tod issue edit', and 'tod issue change-state'.

Uses --project or the project inferred from the checkout. In project context,
each editable field includes requiredOnCreate, which is true when issue
creation always needs an explicit value. Outside a checkout, omit --project
for the server-wide field list.

The description is fetched from the OneDev server endpoint
/~api/tod/get-valid-issue-fields.`,
	Args: cobra.NoArgs,
	RunE: func(cmd *cobra.Command, args []string) error {
		project, err := projectFor(cmd)
		if err != nil {
			return err
		}
		body, err := apiGetBytes("get-valid-issue-fields", url.Values{"project": {project}})
		if err != nil {
			return err
		}
		return emit(cmd, body)
	},
}

var issueGetValidLinksCmd = &cobra.Command{
	Use:   "get-valid-links",
	Short: "Get valid issue link names",
	Long: `Get valid issue link names for this OneDev server. Use this to
discover which link names are accepted as the <link-name> argument when
running 'tod issue link' or 'tod issue unlink'.

The description is fetched from the OneDev server endpoint
/~api/tod/get-valid-issue-links.`,
	Args: cobra.NoArgs,
	RunE: func(cmd *cobra.Command, args []string) error {
		body, err := apiGetBytes("get-valid-issue-links", nil)
		if err != nil {
			return err
		}
		return emit(cmd, body)
	},
}

var issueCurrentReferenceCmd = &cobra.Command{
	Use:           "current-reference",
	Short:         "Print the issue number inferred from the current branch",
	SilenceErrors: true,
	Long: `Print the issue number inferred from the current git branch in the
working directory.

A current issue number exists when the current branch matches a pattern of
the form '[<optional-prefix>/]issue-<number>[-<optional-suffix>]'. In that
case the number is printed. If no issue number can be inferred, the command
prints an error and exits non-zero.`,
	Args: cobra.NoArgs,
	RunE: func(cmd *cobra.Command, args []string) error {
		wd := workingDirOf(cmd)
		branch, err := currentBranch(wd)
		if err != nil {
			return currentReferenceError(cmd, err)
		}
		if branch == "" {
			return currentReferenceError(cmd, fmt.Errorf("could not detect current branch (detached HEAD)"))
		}
		matches := issueBranchPattern.FindStringSubmatch(branch)
		if len(matches) < 2 {
			return currentReferenceError(cmd, fmt.Errorf("could not infer issue number from current branch %q", branch))
		}
		fmt.Println(matches[1])
		return nil
	},
}

var issueCreateBranchCmd = &cobra.Command{
	Use:   "create-branch <issue-reference>",
	Short: "Create the issue branch on the server if it does not exist",
	Args:  cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		ref, err := referenceFor(cmd, args[0])
		if err != nil {
			return err
		}
		baseRevision, _ := cmd.Flags().GetString("from")
		branch, err := ensureIssueBranch(ref, baseRevision)
		if err != nil {
			return err
		}
		_, err = fmt.Fprintln(cmd.OutOrStdout(), branch)
		return err
	},
}

type issueCheckoutResult struct {
	Project   string `json:"project"`
	Reference string `json:"reference"`
	Branch    string `json:"branch"`
	Error     string `json:"error,omitempty"`
}

var issueCheckoutCmd = &cobra.Command{
	Use:   "checkout <issue-reference>",
	Short: "Check out the issue branch, creating it on the server if needed",
	Args:  cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		wd := workingDirOf(cmd)
		baseRevision, _ := cmd.Flags().GetString("from")
		forWrite, _ := cmd.Flags().GetBool("for-write")
		logger := cliLogger(cmd, "[checkout] ")
		result, err := checkoutIssue(wd, args[0], baseRevision, forWrite, logger)
		if err != nil {
			err = fmt.Errorf("failed to check out issue: %w", err)
		}
		if result != nil && wantsJSON(cmd) {
			if err != nil {
				result.Error = err.Error()
			}
			return writeJSONResult(cmd, result, err)
		}
		if err != nil {
			return err
		}
		fmt.Fprintf(cmd.OutOrStdout(), "Checked out issue %s on branch %s\n", args[0], result.Branch)
		return nil
	},
}

var issueLogWorkCmd = &cobra.Command{
	Use:   "log-work <issue-reference> <hours>",
	Short: "Log spent time against an issue",
	Args:  cobra.ExactArgs(2),
	RunE: func(cmd *cobra.Command, args []string) error {
		var hours int
		if _, err := fmt.Sscanf(args[1], "%d", &hours); err != nil || hours <= 0 {
			return fmt.Errorf("<hours> must be a positive integer")
		}

		comment, err := readMarkdownFlag(cmd, "comment")
		if err != nil {
			return err
		}

		ref, err := referenceFor(cmd, args[0])
		if err != nil {
			return err
		}

		body, err := postText("log-work", url.Values{
			"reference":  {ref},
			"spentHours": {fmt.Sprintf("%d", hours)},
		}, comment)
		if err != nil {
			return err
		}
		return emit(cmd, body)
	},
}

func initIssueCommands() {
	issueCmd.PersistentFlags().String("working-dir", "", "Working directory used to infer the OneDev project (defaults to current directory)")

	issueListCmd.Flags().String("project", "", "Project to query issues in (defaults to current project, or all accessible projects outside a checkout)")
	issueListCmd.Flags().String("query", "", "OneDev issue query string (run 'tod issue get-query-description' for the supported query DSL)")
	issueListCmd.Flags().Int("offset", 0, "start position for the query (optional, defaults to 0)")
	issueListCmd.Flags().Int("count", DefaultQueryCount, fmt.Sprintf("number of issues to return (optional, defaults to %d, max %d)", DefaultQueryCount, MaxQueryCount))

	issueCreateCmd.Flags().String("description", "", "Issue description")
	issueCreateCmd.Flags().String("description-file", "", "Read the Markdown description from a file (use - for stdin); cannot be combined with --description")
	issueCreateCmd.Flags().String("project", "", "Project to create issue in (defaults to current project; required outside a checkout)")
	issueCreateCmd.Flags().StringArray("field", nil, "Custom field in form key=value (repeatable; JSON values are parsed; run 'tod issue get-valid-fields' for required fields and allowed values)")
	issueCreateCmd.Flags().StringArray("iteration", nil, "Iteration name to assign (repeatable)")
	issueCreateCmd.Flags().Float64("own-estimated-time", 0, "Estimated time in hours for this issue only (not including linked issues)")
	issueCreateCmd.Flags().Bool("confidential", false, "whether the issue is confidential")

	issueEditCmd.Flags().String("title", "", "New issue title")
	issueEditCmd.Flags().String("description", "", "New issue description")
	issueEditCmd.Flags().String("description-file", "", "Read the Markdown description from a file (use - for stdin); cannot be combined with --description")
	issueEditCmd.Flags().StringArray("field", nil, "Field to update in form key=value (repeatable; JSON values are parsed; run 'tod issue get-valid-fields' for valid field names and values)")
	issueEditCmd.Flags().StringArray("iteration", nil, "Iteration name to assign (repeatable)")
	issueEditCmd.Flags().Float64("own-estimated-time", 0, "Estimated time in hours for this issue only (not including linked issues)")
	issueEditCmd.Flags().Bool("confidential", false, "Whether the issue is confidential")

	issueChangeStateCmd.Flags().String("comment", "", "Optional Markdown comment for the state change")
	issueChangeStateCmd.Flags().String("comment-file", "", "Read the Markdown comment from a file (use - for stdin); cannot be combined with --comment")
	issueChangeStateCmd.Flags().StringArray("field", nil, "Additional state-specific field in form key=value (repeatable; run 'tod issue get-valid-fields' for valid field names and values)")

	issueLogWorkCmd.Flags().String("comment", "", "Optional Markdown comment for the work log entry")
	issueLogWorkCmd.Flags().String("comment-file", "", "Read the Markdown comment from a file (use - for stdin); cannot be combined with --comment")
	issueAddCommentCmd.Flags().String("file", "", "Read the Markdown comment from a file (use - for stdin) instead of <content>")
	for _, cmd := range []*cobra.Command{issueCreateBranchCmd, issueCheckoutCmd} {
		cmd.Flags().String("from", "", "Branch, tag, or commit to start from if the issue branch does not exist")
	}
	issueCheckoutCmd.Flags().Bool("json", false, "Print the project, issue reference and branch as JSON")
	issueCheckoutCmd.Flags().Bool("for-write", false, "Require write permission in the issue project")
	issueGetValidFieldsCmd.Flags().String("project", "", "Project to inspect (defaults to current project, or all fields outside a checkout)")

	addAttachmentFlag(issueCreateCmd, issueEditCmd, issueAddCommentCmd, issueEditCommentCmd)
	addJSONCommands(issueCmd,
		issueListCmd,
		issueGetCmd,
		issueGetCommentsCmd,
		issueCreateCmd,
		issueEditCmd,
		issueChangeStateCmd,
		issueLinkCmd,
		issueAddCommentCmd,
		issueEditCommentCmd,
		issueLogWorkCmd,
		issueGetValidFieldsCmd,
		issueGetValidLinksCmd,
	)
	issueCmd.AddCommand(
		issueUnlinkCmd,
		issueCreateBranchCmd,
		issueCheckoutCmd,
		issueCurrentReferenceCmd,
		issueGetQueryDescriptionCmd,
	)
}
