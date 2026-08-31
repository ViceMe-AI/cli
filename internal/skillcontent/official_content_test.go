package skillcontent_test

import (
	"io/fs"
	"os"
	"path"
	"regexp"
	"strings"
	"testing"
	"unicode"

	cliembed "github.com/ViceMe-AI/cli"
)

var officialSkillNames = []string{
	"viceme-access",
	"viceme-creator-onboarding",
	"viceme-publish",
	"viceme-shared",
	"viceme-skill-use",
	"viceme-engagement",
}

func readOfficialSkillBundle(t *testing.T, skillName string) string {
	t.Helper()

	var bundle strings.Builder
	err := fs.WalkDir(cliembed.EmbeddedSkills(), skillName, func(filePath string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if entry.IsDir() {
			return nil
		}
		switch path.Ext(filePath) {
		case ".html", ".json", ".md", ".yaml", ".yml":
		default:
			return nil
		}

		content, err := fs.ReadFile(cliembed.EmbeddedSkills(), filePath)
		if err != nil {
			return err
		}
		bundle.WriteString("\n--- ")
		bundle.WriteString(filePath)
		bundle.WriteString(" ---\n")
		bundle.Write(content)
		return nil
	})
	if err != nil {
		t.Fatalf("read embedded Skill bundle %s: %v", skillName, err)
	}
	return bundle.String()
}

func containsHan(text string) bool {
	for _, char := range text {
		if unicode.Is(unicode.Han, char) {
			return true
		}
	}
	return false
}

func TestOfficialSkillsKeepOneChineseSourceAndMachineContracts(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		machine   []string
		semantics []string
	}{
		{
			name: "viceme-shared",
			machine: []string{
				"viceme auth status", "viceme auth login", "present_files", "VICEME_ACCESS_TOKEN",
				"AUTO_UPDATE_RESTART_REQUIRED", "error.code",
			},
			semantics: []string{
				"不得为了复用其他登录而替用户切换 Profile",
				"不得使用只完成一部分的代次继续",
			},
		},
		{
			name: "viceme-creator-onboarding",
			machine: []string{
				"viceme auth status", "viceme auth login", "present_files", "viceme merchant accounts",
				"viceme merchant onboarding status", "viceme merchant onboarding apply", "claim-github",
				"claim-xiaohongshu", "MerchantAccountMember(role=OWNER)",
			},
			semantics: []string{
				"不得创建平行申请", "不等于用户同意提交申请", "同一回合不得再次查询",
				"申请已经提交，接下来需要工作人员审核", "回到调用本 Skill 的发布",
			},
		},
		{
			name: "viceme-publish",
			machine: []string{
				"$viceme-creator-onboarding",
				"MerchantAccountMember(role=OWNER)", "publication confirm", "publication publish", "reviewDigest",
				"SKILL_LISTING_DRAFT_CHANGED", "priceMinor", "--new-listing", "merchant work sdk-access",
			},
			semantics: []string{
				"公开且不可逆", "响应丢失时读取同一资源恢复", "支付成功与履约成功是两个不同状态",
			},
		},
		{
			name: "viceme-skill-use",
			machine: []string{
				"owned=true", "nextAction=CONTINUE_ORIGINAL_TASK_WITH_INSTALLED_SKILL", "--wait 10m", "--agent auto",
				"?product=<product-id>",
			},
			semantics: []string{"不得要求再次购买", "不得停在“安装成功”"},
		},
		{
			name: "viceme-access",
			machine: []string{
				"access.require()", "access.getFeatures()", "<viceme-access-layer>", "FOLLOW_OWNER", "WORK_ENTITLEMENT",
				"Hosted Checkout", "DigitalEntitlement", "window.open", "access.check()", "$viceme-publish",
			},
			semantics: []string{
				"登录不等于关注", "不得改变其参数、返回值、错误或副作用",
			},
		},
		{
			name: "viceme-engagement",
			machine: []string{
				"website-verification create", "website-verification verify", "sdk-access", "keys.test", "keys.live",
				"--feature danmaku", "--feature tip", "0.5.0", "createViceMe", "mountDanmaku", "mountTip", "createTip",
			},
			semantics: []string{
				"仅弹幕", "仅赞赏", "弹幕加赞赏", "SANDBOX", "Headless", "宿主页与被赞赏 Work 是独立资源",
			},
		},
	}

	for _, test := range tests {
		test := test
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			bundle := readOfficialSkillBundle(t, test.name)
			if !strings.Contains(bundle, "跟随用户当前") {
				t.Fatal("missing the single-source language rule")
			}
			for _, required := range append(test.machine, test.semantics...) {
				if !strings.Contains(bundle, required) {
					t.Fatalf("official Skill bundle omitted contract %q", required)
				}
			}
		})
	}
}

func TestOfficialSkillEntryMetadataIsChinese(t *testing.T) {
	t.Parallel()

	for _, skillName := range officialSkillNames {
		content, err := fs.ReadFile(cliembed.EmbeddedSkills(), path.Join(skillName, "SKILL.md"))
		if err != nil {
			t.Fatalf("read embedded %s metadata: %v", skillName, err)
		}
		frontmatterEnd := strings.Index(string(content[4:]), "\n---")
		if frontmatterEnd < 0 {
			t.Fatalf("embedded %s has no closing frontmatter delimiter", skillName)
		}
		frontmatter := string(content[:frontmatterEnd+4])
		if !containsHan(frontmatter) {
			t.Fatalf("embedded %s frontmatter has no Chinese description", skillName)
		}
	}
}

