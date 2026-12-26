//go:build unit

package service

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

type updateServiceCacheStub struct {
	data string
}

func (s *updateServiceCacheStub) GetUpdateInfo(context.Context) (string, error) {
	if s.data == "" {
		return "", errors.New("cache miss")
	}
	return s.data, nil
}

func (s *updateServiceCacheStub) SetUpdateInfo(_ context.Context, data string, _ time.Duration) error {
	s.data = data
	return nil
}

type updateServiceGitHubClientStub struct {
	release        *GitHubRelease
	recentReleases []*GitHubRelease
	recentErr      error
	lastRepo       string
}

func (s *updateServiceGitHubClientStub) FetchLatestRelease(_ context.Context, repo string) (*GitHubRelease, error) {
	s.lastRepo = repo
	return s.release, nil
}

func (s *updateServiceGitHubClientStub) FetchRecentReleases(_ context.Context, repo string, _ int) ([]*GitHubRelease, error) {
	s.lastRepo = repo
	return s.recentReleases, s.recentErr
}

func (s *updateServiceGitHubClientStub) DownloadFile(context.Context, string, string, int64) error {
	panic("DownloadFile should not be called when no update is available")
}

func (s *updateServiceGitHubClientStub) FetchChecksumFile(context.Context, string) ([]byte, error) {
	panic("FetchChecksumFile should not be called when no update is available")
}

func TestResolveUpdateGitHubRepoDefaultAndOverride(t *testing.T) {
	t.Setenv("UPDATE_GITHUB_REPO", "")
	require.Equal(t, defaultUpdateGitHubRepo, resolveUpdateGitHubRepo())

	t.Setenv("UPDATE_GITHUB_REPO", "Wei-Shaw/sub2api")
	require.Equal(t, "Wei-Shaw/sub2api", resolveUpdateGitHubRepo())

	t.Setenv("UPDATE_GITHUB_REPO", "https://github.com/706412584/sub2api/")
	require.Equal(t, "706412584/sub2api", resolveUpdateGitHubRepo())

	t.Setenv("UPDATE_GITHUB_REPO", "not-a-repo")
	require.Equal(t, defaultUpdateGitHubRepo, resolveUpdateGitHubRepo())
}

func TestUpdateServiceUsesConfiguredGitHubRepo(t *testing.T) {
	t.Setenv("UPDATE_GITHUB_REPO", "example-owner/example-repo")
	client := &updateServiceGitHubClientStub{
		release: &GitHubRelease{TagName: "v0.1.200", Name: "v0.1.200"},
	}
	svc := NewUpdateService(&updateServiceCacheStub{}, client, "0.1.100", "release")

	info, err := svc.CheckUpdate(context.Background(), true)
	require.NoError(t, err)
	require.Equal(t, "0.1.200", info.LatestVersion)
	require.True(t, info.HasUpdate)
	require.Equal(t, "example-owner/example-repo", client.lastRepo)
}

func TestUpdateServicePerformUpdateNoUpdateReturnsSentinel(t *testing.T) {
	svc := NewUpdateService(
		&updateServiceCacheStub{},
		&updateServiceGitHubClientStub{
			release: &GitHubRelease{
				TagName: "v0.1.132",
				Name:    "v0.1.132",
			},
		},
		"0.1.132",
		"release",
	)

	err := svc.PerformUpdate(context.Background())

	require.Error(t, err)
	require.True(t, errors.Is(err, ErrNoUpdateAvailable))
	require.ErrorIs(t, err, ErrNoUpdateAvailable)
}

func newRollbackTestService(current string, releases []*GitHubRelease) *UpdateService {
	return NewUpdateService(
		&updateServiceCacheStub{},
		&updateServiceGitHubClientStub{recentReleases: releases},
		current,
		"release",
	)
}

