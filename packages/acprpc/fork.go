package acprpc

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"

	"github.com/google/uuid"
	_ "modernc.org/sqlite"
)

func storeDir(dataDir string) string { return filepath.Join(dataDir, AppDataDir) }

func conversationDB(dataDir, id string) string {
	return filepath.Join(storeDir(dataDir), "conversations", id+".db")
}

func ConversationExists(dataDir, id string) bool {
	_, err := os.Stat(conversationDB(dataDir, id))
	return err == nil
}

func snapshotConversation(ctx context.Context, dataDir, parentID, forkID string) error {
	src := conversationDB(dataDir, parentID)
	if _, err := os.Stat(src); err != nil {
		return fmt.Errorf("parent conversation %s: %w", parentID, err)
	}
	dst := conversationDB(dataDir, forkID)
	if err := vacuumInto(ctx, src, dst); err != nil {
		removeConversation(dataDir, forkID)
		return err
	}
	if err := retarget(ctx, dst, parentID, forkID); err != nil {
		removeConversation(dataDir, forkID)
		return err
	}
	return nil
}

func vacuumInto(ctx context.Context, src, dst string) error {
	db, err := sql.Open("sqlite", (&url.URL{Scheme: "file", Path: src}).String()+"?mode=ro&_pragma=busy_timeout(10000)")
	if err != nil {
		return err
	}
	defer db.Close()
	if _, err := db.ExecContext(ctx, "VACUUM INTO ?", dst); err != nil {
		return fmt.Errorf("VACUUM INTO %s: %w", filepath.Base(dst), err)
	}
	return nil
}

func retarget(ctx context.Context, path, parentID, forkID string) error {
	db, err := sql.Open("sqlite", (&url.URL{Scheme: "file", Path: path}).String()+"?_pragma=busy_timeout(10000)")
	if err != nil {
		return err
	}
	defer db.Close()
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	rows, err := tx.QueryContext(ctx, "SELECT trajectory_id FROM trajectory_meta WHERE cascade_id = ?", parentID)
	if err != nil {
		return fmt.Errorf("read trajectory_meta: %w", err)
	}
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return err
		}
		ids = append(ids, id)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	if len(ids) == 0 {
		return fmt.Errorf("conversation %s has no trajectory_meta row for itself", parentID)
	}
	for _, id := range ids {
		if _, err := tx.ExecContext(ctx, "UPDATE trajectory_meta SET cascade_id = ?, trajectory_id = ? WHERE trajectory_id = ?", forkID, uuid.NewString(), id); err != nil {
			return fmt.Errorf("update trajectory_meta: %w", err)
		}
	}
	return tx.Commit()
}

func removeConversation(dataDir, id string) {
	db := conversationDB(dataDir, id)
	for _, p := range []string{db, db + "-wal", db + "-shm", db + "-journal"} {
		_ = os.Remove(p)
	}
	_ = os.RemoveAll(filepath.Join(storeDir(dataDir), "brain", id))
	_ = os.Remove(filepath.Join(storeDir(dataDir), "annotations", id+".pbtxt"))
}

func summaryFallbackMeta(meta json.RawMessage) (json.RawMessage, error) {
	fields := map[string]json.RawMessage{}
	if len(meta) > 0 {
		if err := json.Unmarshal(meta, &fields); err != nil {
			return nil, errors.New("meerkat meta is not a JSON object")
		}
	}
	fields["summaryFallback"] = json.RawMessage("true")
	return json.Marshal(fields)
}

func parentSummary(toolArgs map[string]json.RawMessage) string {
	var args struct {
		Summary string `json:"summary"`
	}
	_ = json.Unmarshal(toolArgs["meerkat_prewarm_ready"], &args)
	return args.Summary
}

func summaryFallbackOpening(summary, opening string) string {
	if summary == "" {
		return opening
	}
	return "The conversation this session continues could not be restored. Its summary:\n\n" + summary + "\n\n" + opening
}
