package cli

import (
	"io/fs"
	"regexp"
	"strings"
	"testing"
)

func TestTipSkillRequiresProfileWebBaseURLAndForbidsProductionFallback(t *testing.T) {
	content, err := fs.ReadFile(EmbeddedSkills(), "viceme-tip/SKILL.md")
	if err != nil {
		t.Fatal(err)
	}
	text := string(content)
	for _, required := range []string{
		"webBaseUrl",
		"must not guess",
		"must not fall back to a production origin",
		"creator-app create",
		"creator-app domain add",
		"creator-app domain verify",
		"creator-app show",
		"never ask the user to operate the Creator Center page",
	} {
		if !strings.Contains(text, required) {
			t.Fatalf("viceme-tip Skill is missing %q", required)
		}
	}
	for _, forbidden := range []string{
		"ask the user to click Verify",
		"guide the user to create",
	} {
		if strings.Contains(text, forbidden) {
			t.Fatalf("viceme-tip Skill still delegates manual work to the user: %q", forbidden)
		}
	}
}

func TestDanmakuSkillUsesProfileDerivedHostedSnippet(t *testing.T) {
	skill, err := fs.ReadFile(EmbeddedSkills(), "viceme-danmaku/SKILL.md")
	if err != nil {
		t.Fatal(err)
	}
	reference, err := fs.ReadFile(EmbeddedSkills(), "viceme-danmaku/references/cdn-sdk.md")
	if err != nil {
		t.Fatal(err)
	}
	text := string(skill) + "\n" + string(reference)
	for _, required := range []string{
		"profile list",
		"access init",
		"data.workKey",
		"data.embedSnippet",
		"webBaseUrl",
		"must not guess",
	} {
		if !strings.Contains(text, required) {
			t.Fatalf("viceme-danmaku hosted flow is missing %q", required)
		}
	}
	if hardcodedURL := regexp.MustCompile(`https?://\S+`).FindString(text); hardcodedURL != "" {
		t.Fatalf("viceme-danmaku hard-codes a hosted SDK URL: %q", hardcodedURL)
	}
}