func TestUpdateServiceListRollbackVersionsFiltersAndCaps(t *testing.T) {
	releases := []*GitHubRelease{
		{TagName: "v0.1.148", PublishedAt: "2026-07-09T00:00:00Z"},                       // newer than current: excluded
		{TagName: "v0.1.147", PublishedAt: "2026-07-08T00:00:00Z"},                       // current: excluded
		{TagName: "v0.1.146-rc1", PublishedAt: "2026-07-07T12:00:00Z", Prerelease: true}, // prerelease: excluded
		{TagName: "v0.1.146", PublishedAt: "2026-07-07T00:00:00Z"},
		{TagName: "v0.1.145", PublishedAt: "2026-07-06T00:00:00Z", Draft: true}, // draft: excluded
		{TagName: "v0.1.144", PublishedAt: "2026-07-05T00:00:00Z"},
		{TagName: "v0.1.144", PublishedAt: "2026-07-05T00:00:00Z"}, // duplicate: excluded
		{TagName: "v0.1.143", PublishedAt: "2026-07-04T00:00:00Z"},
		{TagName: "v0.1.142", PublishedAt: "2026-07-03T00:00:00Z"}, // beyond cap of 3: excluded
	}
	svc := newRollbackTestService("0.1.147", releases)

	versions, err := svc.ListRollbackVersions(context.Background())

	require.NoError(t, err)
	require.Len(t, versions, 3)
	require.Equal(t, "0.1.146", versions[0].Version)
	require.Equal(t, "0.1.144", versions[1].Version)
	require.Equal(t, "0.1.143", versions[2].Version)
}

func TestUpdateServiceListRollbackVersionsSortsUnorderedInput(t *testing.T) {
	releases := []*GitHubRelease{
		{TagName: "v0.1.144"},
		{TagName: "v0.1.146"},
		{TagName: "v0.1.145"},
	}
	svc := newRollbackTestService("0.1.147", releases)

	versions, err := svc.ListRollbackVersions(context.Background())

	require.NoError(t, err)
	require.Len(t, versions, 3)
	require.Equal(t, "0.1.146", versions[0].Version)
	require.Equal(t, "0.1.145", versions[1].Version)
	require.Equal(t, "0.1.144", versions[2].Version)
}

func TestUpdateServiceListRollbackVersionsEmptyWhenNoneOlder(t *testing.T) {
	releases := []*GitHubRelease{
		{TagName: "v0.1.147"},
		{TagName: "v0.1.148"},
	}
	svc := newRollbackTestService("0.1.147", releases)

	versions, err := svc.ListRollbackVersions(context.Background())

	require.NoError(t, err)
	require.Empty(t, versions)
}

func TestUpdateServiceListRollbackVersionsPropagatesFetchError(t *testing.T) {
	svc := NewUpdateService(
		&updateServiceCacheStub{},
		&updateServiceGitHubClientStub{recentErr: errors.New("github unavailable")},
		"0.1.147",
		"release",
	)

	_, err := svc.ListRollbackVersions(context.Background())

	require.Error(t, err)
	require.Contains(t, err.Error(), "github unavailable")
}

func TestUpdateServiceRollbackToVersionRejectsDisallowedTargets(t *testing.T) {
	releases := []*GitHubRelease{
		{TagName: "v0.1.148"},
		{TagName: "v0.1.147"},
		{TagName: "v0.1.146"},
		{TagName: "v0.1.145"},
		{TagName: "v0.1.144"},
		{TagName: "v0.1.143"},
		{TagName: "v0.1.142"},
	}
	svc := newRollbackTestService("0.1.147", releases)

	for _, target := range []string{
		"",         // empty
		"0.1.147",  // current version
		"v0.1.147", // current version with prefix
		"0.1.148",  // newer than current
		"0.1.142",  // older than the 3 most recent
		"9.9.9",    // nonexistent
	} {
		err := svc.RollbackToVersion(context.Background(), target)
		require.ErrorIs(t, err, ErrRollbackVersionNotAllowed, "target %q should be rejected", target)
	}
}

