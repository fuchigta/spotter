package gitutil_test

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"

	"github.com/fuchigta/spotter/internal/check"
	"github.com/fuchigta/spotter/internal/check/diffutil"
	"github.com/fuchigta/spotter/internal/gitutil"
)

// runGit は git コマンドを実行し、TrimSpace した標準出力を返す。失敗したら t.Fatalf で
// テストを止める。セットアップ用の呼び出し専用で、失敗そのものを検証したいテスト
// （マージコンフリクトなど）では使わず、exec.Command を直接呼ぶ。
func runGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %s: %v\n%s", strings.Join(args, " "), err, out)
	}
	return strings.TrimSpace(string(out))
}

func newTestRepo(t *testing.T) (*gitutil.Repo, string) {
	t.Helper()
	dir := t.TempDir()

	runGit(t, dir, "init", "-q", "-b", "main")

	if err := os.WriteFile(filepath.Join(dir, "a.txt"), []byte("a\n"), 0o644); err != nil {
		t.Fatalf("ファイル作成に失敗しました: %v", err)
	}
	runGit(t, dir, "add", "a.txt")
	runGit(t, dir, "commit", "-q", "-m", "1st")
	sha := runGit(t, dir, "rev-parse", "HEAD")

	return gitutil.New(dir), sha
}

// writeTestFile は dir/name に data を書く。失敗したら t.Fatalf でテストを止める。
func writeTestFile(t *testing.T, dir, name string, data []byte) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), data, 0o644); err != nil {
		t.Fatalf("ファイル書き込みに失敗しました: %v", err)
	}
}

func TestStagedSourceStats(t *testing.T) {
	repo, _ := newTestRepo(t)
	dir := repo.Dir

	// a.txt（既存）に 1 行追加。
	writeTestFile(t, dir, "a.txt", []byte("a\nb\n"))
	// バイナリファイルを追加。
	writeTestFile(t, dir, "bin.dat", []byte{0x00, 0x01, 0x02})
	// リネーム対象のファイルをコミット済みにしてからリネーム + 追記する。
	writeTestFile(t, dir, "old.go", []byte("x\ny\nz\n"))
	runGit(t, dir, "add", "old.go")
	runGit(t, dir, "commit", "-q", "-m", "2nd")
	runGit(t, dir, "mv", "old.go", "new.go")
	writeTestFile(t, dir, "new.go", []byte("x\ny\nz\nw\n"))

	runGit(t, dir, "add", "-A")

	stats, err := repo.StagedSource().Stats()
	if err != nil {
		t.Fatalf("Stats() error: %v", err)
	}

	type fileStat struct {
		added, deleted int
		binary         bool
	}
	byPath := map[string]fileStat{}
	for _, s := range stats {
		byPath[s.Path] = fileStat{s.Added, s.Deleted, s.Binary}
	}

	tests := []struct {
		path string
		want fileStat
		msg  string
	}{
		{path: "a.txt", want: fileStat{added: 1}, msg: "a.txt の統計が想定外です"},
		{path: "bin.dat", want: fileStat{binary: true}, msg: "bin.dat はバイナリとして 0/0 のはず"},
		{path: "new.go", want: fileStat{added: 1}, msg: "リネーム後は新パス new.go で、追記した 1 行だけが added のはず"},
	}
	for _, tt := range tests {
		if got, ok := byPath[tt.path]; !ok || got != tt.want {
			t.Errorf("%s: %+v (ok=%v)", tt.msg, got, ok)
		}
	}
	if _, ok := byPath["old.go"]; ok {
		t.Errorf("リネームの旧パス old.go は結果に含まれないはず: %v", stats)
	}
}

func TestRangeSourceStatsIncludesDeletedFiles(t *testing.T) {
	repo, from := newTestRepo(t)
	dir := repo.Dir

	runGit(t, dir, "rm", "-q", "a.txt")
	runGit(t, dir, "commit", "-q", "-m", "delete a.txt")
	to := runGit(t, dir, "rev-parse", "HEAD")

	stats, err := repo.RangeSource(from, to).Stats()
	if err != nil {
		t.Fatalf("Stats() error: %v", err)
	}
	if len(stats) != 1 || stats[0].Path != "a.txt" || stats[0].Added != 0 || stats[0].Deleted != 1 {
		t.Fatalf("削除されたファイルも計上されるはず, got %+v", stats)
	}
}

// sourceScenario は staged/range 比較用の 1 場面。setup が返す parent は
// RangeSource(parent, HEAD) の起点として使う sha（削除・リネームの対象ファイルは
// この parent より前に別コミットで用意しておく必要があるため、通常は初期コミットの
// sha だが場面によって変わる）。paths は Exists/DiffLines/BlobSize を staged/range で
// 突き合わせる対象。wantDiffPath は ParseLines で内容まで確かめる対象（paths のいずれか）。
type sourceScenario struct {
	name             string
	setup            func(t *testing.T, dir, initialSHA string) (parent string, paths []string)
	wantChangedFiles []string
	wantDeletedFiles []string
	wantDiffPath     string
	wantAdded        []wantLine
	wantRemoved      []wantLine
}

// wantLine は diffutil.ParseLines が返す 1 行の期待値。
type wantLine struct {
	num  int
	text string
}

func sourceScenarios() []sourceScenario {
	return []sourceScenario{
		{
			name: "通常の変更（既存ファイルへの追記）",
			setup: func(t *testing.T, dir, initialSHA string) (string, []string) {
				t.Helper()
				if err := os.WriteFile(filepath.Join(dir, "a.txt"), []byte("a\nb\n"), 0o644); err != nil {
					t.Fatalf("ファイル書き込みに失敗しました: %v", err)
				}
				runGit(t, dir, "add", "a.txt")
				return initialSHA, []string{"a.txt"}
			},
			wantChangedFiles: []string{"a.txt"},
			wantDiffPath:     "a.txt",
			wantAdded:        []wantLine{{2, "b"}},
		},
		{
			name: "追加（新規ファイル）",
			setup: func(t *testing.T, dir, initialSHA string) (string, []string) {
				t.Helper()
				if err := os.WriteFile(filepath.Join(dir, "added.txt"), []byte("x\ny\n"), 0o644); err != nil {
					t.Fatalf("ファイル作成に失敗しました: %v", err)
				}
				runGit(t, dir, "add", "added.txt")
				return initialSHA, []string{"added.txt"}
			},
			wantChangedFiles: []string{"added.txt"},
			wantDiffPath:     "added.txt",
			wantAdded:        []wantLine{{1, "x"}, {2, "y"}},
		},
		{
			name: "削除",
			setup: func(t *testing.T, dir, initialSHA string) (string, []string) {
				t.Helper()
				if err := os.WriteFile(filepath.Join(dir, "deleted.txt"), []byte("p\nq\n"), 0o644); err != nil {
					t.Fatalf("ファイル作成に失敗しました: %v", err)
				}
				runGit(t, dir, "add", "deleted.txt")
				runGit(t, dir, "commit", "-q", "-m", "add deleted.txt")
				parent := runGit(t, dir, "rev-parse", "HEAD")

				runGit(t, dir, "rm", "-q", "deleted.txt")
				return parent, []string{"deleted.txt"}
			},
			// diff-filter=ACMR は削除（D）を含まないため ChangedFiles には出てこない。
			wantChangedFiles: nil,
			wantDeletedFiles: []string{"deleted.txt"},
			wantDiffPath:     "deleted.txt",
			wantRemoved:      []wantLine{{1, "p"}, {2, "q"}},
		},
		{
			name: "リネーム",
			setup: func(t *testing.T, dir, initialSHA string) (string, []string) {
				t.Helper()
				if err := os.WriteFile(filepath.Join(dir, "old.go"), []byte("x\ny\nz\n"), 0o644); err != nil {
					t.Fatalf("ファイル作成に失敗しました: %v", err)
				}
				runGit(t, dir, "add", "old.go")
				runGit(t, dir, "commit", "-q", "-m", "add old.go")
				parent := runGit(t, dir, "rev-parse", "HEAD")

				runGit(t, dir, "mv", "old.go", "new.go")
				if err := os.WriteFile(filepath.Join(dir, "new.go"), []byte("x\ny\nz\nw\n"), 0o644); err != nil {
					t.Fatalf("ファイル書き込みに失敗しました: %v", err)
				}
				runGit(t, dir, "add", "-A")
				return parent, []string{"new.go", "old.go"}
			},
			wantChangedFiles: []string{"new.go"},
			wantDeletedFiles: []string{"old.go"},
			wantDiffPath:     "new.go",
			// DiffLines はパスを指定して git diff を呼ぶため、リネームのペア付けが
			// 無効になり（git がパス指定時にリネーム検出を行わない挙動）、new.go は
			// 新規ファイル追加として全 4 行が added になる。
			wantAdded: []wantLine{{1, "x"}, {2, "y"}, {3, "z"}, {4, "w"}},
		},
		{
			name: "サブディレクトリのファイル",
			setup: func(t *testing.T, dir, initialSHA string) (string, []string) {
				t.Helper()
				if err := os.MkdirAll(filepath.Join(dir, "sub", "dir"), 0o755); err != nil {
					t.Fatalf("ディレクトリ作成に失敗しました: %v", err)
				}
				if err := os.WriteFile(filepath.Join(dir, "sub", "dir", "nested.txt"), []byte("n\n"), 0o644); err != nil {
					t.Fatalf("ファイル作成に失敗しました: %v", err)
				}
				runGit(t, dir, "add", "sub/dir/nested.txt")
				return initialSHA, []string{"sub/dir/nested.txt"}
			},
			wantChangedFiles: []string{"sub/dir/nested.txt"},
			wantDiffPath:     "sub/dir/nested.txt",
			wantAdded:        []wantLine{{1, "n"}},
		},
		{
			name: "パスに空白を含むファイル",
			setup: func(t *testing.T, dir, initialSHA string) (string, []string) {
				t.Helper()
				if err := os.WriteFile(filepath.Join(dir, "file with spaces.txt"), []byte("hello\n"), 0o644); err != nil {
					t.Fatalf("ファイル作成に失敗しました: %v", err)
				}
				runGit(t, dir, "add", "file with spaces.txt")
				return initialSHA, []string{"file with spaces.txt"}
			},
			wantChangedFiles: []string{"file with spaces.txt"},
			wantDiffPath:     "file with spaces.txt",
			wantAdded:        []wantLine{{1, "hello"}},
		},
		{
			name: "パスに非 ASCII 文字を含むファイル",
			setup: func(t *testing.T, dir, initialSHA string) (string, []string) {
				t.Helper()
				if err := os.MkdirAll(filepath.Join(dir, "文書"), 0o755); err != nil {
					t.Fatalf("ディレクトリ作成に失敗しました: %v", err)
				}
				writeTestFile(t, dir, filepath.Join("文書", "日本語.md"), []byte("こんにちは\n"))
				runGit(t, dir, "add", "-A")
				return initialSHA, []string{"文書/日本語.md"}
			},
			wantChangedFiles: []string{"文書/日本語.md"},
			wantDiffPath:     "文書/日本語.md",
			wantAdded:        []wantLine{{1, "こんにちは"}},
		},
	}
}