func TestEngagementTemplateUsesExactMountedTipESM(t *testing.T) {
	t.Parallel()

	content, err := fs.ReadFile(cliembed.EmbeddedSkills(), "viceme-engagement/templates/single-html.html")
	if err != nil {
		t.Fatal(err)
	}
	text := string(content)
	for _, required := range []string{
		`import { createViceMe } from "https://s3.viceme.cn/viceme-sdk/0.5.0/index.js";`,
		`import { mountTip } from "https://s3.viceme.cn/viceme-sdk/0.5.0/tip.js";`,
		`workKey: "wrk_test_REPLACE_WITH_PUBLIC_TEST_KEY"`, "tipHandle.destroy();", "client.destroy();",
		"公开 PUBLISHED Work", "宿主页不因此成为 Website Work", "静态文档没有页面内卸载",
	} {
		if !strings.Contains(text, required) {
			t.Fatalf("engagement template omitted exact Mounted Tip contract %q", required)
		}
	}
	if strings.Index(text, "tipHandle.destroy();") > strings.Index(text, "client.destroy();") {
		t.Fatal("engagement template destroys the client before its Tip mount")
	}
	for _, forbidden := range []string{"REPLACE_WITH_SDK_SCRIPT_URL", "/viceme-sdk/v1", "data-viceme-", "window.ViceMe"} {
		if strings.Contains(text, forbidden) {
			t.Fatalf("engagement template retained legacy integration %q", forbidden)
		}
	}
}

func TestEngagementReplacesStandaloneDanmakuAndTipSkills(t *testing.T) {
	t.Parallel()

	bundle := readOfficialSkillBundle(t, "viceme-engagement")
	for _, required := range []string{
		"仅弹幕", "仅赞赏", "弹幕加赞赏", "$viceme-creator-onboarding", "MerchantAccountMember(role=OWNER)",
		"任意 kind Work", "PUBLISHED + VERIFIED Website Work", "marketRegion: cn", "页面 locale 不选择市场",
		"完整 hosted `features`", "完整 `accessFeatures`", "精确 `configVersion`", "--clear-hosted", "sdk-access disable",
		"create 一次返回 `keys.test` 与 `keys.live`", "update、disable、重新启用和恢复不得轮换",
		"widget/engagement-embed.js", "tip-embed.js", "只能作为迁移输入", "data-creator-app-id",
		"createViceMe", "mountDanmaku", "mountTip", "createTip", "PAID", "CANCELLED", "UNKNOWN",
		"不创建、更新、暂停或激活 Commerce Application", "Website 的 follow/paid `WEBSITE_WIDGET` 与 `HOSTED_CHECKOUT`",
	} {
		if !strings.Contains(bundle, required) {
			t.Fatalf("unified engagement Skill omitted branch contract %q", required)
		}
	}
	for _, retired := range []string{"viceme-danmaku/SKILL.md", "viceme-tip/SKILL.md"} {
		if _, err := fs.Stat(cliembed.EmbeddedSkills(), retired); err == nil {
			t.Fatalf("standalone engagement Skill remains embedded: %s", retired)
		}
	}
}

func TestEngagementBranchesBeforeApplyingWebsiteOrMarketGates(t *testing.T) {
	t.Parallel()

	content, err := fs.ReadFile(cliembed.EmbeddedSkills(), "viceme-engagement/SKILL.md")
	if err != nil {
		t.Fatal(err)
	}
	text := string(content)
	branch := strings.Index(text, "## 先分支")
	website := strings.Index(text, "## Website Work 与安全迁移")
	if branch < 0 || website < 0 || branch >= website {
		t.Fatal("engagement applies Website workflow before selecting the requested branch")
	}
	for _, required := range []string{
		"仅弹幕不受 CN/CNY 限制", "保留所选 Profile 既有 `cn` 或 `global` 支持",
		"任意包含 Tip 的分支", "GLOBAL 必须立即停止", "页面 locale 不选择市场",
		"Tip 本身不增加 Origin 或 Application 门禁",
	} {
		if !strings.Contains(text, required) {
			t.Fatalf("engagement omitted branch-specific gate %q", required)
		}
	}
}

func TestOfficialSkillMarkdownRelativeLinksResolve(t *testing.T) {
	t.Parallel()

	linkPattern := regexp.MustCompile(`\]\(([^)]+)\)`)
	for _, skillName := range officialSkillNames {
		err := fs.WalkDir(cliembed.EmbeddedSkills(), skillName, func(filePath string, entry fs.DirEntry, walkErr error) error {
			if walkErr != nil {
				return walkErr
			}
			if entry.IsDir() || path.Ext(filePath) != ".md" {
				return nil
			}
			content, err := fs.ReadFile(cliembed.EmbeddedSkills(), filePath)
			if err != nil {
				return err
			}
			for _, match := range linkPattern.FindAllStringSubmatch(string(content), -1) {
				target := strings.TrimSpace(strings.SplitN(match[1], "#", 2)[0])
				if target == "" || strings.HasPrefix(target, "http://") || strings.HasPrefix(target, "https://") {
					continue
				}
				resolved := path.Clean(path.Join(path.Dir(filePath), target))
				if _, err := fs.Stat(cliembed.EmbeddedSkills(), resolved); err != nil {
					t.Errorf("embedded %s has unresolved relative link %q: %v", filePath, match[1], err)
				}
			}
			return nil
		})
		if err != nil {
			t.Fatalf("walk embedded %s links: %v", skillName, err)
		}
	}
}

