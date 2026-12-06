package main

import (
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"

	"github.com/spf13/cobra"
)

var buildCmd = &cobra.Command{
	Use:   "build",
	Short: "Interact with OneDev builds",
}

var buildListCmd = &cobra.Command{
	Use:   "list",
	Short: "Query builds in a project, or across projects outside a checkout",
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
		body, err := queryEntities("query-builds", project, currentProject, query, offset, count)
		if err != nil {
			return err
		}
		emitList(cmd, body, offset, count)
		return nil
	},
}

var buildGetCmd = &cobra.Command{
	Use:   "get <build-reference>",
	Short: "Get detail information of a single build",
	Args:  cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		currentProject, err := currentProjectFor(cmd)
		if err != nil {
			return err
		}
		body, err := getEntityData("get-build", args[0], currentProject)
		if err != nil {
			return err
		}
		emit(body)
		return nil
	},
}

var buildCancelCmd = &cobra.Command{
	Use:   "cancel <build-reference>",
	Short: "Request cancellation of an unfinished build",
	Args:  cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		currentProject, err := currentProjectFor(cmd)
		if err != nil {
			return err
		}
		body, err := apiPostBytes("cancel-build", url.Values{
			"currentProject": {currentProject},
			"reference":      {args[0]},
		})
		if err != nil {
			return err
		}
		emit(body)
		return nil
	},
}

var buildGetLogCmd = &cobra.Command{
	Use:   "get-log <build-reference>",
	Short: "Get the log for a build",
	Args:  cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		currentProject, err := currentProjectFor(cmd)
		if err != nil {
			return err
		}
		info, err := getBuildDetail(args[0], currentProject)
		if err != nil {
			return err
		}
		projectId := int64(info["projectId"].(float64))
		buildNumber := int64(info["number"].(float64))
		logURL := fmt.Sprintf("%s/~downloads/projects/%d/builds/%d/log", config.ServerUrl, projectId, buildNumber)
		body, err := apiGetAbsolute(logURL)
		if err != nil {
			return err
		}
		emit(body)
		return nil
	},
}

var buildGetCodeProblemsCmd = &cobra.Command{
	Use:   "get-code-problems <build-reference> <report-name> <severity-level>",
	Short: "Get code problems reported in a build",
	Long: `Get code problems reported in a build.

The command returns found code problems for a build with or higher than the
specified severity. Severity level expects one value of CRITICAL, HIGH,
MEDIUM, or LOW.`,
	Args: cobra.ExactArgs(3),
	RunE: func(cmd *cobra.Command, args []string) error {
		currentProject, err := currentProjectFor(cmd)
		if err != nil {
			return err
		}
		body, err := apiGetBytes("get-build-code-problems", url.Values{
			"currentProject": {currentProject},
			"reference":      {args[0]},
			"reportName":     {args[1]},
			"severityLevel":  {args[2]},
		})
		if err != nil {
			return err
		}
		emit(body)
		return nil
	},
}

var buildGetUnitTestReportCmd = &cobra.Command{
	Use:   "get-unit-test-report <build-reference> <report-name>",
	Short: "Get a unit test report or one of its artifacts from a build",
	Long: `Get a unit test report from a build.

When --artifact is specified, the requested report artifact is downloaded
instead of returning the report data.`,
	Args: cobra.ExactArgs(2),
	RunE: func(cmd *cobra.Command, args []string) error {
		currentProject, err := currentProjectFor(cmd)
		if err != nil {
			return err
		}
		artifact, _ := cmd.Flags().GetString("artifact")
		body, err := getBuildUnitTestReport(args[0], currentProject, args[1], artifact)
		if err != nil {
			return err
		}
		emit(body)
		return nil
	},
}

func getBuildUnitTestReport(reference, currentProject, reportName, artifact string) ([]byte, error) {
	query := url.Values{
		"currentProject": {currentProject},
		"reference":      {reference},
		"reportName":     {reportName},
	}
	if artifact != "" {
		query.Set("artifactPath", artifact)
	}
	return apiGetBytes("get-build-unit-test-report", query)
}