// endpointFile は EndpointReader.BaseFile/TargetFile 1 回分の結果をまとめたもの。
type endpointFile struct {
	data []byte
	ok   bool
}

// sourceSnapshot は 1 つの check.Source から取得した値をまとめたもの。
type sourceSnapshot struct {
	changed  []string
	deleted  []string
	exists   map[string]bool
	diff     map[string]string
	blobSize map[string]int64
	// base/target は src が check.EndpointReader も実装している場合だけ埋まる。
	base   map[string]endpointFile
	target map[string]endpointFile
}

func snapshotSource(t *testing.T, src check.Source, paths []string) sourceSnapshot {
	t.Helper()

	changed, err := src.ChangedFiles()
	if err != nil {
		t.Fatalf("ChangedFiles() error: %v", err)
	}
	deleted, err := src.DeletedFiles()
	if err != nil {
		t.Fatalf("DeletedFiles() error: %v", err)
	}

	snap := sourceSnapshot{
		changed:  changed,
		deleted:  deleted,
		exists:   map[string]bool{},
		diff:     map[string]string{},
		blobSize: map[string]int64{},
	}

	er, hasEndpointReader := src.(check.EndpointReader)
	if hasEndpointReader {
		snap.base = map[string]endpointFile{}
		snap.target = map[string]endpointFile{}
	}

	for _, p := range paths {
		ok, err := src.Exists(p)
		if err != nil {
			t.Fatalf("Exists(%q) error: %v", p, err)
		}
		snap.exists[p] = ok

		diff, err := src.DiffLines(p)
		if err != nil {
			t.Fatalf("DiffLines(%q) error: %v", p, err)
		}
		snap.diff[p] = diff

		size, err := src.BlobSize(p)
		if err != nil {
			t.Fatalf("BlobSize(%q) error: %v", p, err)
		}
		snap.blobSize[p] = size

		if hasEndpointReader {
			baseData, baseOK, err := er.BaseFile(p)
			if err != nil {
				t.Fatalf("BaseFile(%q) error: %v", p, err)
			}
			snap.base[p] = endpointFile{data: baseData, ok: baseOK}

			targetData, targetOK, err := er.TargetFile(p)
			if err != nil {
				t.Fatalf("TargetFile(%q) error: %v", p, err)
			}
			snap.target[p] = endpointFile{data: targetData, ok: targetOK}
		}
	}
	return snap
}

func equalUnordered(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	seen := map[string]int{}
	for _, x := range a {
		seen[x]++
	}
	for _, x := range b {
		seen[x]--
	}
	for _, v := range seen {
		if v != 0 {
			return false
		}
	}
	return true
}

// mustEndpointReader は src が check.EndpointReader も実装していることを前提にした型
// アサーションのヘルパー。stagedSource/rangeSource はどちらも実装しているはずなので、
// 実装していなければテストの前提が崩れているとみなして即座に失敗させる。
func mustEndpointReader(t *testing.T, src check.Source) check.EndpointReader {
	t.Helper()
	er, ok := src.(check.EndpointReader)
	if !ok {
		t.Fatalf("Source が check.EndpointReader を実装していません: %T", src)
	}
	return er
}

func equalLines(got []diffutil.Line, want []wantLine) bool {
	if len(got) != len(want) {
		return false
	}
	for i, g := range got {
		if g.Num != want[i].num || g.Text != want[i].text {
			return false
		}
	}
	return true
}

// TestStagedAndRangeSourceAgree は、同じ変更を「ステージしてから StagedSource で見る」
// のと「コミットしてから RangeSource(親, HEAD) で見る」のとで、ChangedFiles・
// DeletedFiles・Exists・DiffLines・BlobSize が同じ結果になることを確かめる。
// あわせて DiffLines の出力を diffutil.ParseLines に通し、-U0 前提で追加行・削除行が
// 期待どおりの行番号・内容で取れることも確かめる。
func TestStagedAndRangeSourceAgree(t *testing.T) {
	for _, tc := range sourceScenarios() {
		t.Run(tc.name, func(t *testing.T) {
			verifyStagedAndRangeAgree(t, tc)
		})
	}
}

// verifyStagedAndRangeAgree は sourceScenario 1 件分について、staged と range の
// Source が同じ結果を返すこと、およびその結果が tc の期待値と一致することを確かめる。
func verifyStagedAndRangeAgree(t *testing.T, tc sourceScenario) {
	t.Helper()

	repo, initialSHA := newTestRepo(t)
	dir := repo.Dir

	parent, paths := tc.setup(t, dir, initialSHA)

	stagedSnap := snapshotSource(t, repo.StagedSource(), paths)

	runGit(t, dir, "commit", "-q", "-m", "change")
	to := runGit(t, dir, "rev-parse", "HEAD")

	rangeSnap := snapshotSource(t, repo.RangeSource(parent, to), paths)

	verifySourceSnapshotsAgree(t, tc, paths, stagedSnap, rangeSnap)

	added, removed := diffutil.ParseLines(stagedSnap.diff[tc.wantDiffPath])
	if !equalLines(added, tc.wantAdded) {
		t.Errorf("ParseLines(%q) の added = %+v, want %+v", tc.wantDiffPath, added, tc.wantAdded)
	}
	if !equalLines(removed, tc.wantRemoved) {
		t.Errorf("ParseLines(%q) の removed = %+v, want %+v", tc.wantDiffPath, removed, tc.wantRemoved)
	}
}

