package hooks_test

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

// emptyRepoTemplate は `git init -q -b main` しただけのリポジトリで、パッケージ内で 1 回
// だけ作り、各テストにはそのコピーを渡す。Windows では git の起動 1 回が数十〜百ミリ秒
// かかるため。テンプレート自体はテストから書き換えない。
var emptyRepoTemplate struct {
	once sync.Once
	dir  string
	err  error
}

// copyEmptyRepoTemplate はテンプレートを（初回だけ作ってから）t.TempDir() にコピーし、
// そのパスを返す。
func copyEmptyRepoTemplate(t *testing.T) string {
	t.Helper()
	tmpl := &emptyRepoTemplate
	tmpl.once.Do(func() {
		tmpl.dir, tmpl.err = os.MkdirTemp("", "spotter-hooks-template-")
		if tmpl.err != nil {
			return
		}
		cmd := exec.Command("git", "init", "-q", "-b", "main")
		cmd.Dir = tmpl.dir
		if out, err := cmd.CombinedOutput(); err != nil {
			tmpl.err = fmt.Errorf("git init: %w\n%s", err, out)
			return
		}
		tmpl.err = disableAutoMaintenance(filepath.Join(tmpl.dir, ".git"))
	})
	if tmpl.err != nil {
		t.Fatalf("テンプレートリポジトリの作成に失敗しました: %v", tmpl.err)
	}
	dir := t.TempDir()
	if err := os.CopyFS(dir, os.DirFS(tmpl.dir)); err != nil {
		t.Fatalf("テンプレートリポジトリのコピーに失敗しました: %v", err)
	}
	return dir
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

// removeEmptyRepoTemplate はテンプレートを消す。TestMain が m.Run の後に呼ぶ。
func removeEmptyRepoTemplate() {
	if emptyRepoTemplate.dir == "" {
		return
	}
	if err := os.RemoveAll(emptyRepoTemplate.dir); err != nil {
		fmt.Fprintf(os.Stderr, "hooks: テンプレート %s の削除に失敗しました: %v\n", emptyRepoTemplate.dir, err)
	}
}

// TestEmptyRepoTemplateCopyDisablesAutoMaintenance は、テンプレートのコピーで git の自動メンテナンスが
// 無効になっていることを確かめる。
func TestEmptyRepoTemplateCopyDisablesAutoMaintenance(t *testing.T) {
	cmd := exec.Command("git", "config", "--get-regexp", `^(maintenance|gc)\.auto$`)
	cmd.Dir = copyEmptyRepoTemplate(t)
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("git config: %v", err)
	}
	const want = "maintenance.auto false\ngc.auto 0"
	if got := strings.TrimSpace(string(out)); got != want {
		t.Errorf("自動メンテナンスの設定 = %q, want %q", got, want)
	}
}