var buildGetChangesSinceSuccessCmd = &cobra.Command{
	Use:   "get-changes-since-success <build-reference>",
	Short: "Get file changes since the previous successful similar build",
	Args:  cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		currentProject, err := currentProjectFor(cmd)
		if err != nil {
			return err
		}
		build, err := getBuildDetail(args[0], currentProject)
		if err != nil {
			return err
		}
		previousBody, err := apiGetBytes("get-previous-successful-similar-build", url.Values{
			"currentProject": {currentProject},
			"reference":      {args[0]},
		})
		if err != nil {
			return err
		}
		var previous map[string]interface{}
		if err := json.Unmarshal(previousBody, &previous); err != nil {
			return fmt.Errorf("failed to parse previous build response: %v", err)
		}
		projectId := int(build["projectId"].(float64))
		patchURL := fmt.Sprintf("%s/~downloads/projects/%d/patch?%s", config.ServerUrl, projectId, url.Values{
			"old-commit": {previous["commitHash"].(string)},
			"new-commit": {build["commitHash"].(string)},
		}.Encode())
		body, err := apiGetAbsolute(patchURL)
		if err != nil {
			return err
		}
		emit(body)
		return nil
	},
}

var buildRunCmd = &cobra.Command{
	Use:   "run <job-name>",
	Short: "Run a CI/CD job against a branch, tag, or local changes",
	Long: `Run a CI/CD job in a OneDev project.
Exactly one of --branch, --tag, or --local must be specified.
Use --project to run against a branch or tag without a local checkout.

When --local is given, your local changes are stashed and pushed to a
temporal ref so the server can execute the job against them without
requiring a commit/push.`,
	Args: cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		return runBuildJobCommand(cmd, args)
	},
}

var buildGetSpecSchemaCmd = &cobra.Command{
	Use:   "get-spec-schema",
	Short: "Get schema of OneDev build spec in YAML",
	Args:  cobra.NoArgs,
	RunE: func(cmd *cobra.Command, args []string) error {
		req, err := http.NewRequest("GET", config.ServerUrl+"/~api/build-spec-schema.yml", nil)
		if err != nil {
			return err
		}
		body, err := makeAPICall(req)
		if err != nil {
			return err
		}
		emit(body)
		return nil
	},
}

var buildGetQueryDescriptionCmd = &cobra.Command{
	Use:   "get-query-description",
	Short: "Get the OneDev build query DSL description (DSL for `--query` of `build list`)",
	Long: `Get the OneDev build query DSL description so you know what syntax
'tod build list --query' accepts (operators, ordering, fuzzy matching, the
set of supported field/criteria keys, etc.).

The description is fetched from the OneDev server endpoint
/~api/tod/get-build-query-description, which returns the canonical build
query syntax reference for this server.`,
	Args: cobra.NoArgs,
	RunE: func(cmd *cobra.Command, args []string) error {
		body, err := apiGetBytes("get-build-query-description", nil)
		if err != nil {
			return err
		}
		emit(body)
		return nil
	},
}

var buildCheckSpecCmd = &cobra.Command{
	Use:   "check-spec",
	Short: "Validate and upgrade .onedev-buildspec.yml in the working directory",
	Args:  cobra.NoArgs,
	RunE: func(cmd *cobra.Command, args []string) error {
		return runBuildspecCheckCommand(cmd, cliLogger("[build] "))
	},
}

type ParamMap map[string][]string

func (p ParamMap) String() string {
	str := "{"
	for key, values := range p {
		str += fmt.Sprintf("%s: %v, ", key, values)
	}
	str += "}"
	return str
}

func (p ParamMap) Set(value string) error {
	parts := strings.Split(value, "=")
	if len(parts) != 2 {
		return fmt.Errorf("invalid parameter format (expected key=value): %s", value)
	}

	key := strings.TrimSpace(parts[0])
	val := strings.TrimSpace(parts[1])

	if len(key) == 0 {
		return fmt.Errorf("parameter key cannot be empty: %s", value)
	}

	if len(val) == 0 {
		return fmt.Errorf("parameter value cannot be empty: %s", value)
	}

	if existingValues, exists := p[key]; exists {
		p[key] = append(existingValues, val)
	} else {
		p[key] = []string{val}
	}

	return nil
}