// verifySourceSnapshotsAgree は staged/range それぞれの snapshotSource の結果を
// 突き合わせる。ChangedFiles/DeletedFiles は staged/range の一致に加えて tc の期待値とも
// 突き合わせ、ファイルごとの Exists/DiffLines/BlobSize は staged/range の一致だけを見る
// （期待値は wantDiffPath 経由で ParseLines の方が細かく見るため、ここでは重複させない）。
func verifySourceSnapshotsAgree(t *testing.T, tc sourceScenario, paths []string, stagedSnap, rangeSnap sourceSnapshot) {
	t.Helper()

	if !equalUnordered(stagedSnap.changed, rangeSnap.changed) {
		t.Errorf("ChangedFiles が staged/range で食い違う: staged=%v range=%v", stagedSnap.changed, rangeSnap.changed)
	}
	if !equalUnordered(stagedSnap.deleted, rangeSnap.deleted) {
		t.Errorf("DeletedFiles が staged/range で食い違う: staged=%v range=%v", stagedSnap.deleted, rangeSnap.deleted)
	}
	if !equalUnordered(stagedSnap.changed, tc.wantChangedFiles) {
		t.Errorf("ChangedFiles = %v, want %v", stagedSnap.changed, tc.wantChangedFiles)
	}
	if !equalUnordered(stagedSnap.deleted, tc.wantDeletedFiles) {
		t.Errorf("DeletedFiles = %v, want %v", stagedSnap.deleted, tc.wantDeletedFiles)
	}

	for _, p := range paths {
		if stagedSnap.exists[p] != rangeSnap.exists[p] {
			t.Errorf("Exists(%q) が staged/range で食い違う: staged=%v range=%v", p, stagedSnap.exists[p], rangeSnap.exists[p])
		}
		if stagedSnap.diff[p] != rangeSnap.diff[p] {
			t.Errorf("DiffLines(%q) が staged/range で食い違う:\nstaged=%q\nrange=%q", p, stagedSnap.diff[p], rangeSnap.diff[p])
		}
		if stagedSnap.blobSize[p] != rangeSnap.blobSize[p] {
			t.Errorf("BlobSize(%q) が staged/range で食い違う: staged=%d range=%d", p, stagedSnap.blobSize[p], rangeSnap.blobSize[p])
		}
		if !equalEndpointFile(stagedSnap.base[p], rangeSnap.base[p]) {
			t.Errorf("BaseFile(%q) が staged/range で食い違う: staged=%+v range=%+v", p, stagedSnap.base[p], rangeSnap.base[p])
		}
		if !equalEndpointFile(stagedSnap.target[p], rangeSnap.target[p]) {
			t.Errorf("TargetFile(%q) が staged/range で食い違う: staged=%+v range=%+v", p, stagedSnap.target[p], rangeSnap.target[p])
		}
	}
}

func equalEndpointFile(a, b endpointFile) bool {
	return a.ok == b.ok && bytes.Equal(a.data, b.data)
}

func TestRangeSourceExistsGitErrorIsNotNotFound(t *testing.T) {
	// 「存在しない」と「git の実行エラー」を区別すること。to に実在しない参照を
	// 渡した場合は false ではなく error を返すべき。
	repo, from := newTestRepo(t)

	src := repo.RangeSource(from, "0000000000000000000000000000000000000000")
	ok, err := src.Exists("a.txt")
	if err == nil {
		t.Fatalf("実在しない to を渡したら error になるはず, ok=%v", ok)
	}
	if ok {
		t.Errorf("error のときは ok も false のはず, got %v", ok)
	}
}

// TestStagedSourceBaseFileNoHeadIsNotFound は、コミットが 1 つも無いリポジトリでは
// BaseFile が HEAD を解決できず ok=false を返すことを確かめる（newTestRepo は初期コミット
// を作ってしまうため、ここだけ独自に `git init` からリポジトリを組み立てる）。
func TestStagedSourceBaseFileNoHeadIsNotFound(t *testing.T) {
	dir := t.TempDir()
	runGit(t, dir, "init", "-q", "-b", "main")

	if err := os.WriteFile(filepath.Join(dir, "a.txt"), []byte("a\n"), 0o644); err != nil {
		t.Fatalf("ファイル作成に失敗しました: %v", err)
	}
	runGit(t, dir, "add", "a.txt")

	er := mustEndpointReader(t, gitutil.New(dir).StagedSource())
	data, ok, err := er.BaseFile("a.txt")
	if err != nil {
		t.Fatalf("BaseFile() error: %v", err)
	}
	if ok {
		t.Errorf("コミットが無いリポジトリでは ok=false のはずが true, data=%q", data)
	}
}

// TestStagedSourceTargetFileIgnoresUnstagedEdit は、ステージした後に作業ツリーだけを
// さらに書き換えても、TargetFile がステージ済みインデックスの中身を返し続けることを
// 確かめる（Exists がインデックス／to のツリーだけを見て作業ツリーを見ないのと同じ理由）。
func TestStagedSourceTargetFileIgnoresUnstagedEdit(t *testing.T) {
	repo, _ := newTestRepo(t)
	dir := repo.Dir

	if err := os.WriteFile(filepath.Join(dir, "a.txt"), []byte("a\nb\n"), 0o644); err != nil {
		t.Fatalf("ファイル書き込みに失敗しました: %v", err)
	}
	runGit(t, dir, "add", "a.txt")

	// ステージ後、作業ツリーだけをさらに書き換える（インデックスには反映しない）。
	if err := os.WriteFile(filepath.Join(dir, "a.txt"), []byte("a\nb\nc\n"), 0o644); err != nil {
		t.Fatalf("ファイル書き込みに失敗しました: %v", err)
	}

	er := mustEndpointReader(t, repo.StagedSource())
	data, ok, err := er.TargetFile("a.txt")
	if err != nil {
		t.Fatalf("TargetFile() error: %v", err)
	}
	if !ok {
		t.Fatalf("ステージ済みの a.txt は存在するはずが ok=false")
	}
	if string(data) != "a\nb\n" {
		t.Errorf("TargetFile() = %q, want ステージ済みの中身 %q（作業ツリーの未ステージ編集は見えないはず）", data, "a\nb\n")
	}
}

// TestRangeSourceBaseFileEmptyTreeIsNotFound は、根コミットを含む範囲の起点である
// EmptyTree を from に渡すと、BaseFile が ok=false を返すことを確かめる（空ツリーの
// ls-tree は常に空になるため）。
func TestRangeSourceBaseFileEmptyTreeIsNotFound(t *testing.T) {
	repo, sha := newTestRepo(t)

	er := mustEndpointReader(t, repo.RangeSource(gitutil.EmptyTree, sha))
	data, ok, err := er.BaseFile("a.txt")
	if err != nil {
		t.Fatalf("BaseFile() error: %v", err)
	}
	if ok {
		t.Errorf("from=EmptyTree では ok=false のはずが true, data=%q", data)
	}
}

// TestRangeSourceDeletedAtTargetIsNotFound は、to 時点で削除されているファイルに対して
// TargetFile が ok=false を返すことを確かめる（BaseFile 側は削除前の内容が読めるはず）。
func TestRangeSourceDeletedAtTargetIsNotFound(t *testing.T) {
	repo, from := newTestRepo(t)
	dir := repo.Dir

	runGit(t, dir, "rm", "-q", "a.txt")
	runGit(t, dir, "commit", "-q", "-m", "delete a.txt")
	to := runGit(t, dir, "rev-parse", "HEAD")

	er := mustEndpointReader(t, repo.RangeSource(from, to))

	baseData, baseOK, err := er.BaseFile("a.txt")
	if err != nil {
		t.Fatalf("BaseFile() error: %v", err)
	}
	if !baseOK || string(baseData) != "a\n" {
		t.Errorf("BaseFile() = (%q, %v), want (\"a\\n\", true)（削除前の内容）", baseData, baseOK)
	}

	targetData, targetOK, err := er.TargetFile("a.txt")
	if err != nil {
		t.Fatalf("TargetFile() error: %v", err)
	}
	if targetOK {
		t.Errorf("to 時点で削除済みのはずが ok=true, data=%q", targetData)
	}
}

// TestRangeSourceFilesGitErrorIsNotNotFound は TestRangeSourceExistsGitErrorIsNotNotFound
// と同じ理由で、実在しない参照を渡した場合に BaseFile/TargetFile が ok=false ではなく
// error を返すことを確かめる。
func TestRangeSourceFilesGitErrorIsNotNotFound(t *testing.T) {
	repo, from := newTestRepo(t)
	const bogus = "0000000000000000000000000000000000000000"

	toEr := mustEndpointReader(t, repo.RangeSource(from, bogus))
	if _, ok, err := toEr.TargetFile("a.txt"); err == nil {
		t.Fatalf("実在しない to を渡したら error になるはず, ok=%v", ok)
	} else if ok {
		t.Errorf("error のときは ok も false のはず, got %v", ok)
	}

	fromEr := mustEndpointReader(t, repo.RangeSource(bogus, "HEAD"))
	if _, ok, err := fromEr.BaseFile("a.txt"); err == nil {
		t.Fatalf("実在しない from を渡したら error になるはず, ok=%v", ok)
	} else if ok {
		t.Errorf("error のときは ok も false のはず, got %v", ok)
	}
}