func TestPublishSkillKeepsHistoricalContextOutOfProfileSelection(t *testing.T) {
	t.Parallel()

	for _, relativePath := range []string{
		"viceme-creator-onboarding/SKILL.md",
		"viceme-publish/references/workflow.md",
	} {
		content, err := fs.ReadFile(cliembed.EmbeddedSkills(), relativePath)
		if err != nil {
			t.Fatalf("read embedded %s: %v", relativePath, err)
		}
		text := string(content)
		for _, required := range []string{
			"记忆",
			"旧对话",
			"当前 CLI 上下文",
			"已登录用户",
		} {
			if !strings.Contains(text, required) {
				t.Fatalf("embedded %s does not contain profile precedence guard %q", relativePath, required)
			}
		}
	}

	for _, relativePath := range []string{
		"viceme-creator-onboarding/SKILL.md",
		"viceme-publish/SKILL.md",
		"viceme-publish/references/workflow.md",
		"viceme-publish/references/errors.md",
	} {
		content, err := fs.ReadFile(cliembed.EmbeddedSkills(), relativePath)
		if err != nil {
			t.Fatalf("read embedded %s: %v", relativePath, err)
		}
		text := string(content)
		for _, forbidden := range []string{"profile list", "profile use"} {
			if strings.Contains(text, forbidden) {
				t.Fatalf("embedded %s exposes environment selection through %q", relativePath, forbidden)
			}
		}
		if regexp.MustCompile(`--profile(?:[ =]|$)`).MatchString(text) {
			t.Fatalf("embedded %s exposes environment selection through --profile", relativePath)
		}
	}
}

func TestCreatorOnboardingStopsAtHumanReviewAndUsesPlainLanguage(t *testing.T) {
	t.Parallel()

	onboarding, err := fs.ReadFile(cliembed.EmbeddedSkills(), "viceme-creator-onboarding/SKILL.md")
	if err != nil {
		t.Fatal(err)
	}
	text := string(onboarding)
	for _, required := range []string{
		"第一条进程命令必须是 `viceme auth status`",
		"不等于用户同意提交申请",
		"先用白话说明原因并询问是否现在申请",
		"可以直接提交，不重复确认",
		"没有有效商家时运行一次 `viceme merchant onboarding status`",
		"把返回的商家交回原任务继续使用",
		"merchant-commerce:read",
		"merchant-commerce:write",
		"MERCHANT_COMMERCE_SCOPE_REQUIRED",
		"PUBLICATION_SCOPE_REQUIRED",
		"浏览器结果页明确显示授权完成后",
		"只运行一次 `viceme merchant onboarding status --merchant <merchant-account-id>`",
		"evidence <onboarding-id> --path <截图路径> --lock-version <当前版本>",
		"submit <onboarding-id> --lock-version <新版本>",
		"人工审核边界",
		"同一回合不得再次查询",
		"中文交流必须使用自然白话",
		"不得告诉用户正在使用哪个内置 Skill",
		"Profile 或 CLI 命令",
		"creatorIdentity.suggestedHandle",
		"viceme merchant onboarding apply --handle",
		"只能用小写字母、数字和短横线",
		"申请已经提交，接下来需要工作人员审核",
		"`error.code=INTERNAL_ERROR` 且 `retryable=true`",
		"立即重试一次同一条读取",
		"不得 `sleep`、轮询、启动后台进程",
		"不得读取发布流程的错误说明",
		"第二次返回任何失败都停止本次操作",
	} {
		if !strings.Contains(text, required) {
			t.Fatalf("creator onboarding Skill omitted human-review guard %q", required)
		}
	}
	if currentUser := strings.TrimSpace(os.Getenv("USER")); currentUser != "" && strings.Contains(strings.ToLower(text), strings.ToLower(currentUser)) {
		t.Fatal("creator onboarding Skill uses the current developer username as an example")
	}
}

func TestPublishRetryPolicyDoesNotOwnCreatorOnboardingReads(t *testing.T) {
	t.Parallel()

	errorsContent, err := fs.ReadFile(cliembed.EmbeddedSkills(), "viceme-publish/references/errors.md")
	if err != nil {
		t.Fatal(err)
	}
	text := string(errorsContent)
	for _, required := range []string{
		"发布命令（包括首次创建）的读取或写入",
		"本地已持久化的同一 Publication 或 client request identity",
		"不得因为首次响应未返回 Publication ID 就改变输入或创建另一项",
		"商家账户读取的错误全部交回 `$viceme-creator-onboarding`",
		"不得套用本发布错误说明",
	} {
		if !strings.Contains(text, required) {
			t.Fatalf("publish retry policy omitted ownership boundary %q", required)
		}
	}
}

func TestCoreSkillsKeepInternalToolNamesOutOfUserFacingProgress(t *testing.T) {
	t.Parallel()

	for _, relativePath := range []string{
		"viceme-shared/SKILL.md",
		"viceme-creator-onboarding/SKILL.md",
		"viceme-publish/SKILL.md",
	} {
		content, err := fs.ReadFile(cliembed.EmbeddedSkills(), relativePath)
		if err != nil {
			t.Fatalf("read embedded %s: %v", relativePath, err)
		}
		text := string(content)
		for _, required := range []string{
			"自然白话",
			"不得告诉用户正在使用哪个内置 Skill",
		} {
			if !strings.Contains(text, required) {
				t.Fatalf("embedded %s omitted user-facing language guard %q", relativePath, required)
			}
		}
	}
}

