package command

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ViceMe-AI/cli/internal/api"
	"github.com/ViceMe-AI/cli/internal/output"
)

func validAccessConfig() accessConfig {
	return accessConfig{
		SchemaVersion: 2,
		WorkKey:       "wrk_dagou_tap",
		Region:        "cn",
		APIBaseURL:    "https://api.viceme.cn",
		WebBaseURL:    "https://viceme.cn",
		DisplayName:   "Dagou Tap",
		Features: map[string]accessFeatureConfig{
			"danmaku": {Title: "弹幕", Policy: accessFeaturePolicy{Type: "PUBLIC"}},
		},
		Status:        "ACTIVE",
		ConfigVersion: 1,
	}
}

func TestAccessConfigSupportsOnlyPublicFeatures(t *testing.T) {
	config := validAccessConfig()
	if err := validateAccessConfig(config); err != nil {
		t.Fatalf("validateAccessConfig() error = %v", err)
	}
	request := config.applyRequest()
	if len(request.Features) != 1 || request.Features[0].FeatureKey != "danmaku" || request.Features[0].Policy.Type != "PUBLIC" {
		t.Fatalf("features are not stable and sorted: %#v", request.Features)
	}
}

func TestAccessConfigRejectsNonPublicPolicy(t *testing.T) {
	config := validAccessConfig()
	config.Features["danmaku"] = accessFeatureConfig{
		Title:  "弹幕",
		Policy: accessFeaturePolicy{Type: "FOLLOW_OWNER"},
	}
	err := validateAccessConfig(config)
	if err == nil {
		t.Fatal("validateAccessConfig() error = nil, want POLICY_TYPE_UNSUPPORTED")
	}
	cliError, ok := err.(*output.Error)
	if !ok || cliError.Subtype != "POLICY_TYPE_UNSUPPORTED" {
		t.Fatalf("validateAccessConfig() error = %#v", err)
	}
}

func TestAccessInitCreatesAndActivatesPublicDanmaku(t *testing.T) {
	t.Parallel()
	requests := make(chan string, 2)
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		requests <- request.Method + " " + request.URL.Path
		writer.Header().Set("Content-Type", "application/json")
		switch {
		case request.Method == http.MethodPost && request.URL.Path == "/v1/cli/sdk-works":
			_, _ = io.WriteString(writer, `{"workKey":"wrk_public_danmaku","displayName":"Demo","status":"DRAFT","configVersion":1,"features":[],"capabilities":[],"createdAt":"2026-08-25T00:00:00Z","updatedAt":"2026-08-25T00:00:00Z"}`)
		case request.Method == http.MethodPut && request.URL.Path == "/v1/cli/sdk-works/wrk_public_danmaku":
			var body api.ApplySdkWorkRequest
			if err := json.NewDecoder(request.Body).Decode(&body); err != nil {
				t.Fatal(err)
			}
			if body.ExpectedConfigVersion != 1 || body.Status != "ACTIVE" || len(body.Features) != 1 || body.Features[0].FeatureKey != "danmaku" || body.Features[0].Policy.Type != "PUBLIC" {
				t.Fatalf("unexpected apply request: %#v", body)
			}
			_, _ = io.WriteString(writer, `{"workKey":"wrk_public_danmaku","displayName":"Demo","status":"ACTIVE","configVersion":2,"features":[{"featureKey":"danmaku","title":"弹幕","policy":{"type":"PUBLIC"},"status":"ACTIVE"}],"capabilities":["danmaku"],"createdAt":"2026-08-25T00:00:00Z","updatedAt":"2026-08-25T00:00:01Z"}`)
		default:
			http.NotFound(writer, request)
		}
	}))
	defer server.Close()

	configPath := filepath.Join(t.TempDir(), "access.yaml")
	result, err := executeCreatorAppCommand(t, server.URL, "access", "init", "--config", configPath, "--name", "Demo", "--danmaku")
	if err != nil {
		t.Fatalf("access init failed: %v", err)
	}
	if first, second := <-requests, <-requests; first != "POST /v1/cli/sdk-works" || second != "PUT /v1/cli/sdk-works/wrk_public_danmaku" {
		t.Fatalf("unexpected requests: %q, %q", first, second)
	}
	if !strings.Contains(result, `"workKey": "wrk_public_danmaku"`) && !strings.Contains(result, `"workKey":"wrk_public_danmaku"`) {
		t.Fatalf("result omitted work key: %s", result)
	}
	if !strings.Contains(result, "/viceme-sdk/v1/viceme.min.js") || !strings.Contains(result, `data-viceme-work=\"wrk_public_danmaku\"`) {
		t.Fatalf("result omitted hosted embed snippet: %s", result)
	}
	config, err := readAccessConfig(configPath)
	if err != nil {
		t.Fatal(err)
	}
	if config.ConfigVersion != 2 || config.APIBaseURL != server.URL || config.WebBaseURL == "" {
		t.Fatalf("unexpected persisted authority: %#v", config)
	}
}

func TestAccessInitKeepsRecoverableConfigWhenFirstApplyFails(t *testing.T) {
	t.Parallel()
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		writer.Header().Set("Content-Type", "application/json")
		if request.Method == http.MethodPost && request.URL.Path == "/v1/cli/sdk-works" {
			_, _ = io.WriteString(writer, `{"workKey":"wrk_recoverable","displayName":"Demo","status":"DRAFT","configVersion":7,"features":[],"capabilities":[],"createdAt":"2026-08-25T00:00:00Z","updatedAt":"2026-08-25T00:00:00Z"}`)
			return
		}
		writer.WriteHeader(http.StatusServiceUnavailable)
		_, _ = io.WriteString(writer, `{"statusCode":503,"code":"UPSTREAM_UNAVAILABLE","message":"retry later"}`)
	}))
	defer server.Close()

	configPath := filepath.Join(t.TempDir(), "access.yaml")
	if _, err := executeCreatorAppCommand(t, server.URL, "access", "init", "--config", configPath, "--name", "Demo", "--danmaku"); err == nil {
		t.Fatal("access init succeeded despite failed first apply")
	}
	local, err := readAccessConfig(configPath)
	if err != nil {
		t.Fatalf("recoverable config was not retained: %v", err)
	}
	if local.WorkKey != "wrk_recoverable" || local.ConfigVersion != 7 || local.Features[danmakuFeatureKey].Policy.Type != "PUBLIC" {
		t.Fatalf("recoverable config lost created Work state: %#v", local)
	}
}

func TestAccessApplyConflictLeavesLocalConfigByteIdentical(t *testing.T) {
	t.Parallel()
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		writer.Header().Set("Content-Type", "application/json")
		writer.WriteHeader(http.StatusConflict)
		_, _ = io.WriteString(writer, `{"statusCode":409,"code":"CONFIG_VERSION_CONFLICT","message":"inspect and retry"}`)
	}))
	defer server.Close()

	configPath := filepath.Join(t.TempDir(), "access.yaml")
	local := validAccessConfig()
	local.APIBaseURL = server.URL
	if err := writeAccessConfig(configPath, local); err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(configPath)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := executeCreatorAppCommand(t, server.URL, "access", "apply", "--config", configPath); err == nil {
		t.Fatal("access apply succeeded despite config version conflict")
	}
	after, err := os.ReadFile(configPath)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(before, after) {
		t.Fatalf("conflict mutated local config:\nbefore=%s\nafter=%s", before, after)
	}
}
