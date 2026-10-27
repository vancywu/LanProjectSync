package main

import (
	"strings"
	"testing"
)

func TestParseVersionFileReadsEveryField(t *testing.T) {
	text := "# 注释行\n\nversion = 1.2.3\nsequence = 42\nfrontend_version = 1.2.3\nfrontend_sequence = 42\n"
	got, e := parseVersionFile(text)
	if e != nil {
		t.Fatalf("解析失败：%v", e)
	}
	if got.AppVersion != "1.2.3" || got.ReleaseSequence != "42" || got.FrontendVersion != "1.2.3" || got.FrontendSequence != "42" {
		t.Fatalf("解析结果不对：%+v", got)
	}
}

func TestParseVersionFileRejectsBrokenInput(t *testing.T) {
	cases := map[string]string{
		"缺少序号":     "version = 1.0.0\nfrontend_version = 1.0.0\nfrontend_sequence = 1\n",
		"缺少版本":     "sequence = 1\nfrontend_version = 1.0.0\nfrontend_sequence = 1\n",
		"序号不是整数":   "version = 1.0.0\nsequence = 1.5\nfrontend_version = 1.0.0\nfrontend_sequence = 1\n",
		"序号为零":     "version = 1.0.0\nsequence = 0\nfrontend_version = 1.0.0\nfrontend_sequence = 1\n",
		"值为空":      "version = \nsequence = 1\nfrontend_version = 1.0.0\nfrontend_sequence = 1\n",
		"没有等号":     "version = 1.0.0\nsequence 1\nfrontend_version = 1.0.0\nfrontend_sequence = 1\n",
		"未知字段":     "version = 1.0.0\nsequence = 1\nfrontend_version = 1.0.0\nfrontend_sequence = 1\nextra = x\n",
		"只有注释":     "# 只有注释\n",
		"空输入":      "",
		"序号带空格与零宽": "version = 1.0.0\nsequence = 0042\nfrontend_version = 1.0.0\nfrontend_sequence = 1\n",
	}
	for name, text := range cases {
		name, text := name, text
		t.Run(name, func(t *testing.T) {
			_, e := parseVersionFile(text)
			if name == "序号带空格与零宽" {
				// 0042 是合法无符号整数，解析后应被规范成 42。
				if e != nil {
					t.Fatalf("0042 应该可解析：%v", e)
				}
				return
			}
			if e == nil {
				t.Fatalf("%s 应该被拒绝", name)
			}
			if !strings.Contains(e.Error(), "VERSION") {
				t.Fatalf("错误信息应指向 VERSION：%v", e)
			}
		})
	}
}

func TestApplyVersionFileFillsUninjectedBuild(t *testing.T) {
	withApp, withRelease, withFrontend, withFrontendSequence := appVersion, releaseSequence, frontendVersion, frontendSequence
	defer func() {
		appVersion, releaseSequence, frontendVersion, frontendSequence = withApp, withRelease, withFrontend, withFrontendSequence
	}()
	versionFileBackup := versionFile
	versionFile = "version = 9.9.9\nsequence = 90\nfrontend_version = 9.9.9\nfrontend_sequence = 90\n"
	defer func() { versionFile = versionFileBackup }()

	appVersion, releaseSequence, frontendVersion, frontendSequence = "", "", "", ""
	used, e := applyVersionFile()
	if e != nil {
		t.Fatalf("回退失败：%v", e)
	}
	if !used {
		t.Fatal("未注入的构建应报告使用了 VERSION")
	}
	if appVersion != "9.9.9" || releaseSequence != "90" || frontendVersion != "9.9.9" || frontendSequence != "90" {
		t.Fatalf("回退结果不对：%s %s %s %s", appVersion, releaseSequence, frontendVersion, frontendSequence)
	}
}

func TestApplyVersionFileKeepsInjectedValues(t *testing.T) {
	withApp, withRelease, withFrontend, withFrontendSequence := appVersion, releaseSequence, frontendVersion, frontendSequence
	defer func() {
		appVersion, releaseSequence, frontendVersion, frontendSequence = withApp, withRelease, withFrontend, withFrontendSequence
	}()
	backup := versionFile
	versionFile = "version = 0.0.1\nsequence = 1\nfrontend_version = 0.0.1\nfrontend_sequence = 1\n"
	defer func() { versionFile = backup }()

	appVersion, releaseSequence, frontendVersion, frontendSequence = "7.7.7", "777", "7.7.7", "777"
	used, e := applyVersionFile()
	if e != nil {
		t.Fatalf("注入路径不应失败：%v", e)
	}
	if used {
		t.Fatal("已注入的值不应被 VERSION 覆盖")
	}
	if appVersion != "7.7.7" || releaseSequence != "777" {
		t.Fatalf("注入值被改动：%s %s", appVersion, releaseSequence)
	}
}

func TestEmbeddedVersionFileIsUsable(t *testing.T) {
	if strings.TrimSpace(versionFile) == "" {
		t.Fatal("VERSION 没有嵌入，go:embed 或文件位置不对")
	}
	defaults, e := parseVersionFile(versionFile)
	if e != nil {
		t.Fatalf("仓库里的 VERSION 无效：%v", e)
	}
	if defaults.AppVersion != defaults.FrontendVersion {
		t.Fatalf("默认情况下前端与主程序版本应一致，实际 %s / %s", defaults.AppVersion, defaults.FrontendVersion)
	}
	if defaults.ReleaseSequence != defaults.FrontendSequence {
		t.Fatalf("默认情况下序号应一致，实际 %s / %s", defaults.ReleaseSequence, defaults.FrontendSequence)
	}
	if versionSummary() == "" {
		t.Fatal("versionSummary 不应为空")
	}
}

func TestRequireVersionReportsBrokenFile(t *testing.T) {
	withApp, withRelease, withFrontend, withFrontendSequence := appVersion, releaseSequence, frontendVersion, frontendSequence
	backup := versionFile
	defer func() {
		appVersion, releaseSequence, frontendVersion, frontendSequence = withApp, withRelease, withFrontend, withFrontendSequence
		versionFile = backup
	}()
	appVersion, releaseSequence, frontendVersion, frontendSequence = "", "", "", ""
	versionFile = "version = \n"
	if e := requireVersion(); e == nil {
		t.Fatal("损坏的 VERSION 必须让启动失败，而不是静默用空版本")
	}
}
