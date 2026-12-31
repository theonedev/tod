package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"
)

const (
	// DefaultQueryCount is the default page size for list endpoints.
	DefaultQueryCount = 25
	// MaxQueryCount is the upper bound enforced by the OneDev server.
	MaxQueryCount = 100
)

// todAPIURL omits empty optional parameters so the server can apply its defaults.
func todAPIURL(endpointSuffix string, query url.Values) string {
	params := url.Values{}
	for name, values := range query {
		for _, value := range values {
			if value != "" {
				params.Add(name, value)
			}
		}
	}
	apiURL := config.ServerUrl + "/~api/tod/" + endpointSuffix
	if len(params) > 0 {
		apiURL += "?" + params.Encode()
	}
	return apiURL
}

// Entity references sent to the API include a project path or key.
func getEntityData(endpointSuffix, reference string) ([]byte, error) {
	return apiGetBytes(endpointSuffix, url.Values{"reference": {reference}})
}

// queryEntities runs a paginated query against an
// `/~api/tod/<endpointSuffix>` endpoint (query-issues, query-pull-requests, etc.).
func queryEntities(endpointSuffix, project, query string, offset, count int) ([]byte, error) {
	q := url.Values{
		"project": {project},
		"query":   {query},
		"offset":  {fmt.Sprintf("%d", offset)},
		"count":   {fmt.Sprintf("%d", count)},
	}
	return apiGetBytes(endpointSuffix, q)
}

// postJSON sends a POST request with a JSON body to an
// `/~api/tod/<endpointSuffix>` endpoint and returns the raw response.
func postJSON(endpointSuffix string, query url.Values, payload interface{}) ([]byte, error) {
	body, err := json.Marshal(payload)
	if err != nil {
		return nil, fmt.Errorf("failed to marshal payload: %v", err)
	}
	apiURL := todAPIURL(endpointSuffix, query)
	req, err := http.NewRequest("POST", apiURL, strings.NewReader(string(body)))
	if err != nil {
		return nil, fmt.Errorf("failed to create request: %v", err)
	}
	req.Header.Set("Content-Type", "application/json")
	return makeAPICall(req)
}

// postText sends a POST request with a text/plain body to an
// `/~api/tod/<endpointSuffix>` endpoint and returns the raw response.
func postText(endpointSuffix string, query url.Values, body string) ([]byte, error) {
	apiURL := todAPIURL(endpointSuffix, query)
	req, err := http.NewRequest("POST", apiURL, strings.NewReader(body))
	if err != nil {
		return nil, fmt.Errorf("failed to create request: %v", err)
	}
	req.Header.Set("Content-Type", "text/plain")
	return makeAPICall(req)
}

// apiGetBytes performs an authenticated GET against a tod endpoint.
func apiGetBytes(endpointSuffix string, query url.Values) ([]byte, error) {
	apiURL := todAPIURL(endpointSuffix, query)
	req, err := http.NewRequest("GET", apiURL, nil)
	if err != nil {
		return nil, fmt.Errorf("failed to create request: %v", err)
	}
	switch endpointSuffix {
	case "get-pull-request", "get-pull-request-stack", "get-pull-request-rebase-plan":
		return readPublishedHeads(req, 10*time.Second, time.Second)
	default:
		return makeAPICall(req)
	}
}

// A push can become visible to Git before the corresponding PR update is recorded.
// Share the deadline across pending members, and only retry these three reads.
func readPublishedHeads(req *http.Request, timeout, interval time.Duration) ([]byte, error) {
	deadline := time.Now().Add(timeout)
	var pending []string
	ctx, cancel := context.WithDeadline(req.Context(), deadline)
	defer cancel()
poll:
	for {
		data, err := makeAPICall(req)
		if len(pending) > 0 && ctx.Err() != nil {
			break
		}
		response, ok := err.(*apiError)
		if !ok || response.status != http.StatusConflict {
			return data, err
		}
		var problem struct{ Code, Reference, Branch string }
		if json.Unmarshal(response.body, &problem) != nil || problem.Code != "PENDING_PR_UPDATE" {
			return nil, err
		}
		label := fmt.Sprintf("%s (%s)", problem.Reference, problem.Branch)
		if len(pending) == 0 || pending[len(pending)-1] != label {
			pending = append(pending, label)
		}
		select {
		case <-ctx.Done():
			break poll
		case <-time.After(interval):
			req = req.WithContext(ctx)
		}
	}
	return nil, fmt.Errorf("PENDING_PR_UPDATE for %s. Retry when OneDev has recorded the updates", strings.Join(pending, ", "))
}