// TestStagedSourceTargetFileIsMemoizedPerRepo は、同じ Repo から複数回 TargetFile() を
// 呼んでも git を再実行せず、最初に取得した結果を返し続けることを確かめる
// （TestStagedSourceChangedFilesIsMemoizedPerRepo と同じ理由）。
func TestStagedSourceTargetFileIsMemoizedPerRepo(t *testing.T) {
	repo, _ := newTestRepo(t)
	dir := repo.Dir

	if err := os.WriteFile(filepath.Join(dir, "a.txt"), []byte("a\nb\n"), 0o644); err != nil {
		t.Fatalf("ファイル書き込みに失敗しました: %v", err)
	}
	runGit(t, dir, "add", "a.txt")

	er := mustEndpointReader(t, repo.StagedSource())
	before, ok, err := er.TargetFile("a.txt")
	if err != nil {
		t.Fatalf("TargetFile() error: %v", err)
	}
	if !ok || string(before) != "a\nb\n" {
		t.Fatalf("最初の TargetFile() は %q のはず, got (%q, %v)", "a\nb\n", before, ok)
	}

	// 同じ repo.run/cachedRun を経由しない形でインデックスの中身をさらに書き換える。
	if err := os.WriteFile(filepath.Join(dir, "a.txt"), []byte("a\nb\nc\n"), 0o644); err != nil {
		t.Fatalf("ファイル書き込みに失敗しました: %v", err)
	}
	runGit(t, dir, "add", "a.txt")

	after, ok, err := er.TargetFile("a.txt")
	if err != nil {
		t.Fatalf("TargetFile() error (2 回目): %v", err)
	}
	if !ok || string(after) != "a\nb\n" {
		t.Errorf("同じ Repo からの 2 回目の TargetFile() はキャッシュされた結果のはず, got (%q, %v)", after, ok)
	}

	fresh := mustEndpointReader(t, gitutil.New(dir).StagedSource())
	freshData, ok, err := fresh.TargetFile("a.txt")
	if err != nil {
		t.Fatalf("TargetFile() error (別 Repo): %v", err)
	}
	if !ok || string(freshData) != "a\nb\nc\n" {
		t.Errorf("別の Repo インスタンスからは最新の中身が見えるはず, got (%q, %v)", freshData, ok)
	}
}

// commitReads はコミット単位の読み取り（ParentOrEmptyTree/CommitMessageBody/CommitLabel）の結果を 1 組にしたもの。
type commitReads struct {
	parent, body, label string
}

func readCommit(t *testing.T, repo *gitutil.Repo, sha string) commitReads {
	t.Helper()
	parent, err := repo.ParentOrEmptyTree(sha)
	if err != nil {
		t.Fatalf("ParentOrEmptyTree(%s) error: %v", sha, err)
	}
	body, err := repo.CommitMessageBody(sha)
	if err != nil {
		t.Fatalf("CommitMessageBody(%s) error: %v", sha, err)
	}
	label, err := repo.CommitLabel(sha)
	if err != nil {
		t.Fatalf("CommitLabel(%s) error: %v", sha, err)
	}
	return commitReads{parent: parent, body: body, label: label}
}

// TestCommitReadsAreMemoizedPerRepo は、コミット単位の読み取りが根コミット・通常のコミット・
// 日本語の複数行メッセージのコミットで期待どおりの結果を返し、同じ Repo からの 2 回目は
// git を起動せずに同じ結果を返すことを確かめる。2 回目の前に .git を退避して git を
// 使えなくし、別の Repo インスタンスでは読めないことで、結果がキャッシュから来ていることを示す。
func TestCommitReadsAreMemoizedPerRepo(t *testing.T) {
	repo, root := newTestRepo(t)
	dir := repo.Dir

	writeTestFile(t, dir, "b.txt", []byte("b\n"))
	runGit(t, dir, "add", "b.txt")
	runGit(t, dir, "commit", "-q", "-m", "2nd")
	second := runGit(t, dir, "rev-parse", "HEAD")

	writeTestFile(t, dir, "c.txt", []byte("c\n"))
	runGit(t, dir, "add", "c.txt")
	runGit(t, dir, "commit", "-q", "-m", "feat: 日本語の件名\n\n本文の 1 行目\n本文の 2 行目")
	third := runGit(t, dir, "rev-parse", "HEAD")

	short := func(sha string) string { return runGit(t, dir, "rev-parse", "--short", sha) }
	tests := []struct {
		name string
		sha  string
		want commitReads
	}{
		{"根コミット", root, commitReads{gitutil.EmptyTree, "1st\n\n", short(root) + " 1st"}},
		{"通常のコミット", second, commitReads{root, "2nd\n\n", short(second) + " 2nd"}},
		{"日本語の複数行メッセージ", third, commitReads{second, "feat: 日本語の件名\n\n本文の 1 行目\n本文の 2 行目\n\n", short(third) + " feat: 日本語の件名"}},
	}

	for _, tc := range tests {
		if got := readCommit(t, repo, tc.sha); got != tc.want {
			t.Errorf("%s: 1 回目 = %+v, want %+v", tc.name, got, tc.want)
		}
	}

	if err := os.Rename(filepath.Join(dir, ".git"), filepath.Join(dir, ".git.moved")); err != nil {
		t.Fatalf(".git の退避に失敗しました: %v", err)
	}
	if _, err := gitutil.New(dir).CommitLabel(root); err == nil {
		t.Fatalf(".git を退避した後は別の Repo から CommitLabel() が失敗するはず")
	}

	for _, tc := range tests {
		if got := readCommit(t, repo, tc.sha); got != tc.want {
			t.Errorf("%s: 同じ Repo からの 2 回目 = %+v, want %+v", tc.name, got, tc.want)
		}
	}
}

// TestStagedSourceChangedFilesIsMemoizedPerRepo は、同じ Repo から複数回 ChangedFiles() を
// 呼んでも git を再実行せず、最初に取得した結果を返し続けることを確かめる。spotter の
// 1 回の実行の中ではインデックスが変わらない前提のキャッシュなので、Go 側を経由せず
// 直接インデックスを変えても同じ Repo からは反映されない（別の Repo インスタンスなら
// 最新の状態が見える）。
func TestStagedSourceChangedFilesIsMemoizedPerRepo(t *testing.T) {
	repo, _ := newTestRepo(t)
	dir := repo.Dir

	if err := os.WriteFile(filepath.Join(dir, "first.txt"), []byte("1\n"), 0o644); err != nil {
		t.Fatalf("ファイル作成に失敗しました: %v", err)
	}
	runGit(t, dir, "add", "first.txt")

	src := repo.StagedSource()
	before, err := src.ChangedFiles()
	if err != nil {
		t.Fatalf("ChangedFiles() error: %v", err)
	}
	if len(before) != 1 || before[0] != "first.txt" {
		t.Fatalf("最初の ChangedFiles() は first.txt だけのはず, got %v", before)
	}

	// 同じ repo.run/cachedRun を経由しない形でインデックスへ 2 個目のファイルを足す。
	if err := os.WriteFile(filepath.Join(dir, "second.txt"), []byte("2\n"), 0o644); err != nil {
		t.Fatalf("ファイル作成に失敗しました: %v", err)
	}
	runGit(t, dir, "add", "second.txt")

	after, err := src.ChangedFiles()
	if err != nil {
		t.Fatalf("ChangedFiles() error (2 回目): %v", err)
	}
	if len(after) != 1 || after[0] != "first.txt" {
		t.Fatalf("同じ Repo からの 2 回目の ChangedFiles() はキャッシュされた結果のはず, got %v", after)
	}

	fresh := gitutil.New(dir).StagedSource()
	freshFiles, err := fresh.ChangedFiles()
	if err != nil {
		t.Fatalf("ChangedFiles() error (別 Repo): %v", err)
	}
	got := map[string]bool{}
	for _, f := range freshFiles {
		got[f] = true
	}
	if !got["first.txt"] || !got["second.txt"] {
		t.Errorf("別の Repo インスタンスからは両方のファイルが見えるはず, got %v", freshFiles)
	}
}

// TestStagedSourceExistsIsMemoizedPerRepo は Exists() の元になるインデックスのファイル
// 集合が Repo ごとに 1 回だけ取得され、以後は使い回されることを確かめる。
func TestStagedSourceExistsIsMemoizedPerRepo(t *testing.T) {
	repo, _ := newTestRepo(t)
	dir := repo.Dir

	if err := os.WriteFile(filepath.Join(dir, "cache.txt"), []byte("x\n"), 0o644); err != nil {
		t.Fatalf("ファイル作成に失敗しました: %v", err)
	}
	runGit(t, dir, "add", "cache.txt")

	src := repo.StagedSource()
	if ok, err := src.Exists("cache.txt"); err != nil || !ok {
		t.Fatalf("ステージ済みの cache.txt は存在するはず, ok=%v err=%v", ok, err)
	}

	// インデックスから直接（Go 側を経由せず）外す。同じ Repo なら、この変更後も
	// 最初に取得したファイル集合のキャッシュを返し続けるはず。
	runGit(t, dir, "rm", "-q", "--cached", "cache.txt")

	if ok, err := src.Exists("cache.txt"); err != nil || !ok {
		t.Errorf("同じ Repo からの 2 回目の Exists() はキャッシュされた結果 true のはず, ok=%v err=%v", ok, err)
	}

	fresh := gitutil.New(dir).StagedSource()
	if ok, err := fresh.Exists("cache.txt"); err != nil || ok {
		t.Errorf("別の Repo インスタンスでは最新のインデックス（削除済み）が見えるはず, ok=%v err=%v", ok, err)
	}
}

