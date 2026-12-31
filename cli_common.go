package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"regexp"
	"strings"

	"github.com/spf13/cobra"
)

func markdownContentArgs(fileFlag string) cobra.PositionalArgs {
	return func(cmd *cobra.Command, args []string) error {
		if err := cobra.RangeArgs(1, 2)(cmd, args); err != nil {
			return err
		}
		if cmd.Flags().Changed(fileFlag) {
			if len(args) == 2 {
				return fmt.Errorf("<content> and --%s cannot be used together", fileFlag)
			}
			return nil
		}
		if len(args) == 1 && cmd.Flags().Changed("attach") {
			return nil
		}
		if len(args) != 2 {
			return fmt.Errorf("<content> or --%s is required", fileFlag)
		}
		if strings.TrimSpace(args[1]) == "" {
			return fmt.Errorf("<content> must not be empty")
		}
		return nil
	}
}

func readMarkdownContent(cmd *cobra.Command, args []string, fileFlag string) (string, error) {
	if len(args) == 1 && !cmd.Flags().Changed(fileFlag) && cmd.Flags().Changed("attach") {
		return "", nil
	}
	var content string
	if len(args) == 2 {
		content = args[1]
	}
	content, err := readMarkdown(cmd, content, fileFlag)
	if err != nil {
		return "", err
	}
	if strings.TrimSpace(content) == "" {
		return "", fmt.Errorf("<content> must not be empty")
	}
	return content, nil
}

func readMarkdownFlag(cmd *cobra.Command, inlineFlag string) (string, error) {
	fileFlag := inlineFlag + "-file"
	if cmd.Flags().Changed(inlineFlag) && cmd.Flags().Changed(fileFlag) {
		return "", fmt.Errorf("--%s and --%s cannot be used together", inlineFlag, fileFlag)
	}
	content, _ := cmd.Flags().GetString(inlineFlag)
	return readMarkdown(cmd, content, fileFlag)
}

// readMarkdown preserves the content exactly, including whitespace and newlines.
func readMarkdown(cmd *cobra.Command, content, fileFlag string) (string, error) {
	if !cmd.Flags().Changed(fileFlag) {
		return content, nil
	}
	path, _ := cmd.Flags().GetString(fileFlag)
	if path == "" {
		return "", fmt.Errorf("--%s must not be empty", fileFlag)
	}
	if path == "-" {
		data, err := io.ReadAll(cmd.InOrStdin())
		if err != nil {
			return "", fmt.Errorf("failed to read Markdown from stdin: %w", err)
		}
		return string(data), nil
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return "", fmt.Errorf("failed to read Markdown file %q: %w", path, err)
	}
	return string(data), nil
}

// cliLogger returns a stderr-backed logger used by CLI subcommands so that
// stdout remains clean for the raw API payloads the commands print.
func cliLogger(cmd *cobra.Command, prefix string) *log.Logger {
	return log.New(cmd.ErrOrStderr(), prefix, log.LstdFlags)
}

// workingDirOf reads the persistent --working-dir flag, falling back to ".".
func workingDirOf(cmd *cobra.Command) string {
	if wd, err := cmd.Flags().GetString("working-dir"); err == nil && wd != "" {
		return wd
	}
	return "."
}

// Explicit project flags take precedence over the checkout.
func projectFor(cmd *cobra.Command) (string, error) {
	if project, _ := cmd.Flags().GetString("project"); project != "" {
		return project, nil
	}
	return currentProjectFor(cmd)
}

func requireProjectFor(cmd *cobra.Command) (string, error) {
	project, err := projectFor(cmd)
	if err == nil && project == "" {
		return "", fmt.Errorf("--project is required when no current OneDev project can be inferred")
	}
	return project, err
}

// currentProjectFor returns the project inferred from the checkout, if any.
// Missing repository context is allowed; configuration and server errors are not.
func currentProjectFor(cmd *cobra.Command) (string, error) {
	project, err := requireCurrentProjectFor(cmd)
	if errors.Is(err, errNoCurrentProject) {
		return "", nil
	}
	return project, err
}