func runBuildJobCommand(cmd *cobra.Command, args []string) error {
	jobName := args[0]
	branch, _ := cmd.Flags().GetString("branch")
	tag, _ := cmd.Flags().GetString("tag")
	local, _ := cmd.Flags().GetBool("local")
	project, _ := cmd.Flags().GetString("project")

	selected := 0
	if branch != "" {
		selected++
	}
	if tag != "" {
		selected++
	}
	if local {
		selected++
	}
	if selected == 0 {
		return fmt.Errorf("one of --branch, --tag, or --local must be specified")
	}
	if selected > 1 {
		return fmt.Errorf("--branch, --tag, and --local are mutually exclusive")
	}
	if local && cmd.Flags().Changed("project") {
		return fmt.Errorf("--project cannot be used with --local; the project is inferred from the local repository")
	}

	params, err := paramsFromFlags(cmd)
	if err != nil {
		return err
	}

	var build map[string]interface{}
	if local {
		logger := cliLogger("[run] ")
		fmt.Println("Collecting local changes...")
		workingDir, err := localBuildWorkingDir(cmd)
		if err != nil {
			return err
		}
		build, err = runLocalJob(jobName, workingDir, params, "Submitted via tod", logger)
		if err != nil {
			return err
		}
	} else {
		currentProject, err := currentProjectFor(cmd)
		if err != nil {
			return err
		}
		if project == "" && currentProject == "" {
			return fmt.Errorf("--project is required when no current OneDev project can be inferred")
		}

		jobMap := map[string]interface{}{
			"jobName": jobName,
			"reason":  "Submitted via tod",
		}
		if branch != "" {
			jobMap["branch"] = branch
		} else {
			jobMap["tag"] = tag
		}
		if len(params) > 0 {
			paramStrings := make([]string, 0)
			for key, values := range params {
				for _, value := range values {
					paramStrings = append(paramStrings, fmt.Sprintf("%s=%s", key, value))
				}
			}
			jobMap["params"] = paramStrings
		}

		fmt.Printf("Running job '%s' against ", jobName)
		if branch != "" {
			fmt.Printf("branch '%s'...\n", branch)
		} else {
			fmt.Printf("tag '%s'...\n", tag)
		}

		build, err = runJob(project, currentProject, jobMap)
		if err != nil {
			return err
		}
	}

	return streamBuild(build)
}

func paramsFromFlags(cmd *cobra.Command) (ParamMap, error) {
	paramArray, err := cmd.Flags().GetStringArray("param")
	if err != nil {
		return nil, fmt.Errorf("failed to get parameters: %v", err)
	}

	params := make(ParamMap)
	for _, paramStr := range paramArray {
		if err := params.Set(paramStr); err != nil {
			return nil, fmt.Errorf("failed to parse parameter: %v", err)
		}
	}
	return params, nil
}

func streamBuild(build map[string]interface{}) error {
	buildId := int(build["id"].(float64))
	buildNumber := int(build["number"].(float64))

	signalChannel := make(chan os.Signal, 1)
	signal.Notify(signalChannel, os.Interrupt, syscall.SIGTERM)

	return streamBuildLog(buildId, buildNumber, signalChannel)
}

func runBuildspecCheckCommand(cmd *cobra.Command, logger *log.Logger) error {
	fmt.Println("Checking build spec...")

	if err := checkBuildSpec(workingDirOf(cmd), logger); err != nil {
		return fmt.Errorf("failed to check build spec: %v", err)
	}

	fmt.Println("Build spec checked successfully.")
	return nil
}

