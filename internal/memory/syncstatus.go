package memory

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// syncWarnAfter is how long syncing must keep failing before session start
// warns about it, so a flaky connection doesn't raise false alarms.
const syncWarnAfter = time.Hour

type syncStatus struct {
	FailingSince time.Time `json:"failingSince"`
	Error        string    `json:"error"`
}

func (a *App) syncStatusPath() string { return syncStatusFile(a.Store.Root) }

func syncStatusFile(root string) string { return filepath.Join(root, ".gitmind", "sync-status") }

// ReadSyncStatus reports since when, and why, syncing has been failing in the
// notes folder at root; ok is false when it isn't.
func ReadSyncStatus(root string) (since time.Time, reason string, ok bool) {
	data, err := os.ReadFile(syncStatusFile(root))
	if err != nil {
		return
	}
	var st syncStatus
	if json.Unmarshal(data, &st) != nil || st.FailingSince.IsZero() {
		return
	}
	return st.FailingSince, st.Error, true
}

// recordSync remembers whether the last sync worked, because a sync that
// fails in the background (an expired login, say) is otherwise invisible.
// Notes without a remote have nothing to sync, so they record nothing.
func (a *App) recordSync(remote bool, err error) {
	path := a.syncStatusPath()
	if !remote && err == nil {
		return
	}
	if err == nil {
		os.Remove(path)
		return
	}
	st := syncStatus{FailingSince: time.Now()}
	if data, rerr := os.ReadFile(path); rerr == nil {
		var old syncStatus
		if json.Unmarshal(data, &old) == nil && !old.FailingSince.IsZero() {
			st.FailingSince = old.FailingSince
		}
	}
	msg := strings.TrimSpace(err.Error())
	if i := strings.LastIndex(msg, "\n"); i >= 0 {
		msg = strings.TrimSpace(msg[i+1:])
	}
	st.Error = msg[:min(len(msg), 200)]
	if data, merr := json.Marshal(st); merr == nil {
		os.MkdirAll(filepath.Dir(path), 0o755)
		os.WriteFile(path, data, 0o644)
	}
}

// SyncWarning says so when syncing has been failing for a while, else "".
func (a *App) SyncWarning() string {
	data, err := os.ReadFile(a.syncStatusPath())
	if err != nil {
		return ""
	}
	var st syncStatus
	if json.Unmarshal(data, &st) != nil || st.FailingSince.IsZero() || time.Since(st.FailingSince) < syncWarnAfter {
		return ""
	}
	return fmt.Sprintf("⚠ Syncing has been failing since %s (%s). Notes are safe on this machine but not shared with your other machines. "+
		"Tell the user, and run `gitmind doctor --json` to see what is wrong and the fix for it.\n\n",
		st.FailingSince.Format(time.DateOnly), st.Error)
}