func TestUpdateServiceRollbackToVersionAcceptsVPrefix(t *testing.T) {
	// No platform asset in the release: the target passes the allowlist check
	// and fails later at asset lookup, proving the version itself was accepted.
	releases := []*GitHubRelease{
		{TagName: "v0.1.147"},
		{TagName: "v0.1.146"},
	}
	svc := newRollbackTestService("0.1.147", releases)

	err := svc.RollbackToVersion(context.Background(), "v0.1.146")

	require.Error(t, err)
	require.NotErrorIs(t, err, ErrRollbackVersionNotAllowed)
	require.Contains(t, err.Error(), "no compatible release found")
}

func TestExtractBinaryFromZipFindsExe(t *testing.T) {
	dir := t.TempDir()
	zipPath := filepath.Join(dir, "sub2api_0.1.166_windows_amd64.zip")
	dest := filepath.Join(dir, "sub2api")

	zf, err := os.Create(zipPath)
	require.NoError(t, err)
	zw := zip.NewWriter(zf)
	w, err := zw.Create("sub2api.exe")
	require.NoError(t, err)
	_, err = w.Write([]byte("MZ-fake-binary"))
	require.NoError(t, err)
	// also add junk file
	_, err = zw.Create("README.md")
	require.NoError(t, err)
	require.NoError(t, zw.Close())
	require.NoError(t, zf.Close())

	err = extractBinaryFromZip(zipPath, dest)
	require.NoError(t, err)
	data, err := os.ReadFile(dest)
	require.NoError(t, err)
	require.Equal(t, "MZ-fake-binary", string(data))
}

func TestIsPlatformFullArchive(t *testing.T) {
	require.True(t, isPlatformFullArchive("sub2api_0.1.167_windows_amd64.zip", "windows_amd64"))
	require.True(t, isPlatformFullArchive("sub2api_0.1.167_linux_amd64.tar.gz", "linux_amd64"))
	require.False(t, isPlatformFullArchive("sub2api_0.1.165_to_0.1.167_windows_amd64.hdiff", "windows_amd64"))
	require.False(t, isPlatformFullArchive("sub2api_0.1.165_to_0.1.167_windows_amd64.patch.json", "windows_amd64"))
	require.False(t, isPlatformFullArchive("hpatchz_windows_amd64.exe", "windows_amd64"))
	require.False(t, isPlatformFullArchive("windows-patch-checksums.txt", "windows_amd64"))
	require.False(t, isPlatformFullArchive("checksums.txt", "windows_amd64"))
}

func TestWindowsPatchMetaMatches(t *testing.T) {
	meta := windowsPatchMeta{
		From: "0.1.165", To: "0.1.167", OS: runtime.GOOS, Arch: runtime.GOARCH,
		BaseSHA256: "aaa", ResultSHA256: "bbb",
	}
	require.True(t, windowsPatchMetaMatches(meta, "0.1.165", "0.1.167"))
	require.False(t, windowsPatchMetaMatches(meta, "0.1.166", "0.1.167"))
	require.False(t, windowsPatchMetaMatches(meta, "0.1.165", "0.1.168"))
	meta.OS = "not-" + runtime.GOOS
	require.False(t, windowsPatchMetaMatches(meta, "0.1.165", "0.1.167"))
}