func runJob(project, currentProject string, jobMap map[string]interface{}) (map[string]interface{}, error) {
	body, err := postJSON("run-job", url.Values{
		"project":        {project},
		"currentProject": {currentProject},
	}, jobMap)
	if err != nil {
		return nil, fmt.Errorf("failed to make API call: %v", err)
	}

	var build map[string]interface{}
	if err := json.Unmarshal(body, &build); err != nil {
		return nil, fmt.Errorf("failed to parse JSON response: %v", err)
	}

	return build, nil
}

func runLocalJob(jobName string, workingDir string, params map[string][]string,
	reason string, logger *log.Logger) (map[string]interface{}, error) {

	_, project, err := inferProject(workingDir)
	if err != nil {
		return nil, err
	}

	gitRoot, err := findGitRoot(workingDir)
	if err != nil {
		return nil, fmt.Errorf("failed to find git root directory: %v", err)
	}

	buildSpecFile := filepath.Join(gitRoot, ".onedev-buildspec.yml")
	if _, err := os.Stat(buildSpecFile); os.IsNotExist(err) {
		return nil, fmt.Errorf("build spec not found: %v", err)
	}

	runCommit, err := prepareLocalSnapshot(gitRoot, buildSpecFile, func(submoduleDir, commit string) error {
		relativePath, relativeErr := filepath.Rel(gitRoot, submoduleDir)
		if relativeErr != nil {
			relativePath = submoduleDir
		}
		fmt.Printf("Sending local changes in submodule '%s' to server...\n", relativePath)
		return pushLocalSnapshot(submoduleDir, commit, logger)
	}, logger)
	if err != nil {
		return nil, err
	}

	fmt.Println("Sending local changes to server...")
	if err := pushLocalSnapshotToProject(gitRoot, project, runCommit, logger); err != nil {
		return nil, err
	}

	jobMap := map[string]interface{}{
		"commitHash": runCommit,
		"refName":    todRef,
		"jobName":    jobName,
		"params":     params,
		"reason":     reason,
	}

	return runJob("", project, jobMap)
}

func findGitRoot(workingDir string) (string, error) {
	_, err := exec.LookPath("git")
	if err != nil {
		return "", fmt.Errorf("git executable not found in system path")
	}

	cmd := exec.Command("git", "rev-parse", "--show-toplevel")
	cmd.Dir = workingDir
	output, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("not a git working directory: %s", workingDir)
	}

	gitRoot := strings.TrimSpace(string(output))
	return gitRoot, nil
}

// localBuildWorkingDir keeps an explicit --working-dir intact. Otherwise, a
// local build started inside a submodule is run against the outermost
// superproject so its build spec and submodule changes are collected together.
func localBuildWorkingDir(cmd *cobra.Command) (string, error) {
	workingDir := workingDirOf(cmd)
	if cmd.Flags().Changed("working-dir") {
		return workingDir, nil
	}
	return findMainGitRoot(workingDir)
}

func findMainGitRoot(workingDir string) (string, error) {
	gitRoot, err := findGitRoot(workingDir)
	if err != nil {
		return "", err
	}

	for {
		cmd := exec.Command("git", "rev-parse", "--show-superproject-working-tree")
		cmd.Dir = gitRoot
		output, err := cmd.Output()
		if err != nil {
			return "", fmt.Errorf("failed to find main git working directory from %s: %v", gitRoot, err)
		}

		superprojectRoot := strings.TrimSpace(string(output))
		if superprojectRoot == "" {
			return gitRoot, nil
		}
		gitRoot = superprojectRoot
	}
}

