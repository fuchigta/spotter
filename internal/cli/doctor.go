package cli

import (
	"fmt"
	"io"
	"sort"

	"github.com/spf13/cobra"

	"github.com/fuchigta/spotter/internal/check"
	"github.com/fuchigta/spotter/internal/config"
	"github.com/fuchigta/spotter/internal/configdiff"
	"github.com/fuchigta/spotter/internal/gitutil"
	"github.com/fuchigta/spotter/internal/hooks"
	"github.com/fuchigta/spotter/internal/skills"
	"github.com/fuchigta/spotter/internal/version"
)

func newDoctorCommand() *cobra.Command {
	var configPath string

	cmd := &cobra.Command{
		Use:   "doctor",
		Short: "設定済みの検査一覧と、フックが有効化されているかを表示する",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			return runDoctor(cmd.OutOrStdout(), configPath)
		},
	}

	cmd.Flags().StringVar(&configPath, "config", config.DefaultPath, "設定ファイルのパス")

	return cmd
}

func runDoctor(stdout io.Writer, configPath string) error {
	fmt.Fprintf(stdout, "spotter: %s\n", buildVersion)
	fmt.Fprintf(stdout, "設定: %s\n", configPath)

	cfg, err := config.Load(configPath)
	if err != nil {
		fmt.Fprintf(stdout, "  読み込みに失敗しました: %v\n", err)
		return fmt.Errorf("doctor: %w", err)
	}

	versionFailed := printRequiredVersion(stdout, cfg)

	repo := gitutil.New(repoRoot)

	buildFailed := printConfiguredChecks(stdout, cfg)

	if err := printConfigGuardHeadInfo(stdout, cfg, repo, configPath); err != nil {
		return fmt.Errorf("doctor: %w", err)
	}

	if err := printHooksStatus(stdout, repo); err != nil {
		return fmt.Errorf("doctor: %w", err)
	}

	if err := printSkillsStatus(stdout, repo); err != nil {
		return fmt.Errorf("doctor: %w", err)
	}

	if buildFailed || versionFailed {
		return ErrCheckFailed
	}
	return nil
}

// printRequiredVersion は required_version を満たすかを表示し、満たさない（判定できない
// 場合を含む）なら true を返す。
func printRequiredVersion(stdout io.Writer, cfg *config.Config) bool {
	if cfg.RequiredVersion == "" {
		return false
	}
	ok, err := version.Satisfies(buildVersion, cfg.RequiredVersion)
	if err != nil {
		fmt.Fprintf(stdout, "  required_version: エラー（%v）\n", err)
		return true
	}
	if !ok {
		fmt.Fprintf(stdout, "  required_version %s を満たしていません（バイナリの更新が必要です）\n", cfg.RequiredVersion)
		return true
	}
	fmt.Fprintf(stdout, "  required_version %s を満たしています\n", cfg.RequiredVersion)
	return false
}