// TestRangeSourceExistsPerToIsIndependent は、同じ Repo から to の異なる RangeSource を
// 複数作っても、Exists() が参照するファイル集合のキャッシュが to ごとに独立していて
// 混ざらないことを確かめる。
func TestRangeSourceExistsPerToIsIndependent(t *testing.T) {
	repo, from := newTestRepo(t)
	dir := repo.Dir

	runGit(t, dir, "rm", "-q", "a.txt")
	runGit(t, dir, "commit", "-q", "-m", "delete a.txt")
	to1 := runGit(t, dir, "rev-parse", "HEAD")

	if err := os.WriteFile(filepath.Join(dir, "b.txt"), []byte("b\n"), 0o644); err != nil {
		t.Fatalf("ファイル作成に失敗しました: %v", err)
	}
	runGit(t, dir, "add", "b.txt")
	runGit(t, dir, "commit", "-q", "-m", "add b.txt")
	to2 := runGit(t, dir, "rev-parse", "HEAD")

	if ok, err := repo.RangeSource(from, to1).Exists("a.txt"); err != nil || ok {
		t.Errorf("to1 の時点で a.txt は削除済みのはず, ok=%v err=%v", ok, err)
	}
	if ok, err := repo.RangeSource(from, to1).Exists("b.txt"); err != nil || ok {
		t.Errorf("to1 の時点で b.txt はまだ存在しないはず, ok=%v err=%v", ok, err)
	}
	if ok, err := repo.RangeSource(from, to2).Exists("b.txt"); err != nil || !ok {
		t.Errorf("to2 の時点で b.txt は存在するはず, ok=%v err=%v", ok, err)
	}
	if ok, err := repo.RangeSource(from, to1).Exists("a.txt"); err != nil || ok {
		t.Errorf("to1 を再度参照しても a.txt は存在しないままのはず, ok=%v err=%v", ok, err)
	}
}

func TestCommitExists(t *testing.T) {
	repo, sha := newTestRepo(t)

	ok, err := repo.CommitExists(sha)
	if err != nil {
		t.Fatalf("CommitExists() error: %v", err)
	}
	if !ok {
		t.Errorf("実在するコミットのはずが CommitExists() = false")
	}
}

func TestCommitExistsAllZero(t *testing.T) {
	repo, _ := newTestRepo(t)

	ok, err := repo.CommitExists("0000000000000000000000000000000000000000")
	if err != nil {
		t.Fatalf("CommitExists() error: %v", err)
	}
	if ok {
		t.Errorf("全ゼロの SHA は実在しないはずが CommitExists() = true")
	}
}

func TestCommitExistsEmpty(t *testing.T) {
	repo, _ := newTestRepo(t)

	ok, err := repo.CommitExists("")
	if err != nil {
		t.Fatalf("CommitExists() error: %v", err)
	}
	if ok {
		t.Errorf("空文字は実在しないはずが CommitExists() = true")
	}
}

func TestInMergeNormal(t *testing.T) {
	repo, _ := newTestRepo(t)

	inMerge, err := repo.InMerge()
	if err != nil {
		t.Fatalf("InMerge() error: %v", err)
	}
	if inMerge {
		t.Errorf("通常時は InMerge() = false のはずが true")
	}
}

func TestInMergeDuringConflict(t *testing.T) {
	repo, _ := newTestRepo(t)
	dir := repo.Dir

	runGit(t, dir, "checkout", "-q", "-b", "feature")
	if err := os.WriteFile(filepath.Join(dir, "a.txt"), []byte("a\nfeature\n"), 0o644); err != nil {
		t.Fatalf("ファイル書き込みに失敗しました: %v", err)
	}
	runGit(t, dir, "commit", "-q", "-am", "feature change")

	runGit(t, dir, "checkout", "-q", "main")
	if err := os.WriteFile(filepath.Join(dir, "a.txt"), []byte("a\nmain\n"), 0o644); err != nil {
		t.Fatalf("ファイル書き込みに失敗しました: %v", err)
	}
	runGit(t, dir, "commit", "-q", "-am", "main change")

	// コンフリクトするマージなので、コミットされないまま MERGE_HEAD が残る。失敗そのものを
	// 検証したいので runGit ではなく exec.Command を直接呼ぶ。
	cmd := exec.Command("git", "merge", "feature")
	cmd.Dir = dir
	if out, err := cmd.CombinedOutput(); err == nil {
		t.Fatalf("コンフリクトするマージのはずが成功しました: %s", out)
	}

	inMerge, err := repo.InMerge()
	if err != nil {
		t.Fatalf("InMerge() error: %v", err)
	}
	if !inMerge {
		t.Errorf("コンフリクト中は InMerge() = true のはずが false")
	}

	runGit(t, dir, "merge", "--abort")

	inMerge, err = repo.InMerge()
	if err != nil {
		t.Fatalf("InMerge() error: %v", err)
	}
	if inMerge {
		t.Errorf("merge --abort 後は InMerge() = false のはずが true")
	}
}

func TestTopLevel(t *testing.T) {
	repo, _ := newTestRepo(t)

	top, err := repo.TopLevel()
	if err != nil {
		t.Fatalf("TopLevel() error: %v", err)
	}

	if !sameDir(t, top, repo.Dir) {
		t.Errorf("TopLevel() = %q, want 同じディレクトリを指す %q", top, repo.Dir)
	}
}

func TestTopLevelFromSubdirectory(t *testing.T) {
	repo, _ := newTestRepo(t)

	sub := filepath.Join(repo.Dir, "sub", "dir")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatalf("サブディレクトリの作成に失敗しました: %v", err)
	}

	subRepo := gitutil.New(sub)

	top, err := subRepo.TopLevel()
	if err != nil {
		t.Fatalf("TopLevel() error: %v", err)
	}

	if !sameDir(t, top, repo.Dir) {
		t.Errorf("サブディレクトリからの TopLevel() = %q, want 同じディレクトリを指す %q", top, repo.Dir)
	}
}

func TestPrefixAtTopLevelIsEmpty(t *testing.T) {
	repo, _ := newTestRepo(t)

	prefix, err := repo.Prefix()
	if err != nil {
		t.Fatalf("Prefix() error: %v", err)
	}

	if prefix != "" {
		t.Errorf("Prefix() = %q, want リポジトリのトップレベルでは空文字列", prefix)
	}
}

func TestPrefixOutsideGitRepoIsError(t *testing.T) {
	repo := gitutil.New(t.TempDir())

	if _, err := repo.Prefix(); err == nil {
		t.Fatalf("Prefix() error = nil, git リポジトリでないディレクトリではエラーのはず")
	}
}

func TestPrefixFromSubdirectory(t *testing.T) {
	repo, _ := newTestRepo(t)

	sub := filepath.Join(repo.Dir, "sub", "dir")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatalf("サブディレクトリの作成に失敗しました: %v", err)
	}

	subRepo := gitutil.New(sub)

	prefix, err := subRepo.Prefix()
	if err != nil {
		t.Fatalf("Prefix() error: %v", err)
	}

	if prefix != "sub/dir/" {
		t.Errorf("Prefix() = %q, want %q", prefix, "sub/dir/")
	}
}

// sameDir は 2 つのパスが同一ディレクトリを指すかどうかを os.SameFile で判定する
// （シンボリックリンクの解決やパス表記の揺れを吸収する。macOS の /tmp → /private/tmp
// のようなケースを filepath.EvalSymlinks + 文字列比較より確実に扱える）。
func sameDir(t *testing.T, a, b string) bool {
	t.Helper()
	fa, err := os.Stat(a)
	if err != nil {
		t.Fatalf("os.Stat(%q): %v", a, err)
	}
	fb, err := os.Stat(b)
	if err != nil {
		t.Fatalf("os.Stat(%q): %v", b, err)
	}
	return os.SameFile(fa, fb)
}

func TestExistsIndexAndRefNamedIndexDoNotShareCache(t *testing.T) {
	repo, from := newTestRepo(t)
	dir := repo.Dir

	// "index" という名前のブランチは a.txt を含む初期コミットを指し、
	// インデックスからは a.txt を消しておく。
	runGit(t, dir, "branch", "index", from)
	runGit(t, dir, "rm", "-q", "--cached", "a.txt")

	if ok, err := repo.StagedSource().Exists("a.txt"); err != nil || ok {
		t.Errorf("インデックスでは a.txt は削除済みのはず, ok=%v err=%v", ok, err)
	}
	if ok, err := repo.RangeSource(from, "index").Exists("a.txt"); err != nil || !ok {
		t.Errorf("ブランチ index には a.txt があるはず, ok=%v err=%v", ok, err)
	}
}

