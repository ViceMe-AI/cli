package command

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ViceMe-AI/cli/internal/api"
	credentialauth "github.com/ViceMe-AI/cli/internal/auth"
	"github.com/ViceMe-AI/cli/internal/config"
	"github.com/ViceMe-AI/cli/internal/output"
	"github.com/ViceMe-AI/cli/internal/securestore"
	"github.com/ViceMe-AI/cli/internal/skillcontent"
)

func validAccessConfig() accessConfig {
	return accessConfig{
		SchemaVersion: 1,
		WorkKey:       "wrk_dagou_tap",
		ProfileID:     "default",
		Region:        "cn",
		DisplayName:   "Dagou Tap",
		Features: map[string]accessFeatureConfig{
			"danmaku": {Title: "弹幕", Policy: accessFeaturePolicy{Type: "PUBLIC"}},
		},
		Status:        "ACTIVE",
		ConfigVersion: 1,
	}
}

func TestAccessConfigSupportsPublicDanmaku(t *testing.T) {
	config := validAccessConfig()
	if err := validateAccessConfig(config); err != nil {
		t.Fatalf("validateAccessConfig() error = %v", err)
	}
	request := config.applyRequest()
	if len(request.Features) != 1 || request.Features[0].FeatureKey != "danmaku" || request.Features[0].Policy.Type != "PUBLIC" {
		t.Fatalf("danmaku feature is not stable: %#v", request.Features)
	}
}

func TestAccessInitExposesDanmakuFlag(t *testing.T) {
	command := newAccessInitCommand(&Runtime{})
	flag := command.Flags().Lookup("danmaku")
	if flag == nil || flag.DefValue != "false" {
		t.Fatalf("danmaku flag = %#v", flag)
	}
	for _, unsupported := range []string{"follow", "product", "purchase", "purchase-any"} {
		if command.Flags().Lookup(unsupported) != nil {
			t.Fatalf("access init unexpectedly exposes --%s", unsupported)
		}
	}
}

func TestAccessResultUsesProfileWebBaseURLForDanmakuSnippet(t *testing.T) {
	runtime := &Runtime{
		profile: config.Profile{
			Region:     config.RegionCN,
			WebBaseURL: "https://poc.viceme.cn",
		},
		region: config.RegionCN,
	}
	work := api.SdkWork{
		WorkKey:      "wrk_dagou_tap",
		Status:       "ACTIVE",
		Capabilities: []string{"danmaku"},
	}

	result, err := buildAccessResult(runtime, work, defaultAccessConfigPath, work.WorkKey)
	if err != nil {
		t.Fatalf("buildAccessResult() error = %v", err)
	}
	if result["scriptUrl"] != "https://poc.viceme.cn/widget/engagement-embed.js" {
		t.Fatalf("scriptUrl = %#v", result["scriptUrl"])
	}
	snippet, ok := result["embedSnippet"].(string)
	wantSnippet := `<script
  defer src="https://poc.viceme.cn/widget/engagement-embed.js" data-viceme-work="wrk_dagou_tap" data-viceme-region="cn"
  data-viceme-features="danmaku" data-viceme-target="body"
  data-viceme-theme="auto"></script>`
	if !ok || snippet != wantSnippet {
		t.Fatalf("embedSnippet = %#v", result["embedSnippet"])
	}
}

func TestAccessResultOmitsSnippetWithoutDanmakuCapability(t *testing.T) {
	runtime := &Runtime{
		profile: config.Profile{Region: config.RegionCN},
		region:  config.RegionCN,
	}

	result, err := buildAccessResult(
		runtime,
		api.SdkWork{WorkKey: "wrk_dagou_tap", Status: "ACTIVE"},
		defaultAccessConfigPath,
		"wrk_dagou_tap",
	)
	if err != nil {
		t.Fatalf("buildAccessResult() error = %v", err)
	}
	if _, exists := result["embedSnippet"]; exists {
		t.Fatalf("embedSnippet unexpectedly present: %#v", result)
	}
}

