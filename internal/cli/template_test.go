package cli

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

// repoTemplate は、fixture の定型手順で作ったリポジトリをパッケージ内で 1 回だけ作り、
// 各テストにはそのコピーを渡す。Windows では git の起動 1 回が数十〜百ミリ秒かかり、
// 同じ手順を fixture ごとに繰り返すとテスト時間の大半を占めるため。テンプレート自体は
// テストから書き換えない（コピーだけを渡す）。
type repoTemplate struct {
	build func(dir string) error

	once sync.Once
	dir  string
	err  error
}

var (
	templateDirsMu sync.Mutex
	templateDirs   []string
)

// removeTemplates は作ったテンプレートを消す。TestMain が m.Run の後に呼ぶ。
func removeTemplates() {
	templateDirsMu.Lock()
	defer templateDirsMu.Unlock()
	for _, dir := range templateDirs {
		if err := os.RemoveAll(dir); err != nil {
			fmt.Fprintf(os.Stderr, "cli: テンプレート %s の削除に失敗しました: %v\n", dir, err)
		}
	}
	templateDirs = nil
}

// copyTo はテンプレートを（初回だけ作ってから）t.TempDir() にコピーし、そのパスを返す。
func (rt *repoTemplate) copyTo(t *testing.T) string {
	t.Helper()
	rt.once.Do(func() {
		dir, err := os.MkdirTemp("", "spotter-cli-template-")
		if err != nil {
			rt.err = err
			return
		}
		templateDirsMu.Lock()
		templateDirs = append(templateDirs, dir)
		templateDirsMu.Unlock()
		rt.dir = dir
		rt.err = rt.build(dir)
	})
	if rt.err != nil {
		t.Fatalf("テンプレートリポジトリの作成に失敗しました: %v", rt.err)
	}
	dst := t.TempDir()
	if err := os.CopyFS(dst, os.DirFS(rt.dir)); err != nil {
		t.Fatalf("テンプレートリポジトリのコピーに失敗しました: %v", err)
	}
	return dst
}

// runGitForTemplate はテンプレート作成用の git 起動。sync.Once の中では特定のテストの
// t で止められないため、失敗は error で返す。
func runGitForTemplate(dir string, args ...string) error {
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("git %s: %w\n%s", strings.Join(args, " "), err, out)
	}
	return nil
}

// disableAutoMaintenance は gitDir（作業リポジトリなら .git、bare ならリポジトリ自身）の config に
// git の自動メンテナンスを止める設定を書き足す。commit・push・fetch の後に git がバックグラウンドで
// 始めるメンテナンスは .git/objects/maintenance.lock を作っては消すため、os.CopyFS がテンプレートを
// 写している途中で列挙済みの lock が消えるとコピーが失敗する。config はコピーにも含まれるので、
// コピー先の git 操作でも起きなくなる。git config を起動せずに書くのは、git の起動回数を増やさないため。
func disableAutoMaintenance(gitDir string) error {
	f, err := os.OpenFile(filepath.Join(gitDir, "config"), os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		return err
	}
	if _, err := f.WriteString("[maintenance]\n\tauto = false\n[gc]\n\tauto = 0\n"); err != nil {
		_ = f.Close()
		return err
	}
	return f.Close()
}

func runGitsForTemplate(dir string, cmds ...[]string) error {
	for _, args := range cmds {
		if err := runGitForTemplate(dir, args...); err != nil {
			return err
		}
	}
	return nil
}

// buildCheckTestRepo は newCheckTestRepo の初回コミット（a.txt に "a\n"、メッセージ "1st"）
// までを dir に作る。
func buildCheckTestRepo(dir string) error {
	if err := runGitForTemplate(dir, "init", "-q", "-b", "main"); err != nil {
		return err
	}
	if err := disableAutoMaintenance(filepath.Join(dir, ".git")); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(dir, "a.txt"), []byte("a\n"), 0o644); err != nil {
		return err
	}
	return runGitsForTemplate(dir,
		[]string{"add", "a.txt"},
		[]string{"commit", "-q", "-m", "1st"},
	)
}

// buildPrePushTestRepo は dir/local に buildCheckTestRepo の作業リポジトリ、dir/remote に
// その origin の bare リポジトリを作り、main を push・fetch した状態にする。
func buildPrePushTestRepo(dir string) error {
	local, remote := filepath.Join(dir, "local"), filepath.Join(dir, "remote")
	for _, d := range []string{local, remote} {
		if err := os.Mkdir(d, 0o755); err != nil {
			return err
		}
	}
	if err := buildCheckTestRepo(local); err != nil {
		return err
	}
	if err := runGitForTemplate(remote, "init", "-q", "--bare"); err != nil {
		return err
	}
	if err := disableAutoMaintenance(remote); err != nil {
		return err
	}
	return runGitsForTemplate(local,
		[]string{"remote", "add", "origin", remote},
		[]string{"push", "-q", "origin", "main"},
		[]string{"fetch", "-q", "origin"},
	)
}

