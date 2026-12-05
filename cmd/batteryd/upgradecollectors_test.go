package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// 由安装器模拟脚本用独立进程调用。仅替换 /proc 根和 exe 链接读取，
// 令无创建符号链接权限的 Windows 也能验证真实扫描逻辑。
func TestInstallerCollectorSubprocess(t *testing.T) {
	if os.Getenv("CRE_INSTALLER_SCANNER") != "1" {
		return
	}
	args := os.Args[len(os.Args)-2:]
	procRoot = args[0]
	old := args[1]
	readProcExeLink = func(path string) (string, error) {
		b, err := os.ReadFile(path)
		if err != nil {
			return "", err
		}
		target := strings.TrimSuffix(string(b), "\n")
		name, suffix := strings.CutSuffix(target, " (deleted)")
		if name == os.Getenv("CRE_INSTALLER_OLD_EXE") {
			target = filepath.Join(old, "bin", "batteryd")
			if suffix {
				target += " (deleted)"
			}
		}
		return target, nil
	}
	if err := runUpgradeCollectors([]string{old}); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	os.Exit(0)
}

func TestUpgradeCollectorStart(t *testing.T) {
	dir := t.TempDir()
	for _, tc := range []struct {
		stat string
		want string
		fail bool
	}{
		{"421 (name with ) spaces) S" + strings.Repeat(" 0", 18) + " 100 0\n", "100", false},
		{"421 (batteryd) Z\n", "", false},
		{"421 (batteryd) S malformed\n", "", true},
	} {
		if err := os.WriteFile(filepath.Join(dir, "stat"), []byte(tc.stat), 0o600); err != nil {
			t.Fatal(err)
		}
		got, err := upgradeCollectorStart(dir)
		if got != tc.want || (err != nil) != tc.fail {
			t.Fatalf("stat %q: start=%q err=%v", tc.stat, got, err)
		}
	}
	if got, err := upgradeCollectorStart(filepath.Join(dir, "gone")); got != "" || err != nil {
		t.Fatalf("已退出的进程仍被视为存活：start=%q err=%v", got, err)
	}
}