func TestAccessResultRejectsMismatchedWorkBinding(t *testing.T) {
	_, err := buildAccessResult(
		&Runtime{profile: config.Profile{Region: config.RegionCN}, region: config.RegionCN},
		api.SdkWork{WorkKey: "wrk_other_work", Status: "ACTIVE"},
		defaultAccessConfigPath,
		"wrk_dagou_tap",
	)
	cliError, ok := err.(*output.Error)
	if !ok || cliError.Subtype != "SDK_WORK_RESPONSE_INVALID" {
		t.Fatalf("buildAccessResult() error = %#v", err)
	}
}

func TestDanmakuScriptURLRequiresProfileWebBaseURL(t *testing.T) {
	_, err := danmakuScriptURL(&Runtime{
		profile: config.Profile{Region: config.RegionCN, APIBaseURL: "https://api.poc.example"},
		region:  config.RegionCN,
	})
	cliError, ok := err.(*output.Error)
	if !ok || cliError.Subtype != "PROFILE_WEB_BASE_URL_REQUIRED" {
		t.Fatalf("danmakuScriptURL() error = %#v", err)
	}
}

func TestDanmakuScriptURLRejectsProcessAPIOverride(t *testing.T) {
	_, err := danmakuScriptURL(&Runtime{
		profile:           config.Profile{Region: config.RegionCN},
		region:            config.RegionCN,
		apiBaseURLFromEnv: true,
	})
	cliError, ok := err.(*output.Error)
	if !ok || cliError.Subtype != "profile_api_base_url_conflict" {
		t.Fatalf("danmakuScriptURL() error = %#v", err)
	}
}

func TestAccessConfigRejectsAnotherProfileInSameRegion(t *testing.T) {
	err := validateAccessProfile(
		&Runtime{profile: config.Profile{ID: "profile-b", Region: config.RegionCN}, region: config.RegionCN},
		validAccessConfig(),
	)
	cliError, ok := err.(*output.Error)
	if !ok || cliError.Subtype != "ACCESS_PROFILE_MISMATCH" {
		t.Fatalf("validateAccessProfile() error = %#v", err)
	}
}

func TestAccessInitChecksWebBaseURLBeforeAPIWork(t *testing.T) {
	command := newAccessInitCommand(&Runtime{
		profile: config.Profile{Region: config.RegionCN, APIBaseURL: "https://api.poc.example"},
		region:  config.RegionCN,
	})
	command.SetArgs([]string{"--name", "POC", "--danmaku", "--config", filepath.Join(t.TempDir(), "access.yaml")})
	err := command.Execute()
	cliError, ok := err.(*output.Error)
	if !ok || cliError.Subtype != "PROFILE_WEB_BASE_URL_REQUIRED" {
		t.Fatalf("access init error = %#v", err)
	}
}

func TestAccessInitRequiresDanmakuFlag(t *testing.T) {
	command := newAccessInitCommand(&Runtime{})
	command.SetArgs([]string{"--name", "POC", "--config", filepath.Join(t.TempDir(), "access.yaml")})
	err := command.Execute()
	cliError, ok := err.(*output.Error)
	if !ok || cliError.Subtype != "DANMAKU_FLAG_REQUIRED" {
		t.Fatalf("access init error = %#v", err)
	}
}