func TestCoreSkillsForbidWorkBuddyTaskListsAndKeepBlockingStepsGuided(t *testing.T) {
	t.Parallel()

	for _, relativePath := range []string{
		"viceme-shared/SKILL.md",
		"viceme-creator-onboarding/SKILL.md",
		"viceme-publish/SKILL.md",
	} {
		content, err := fs.ReadFile(cliembed.EmbeddedSkills(), relativePath)
		if err != nil {
			t.Fatalf("read embedded %s: %v", relativePath, err)
		}
		text := string(content)
		for _, required := range []string{"不得调用 `TaskCreate`", "`TaskUpdate`", "`TaskList`"} {
			if !strings.Contains(text, required) {
				t.Fatalf("embedded %s omitted WorkBuddy task-list guard %q", relativePath, required)
			}
		}
		if !regexp.MustCompile(`不得[^。\n]*计划`).MatchString(text) {
			t.Fatalf("embedded %s omitted the no-plan-display guard", relativePath)
		}
	}

	onboarding, err := fs.ReadFile(cliembed.EmbeddedSkills(), "viceme-creator-onboarding/SKILL.md")
	if err != nil {
		t.Fatal(err)
	}
	onboardingText := string(onboarding)
	for _, required := range []string{
		"需要重新登录，我现在为你打开登录页面。",
		"请在右侧完成登录，完成后我会自动继续。",
		"也可以在外部浏览器打开下面这个链接",
		"另起一行用 Markdown 链接格式输出",
		"当前命令实际返回的完整链接：`[打开登录页面](https://…)`",
		"登录完成，我继续确认创作者资格。",
		"保存返回的 `task_id`",
		"`present_files` 返回也不代表登录完成",
		"`TaskOutput(task_id=<同一个任务>, timeout=180000)`",
		"只要任务仍在运行，就不得结束当前回合、给出最终答复",
		"不能把一次 `TaskOutput` 的读取超时当成登录流程完成",
		"不得编造路径或用户名",
	} {
		if !strings.Contains(onboardingText, required) {
			t.Fatalf("creator onboarding omitted guided blocking-step contract %q", required)
		}
	}
	waitStages := []string{
		"后台启动一次 `viceme auth login`",
		"用一次短时 `TaskOutput`",
		"立即用内置 `present_files`",
		"页面打开后立即说",
		"必须立刻再次调用 `TaskOutput",
		"继续对同一个 `task_id` 调用 `TaskOutput`",
		"只有登录命令成功返回后",
	}
	previousWaitStage := -1
	for _, stage := range waitStages {
		current := strings.Index(onboardingText, stage)
		if current < 0 {
			t.Fatalf("creator onboarding omitted deterministic login wait stage %q", stage)
		}
		if current <= previousWaitStage {
			t.Fatalf("creator onboarding login wait stage %q is out of order", stage)
		}
		previousWaitStage = current
	}

	shared, err := fs.ReadFile(cliembed.EmbeddedSkills(), "viceme-shared/SKILL.md")
	if err != nil {
		t.Fatal(err)
	}
	sharedText := string(shared)
	for _, required := range []string{
		"`TaskOutput(task_id=<同一个任务>, timeout=180000)`",
		"发送提示不等于继续等待",
		"只要它仍在运行，就不得结束当前回合、给出最终答复",
		"一次 `TaskOutput` 的读取超时不是登录失败",
		"也可以在外部浏览器打开下面这个链接",
		"另起一行用 Markdown 链接格式输出",
		"不要直接贴裸链接，不得重建、缩短或复用旧链接",
	} {
		if !strings.Contains(sharedText, required) {
			t.Fatalf("shared skill omitted deterministic login wait contract %q", required)
		}
	}

	publish, err := fs.ReadFile(cliembed.EmbeddedSkills(), "viceme-publish/SKILL.md")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(publish), "它仍在等待登录时，本发布流程不得结束当前回合或给出最终答复") {
		t.Fatal("publish skill may finish while creator onboarding is still waiting for login")
	}

	workflow, err := fs.ReadFile(cliembed.EmbeddedSkills(), "viceme-publish/references/workflow.md")
	if err != nil {
		t.Fatal(err)
	}
	workflowText := string(workflow)
	stages := []string{
		"确认当前登录和创作者资格",
		"按来源完成且只完成必要的渠道确认",
		"创建或恢复同一私有草稿",
		"一次性补齐缺少的价格、文案和媒体",
		"只询问一次是否确认公开发布",
		"连续完成确认与公开发布",
	}
	previous := -1
	for _, stage := range stages {
		current := strings.Index(workflowText, stage)
		if current < 0 {
			t.Fatalf("publish workflow omitted fixed stage %q", stage)
		}
		if current <= previous {
			t.Fatalf("publish workflow stage %q is out of order", stage)
		}
		previous = current
	}
}

