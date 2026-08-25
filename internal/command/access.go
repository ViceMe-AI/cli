package command

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"github.com/ViceMe-AI/cli/internal/api"
	"github.com/ViceMe-AI/cli/internal/config"
	"github.com/ViceMe-AI/cli/internal/output"
	"github.com/spf13/cobra"
	"gopkg.in/yaml.v3"
)

const (
	accessConfigSchemaVersion = 2
	defaultAccessConfigPath   = ".viceme/access.yaml"
	danmakuFeatureKey         = "danmaku"
)

var accessWorkKeyPattern = regexp.MustCompile(`^wrk_[A-Za-z0-9_-]{4,124}$`)

type accessConfig struct {
	SchemaVersion int                            `yaml:"schemaVersion"`
	APIBaseURL    string                         `yaml:"apiBaseUrl"`
	WebBaseURL    string                         `yaml:"webBaseUrl"`
	WorkKey       string                         `yaml:"workKey"`
	Region        string                         `yaml:"region"`
	DisplayName   string                         `yaml:"displayName"`
	Features      map[string]accessFeatureConfig `yaml:"features"`
	Status        string                         `yaml:"status"`
	ConfigVersion int                            `yaml:"configVersion"`
}

type accessFeatureConfig struct {
	Title  string              `yaml:"title"`
	Policy accessFeaturePolicy `yaml:"policy"`
	Status string              `yaml:"status,omitempty"`
}

type accessFeaturePolicy struct {
	Type string `yaml:"type"`
}

type profileAuthority struct {
	APIBaseURL string
	WebBaseURL string
	Region     config.Region
}

func newAccessCommand(runtime *Runtime) *cobra.Command {
	command := &cobra.Command{Use: "access", Short: "Configure hosted website capabilities"}
	command.AddCommand(newAccessInitCommand(runtime))
	command.AddCommand(newAccessInspectCommand(runtime))
	command.AddCommand(newAccessApplyCommand(runtime))
	return command
}

func newAccessInitCommand(runtime *Runtime) *cobra.Command {
	var filename string
	var displayName string
	var danmaku bool
	command := &cobra.Command{
		Use:   "init",
		Short: "Create and activate a hosted danmaku Work",
		Args:  cobra.NoArgs,
		RunE: func(command *cobra.Command, _ []string) error {
			authority, err := runtime.resolveProfileAuthority()
			if err != nil {
				return err
			}
			displayName = strings.TrimSpace(displayName)
			if displayName == "" {
				return output.Validation("ACCESS_NAME_REQUIRED", "--name is required")
			}
			if !danmaku {
				return output.Validation("ACCESS_DANMAKU_REQUIRED", "--danmaku is required")
			}
			if _, err := os.Stat(filename); err == nil {
				return output.Validation("ACCESS_CONFIG_EXISTS", "access config already exists").WithHint("use 'viceme access inspect' or choose another --config path")
			} else if !errors.Is(err, os.ErrNotExist) {
				return output.Validation("ACCESS_CONFIG_UNAVAILABLE", "access config path is unavailable")
			}
			if err := os.MkdirAll(filepath.Dir(filename), 0o755); err != nil {
				return output.Internal("ACCESS_CONFIG_DIRECTORY_FAILED", "could not create access config directory", err)
			}

			work, err := runtime.client().CreateSdkWork(command.Context(), api.CreateSdkWorkRequest{DisplayName: displayName})
			if err != nil {
				return err
			}
			local := accessConfig{
				SchemaVersion: accessConfigSchemaVersion,
				APIBaseURL:    authority.APIBaseURL,
				WebBaseURL:    authority.WebBaseURL,
				WorkKey:       work.WorkKey,
				Region:        string(authority.Region),
				DisplayName:   displayName,
				Features: map[string]accessFeatureConfig{
					danmakuFeatureKey: {
						Title:  "弹幕",
						Policy: accessFeaturePolicy{Type: "PUBLIC"},
						Status: "ACTIVE",
					},
				},
				Status:        "ACTIVE",
				ConfigVersion: work.ConfigVersion,
			}
			if err := validateAccessConfig(local); err != nil {
				return err
			}
			if err := writeAccessConfig(filename, local); err != nil {
				return output.Internal("ACCESS_CONFIG_WRITE_FAILED", "SDK Work was created but the local access config could not be written", err).
					WithDetails(map[string]any{"workKey": work.WorkKey, "configVersion": work.ConfigVersion})
			}

			work, err = runtime.client().ApplySdkWork(command.Context(), local.WorkKey, local.applyRequest())
			if err != nil {
				return err
			}
			local.ConfigVersion = work.ConfigVersion
			if err := writeAccessConfigReplacing(filename, local); err != nil {
				return output.Internal("ACCESS_CONFIG_WRITE_FAILED", "initial remote config was applied but configVersion could not be updated locally", err).
					WithDetails(map[string]any{"workKey": work.WorkKey, "configVersion": work.ConfigVersion})
			}
			return runtime.business(accessCommandResult(local, work, filename))
		},
	}
	command.Flags().StringVar(&filename, "config", defaultAccessConfigPath, "access config path")
	command.Flags().StringVar(&displayName, "name", "", "website display name")
	command.Flags().BoolVar(&danmaku, "danmaku", false, "activate the public hosted danmaku capability")
	return command
}