// printConfiguredChecks は設定済みの検査をキー順に表示し、組み立てに失敗した検査が
// あれば true を返す。
func printConfiguredChecks(stdout io.Writer, cfg *config.Config) bool {
	keys := make([]string, 0, len(cfg.Checks))
	for k := range cfg.Checks {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	if len(keys) == 0 {
		fmt.Fprintln(stdout, "  検査は 1 つも設定されていません")
	}

	buildFailed := false
	for _, key := range keys {
		cc := cfg.Checks[key]
		runner, err := buildRunner(cfg, key, cc)
		if err != nil {
			fmt.Fprintf(stdout, "  - %s: エラー（%v）\n", key, err)
			buildFailed = true
			continue
		}
		origin := ""
		if preset := cfg.PresetOf(key); preset != "" {
			origin = ", preset=" + preset
		}
		fmt.Fprintf(stdout, "  - %s（type=%s, granularity=%s%s）\n", key, cc.Type, runner.Granularity(), origin)
	}
	return buildFailed
}

func printHooksStatus(stdout io.Writer, repo *gitutil.Repo) error {
	fmt.Fprintln(stdout, "フック:")

	status, err := hooks.Inspect(repo)
	if err != nil {
		return err
	}

	if status.HooksPath == "" {
		fmt.Fprintln(stdout, "  core.hooksPath: (未設定。既定の hooks ディレクトリを使用)")
	} else {
		fmt.Fprintf(stdout, "  core.hooksPath: %s\n", status.HooksPath)
	}

	for _, hs := range status.Hooks {
		switch {
		case !hs.HookFileExists:
			fmt.Fprintf(stdout, "  %s: 無し（`spotter hooks install` で作成できます）\n", hs.HookFile)
		case hs.Managed:
			fmt.Fprintf(stdout, "  %s: あり（spotter を呼び出しています）\n", hs.HookFile)
		case hs.Runner != nil:
			fmt.Fprintf(stdout, "  %s: %s\n", hs.HookFile, runnerLabel(hs.Runner))
		default:
			fmt.Fprintf(stdout, "  %s: あり（spotter は未設定。呼び出し行をフックランナーの設定に組み込むか、手で追記してください。`spotter hooks install --print` で確認できます）\n", hs.HookFile)
		}
	}
	return nil
}

func runnerLabel(rc *hooks.RunnerConfig) string {
	switch {
	case !rc.Found:
		return fmt.Sprintf("%s のフック（設定に spotter の呼び出しが見つかりません。`spotter hooks install --print` の行を %s の設定に組み込んでください）", rc.Runner, rc.Runner)
	case rc.Problem != "":
		return fmt.Sprintf("%s 経由で設定済みですが問題があります（%s: %s）", rc.Runner, rc.Location, rc.Problem)
	default:
		return fmt.Sprintf("%s 経由で設定済み（%s）", rc.Runner, rc.Location)
	}
}

// printSkillsStatus は project スコープに限定してスキルの設置状況を表示する
// （doctor は「このリポジトリの状態」を見るコマンドなので、環境依存の user
// スコープは対象外。user スコープの確認は `spotter skills status --scope user`
// を使う）。
func printSkillsStatus(stdout io.Writer, repo *gitutil.Repo) error {
	fmt.Fprintln(stdout, "スキル:")

	installer := skills.NewInstaller(skillsCatalog(), buildVersion)

	anyInstalled := false
	for _, t := range skills.Targets() {
		dir, err := resolveSkillsDir(repo, t, skills.ScopeProject, "")
		if err != nil {
			return err
		}
		entries, err := installer.Status(dir)
		if err != nil {
			return err
		}
		for _, e := range entries {
			if !e.Installed {
				continue
			}
			anyInstalled = true
			fmt.Fprintf(stdout, "  %s (%s): %s\n", e.Name, t, statusLabel(e))
		}
	}

	if !anyInstalled {
		fmt.Fprintln(stdout, "  設置されていません（`spotter skills install` で追加できます）")
	}

	return nil
}

// printConfigGuardHeadInfo は config-guard が実行時の設定に無くても、HEAD の設定に
// あれば「次のコミットから比較元として使われる」ことを情報として表示する
// （終了コードは変えない。合格・不合格の二値を保つため）。HEAD が無い・設定ファイルが
// 無い・YAML として解析できないなど判定できない場合は黙って何も表示しない。
func printConfigGuardHeadInfo(stdout io.Writer, cfg *config.Config, repo *gitutil.Repo, configPath string) error {
	if _, ok := configGuardKey(cfg); ok {
		return nil
	}

	relConfigPath, err := repoRelativeConfigPath(repo, configPath)
	if err != nil {
		return nil
	}

	reader, ok := repo.StagedSource().(check.EndpointReader)
	if !ok {
		return nil
	}
	data, exists, err := reader.BaseFile(relConfigPath)
	if err != nil {
		return fmt.Errorf("config-guard: HEAD の %s の読み込みに失敗しました: %w", relConfigPath, err)
	}
	if !exists {
		return nil
	}

	snap, err := configdiff.Parse(data)
	if err != nil {
		return nil
	}
	keys := snap.CheckKeysOfType(config.TypeConfigGuard)
	if len(keys) == 0 {
		return nil
	}

	fmt.Fprintf(stdout, "  - %s（実行時の設定には無いが、HEAD の %s にあるため次回コミットの比較元として使われます）\n", keys[0], relConfigPath)
	return nil
}