func TestPublishGithubFlowVerifiesOwnershipBeforeReadingSource(t *testing.T) {
	t.Parallel()
	const terminalReply = "最终答复只能是“当前环境还没有接好 GitHub 登录，暂时不能从 GitHub 发布。”这一句话"

	workflow, err := fs.ReadFile(cliembed.EmbeddedSkills(), "viceme-publish/references/workflow.md")
	if err != nil {
		t.Fatal(err)
	}
	text := string(workflow)
	for _, required := range []string{
		"在读取任何仓库内容或执行发布命令前",
		"viceme merchant channel github <merchant-id>",
		"只启动一次等待式 `viceme merchant channel github <merchant-id>`",
		"用 Bash 后台启动并保存 `task_id`",
		"用一次短时 `TaskOutput` 读取当前命令输出",
		"这次检查默认静默",
		"立即使用内置 `present_files` 在当前任务浏览器打开同一个链接",
		"也可以在外部浏览器打开下面这个链接",
		"另起一行用 Markdown 链接格式输出当前命令实际返回的完整 `https://` 链接：`[打开 GitHub 授权页面](https://…)`",
		"`TaskOutput(task_id=<同一个任务>, timeout=180000)`",
		"只要命令仍在运行，就继续读取同一个 `task_id`",
		"命令成功返回 `kind=verified` 后立即继续发布",
		"不得再次运行渠道命令、轮询状态、`sleep` 或启动另一后台任务",
		"不得要求用户回复“完成了”",
		"也不得创建任务列表",
		"绝不能使用 `curl`、`gh`、`git`、WebFetch、浏览器抓取或 raw GitHub URL 代替这一步",
		"用户未指定分支时省略 `--github-ref`",
		"全部由 Agent 自动派生，绝不向用户询问",
		terminalReply,
	} {
		if !strings.Contains(text, required) {
			t.Fatalf("publish GitHub workflow omitted guard %q", required)
		}
	}

	errorsContent, err := fs.ReadFile(cliembed.EmbeddedSkills(), "viceme-publish/references/errors.md")
	if err != nil {
		t.Fatal(err)
	}
	errorsText := string(errorsContent)
	for _, required := range []string{
		"OAUTH_PROVIDER_NOT_CONFIGURED",
		"确定性重试不会恢复",
		"不得 sleep、轮询、再次运行渠道命令",
		"不得继续追问是否切换来源",
		terminalReply,
	} {
		if !strings.Contains(errorsText, required) {
			t.Fatalf("publish error contract omitted OAuth configuration guard %q", required)
		}
	}
	for _, forbidden := range []string{
		"可以询问是否改用本地文件",
		"是否改用本地目录",
		"是否改用 ZIP",
		"用户之后主动提供本地目录",
	} {
		if strings.Contains(errorsText, forbidden) {
			t.Fatalf("publish error contract must end immediately instead of inviting source fallback %q", forbidden)
		}
	}

	skillContent, err := fs.ReadFile(cliembed.EmbeddedSkills(), "viceme-publish/SKILL.md")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(skillContent), terminalReply) {
		t.Fatalf("publish entrypoint omitted terminal GitHub configuration reply contract %q", terminalReply)
	}
}

func TestPublishDelegatesCreatorQualification(t *testing.T) {
	t.Parallel()
	for _, relativePath := range []string{
		"viceme-publish/SKILL.md",
		"viceme-publish/references/workflow.md",
		"viceme-publish/references/generic-product.md",
		"viceme-publish/references/errors.md",
	} {
		content, err := fs.ReadFile(cliembed.EmbeddedSkills(), relativePath)
		if err != nil {
			t.Fatal(err)
		}
		text := string(content)
		if !strings.Contains(text, "$viceme-creator-onboarding") {
			t.Fatalf("%s does not delegate creator qualification", relativePath)
		}
		for _, forbidden := range []string{"viceme auth login", "merchant onboarding apply", "claim-github", "claim-xiaohongshu"} {
			if strings.Contains(text, forbidden) {
				t.Fatalf("%s still owns creator onboarding command %q", relativePath, forbidden)
			}
		}
	}
	if _, err := fs.Stat(cliembed.EmbeddedSkills(), "viceme-publish/references/website-workflow.md"); err != nil {
		t.Fatalf("website workflow reference is missing: %v", err)
	}
	errorsContent, err := fs.ReadFile(cliembed.EmbeddedSkills(), "viceme-publish/references/errors.md")
	if err != nil {
		t.Fatal(err)
	}
	errorsText := string(errorsContent)
	for _, required := range []string{
		"MERCHANT_COMMERCE_SCOPE_REQUIRED",
		"MERCHANT_SELECTION_REQUIRED",
		"这个错误发生在创建发布记录之前",
		"不得声称存在可恢复的原 Publication",
		"恢复已有 Publication 时，原商家不可更换",
		"用户明确希望另起一次独立发布时",
		"本发布流程也不得自行查询或选择账户",
	} {
		if !strings.Contains(errorsText, required) {
			t.Fatalf("publish error contract omitted delegated Merchant selection guard %q", required)
		}
	}
	if strings.Contains(errorsText, "展示返回的有效商家") {
		t.Fatal("publish error contract still performs Merchant account selection")
	}
}