func checkBuildSpec(workingDir string, logger *log.Logger) error {
	gitRoot, err := findGitRoot(workingDir)
	if err != nil {
		return fmt.Errorf("failed to find git root directory: %v", err)
	}

	branchCmd := exec.Command("git", "branch", "--show-current")
	branchCmd.Dir = gitRoot
	branchOutput, err := branchCmd.Output()
	if err != nil {
		return fmt.Errorf("failed to determine current branch: %w", err)
	}
	branch := strings.TrimSpace(string(branchOutput))
	if branch == "" {
		return fmt.Errorf("check-spec requires a checked-out branch (HEAD is detached)")
	}

	_, project, err := inferProject(workingDir)
	if err != nil {
		return err
	}

	buildSpecFile := filepath.Join(gitRoot, ".onedev-buildspec.yml")
	if _, err := os.Stat(buildSpecFile); os.IsNotExist(err) {
		return fmt.Errorf("build spec not found: %v", err)
	}

	buildSpecContent, err := os.ReadFile(buildSpecFile)
	if err != nil {
		return fmt.Errorf("failed to read build spec: %v", err)
	}

	query := url.Values{"project": {project}, "branch": {branch}}
	apiURL := config.ServerUrl + "/~api/tod/check-build-spec?" + query.Encode()

	req, err := http.NewRequest("POST", apiURL, strings.NewReader(string(buildSpecContent)))
	if err != nil {
		return fmt.Errorf("failed to create request: %v", err)
	}

	req.Header.Set("Content-Type", "text/plain")

	body, err := makeAPICall(req)
	if err != nil {
		return fmt.Errorf("failed to make API call: %v", err)
	}

	// Only write the file if the content has changed
	if string(body) != string(buildSpecContent) {
		logger.Printf("Writing updated build spec to file: %s", buildSpecFile)
		err = os.WriteFile(buildSpecFile, body, 0644)
		if err != nil {
			return fmt.Errorf("failed to write updated build spec: %v", err)
		}
	}

	return nil
}

func streamBuildLog(buildId int, buildNumber int, signalChannel <-chan os.Signal) error {
	buildFinished := false
	var mutex sync.Mutex
	targetUrl, err := url.Parse(config.ServerUrl)
	if err != nil {
		return fmt.Errorf("failed to parse server url: %v", err)
	}
	targetUrl.Path = fmt.Sprintf("~api/streaming/build-logs/%d", buildId)

	req, err := http.NewRequest("GET", targetUrl.String(), nil)
	if err != nil {
		return fmt.Errorf("failed to stream build log: %v", err)
	}
	req.Header.Set("Authorization", "Bearer "+config.AccessToken)

	client, err := newHTTPClient(config)
	if err != nil {
		return err
	}
	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("failed to stream build log: %v", err)
	}
	defer resp.Body.Close()

	err = checkResponse(resp)
	if err != nil {
		return fmt.Errorf("failed to stream build log: %v", err)
	}

	go func() {
		<-signalChannel
		mutex.Lock()
		defer mutex.Unlock()
		if !buildFinished {
			fmt.Println("Cancelling build...")
			client, err := newHTTPClient(config)
			if err != nil {
				fmt.Fprintln(os.Stderr, "Failed to cancel build:", err)
				return
			}

			targetUrl := fmt.Sprintf("%s/~api/job-runs/%d", config.ServerUrl, buildId)

			req, err := http.NewRequest("DELETE", targetUrl, nil)
			if err != nil {
				fmt.Fprintln(os.Stderr, "Failed to cancel build:", err)
				return
			}
			req.Header.Set("Authorization", "Bearer "+config.AccessToken)

			resp, err := client.Do(req)
			if err != nil {
				fmt.Fprintln(os.Stderr, "Failed to cancel build:", err)
				return
			}
			defer resp.Body.Close()

			err = checkResponse(resp)
			if err != nil {
				fmt.Fprintln(os.Stderr, "Failed to cancel build:", err)
				os.Exit(1)
			}
		}
	}()

	for {
		var len int32
		err := binary.Read(resp.Body, binary.BigEndian, &len)
		if err != nil {
			return fmt.Errorf("failed to stream build log: %v", err)
		}

		if len > 0 {
			logEntryBytes := make([]byte, len)
			_, err := io.ReadFull(resp.Body, logEntryBytes)
			if err != nil {
				return fmt.Errorf("failed to stream build log: %v", err)
			}

			var logEntry map[string]interface{}
			err = json.Unmarshal(logEntryBytes, &logEntry)
			if err != nil {
				return fmt.Errorf("failed to decode log entry json: %v", err)
			}

			line := ""
			messages := logEntry["messages"].([]interface{})
			for _, messageNode := range messages {
				message := messageNode.(map[string]interface{})["text"].(string)
				styleNode := messageNode.(map[string]interface{})["style"].(map[string]interface{})

				fgColor := styleNode["color"].(string)
				if fgColor != "fg-default" {
					message = wrapWithColor(message, fgColor)
				}

				bgColor := styleNode["backgroundColor"].(string)
				if bgColor != "bg-default" {
					message = wrapWithColor(message, bgColor)
				}

				bold := styleNode["bold"].(bool)
				if bold {
					message = wrapWithBold(message)
				}

				line += message
			}
			fmt.Println(line)
		} else if len < 0 {
			buildStatusBytes := make([]byte, -len)
			_, err := io.ReadFull(resp.Body, buildStatusBytes)
			if err != nil {
				return fmt.Errorf("failed to read build status: %v", err)
			}

			buildStatus := string(buildStatusBytes)

			var message = "Build #" + strconv.Itoa(buildNumber) + " is " + strings.ToLower(buildStatus)
			if buildStatus == "SUCCESSFUL" {
				mutex.Lock()
				buildFinished = true
				mutex.Unlock()
				fmt.Println(wrapWithBold(wrapWithGreen(message)))
				break
			} else if buildStatus == "FAILED" || buildStatus == "CANCELLED" || buildStatus == "TIMED_OUT" {
				mutex.Lock()
				buildFinished = true
				mutex.Unlock()
				fmt.Println(wrapWithBold(wrapWithRed(message)))
				break
			} else {
				fmt.Println(wrapWithBold(message))
			}
		}
	}
	return nil
}

