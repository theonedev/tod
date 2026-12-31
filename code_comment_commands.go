package main

import (
	"fmt"
	"net/http"
	"net/url"
	"strconv"

	"github.com/spf13/cobra"
)

var codeCommentCmd = &cobra.Command{
	Use:   "code-comment",
	Short: "Read and manage standalone and pull request code comments",
}

var codeCommentGetCmd = &cobra.Command{
	Use:   "get <comment-id>",
	Short: "Get a published code comment with its original commit, file path, line range and replies",
	Args:  cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		commentId, err := parseCommentId(args[0])
		if err != nil {
			return err
		}
		body, err := apiGetBytes("get-code-comment", url.Values{"commentId": {commentId}})
		if err != nil {
			return err
		}
		return emit(cmd, body)
	},
}

var codeCommentAddReplyCmd = &cobra.Command{
	Use:   "add-reply <comment-id> [content]",
	Short: "Add a Markdown reply to a code comment",
	Args:  markdownContentArgs("file"),
	RunE: func(cmd *cobra.Command, args []string) error {
		commentId, err := parseCommentId(args[0])
		if err != nil {
			return err
		}
		content, err := readMarkdownContent(cmd, args, "file")
		if err != nil {
			return err
		}
		query := url.Values{"commentId": {commentId}}
		if draft, _ := cmd.Flags().GetBool("draft"); draft {
			query.Set("draft", "true")
		}
		body, err := postComment(cmd, "add-code-comment-reply", query, content)
		if err != nil {
			return err
		}
		return emit(cmd, body)
	},
}

var codeCommentDeleteCmd = &cobra.Command{
	Use:   "delete <comment-id> [comment-id...]",
	Short: "Delete one or more code comments and all their replies",
	Args:  cobra.MinimumNArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		return deleteCodeCommentResources("code-comments", "comment-id", args)
	},
}

var codeCommentDeleteReplyCmd = &cobra.Command{
	Use:   "delete-reply <reply-id> [reply-id...]",
	Short: "Delete one or more replies by ID, keeping their parent comments intact",
	Args:  cobra.MinimumNArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		return deleteCodeCommentResources("code-comment-replies", "reply-id", args)
	},
}

func deleteCodeCommentResources(resource, idArg string, args []string) error {
	ids := make([]string, 0, len(args))
	seen := make(map[string]bool)
	for _, raw := range args {
		id, err := parsePositiveID(raw, idArg)
		if err != nil {
			return fmt.Errorf("%w, got %q", err, raw)
		}
		if !seen[id] {
			ids = append(ids, id)
			seen[id] = true
		}
	}
	for i, id := range ids {
		req, err := http.NewRequest(http.MethodDelete, config.ServerUrl+"/~api/"+resource+"/"+id, nil)
		if err != nil {
			return err
		}
		if _, err := makeAPICall(req); err != nil {
			return fmt.Errorf("deleted %d of %d, failed at %s %s: %w", i, len(ids), idArg, id, err)
		}
	}
	return nil
}

var codeCommentResolveCmd = &cobra.Command{
	Use:   "resolve <comment-id>",
	Short: "Mark a code comment as resolved",
	Args:  cobra.ExactArgs(1),
	RunE:  changeCodeCommentStatus,
}

var codeCommentUnresolveCmd = &cobra.Command{
	Use:   "unresolve <comment-id>",
	Short: "Mark a code comment as unresolved",
	Args:  cobra.ExactArgs(1),
	RunE:  changeCodeCommentStatus,
}

func changeCodeCommentStatus(cmd *cobra.Command, args []string) error {
	commentId, err := parseCommentId(args[0])
	if err != nil {
		return err
	}
	body, err := apiPostBytes(cmd.Name()+"-code-comment", url.Values{
		"commentId": {commentId},
	})
	if err != nil {
		return err
	}
	return emit(cmd, body)
}

func parseCommentId(raw string) (string, error) {
	return parsePositiveID(raw, "comment-id")
}

func parsePositiveID(raw, arg string) (string, error) {
	id, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || id <= 0 {
		return "", fmt.Errorf("<%s> must be a positive integer", arg)
	}
	return strconv.FormatInt(id, 10), nil
}

func initCodeCommentCommands() {
	addAttachmentFlag(codeCommentAddReplyCmd)
	codeCommentAddReplyCmd.Flags().Bool("draft", false, "Save a private reply on a pull request for tod pr publish-drafts")
	codeCommentAddReplyCmd.Flags().String("file", "", "Read the Markdown reply from a file (use - for stdin) instead of <content>")

	addJSONCommands(codeCommentCmd,
		codeCommentGetCmd,
		codeCommentAddReplyCmd,
		codeCommentResolveCmd,
		codeCommentUnresolveCmd,
	)
	codeCommentCmd.AddCommand(
		codeCommentDeleteCmd,
		codeCommentDeleteReplyCmd,
	)
}
