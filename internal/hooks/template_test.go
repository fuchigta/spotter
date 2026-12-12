package hooks_test

import (
	"fmt"
	"os"
	"os/exec"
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
		}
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

// removeEmptyRepoTemplate はテンプレートを消す。TestMain が m.Run の後に呼ぶ。
func removeEmptyRepoTemplate() {
	if emptyRepoTemplate.dir == "" {
		return
	}
	if err := os.RemoveAll(emptyRepoTemplate.dir); err != nil {
		fmt.Fprintf(os.Stderr, "hooks: テンプレート %s の削除に失敗しました: %v\n", emptyRepoTemplate.dir, err)
	}
}