func TestConfigGetUnsetIsNotOK(t *testing.T) {
	repo, _ := newTestRepo(t)

	value, ok, err := repo.ConfigGet("spotter.does-not-exist")
	if err != nil {
		t.Fatalf("ConfigGet() error: %v", err)
	}
	if ok {
		t.Errorf("未設定のキーは ok=false のはずが true, value=%q", value)
	}
	if value != "" {
		t.Errorf("未設定のキーは value=\"\" のはず, got %q", value)
	}
}

func TestConfigSetThenConfigGetRoundTrips(t *testing.T) {
	repo, _ := newTestRepo(t)

	if err := repo.ConfigSet("spotter.test-key", "spotter-value"); err != nil {
		t.Fatalf("ConfigSet() error: %v", err)
	}

	value, ok, err := repo.ConfigGet("spotter.test-key")
	if err != nil {
		t.Fatalf("ConfigGet() error: %v", err)
	}
	if !ok {
		t.Fatalf("ConfigSet 直後は ok=true のはず")
	}
	if value != "spotter-value" {
		t.Errorf("ConfigGet() = %q, want %q", value, "spotter-value")
	}
}

func TestGitPathResolvesUnderGitDir(t *testing.T) {
	repo, _ := newTestRepo(t)

	got, err := repo.GitPath("hooks")
	if err != nil {
		t.Fatalf("GitPath() error: %v", err)
	}

	// rev-parse --git-path はリポジトリからの相対パスを返す場合があるため、
	// 絶対パスでなければ repo.Dir からの相対として解決してから比較する。
	resolved := got
	if !filepath.IsAbs(resolved) {
		resolved = filepath.Join(repo.Dir, filepath.FromSlash(resolved))
	}

	want := filepath.Join(repo.Dir, ".git", "hooks")
	if !sameDir(t, resolved, want) {
		t.Errorf("GitPath(\"hooks\") = %q, want 同じディレクトリを指す %q", got, want)
	}
}

func TestHeadCommitMatchesRevParse(t *testing.T) {
	repo, sha := newTestRepo(t)

	got, err := repo.HeadCommit()
	if err != nil {
		t.Fatalf("HeadCommit() error: %v", err)
	}
	if got != sha {
		t.Errorf("HeadCommit() = %q, want %q", got, sha)
	}
}

func TestConfigChangeLog(t *testing.T) {
	repo, initialSHA := newTestRepo(t)
	dir := repo.Dir

	// 1st: 設定ファイルとは無関係な変更。
	if err := os.WriteFile(filepath.Join(dir, "a.txt"), []byte("a\nb\n"), 0o644); err != nil {
		t.Fatalf("ファイル書き込みに失敗しました: %v", err)
	}
	runGit(t, dir, "commit", "-q", "-am", "unrelated change")

	// 2nd: 設定ファイルを追加する。
	if err := os.WriteFile(filepath.Join(dir, ".spotter.yml"), []byte("checks: {}\n"), 0o644); err != nil {
		t.Fatalf("ファイル書き込みに失敗しました: %v", err)
	}
	runGit(t, dir, "add", ".spotter.yml")
	runGit(t, dir, "commit", "-q", "-m", "add config")
	configSHA := runGit(t, dir, "rev-parse", "--short", "HEAD")

	// 3rd: 設定ファイルとは無関係な変更。
	if err := os.WriteFile(filepath.Join(dir, "a.txt"), []byte("a\nb\nc\n"), 0o644); err != nil {
		t.Fatalf("ファイル書き込みに失敗しました: %v", err)
	}
	runGit(t, dir, "commit", "-q", "-am", "another unrelated change")

	got, err := repo.ConfigChangeLog(initialSHA+"..HEAD", ".spotter.yml")
	if err != nil {
		t.Fatalf("ConfigChangeLog() error: %v", err)
	}
	if len(got) != 1 || !strings.HasPrefix(got[0], configSHA+" ") {
		t.Fatalf("ConfigChangeLog() = %v, want 1 件（%s から始まる行）", got, configSHA)
	}
}

func TestConfigChangeLogNoMatchesReturnsEmpty(t *testing.T) {
	repo, initialSHA := newTestRepo(t)
	dir := repo.Dir

	if err := os.WriteFile(filepath.Join(dir, "a.txt"), []byte("a\nb\n"), 0o644); err != nil {
		t.Fatalf("ファイル書き込みに失敗しました: %v", err)
	}
	runGit(t, dir, "commit", "-q", "-am", "unrelated change")

	got, err := repo.ConfigChangeLog(initialSHA+"..HEAD", ".spotter.yml")
	if err != nil {
		t.Fatalf("ConfigChangeLog() error: %v", err)
	}
	if len(got) != 0 {
		t.Errorf("ConfigChangeLog() = %v, want 空", got)
	}
}

func TestResolveCommit(t *testing.T) {
	repo, sha := newTestRepo(t)
	dir := repo.Dir

	runGit(t, dir, "tag", "-a", "annotated", "-m", "annotated tag")
	annotatedSHA := runGit(t, dir, "rev-parse", "annotated")

	tests := []struct {
		name    string
		ref     string
		wantSHA string
		wantOK  bool
	}{
		{"コミットの sha はそのまま peel できる", sha, sha, true},
		{"注釈付き tag は指す先のコミットに peel できる", annotatedSHA, sha, true},
		{"実在しない sha は peel できない", "0123456789abcdef0123456789abcdef01234567", "", false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			gotSHA, gotOK, err := repo.ResolveCommit(tt.ref)
			if err != nil {
				t.Fatalf("ResolveCommit() error: %v", err)
			}
			if gotOK != tt.wantOK {
				t.Fatalf("ResolveCommit() ok = %v, want %v", gotOK, tt.wantOK)
			}
			if gotOK && gotSHA != tt.wantSHA {
				t.Errorf("ResolveCommit() = %q, want %q", gotSHA, tt.wantSHA)
			}
		})
	}
}

// addOriginRemoteAndPush は dir のリポジトリに origin という bare remote を追加し、main を
// push・fetch した状態にする（origin/main が実在するリモート追跡 ref になる）。
func addOriginRemoteAndPush(t *testing.T, dir string) {
	t.Helper()
	remote := t.TempDir()
	initCmd := exec.Command("git", "init", "-q", "--bare", remote)
	if out, err := initCmd.CombinedOutput(); err != nil {
		t.Fatalf("git init --bare: %v\n%s", err, out)
	}
	runGit(t, dir, "remote", "add", "origin", remote)
	runGit(t, dir, "push", "-q", "origin", "main")
	runGit(t, dir, "fetch", "-q", "origin")
}

// TestUnpushedRangeOriginFallsBackToHead は、リモート追跡 ref が 1 つも無い場合と、
// 未 push のコミットが無い場合のどちらも、比較元が HEAD になり messages が空のままである
// （履歴全体とは比較しない）ことを確認する。
func TestUnpushedRangeOriginFallsBackToHead(t *testing.T) {
	tests := []struct {
		name  string
		setup func(t *testing.T, dir string)
	}{
		{"リモート追跡 ref が 1 つも無い", func(t *testing.T, dir string) { t.Helper() }},
		{"未 push のコミットが無い", addOriginRemoteAndPush},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo, headSHA := newTestRepo(t)
			tt.setup(t, repo.Dir)

			base, messages, err := repo.UnpushedRangeOrigin()
			if err != nil {
				t.Fatalf("UnpushedRangeOrigin() error: %v", err)
			}
			if base != headSHA {
				t.Errorf("base = %q, want HEAD (%q)", base, headSHA)
			}
			if messages != nil {
				t.Errorf("messages は空のはず, got %v", messages)
			}
		})
	}
}

// TestUnpushedRangeOriginNoHeadReturnsEmptyBase は、コミットが 1 つも無いリポジトリでは
// base が空文字列（stagedSource が HEAD を暗黙の比較元として扱う）になることを確認する。
func TestUnpushedRangeOriginNoHeadReturnsEmptyBase(t *testing.T) {
	dir := t.TempDir()
	runGit(t, dir, "init", "-q", "-b", "main")

	base, messages, err := gitutil.New(dir).UnpushedRangeOrigin()
	if err != nil {
		t.Fatalf("UnpushedRangeOrigin() error: %v", err)
	}
	if base != "" {
		t.Errorf("HEAD が無ければ base は空文字列のはず, got %q", base)
	}
	if messages != nil {
		t.Errorf("messages は空のはず, got %v", messages)
	}
}