// apiPostBytes performs an authenticated POST against a tod endpoint with no
// request body. Use this for state-changing endpoints whose inputs all fit in
// query parameters.
func apiPostBytes(endpointSuffix string, query url.Values) ([]byte, error) {
	apiURL := todAPIURL(endpointSuffix, query)
	req, err := http.NewRequest("POST", apiURL, nil)
	if err != nil {
		return nil, fmt.Errorf("failed to create request: %v", err)
	}
	return makeAPICall(req)
}

// apiGetAbsolute performs an authenticated GET against an absolute URL (not
// prefixed with the tod path). Used for raw file downloads and patches.
func apiGetAbsolute(absoluteURL string) ([]byte, error) {
	req, err := http.NewRequest("GET", absoluteURL, nil)
	if err != nil {
		return nil, fmt.Errorf("failed to create request: %v", err)
	}
	return makeAPICall(req)
}

func getBuildDetail(reference string) (map[string]interface{}, error) {
	data, err := getEntityData("get-build", reference)
	if err != nil {
		return nil, err
	}
	var build map[string]interface{}
	if err := json.Unmarshal(data, &build); err != nil {
		return nil, fmt.Errorf("failed to parse build response: %v", err)
	}
	return build, nil
}

func getPullRequestDetail(reference string, forWrite bool) (prDetail, error) {
	var pr prDetail
	query := url.Values{
		"reference": {reference},
	}
	if forWrite {
		query.Set("forWrite", "true")
	}
	data, err := apiGetBytes("get-pull-request", query)
	if err != nil {
		return pr, err
	}
	if err := json.Unmarshal(data, &pr); err != nil {
		return pr, fmt.Errorf("failed to parse pull request response: %w", err)
	}
	return pr, nil
}

func getIssueDetailForCheckout(reference string, forWrite bool) (map[string]interface{}, error) {
	data, err := apiGetBytes("get-issue", url.Values{
		"forWrite":  {fmt.Sprintf("%t", forWrite)},
		"reference": {reference},
	})
	if err != nil {
		return nil, err
	}
	var issue map[string]interface{}
	if err := json.Unmarshal(data, &issue); err != nil {
		return nil, fmt.Errorf("failed to parse issue response: %v", err)
	}
	return issue, nil
}

func ensureIssueBranch(reference, baseRevision string) (string, error) {
	body, err := apiPostBytes("ensure-issue-branch", url.Values{
		"reference":    {reference},
		"baseRevision": {baseRevision},
	})
	if err != nil {
		return "", err
	}
	branch := strings.TrimSpace(string(body))
	if branch == "" {
		return "", fmt.Errorf("ensure-issue-branch returned empty branch name")
	}
	return branch, nil
}

// parseFieldValue interprets a CLI `--field key=value` value. Numeric,
// boolean, null, array, and object JSON literals are preserved; everything
// else is treated as a raw string.
func parseFieldValue(raw string) interface{} {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return raw
	}
	if trimmed == "true" || trimmed == "false" || trimmed == "null" ||
		strings.HasPrefix(trimmed, "{") || strings.HasPrefix(trimmed, "[") ||
		strings.HasPrefix(trimmed, "\"") ||
		looksNumeric(trimmed) {
		var parsed interface{}
		if err := json.Unmarshal([]byte(trimmed), &parsed); err == nil {
			return parsed
		}
	}
	return raw
}

func looksNumeric(s string) bool {
	if s == "" {
		return false
	}
	for i, r := range s {
		if i == 0 && (r == '-' || r == '+') {
			continue
		}
		if r == '.' || r == 'e' || r == 'E' || r == '+' || r == '-' {
			continue
		}
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

// collectFieldFlags parses repeated --field key=value flags into a map. If
// the same key is provided more than once the values are collected into a
// JSON array.
func collectFieldFlags(fields []string) (map[string]interface{}, error) {
	result := make(map[string]interface{})
	for _, entry := range fields {
		idx := strings.Index(entry, "=")
		if idx <= 0 {
			return nil, fmt.Errorf("invalid --field value %q: expected key=value", entry)
		}
		key := strings.TrimSpace(entry[:idx])
		if key == "" {
			return nil, fmt.Errorf("invalid --field value %q: key is empty", entry)
		}
		val := parseFieldValue(entry[idx+1:])
		if existing, ok := result[key]; ok {
			if arr, ok := existing.([]interface{}); ok {
				result[key] = append(arr, val)
			} else {
				result[key] = []interface{}{existing, val}
			}
		} else {
			result[key] = val
		}
	}
	return result, nil
}
