package main

import (
	"crypto/sha1"
	"encoding/hex"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// SMB 路径支持：
//   smb://user:pass@host/share/sub/path
//   \\host\share\sub\path
// 共享按需挂载到 DataDir/smb_mounts/<hash>，其余代码继续按本地路径访问。
// 未在 URL 里写账号时，从 mma_system.json 的 smb_user/smb_pass/smb_domain 或环境变量读取。

type smbSpec struct {
	host, share, rest  string
	user, pass, domain string
	port               string
}

var (
	smbMu      sync.Mutex
	smbMounts  = map[string]string{}
	smbFailAt  = map[string]time.Time{}
	smbFailErr = map[string]string{}
)

func isSMBPath(p string) bool {
	p = strings.TrimSpace(p)
	if strings.HasPrefix(p, `\\`) {
		return true
	}
	return strings.HasPrefix(strings.ToLower(p), "smb://")
}

func normalizeSMBPath(p string) string {
	p = strings.TrimSpace(p)
	if strings.HasPrefix(p, `\\`) {
		p = "smb://" + strings.ReplaceAll(strings.TrimLeft(p, `\`), `\`, "/")
	}
	p = strings.TrimRight(p, "/")
	return p
}

func sysCfgString(k string) string {
	sysCfgMu.Lock()
	defer sysCfgMu.Unlock()
	return strings.TrimSpace(str(sysCfg[k]))
}

func parseSMBPath(raw string) (*smbSpec, bool) {
	p := normalizeSMBPath(raw)
	if !strings.HasPrefix(strings.ToLower(p), "smb://") {
		return nil, false
	}
	u, err := url.Parse(p)
	if err != nil || u.Host == "" {
		return nil, false
	}
	s := &smbSpec{host: u.Hostname(), port: u.Port()}
	if u.User != nil {
		s.user = u.User.Username()
		if pw, ok := u.User.Password(); ok {
			s.pass = pw
		}
	}
	seg := strings.Split(strings.Trim(u.Path, "/"), "/")
	if len(seg) == 0 || seg[0] == "" {
		return nil, false
	}
	s.share = seg[0]
	if len(seg) > 1 {
		s.rest = strings.Join(seg[1:], "/")
	}
	if s.user == "" {
		s.user = firstNonEmpty(os.Getenv("MMA_SMB_USER"), sysCfgString("smb_user"))
	}
	if s.pass == "" {
		s.pass = firstNonEmpty(os.Getenv("MMA_SMB_PASS"), sysCfgString("smb_pass"))
	}
	s.domain = firstNonEmpty(os.Getenv("MMA_SMB_DOMAIN"), sysCfgString("smb_domain"))
	if s.user == "" {
		s.user = "guest"
	}
	return s, true
}

func smbMounted(dir string) bool {
	if out, err := exec.Command("mountpoint", "-q", dir).CombinedOutput(); err == nil {
		_ = out
		return true
	}
	// 兜底：/proc/mounts
	b, err := os.ReadFile("/proc/mounts")
	if err != nil {
		return false
	}
	for _, ln := range strings.Split(string(b), "\n") {
		f := strings.Fields(ln)
		if len(f) >= 2 && f[1] == dir {
			return true
		}
	}
	return false
}

func mountSMB(s *smbSpec) (string, error) {
	key := fmt.Sprintf("%s|%s|%s|%s|%s", s.host, s.port, s.share, s.user, s.domain)
	smbMu.Lock()
	if d, ok := smbMounts[key]; ok {
		smbMu.Unlock()
		if dirExists(d) {
			return d, nil
		}
		smbMu.Lock()
		delete(smbMounts, key)
	}
	if at, ok := smbFailAt[key]; ok && time.Since(at) < 20*time.Second {
		e := smbFailErr[key]
		smbMu.Unlock()
		return "", fmt.Errorf("%s", e)
	}
	smbMu.Unlock()

	sum := sha1.Sum([]byte(key))
	base := filepath.Join(DataDir, "smb_mounts", hex.EncodeToString(sum[:4]))
	shareDir := strings.ReplaceAll(strings.ReplaceAll(s.share, "/", "_"), "\\", "_")
	if shareDir == "" {
		shareDir = "share"
	}
	dir := filepath.Join(base, shareDir)
	if err := os.MkdirAll(dir, 0755); err != nil {
		return "", err
	}
	if smbMounted(dir) {
		smbMu.Lock()
		smbMounts[key] = dir
		smbMu.Unlock()
		return dir, nil
	}
	// 凭据写临时文件，避免出现在进程参数里
	cred, err := os.CreateTemp(base, ".cred-*")
	if err != nil {
		return "", err
	}
	credPath := cred.Name()
	fmt.Fprintf(cred, "username=%s\npassword=%s\n", s.user, s.pass)
	if s.domain != "" {
		fmt.Fprintf(cred, "domain=%s\n", s.domain)
	}
	cred.Close()
	_ = os.Chmod(credPath, 0600)
	defer os.Remove(credPath)

	share := "//" + s.host + "/" + s.share
	versList := []string{"3.0", "2.1", "1.0"}
	if s.user == "guest" && s.pass == "" {
		versList = []string{"3.0", "2.1", "1.0"}
	}
	var lastErr error
	for _, vers := range versList {
		opts := []string{
			"credentials=" + credPath,
			"vers=" + vers,
			"iocharset=utf8",
			"noperm",
			"uid=0",
			"gid=0",
			"file_mode=0644",
			"dir_mode=0755",
			"nounix",
			"noserverino",
		}
		if s.user == "guest" && s.pass == "" {
			opts = append(opts, "guest")
		}
		if s.port != "" {
			opts = append(opts, "port="+s.port)
		}
		cmd := exec.Command("mount", "-t", "cifs", share, dir, "-o", strings.Join(opts, ","))
		out, err := cmd.CombinedOutput()
		if err == nil && dirExists(dir) {
			smbMu.Lock()
			smbMounts[key] = dir
			delete(smbFailAt, key)
			smbMu.Unlock()
			return dir, nil
		}
		if err == nil {
			err = fmt.Errorf("mount failed")
		}
		lastErr = fmt.Errorf("%v: %s", err, strings.TrimSpace(string(out)))
	}
	smbMu.Lock()
	smbFailAt[key] = time.Now()
	smbFailErr[key] = lastErr.Error()
	smbMu.Unlock()
	return "", lastErr
}

func resolveSMBPath(raw string) string {
	s, ok := parseSMBPath(raw)
	if !ok {
		return ""
	}
	dir, err := mountSMB(s)
	if err != nil || dir == "" {
		return ""
	}
	if s.rest == "" {
		return dir
	}
	return filepath.Join(dir, filepath.FromSlash(s.rest))
}

func smbResolveError(raw string) string {
	s, ok := parseSMBPath(raw)
	if !ok {
		return "SMB 路径格式不正确"
	}
	_, err := mountSMB(s)
	if err != nil {
		return err.Error()
	}
	return ""
}