func TestFindDeltaPatchAssets(t *testing.T) {
	assets := []Asset{
		{Name: "sub2api_0.1.167_windows_amd64.zip", DownloadURL: "https://github.com/x/y/full.zip", Size: 34_000_000},
		{Name: "sub2api_0.1.165_to_0.1.167_windows_amd64.hdiff", DownloadURL: "https://github.com/x/y/p.hdiff", Size: 6_000_000},
		{Name: "sub2api_0.1.165_to_0.1.167_windows_amd64.patch.json", DownloadURL: "https://github.com/x/y/p.json", Size: 400},
		{Name: "hpatchz_windows_amd64.exe", DownloadURL: "https://github.com/x/y/hpatchz.exe", Size: 500_000},
		{Name: "checksums.txt", DownloadURL: "https://github.com/x/y/checksums.txt", Size: 500},
	}
	meta, patch, hpatch, full := findDeltaPatchAssets(assets, "0.1.165", "0.1.167", "windows_amd64")
	require.NotNil(t, meta)
	require.NotNil(t, patch)
	require.NotNil(t, hpatch)
	require.NotNil(t, full)
	require.Equal(t, "sub2api_0.1.167_windows_amd64.zip", full.Name)

	meta, patch, hpatch, full = findDeltaPatchAssets(assets, "0.1.160", "0.1.167", "windows_amd64")
	require.Nil(t, meta)
	require.Nil(t, patch)
	require.NotNil(t, hpatch)
	require.NotNil(t, full)

	// Linux platform token: patch assets must be named linux_amd64 (no .exe hpatchz).
	linuxAssets := []Asset{
		{Name: "sub2api_0.1.167_linux_amd64.tar.gz", DownloadURL: "https://github.com/x/y/linux-full.tar.gz", Size: 34_000_000},
		{Name: "sub2api_0.1.165_to_0.1.167_linux_amd64.hdiff", DownloadURL: "https://github.com/x/y/linux-p.hdiff", Size: 3_000_000},
		{Name: "sub2api_0.1.165_to_0.1.167_linux_amd64.patch.json", DownloadURL: "https://github.com/x/y/linux-p.json", Size: 400},
		{Name: "hpatchz_linux_amd64", DownloadURL: "https://github.com/x/y/hpatchz-linux", Size: 900_000},
		{Name: "checksums.txt", DownloadURL: "https://github.com/x/y/checksums.txt", Size: 500},
	}
	meta, patch, hpatch, full = findDeltaPatchAssets(linuxAssets, "0.1.165", "0.1.167", "linux_amd64")
	require.NotNil(t, meta)
	require.NotNil(t, patch)
	require.NotNil(t, hpatch)
	require.NotNil(t, full)
	require.Equal(t, "sub2api_0.1.167_linux_amd64.tar.gz", full.Name)
	require.Equal(t, "hpatchz_linux_amd64", hpatch.Name)
}

// TestCompareVersionsForkSuffix 钉死 fork 版本线的比较语义。
// 线上事故：v0.1.190-fork.2 发布后，运行 v0.1.189 的部署检测不到更新——
// GoReleaser prerelease:auto 把带 semver 后缀的 tag 标成 prerelease，
// /releases/latest 排除它；且旧 compareVersions 丢弃后缀，
// fork.1 → fork.2 的线内升级也判不出。
func TestCompareVersionsForkSuffix(t *testing.T) {
	cases := []struct {
		current, latest string
		want            int
		desc            string
	}{
		// 服务器实测场景：v0.1.189 vs v0.1.190-fork.2 → 必须检出更新
		{"0.1.189", "0.1.190-fork.2", -1, "189 应升级到 190-fork.2"},
		{"v0.1.189", "v0.1.190-fork.2", -1, "带 v 前缀同样检出"},
		// fork 线内升级
		{"0.1.190-fork.1", "0.1.190-fork.2", -1, "fork.1 应升级到 fork.2"},
		{"0.1.190-fork.2", "0.1.190-fork.1", 1, "fork.2 高于 fork.1"},
		{"0.1.190-fork.2", "0.1.190-fork.2", 0, "相同版本"},
		// 同号：无后缀（上游正式版）> fork 后缀
		{"0.1.190-fork.2", "0.1.190", -1, "fork.2 低于上游同号正式版"},
		{"0.1.190", "0.1.190-fork.2", 1, "上游正式版高于 fork.2"},
		// 常规比较不受影响
		{"0.1.190-fork.2", "0.2.0", -1, "fork.2 低于上游 0.2.0"},
		{"0.1.188", "0.1.189", -1, "普通版本升级"},
		{"0.1.190-fork.2", "0.1.191", -1, "fork 低于更新的上游版本"},
	}
	for _, tc := range cases {
		got := compareVersions(tc.current, tc.latest)
		require.Equal(t, tc.want, got, "compare(%q, %q): %s", tc.current, tc.latest, tc.desc)
	}
}