func TestAccessInitReturnsProfileDerivedDanmakuSnippet(t *testing.T) {
	var requests []string
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		requests = append(requests, request.Method+" "+request.URL.Path)
		if request.Header.Get("Authorization") != "Bearer vme_cli_test" {
			t.Fatalf("missing bearer credential: %q", request.Header.Get("Authorization"))
		}
		writer.Header().Set("Content-Type", "application/json")
		switch request.Method {
		case http.MethodPost:
			_, _ = io.WriteString(writer, `{"workKey":"wrk_test_danmaku","displayName":"POC","status":"DRAFT","configVersion":1,"product":null,"features":[],"capabilities":[],"createdAt":"2026-08-21T00:00:00Z","updatedAt":"2026-08-21T00:00:00Z"}`)
		case http.MethodPut:
			body, _ := io.ReadAll(request.Body)
			if !strings.Contains(string(body), `"featureKey":"danmaku"`) || !strings.Contains(string(body), `"type":"PUBLIC"`) {
				t.Fatalf("danmaku config missing from apply request: %s", body)
			}
			_, _ = io.WriteString(writer, `{"workKey":"wrk_test_danmaku","displayName":"POC","status":"ACTIVE","configVersion":2,"product":null,"features":[{"featureKey":"danmaku","title":"弹幕","policy":{"type":"PUBLIC"},"status":"ACTIVE"}],"capabilities":["danmaku"],"createdAt":"2026-08-21T00:00:00Z","updatedAt":"2026-08-21T00:00:00Z"}`)
		default:
			writer.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()

	root := t.TempDir()
	configDir := filepath.Join(root, "config")
	configured := config.Default(config.RegionCN)
	profile, err := configured.AddProfile("poc", config.RegionCN, server.URL)
	if err != nil {
		t.Fatal(err)
	}
	if err := configured.SetProfileWebBaseURL(profile.Name, "https://poc.viceme.cn"); err != nil {
		t.Fatal(err)
	}
	configured.CurrentProfile = profile.Name
	if _, err := config.Save(configDir, configured); err != nil {
		t.Fatal(err)
	}
	profile, err = configured.Resolve(profile.Name)
	if err != nil {
		t.Fatal(err)
	}
	scope, err := credentialScopeForAPIBase(profile.ResolvedAPIBaseURL(), profile.Region)
	if err != nil {
		t.Fatal(err)
	}
	store := securestore.NewMemory()
	manager := credentialauth.Manager{
		Store: store, Region: string(profile.Region), ProfileID: profile.ID, ProfileName: profile.Name, Scope: scope,
	}
	if err := manager.Save(credentialauth.Credential{AccessToken: "vme_cli_test", ExpiresAt: time.Now().Add(time.Hour)}); err != nil {
		t.Fatal(err)
	}

	var stdout bytes.Buffer
	var stderr bytes.Buffer
	accessConfigPath := filepath.Join(root, ".viceme", "access.yaml")
	exit := Execute([]string{
		"--profile", "poc", "access", "init", "--name", "POC", "--danmaku", "--config", accessConfigPath,
	}, Dependencies{
		Out: &stdout, ErrOut: &stderr, HTTPClient: server.Client(), Store: store,
		Environment: skillcontent.Environment{Home: root, ConfigDir: configDir},
	})
	if exit != 0 {
		t.Fatalf("access init failed: exit=%d stdout=%s stderr=%s", exit, stdout.String(), stderr.String())
	}
	var response struct {
		Data struct {
			ScriptURL    string `json:"scriptUrl"`
			EmbedSnippet string `json:"embedSnippet"`
			WorkKey      string `json:"workKey"`
			Work         struct {
				WorkKey string `json:"workKey"`
			} `json:"work"`
		} `json:"data"`
	}
	if err := json.Unmarshal(stdout.Bytes(), &response); err != nil {
		t.Fatalf("output is not JSON: %v", err)
	}
	if response.Data.ScriptURL != "https://poc.viceme.cn/widget/engagement-embed.js" ||
		response.Data.WorkKey != "wrk_test_danmaku" ||
		response.Data.Work.WorkKey != "wrk_test_danmaku" ||
		!strings.Contains(response.Data.EmbedSnippet, `src="https://poc.viceme.cn/widget/engagement-embed.js"`) {
		t.Fatalf("unexpected access result: %#v", response.Data)
	}
	wantRequests := []string{
		"POST /v1/cli/sdk-works",
		"PUT /v1/cli/sdk-works/wrk_test_danmaku",
	}
	if strings.Join(requests, "\n") != strings.Join(wantRequests, "\n") {
		t.Fatalf("requests = %#v, want %#v", requests, wantRequests)
	}
	storedConfig, err := readAccessConfig(accessConfigPath)
	if err != nil {
		t.Fatal(err)
	}
	if storedConfig.ProfileID != profile.ID || storedConfig.WorkKey != "wrk_test_danmaku" {
		t.Fatalf("access config lost its Profile binding: %#v", storedConfig)
	}
}

func TestAccessConfigRejectsReservedSubscriptionPolicy(t *testing.T) {
	config := validAccessConfig()
	config.Features["danmaku"] = accessFeatureConfig{
		Title:  "弹幕",
		Policy: accessFeaturePolicy{Type: "ACTIVE_CREATOR_SUBSCRIPTION"},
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