// buildPrePushTestRepoWithConfig は buildPrePushTestRepo に加え、writeUnwantedFilesConfig と
// 同じ .spotter.yml のコミットを origin まで push・fetch した状態にする。
func buildPrePushTestRepoWithConfig(dir string) error {
	if err := buildPrePushTestRepo(dir); err != nil {
		return err
	}
	local := filepath.Join(dir, "local")
	if err := os.WriteFile(filepath.Join(local, ".spotter.yml"), []byte(unwantedFilesConfigYAML), 0o644); err != nil {
		return err
	}
	return runGitsForTemplate(local,
		[]string{"add", ".spotter.yml"},
		[]string{"commit", "-q", "-m", "add config"},
		[]string{"push", "-q", "origin", "main"},
		[]string{"fetch", "-q", "origin"},
	)
}

var (
	checkTestRepoTemplate             = &repoTemplate{build: buildCheckTestRepo}
	prePushTestRepoTemplate           = &repoTemplate{build: buildPrePushTestRepo}
	prePushTestRepoWithConfigTemplate = &repoTemplate{build: buildPrePushTestRepoWithConfig}
)

// copyPrePushTemplate は pre-push 用のテンプレートをコピーし、origin の URL をコピー先の
// bare リポジトリに向け直す（テンプレートの remote を指したままだと push がテンプレートを
// 書き換えてしまう）。
func copyPrePushTemplate(t *testing.T, rt *repoTemplate) (local, remote string) {
	t.Helper()
	dir := rt.copyTo(t)
	local, remote = filepath.Join(dir, "local"), filepath.Join(dir, "remote")
	runGitCLIForCheckTest(t, local, "remote", "set-url", "origin", remote)
	return local, remote
}

// TestRepoTemplateCopiesAreCleanAndIndependent は、テンプレートのコピーが（index の stat
// 情報が古くても）clean な作業ツリーとして見え、コピー先での push がテンプレート側の
// remote に届かないことを確かめる。
func TestRepoTemplateCopiesAreCleanAndIndependent(t *testing.T) {
	tests := []struct {
		name string
		copy func(t *testing.T) (local, remote string)
	}{
		{"newCheckTestRepo", func(t *testing.T) (string, string) { t.Helper(); return newCheckTestRepo(t), "" }},
		{"newPrePushTestRepo", newPrePushTestRepo},
		{"newPrePushTestRepoWithConfig", newPrePushTestRepoWithConfig},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			local, remote := tt.copy(t)
			if got := runGitCLIForCheckTest(t, local, "status", "--porcelain"); got != "" {
				t.Fatalf("コピー直後の作業ツリーは clean のはず, got %q", got)
			}
			if remote == "" {
				return
			}
			if got := runGitCLIForCheckTest(t, local, "remote", "get-url", "origin"); got != remote {
				t.Fatalf("origin はコピー先の bare リポジトリを指すはず, got %q, want %q", got, remote)
			}
			writeFileAndStage(t, local, "new.txt", "new\n")
			runGitCLIForCheckTest(t, local, "commit", "-q", "-m", "new")
			runGitCLIForCheckTest(t, local, "push", "-q", "origin", "main")
			head := runGitCLIForCheckTest(t, local, "rev-parse", "HEAD")
			if got := runGitCLIForCheckTest(t, remote, "rev-parse", "main"); got != head {
				t.Errorf("コピー先の remote の main は push した HEAD のはず, got %q, want %q", got, head)
			}

			// 同じテンプレートの次のコピーには、前のコピーでの push が届いていない。
			_, remote2 := tt.copy(t)
			if got := runGitCLIForCheckTest(t, remote2, "rev-parse", "main"); got == head {
				t.Errorf("前のコピーでの push がテンプレートの remote に漏れている: main = %q", got)
			}
		})
	}
}

// TestRepoTemplateCopiesDisableAutoMaintenance は、テンプレートのコピー（bare の remote も含む）で
// git の自動メンテナンスが無効になっていることを確かめる。
func TestRepoTemplateCopiesDisableAutoMaintenance(t *testing.T) {
	tests := []struct {
		name string
		copy func(t *testing.T) (local, remote string)
	}{
		{"newCheckTestRepo", func(t *testing.T) (string, string) { t.Helper(); return newCheckTestRepo(t), "" }},
		{"newPrePushTestRepo", newPrePushTestRepo},
		{"newPrePushTestRepoWithConfig", newPrePushTestRepoWithConfig},
	}
	const want = "maintenance.auto false\ngc.auto 0"
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			local, remote := tt.copy(t)
			for _, dir := range []string{local, remote} {
				if dir == "" {
					continue
				}
				if got := runGitCLIForCheckTest(t, dir, "config", "--get-regexp", `^(maintenance|gc)\.auto$`); got != want {
					t.Errorf("%s の自動メンテナンスの設定 = %q, want %q", dir, got, want)
				}
			}
		})
	}
}