func newAccessInspectCommand(runtime *Runtime) *cobra.Command {
	var filename string
	command := &cobra.Command{
		Use:   "inspect",
		Short: "Show the local binding and authoritative remote Work",
		Args:  cobra.NoArgs,
		RunE: func(command *cobra.Command, _ []string) error {
			local, err := readAccessConfig(filename)
			if err != nil {
				return err
			}
			if err := runtime.requireAccessAuthority(local); err != nil {
				return err
			}
			work, err := runtime.client().GetSdkWork(command.Context(), local.WorkKey)
			if err != nil {
				return err
			}
			return runtime.business(accessCommandResult(local, work, filename))
		},
	}
	command.Flags().StringVar(&filename, "config", defaultAccessConfigPath, "access config path")
	return command
}

func newAccessApplyCommand(runtime *Runtime) *cobra.Command {
	var filename string
	command := &cobra.Command{
		Use:   "apply",
		Short: "Apply the local hosted danmaku config",
		Args:  cobra.NoArgs,
		RunE: func(command *cobra.Command, _ []string) error {
			local, err := readAccessConfig(filename)
			if err != nil {
				return err
			}
			if err := runtime.requireAccessAuthority(local); err != nil {
				return err
			}
			work, err := runtime.client().ApplySdkWork(command.Context(), local.WorkKey, local.applyRequest())
			if err != nil {
				return err
			}
			local.ConfigVersion = work.ConfigVersion
			if err := writeAccessConfigReplacing(filename, local); err != nil {
				return output.Internal("ACCESS_CONFIG_WRITE_FAILED", "remote config was applied but the local configVersion could not be updated", err).
					WithDetails(map[string]any{"workKey": work.WorkKey, "configVersion": work.ConfigVersion})
			}
			return runtime.business(accessCommandResult(local, work, filename))
		},
	}
	command.Flags().StringVar(&filename, "config", defaultAccessConfigPath, "access config path")
	return command
}

func (runtime *Runtime) resolveProfileAuthority() (profileAuthority, error) {
	if runtime.apiBaseURLFromEnv {
		return profileAuthority{}, output.Policy(
			"PROFILE_AUTHORITY_OVERRIDE_ACTIVE",
			"website integration commands are disabled while VICEME_API_BASE_URL overrides the selected Profile",
		).WithHint("unset VICEME_API_BASE_URL and use a Profile containing apiBaseUrl, webBaseUrl, and marketRegion")
	}
	apiBaseURL, err := config.NormalizeAPIBaseURL(runtime.apiBaseURL)
	if err != nil {
		return profileAuthority{}, output.Validation("PROFILE_API_BASE_URL_INVALID", err.Error())
	}
	webBaseURL, err := config.NormalizeWebBaseURL(runtime.profile.ResolvedWebBaseURL())
	if err != nil {
		return profileAuthority{}, output.Validation("PROFILE_WEB_BASE_URL_REQUIRED", "the selected Profile has no valid Web address")
	}
	marketRegion, err := runtime.profile.ResolvedMarketRegion()
	if err != nil {
		return profileAuthority{}, output.Validation("PROFILE_MARKET_REGION_REQUIRED", err.Error())
	}
	return profileAuthority{
		APIBaseURL: apiBaseURL, WebBaseURL: webBaseURL, Region: marketRegion,
	}, nil
}

func (runtime *Runtime) requireAccessAuthority(local accessConfig) error {
	authority, err := runtime.resolveProfileAuthority()
	if err != nil {
		return err
	}
	if local.APIBaseURL != authority.APIBaseURL || local.WebBaseURL != authority.WebBaseURL ||
		local.Region != string(authority.Region) {
		return output.Policy(
			"ACCESS_PROFILE_MISMATCH",
			"access config belongs to a different Profile authority",
		).WithHint("select the original Profile; never reuse a Work binding across API, Web, or market environments")
	}
	return nil
}

func accessCommandResult(local accessConfig, work api.SdkWork, filename string) map[string]any {
	result := map[string]any{
		"work":                work,
		"workKey":             work.WorkKey,
		"configPath":          filename,
		"localConfigVersion":  local.ConfigVersion,
		"remoteConfigVersion": work.ConfigVersion,
	}
	if work.Status == "ACTIVE" && stringSliceContains(work.Capabilities, danmakuFeatureKey) {
		result["scriptUrl"] = strings.TrimRight(local.WebBaseURL, "/") + "/viceme-sdk/v1/viceme.min.js"
		result["embedSnippet"] = buildDanmakuEmbedSnippet(local.WebBaseURL, local.WorkKey, local.Region)
	}
	return result
}