type downloadableGitHubClientStub struct {
	updateServiceGitHubClientStub
	archiveBytes []byte
	archiveName  string
}

func (s *downloadableGitHubClientStub) DownloadFile(_ context.Context, _, dest string, _ int64) error {
	return os.WriteFile(dest, s.archiveBytes, 0o600)
}

func (s *downloadableGitHubClientStub) FetchChecksumFile(context.Context, string) ([]byte, error) {
	sum := sha256.Sum256(s.archiveBytes)
	return []byte(fmt.Sprintf("%s  %s\n", hex.EncodeToString(sum[:]), s.archiveName)), nil
}

func buildTarGzWithBinary(t *testing.T, name string, payload []byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	gzw := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gzw)
	require.NoError(t, tw.WriteHeader(&tar.Header{
		Name:     name,
		Mode:     0o755,
		Size:     int64(len(payload)),
		Typeflag: tar.TypeReg,
	}))
	_, err := tw.Write(payload)
	require.NoError(t, err)
	require.NoError(t, tw.Close())
	require.NoError(t, gzw.Close())
	return buf.Bytes()
}

func buildZipWithBinary(t *testing.T, name string, payload []byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	w, err := zw.Create(name)
	require.NoError(t, err)
	_, err = w.Write(payload)
	require.NoError(t, err)
	require.NoError(t, zw.Close())
	return buf.Bytes()
}

func TestUpdateServiceExtractBinarySupportsTarGzAndZip(t *testing.T) {
	svc := NewUpdateService(&updateServiceCacheStub{}, &updateServiceGitHubClientStub{}, "0.1.0", "release")
	dir := t.TempDir()

	t.Run("tar.gz extraction", func(t *testing.T) {
		archivePath := filepath.Join(dir, "sub2api_linux_amd64.tar.gz")
		require.NoError(t, os.WriteFile(archivePath, buildTarGzWithBinary(t, "sub2api", []byte("tar-binary")), 0o600))
		dest := filepath.Join(dir, "out-tar")
		require.NoError(t, svc.extractBinary(archivePath, dest))
		got, err := os.ReadFile(dest)
		require.NoError(t, err)
		require.Equal(t, []byte("tar-binary"), got)
	})

	t.Run("windows zip extraction", func(t *testing.T) {
		archivePath := filepath.Join(dir, "sub2api_windows_amd64.zip")
		require.NoError(t, os.WriteFile(archivePath, buildZipWithBinary(t, "sub2api.exe", []byte("zip-binary")), 0o600))
		dest := filepath.Join(dir, "out-zip.exe")
		require.NoError(t, svc.extractBinary(archivePath, dest))
		got, err := os.ReadFile(dest)
		require.NoError(t, err)
		require.Equal(t, []byte("zip-binary"), got)
	})

	t.Run("zip path traversal rejected", func(t *testing.T) {
		archivePath := filepath.Join(dir, "evil.zip")
		require.NoError(t, os.WriteFile(archivePath, buildZipWithBinary(t, "../sub2api", []byte("evil")), 0o600))
		dest := filepath.Join(dir, "out-evil")
		require.ErrorContains(t, svc.extractBinary(archivePath, dest), "path traversal")
	})
}