// TestUnpushedRangeOriginWithUnpushedCommits は、未 push のコミットがあれば base が
// その最古のものの親（＝ push 済みのコミット）になり、messages に未 push の HEAD 自身の
// メッセージが含まれることを確認する。
func TestUnpushedRangeOriginWithUnpushedCommits(t *testing.T) {
	repo, pushedSHA := newTestRepo(t)
	dir := repo.Dir
	addOriginRemoteAndPush(t, dir)

	if err := os.WriteFile(filepath.Join(dir, "b.txt"), []byte("b\n"), 0o644); err != nil {
		t.Fatalf("ファイル作成に失敗しました: %v", err)
	}
	runGit(t, dir, "add", "b.txt")
	runGit(t, dir, "commit", "-q", "-m", "2nd")

	base, messages, err := repo.UnpushedRangeOrigin()
	if err != nil {
		t.Fatalf("UnpushedRangeOrigin() error: %v", err)
	}
	if base != pushedSHA {
		t.Errorf("base = %q, want push 済みの %q", base, pushedSHA)
	}
	if len(messages) != 1 || !strings.Contains(messages[0], "2nd") {
		t.Errorf("messages に未 push の HEAD のメッセージが含まれるはず, got %v", messages)
	}
}

// TestUnpushedRangeOriginSkipsMergeCommit は、未 push 範囲の途中にマージコミットが
// あっても base の算出（RevListNoMerges と同じくマージコミット自体は一覧から除く）が
// 破綻しないことを確認する。この場面ではマージした両方の非マージコミットの親が同じ
// push 済みコミットになるため、base はそのコミットで一意に決まる。messages は
// RangeMessages（既存の range squashed 粒度が免除判定に使うのと同じ関数）をそのまま
// 使うため、マージコミット自身のメッセージも含めて返る。
func TestUnpushedRangeOriginSkipsMergeCommit(t *testing.T) {
	repo, pushedSHA := newTestRepo(t)
	dir := repo.Dir
	addOriginRemoteAndPush(t, dir)

	runGit(t, dir, "checkout", "-q", "-b", "feature")
	if err := os.WriteFile(filepath.Join(dir, "feature.txt"), []byte("f\n"), 0o644); err != nil {
		t.Fatalf("ファイル作成に失敗しました: %v", err)
	}
	runGit(t, dir, "add", "feature.txt")
	runGit(t, dir, "commit", "-q", "-m", "feature change")

	runGit(t, dir, "checkout", "-q", "main")
	if err := os.WriteFile(filepath.Join(dir, "main.txt"), []byte("m\n"), 0o644); err != nil {
		t.Fatalf("ファイル作成に失敗しました: %v", err)
	}
	runGit(t, dir, "add", "main.txt")
	runGit(t, dir, "commit", "-q", "-m", "main change")

	runGit(t, dir, "merge", "--no-ff", "-q", "-m", "merge feature", "feature")

	base, messages, err := repo.UnpushedRangeOrigin()
	if err != nil {
		t.Fatalf("UnpushedRangeOrigin() error: %v", err)
	}
	if base != pushedSHA {
		t.Errorf("マージコミットを含んでいても base は push 済みの %q のはず, got %q", pushedSHA, base)
	}
	joined := strings.Join(messages, "\n")
	if !strings.Contains(joined, "main change") || !strings.Contains(joined, "feature change") {
		t.Errorf("マージされた両方の非マージコミットのメッセージが含まれるはず, got %v", messages)
	}
}

// TestUnpushedRangeOriginRootCommitUnpushedUsesEmptyTree は、根コミットまで未 push
// （main 自体は push せず、無関係な別ブランチだけ push してリモート追跡 ref を作る）な場合、
// base が EmptyTree になることを確認する。
func TestUnpushedRangeOriginRootCommitUnpushedUsesEmptyTree(t *testing.T) {
	repo, rootSHA := newTestRepo(t)
	dir := repo.Dir

	remote := t.TempDir()
	initCmd := exec.Command("git", "init", "-q", "--bare", remote)
	if out, err := initCmd.CombinedOutput(); err != nil {
		t.Fatalf("git init --bare: %v\n%s", err, out)
	}
	runGit(t, dir, "remote", "add", "origin", remote)

	runGit(t, dir, "checkout", "-q", "--orphan", "other")
	if err := os.WriteFile(filepath.Join(dir, "other.txt"), []byte("o\n"), 0o644); err != nil {
		t.Fatalf("ファイル作成に失敗しました: %v", err)
	}
	runGit(t, dir, "add", "other.txt")
	runGit(t, dir, "commit", "-q", "-m", "other root")
	runGit(t, dir, "push", "-q", "origin", "other")
	runGit(t, dir, "fetch", "-q", "origin")
	runGit(t, dir, "checkout", "-q", "main")

	base, messages, err := repo.UnpushedRangeOrigin()
	if err != nil {
		t.Fatalf("UnpushedRangeOrigin() error: %v", err)
	}
	if base != gitutil.EmptyTree {
		t.Errorf("根コミット（%s）が未 push 範囲に含まれるので base は EmptyTree のはず, got %q", rootSHA, base)
	}
	if len(messages) != 1 || !strings.Contains(messages[0], "1st") {
		t.Errorf("messages は根コミット自身のメッセージだけのはず, got %v", messages)
	}
}

// TestStagedSourceFromComparesAgainstGivenBase は、StagedSourceFrom に渡した base が
// HEAD より前のコミットでも、そこからインデックスまでの累積差分を返すことを確認する
// （squashed 粒度の staged 起動が「未 push 範囲の起点」を base に使うための土台）。
func TestStagedSourceFromComparesAgainstGivenBase(t *testing.T) {
	repo, c1 := newTestRepo(t)
	dir := repo.Dir

	if err := os.WriteFile(filepath.Join(dir, "b.txt"), []byte("b\n"), 0o644); err != nil {
		t.Fatalf("ファイル作成に失敗しました: %v", err)
	}
	runGit(t, dir, "add", "b.txt")
	runGit(t, dir, "commit", "-q", "-m", "2nd")

	if err := os.WriteFile(filepath.Join(dir, "c.txt"), []byte("c\n"), 0o644); err != nil {
		t.Fatalf("ファイル作成に失敗しました: %v", err)
	}
	runGit(t, dir, "add", "c.txt")

	changedFromHead, err := repo.StagedSource().ChangedFiles()
	if err != nil {
		t.Fatalf("ChangedFiles() error: %v", err)
	}
	if !equalUnordered(changedFromHead, []string{"c.txt"}) {
		t.Errorf("HEAD 基準（StagedSource）では c.txt だけのはず, got %v", changedFromHead)
	}

	fromC1 := repo.StagedSourceFrom(c1)
	changedFromC1, err := fromC1.ChangedFiles()
	if err != nil {
		t.Fatalf("ChangedFiles() error: %v", err)
	}
	if !equalUnordered(changedFromC1, []string{"b.txt", "c.txt"}) {
		t.Errorf("c1 基準（StagedSourceFrom）では b.txt と c.txt の両方が見えるはず, got %v", changedFromC1)
	}

	er := mustEndpointReader(t, fromC1)
	if _, ok, err := er.BaseFile("b.txt"); err != nil {
		t.Fatalf("BaseFile() error: %v", err)
	} else if ok {
		t.Errorf("c1 時点には b.txt が無いので BaseFile(\"b.txt\") は ok=false のはず")
	}
}

// TestStagedSourceFromEmptyTreeBaseFileNotFound は、base に EmptyTree を渡すと
// BaseFile が常に ok=false を返すことを確認する（rangeSource の from=EmptyTree と同じ扱い）。
func TestStagedSourceFromEmptyTreeBaseFileNotFound(t *testing.T) {
	repo, _ := newTestRepo(t)

	er := mustEndpointReader(t, repo.StagedSourceFrom(gitutil.EmptyTree))
	data, ok, err := er.BaseFile("a.txt")
	if err != nil {
		t.Fatalf("BaseFile() error: %v", err)
	}
	if ok {
		t.Errorf("base=EmptyTree では ok=false のはずが true, data=%q", data)
	}
}

// diffResult は Stats と DiffLines の結果（エラーを含む）を、設定の違いで比べられる形に
// まとめたもの。
type diffResult struct {
	stats    string
	diffs    map[string]string
	errorMsg string
}

func collectDiffResult(src check.Source, paths []string) diffResult {
	res := diffResult{diffs: map[string]string{}}
	stats, err := src.Stats()
	if err != nil {
		res.errorMsg = err.Error()
		return res
	}
	res.stats = fmt.Sprintf("%+v", stats)
	for _, p := range paths {
		diff, err := src.DiffLines(p)
		if err != nil {
			res.errorMsg = err.Error()
			return res
		}
		res.diffs[p] = diff
	}
	return res
}

