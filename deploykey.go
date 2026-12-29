package main

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/dunkbing/gitmind/internal/github"
	"github.com/dunkbing/gitmind/internal/gitsync"
)

// adoptDeployKey switches the notes repository from the GitHub login token to
// an SSH key made for this computer and registered as a deploy key on the
// notes repository. The token can expire (it did, after 8 hours, on one
// computer), and then sync stops until someone logs in again; a deploy key
// doesn't expire, and reaches only this one repository. It needs the token
// only now, once. Any failure leaves the repository on the token.
func adoptDeployKey(ctx context.Context, gh *github.Client, repo github.Repo, dir string) error {
	if _, err := exec.LookPath("ssh-keygen"); err != nil {
		return fmt.Errorf("ssh-keygen isn't installed")
	}
	cfg, err := os.UserConfigDir()
	if err != nil {
		return err
	}
	key := filepath.Join(cfg, "gitmind", "deploy-"+strings.ReplaceAll(repo.FullName, "/", "-"))
	host, _ := os.Hostname()
	if _, err := os.Stat(key); err != nil {
		if err := os.MkdirAll(filepath.Dir(key), 0o700); err != nil {
			return err
		}
		if out, err := exec.CommandContext(ctx, "ssh-keygen", "-q", "-t", "ed25519", "-N", "", "-C", "gitmind on "+host, "-f", key).CombinedOutput(); err != nil {
			return fmt.Errorf("ssh-keygen: %v: %s", err, strings.TrimSpace(string(out)))
		}
	}
	pub, err := os.ReadFile(key + ".pub")
	if err != nil {
		return err
	}
	same := func(a, b string) bool {
		fa, fb := strings.Fields(a), strings.Fields(b)
		return len(fa) >= 2 && len(fb) >= 2 && fa[0] == fb[0] && fa[1] == fb[1]
	}
	existing, err := gh.DeployKeys(ctx, repo.FullName)
	if err != nil {
		return err
	}
	have := false
	for _, k := range existing {
		have = have || same(k.Key, string(pub))
	}
	if !have {
		if err := gh.AddDeployKey(ctx, repo.FullName, "gitmind on "+host, string(pub)); err != nil {
			return err
		}
	}

	ssh := "ssh -i '" + strings.ReplaceAll(key, "'", `'\''`) + "' -o IdentitiesOnly=yes -o StrictHostKeyChecking=accept-new" +
		" -o BatchMode=yes -o ConnectTimeout=15 -o ServerAliveInterval=15 -o ServerAliveCountMax=3"
	url := "git@github.com:" + repo.FullName + ".git"
	// Prove the key works before leaving the token behind.
	vctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(vctx, "git", "ls-remote", "--heads", url)
	cmd.Env = append(os.Environ(), "GIT_SSH_COMMAND="+ssh)
	cmd.WaitDelay = 3 * time.Second
	var lastErr error
	for i := 0; i < 3; i++ { // a new deploy key can take a moment to work
		if out, err := cmd.CombinedOutput(); err == nil {
			lastErr = nil
			break
		} else {
			lastErr = fmt.Errorf("the new key doesn't work yet: %s", lastLine(string(out)))
		}
		time.Sleep(2 * time.Second)
		cmd = exec.CommandContext(vctx, "git", "ls-remote", "--heads", url)
		cmd.Env = append(os.Environ(), "GIT_SSH_COMMAND="+ssh)
		cmd.WaitDelay = 3 * time.Second
	}
	if lastErr != nil {
		return lastErr
	}
	if err := (&gitsync.Repo{Dir: dir}).SetRemote(ctx, url); err != nil {
		return err
	}
	return gitsync.Configure(ctx, dir, "core.sshCommand="+ssh)
}