func TestUpdateServicePerformUpdateRejectsUnverifiedBinaryAndPreservesCurrent(t *testing.T) {
	dir := t.TempDir()
	exePath := filepath.Join(dir, "sub2api")
	originalBytes := []byte("original-valid-binary")
	require.NoError(t, os.WriteFile(exePath, originalBytes, 0o755))

	archiveName := fmt.Sprintf("sub2api_0.2.0_%s_%s.tar.gz", runtime.GOOS, runtime.GOARCH)
	badPayload := []byte("corrupted-or-wrong-arch-payload-that-is-not-a-valid-executable-at-all")
	archiveBytes := buildTarGzWithBinary(t, "sub2api", badPayload)

	gh := &downloadableGitHubClientStub{
		archiveBytes: archiveBytes,
		archiveName:  archiveName,
		updateServiceGitHubClientStub: updateServiceGitHubClientStub{
			release: &GitHubRelease{
				TagName: "v0.2.0",
				Assets: []GitHubAsset{
					{Name: archiveName, BrowserDownloadURL: "https://github.com/Wei-Shaw/sub2api/releases/download/v0.2.0/" + archiveName},
					{Name: "checksums.txt", BrowserDownloadURL: "https://github.com/Wei-Shaw/sub2api/releases/download/v0.2.0/checksums.txt"},
				},
			},
		},
	}

	svc := NewUpdateService(&updateServiceCacheStub{}, gh, "0.1.0", "release")
	svc.executablePathFn = func() (string, error) { return exePath, nil }
	// Use real production verifier: badPayload is neither ELF/Mach-O/PE nor runnable.
	err := svc.PerformUpdate(context.Background())
	require.ErrorContains(t, err, "binary verification failed")

	// Original binary must remain completely untouched and no stale backup created.
	afterBytes, readErr := os.ReadFile(exePath)
	require.NoError(t, readErr)
	require.Equal(t, originalBytes, afterBytes)
	_, backupErr := os.Stat(exePath + ".backup")
	require.True(t, os.IsNotExist(backupErr))
}

func TestUpdateServicePerformUpdateAndImmediateRollbackUsesCanonicalExePath(t *testing.T) {
	selfExe, err := os.Executable()
	require.NoError(t, err)
	validExeBytes, err := os.ReadFile(selfExe)
	require.NoError(t, err)

	dir := t.TempDir()
	exePath := filepath.Join(dir, "sub2api")
	require.NoError(t, os.WriteFile(exePath, validExeBytes, 0o755))

	archiveName := fmt.Sprintf("sub2api_0.2.0_%s_%s.zip", runtime.GOOS, runtime.GOARCH)
	archiveBytes := buildZipWithBinary(t, "sub2api", validExeBytes)

	gh := &downloadableGitHubClientStub{
		archiveBytes: archiveBytes,
		archiveName:  archiveName,
		updateServiceGitHubClientStub: updateServiceGitHubClientStub{
			release: &GitHubRelease{
				TagName: "v0.2.0",
				Assets: []GitHubAsset{
					{Name: archiveName, BrowserDownloadURL: "https://github.com/Wei-Shaw/sub2api/releases/download/v0.2.0/" + archiveName},
					{Name: "checksums.txt", BrowserDownloadURL: "https://github.com/Wei-Shaw/sub2api/releases/download/v0.2.0/checksums.txt"},
				},
			},
		},
	}

	svc := NewUpdateService(&updateServiceCacheStub{}, gh, "0.1.0", "release")
	svc.executablePathFn = func() (string, error) { return exePath, nil }
	svc.verifyBinaryFn = func(_ context.Context, path string) error {
		// Verify real platform header check passes on extracted binary.
		info, statErr := os.Stat(path)
		if statErr != nil || info.Size() != int64(len(validExeBytes)) {
			return fmt.Errorf("unexpected extracted binary")
		}
		return nil
	}

	require.NoError(t, svc.PerformUpdate(context.Background()))
	_, err = os.Stat(exePath + ".backup")
	require.NoError(t, err, "backup binary must exist right after update")

	// Immediate rollback before process restart must find exePath.backup cleanly.
	require.NoError(t, svc.Rollback())
	_, err = os.Stat(exePath)
	require.NoError(t, err)
	_, err = os.Stat(exePath + ".backup")
	require.True(t, os.IsNotExist(err))

}