// setupConfigSensitiveDiff は、利用者の git 設定で diff の出力が変わる変更をステージする。
// 戻り値は DiffLines を取るパス。
func setupConfigSensitiveDiff(t *testing.T, dir, baseSHA string) []string {
	t.Helper()
	lines := func(ls ...string) []byte { return []byte(strings.Join(ls, "\n") + "\n") }

	// algo.txt: myers / patience / histogram で numstat の行数が 3 通りに分かれる。
	writeTestFile(t, dir, "algo.txt", lines("{", "a", "a", "a", "}", "{", "}", "c", "a", "c", "a", "b", "}", "a"))
	// indent.txt: diff.indentHeuristic の有無で追加行の位置（行番号）が変わる。
	writeTestFile(t, dir, "indent.txt", lines("", "{", "", "  x", "  y", "f(){", "  x", "f(){"))
	// hunks.txt: 離れた 3 か所の変更。diff.interHunkContext で 1 つのハンクにまとめられる。
	writeTestFile(t, dir, "hunks.txt", lines("a", "b", "c", "d", "e", "f", "g"))
	// old.txt: 改名だけの変更。diff.renames=false だと全行の追加と削除になる。
	writeTestFile(t, dir, "old.txt", lines("1", "2", "3", "4", "5"))
	runGit(t, dir, "add", "-A")
	runGit(t, dir, "update-index", "--add", "--cacheinfo", "160000,"+baseSHA+",sub")
	runGit(t, dir, "commit", "-q", "-m", "base")
	headSHA := runGit(t, dir, "rev-parse", "HEAD")

	writeTestFile(t, dir, "algo.txt", lines("{", "b", "{", "{", "a", "}", "c", "a", "c", "c", "a", "c", "a", "{"))
	writeTestFile(t, dir, "indent.txt", lines("", "{", "", "  x", "  y", "f(){", "  x", "f(){", "  y", "  x", "f(){"))
	writeTestFile(t, dir, "hunks.txt", lines("A", "b", "c", "D", "e", "f", "G"))
	runGit(t, dir, "mv", "old.txt", "new.txt")
	runGit(t, dir, "add", "-A")
	// sub: submodule（gitlink）の指す commit を変える。diff.submodule で -U0 の表記が変わる。
	// 作業ツリーに sub が無いため add -A で index から外れるので、--add で入れ直す。
	runGit(t, dir, "update-index", "--add", "--cacheinfo", "160000,"+headSHA+",sub")
	return []string{"algo.txt", "indent.txt", "hunks.txt", "new.txt", "sub"}
}

func TestDiffResultsIgnoreUserDiffConfig(t *testing.T) {
	tests := []struct {
		name       string
		config     [][2]string
		attributes string
	}{
		{name: "diff.algorithm=histogram", config: [][2]string{{"diff.algorithm", "histogram"}}},
		{name: "diff.algorithm=patience", config: [][2]string{{"diff.algorithm", "patience"}}},
		{name: "diff ドライバの algorithm", config: [][2]string{{"diff.spot.algorithm", "histogram"}}, attributes: "* diff=spot\n"},
		{name: "diff ドライバの textconv", config: [][2]string{{"diff.spot.textconv", "false"}}, attributes: "* diff=spot\n"},
		{name: "diff.external", config: [][2]string{{"diff.external", "false"}}},
		{name: "diff.renames=false", config: [][2]string{{"diff.renames", "false"}}},
		{name: "color.ui=always", config: [][2]string{{"color.ui", "always"}}},
		{name: "diff.indentHeuristic=false", config: [][2]string{{"diff.indentHeuristic", "false"}}},
		{name: "diff.interHunkContext=5", config: [][2]string{{"diff.interHunkContext", "5"}}},
		{name: "diff.submodule=log", config: [][2]string{{"diff.submodule", "log"}}},
		{name: "diff.noprefix=true", config: [][2]string{{"diff.noprefix", "true"}}},
		{name: "diff.mnemonicPrefix=true", config: [][2]string{{"diff.mnemonicPrefix", "true"}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo, baseSHA := newTestRepo(t)
			dir := repo.Dir
			paths := setupConfigSensitiveDiff(t, dir, baseSHA)

			wantStaged := collectDiffResult(gitutil.New(dir).StagedSource(), paths)
			fromSHA := runGit(t, dir, "rev-parse", "HEAD")
			runGit(t, dir, "commit", "-q", "-m", "change")
			toSHA := runGit(t, dir, "rev-parse", "HEAD")
			wantRange := collectDiffResult(gitutil.New(dir).RangeSource(fromSHA, toSHA), paths)
			// staged の比較に戻すため、変更を index に残したままコミットだけ取り消す。
			runGit(t, dir, "reset", "-q", "--soft", fromSHA)

			// 利用者の設定はグローバル設定として渡す（リポジトリの .git/config に書く設定と
			// 同じく git が読み、テストを動かす環境のリポジトリ設定の扱いに左右されない）。
			globalConfig := filepath.Join(t.TempDir(), "gitconfig")
			for _, kv := range tt.config {
				runGit(t, dir, "config", "--file", globalConfig, kv[0], kv[1])
			}
			t.Setenv("GIT_CONFIG_GLOBAL", globalConfig)
			if tt.attributes != "" {
				attrPath := runGit(t, dir, "rev-parse", "--git-path", "info/attributes")
				if err := os.MkdirAll(filepath.Dir(filepath.Join(dir, attrPath)), 0o755); err != nil {
					t.Fatalf("ディレクトリ作成に失敗しました: %v", err)
				}
				writeTestFile(t, dir, attrPath, []byte(tt.attributes))
			}

			if got := collectDiffResult(gitutil.New(dir).StagedSource(), paths); !reflect.DeepEqual(got, wantStaged) {
				t.Errorf("staged の結果が設定で変わりました\ngot:  %+v\nwant: %+v", got, wantStaged)
			}
			if got := collectDiffResult(gitutil.New(dir).RangeSource(fromSHA, toSHA), paths); !reflect.DeepEqual(got, wantRange) {
				t.Errorf("range の結果が設定で変わりました\ngot:  %+v\nwant: %+v", got, wantRange)
			}
		})
	}
}

// quotedPathNames は `-z` なしの git の出力でクォートやエスケープの対象になる文字を含むパス。
// ファイルシステムを通さずインデックスに直接入れるため、作業ツリーに作れない名前も使える。
// Git for Windows は core.protectNTFS により、NTFS で使えない文字（引用符・バックスラッシュ・
// 制御文字）を含むパスをインデックスにも入れられないため、Windows では非 ASCII のパスだけにする。
func quotedPathNames() []string {
	paths := []string{"文書/日本語.md"}
	if runtime.GOOS != "windows" {
		paths = append(paths, "q\"uote.txt", "tab\tname.txt", "new\nline.txt", `back\slash.txt`)
	}
	return paths
}

func TestChangedFilesReturnsRawPathsRegardlessOfQuotePath(t *testing.T) {
	tests := []struct {
		name   string
		config [][2]string
	}{
		{name: "core.quotepath 未設定"},
		{name: "core.quotepath=true", config: [][2]string{{"core.quotepath", "true"}}},
		{name: "core.quotepath=false", config: [][2]string{{"core.quotepath", "false"}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// 開発者の ~/.gitconfig に左右されないよう、グローバル設定を空から組み立てる。
			configDir := t.TempDir()
			globalConfig := filepath.Join(configDir, "gitconfig")
			writeTestFile(t, configDir, "gitconfig", nil)
			for _, kv := range tt.config {
				runGit(t, configDir, "config", "--file", globalConfig, kv[0], kv[1])
			}
			t.Setenv("GIT_CONFIG_GLOBAL", globalConfig)

			repo, fromSHA := newTestRepo(t)
			dir := repo.Dir
			want := quotedPathNames()
			blob := hashObject(t, dir, "x\n")
			for _, p := range want {
				runGit(t, dir, "update-index", "--add", "--cacheinfo", "100644,"+blob+","+p)
			}

			staged, err := repo.StagedSource().ChangedFiles()
			if err != nil {
				t.Fatalf("staged の ChangedFiles: %v", err)
			}
			if !equalUnordered(staged, want) {
				t.Errorf("staged の ChangedFiles = %q, want %q", staged, want)
			}

			runGit(t, dir, "commit", "-q", "-m", "change")
			toSHA := runGit(t, dir, "rev-parse", "HEAD")
			ranged, err := repo.RangeSource(fromSHA, toSHA).ChangedFiles()
			if err != nil {
				t.Fatalf("range の ChangedFiles: %v", err)
			}
			if !equalUnordered(ranged, want) {
				t.Errorf("range の ChangedFiles = %q, want %q", ranged, want)
			}
		})
	}
}

// hashObject は content を blob としてリポジトリに書き、その sha を返す。
func hashObject(t *testing.T, dir, content string) string {
	t.Helper()
	cmd := exec.Command("git", "hash-object", "-w", "--stdin")
	cmd.Dir = dir
	cmd.Stdin = strings.NewReader(content)
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("git hash-object: %v", err)
	}
	return strings.TrimSpace(string(out))
}