func wrapWithRed(message string) string {
	return fmt.Sprintf("\033[31m%s\033[0m", message)
}

func wrapWithGreen(message string) string {
	return fmt.Sprintf("\033[32m%s\033[0m", message)
}

func wrapWithColor(message, color string) string {
	return fmt.Sprintf("\033[%sm%s\033[0m", color, message)
}

func wrapWithBold(message string) string {
	return fmt.Sprintf("\033[1m%s\033[0m", message)
}

func initBuildCommands() {
	buildCmd.PersistentFlags().String("working-dir", "", "Working directory used to infer the OneDev project (defaults to current directory)")

	buildListCmd.Flags().String("project", "", "Project to query builds in (defaults to current project, or all accessible projects outside a checkout)")
	buildListCmd.Flags().String("query", "", "OneDev build query string (run 'tod build get-query-description' for the supported query DSL)")
	buildListCmd.Flags().Int("offset", 0, "start position for the query (optional, defaults to 0)")
	buildListCmd.Flags().Int("count", DefaultQueryCount, fmt.Sprintf("number of builds to return (optional, defaults to %d, max %d)", DefaultQueryCount, MaxQueryCount))

	buildRunCmd.Flags().String("branch", "", "Branch to run the job against (one of --branch, --tag, or --local is required)")
	buildRunCmd.Flags().String("project", "", "Project to run the job in (defaults to current project; only with --branch or --tag)")
	buildRunCmd.Flags().String("tag", "", "Tag to run the job against (one of --branch, --tag, or --local is required)")
	buildRunCmd.Flags().Bool("local", false, "Run the job against local changes without committing/pushing (one of --branch, --tag, or --local is required)")
	buildRunCmd.Flags().StringArrayP("param", "p", nil, "Job parameter in form key=value (repeatable)")
	buildGetUnitTestReportCmd.Flags().String("artifact", "", "Unit test report artifact path to download instead of report data")

	buildCmd.AddCommand(
		buildListCmd,
		buildGetCmd,
		buildGetLogCmd,
		buildGetCodeProblemsCmd,
		buildGetUnitTestReportCmd,
		buildGetChangesSinceSuccessCmd,
		buildRunCmd,
		buildCancelCmd,
		buildGetSpecSchemaCmd,
		buildCheckSpecCmd,
		buildGetQueryDescriptionCmd,
	)
}