func TestPublishDoesNotAdvertiseLegacyWebsitePublication(t *testing.T) {
	t.Parallel()

	publish, err := fs.ReadFile(cliembed.EmbeddedSkills(), "viceme-publish/SKILL.md")
	if err != nil {
		t.Fatal(err)
	}
	text := string(publish)
	if !strings.Contains(text, "references/website-workflow.md") {
		t.Fatal("publish Skill does not route website publication to the verified Website Work workflow")
	}
	for _, forbidden := range []string{"网站发布目前尚未开放", "不得运行旧的 `viceme website publish`"} {
		if strings.Contains(text, forbidden) {
			t.Fatalf("publish Skill still carries the closed-website boundary %q", forbidden)
		}
	}
	metadata, err := fs.ReadFile(cliembed.EmbeddedSkills(), "viceme-publish/agents/openai.yaml")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(metadata), "网站作品") {
		t.Fatal("publish Skill metadata still advertises unavailable website publication")
	}
}

func TestEngagementDelegatesCreatorQualification(t *testing.T) {
	t.Parallel()

	content, err := fs.ReadFile(cliembed.EmbeddedSkills(), "viceme-engagement/SKILL.md")
	if err != nil {
		t.Fatal(err)
	}
	text := string(content)
	for _, required := range []string{"$viceme-creator-onboarding", "当前 CLI 上下文", "MerchantAccountMember(role=OWNER)"} {
		if !strings.Contains(text, required) {
			t.Fatalf("engagement omitted delegated creator qualification %q", required)
		}
	}
	for _, forbidden := range []string{"viceme auth status", "viceme auth login", "viceme merchant accounts", "merchant onboarding"} {
		if strings.Contains(text, forbidden) {
			t.Fatalf("engagement still owns creator onboarding command %q", forbidden)
		}
	}
}

func TestEngagementTipOnlyTargetsAnyPublishedMerchantWorkWithoutOriginGate(t *testing.T) {
	t.Parallel()

	content, err := fs.ReadFile(cliembed.EmbeddedSkills(), "viceme-engagement/SKILL.md")
	if err != nil {
		t.Fatal(err)
	}
	section := sectionBetween(string(content), "## 仅赞赏的 Work 选择", "## Website Work 与安全迁移")
	for _, required := range []string{
		"merchant work list", "owner.kind: MERCHANT", "owner.merchantAccountId", "status: PUBLISHED",
		"Work kind 不受限制", "$viceme-publish", "只承载 Tip UI 的宿主页不是作品证据",
		"不读取页面 loader 来确认 Work 身份", "不执行 Website ownership verification",
		"已有可选 Commerce Application 只能提供来源归因，不是 Tip 门禁",
	} {
		if !strings.Contains(section, required) {
			t.Fatalf("tip-only branch omitted Work boundary %q", required)
		}
	}
	for _, forbidden := range []string{
		`"kind": "WEBSITE"`, "canonicalOrigin", "website-verification create",
		"merchant commerce-application create", "merchant commerce-application update",
		"merchant commerce-application suspend", "merchant commerce-application activate",
	} {
		if strings.Contains(section, forbidden) {
			t.Fatalf("tip-only branch retained host gate %q", forbidden)
		}
	}
}

func TestTipBearingEngagementPreflightsExactReleaseBeforeMutation(t *testing.T) {
	t.Parallel()

	content, err := fs.ReadFile(cliembed.EmbeddedSkills(), "viceme-engagement/SKILL.md")
	if err != nil {
		t.Fatal(err)
	}
	text := string(content)
	for _, required := range []string{
		"https://s3.viceme.cn/viceme-sdk/0.5.0/index.js",
		"https://s3.viceme.cn/viceme-sdk/0.5.0/tip.js",
		"https://s3.viceme.ai/viceme-sdk/0.5.0/index.js",
		"https://s3.viceme.ai/viceme-sdk/0.5.0/tip.js",
		"https://s3.viceme.cn/viceme-sdk/0.5.0/danmaku.js",
		"--connect-timeout 5", "--max-time 15", "--write-out '%{http_code}'",
		`"$asset_url")" || exit 1`, `test "$http_code" = "200" || exit 1`,
		"不得跟随或接受重定向", "npm view @viceme-ai/sdk@0.5.0 version --json",
		"--fetch-timeout=15000 --fetch-retries=0", "--registry=https://registry.npmjs.org",
		"--@viceme-ai:registry=https://registry.npmjs.org", "latest", "声明式或全局 loader",
	} {
		if !strings.Contains(text, required) {
			t.Fatalf("Tip preflight omitted exact release guard %q", required)
		}
	}
	preflight := strings.Index(text, "https://s3.viceme.cn/viceme-sdk/0.5.0/index.js")
	mutation := strings.Index(text, "merchant work sdk-access create")
	if preflight < 0 || mutation < 0 || preflight >= mutation {
		t.Fatal("Tip release preflight does not precede SDK access mutation")
	}
	for _, match := range regexp.MustCompile(`(?:viceme-sdk/|@viceme-ai/sdk@)(\d+\.\d+\.\d+)`).FindAllStringSubmatch(text, -1) {
		if match[1] != "0.5.0" {
			t.Fatalf("engagement references non-target SDK version %q", match[1])
		}
	}
}

func TestEngagementPreservesCompleteSDKAccessSnapshotAndPermanentKeys(t *testing.T) {
	t.Parallel()

	bundle := readOfficialSkillBundle(t, "viceme-engagement")
	for _, required := range []string{
		"完整 hosted `features`", "完整 `accessFeatures`", "精确 `configVersion`",
		"现有 `features` 与本次分支请求的并集", "--feature danmaku", "--feature tip",
		"不传 `--follow`、`--purchase` 或 `--clear-access`", "原样写回",
		"create 一次返回 `keys.test` 与 `keys.live`", "不得轮换", "configVersion` 单调增加",
		"原样保留对应 `accessFeatures`", "--clear-hosted", "sdk-access disable",
	} {
		if !strings.Contains(bundle, required) {
			t.Fatalf("engagement omitted complete SDK access contract %q", required)
		}
	}
}

