package backend

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"
)

func TestIDStorePersistsAdditionalInstances(t *testing.T) {
	dir := t.TempDir()
	logger := NewLogger(LogConfig{Level: "error", FileLevel: "error", DataDir: dir})
	t.Cleanup(func() { _ = logger.Close() })

	store1, err := NewIDStore(dir, logger)
	if err != nil {
		t.Fatalf("create store1: %v", err)
	}
	virtualID := store1.GetOrCreateVirtualID("series-a", "srv-0")
	store1.AssociateAdditionalInstance(virtualID, "series-b", "srv-1")
	_ = store1.Close()

	store2, err := NewIDStore(dir, logger)
	if err != nil {
		t.Fatalf("create store2: %v", err)
	}
	t.Cleanup(func() { _ = store2.Close() })

	resolved := store2.ResolveVirtualID(virtualID)
	if resolved == nil || len(resolved.OtherInstances) != 1 {
		t.Fatalf("resolved = %#v, want one additional instance", resolved)
	}
	if resolved.OtherInstances[0].OriginalID != "series-b" || resolved.OtherInstances[0].ServerID != "srv-1" {
		t.Fatalf("additional instance = %#v", resolved.OtherInstances[0])
	}

	if _, err := filepath.Abs(filepath.Join(dir, "embygate.db")); err != nil {
		t.Fatalf("db path err: %v", err)
	}
}

func TestIDStoreUpdatesAdditionalInstancesOnDelete(t *testing.T) {
	dir := t.TempDir()
	logger := NewLogger(LogConfig{Level: "error", FileLevel: "error", DataDir: dir})
	t.Cleanup(func() { _ = logger.Close() })

	store, err := NewIDStore(dir, logger)
	if err != nil {
		t.Fatalf("create store: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })

	virtualID := store.GetOrCreateVirtualID("series-a", "srv-0")
	store.AssociateAdditionalInstance(virtualID, "series-c", "srv-2")

	resolved := store.ResolveVirtualID(virtualID)
	if resolved.OtherInstances[0].ServerID != "srv-2" {
		t.Fatalf("other instance server ID = %s, want srv-2", resolved.OtherInstances[0].ServerID)
	}

	store.RemoveByServerID("srv-2")
	resolved = store.ResolveVirtualID(virtualID)
	if len(resolved.OtherInstances) != 0 {
		t.Fatalf("other instances = %#v, want empty", resolved.OtherInstances)
	}
}

// TestDatabaseFileUsesPrivateMode keeps the state database owner-only: it holds user
// password hashes and per-user watch history, and sqlite creates it with the umask.
func TestDatabaseFileUsesPrivateMode(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX file mode assertion is not reliable on Windows")
	}
	dir := t.TempDir()
	store, err := NewIDStore(dir, nil)
	if err != nil {
		t.Fatalf("NewIDStore: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })

	info, err := os.Stat(filepath.Join(dir, "embygate.db"))
	if err != nil {
		t.Fatalf("stat embygate.db: %v", err)
	}
	if got := info.Mode().Perm(); got != 0o600 {
		t.Fatalf("embygate.db mode = %#o, want 0600", got)
	}
}

func TestEvictExpiredStreamState_CleansActiveStreamServer(t *testing.T) {
	store, _ := NewIDStore("", nil)
	defer store.Close()

	store.SetActiveStream("vid-1", "srv-0")
	store.SetActiveStream("vid-2", "srv-1")

	// Manually expire one entry
	store.mu.Lock()
	store.activeStreamServer["vid-1"] = activeStreamEntry{
		ServerID:  "srv-0",
		CreatedAt: time.Now().Add(-5 * time.Hour),
	}
	store.mu.Unlock()

	store.evictExpiredStreamState()

	if _, ok := store.GetActiveStream("vid-1"); ok {
		t.Error("expired activeStream entry was not evicted")
	}
	if _, ok := store.GetActiveStream("vid-2"); !ok {
		t.Error("non-expired activeStream entry was incorrectly evicted")
	}
}

func TestIDStoreMigratesLegacyMappingsDB(t *testing.T) {
	dir := t.TempDir()
	oldDBPath := filepath.Join(dir, "mappings.db")
	db, err := openSQLite(oldDBPath)
	if err != nil {
		t.Fatalf("open legacy db: %v", err)
	}
	if err := db.exec(`
		CREATE TABLE id_mappings (
			virtual_id TEXT PRIMARY KEY,
			original_id TEXT NOT NULL,
			server_id TEXT NOT NULL
		);
		INSERT INTO id_mappings (virtual_id, original_id, server_id) VALUES ('v-legacy', 'orig-1', 'srv-1');
	`); err != nil {
		_ = closeSQLite(db)
		t.Fatalf("seed legacy db: %v", err)
	}
	if err := closeSQLite(db); err != nil {
		t.Fatalf("close legacy db: %v", err)
	}

	store, err := NewIDStore(dir, nil, "srv-1")
	if err != nil {
		t.Fatalf("NewIDStore after legacy db: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })

	resolved := store.ResolveVirtualID("v-legacy")
	if resolved == nil || resolved.OriginalID != "orig-1" || resolved.ServerID != "srv-1" {
		t.Fatalf("migrated mapping = %#v, want orig-1@srv-1", resolved)
	}
	if _, err := os.Stat(filepath.Join(dir, "embygate.db")); err != nil {
		t.Fatalf("embygate.db missing after migration: %v", err)
	}
	if _, err := os.Stat(oldDBPath); !os.IsNotExist(err) {
		t.Fatalf("legacy mappings.db still exists after migration: err=%v", err)
	}
}

func TestLoggerMigratesLegacyLogFiles(t *testing.T) {
	dir := t.TempDir()
	oldMain := filepath.Join(dir, "emby-in-one-next.log")
	oldRot := filepath.Join(dir, "emby-in-one-next.log.1")
	if err := os.WriteFile(oldMain, []byte("legacy line\n"), 0o644); err != nil {
		t.Fatalf("write legacy log: %v", err)
	}
	if err := os.WriteFile(oldRot, []byte("rotated line\n"), 0o644); err != nil {
		t.Fatalf("write legacy rotated log: %v", err)
	}

	logger := NewLogger(LogConfig{Level: "info", FileLevel: "info", DataDir: dir})
	logger.Infof("new line")
	if err := logger.Close(); err != nil {
		t.Fatalf("close logger: %v", err)
	}

	newMainBytes, err := os.ReadFile(filepath.Join(dir, "embygate.log"))
	if err != nil {
		t.Fatalf("read migrated embygate.log: %v", err)
	}
	if got := string(newMainBytes); got == "" || !containsAll(got, "legacy line", "new line") {
		t.Fatalf("embygate.log contents = %q", got)
	}
	if _, err := os.Stat(filepath.Join(dir, "embygate.log.1")); err != nil {
		t.Fatalf("embygate.log.1 missing after migration: %v", err)
	}
	if _, err := os.Stat(oldMain); !os.IsNotExist(err) {
		t.Fatalf("legacy log still exists: err=%v", err)
	}
}

func containsAll(haystack string, needles ...string) bool {
	for _, n := range needles {
		found := false
		for i := 0; i+len(n) <= len(haystack); i++ {
			if haystack[i:i+len(n)] == n {
				found = true
				break
			}
		}
		if !found {
			return false
		}
	}
	return true
}