func requireCurrentProjectFor(cmd *cobra.Command) (string, error) {
	_, project, err := inferProject(workingDirOf(cmd))
	if err != nil {
		return "", err
	}
	return project, nil
}

var shortReference = regexp.MustCompile(`^#?[0-9]+$`)

func qualifyReference(ref, project string) (string, error) {
	if strings.TrimSpace(ref) == "" {
		return "", fmt.Errorf("supply an entity reference")
	}
	if !shortReference.MatchString(ref) {
		return ref, nil
	}
	if project == "" {
		return "", fmt.Errorf("reference %s requires a current project. Supply a qualified reference such as team/app#42 or APP-42", ref)
	}
	return project + "#" + strings.TrimPrefix(ref, "#"), nil
}

func referenceFor(cmd *cobra.Command, ref string) (string, error) {
	var project string
	if shortReference.MatchString(ref) {
		var err error
		project, err = currentProjectFor(cmd)
		if err != nil {
			return "", err
		}
	}
	return qualifyReference(ref, project)
}

func showEntity(cmd *cobra.Command, endpoint, ref string) error {
	ref, err := referenceFor(cmd, ref)
	if err != nil {
		return err
	}
	body, err := getEntityData(endpoint, ref)
	if err != nil {
		return err
	}
	return emit(cmd, body)
}

func listEntities(cmd *cobra.Command, endpoint string) error {
	project, err := projectFor(cmd)
	if err != nil {
		return err
	}
	query, _ := cmd.Flags().GetString("query")
	offset, _ := cmd.Flags().GetInt("offset")
	count, _ := cmd.Flags().GetInt("count")
	body, err := queryEntities(endpoint, project, query, offset, count)
	if err != nil {
		return err
	}
	return emitList(cmd, body, offset, count)
}

// currentReferenceError suppresses usage for runtime derivation failures while
// preserving usage output for argument validation errors handled before RunE.
func currentReferenceError(cmd *cobra.Command, err error) error {
	cmd.SilenceUsage = true
	return err
}

func suppressUsageForRunErrors(command *cobra.Command) {
	if command.RunE != nil {
		runE := command.RunE
		command.RunE = func(cmd *cobra.Command, args []string) error {
			err := runE(cmd, args)
			if err != nil {
				cmd.SilenceUsage = true
				cmd.SilenceErrors = true
			}
			return err
		}
	}

	for _, child := range command.Commands() {
		suppressUsageForRunErrors(child)
	}
}

// addJSONCommands registers commands whose normal result is already JSON.
// Scripts can request --json explicitly without changing the server payload.
func addJSONCommands(parent *cobra.Command, commands ...*cobra.Command) {
	for _, cmd := range commands {
		cmd.Flags().Bool("json", false, "Print JSON (already the default)")
	}
	parent.AddCommand(commands...)
}

func wantsJSON(cmd *cobra.Command) bool {
	enabled, _ := cmd.Flags().GetBool("json")
	return enabled
}

// Keep a partial result available to callers even when the command fails.
func writeJSONResult(cmd *cobra.Command, result any, commandErr error) error {
	if err := json.NewEncoder(cmd.OutOrStdout()).Encode(result); err != nil {
		return err
	}
	return commandErr
}

// emit writes a raw response body to stdout, appending a trailing newline only
// if the server response did not already include one.
func emit(cmd *cobra.Command, body []byte) error {
	if len(body) == 0 {
		return nil
	}
	out := cmd.OutOrStdout()
	if _, err := out.Write(body); err != nil {
		return err
	}
	if body[len(body)-1] != '\n' {
		_, err := fmt.Fprintln(out)
		return err
	}
	return nil
}

// emitList preserves the raw response and prints a pagination hint for full pages.
func emitList(cmd *cobra.Command, body []byte, offset, count int) error {
	if err := emit(cmd, body); err != nil {
		return err
	}
	if count > 0 {
		var items []json.RawMessage
		if err := json.Unmarshal(body, &items); err == nil && len(items) == count {
			cmd.PrintErrf("Showing %d results; more may exist. Use --offset %d to continue.\n", len(items), offset+len(items))
		}
	}
	return nil
}