func TestEngagementDoesNotMutateCommerceApplications(t *testing.T) {
	t.Parallel()

	bundle := readOfficialSkillBundle(t, "viceme-engagement")
	for _, forbidden := range []string{
		"merchant commerce-application create", "merchant commerce-application update",
		"merchant commerce-application suspend", "merchant commerce-application activate",
	} {
		if strings.Contains(bundle, forbidden) {
			t.Fatalf("engagement retained Commerce Application mutation %q", forbidden)
		}
	}
	for _, required := range []string{
		"Tip 本身不增加 Origin 或 Application 门禁",
		"组合中的 Tip 不触发任何 `WEBSITE_WIDGET` 创建、更新、暂停或激活",
		"Website 的 follow/paid `WEBSITE_WIDGET` 与 `HOSTED_CHECKOUT`",
	} {
		if !strings.Contains(bundle, required) {
			t.Fatalf("engagement omitted Commerce Application ownership boundary %q", required)
		}
	}
}

func TestEngagementHeadlessContractExposesOnlyPublicFacade(t *testing.T) {
	t.Parallel()

	content, err := fs.ReadFile(cliembed.EmbeddedSkills(), "viceme-engagement/references/integration-contract.md")
	if err != nil {
		t.Fatal(err)
	}
	text := string(content)
	for _, required := range []string{
		"GET /v1/work-sdk/:workKey/tip-config", `credentials: "omit"`, `redirect: "error"`, "AbortSignal",
		"8 秒", "16 KiB", "TIP_CONFIG_CREDENTIALS_NOT_ALLOWED", "sourceOrigin", "no-referrer", "fail closed",
		"viceme:tip-headless-ready", "viceme:tip-headless-init", "viceme:tip-headless-result",
		"event.origin", "event.source", "channel", "mode=headless", "PAID", "CANCELLED", "UNKNOWN",
	} {
		if !strings.Contains(text, required) {
			t.Fatalf("Headless contract omitted public boundary %q", required)
		}
	}

	var examples []string
	for _, language := range []string{"js", "javascript", "ts", "typescript"} {
		examples = append(examples, fencedBlocks(text, language)...)
	}
	foundHeadless := false
	for index, example := range examples {
		if !strings.Contains(example, "createTip(") || !strings.Contains(example, ".open(") {
			continue
		}
		foundHeadless = true
		for _, required := range []string{"createViceMe", "createTip", "getConfig", ".open(", "PAID", "CANCELLED", "UNKNOWN", "destroy"} {
			if !strings.Contains(example, required) {
				t.Fatalf("Headless example %d omitted facade token %q", index, required)
			}
		}
		lower := strings.ToLower(example)
		for _, forbidden := range []string{"fetch(", "xmlhttprequest", "/tip-orders", "/orders/", "handofftoken", "orderno", "paymentaction"} {
			if strings.Contains(lower, forbidden) {
				t.Fatalf("Headless example %d exposed payment internal %q", index, forbidden)
			}
		}
	}
	if !foundHeadless {
		t.Fatal("engagement reference contains no Headless Tip example")
	}
}

func TestEngagementExactESMExamplesOwnTheirLifecycles(t *testing.T) {
	t.Parallel()

	content, err := fs.ReadFile(cliembed.EmbeddedSkills(), "viceme-engagement/references/integration-contract.md")
	if err != nil {
		t.Fatal(err)
	}
	text := string(content)
	for _, required := range []string{
		`from "https://s3.viceme.cn/viceme-sdk/0.5.0/index.js"`,
		`from "https://s3.viceme.cn/viceme-sdk/0.5.0/danmaku.js"`,
		`from "https://s3.viceme.cn/viceme-sdk/0.5.0/tip.js"`,
		"mountDanmaku(", "mountTip(", "createTip(", "Promise.allSettled", "tip.destroy();",
		"danmakuHandle.destroy();", "client.destroy();", "Local Fake", "SANDBOX", "keys.test", "keys.live",
	} {
		if !strings.Contains(text, required) {
			t.Fatalf("ESM lifecycle contract omitted %q", required)
		}
	}
	for _, block := range fencedBlocks(text, "html") {
		if strings.Contains(block, "createTip(") && strings.Contains(block, "mountTip(") {
			t.Fatal("one ESM route mounts both Headless and official Tip UI")
		}
		for _, forbidden := range []string{"/viceme-sdk/v1", "data-viceme-", "window.ViceMe"} {
			if strings.Contains(block, forbidden) {
				t.Fatalf("new ESM example retained legacy integration %q", forbidden)
			}
		}
	}
}

func TestWebsitePublicationUsesCurrentWorkBoundary(t *testing.T) {
	t.Parallel()

	publish, err := fs.ReadFile(cliembed.EmbeddedSkills(), "viceme-publish/SKILL.md")
	if err != nil {
		t.Fatal(err)
	}
	text := string(publish)
	for _, required := range []string{
		"网站——创作者自有网站",
		"website-workflow.md",
		"已验证的 Website Work",
		"网站本身不创建 Product",
		"同一发布流程中配置关注与付费解锁",
	} {
		if !strings.Contains(text, required) {
			t.Fatalf("publish Skill omitted the current website Work boundary %q", required)
		}
	}
	if strings.Contains(text, "Payment integration remains a documented future capability") {
		t.Fatal("publish Skill still describes Website Widget tips as unavailable")
	}
}

