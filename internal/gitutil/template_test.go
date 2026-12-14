package gitutil_test

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

// testRepoTemplate は newTestRepo の定型手順（init から初回コミットまで）で作った
// リポジトリで、パッケージ内で 1 回だけ作り、各テストにはそのコピーを渡す。Windows では
// git の起動 1 回が数十〜百ミリ秒かかり、同じ手順をテストごとに繰り返すとテスト時間の
// 大半を占めるため。テンプレート自体はテストから書き換えない。
var testRepoTemplate struct {
	once sync.Once
	dir  string
	sha  string
	err  error
}

// buildTestRepoTemplate は dir に a.txt（"a\n"）を "1st" でコミットした main ブランチの
// リポジトリを作り、そのコミットの SHA を返す。sync.Once の中では特定のテストの t で
// 止められないため、失敗は error で返す。
func buildTestRepoTemplate(dir string) (string, error) {
	git := func(args ...string) (string, error) {
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		out, err := cmd.CombinedOutput()
		if err != nil {
			return "", fmt.Errorf("git %s: %w\n%s", strings.Join(args, " "), err, out)
		}
		return strings.TrimSpace(string(out)), nil
	}
	if _, err := git("init", "-q", "-b", "main"); err != nil {
		return "", err
	}
	if err := disableAutoMaintenance(filepath.Join(dir, ".git")); err != nil {
		return "", err
	}
	if err := os.WriteFile(filepath.Join(dir, "a.txt"), []byte("a\n"), 0o644); err != nil {
		return "", err
	}
	for _, args := range [][]string{{"add", "a.txt"}, {"commit", "-q", "-m", "1st"}} {
		if _, err := git(args...); err != nil {
			return "", err
		}
	}
	return git("rev-parse", "HEAD")
}

// disableAutoMaintenance は gitDir の config に git の自動メンテナンスを止める設定を書き足す。
// git がバックグラウンドで始めるメンテナンスは .git/objects/maintenance.lock を作っては消すため、
// os.CopyFS がテンプレートを写している途中で列挙済みの lock が消えるとコピーが失敗する。
// config はコピーにも含まれるので、コピー先の git 操作でも起きなくなる。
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

// copyTestRepoTemplate はテンプレートを（初回だけ作ってから）t.TempDir() にコピーし、
// コピー先のパスと初回コミットの SHA を返す。
func copyTestRepoTemplate(t *testing.T) (dir, sha string) {
	t.Helper()
	tmpl := &testRepoTemplate
	tmpl.once.Do(func() {
		tmpl.dir, tmpl.err = os.MkdirTemp("", "spotter-gitutil-template-")
		if tmpl.err == nil {
			tmpl.sha, tmpl.err = buildTestRepoTemplate(tmpl.dir)
		}
	})
	if tmpl.err != nil {
		t.Fatalf("テンプレートリポジトリの作成に失敗しました: %v", tmpl.err)
	}
	dir = t.TempDir()
	if err := os.CopyFS(dir, os.DirFS(tmpl.dir)); err != nil {
		t.Fatalf("テンプレートリポジトリのコピーに失敗しました: %v", err)
	}
	return dir, tmpl.sha
}

// removeTestRepoTemplate はテンプレートを消す。TestMain が m.Run の後に呼ぶ。
func removeTestRepoTemplate() {
	if testRepoTemplate.dir == "" {
		return
	}
	if err := os.RemoveAll(testRepoTemplate.dir); err != nil {
		fmt.Fprintf(os.Stderr, "gitutil: テンプレート %s の削除に失敗しました: %v\n", testRepoTemplate.dir, err)
	}
}

// TestNewTestRepoCopyIsClean は、テンプレートのコピーが（index の stat 情報が古くても）
// clean な作業ツリーとして見え、HEAD が返した SHA を指し、コピー間で変更が漏れないことを
// 確かめる。
func TestNewTestRepoCopyIsClean(t *testing.T) {
	repo, sha := newTestRepo(t)
	if got := runGit(t, repo.Dir, "status", "--porcelain"); got != "" {
		t.Fatalf("コピー直後の作業ツリーは clean のはず, got %q", got)
	}
	if got := runGit(t, repo.Dir, "rev-parse", "HEAD"); got != sha {
		t.Fatalf("HEAD = %q, want %q", got, sha)
	}
	writeTestFile(t, repo.Dir, "b.txt", []byte("b\n"))
	runGit(t, repo.Dir, "add", "b.txt")
	runGit(t, repo.Dir, "commit", "-q", "-m", "2nd")

	repo2, _ := newTestRepo(t)
	if got := runGit(t, repo2.Dir, "rev-parse", "HEAD"); got != sha {
		t.Errorf("前のコピーでのコミットが次のコピーに漏れている: HEAD = %q, want %q", got, sha)
	}
}

// TestNewTestRepoCopyDisablesAutoMaintenance は、テンプレートのコピーで git の自動メンテナンスが
// 無効になっていることを確かめる。
func TestNewTestRepoCopyDisablesAutoMaintenance(t *testing.T) {
	repo, _ := newTestRepo(t)
	const want = "maintenance.auto false\ngc.auto 0"
	if got := runGit(t, repo.Dir, "config", "--get-regexp", `^(maintenance|gc)\.auto$`); got != want {
		t.Errorf("自動メンテナンスの設定 = %q, want %q", got, want)
	}
}
