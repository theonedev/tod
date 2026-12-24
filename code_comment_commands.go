package main

import (
	"fmt"
	"net/url"
	"strconv"

	"github.com/spf13/cobra"
)

var codeCommentCmd = &cobra.Command{
	Use:   "code-comment",
	Short: "Read and respond to standalone and pull request code comments",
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
		emit(body)
		return nil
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
		body, err := postComment(cmd, "add-code-comment-reply", url.Values{
			"commentId": {commentId},
		}, content)
		if err != nil {
			return err
		}
		emit(body)
		return nil
	},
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
	emit(body)
	return nil
}

func parseCommentId(raw string) (string, error) {
	if id, err := strconv.ParseInt(raw, 10, 64); err != nil || id <= 0 {
		return "", fmt.Errorf("<comment-id> must be a positive integer")
	}
	return raw, nil
}

func initCodeCommentCommands() {
	addAttachmentFlag(codeCommentAddReplyCmd)
	codeCommentAddReplyCmd.Flags().String("file", "", "Read the Markdown reply from a file (use - for stdin) instead of <content>")

	codeCommentCmd.AddCommand(
		codeCommentGetCmd,
		codeCommentAddReplyCmd,
		codeCommentResolveCmd,
		codeCommentUnresolveCmd,
	)
}