func buildDanmakuEmbedSnippet(webBaseURL, workKey, region string) string {
	return fmt.Sprintf(
		`<script defer src="%s/viceme-sdk/v1/viceme.min.js" data-viceme-work="%s" data-viceme-region="%s" data-viceme-features="danmaku" data-viceme-target="body" data-viceme-theme="auto"></script>`,
		strings.TrimRight(webBaseURL, "/"), workKey, region,
	)
}

func stringSliceContains(values []string, target string) bool {
	for _, value := range values {
		if value == target {
			return true
		}
	}
	return false
}

func (local accessConfig) applyRequest() api.ApplySdkWorkRequest {
	keys := make([]string, 0, len(local.Features))
	for key := range local.Features {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	features := make([]api.SdkWorkFeatureConfig, 0, len(keys))
	for _, key := range keys {
		feature := local.Features[key]
		status := feature.Status
		if status == "" {
			status = "ACTIVE"
		}
		features = append(features, api.SdkWorkFeatureConfig{
			FeatureKey: key,
			Title:      feature.Title,
			Policy:     api.SdkWorkFeaturePolicy{Type: feature.Policy.Type},
			Status:     status,
		})
	}
	return api.ApplySdkWorkRequest{
		ExpectedConfigVersion: local.ConfigVersion,
		DisplayName:           local.DisplayName,
		Features:              features,
		Status:                local.Status,
	}
}

func readAccessConfig(filename string) (accessConfig, error) {
	data, err := os.ReadFile(filename)
	if err != nil {
		return accessConfig{}, output.Validation("ACCESS_CONFIG_READ_FAILED", "could not read access config")
	}
	var local accessConfig
	decoder := yaml.NewDecoder(strings.NewReader(string(data)))
	decoder.KnownFields(true)
	if err := decoder.Decode(&local); err != nil {
		return accessConfig{}, output.Validation("ACCESS_CONFIG_INVALID", fmt.Sprintf("invalid access config: %v", err))
	}
	if err := validateAccessConfig(local); err != nil {
		return accessConfig{}, err
	}
	return local, nil
}

func validateAccessConfig(local accessConfig) error {
	if local.SchemaVersion != accessConfigSchemaVersion ||
		!accessWorkKeyPattern.MatchString(local.WorkKey) || local.ConfigVersion < 1 {
		return output.Validation("ACCESS_CONFIG_INVALID", "schemaVersion, workKey, or configVersion is invalid")
	}
	apiBaseURL, apiErr := config.NormalizeAPIBaseURL(local.APIBaseURL)
	webBaseURL, webErr := config.NormalizeWebBaseURL(local.WebBaseURL)
	if apiErr != nil || webErr != nil || apiBaseURL != local.APIBaseURL || webBaseURL != local.WebBaseURL {
		return output.Validation("ACCESS_CONFIG_INVALID", "apiBaseUrl and webBaseUrl must be canonical Profile authorities")
	}
	if local.Region != "cn" && local.Region != "global" {
		return output.Validation("ACCESS_CONFIG_INVALID", "region must be cn or global")
	}
	if strings.TrimSpace(local.DisplayName) == "" || (local.Status != "DRAFT" && local.Status != "ACTIVE" && local.Status != "DISABLED") {
		return output.Validation("ACCESS_CONFIG_INVALID", "displayName or status is invalid")
	}
	if len(local.Features) != 1 {
		return output.Validation("ACCESS_CONFIG_INVALID", "hosted danmaku config must contain exactly one feature")
	}
	feature, exists := local.Features[danmakuFeatureKey]
	if !exists || strings.TrimSpace(feature.Title) == "" {
		return output.Validation("ACCESS_CONFIG_INVALID", "hosted danmaku config is missing the danmaku feature")
	}
	if feature.Policy.Type != "PUBLIC" {
		return output.Validation("POLICY_TYPE_UNSUPPORTED", "only the PUBLIC danmaku policy is supported")
	}
	if feature.Status != "" && feature.Status != "ACTIVE" && feature.Status != "DISABLED" {
		return output.Validation("ACCESS_CONFIG_INVALID", "feature status must be ACTIVE or DISABLED")
	}
	return nil
}

func writeAccessConfig(filename string, local accessConfig) error {
	data, err := yaml.Marshal(local)
	if err != nil {
		return err
	}
	file, err := os.OpenFile(filename, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return err
	}
	if _, err := file.Write(data); err != nil {
		_ = file.Close()
		return err
	}
	return file.Close()
}

func writeAccessConfigReplacing(filename string, local accessConfig) error {
	data, err := yaml.Marshal(local)
	if err != nil {
		return err
	}
	temporary, err := os.CreateTemp(filepath.Dir(filename), ".access-*.yaml")
	if err != nil {
		return err
	}
	temporaryName := temporary.Name()
	defer os.Remove(temporaryName)
	if err := temporary.Chmod(0o644); err != nil {
		_ = temporary.Close()
		return err
	}
	if _, err := temporary.Write(data); err != nil {
		_ = temporary.Close()
		return err
	}
	if err := temporary.Close(); err != nil {
		return err
	}
	return os.Rename(temporaryName, filename)
}
