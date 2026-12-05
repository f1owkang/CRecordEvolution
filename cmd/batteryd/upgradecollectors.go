package main

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// runUpgradeCollectors 是安装器的只读探测入口。空输出表示没有旧采集器；
// 读不到必要信息则以非零状态退出，安装器会中止迁移。
func runUpgradeCollectors(args []string) error {
	if len(args) != 1 || !filepath.IsAbs(args[0]) {
		return errors.New("用法: batteryd upgrade-collectors <旧模块绝对路径>")
	}
	identities, err := upgradeCollectorIdentities(procRoot, filepath.Join(args[0], "bin", "batteryd"))
	if err != nil {
		return err
	}
	for _, identity := range identities {
		if _, err := fmt.Fprintln(os.Stdout, identity); err != nil {
			return err
		}
	}
	return nil
}

func upgradeCollectorIdentities(root, exe string) ([]string, error) {
	for _, path := range []string{"self/stat", "1/comm"} {
		if _, err := os.ReadFile(filepath.Join(root, path)); err != nil {
			return nil, fmt.Errorf("无法读取进程列表：%w", err)
		}
	}
	entries, err := os.ReadDir(root)
	if err != nil {
		return nil, err
	}
	canonical, err := filepath.EvalSymlinks(exe)
	if err != nil {
		canonical = exe
	}
	var identities []string
	for _, entry := range entries {
		pid, err := strconv.ParseUint(entry.Name(), 10, 32)
		if err != nil || pid == 0 || !entry.IsDir() {
			continue
		}
		dir := filepath.Join(root, entry.Name())
		target, err := readProcExeLink(filepath.Join(dir, "exe"))
		if err != nil {
			if err := checkUnknownCollector(dir); err != nil {
				return nil, err
			}
			continue
		}
		target = filepath.Clean(strings.TrimSuffix(target, " (deleted)"))
		if target != exe && target != canonical {
			continue
		}
		start, err := upgradeCollectorStart(dir)
		if err != nil {
			return nil, err
		}
		if start == "" {
			continue
		}
		cmdline, cmdErr := os.ReadFile(filepath.Join(dir, "cmdline"))
		end, err := upgradeCollectorStart(dir)
		if err != nil {
			return nil, err
		}
		if end == "" {
			continue
		}
		if start != end || cmdErr != nil || bytes.IndexByte(cmdline, 0) < 1 {
			return nil, fmt.Errorf("无法确认旧进程参数或启动时间：PID %d", pid)
		}
		_, args, _ := bytes.Cut(cmdline, []byte{0})
		command, _, _ := bytes.Cut(args, []byte{0})
		if len(args) == 0 || string(command) == "daemon" {
			identities = append(identities, fmt.Sprintf("%d:%s", pid, start))
		}
	}
	return identities, nil
}

// 读取 exe 失败可能是内核线程、进程退出或权限受限。活着的 batteryd
// 无法确认身份时必须中止。其它可辨识的 comm 与旧安装器采用同样的降级规则。
func checkUnknownCollector(dir string) error {
	comm, err := os.ReadFile(filepath.Join(dir, "comm"))
	if err == nil && strings.TrimSpace(string(comm)) != "batteryd" {
		return nil
	}
	start, err := upgradeCollectorStart(dir)
	if err != nil {
		return err
	}
	if start != "" {
		return fmt.Errorf("无法确认进程可执行文件：PID %s", filepath.Base(dir))
	}
	return nil
}

func upgradeCollectorStart(dir string) (string, error) {
	data, err := os.ReadFile(filepath.Join(dir, "stat"))
	if err != nil {
		if _, dirErr := os.Stat(dir); errors.Is(dirErr, fs.ErrNotExist) {
			return "", nil
		}
		return "", err
	}
	// comm 可含空格和括号。跳过最后一个右括号后，starttime 是第 20 项。
	end := bytes.LastIndex(data, []byte(") "))
	if end >= 0 {
		fields := bytes.Fields(data[end+2:])
		if len(fields) != 0 && (bytes.Equal(fields[0], []byte("Z")) || bytes.EqualFold(fields[0], []byte("X"))) {
			return "", nil
		}
		if len(fields) >= 20 {
			start := string(fields[19])
			if _, err := strconv.ParseUint(start, 10, 64); err == nil {
				return start, nil
			}
		}
	}
	return "", fmt.Errorf("无法读取进程启动时间：PID %s", filepath.Base(dir))
}
