package cli

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/fuchigta/spotter/internal/config"
)

const presetWithGuard = "preset: minimal\nchecks:\n  config-guard:\n    type: config-guard\n"

func TestRunConfigGuardCatchesPresetLoosening(t *testing.T) {
	const guardOnly = "checks:\n  config-guard:\n    type: config-guard\n"

	tests := []struct {
		name    string
		target  string
		message string
		want    []string // 違反として出る文言。空なら合格
	}{
		{
			name:    "preset の行を消した",
			target:  guardOnly,
			message: "chore: 設定を整理する\n",
			want:    []string{"checks.unwanted-files（検査が削除されました）", "checks.doc-links（検査が削除されました）"},
		},
		{
			name:    "config-guard ごと消した",
			target:  "checks: {}\n",
			message: "chore: 設定を整理する\n",
			want:    []string{"checks.unwanted-files（", "checks.config-guard（"},
		},
		{
			name:    "プリセット由来の検査を弱い定義で上書きした",
			target:  presetWithGuard + "  unwanted-files:\n    type: unwanted-files\n    deny:\n      - { paths: '**/*.log', reason: ログ }\n",
			message: "chore: 設定を整理する\n",
			want:    []string{"checks.unwanted-files.max_bytes", "checks.unwanted-files.deny"},
		},
		{
			name:    "消えた検査ごとに対象を絞って免除できる",
			target:  guardOnly,
			message: "chore: 設定を整理する\n\nConfig-Guard: skip[checks.unwanted-files,checks.doc-links] 別のツールに任せるため\n",
		},
		{
			name:    "プリセットを足すのは緩和ではない",
			target:  strings.Replace(presetWithGuard, "minimal", "[minimal, go]", 1),
			message: "chore: 設定を整理する\n",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := newCheckTestRepo(t)
			writeAndCommitSpotterYML(t, dir, presetWithGuard, "add preset")
			stageSpotterYML(t, dir, tt.target)
			msg := writeMessageFile(t, dir, tt.message)
			t.Chdir(dir)

			var stdout, stderr bytes.Buffer
			err := runCheck(&stdout, &stderr, ".spotter.yml", msg, "", "config-guard")
			if len(tt.want) == 0 {
				if err != nil {
					t.Fatalf("合格のはず, got %v (stderr=%s)", err, stderr.String())
				}
				return
			}
			if !errors.Is(err, ErrCheckFailed) {
				t.Fatalf("ErrCheckFailed のはず, got %v (stderr=%s)", err, stderr.String())
			}
			for _, want := range tt.want {
				if !strings.Contains(stderr.String(), want) {
					t.Errorf("違反に %q がありません: %s", want, stderr.String())
				}
			}
		})
	}
}

func TestRunCheckRunsPresetChecks(t *testing.T) {
	dir := newCheckTestRepo(t)
	stageSpotterYML(t, dir, "preset: minimal\n")
	if err := os.WriteFile(filepath.Join(dir, "debug.log"), []byte("x\n"), 0o644); err != nil {
		t.Fatalf("ファイルの作成に失敗しました: %v", err)
	}
	runGitCLIForCheckTest(t, dir, "add", "debug.log")
	msg := writeMessageFile(t, dir, "feat: 何か\n")
	t.Chdir(dir)

	var stdout, stderr bytes.Buffer
	err := runCheck(&stdout, &stderr, ".spotter.yml", msg, "", "")
	if !errors.Is(err, ErrCheckFailed) {
		t.Fatalf("ErrCheckFailed のはず, got %v (stderr=%s)", err, stderr.String())
	}
	if !strings.Contains(stderr.String(), "debug.log") {
		t.Errorf("unwanted-files の違反がありません: %s", stderr.String())
	}
}

// TestPrintConfiguredChecksPreset は、どのプリセットの検査も組み立てられて doctor の一覧に
// 由来つきで並び、利用者が書いた検査には由来が付かないことを確かめる。
func TestPrintConfiguredChecksPreset(t *testing.T) {
	path := filepath.Join(t.TempDir(), ".spotter.yml")
	content := "preset: [go, minimal]\nchecks:\n  diff-size:\n    type: diff-size\n    max_files: 5\n"
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("設定の作成に失敗しました: %v", err)
	}
	cfg, err := config.Load(path)
	if err != nil {
		t.Fatalf("Load() error: %v", err)
	}

	var stdout bytes.Buffer
	if failed := printConfiguredChecks(&stdout, cfg); failed {
		t.Fatalf("プリセットの検査を組み立てられません: %s", stdout.String())
	}
	want := strings.Join([]string{
		"  - commit-subject（type=commit-subject, granularity=per-commit, preset=go）",
		"  - companion-files（type=companion-files, granularity=squashed, preset=go）",
		"  - diff-content（type=diff-content, granularity=per-commit, preset=go）",
		"  - diff-size（type=diff-size, granularity=per-commit）",
		"  - doc-links（type=doc-links, granularity=worktree, preset=minimal）",
		"  - doc-paths（type=doc-paths, granularity=worktree, preset=go）",
		"  - unwanted-files（type=unwanted-files, granularity=per-commit, preset=minimal）",
	}, "\n") + "\n"
	if got := stdout.String(); got != want {
		t.Errorf("一覧 =\n%s\nwant\n%s", got, want)
	}
}