func TestPublishReturnsInteractionRequestsToUnifiedSkill(t *testing.T) {
	t.Parallel()

	for _, relativePath := range []string{
		"viceme-publish/SKILL.md",
		"viceme-publish/references/workflow.md",
		"viceme-publish/references/generic-product.md",
		"viceme-publish/references/website-workflow.md",
	} {
		content, err := fs.ReadFile(cliembed.EmbeddedSkills(), relativePath)
		if err != nil {
			t.Fatalf("read embedded %s: %v", relativePath, err)
		}
		text := string(content)
		if !strings.Contains(text, "$viceme-engagement") {
			t.Fatalf("%s does not return Tip/Danmaku work to the unified Skill", relativePath)
		}
		for _, retired := range []string{"viceme-tip", "viceme-danmaku"} {
			if strings.Contains(text, retired) {
				t.Fatalf("%s still routes to retired Skill %q", relativePath, retired)
			}
		}
	}

	website, err := fs.ReadFile(cliembed.EmbeddedSkills(), "viceme-publish/references/website-workflow.md")
	if err != nil {
		t.Fatal(err)
	}
	for _, required := range []string{
		"Website Widget 与 `HOSTED_CHECKOUT` 只属于这里明确配置的 Website access",
		"不是 Standalone Tip 门禁", "Engagement 必须原样保留本流程写入的完整 `accessFeatures`",
	} {
		if !strings.Contains(string(website), required) {
			t.Fatalf("website publication omitted access/Tip ownership boundary %q", required)
		}
	}
}

func TestWebsiteWorkSelectionDisambiguatesDuplicateOrigins(t *testing.T) {
	t.Parallel()

	tests := []struct {
		path     string
		required []string
	}{
		{
			path: "viceme-engagement/SKILL.md",
			required: []string{
				"页面没有可验证的当前或历史 loader 时",
				"0 个候选时才创建新 Work",
				"恰好 1 个候选时复用",
				"多个候选时，在任何 Work、Website Verification、DNS、SDK access 或页面写入前停止",
				"请用户按 Work ID 选择",
				"不得默认选择第一项、最新项、`PUBLISHED` 项或 `VERIFIED` 项",
			},
		},
		{
			path: "viceme-publish/references/website-workflow.md",
			required: []string{
				"0 个候选时才创建新 Work",
				"恰好 1 个候选时复用",
				"多个候选时，在任何 Work、Website Verification、DNS、SDK access 或页面写入前停止",
				"请用户按 Work ID 选择",
				"不得默认选择第一项、最新项、`PUBLISHED` 项或 `VERIFIED` 项",
			},
		},
	}

	for _, test := range tests {
		content, err := fs.ReadFile(cliembed.EmbeddedSkills(), test.path)
		if err != nil {
			t.Fatalf("read embedded %s: %v", test.path, err)
		}
		text := strings.Join(strings.Fields(string(content)), " ")
		for _, required := range test.required {
			if !strings.Contains(text, required) {
				t.Fatalf("%s omitted duplicate-Origin disambiguation contract %q", test.path, required)
			}
		}
	}
}

func TestWebsiteAccessConfigurationBelongsToPublish(t *testing.T) {
	t.Parallel()

	publish := readOfficialSkillBundle(t, "viceme-publish")
	for _, required := range []string{
		"merchant work sdk-access get",
		"merchant work sdk-access create",
		"merchant work sdk-access update",
		"--expected-config-version",
		"--clear-access",
		"登录不等于关注",
	} {
		if !strings.Contains(publish, required) {
			t.Fatalf("publish Skill omitted Website access publication contract %q", required)
		}
	}

	access := readOfficialSkillBundle(t, "viceme-access")
	for _, forbidden := range []string{
		"viceme access",
		".viceme/access.yaml",
		"merchant work sdk-access",
		"coverUrls",
		"profile-covers",
	} {
		if strings.Contains(access, forbidden) {
			t.Fatalf("access Skill still owns removed publication or cover contract %q", forbidden)
		}
	}
	for _, required := range []string{
		"只修改创作者网站的宿主代码",
		"缺少发布结果或平台配置时立即交回 `$viceme-publish`",
		"登录不等于关注",
		"不展示最近作品封面",
	} {
		if !strings.Contains(access, required) {
			t.Fatalf("access Skill omitted host-integration boundary %q", required)
		}
	}
}

func sectionBetween(text, start, end string) string {
	startOffset := strings.Index(text, start)
	if startOffset < 0 {
		return ""
	}
	section := text[startOffset:]
	if endOffset := strings.Index(section, end); endOffset >= 0 {
		section = section[:endOffset]
	}
	return section
}

func fencedBlocks(text, language string) []string {
	matches := regexp.MustCompile("(?s)```"+regexp.QuoteMeta(language)+"\\s*(.*?)\\s*```").FindAllStringSubmatch(text, -1)
	blocks := make([]string, 0, len(matches))
	for _, match := range matches {
		blocks = append(blocks, match[1])
	}
	return blocks
}
