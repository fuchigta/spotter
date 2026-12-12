package gitutil_test

import (
	"fmt"
	"os"
	"testing"
)

// TestMain はテストが作るコミットの作者・コミッターを環境変数で固定する。リポジトリごとに
// git config user.* を書くと fixture 1 つにつき git の起動が 2 回増え、Windows ではその
// 起動コストが無視できないため。t.Setenv と違ってテストの並列化を妨げない。
func TestMain(m *testing.M) {
	for key, value := range map[string]string{
		"GIT_AUTHOR_NAME":     "spotter test",
		"GIT_AUTHOR_EMAIL":    "spotter@example.invalid",
		"GIT_COMMITTER_NAME":  "spotter test",
		"GIT_COMMITTER_EMAIL": "spotter@example.invalid",
	} {
		if err := os.Setenv(key, value); err != nil {
			fmt.Fprintf(os.Stderr, "gitutil: %s の設定に失敗しました: %v\n", key, err)
			os.Exit(2)
		}
	}
	code := m.Run()
	removeTestRepoTemplate()
	os.Exit(code)
}
